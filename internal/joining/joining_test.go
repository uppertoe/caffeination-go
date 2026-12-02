package joining

// Joining an order by code, ported from the Python app's
// tests/test_joining.py: the rules behind each join page, called directly
// rather than through /join and /j/<code>, which are not part of this port
// yet. Tests about the join cookie, the pages' wording and the routes
// themselves wait for the join pages.

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/orders"
	"github.com/uppertoe/caffeination-go/internal/sharing"
	"github.com/uppertoe/caffeination-go/internal/store"
)

type env struct {
	t   *testing.T
	db  *sql.DB
	ctx context.Context
	now time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &env{t: t, db: st.DB(), ctx: context.Background(), now: time.Now().UTC().Truncate(time.Microsecond)}
}

func (e *env) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) choice(kv ...string) menu.Choice {
	e.t.Helper()
	f := menu.Form{}
	for i := 0; i+1 < len(kv); i += 2 {
		f[kv[i]] = kv[i+1]
	}
	c, ok := menu.Normalize(f["base_id"], f)
	if !ok {
		e.t.Fatalf("not a drink: %v", kv)
	}
	return c
}

// person names someone, with id their name, and saves their usual if given.
func (e *env) person(id string, drink ...string) store.User {
	e.t.Helper()
	u := store.User{ID: id, DisplayName: &id, CreatedAt: store.At(e.now), LastActiveAt: store.At(e.now)}
	e.must(store.CreateUser(e.ctx, e.db, u))
	if len(drink) > 0 {
		e.must(store.UpsertSavedDrink(e.ctx, e.db, id, e.choice(drink...), nil, store.At(e.now)))
	}
	return u
}

// share shares the owner's everyday order, as POST /order/share did.
func (e *env) share(owner string, s sharing.Settings) *store.Order {
	e.t.Helper()
	var o *store.Order
	e.must(store.InTx(e.ctx, e.db, func(tx *sql.Tx) error {
		var err error
		if o, err = orders.OrderForWrite(e.ctx, tx, owner, nil, e.now); err != nil {
			return err
		}
		return sharing.Share(e.ctx, tx, o, s, e.now)
	}))
	return o
}

func (e *env) order(id int64) *store.Order {
	e.t.Helper()
	o, err := store.GetOrder(e.ctx, e.db, id)
	e.must(err)
	return o
}

func (e *env) items() []store.OrderItem {
	e.t.Helper()
	rows, err := e.db.Query(`SELECT ` + store.OrderItemColumns + ` FROM orderitem ORDER BY added_at`)
	e.must(err)
	defer rows.Close()
	var out []store.OrderItem
	for rows.Next() {
		i, err := store.ScanOrderItem(rows)
		e.must(err)
		out = append(out, i)
	}
	return out
}

func (e *env) userExists(id string) bool {
	e.t.Helper()
	_, found, err := store.GetUser(e.ctx, e.db, id)
	e.must(err)
	return found
}

func (e *env) saved(id string) *store.SavedDrink {
	e.t.Helper()
	d, err := store.GetSavedDrink(e.ctx, e.db, id)
	e.must(err)
	return d
}

func (e *env) guest(o *store.Order, key, name string, location *string, drink ...string) store.User {
	e.t.Helper()
	u, err := JoinAsGuest(e.ctx, e.db, o, key, name, e.choice(drink...), location, e.now)
	if err != nil {
		e.t.Fatalf("%s joining: %v", name, err)
	}
	return u
}

func (e *env) state(o *store.Order) string {
	e.t.Helper()
	fresh := e.order(o.ID)
	n, err := DrinkCount(e.ctx, e.db, fresh)
	e.must(err)
	return State(fresh, n, e.now)
}

func refusedFor(t *testing.T, err error, want string) {
	t.Helper()
	if got, ok := RefusedReason(err); !ok || got != want {
		t.Fatalf("refused %q (%v), want %q", got, err, want)
	}
}

func strp(s string) *string { return &s }

// ---- J3, J3b, J4, J4b: adding a drink ---------------------------------------

