// Package sharing is sharing an order: its join code and QR code, the join
// window, the cap on drinks, the buyer's updates and what the buyer's
// sharing panel shows (the Python app's sharing.py). Whether joins are
// accepted is worked out at request time from the order row.
package sharing

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/orders"
	"github.com/uppertoe/caffeination-go/internal/store"
)

// Codes are consonants only, so that a code cannot spell a word, without L
// (read as I or 1) or Y.
const (
	CodeAlphabet = "BCDFGHJKMNPQRSTVWXZ"
	CodeLength   = 6
)

const (
	JoinWindow       = 30 * time.Minute   // the default, when sharing at once
	ExtendBy         = 15 * time.Minute   // "Allow 15 more minutes" and "Reopen"
	MaxAhead         = 7 * 24 * time.Hour // the furthest a chosen closing time can be
	DefaultMaxDrinks = store.DefaultMaxDrinks
	MinMaxDrinks     = 1
	MaxMaxDrinks     = 40
	NameMax          = 60
	LocationMax      = 60
	MessageMax       = 140
)

// UpdateStatuses are the updates a buyer can send, in the order they happen.
var UpdateStatuses = []string{store.StatusOrdered, store.StatusOnTheWay, store.StatusReady}

// UpdateLabels are their labels.
var UpdateLabels = map[string]string{store.StatusOrdered: "Ordered", store.StatusOnTheWay: "On the way",
	store.StatusReady: "Ready"}

// NormaliseCode is the code in canonical form (upper case, no spaces or
// hyphens), or "" when the input cannot be one.
func NormaliseCode(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(raw) {
		if r != ' ' && r != '-' {
			b.WriteRune(r)
		}
	}
	code := b.String()
	if len(code) != CodeLength {
		return ""
	}
	for _, r := range code {
		if !strings.ContainsRune(CodeAlphabet, r) {
			return ""
		}
	}
	return code
}

// FormatCode is how a code is shown: two groups of three, "BKT WQR".
func FormatCode(code string) string { return code[:3] + " " + code[3:] }

// JoinPath is the join link's path.
func JoinPath(code string) string { return "/j/" + code }

func randomCode() string {
	b := make([]byte, CodeLength)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(CodeAlphabet))))
		if err != nil {
			panic(err)
		}
		b[i] = CodeAlphabet[n.Int64()]
	}
	return string(b)
}

// NewCode is a code that no live order is using.
func NewCode(ctx context.Context, q store.DBTX) (string, error) {
	for {
		code := randomCode()
		taken, err := store.CodeInUse(ctx, q, code)
		if err != nil || !taken {
			return code, err
		}
	}
}

// Error is a sharing form that cannot be accepted; its message is shown as
// it is.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// CleanText is Python's " ".join(value.split())[:limit], nil when empty.
func CleanText(value *string, limit int) *string {
	if value == nil {
		return nil
	}
	t := menu.Prefix(menu.JoinWords(*value), limit)
	if t == "" {
		return nil
	}
	return &t
}

// ParseLocal reads a datetime-local value, or any ISO date and time Python's
// datetime.fromisoformat reads, as local time in tz unless it names its own
// offset.
func ParseLocal(raw string, tz *time.Location) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	for _, layout := range []string{"2006-01-02T15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02T15:04Z07:00", "2006-01-02 15:04Z07:00"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02T15:04:05.999999999",
		"2006-01-02 15:04:05.999999999", "2006-01-02T15", "2006-01-02 15", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, tz); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// ParseClosingTime reads a closing time. It refuses one that is missing, in
// the past or more than MaxAhead ahead; with pastIsNow, a time in the past
// is taken as now.
func ParseClosingTime(raw string, now time.Time, tz *time.Location, pastIsNow bool) (time.Time, error) {
	when, ok := ParseLocal(raw, tz)
	if !ok {
		return time.Time{}, &Error{"Please choose a closing time."}
	}
	when = when.UTC()
	if !when.After(now) {
		if pastIsNow {
			return now, nil
		}
		return time.Time{}, &Error{"Please choose a closing time in the future."}
	}
	if when.After(now.Add(MaxAhead)) {
		return time.Time{}, &Error{"The closing time can be at most seven days ahead."}
	}
	return when, nil
}

