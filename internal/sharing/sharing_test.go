package sharing

// The rules behind sharing an order, ported from the pure parts of the
// Python app's tests/test_sharing.py and test_advance_orders.py: codes,
// times, the invitation, the cap and the sharing panel's facts.

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uppertoe/caffeination-go/internal/store"
)

var melbourne = func() *time.Location {
	tz, err := time.LoadLocation("Australia/Melbourne")
	if err != nil {
		panic(err)
	}
	return tz
}()

func TestCodesAreSixConsonantsAndForgivingToType(t *testing.T) {
	code := randomCode()
	if len(code) != CodeLength || strings.Trim(code, CodeAlphabet) != "" {
		t.Fatalf("code %q", code)
	}
	if strings.ContainsAny(CodeAlphabet, "AEIOULY") {
		t.Fatal("the alphabet has a vowel, L or Y")
	}
	if got := FormatCode("BKTWQR"); got != "BKT WQR" {
		t.Errorf("FormatCode %q", got)
	}
	for in, want := range map[string]string{
		"bkt wqr":   "BKTWQR",
		" BKT-WQR ": "BKTWQR",
		"BKTWQ":     "",
		"BKTWQA":    "", // a vowel cannot be in a code
	} {
		if got := NormaliseCode(in); got != want {
			t.Errorf("NormaliseCode(%q) = %q, want %q", in, got, want)
		}
	}
	if got := JoinPath("BKTWQR"); got != "/j/BKTWQR" {
		t.Errorf("JoinPath %q", got)
	}
}

