// Package joining is joining an order with its code: what a joiner may do,
// and doing it (the Python app's joining.py, apart from the signed cookie,
// which the web package keeps with the kit's device cookies).
//
// A joiner is whoever opens /j/<code>. With a caffeine identity they join
// as themselves; otherwise they are added as a guest, a one-off person who
// lives only in this order. Joins are accepted while the window is open and
// the order is under its cap, and each device can add at most JoinerMax
// drinks. Each check and its insert run in one transaction, and the
// database has a single connection, so two people cannot take the last
// place at once.
package joining

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/orders"
	"github.com/uppertoe/caffeination-go/internal/store"
)

const (
	JoinerMax        = 2 // drinks one device can add: their own and one for a colleague
	FinalShown       = time.Hour
	FinishedKept     = 24 * time.Hour
	CookieMaxAge     = 8 * 24 * time.Hour // the longest an advance order can run, and a day
	GuestNameMax     = 40
	LocationMax      = 60
	Suggestions      = 6
	SuggestionWindow = 90 * 24 * time.Hour
)

// Join states.
const (
	Accepting = "accepting"
	Closed    = "closed"
	Full      = "full"
	Finished  = "finished"
)

// Cookie is what a device remembers: its joiner id in each order it joined,
// the location it last gave, and a guest's own line in each order. The web
// package signs and stores it.
type Cookie struct {
	Orders   map[string]string `json:"o"`
	Location *string           `json:"l"`
	Selves   map[string]string `json:"s"`
}

// JoinerFor is the device's joiner id in the order, or "".
func (c Cookie) JoinerFor(o *store.Order) string { return c.Orders[OrderKey(o)] }

// SelfFor is a guest's own line in the order, or "".
func (c Cookie) SelfFor(o *store.Order) string { return c.Selves[OrderKey(o)] }

// OrderKey is how the cookie names an order: its id and when it was
// created, since SQLite can reuse a pruned order's id.
func OrderKey(o *store.Order) string {
	return strconv.FormatInt(o.ID, 10) + "." + strconv.FormatInt(o.CreatedAt.Unix(), 10)
}