func TestSomeoneWithAUsualJoinsInOneTap(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white", "milk", "oat")
	priya := e.person("priya", "base_id", "latte", "milk", "oat")
	o := e.share("sarah", sharing.Settings{})
	e.must(JoinAsSelf(e.ctx, e.db, o, priya, CleanLocation(" Theatre  3 "), nil, false, e.now))
	items := e.items()
	if len(items) != 1 {
		t.Fatalf("%d lines", len(items))
	}
	i := items[0]
	if i.JoinedBy == nil || *i.JoinedBy != "priya" || i.TargetUserID != "priya" || i.Location == nil ||
		*i.Location != "Theatre 3" || i.BaseID != nil {
		t.Fatalf("line %+v", i)
	}
	if n, _ := DrinkCount(e.ctx, e.db, o); n != 2 {
		t.Fatalf("%d drinks", n)
	}
	// Joining again is refused: the line is already there.
	refusedFor(t, JoinAsSelf(e.ctx, e.db, o, priya, nil, nil, false, e.now), "already")
}

func TestAOneOffDrinkLeavesTheUsualAloneAndReachesTheTill(t *testing.T) {
	e := newEnv(t)
	sarah := e.person("sarah", "base_id", "flat_white", "milk", "oat")
	priya := e.person("priya", "base_id", "latte", "size", "small")
	o := e.share("sarah", sharing.Settings{})
	long := e.choice("base_id", "long_black")
	e.must(JoinAsSelf(e.ctx, e.db, o, priya, nil, &long, false, e.now))
	view, err := orders.Load(e.ctx, e.db, sarah, nil, e.now)
	e.must(err)
	till := orders.TillSummary(view.Rows)
	if !slices.Contains(till, "1x long black") || slices.ContainsFunc(till, func(l string) bool { return l == "1x latte" }) {
		t.Fatalf("till %v", till)
	}
	if e.saved("priya").BaseID != "latte" {
		t.Fatal("the usual changed")
	}
}

func TestAOneOffCanBeSavedAsTheUsual(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	priya := e.person("priya", "base_id", "latte")
	o := e.share("sarah", sharing.Settings{})
	piccolo := e.choice("base_id", "piccolo")
	e.must(JoinAsSelf(e.ctx, e.db, o, priya, nil, &piccolo, true, e.now))
	if e.saved("priya").BaseID != "piccolo" {
		t.Fatal("the usual was not saved")
	}
	if e.items()[0].BaseID != nil {
		t.Fatal("the line does not follow the usual")
	}
}

func TestSomeoneWithNoUsualMustChooseADrink(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	ben := e.person("ben")
	o := e.share("sarah", sharing.Settings{})
	refusedFor(t, JoinAsSelf(e.ctx, e.db, o, ben, nil, nil, false, e.now), "no_drink")
	if len(e.items()) != 0 {
		t.Fatal("a line was added")
	}
}

func TestAGuestJoinsWithANameAndADrink(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	key := NewJoinerID()
	tom := e.guest(o, key, "Tom", nil, "base_id", "long_black")
	// A guest is a one-off person, the buyer's for clean-up, never on the
	// roster.
	if !tom.OneOff || tom.CreatedBy == nil || *tom.CreatedBy != "sarah" || tom.Name() != "Tom" {
		t.Fatalf("guest %+v", tom)
	}
	roster, err := store.RosterWithDrinks(e.ctx, e.db, "sarah")
	e.must(err)
	for _, r := range roster {
		if r.ID == tom.ID {
			t.Fatal("the guest is on the roster")
		}
	}
	i := e.items()[0]
	if i.JoinedBy == nil || *i.JoinedBy != key || i.TargetUserID != tom.ID {
		t.Fatalf("line %+v", i)
	}
	if e.saved(tom.ID).BaseID != "long_black" {
		t.Fatal("no drink")
	}
}

func TestAGuestSubmittingTwiceAddsOneDrink(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	key := NewJoinerID()
	first := e.guest(o, key, "Tom", nil, "base_id", "latte")
	second := e.guest(o, key, "Tom", nil, "base_id", "latte")
	if len(e.items()) != 1 || first.ID != second.ID {
		t.Fatalf("%d lines; %s, %s", len(e.items()), first.ID, second.ID)
	}
}

func TestAGuestsFirstDrinkIsTheirOwnAndTheNextAColleagues(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	key := NewJoinerID()
	tom := e.guest(o, key, "Tom", nil, "base_id", "latte")
	e.now = e.now.Add(time.Second)
	ben := e.guest(o, key, "Ben", nil, "base_id", "piccolo")
	lines, err := OwnLines(e.ctx, e.db, o, Joiner{JoinerID: key, SelfID: tom.ID})
	e.must(err)
	if len(lines) != 2 || lines[0].Person.ID != tom.ID || !lines[0].IsSelf || lines[1].Person.ID != ben.ID ||
		lines[1].IsSelf {
		t.Fatalf("lines %+v", lines)
	}
}