// ClampMaxDrinks reads a cap, as Python's int() does, and keeps it in range;
// anything unreadable is the default.
func ClampMaxDrinks(raw string) int {
	v, ok := menu.Int(raw)
	if !ok {
		return DefaultMaxDrinks
	}
	return max(MinMaxDrinks, min(MaxMaxDrinks, v))
}

// Settings are what the sharing form sets.
type Settings struct {
	// ClosesAt is when joins close; zero means JoinWindow from now.
	ClosesAt  time.Time
	Name      *string
	Location  *string
	MaxDrinks string // as typed; see ClampMaxDrinks
}

// Share gives the order a code and opens it to joins (sharing.py
// share_order).
func Share(ctx context.Context, q store.DBTX, o *store.Order, s Settings, now time.Time) error {
	if o.Code == nil {
		code, err := NewCode(ctx, q)
		if err != nil {
			return err
		}
		o.Code = &code
	}
	closes := s.ClosesAt
	if closes.IsZero() {
		closes = now.Add(JoinWindow)
	}
	o.JoinsCloseAt = store.At(closes)
	o.Name = CleanText(s.Name, NameMax)
	o.Location = CleanText(s.Location, LocationMax)
	o.MaxDrinks = ClampMaxDrinks(s.MaxDrinks)
	return store.UpdateOrder(ctx, q, o)
}

// ExtendJoins gives fifteen more minutes from the later of now and the
// current closing time, so the same button extends an open window and
// reopens a closed one.
func ExtendJoins(ctx context.Context, q store.DBTX, o *store.Order, now time.Time) error {
	current := now
	if !o.JoinsCloseAt.IsZero() {
		current = o.JoinsCloseAt.Time
	}
	if now.After(current) {
		current = now
	}
	o.JoinsCloseAt = store.At(current.Add(ExtendBy))
	return store.UpdateOrder(ctx, q, o)
}

// CloseJoins locks the order: no new drinks and no changes to those in it.
// Usual drinks are fixed as they stand.
func CloseJoins(ctx context.Context, q store.DBTX, o *store.Order, now time.Time) error {
	if err := store.FixUsualDrinks(ctx, q, o.ID); err != nil {
		return err
	}
	o.JoinsCloseAt = store.At(now)
	return store.UpdateOrder(ctx, q, o)
}

// ReplaceCode gives the order a fresh code, which stops the old one working
// for anyone who has not joined. Devices that joined keep their page.
func ReplaceCode(ctx context.Context, q store.DBTX, o *store.Order) error {
	code, err := NewCode(ctx, q)
	if err != nil {
		return err
	}
	o.PreviousCode = o.Code
	o.Code = &code
	return store.UpdateOrder(ctx, q, o)
}

// SetClosingTime moves an order's closing time; a time already past closes
// joins at once. A refused time is returned as an *Error.
func SetClosingTime(ctx context.Context, q store.DBTX, o *store.Order, raw string, now time.Time, tz *time.Location) error {
	when, err := ParseClosingTime(raw, now, tz, true)
	if err != nil {
		return err
	}
	o.JoinsCloseAt = store.At(when)
	return store.UpdateOrder(ctx, q, o)
}

// SetMaxDrinks changes the cap.
func SetMaxDrinks(ctx context.Context, q store.DBTX, o *store.Order, raw string) error {
	o.MaxDrinks = ClampMaxDrinks(raw)
	return store.UpdateOrder(ctx, q, o)
}