func keyID(key string) (int64, bool) {
	head, _, _ := strings.Cut(key, ".")
	if head == "" || strings.Trim(head, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(head, 10, 64)
	return n, err == nil
}

// NewJoinerID is a guest device's id in the orders it joins.
func NewJoinerID() string {
	b := make([]byte, 9)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "g_" + base64.RawURLEncoding.EncodeToString(b)
}

// FindOrderByCode is the live order using the code or, for a device that
// joined it (its key in known), one that finished with it less than
// FinishedKept ago (joining.py find_order_by_code).
func FindOrderByCode(ctx context.Context, q store.DBTX, code string, now time.Time, known map[string]bool) (*store.Order, error) {
	live, err := store.LiveOrderByCode(ctx, q, code)
	if err != nil || live != nil {
		return live, err
	}
	if len(known) > 0 {
		var ids []int64
		for k := range known {
			if id, ok := keyID(k); ok {
				ids = append(ids, id)
			}
		}
		replaced, err := store.OrderWithPreviousCode(ctx, q, code, ids)
		if err != nil {
			return nil, err
		}
		if replaced != nil && known[OrderKey(replaced)] &&
			(replaced.ClosedAt.IsZero() || now.Sub(replaced.ClosedAt.Time) < FinishedKept) {
			return replaced, nil
		}
	}
	recent, err := store.RecentlyClosedWithCode(ctx, q, code)
	if err != nil || recent == nil {
		return nil, err
	}
	if known[OrderKey(recent)] && now.Sub(recent.ClosedAt.Time) < FinishedKept {
		return recent, nil
	}
	return nil, nil
}

// RecentlyClosed reports an order closed less than FinalShown ago.
func RecentlyClosed(o *store.Order, now time.Time) bool {
	return !o.ClosedAt.IsZero() && now.Sub(o.ClosedAt.Time) < FinalShown
}

// IdentityUser is the visitor's own named person, or nil.
func IdentityUser(ctx context.Context, q store.DBTX, userID string) (*store.User, error) {
	if userID == "" {
		return nil, nil
	}
	u, found, err := store.GetUser(ctx, q, userID)
	if err != nil || !found || u.DisplayName == nil || u.OneOff {
		return nil, err
	}
	return &u, nil
}

// Joiner is who is looking at the join page, relative to one order.
type Joiner struct {
	User     *store.User // their own person, if any
	JoinerID string      // their joiner id in this order, if they joined
	SelfID   string      // a guest's own line (target id), if any
}

// Key is the id their lines carry in joined_by, or "".
func (j Joiner) Key() string {
	if j.JoinerID != "" {
		return j.JoinerID
	}
	if j.User != nil {
		return j.User.ID
	}
	return ""
}

// OwnLine is a line the joiner may see and change.
type OwnLine struct {
	Item   store.OrderItem
	Person store.User
	Drink  *store.Drink
	IsSelf bool // the joiner's own line, not one for a colleague
}

// OwnLines is the lines this joiner may see and change: those their device
// added, and their own line however it got there, their own first.
func OwnLines(ctx context.Context, q store.DBTX, o *store.Order, j Joiner) ([]OwnLine, error) {
	userID := ""
	if j.User != nil {
		userID = j.User.ID
	}
	if j.Key() == "" && userID == "" {
		return nil, nil
	}
	rows, err := store.JoinerLines(ctx, q, o.ID, j.Key(), userID)
	if err != nil {
		return nil, err
	}
	own := userID
	if own == "" {
		own = j.SelfID
	}
	var self, others []OwnLine
	for _, r := range rows {
		l := OwnLine{Item: r.Item, Person: *r.Person, Drink: orders.LineDrink(r.Item, r.Usual),
			IsSelf: own != "" && r.Person.ID == own}
		if l.IsSelf {
			self = append(self, l)
		} else {
			others = append(others, l)
		}
	}
	return append(self, others...), nil
}

// DrinkCount is the drinks in the order: lines with a drink, plus the
// owner's own unless they have taken themselves out.
func DrinkCount(ctx context.Context, q store.DBTX, o *store.Order) (int, error) {
	n, err := store.LinesWithDrinks(ctx, q, o.ID)
	if err != nil {
		return 0, err
	}
	if o.OwnerExcludedAt.IsZero() {
		own, err := store.GetSavedDrink(ctx, q, o.OwnerID)
		if err != nil {
			return 0, err
		}
		if own != nil {
			n++
		}
	}
	return n, nil
}

// State is Accepting, Closed (the window is over, or the buyer has
// ordered), Full, or Finished (ready, cancelled or expired).
func State(o *store.Order, count int, now time.Time) string {
	switch {
	case !store.IsLive(o.Status):
		return Finished
	case o.Status != store.StatusOpen || o.JoinsCloseAt.IsZero() || !o.JoinsCloseAt.After(now):
		return Closed
	case count >= o.MaxDrinks:
		return Full
	}
	return Accepting
}

// StopSharing takes an open everyday order back to private: no code, no
// closing time and the sharing settings forgotten. Drinks added by code are
// taken out (a guest goes with their drink); the buyer's own lines stay.
// The old code is kept as the previous code when anyone had joined, so that
// their page still finds the order. It reports false for an order that is
// not an open everyday one (a stale page).
func StopSharing(ctx context.Context, db *sql.DB, o *store.Order) (bool, error) {
	stopped := false
	err := store.InTx(ctx, db, func(tx *sql.Tx) error {
		fresh, err := store.GetOrder(ctx, tx, o.ID)
		if err != nil || fresh == nil || fresh.Status != store.StatusOpen || fresh.Kind != store.KindEveryday {
			return err
		}
		*o = *fresh
		joined, err := store.JoinedItems(ctx, tx, o.ID)
		if err != nil {
			return err
		}
		for _, item := range joined {
			if _, err := store.DeleteOrderItem(ctx, tx, o.ID, item.TargetUserID); err != nil {
				return err
			}
			target, found, err := store.GetUser(ctx, tx, item.TargetUserID)
			if err != nil {
				return err
			}
			if found && target.OneOff {
				if err := store.DeleteGuest(ctx, tx, target.ID); err != nil {
					return err
				}
			}
		}
		o.PreviousCode = nil
		if len(joined) > 0 {
			o.PreviousCode = o.Code
		}
		o.Code, o.JoinsCloseAt, o.Name, o.Location = nil, store.Time{}, nil, nil
		o.MaxDrinks = store.DefaultMaxDrinks
		stopped = true
		return store.UpdateOrder(ctx, tx, o)
	})
	return stopped, err
}

// LinesEditable reports whether joiners can still change or remove their
// lines: until the buyer locks the order or joins close at their time.
func LinesEditable(o *store.Order, now time.Time) bool {
	if o.Status != store.StatusOpen {
		return false
	}
	return o.JoinsCloseAt.IsZero() || o.JoinsCloseAt.After(now)
}

// Refused is a join that cannot go ahead. Reason is Closed, Full, Finished,
// "joiner_max", "already" or "no_drink".
type Refused struct{ Reason string }

func (r *Refused) Error() string { return "join refused: " + r.Reason }

// RefusedReason is the reason a join was refused, if err is one.
func RefusedReason(err error) (string, bool) {
	var r *Refused
	if errors.As(err, &r) {
		return r.Reason, true
	}
	return "", false
}

// CleanLocation is a typed location, tidied; nil when empty.
func CleanLocation(raw string) *string {
	t := menu.Prefix(menu.JoinWords(raw), LocationMax)
	if t == "" {
		return nil
	}
	return &t
}

func checkCanAdd(ctx context.Context, q store.DBTX, o *store.Order, joinerKey string, now time.Time) error {
	count, err := DrinkCount(ctx, q, o)
	if err != nil {
		return err
	}
	if state := State(o, count, now); state != Accepting {
		return &Refused{state}
	}
	added, err := store.LinesJoinedBy(ctx, q, o.ID, joinerKey)
	if err != nil {
		return err
	}
	if added >= JoinerMax {
		return &Refused{"joiner_max"}
	}
	return nil
}

func recordPlace(ctx context.Context, q store.DBTX, location *string, now time.Time) error {
	if location == nil {
		return nil
	}
	return store.RecordPlace(ctx, q, menu.Casefold(*location), *location, store.At(now))
}

func reload(ctx context.Context, q store.DBTX, o *store.Order) error {
	fresh, err := store.GetOrder(ctx, q, o.ID)
	if err != nil {
		return err
	}
	if fresh == nil {
		return &Refused{Finished}
	}
	*o = *fresh
	return nil
}

func lineWithDrink(item *store.OrderItem, d *menu.Choice) {
	if d == nil {
		return
	}
	s := store.DrinkOf(*d)
	item.BaseID, item.Temp, item.Size, item.Milk = &s.BaseID, &s.Temp, s.Size, s.Milk
	item.Strength, item.Sweetener, item.Length, item.Shots = &s.Strength, &s.Sweetener, s.Length, s.Shots
	item.OwnCup, item.Notes, item.DrinkName = &s.OwnCup, s.Notes, s.DrinkName
}

// JoinAsSelf adds the joiner's own line: their usual drink, or a one-off
// (drink). With saveAsUsual the drink becomes their usual and the line uses
// it.
func JoinAsSelf(ctx context.Context, db *sql.DB, o *store.Order, u store.User, location *string, drink *menu.Choice, saveAsUsual bool, now time.Time) error {
	err := store.InTx(ctx, db, func(tx *sql.Tx) error {
		if err := reload(ctx, tx, o); err != nil {
			return err
		}
		existing, err := store.GetOrderItem(ctx, tx, o.ID, u.ID)
		if err != nil {
			return err
		}
		if existing != nil {
			return &Refused{"already"}
		}
		if err := checkCanAdd(ctx, tx, o, u.ID, now); err != nil {
			return err
		}
		if drink != nil && saveAsUsual {
			if err := store.UpsertSavedDrink(ctx, tx, u.ID, *drink, nil, store.At(now)); err != nil {
				return err
			}
			drink = nil
		}
		if drink == nil {
			usual, err := store.GetSavedDrink(ctx, tx, u.ID)
			if err != nil {
				return err
			}
			if usual == nil {
				return &Refused{"no_drink"}
			}
		}
		item := store.OrderItem{OrderID: o.ID, TargetUserID: u.ID, JoinedBy: &u.ID, AddedAt: store.At(now)}
		if o.Location == nil {
			item.Location = location
		}
		lineWithDrink(&item, drink)
		if err := store.InsertOrderItem(ctx, tx, &item); err != nil {
			return err
		}
		return recordPlace(ctx, tx, item.Location, now)
	})
	if err != nil {
		return err
	}
	return orders.Touch(ctx, db, u, now)
}

// JoinAsGuest adds a guest: a one-off person, created as the buyer's for
// the purposes of clean-up, who lives only in this order. The same form
// sent twice adds the drink once.
func JoinAsGuest(ctx context.Context, db *sql.DB, o *store.Order, joinerKey, name string, drink menu.Choice, location *string, now time.Time) (store.User, error) {
	name = menu.Prefix(name, GuestNameMax)
	var guest store.User
	err := store.InTx(ctx, db, func(tx *sql.Tx) error {
		if err := reload(ctx, tx, o); err != nil {
			return err
		}
		repeat, err := store.SameGuest(ctx, tx, o.ID, joinerKey, name, store.DrinkOf(drink))
		if err != nil {
			return err
		}
		if repeat != nil {
			guest = *repeat
			return nil
		}
		if err := checkCanAdd(ctx, tx, o, joinerKey, now); err != nil {
			return err
		}
		guest = store.User{ID: store.NewID(), DisplayName: &name, CreatedAt: store.At(now), CreatedBy: &o.OwnerID,
			OneOff: true, LastActiveAt: store.At(now)}
		if err := store.CreateUser(ctx, tx, guest); err != nil {
			return err
		}
		if err := store.UpsertSavedDrink(ctx, tx, guest.ID, drink, nil, store.At(now)); err != nil {
			return err
		}
		item := store.OrderItem{OrderID: o.ID, TargetUserID: guest.ID, JoinedBy: &joinerKey, AddedAt: store.At(now)}
		if o.Location == nil {
			item.Location = location
		}
		if err := store.InsertOrderItem(ctx, tx, &item); err != nil {
			return err
		}
		return recordPlace(ctx, tx, item.Location, now)
	})
	return guest, err
}

func ownedItem(ctx context.Context, q store.DBTX, o *store.Order, j Joiner, targetID string) (*store.OrderItem, error) {
	lines, err := OwnLines(ctx, q, o, j)
	if err != nil {
		return nil, err
	}
	for _, l := range lines {
		if l.Item.TargetUserID == targetID {
			item := l.Item
			return &item, nil
		}
	}
	return nil, nil
}

// SetLineLocation changes where one of the joiner's drinks goes.
func SetLineLocation(ctx context.Context, db *sql.DB, o *store.Order, j Joiner, targetID string, location *string, now time.Time) (bool, error) {
	if !LinesEditable(o, now) || o.Location != nil {
		return false, nil
	}
	item, err := ownedItem(ctx, db, o, j, targetID)
	if err != nil || item == nil {
		return false, err
	}
	item.Location = location
	err = store.InTx(ctx, db, func(tx *sql.Tx) error {
		if err := store.UpdateOrderItem(ctx, tx, item); err != nil {
			return err
		}
		return recordPlace(ctx, tx, location, now)
	})
	return err == nil, err
}

// SetLineDrink swaps the joiner's own line to a one-off drink, or back to
// their usual (drink nil).
func SetLineDrink(ctx context.Context, db *sql.DB, o *store.Order, j Joiner, targetID string, drink *menu.Choice, now time.Time) (bool, error) {
	if !LinesEditable(o, now) {
		return false, nil
	}
	item, err := ownedItem(ctx, db, o, j, targetID)
	if err != nil || item == nil || j.User == nil || item.TargetUserID != j.User.ID {
		return false, err
	}
	item.BaseID, item.Temp, item.Size, item.Milk, item.Strength, item.Sweetener = nil, nil, nil, nil, nil, nil
	item.Length, item.Shots, item.OwnCup, item.Notes, item.DrinkName = nil, nil, nil, nil, nil
	lineWithDrink(item, drink)
	return true, store.UpdateOrderItem(ctx, db, item)
}

// SetGuestDrink changes a guest's drink. A guest has no usual to fall back
// on, so their own drink is changed.
func SetGuestDrink(ctx context.Context, db *sql.DB, o *store.Order, j Joiner, targetID string, drink menu.Choice, now time.Time) (bool, error) {
	if !LinesEditable(o, now) {
		return false, nil
	}
	item, err := ownedItem(ctx, db, o, j, targetID)
	if err != nil || item == nil {
		return false, err
	}
	guest, found, err := store.GetUser(ctx, db, targetID)
	if err != nil || !found || !guest.OneOff {
		return false, err
	}
	return true, store.UpsertSavedDrink(ctx, db, guest.ID, drink, nil, store.At(now))
}

// RemoveLine removes one of the joiner's lines; a guest goes with it.
func RemoveLine(ctx context.Context, db *sql.DB, o *store.Order, j Joiner, targetID string, now time.Time) (bool, error) {
	if !LinesEditable(o, now) {
		return false, nil
	}
	item, err := ownedItem(ctx, db, o, j, targetID)
	if err != nil || item == nil {
		return false, err
	}
	err = store.InTx(ctx, db, func(tx *sql.Tx) error {
		if _, err := store.DeleteOrderItem(ctx, tx, o.ID, targetID); err != nil {
			return err
		}
		target, found, err := store.GetUser(ctx, tx, targetID)
		if err != nil || !found || !target.OneOff {
			return err
		}
		return store.DeleteGuest(ctx, tx, targetID)
	})
	return err == nil, err
}

// SuggestedPlaces is the department's most used locations lately, for the
// location field.
func SuggestedPlaces(ctx context.Context, q store.DBTX, now time.Time) ([]string, error) {
	return store.PlaceNames(ctx, q, store.At(now.Add(-SuggestionWindow)), Suggestions)
}

// CodeAttempts counts unknown codes tried per client address in the last
// minute. Only misses count, so a joiner's page refreshing never trips it.
type CodeAttempts struct {
	mu     sync.Mutex
	misses map[string][]time.Time
	now    func() time.Time
}

// The limit on misses within the window.
const (
	AttemptLimit  = 10
	AttemptWindow = time.Minute
)

// NewCodeAttempts makes the counter; now is the clock.
func NewCodeAttempts(now func() time.Time) *CodeAttempts {
	return &CodeAttempts{misses: map[string][]time.Time{}, now: now}
}

func (c *CodeAttempts) trim(key string, now time.Time) []time.Time {
	m := c.misses[key]
	for len(m) > 0 && now.Sub(m[0]) > AttemptWindow {
		m = m[1:]
	}
	c.misses[key] = m
	return m
}

// Blocked reports whether the address has missed too often lately.
func (c *CodeAttempts) Blocked(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.trim(key, c.now())) >= AttemptLimit
}

// Miss records an unknown code from the address.
func (c *CodeAttempts) Miss(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.misses[key] = append(c.trim(key, now), now)
	if len(c.misses) > 10000 {
		c.misses = map[string][]time.Time{}
	}
}