// ---- J5, J6, J7: arriving too late -------------------------------------------

func TestClosedFullAndFinishedOrdersTurnJoinersAway(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	priya := e.person("priya", "base_id", "latte")
	o := e.share("sarah", sharing.Settings{MaxDrinks: "1"})
	if s := e.state(o); s != Full {
		t.Fatalf("state %s", s)
	}
	refusedFor(t, JoinAsSelf(e.ctx, e.db, o, priya, nil, nil, false, e.now), Full)
	e.must(sharing.SetMaxDrinks(e.ctx, e.db, o, "8"))
	e.must(sharing.CloseJoins(e.ctx, e.db, o, e.now))
	if s := e.state(o); s != Closed {
		t.Fatalf("state %s", s)
	}
	refusedFor(t, JoinAsSelf(e.ctx, e.db, o, priya, nil, nil, false, e.now), Closed)
	e.must(orders.Clear(e.ctx, e.db, "sarah", nil, e.now))
	if s := e.state(o); s != Finished {
		t.Fatalf("state %s", s)
	}
	refusedFor(t, JoinAsSelf(e.ctx, e.db, o, priya, nil, nil, false, e.now), Finished)
	// Priya never joined, so a finished order is not found for her device.
	if found, err := FindOrderByCode(e.ctx, e.db, *o.Code, e.now, nil); err != nil || found != nil {
		t.Fatalf("found %v (%v)", found, err)
	}
}

func TestAJoinerInAFullOrderIsNotToldItIsClosed(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{MaxDrinks: "2"})
	e.guest(o, NewJoinerID(), "Tom", nil, "base_id", "latte")
	if s := e.state(o); s != Full {
		t.Fatalf("state %s", s)
	}
	// The window is still open, so their line can still be changed.
	if !LinesEditable(e.order(o.ID), e.now) {
		t.Fatal("lines locked in a full order")
	}
}

// ---- J8, J9, J10: in the order ---------------------------------------------

func TestAJoinerCanAddOneDrinkForAColleagueAndNoMore(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	priya := e.person("priya", "base_id", "latte")
	o := e.share("sarah", sharing.Settings{})
	e.must(JoinAsSelf(e.ctx, e.db, o, priya, nil, nil, false, e.now))
	e.guest(o, "priya", "Ben", nil, "base_id", "piccolo")
	_, err := JoinAsGuest(e.ctx, e.db, o, "priya", "Cy", e.choice("base_id", "latte"), nil, e.now)
	refusedFor(t, err, "joiner_max")
	if n := len(e.items()); n != 2 {
		t.Fatalf("%d lines", n)
	}
}

func TestAJoinerCanChangeTheirLocationAndRemoveTheirDrink(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	key := NewJoinerID()
	tom := e.guest(o, key, "Tom", nil, "base_id", "latte")
	j := Joiner{JoinerID: key, SelfID: tom.ID}
	if ok, err := SetLineLocation(e.ctx, e.db, o, j, tom.ID, CleanLocation("Tearoom"), e.now); !ok || err != nil {
		t.Fatalf("moved: %v, %v", ok, err)
	}
	if l := e.items()[0].Location; l == nil || *l != "Tearoom" {
		t.Fatalf("location %v", l)
	}
	if ok, err := RemoveLine(e.ctx, e.db, o, j, tom.ID, e.now); !ok || err != nil {
		t.Fatalf("removed: %v, %v", ok, err)
	}
	if len(e.items()) != 0 || e.userExists(tom.ID) {
		t.Fatal("the line or the guest survived")
	}
}

func TestALockedOrderKeepsTheDrinkAndFreezesIt(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	priya := e.person("priya", "base_id", "latte")
	o := e.share("sarah", sharing.Settings{})
	e.must(JoinAsSelf(e.ctx, e.db, o, priya, nil, nil, false, e.now))
	e.must(sharing.CloseJoins(e.ctx, e.db, o, e.now))
	o = e.order(o.ID)
	if LinesEditable(o, e.now) {
		t.Fatal("lines still editable")
	}
	j := Joiner{User: &priya}
	if ok, _ := RemoveLine(e.ctx, e.db, o, j, "priya", e.now); ok {
		t.Fatal("removed from a locked order")
	}
	long := e.choice("base_id", "long_black")
	if ok, _ := SetLineDrink(e.ctx, e.db, o, j, "priya", &long, e.now); ok {
		t.Fatal("changed in a locked order")
	}
	if len(e.items()) != 1 {
		t.Fatal("the drink went")
	}
}