// SetLocation sets one place for every drink, including drinks already
// added, so colleagues are no longer asked. An empty place clears it:
// drinks keep the place they had, and colleagues who join from now on
// choose their own.
func SetLocation(ctx context.Context, q store.DBTX, o *store.Order, raw string) error {
	o.Location = CleanText(&raw, LocationMax)
	if err := store.UpdateOrder(ctx, q, o); err != nil {
		return err
	}
	if o.Location == nil {
		return nil
	}
	return store.SetLinesLocation(ctx, q, o.ID, *o.Location)
}

// SendUpdate is the buyer's update to everyone who joined: Ordered, On the
// way or Ready, with an optional message that replaces any earlier one
// (sharing.py send_update). An update never moves an order backwards. Ready
// completes the order: it is recorded and closed, keeping its lines. It
// reports false when the update cannot be applied.
func SendUpdate(ctx context.Context, db *sql.DB, o *store.Order, status string, message *string, now time.Time) (bool, error) {
	next := indexOf(UpdateStatuses, status)
	if next < 0 || !store.IsLive(o.Status) {
		return false, nil
	}
	if next < indexOf(UpdateStatuses, o.Status) {
		return false, nil
	}
	err := store.InTx(ctx, db, func(tx *sql.Tx) error {
		if o.Status == store.StatusOpen {
			if err := store.FixUsualDrinks(ctx, tx, o.ID); err != nil {
				return err
			}
		}
		o.StatusMessage = CleanText(message, MessageMax)
		o.StatusAt = store.At(now)
		if status == store.StatusReady {
			return orders.Close(ctx, tx, o, store.StatusReady, true, now)
		}
		o.Status = status
		return store.UpdateOrder(ctx, tx, o)
	})
	return err == nil, err
}

func indexOf(list []string, v string) int {
	for i, x := range list {
		if x == v {
			return i
		}
	}
	return -1
}

func clock(t time.Time) string {
	h := t.Hour() % 12
	if h == 0 {
		h = 12
	}
	ampm := "am"
	if t.Hour() >= 12 {
		ampm = "pm"
	}
	return fmt.Sprintf("%d:%02d %s", h, t.Minute(), ampm)
}

func sameDay(a, b time.Time) bool {
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}

// FormatTime is a time as the department reads it: "10:42 am" today,
// otherwise "4:00 pm, Mon 10 Nov".
func FormatTime(when, now time.Time, tz *time.Location) string {
	local := when.In(tz)
	if sameDay(local, now.In(tz)) {
		return clock(local)
	}
	return fmt.Sprintf("%s, %s %d %s", clock(local), local.Format("Mon"), local.Day(), local.Format("Jan"))
}

// FormatUntil is a closing time for a sentence: "10:42 am" today, otherwise
// "4:00 pm on Monday 10 November".
func FormatUntil(when, now time.Time, tz *time.Location) string {
	local := when.In(tz)
	if sameDay(local, now.In(tz)) {
		return clock(local)
	}
	return fmt.Sprintf("%s on %s %d %s", clock(local), local.Format("Monday"), local.Day(), local.Format("January"))
}

// Invitation is the sentence that goes with a shared link: "Sarah is
// ordering coffee for the Friday meeting. You can add your drink here until
// 4:00 pm on Sunday 15 November".
func Invitation(ownerName string, orderName *string, until string) string {
	occasion := ""
	if orderName != nil && *orderName != "" {
		name := *orderName
		if strings.HasPrefix(menu.Lower(name), "the ") {
			name = string([]rune(name)[4:])
		}
		occasion = " for the " + name
	}
	return ownerName + " is ordering coffee" + occasion + ". You can add your drink here until " + until
}

var numberWords = []string{"no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine",
	"ten", "eleven", "twelve"}

// NumberWord is a small count in words, as it reads in a sentence; a larger
// one in digits.
func NumberWord(n int) string {
	if n >= 0 && n < len(numberWords) {
		return numberWords[n]
	}
	return strconv.Itoa(n)
}

