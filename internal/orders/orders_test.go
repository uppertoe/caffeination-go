package orders

// The till summary, the round log, order expiry and line_drink, ported from
// the Python app's tests/test_till_summary.py, test_rounds.py, the expiry
// tests in test_sharing.py and test_joining.py, and line_drink from
// drinks.py. The Python round tests went through the routes; here the same
// steps call this package, with the clock passed in.

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/store"
)

// ---- the till summary (test_till_summary.py) --------------------------------

func strp(s string) *string { return &s }

// row is a person's line as the order section builds it: a latte, small,
// full cream, unless overridden.
func row(name string, change func(*store.Drink)) Row {
	d := store.Drink{BaseID: "latte", Temp: "hot", Size: strp("small"), Milk: strp("full_cream"),
		Strength: "regular", Sweetener: "none"}
	if change != nil {
		change(&d)
	}
	return Row{User: store.User{ID: name, DisplayName: &name}, Drink: &d, Line: LineFor(&d)}
}

func TestSummaryCollapsesTwoIdenticalDrinks(t *testing.T) {
	got := TillSummary([]Row{row("Alice", nil), row("Bob", nil)})
	if !slices.Equal(got, []string{"2x latte"}) {
		t.Fatal(got)
	}
}

func TestSummaryDoesNotCollapseWhenSizeDiffers(t *testing.T) {
	// small is the default and isn't spelled out; large is.
	got := TillSummary([]Row{row("Alice", nil), row("Bob", func(d *store.Drink) { d.Size = strp("large") })})
	slices.Sort(got)
	if !slices.Equal(got, []string{"1x large latte", "1x latte"}) {
		t.Fatal(got)
	}
}

func TestSummaryDoesNotCollapseWhenMilkDiffers(t *testing.T) {
	got := TillSummary([]Row{row("Alice", func(d *store.Drink) { d.Milk = strp("oat") }), row("Bob", nil)})
	slices.Sort(got)
	if !slices.Equal(got, []string{"1x latte", "1x oat latte"}) {
		t.Fatal(got)
	}
}

func TestSummaryKeepsNotesDrinksStandalone(t *testing.T) {
	notes := func(d *store.Drink) { d.Notes = strp("extra hot") }
	got := TillSummary([]Row{row("Alice", nil), row("Bob", notes), row("Cat", notes)})
	// Bob shares Alice's options but has notes, so stands alone; Bob and Cat
	// share notes, but notes never merge.
	if !slices.Contains(got, "1x latte") {
		t.Fatal(got)
	}
	n := 0
	for _, l := range got {
		if l == "1x latte (extra hot)" {
			n++
		}
	}
	if n != 2 {
		t.Fatal(got)
	}
}

func TestSummarySkipsRowsWithoutSavedDrink(t *testing.T) {
	nobody := Row{User: store.User{ID: "x", DisplayName: strp("Nobody")}, Line: "-"}
	if got := TillSummary([]Row{nobody, row("Alice", nil)}); !slices.Equal(got, []string{"1x latte"}) {
		t.Fatal(got)
	}
}

func TestSummaryOrdersGroupsByFirstSeen(t *testing.T) {
	espresso := func(d *store.Drink) { d.BaseID, d.Size, d.Milk = "espresso", nil, nil }
	got := TillSummary([]Row{row("Alice", nil), row("Bob", espresso), row("Cat", nil)})
	if !slices.Equal(got, []string{"2x latte", "1x espresso"}) {
		t.Fatal(got)
	}
}

// ---- line_drink (drinks.py) -------------------------------------------------