func TestSomeoneTheBuyerAlreadyAddedCanChangeToAOneOff(t *testing.T) {
	e := newEnv(t)
	priya := e.person("priya", "base_id", "latte")
	e.person("sarah", "base_id", "flat_white")
	e.must(orders.Add(e.ctx, e.db, "sarah", "priya", nil, e.now))
	o := e.share("sarah", sharing.Settings{})
	refusedFor(t, JoinAsSelf(e.ctx, e.db, o, priya, nil, nil, false, e.now), "already")
	// Their own line, however it got there, is theirs to change.
	lines, err := OwnLines(e.ctx, e.db, o, Joiner{User: &priya})
	e.must(err)
	if len(lines) != 1 || !lines[0].IsSelf {
		t.Fatalf("lines %+v", lines)
	}
	piccolo := e.choice("base_id", "piccolo")
	if ok, err := SetLineDrink(e.ctx, e.db, o, Joiner{User: &priya}, "priya", &piccolo, e.now); !ok || err != nil {
		t.Fatalf("changed: %v, %v", ok, err)
	}
	items := e.items()
	if len(items) != 1 || items[0].BaseID == nil || *items[0].BaseID != "piccolo" {
		t.Fatalf("lines %+v", items)
	}
	// And back to the usual.
	if ok, _ := SetLineDrink(e.ctx, e.db, o, Joiner{User: &priya}, "priya", nil, e.now); !ok ||
		e.items()[0].BaseID != nil {
		t.Fatal("not back to the usual")
	}
}

func TestAnotherDevicesLinesCannotBeTouched(t *testing.T) {
	// Python's test_a_forged_join_cookie_grants_nothing: a device that did
	// not add the line, here a different joiner id, changes nothing.
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	tom := e.guest(o, NewJoinerID(), "Tom", nil, "base_id", "latte")
	mallory := Joiner{JoinerID: NewJoinerID()}
	if ok, _ := RemoveLine(e.ctx, e.db, o, mallory, tom.ID, e.now); ok {
		t.Fatal("removed")
	}
	if ok, _ := SetGuestDrink(e.ctx, e.db, o, mallory, tom.ID, e.choice("base_id", "espresso"), e.now); ok {
		t.Fatal("changed")
	}
	if ok, _ := RemoveLine(e.ctx, e.db, o, Joiner{}, tom.ID, e.now); ok {
		t.Fatal("removed by nobody")
	}
	if len(e.items()) != 1 || e.saved(tom.ID).BaseID != "latte" {
		t.Fatal("the line changed")
	}
}

func TestAGuestsColleagueStaysTheColleaguesAfterTheGuestLeaves(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	key := NewJoinerID()
	tom := e.guest(o, key, "Tom", nil, "base_id", "latte")
	e.now = e.now.Add(time.Second)
	ben := e.guest(o, key, "Ben", nil, "base_id", "piccolo")
	j := Joiner{JoinerID: key, SelfID: tom.ID}
	if ok, err := RemoveLine(e.ctx, e.db, o, j, tom.ID, e.now); !ok || err != nil {
		t.Fatalf("removed: %v, %v", ok, err)
	}
	lines, err := OwnLines(e.ctx, e.db, o, j)
	e.must(err)
	if len(lines) != 1 || lines[0].Person.ID != ben.ID || lines[0].IsSelf {
		t.Fatalf("lines %+v", lines)
	}
}

func TestAGuestChangesTheirOwnDrinkAndAColleagues(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	key := NewJoinerID()
	tom := e.guest(o, key, "Tom", nil, "base_id", "latte")
	e.now = e.now.Add(time.Second)
	ben := e.guest(o, key, "Ben", nil, "base_id", "piccolo")
	j := Joiner{JoinerID: key, SelfID: tom.ID}
	for id, base := range map[string]string{tom.ID: "flat_white", ben.ID: "long_black"} {
		if ok, err := SetGuestDrink(e.ctx, e.db, o, j, id, e.choice("base_id", base), e.now); !ok || err != nil {
			t.Fatalf("changed: %v, %v", ok, err)
		}
		if got := e.saved(id).BaseID; got != base {
			t.Fatalf("%s has %s", id, got)
		}
	}
	// A guest's drink is their own; the line still follows it.
	if e.items()[0].BaseID != nil {
		t.Fatal("the line has a one-off")
	}
}