func TestACodeIsFreeOnceItsOrderHasClosed(t *testing.T) {
	// Python's test_a_new_code_skips_one_a_live_order_is_using replaced
	// _random_code to offer BBBBBB, then CCCCCC. The Go randomCode cannot be
	// replaced, so the check NewCode makes of each candidate is tested.
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, db := context.Background(), st.DB()
	name := "One"
	if err := store.CreateUser(ctx, db, store.User{ID: "u1", DisplayName: &name, CreatedAt: store.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, o := range []store.Order{
		{OwnerID: "u1", Kind: store.KindEveryday, Status: store.StatusOpen, Code: strp("BBBBBB")},
		{OwnerID: "u1", Kind: store.KindAdvance, Status: store.StatusCancelled, Code: strp("CCCCCC")},
	} {
		o.CreatedAt, o.MaxDrinks = store.Now(), DefaultMaxDrinks
		if err := store.InsertOrder(ctx, db, &o); err != nil {
			t.Fatal(err)
		}
	}
	// BBBBBB is live; CCCCCC belonged to a closed order and is free again.
	for code, want := range map[string]bool{"BBBBBB": true, "CCCCCC": false, "DDDDDD": false} {
		if got, err := store.CodeInUse(ctx, db, code); err != nil || got != want {
			t.Errorf("CodeInUse(%s) = %v, %v", code, got, err)
		}
	}
	code, err := NewCode(ctx, db)
	if err != nil || code == "BBBBBB" || NormaliseCode(code) != code {
		t.Fatalf("NewCode %q, %v", code, err)
	}
}

func strp(s string) *string { return &s }

func TestTimesReadAsTheDepartmentReadsThem(t *testing.T) {
	now := time.Date(2026, 11, 9, 9, 0, 0, 0, melbourne)
	for _, c := range []struct {
		when        time.Time
		label, line string
	}{
		{time.Date(2026, 11, 9, 10, 42, 0, 0, melbourne), "10:42 am", "10:42 am"},
		{time.Date(2026, 11, 9, 12, 5, 0, 0, melbourne), "12:05 pm", "12:05 pm"},
		{time.Date(2026, 11, 9, 0, 30, 0, 0, melbourne), "12:30 am", "12:30 am"},
		{time.Date(2026, 11, 10, 16, 0, 0, 0, melbourne), "4:00 pm, Tue 10 Nov", "4:00 pm on Tuesday 10 November"},
	} {
		// The times are given in UTC, as they are stored.
		if got := FormatTime(c.when.UTC(), now.UTC(), melbourne); got != c.label {
			t.Errorf("FormatTime %v = %q, want %q", c.when, got, c.label)
		}
		if got := FormatUntil(c.when.UTC(), now.UTC(), melbourne); got != c.line {
			t.Errorf("FormatUntil %v = %q, want %q", c.when, got, c.line)
		}
	}
}

func TestTheInvitationNamesTheOccasion(t *testing.T) {
	if got := Invitation("Sarah", nil, "9:40 am"); got != "Sarah is ordering coffee. You can add your drink here until 9:40 am" {
		t.Errorf("%q", got)
	}
	if got := Invitation("Sarah", strp("Friday meeting"), "4:00 pm on Sunday 15 November"); got !=
		"Sarah is ordering coffee for the Friday meeting. You can add your drink here until 4:00 pm on Sunday 15 November" {
		t.Errorf("%q", got)
	}
	if got := Invitation("Sarah", strp("The Friday meeting"), "9:40 am"); !strings.HasPrefix(got,
		"Sarah is ordering coffee for the Friday meeting.") {
		t.Errorf("%q", got)
	}
}

func TestNumberWord(t *testing.T) {
	for n, want := range map[int]string{0: "no", 1: "one", 3: "three", 8: "eight", 12: "twelve", 13: "13", 40: "40"} {
		if got := NumberWord(n); got != want {
			t.Errorf("NumberWord(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestClosingTimesRoundUpToTheQuarterHour(t *testing.T) {
	at := func(h, m, s int) time.Time { return time.Date(2026, 11, 16, h, m, s, 0, time.UTC) }
	for _, c := range []struct{ in, want time.Time }{
		{at(15, 37, 12), at(15, 45, 0)},
		{at(15, 45, 0), at(15, 45, 0)},
		{at(15, 45, 1), at(16, 0, 0)},
		{at(15, 59, 12), at(16, 0, 0)},
	} {
		if got := NextQuarterHour(c.in); !got.Equal(c.want) {
			t.Errorf("NextQuarterHour(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestParseClosingTime(t *testing.T) {
	now := time.Date(2026, 11, 9, 9, 0, 0, 0, melbourne).UTC()
	refused := func(raw string, pastIsNow bool) string {
		t.Helper()
		_, err := ParseClosingTime(raw, now, melbourne, pastIsNow)
		msg, ok := IsError(err)
		if !ok {
			t.Errorf("%q was accepted", raw)
		}
		return msg
	}
	if msg := refused("", false); msg != "Please choose a closing time." {
		t.Errorf("blank: %q", msg)
	}
	if msg := refused("not a time", false); msg != "Please choose a closing time." {
		t.Errorf("garbage: %q", msg)
	}
	if msg := refused("2026-11-09T08:00", false); msg != "Please choose a closing time in the future." {
		t.Errorf("past: %q", msg)
	}
	if msg := refused("2026-11-17T09:00", false); msg != "The closing time can be at most seven days ahead." {
		t.Errorf("far: %q", msg)
	}
	// A time already past closes joins at once where pastIsNow is set.
	if got, err := ParseClosingTime("2020-01-01T09:00", now, melbourne, true); err != nil || !got.Equal(now) {
		t.Errorf("past is now: %v, %v", got, err)
	}
	// A datetime-local value is Melbourne time.
	got, err := ParseClosingTime("2026-11-09T16:00", now, melbourne, false)
	if err != nil || !got.Equal(time.Date(2026, 11, 9, 16, 0, 0, 0, melbourne)) || got.Location() != time.UTC {
		t.Errorf("local: %v, %v", got, err)
	}
	if got, err := ParseClosingTime("2026-11-16T09:00", now, melbourne, false); err != nil ||
		!got.Equal(now.Add(MaxAhead)) {
		t.Errorf("seven days exactly: %v, %v", got, err)
	}
	var e *Error
	if _, err := ParseClosingTime("", now, melbourne, false); !errors.As(err, &e) {
		t.Errorf("not an *Error: %v", err)
	}
}

func TestTheCapIsKeptWithinBounds(t *testing.T) {
	for in, want := range map[string]int{"0": 1, "1": 1, "12": 12, " 12 ": 12, "40": 40, "500": 40, "-3": 1,
		"": DefaultMaxDrinks, "eight": DefaultMaxDrinks, "8.5": DefaultMaxDrinks} {
		if got := ClampMaxDrinks(in); got != want {
			t.Errorf("ClampMaxDrinks(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestShareView(t *testing.T) {
	now := time.Date(2026, 11, 9, 9, 0, 0, 0, melbourne).UTC()
	if ShareView(nil, 0, 0, "Sarah", now, melbourne) != nil ||
		ShareView(&store.Order{OwnerID: "s"}, 1, 0, "Sarah", now, melbourne) != nil {
		t.Fatal("an unshared order has a view")
	}
	o := &store.Order{OwnerID: "s", Kind: store.KindEveryday, Status: store.StatusOpen, Code: strp("BKTWQR"),
		JoinsCloseAt: store.At(now.Add(30 * time.Minute)), MaxDrinks: DefaultMaxDrinks}
	v := ShareView(o, 3, 2, "Sarah", now, melbourne)
	if v.CodeDisplay != "BKT WQR" || v.JoinPath != "/j/BKTWQR" || v.ClosesLabel != "9:30 am" ||
		v.ClosesInput != "2026-11-09T09:30" || v.Closed || v.Full || !v.DefaultCap || !v.Accepting() ||
		v.DrinkCount != 3 || v.ByCode != 2 || v.StatusLabel != nil || len(v.UpdateOptions) != 3 ||
		v.Invite != "Sarah is ordering coffee. You can add your drink here until 9:30 am" {
		t.Fatalf("open: %+v", v)
	}
	// Full at the cap; closed once the time has passed.
	if v := ShareView(o, 8, 0, "Sarah", now, melbourne); !v.Full || v.Accepting() {
		t.Errorf("full: %+v", v)
	}
	if v := ShareView(o, 1, 0, "Sarah", now.Add(30*time.Minute), melbourne); !v.Closed || v.Accepting() {
		t.Errorf("closed: %+v", v)
	}
	// Ordered: closed, placed, with its label, and no going back.
	o.Status, o.StatusAt, o.MaxDrinks = store.StatusOrdered, store.At(now.Add(5*time.Minute)), 12
	v = ShareView(o, 1, 0, "Sarah", now, melbourne)
	if !v.Closed || !v.Placed() || v.StatusLabel == nil || *v.StatusLabel != "Ordered at 9:05 am" || v.DefaultCap {
		t.Fatalf("ordered: %+v", v)
	}
	o.Status = store.StatusOnTheWay
	v = ShareView(o, 1, 0, "Sarah", now, melbourne)
	if *v.StatusLabel != "On the way since 9:05 am" || len(v.UpdateOptions) != 2 ||
		v.UpdateOptions[0] != (UpdateOption{store.StatusOnTheWay, "On the way"}) {
		t.Fatalf("on the way: %+v", v)
	}
}

func TestCleanTextTidiesAndCaps(t *testing.T) {
	if got := CleanText(strp("  Tuesday   education meeting "), NameMax); got == nil || *got != "Tuesday education meeting" {
		t.Errorf("%v", got)
	}
	if CleanText(strp("   "), NameMax) != nil || CleanText(nil, NameMax) != nil {
		t.Error("blank is not nil")
	}
	if got := CleanText(strp(strings.Repeat("x", 80)), LocationMax); len(*got) != LocationMax {
		t.Errorf("%d characters", len(*got))
	}
}
