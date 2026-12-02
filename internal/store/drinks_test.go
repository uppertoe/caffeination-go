package store

// Saving a usual drink and its history, ported from the database parts of
// the Python app's tests/test_drinks.py (upsert_saved_drink, get_saved_drink
// and the DrinkChange history, including the history seeded at start-up).

import (
	"context"
	"testing"
	"time"

	"github.com/uppertoe/caffeination-go/internal/menu"
)

func drinkChoice(t *testing.T, kv ...string) menu.Choice {
	t.Helper()
	f := menu.Form{}
	for i := 0; i+1 < len(kv); i += 2 {
		f[kv[i]] = kv[i+1]
	}
	c, ok := menu.Normalize(f["base_id"], f)
	if !ok {
		t.Fatalf("not a drink: %v", kv)
	}
	return c
}

func addPerson(t *testing.T, st *Store, id, name string, oneOff bool, createdBy *string) {
	t.Helper()
	now := Now()
	if err := CreateUser(context.Background(), st.DB(), User{ID: id, DisplayName: &name, CreatedAt: now,
		CreatedBy: createdBy, OneOff: oneOff, LastActiveAt: now}); err != nil {
		t.Fatal(err)
	}
}

func historyOfUser(t *testing.T, st *Store, userID string) []DrinkChange {
	t.Helper()
	rows, err := st.DB().Query(`SELECT `+DrinkChangeColumns+` FROM drinkchange WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []DrinkChange
	for rows.Next() {
		c, err := ScanDrinkChange(rows)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func deref(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func TestGetSavedDrinkIsNilWithoutOne(t *testing.T) {
	st := openTemp(t)
	addPerson(t, st, "me", "Me", false, nil)
	d, err := GetSavedDrink(context.Background(), st.DB(), "me")
	if err != nil || d != nil {
		t.Fatalf("%v, %v", d, err)
	}
}

func TestUpsertSavedDrinkSavesAndReplacesTheUsual(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	addPerson(t, st, "me", "Me", false, nil)
	if err := UpsertSavedDrink(ctx, st.DB(), "me", drinkChoice(t, "base_id", "flat_white", "size", "large", "milk", "oat"),
		nil, Now()); err != nil {
		t.Fatal(err)
	}
	d, err := GetSavedDrink(ctx, st.DB(), "me")
	if err != nil || d == nil {
		t.Fatalf("%v, %v", d, err)
	}
	if d.BaseID != "flat_white" || deref(d.Size) != "large" || deref(d.Milk) != "oat" {
		t.Fatalf("saved %+v", d.Drink)
	}
	if got := menu.FormatLine(d.Choice()); got != "large oat flat white" {
		t.Fatalf("line %q", got)
	}
	if err := UpsertSavedDrink(ctx, st.DB(), "me", drinkChoice(t, "base_id", "espresso", "notes", "double shot"),
		nil, Now()); err != nil {
		t.Fatal(err)
	}
	d, _ = GetSavedDrink(ctx, st.DB(), "me")
	if got := menu.FormatLine(d.Choice()); got != "espresso (double shot)" || d.Size != nil || d.Milk != nil {
		t.Fatalf("line %q, size %v, milk %v", got, d.Size, d.Milk)
	}
}

func TestDrinkHistoryRecordsEachChangeAndWhoMadeIt(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	other := "other"
	addPerson(t, st, "me", "Me", false, nil)
	addPerson(t, st, "other", "Other", false, nil)
	addPerson(t, st, "newbie", "Newbie", false, &other)
	addPerson(t, st, "visitor", "Visitor", true, &other)
	save := func(userID string, by *string, kv ...string) {
		t.Helper()
		if err := UpsertSavedDrink(ctx, st.DB(), userID, drinkChoice(t, kv...), by, Now()); err != nil {
			t.Fatal(err)
		}
	}
	save("me", nil, "base_id", "latte", "size", "small", "milk", "full_cream")
	save("me", nil, "base_id", "latte", "size", "small", "milk", "full_cream") // unchanged: no row
	save("me", nil, "base_id", "latte", "size", "small", "milk", "oat")
	save("newbie", &other, "base_id", "piccolo", "milk", "soy")
	save("visitor", &other, "base_id", "mocha")

	mine := historyOfUser(t, st, "me")
	if len(mine) != 2 || deref(mine[0].Milk) != "full_cream" || deref(mine[1].Milk) != "oat" ||
		mine[0].ChangedBy != nil || mine[1].ChangedBy != nil {
		t.Fatalf("Me: %+v", mine)
	}
	newbie := historyOfUser(t, st, "newbie")
	if len(newbie) != 1 || newbie[0].BaseID != "piccolo" || deref(newbie[0].Milk) != "soy" ||
		deref(newbie[0].ChangedBy) != "other" {
		t.Fatalf("Newbie: %+v", newbie)
	}
	// One-off guests keep no history: they are deleted with the order.
	if v := historyOfUser(t, st, "visitor"); len(v) != 0 {
		t.Fatalf("Visitor: %+v", v)
	}
}

func TestDrinkHistoryLeavesOutNotesAndNamesSavingForYourself(t *testing.T) {
	st := openTemp(t)
	ctx := context.Background()
	me := "me"
	addPerson(t, st, "me", "Me", false, nil)
	for _, notes := range []string{"", "extra hot"} {
		if err := UpsertSavedDrink(ctx, st.DB(), "me", drinkChoice(t, "base_id", "latte", "notes", notes), &me,
			Now()); err != nil {
			t.Fatal(err)
		}
	}
	// A change of notes alone is not a change of drink; and saving your own
	// drink records no one as having changed it.
	h := historyOfUser(t, st, "me")
	if len(h) != 1 || h[0].ChangedBy != nil {
		t.Fatalf("history %+v", h)
	}
	// The something-else drink's name is part of the drink.
	for _, name := range []string{"Coke Zero", "Lemonade"} {
		if err := UpsertSavedDrink(ctx, st.DB(), "me", drinkChoice(t, "base_id", "other", "drink_name", name), nil,
			Now()); err != nil {
			t.Fatal(err)
		}
	}
	h = historyOfUser(t, st, "me")
	if len(h) != 3 || deref(h[1].DrinkName) != "Coke Zero" || deref(h[2].DrinkName) != "Lemonade" {
		t.Fatalf("history %+v", h)
	}
}

func TestStartUpSeedsTheHistoryOnce(t *testing.T) {
	// The Python test_init_db_adds_the_new_columns_to_an_existing_database
	// also built the old schema; the Go store starts from the current one,
	// so only the seeding of the history from the drinks as they stand is
	// ported.
	st := openTemp(t)
	ctx := context.Background()
	addPerson(t, st, "u1", "Old Timer", false, nil)
	addPerson(t, st, "g1", "Guest", true, nil)
	saved := At(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	for _, id := range []string{"u1", "g1"} {
		if _, err := st.DB().Exec(`INSERT INTO saveddrink (user_id, base_id, temp, strength, sweetener, own_cup, notes,
			updated_at) VALUES (?, 'espresso', 'hot', 'regular', 'none', 0, 'Double', ?)`, id, saved); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		again, err := Open(ctx, st.Path())
		if err != nil {
			t.Fatal(err)
		}
		again.Close()
	}
	h := historyOfUser(t, st, "u1")
	if len(h) != 1 || h[0].BaseID != "espresso" || !h[0].ChangedAt.Equal(saved.Time) {
		t.Fatalf("history %+v", h)
	}
	if g := historyOfUser(t, st, "g1"); len(g) != 0 {
		t.Fatalf("a guest's drink seeded %+v", g)
	}
}