func TestAnOrderWideLocationReplacesTheField(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{Location: strp("Seminar room 2"), Name: strp("Tuesday education meeting")})
	key := NewJoinerID()
	tom := e.guest(o, key, "Tom", CleanLocation("Elsewhere"), "base_id", "latte")
	if l := e.items()[0].Location; l != nil {
		t.Fatalf("location %q", *l)
	}
	if ok, _ := SetLineLocation(e.ctx, e.db, o, Joiner{JoinerID: key}, tom.ID, CleanLocation("Elsewhere"), e.now); ok {
		t.Fatal("a line's location was set on an order with its own")
	}
}

func TestLocationsAreSuggestedByUseWithoutAnyLinkToPeople(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	for i, place := range []string{"Tearoom", "tearoom", "PACU"} {
		e.guest(o, NewJoinerID(), "G"+string(rune('0'+i)), CleanLocation(place), "base_id", "latte")
	}
	places, err := SuggestedPlaces(e.ctx, e.db, e.now)
	e.must(err)
	if !slices.Equal(places, []string{"tearoom", "PACU"}) {
		t.Fatalf("places %v", places)
	}
	rows, err := e.db.Query(`SELECT ` + store.PlaceNameColumns + ` FROM placename`)
	e.must(err)
	defer rows.Close()
	uses := map[string]int{}
	for rows.Next() {
		p, err := store.ScanPlaceName(rows)
		e.must(err)
		uses[p.Key] = p.Uses
	}
	if len(uses) != 2 || uses["tearoom"] != 2 || uses["pacu"] != 1 {
		t.Fatalf("uses %v", uses)
	}
	var cols []string
	crows, err := e.db.Query(`SELECT name FROM pragma_table_info('placename') ORDER BY cid`)
	e.must(err)
	defer crows.Close()
	for crows.Next() {
		var c string
		e.must(crows.Scan(&c))
		cols = append(cols, c)
	}
	slices.Sort(cols)
	if !slices.Equal(cols, []string{"key", "last_used_at", "name", "uses"}) {
		t.Fatalf("columns %v", cols)
	}
}

func TestClearingTheOrderLogsOneOffDrinksAndDeletesGuests(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	priya := e.person("priya", "base_id", "latte")
	o := e.share("sarah", sharing.Settings{})
	piccolo := e.choice("base_id", "piccolo")
	e.must(JoinAsSelf(e.ctx, e.db, o, priya, nil, &piccolo, false, e.now))
	tom := e.guest(o, NewJoinerID(), "Tom", nil, "base_id", "long_black")
	e.must(orders.Clear(e.ctx, e.db, "sarah", nil, e.now))
	rows, err := e.db.Query(`SELECT base_id FROM rounddrink ORDER BY base_id`)
	e.must(err)
	defer rows.Close()
	var bases []string
	for rows.Next() {
		var b string
		e.must(rows.Scan(&b))
		bases = append(bases, b)
	}
	if !slices.Equal(bases, []string{"flat_white", "long_black", "piccolo"}) {
		t.Fatalf("bases %v", bases)
	}
	if e.userExists(tom.ID) {
		t.Fatal("the guest survived")
	}
}

// ---- the buyer's updates ------------------------------------------------------

func TestOrderedClosesJoinsAndLocksLines(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	late := e.person("late", "base_id", "latte")
	o := e.share("sarah", sharing.Settings{})
	key := NewJoinerID()
	tom := e.guest(o, key, "Tom", nil, "base_id", "latte")
	if ok, err := sharing.SendUpdate(e.ctx, e.db, o, store.StatusOrdered, strp("About ten minutes"), e.now); !ok ||
		err != nil {
		t.Fatalf("ordered: %v, %v", ok, err)
	}
	o = e.order(o.ID)
	if LinesEditable(o, e.now) || e.state(o) != Closed {
		t.Fatal("still open")
	}
	if ok, _ := RemoveLine(e.ctx, e.db, o, Joiner{JoinerID: key, SelfID: tom.ID}, tom.ID, e.now); ok {
		t.Fatal("removed after ordering")
	}
	refusedFor(t, JoinAsSelf(e.ctx, e.db, o, late, nil, nil, false, e.now), Closed)
	// On the way replaces the message; going back to Ordered is refused.
	if ok, _ := sharing.SendUpdate(e.ctx, e.db, o, store.StatusOnTheWay, nil, e.now); !ok {
		t.Fatal("on the way refused")
	}
	if ok, _ := sharing.SendUpdate(e.ctx, e.db, o, store.StatusOrdered, strp("Back?"), e.now); ok {
		t.Fatal("went back to ordered")
	}
	if o = e.order(o.ID); o.Status != store.StatusOnTheWay || o.StatusMessage != nil {
		t.Fatalf("status %s, message %v", o.Status, o.StatusMessage)
	}
}