// UpdateOption is an update the buyer can send, with its label.
type UpdateOption struct{ Value, Label string }

// View is what the buyer's sharing panel shows (sharing.py ShareView).
type View struct {
	Code           string
	CodeDisplay    string
	JoinPath       string
	ClosesLabel    string // "10:42 am" or "4:00 pm, Mon 10 Nov"
	ClosesSentence string // "10:42 am" or "4:00 pm on Monday 10 November"
	DrinkCount     int
	MaxDrinks      int
	ByCode         int
	Name           *string
	Location       *string
	Closed         bool // the window has ended, or the order has been placed
	Full           bool // the cap is reached
	DefaultCap     bool
	Status         string
	Kind           string
	ClosesInput    string // the closing time as a datetime-local value
	StatusLabel    *string
	StatusMessage  *string
	UpdateOptions  []UpdateOption
	Invite         string
}

// Accepting reports whether joins are open.
func (v *View) Accepting() bool { return !v.Closed && !v.Full }

// Placed reports Ordered or On the way: joins are over and the lines locked.
func (v *View) Placed() bool {
	return v.Status == store.StatusOrdered || v.Status == store.StatusOnTheWay
}

// NameOr is the order's name, or "" for none.
func (v *View) NameOr() string {
	if v.Name == nil {
		return ""
	}
	return *v.Name
}

// ShareView is the sharing panel's facts for an order, or nil when it is
// not shared.
func ShareView(o *store.Order, drinkCount, byCode int, ownerName string, now time.Time, tz *time.Location) *View {
	if o == nil || o.Code == nil || o.JoinsCloseAt.IsZero() {
		return nil
	}
	closes := o.JoinsCloseAt.Time
	v := &View{
		Kind: o.Kind, ClosesInput: LocalInputValue(closes, tz), Status: o.Status, StatusMessage: o.StatusMessage,
		Code: *o.Code, CodeDisplay: FormatCode(*o.Code), JoinPath: JoinPath(*o.Code),
		ClosesLabel: FormatTime(closes, now, tz), ClosesSentence: FormatUntil(closes, now, tz),
		Invite:     Invitation(ownerName, o.Name, FormatUntil(closes, now, tz)),
		DrinkCount: drinkCount, MaxDrinks: o.MaxDrinks, ByCode: byCode, Name: o.Name, Location: o.Location,
		Closed: !closes.After(now) || o.Status != store.StatusOpen, Full: drinkCount >= o.MaxDrinks,
		DefaultCap: o.MaxDrinks == DefaultMaxDrinks,
	}
	if (o.Status == store.StatusOrdered || o.Status == store.StatusOnTheWay) && !o.StatusAt.IsZero() {
		at := FormatTime(o.StatusAt.Time, now, tz)
		label := "On the way since " + at
		if o.Status == store.StatusOrdered {
			label = "Ordered at " + at
		}
		v.StatusLabel = &label
	}
	first := max(indexOf(UpdateStatuses, o.Status), 0)
	for _, s := range UpdateStatuses[first:] {
		v.UpdateOptions = append(v.UpdateOptions, UpdateOption{s, UpdateLabels[s]})
	}
	return v
}

// NextQuarterHour rounds a time up to the quarter hour: 3:37 pm gives 3:45
// pm, and 3:45 pm stays as it is.
func NextQuarterHour(when time.Time) time.Time {
	minute := when.Truncate(time.Minute)
	if minute.Before(when) {
		minute = minute.Add(time.Minute)
	}
	return minute.Add(time.Duration((15-minute.Minute()%15)%15) * time.Minute)
}

// LocalInputValue is a time as a datetime-local input's value, in local
// time.
func LocalInputValue(when time.Time, tz *time.Location) string {
	return when.In(tz).Format("2006-01-02T15:04")
}

// IsError reports whether err is a refused sharing form, and its message.
func IsError(err error) (string, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e.Message, true
	}
	return "", false
}