func TestLineDrinkIsTheOneOffOrElseTheUsual(t *testing.T) {
	usual := &store.SavedDrink{UserID: "p", Drink: store.Drink{BaseID: "latte", Temp: "hot", Size: strp("small"),
		Milk: strp("oat"), Strength: "regular", Sweetener: "none"}}
	plain := store.OrderItem{OrderID: 1, TargetUserID: "p"}
	if d := LineDrink(plain, usual); d == nil || LineFor(d) != "oat latte" {
		t.Fatalf("usual: %+v", d)
	}
	if d := LineDrink(plain, nil); d != nil || LineFor(d) != "(no drink saved yet)" {
		t.Fatalf("none: %+v", d)
	}
	yes := true
	oneOff := plain
	oneOff.BaseID, oneOff.Temp, oneOff.Strength, oneOff.Sweetener = strp("long_black"), strp("hot"), strp("regular"),
		strp("none")
	oneOff.OwnCup = &yes
	d := LineDrink(oneOff, usual)
	if d == nil || !d.OwnCup || LineFor(d) != "long black (own cup)" {
		t.Fatalf("one-off: %+v", d)
	}
	named := plain
	named.BaseID, named.Temp, named.Strength, named.Sweetener = strp("other"), strp("hot"), strp("regular"), strp("none")
	named.DrinkName = strp("Lemon, lime and bitters")
	if d := LineDrink(named, usual); LineFor(d) != "Lemon, lime and bitters" {
		t.Fatalf("named: %q", LineFor(d))
	}
}

// ---- expiry (test_sharing.py, test_joining.py) ------------------------------

func TestASharedOrderExpiresTwelveHoursAfterJoinsClose(t *testing.T) {
	now := time.Now().UTC()
	order := store.Order{OwnerID: "x", JoinsCloseAt: store.At(now.Add(24 * time.Hour))}
	// A first drink 13 hours ago would expire a private order...
	if !Expired(store.Order{OwnerID: "x"}, store.At(now.Add(-13*time.Hour)), now) {
		t.Error("a private order 13 hours old did not expire")
	}
	// ...but not one whose joins close tomorrow, nor until 12 hours after.
	if Expired(order, store.At(now.Add(-13*time.Hour)), now) {
		t.Error("expired before joins closed")
	}
	if Expired(order, store.Time{}, now.Add(35*time.Hour)) {
		t.Error("expired 11 hours after joins closed")
	}
	if !Expired(order, store.Time{}, now.Add(36*time.Hour)) {
		t.Error("not expired 12 hours after joins closed")
	}
}

func TestOrderingEarlyKeepsAnAdvanceOrderAliveUntilAfterItsClosingTime(t *testing.T) {
	now := time.Now().UTC()
	order := store.Order{OwnerID: "x", Kind: store.KindAdvance, Status: store.StatusOrdered, StatusAt: store.At(now),
		JoinsCloseAt: store.At(now.Add(18 * time.Hour))}
	if Expired(order, store.At(now), now.Add(20*time.Hour)) {
		t.Error("expired two hours after its closing time")
	}
	if !Expired(order, store.At(now), now.Add(31*time.Hour)) {
		t.Error("not expired 13 hours after its closing time")
	}
}

// ---- rounds (test_rounds.py) ------------------------------------------------