func TestReadyCompletesTheOrderAndKeepsItsLines(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	tom := e.guest(o, NewJoinerID(), "Tom", CleanLocation("Theatre 3"), "base_id", "latte")
	if ok, err := sharing.SendUpdate(e.ctx, e.db, o, store.StatusReady, strp("On the bench in the tearoom."),
		e.now); !ok || err != nil {
		t.Fatalf("ready: %v, %v", ok, err)
	}
	o = e.order(o.ID)
	if o.Status != store.StatusReady || o.ClosedAt.IsZero() || e.state(o) != Finished {
		t.Fatalf("order %+v", o)
	}
	var count int
	e.must(e.db.QueryRow(`SELECT drink_count FROM round`).Scan(&count))
	if count != 2 || !e.userExists(tom.ID) || len(e.items()) != 1 {
		t.Fatalf("round of %d; lines %d", count, len(e.items()))
	}
	// The joiner's device finds it for a while, as finished; others never.
	known := map[string]bool{OrderKey(o): true}
	if found, _ := FindOrderByCode(e.ctx, e.db, *o.Code, e.now, known); found == nil || found.ID != o.ID {
		t.Fatal("the joiner's device lost the order")
	}
	if found, _ := FindOrderByCode(e.ctx, e.db, *o.Code, e.now, nil); found != nil {
		t.Fatal("a stranger found the order")
	}
	// After an hour the joiner is told the order has finished (J7).
	if !RecentlyClosed(o, e.now.Add(30*time.Minute)) || RecentlyClosed(o, e.now.Add(90*time.Minute)) {
		t.Fatal("RecentlyClosed")
	}
}

func TestReadyOrdersLinesAndGuestsArePrunedWithTheOrder(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	e.person("amy", "base_id", "latte")
	o := e.share("sarah", sharing.Settings{})
	tom := e.guest(o, NewJoinerID(), "Tom", nil, "base_id", "latte")
	_, err := sharing.SendUpdate(e.ctx, e.db, o, store.StatusReady, nil, e.now)
	e.must(err)
	// Pruning rides along with an expiry, so Amy's order gives it one.
	e.must(orders.Add(e.ctx, e.db, "amy", "sarah", nil, e.now))
	closed, err := orders.PurgeAllExpired(e.ctx, e.db, e.now.Add(48*time.Hour))
	if err != nil || closed != 1 {
		t.Fatalf("closed %d, %v", closed, err)
	}
	if e.userExists(tom.ID) || len(e.items()) != 0 {
		t.Fatal("the guest or the lines survived")
	}
	rows, err := e.db.Query(`SELECT status FROM grouporder`)
	e.must(err)
	defer rows.Close()
	var statuses []string
	for rows.Next() {
		var s string
		e.must(rows.Scan(&s))
		statuses = append(statuses, s)
	}
	if !slices.Equal(statuses, []string{store.StatusExpired}) {
		t.Fatalf("statuses %v", statuses)
	}
}

func TestACancelledOrderIsExplainedForAnHourThenFinished(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	e.guest(o, NewJoinerID(), "Tom", nil, "base_id", "latte")
	e.must(orders.Clear(e.ctx, e.db, "sarah", nil, e.now))
	o = e.order(o.ID)
	if o.Status != store.StatusCancelled || !RecentlyClosed(o, e.now) || RecentlyClosed(o, e.now.Add(2*time.Hour)) {
		t.Fatalf("order %+v", o)
	}
}

func TestAUsualDrinkIsFixedWhenTheBuyerOrders(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	ben := e.person("ben", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	e.must(JoinAsSelf(e.ctx, e.db, o, ben, nil, nil, false, e.now))
	_, err := sharing.SendUpdate(e.ctx, e.db, o, store.StatusOrdered, nil, e.now)
	e.must(err)
	e.must(store.UpsertSavedDrink(e.ctx, e.db, "ben", e.choice("base_id", "long_black"), nil, store.At(e.now)))
	i := e.items()[0]
	if !i.DrinkFixed || orders.LineFor(orders.LineDrink(i, e.saved("ben"))) != "flat white" {
		t.Fatalf("line %+v", i)
	}
	_, err = sharing.SendUpdate(e.ctx, e.db, e.order(o.ID), store.StatusReady, nil, e.now)
	e.must(err)
	var n int
	e.must(e.db.QueryRow(`SELECT count(*) FROM rounddrink WHERE base_id = 'flat_white'`).Scan(&n))
	if n != 2 {
		t.Fatalf("%d flat whites", n)
	}
}

func TestLockingKeepsTheNameOfADrinkTheJoinerNamed(t *testing.T) {
	e := newEnv(t)
	sarah := e.person("sarah", "base_id", "flat_white")
	priya := e.person("priya", "base_id", "other", "drink_name", "Lemon, lime and bitters")
	o := e.share("sarah", sharing.Settings{})
	e.must(JoinAsSelf(e.ctx, e.db, o, priya, nil, nil, false, e.now))
	e.must(sharing.CloseJoins(e.ctx, e.db, o, e.now))
	e.must(store.UpsertSavedDrink(e.ctx, e.db, "priya", e.choice("base_id", "other", "drink_name", "Kombucha"), nil,
		store.At(e.now)))
	view, err := orders.Load(e.ctx, e.db, sarah, nil, e.now)
	e.must(err)
	if till := orders.TillSummary(view.Rows); !slices.Contains(till, "1x Lemon, lime and bitters") {
		t.Fatalf("till %v", till)
	}
}

func TestAStaleRemoveLeavesAReadyOrdersGuestAlone(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	tom := e.guest(o, NewJoinerID(), "Tom", nil, "base_id", "latte")
	_, err := sharing.SendUpdate(e.ctx, e.db, o, store.StatusReady, nil, e.now)
	e.must(err)
	e.must(orders.Remove(e.ctx, e.db, "sarah", tom.ID, nil, e.now))
	if len(e.items()) != 1 || !e.userExists(tom.ID) {
		t.Fatal("a stale remove changed a ready order")
	}
}

// ---- codes and stopping sharing ------------------------------------------------

func TestReplacingTheCodeKeepsJoinersOnTheirPage(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	e.guest(o, NewJoinerID(), "Tom", nil, "base_id", "latte")
	old := *o.Code
	e.must(sharing.ReplaceCode(e.ctx, e.db, o))
	known := map[string]bool{OrderKey(o): true}
	if found, _ := FindOrderByCode(e.ctx, e.db, old, e.now, known); found == nil || found.ID != o.ID {
		t.Fatal("the joiner lost the order")
	}
	// Newcomers need the new code.
	if found, _ := FindOrderByCode(e.ctx, e.db, old, e.now, nil); found != nil {
		t.Fatal("the old code still finds the order")
	}
	if found, _ := FindOrderByCode(e.ctx, e.db, *o.Code, e.now, nil); found == nil || found.ID != o.ID {
		t.Fatal("the new code finds nothing")
	}
	// And after the buyer cancels, the joiner on the old code is still told.
	e.must(orders.Clear(e.ctx, e.db, "sarah", nil, e.now))
	if found, _ := FindOrderByCode(e.ctx, e.db, old, e.now, known); found == nil ||
		found.Status != store.StatusCancelled {
		t.Fatalf("found %+v", found)
	}
}

func TestAJoinKeyForAnEarlierOrderWithTheSameIDIsIgnored(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "flat_white")
	o := e.share("sarah", sharing.Settings{})
	stale := *o
	stale.CreatedAt = store.At(o.CreatedAt.Add(-72 * time.Hour))
	if OrderKey(&stale) == OrderKey(o) {
		t.Fatal("an earlier order with the same id has the same key")
	}
	c := Cookie{Orders: map[string]string{OrderKey(&stale): "g_old"}}
	if c.JoinerFor(o) != "" {
		t.Fatal("the stale key names a joiner in the new order")
	}
}