type env struct {
	t   *testing.T
	db  *sql.DB
	ctx context.Context
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &env{t: t, db: st.DB(), ctx: context.Background()}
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

// person names someone, with id their name, and saves their usual.
func (e *env) person(id string, at time.Time, drink ...string) store.User {
	e.t.Helper()
	u := store.User{ID: id, DisplayName: &id, CreatedAt: store.At(at), LastActiveAt: store.At(at)}
	if err := store.CreateUser(e.ctx, e.db, u); err != nil {
		e.t.Fatal(err)
	}
	if len(drink) > 0 {
		if err := store.UpsertSavedDrink(e.ctx, e.db, id, e.choice(drink...), nil, store.At(at)); err != nil {
			e.t.Fatal(err)
		}
	}
	return u
}

// oneOff is a one-off guest the owner creates and adds to their order, as
// POST /people with one_off did.
func (e *env) oneOff(owner, id string, at time.Time, drink ...string) {
	e.t.Helper()
	u := store.User{ID: id, DisplayName: &id, CreatedAt: store.At(at), CreatedBy: &owner, OneOff: true,
		LastActiveAt: store.At(at)}
	if err := store.CreateUser(e.ctx, e.db, u); err != nil {
		e.t.Fatal(err)
	}
	if err := store.UpsertSavedDrink(e.ctx, e.db, id, e.choice(drink...), &owner, store.At(at)); err != nil {
		e.t.Fatal(err)
	}
	e.must(Add(e.ctx, e.db, owner, id, nil, at))
}

func (e *env) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

type loggedDrink struct {
	baseID   string
	userID   *string
	milk     *string
	hasNotes bool
	guest    bool
}

func (e *env) rounds() ([]store.Round, []loggedDrink) {
	e.t.Helper()
	rows, err := e.db.Query(`SELECT ` + store.RoundColumns + ` FROM round ORDER BY id`)
	e.must(err)
	var rounds []store.Round
	for rows.Next() {
		r, err := store.ScanRound(rows)
		e.must(err)
		rounds = append(rounds, r)
	}
	rows.Close()
	rows, err = e.db.Query(`SELECT base_id, user_id, milk, has_notes, guest FROM rounddrink ORDER BY id`)
	e.must(err)
	defer rows.Close()
	var drinks []loggedDrink
	for rows.Next() {
		var d loggedDrink
		e.must(rows.Scan(&d.baseID, &d.userID, &d.milk, &d.hasNotes, &d.guest))
		drinks = append(drinks, d)
	}
	return rounds, drinks
}

func TestClearingAnOrderLogsItsDrinksLinkedToPeople(t *testing.T) {
	e := newEnv(t)
	now := time.Now().UTC()
	e.person("alice", now, "base_id", "latte", "size", "large", "milk", "oat", "notes", "extra hot please")
	e.person("me", now, "base_id", "espresso")
	e.must(Add(e.ctx, e.db, "me", "alice", nil, now))
	e.oneOff("me", "guest", now, "base_id", "piccolo")
	e.must(Clear(e.ctx, e.db, "me", nil, now))

	rounds, drinks := e.rounds()
	if len(rounds) != 1 || rounds[0].DrinkCount != 3 || rounds[0].OwnerID == nil || *rounds[0].OwnerID != "me" {
		t.Fatalf("rounds %+v", rounds)
	}
	byBase := map[string]loggedDrink{}
	for _, d := range drinks {
		byBase[d.baseID] = d
	}
	if l := byBase["latte"]; l.userID == nil || *l.userID != "alice" || l.milk == nil || *l.milk != "oat" || !l.hasNotes {
		t.Errorf("latte %+v", l)
	}
	if es := byBase["espresso"]; es.userID == nil || *es.userID != "me" {
		t.Errorf("espresso %+v", es)
	}
	// The guest is deleted with the order, so their drink keeps no link.
	if p := byBase["piccolo"]; !p.guest || p.userID != nil {
		t.Errorf("piccolo %+v", p)
	}
	// The notes themselves are never logged.
	var n int
	e.must(e.db.QueryRow(`SELECT count(*) FROM pragma_table_info('rounddrink') WHERE name = 'notes'`).Scan(&n))
	if n != 0 {
		t.Error("the round log has a notes column")
	}
}

func TestPlacedAtIsTheExactTimeOfTheLastAddition(t *testing.T) {
	e := newEnv(t)
	start := time.Now().UTC().Truncate(time.Microsecond)
	e.person("alice", start, "base_id", "latte")
	e.person("me", start, "base_id", "espresso")
	added := start.Add(time.Minute)
	e.must(Add(e.ctx, e.db, "me", "alice", nil, added))
	e.must(Clear(e.ctx, e.db, "me", nil, added.Add(time.Hour)))
	rounds, _ := e.rounds()
	if len(rounds) != 1 || !rounds[0].PlacedAt.Equal(added) {
		t.Fatalf("placed at %v, added %v", rounds, added)
	}
}

func TestDeletingYourselfDetachesYourRoundsAndDeletesYourHistory(t *testing.T) {
	e := newEnv(t)
	now := time.Now().UTC()
	e.person("alice", now, "base_id", "latte")
	e.person("me", now, "base_id", "espresso")
	e.must(Add(e.ctx, e.db, "me", "alice", nil, now))
	e.must(Clear(e.ctx, e.db, "me", nil, now))
	e.must(DeleteUser(e.ctx, e.db, "alice", now))
	_, drinks := e.rounds()
	if len(drinks) != 2 {
		t.Fatalf("drinks %+v", drinks)
	}
	for _, d := range drinks {
		if d.userID != nil && *d.userID == "alice" {
			t.Fatal("a drink still names Alice")
		}
	}
	var n int
	e.must(e.db.QueryRow(`SELECT count(*) FROM drinkchange WHERE user_id = 'alice'`).Scan(&n))
	if n != 0 {
		t.Fatalf("%d history rows for Alice", n)
	}
}

func TestAnOwnerAloneIsNotARound(t *testing.T) {
	e := newEnv(t)
	now := time.Now().UTC()
	e.person("me", now, "base_id", "latte")
	e.must(Clear(e.ctx, e.db, "me", nil, now))
	if rounds, drinks := e.rounds(); len(rounds) != 0 || len(drinks) != 0 {
		t.Fatalf("%+v %+v", rounds, drinks)
	}
}

func TestAnOwnerWhoOptedOutIsLeftOutOfTheRound(t *testing.T) {
	e := newEnv(t)
	now := time.Now().UTC()
	e.person("alice", now, "base_id", "latte")
	e.person("me", now, "base_id", "espresso")
	e.must(Remove(e.ctx, e.db, "me", "me", nil, now))
	e.must(Add(e.ctx, e.db, "me", "alice", nil, now))
	e.must(Clear(e.ctx, e.db, "me", nil, now))
	_, drinks := e.rounds()
	if len(drinks) != 1 || drinks[0].baseID != "latte" {
		t.Fatalf("drinks %+v", drinks)
	}
}

func TestAnOrderLeftToExpireIsLoggedWhenItsOwnerReturns(t *testing.T) {
	e := newEnv(t)
	added := time.Now().UTC().Truncate(time.Microsecond)
	e.person("alice", added, "base_id", "latte")
	me := e.person("me", added, "base_id", "espresso")
	e.must(Add(e.ctx, e.db, "me", "alice", nil, added))
	// The owner comes back 13 hours later (Python aged the lines instead).
	back := added.Add(13 * time.Hour)
	if _, err := Load(e.ctx, e.db, me, nil, back); err != nil {
		t.Fatal(err)
	}
	rounds, _ := e.rounds()
	if len(rounds) != 1 || rounds[0].DrinkCount != 2 {
		t.Fatalf("rounds %+v", rounds)
	}
	if !rounds[0].PlacedAt.Before(back.Add(-12 * time.Hour)) {
		t.Fatalf("placed at %v", rounds[0].PlacedAt)
	}
}

func TestSweepLogsEveryExpiredOrderButLeavesFreshOnes(t *testing.T) {
	e := newEnv(t)
	start := time.Now().UTC()
	e.person("alice", start, "base_id", "latte")
	e.person("me", start, "base_id", "espresso")
	e.person("bob", start, "base_id", "piccolo")
	e.must(Add(e.ctx, e.db, "me", "alice", nil, start))
	e.must(Add(e.ctx, e.db, "bob", "alice", nil, start.Add(2*time.Hour)))
	closed, err := PurgeAllExpired(e.ctx, e.db, start.Add(13*time.Hour))
	if err != nil || closed != 1 {
		t.Fatalf("closed %d, %v", closed, err)
	}
	rows, err := e.db.Query(`SELECT DISTINCT g.owner_id FROM grouporder g JOIN orderitem o ON o.order_id = g.id`)
	e.must(err)
	defer rows.Close()
	var owners []string
	for rows.Next() {
		var o string
		e.must(rows.Scan(&o))
		owners = append(owners, o)
	}
	if !slices.Equal(owners, []string{"bob"}) {
		t.Fatalf("owners with lines %v", owners)
	}
	if rounds, _ := e.rounds(); len(rounds) != 1 {
		t.Fatalf("rounds %+v", rounds)
	}
}

func TestDeletingYourselfDoesNotLogARound(t *testing.T) {
	e := newEnv(t)
	now := time.Now().UTC()
	e.person("alice", now, "base_id", "latte")
	e.person("me", now, "base_id", "espresso")
	e.must(Add(e.ctx, e.db, "me", "alice", nil, now))
	e.must(DeleteUser(e.ctx, e.db, "me", now))
	if rounds, drinks := e.rounds(); len(rounds) != 0 || len(drinks) != 0 {
		t.Fatalf("%+v %+v", rounds, drinks)
	}
}