func TestStoppingSharingBeforeAnyoneJoinsTakesTheOrderBackToPrivate(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "latte")
	o := e.share("sarah", sharing.Settings{Name: strp("Morning run"), Location: strp("Tearoom"), MaxDrinks: "5"})
	code := *o.Code
	if ok, err := StopSharing(e.ctx, e.db, o); !ok || err != nil {
		t.Fatalf("stopped: %v, %v", ok, err)
	}
	o = e.order(o.ID)
	if o.Code != nil || o.PreviousCode != nil || !o.JoinsCloseAt.IsZero() || o.Name != nil || o.Location != nil ||
		o.MaxDrinks != store.DefaultMaxDrinks || o.Status != store.StatusOpen {
		t.Fatalf("order %+v", o)
	}
	if found, _ := FindOrderByCode(e.ctx, e.db, code, e.now, map[string]bool{OrderKey(o): true}); found != nil {
		t.Fatal("the code still finds the order")
	}
}

func TestStoppingSharingAfterJoinsRemovesTheirDrinks(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "latte")
	e.person("ann", "base_id", "latte")
	e.must(orders.Add(e.ctx, e.db, "sarah", "ann", nil, e.now))
	o := e.share("sarah", sharing.Settings{})
	tom := e.guest(o, NewJoinerID(), "Tom", nil, "base_id", "latte")
	code := *o.Code
	if ok, err := StopSharing(e.ctx, e.db, o); !ok || err != nil {
		t.Fatalf("stopped: %v, %v", ok, err)
	}
	// The buyer's own lines stay; the guest goes with their drink.
	items := e.items()
	if len(items) != 1 || items[0].TargetUserID != "ann" || e.userExists(tom.ID) {
		t.Fatalf("lines %+v", items)
	}
	// Tom's device still finds the order through the previous code.
	o = e.order(o.ID)
	if o.PreviousCode == nil || *o.PreviousCode != code {
		t.Fatalf("previous code %v", o.PreviousCode)
	}
	if found, _ := FindOrderByCode(e.ctx, e.db, code, e.now, map[string]bool{OrderKey(o): true}); found == nil {
		t.Fatal("Tom's device lost the order")
	}
}

func TestAnAdvanceOrderCannotStopSharing(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "latte")
	o := &store.Order{OwnerID: "sarah", Kind: store.KindAdvance, Status: store.StatusOpen, CreatedAt: store.At(e.now),
		MaxDrinks: store.DefaultMaxDrinks}
	e.must(store.InsertOrder(e.ctx, e.db, o))
	e.must(sharing.Share(e.ctx, e.db, o, sharing.Settings{ClosesAt: e.now.Add(24 * time.Hour), Name: strp("Later")}, e.now))
	if ok, err := StopSharing(e.ctx, e.db, o); ok || err != nil {
		t.Fatalf("stopped: %v, %v", ok, err)
	}
	if e.order(o.ID).Code == nil {
		t.Fatal("the code went")
	}
}

func TestDrinkCountLeavesOutAnOwnerWhoOptedOut(t *testing.T) {
	e := newEnv(t)
	e.person("sarah", "base_id", "latte")
	e.person("ann", "base_id", "latte")
	e.person("nodrink")
	e.must(orders.Add(e.ctx, e.db, "sarah", "ann", nil, e.now))
	e.must(orders.Add(e.ctx, e.db, "sarah", "nodrink", nil, e.now))
	o := e.share("sarah", sharing.Settings{})
	if n, _ := DrinkCount(e.ctx, e.db, o); n != 2 {
		t.Fatalf("%d drinks", n)
	}
	e.must(orders.Remove(e.ctx, e.db, "sarah", "sarah", nil, e.now))
	if n, _ := DrinkCount(e.ctx, e.db, e.order(o.ID)); n != 1 {
		t.Fatalf("%d drinks after opting out", n)
	}
}

func TestTooManyUnknownCodesAreRefusedForAMinute(t *testing.T) {
	now := time.Now()
	c := NewCodeAttempts(func() time.Time { return now })
	for range AttemptLimit - 1 {
		c.Miss("10.0.0.1")
	}
	if c.Blocked("10.0.0.1") {
		t.Fatal("blocked too soon")
	}
	c.Miss("10.0.0.1")
	if !c.Blocked("10.0.0.1") || c.Blocked("10.0.0.2") {
		t.Fatal("not blocked, or another address blocked")
	}
	now = now.Add(AttemptWindow + time.Second)
	if c.Blocked("10.0.0.1") {
		t.Fatal("still blocked after a minute")
	}
}
