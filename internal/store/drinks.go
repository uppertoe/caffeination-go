package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/uppertoe/caffeination-go/internal/menu"
)

// Choice is the drink as the menu package handles it.
func (d Drink) Choice() menu.Choice {
	return menu.Choice{BaseID: d.BaseID, Temp: d.Temp, Size: d.Size, Milk: d.Milk, Strength: d.Strength,
		Sweetener: d.Sweetener, Length: d.Length, Shots: d.Shots, OwnCup: d.OwnCup, Notes: d.Notes,
		DrinkName: d.DrinkName}
}

// DrinkOf is the stored form of a menu choice.
func DrinkOf(c menu.Choice) Drink {
	return Drink{BaseID: c.BaseID, Temp: c.Temp, Size: c.Size, Milk: c.Milk, Strength: c.Strength,
		Sweetener: c.Sweetener, Length: c.Length, Shots: c.Shots, OwnCup: c.OwnCup, Notes: c.Notes,
		DrinkName: c.DrinkName}
}

// GetSavedDrink is a person's usual drink, or nil if they have none
// (drinks.py get_saved_drink).
func GetSavedDrink(ctx context.Context, q DBTX, userID string) (*SavedDrink, error) {
	d, err := ScanSavedDrink(q.QueryRowContext(ctx, `SELECT `+SavedDrinkColumns+` FROM saveddrink WHERE user_id = ?`, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// history is the part of a drink that a DrinkChange records: everything
// ordered apart from the notes.
type history struct {
	baseID, temp, strength, sweetener string
	size, milk, length, drinkName     string
	hasSize, hasMilk, hasLength       bool
	hasDrinkName, hasShots            bool
	shots                             int
	ownCup                            bool
}

func historyOf(d Drink) history {
	h := history{baseID: d.BaseID, temp: d.Temp, strength: d.Strength, sweetener: d.Sweetener, ownCup: d.OwnCup}
	if d.Size != nil {
		h.size, h.hasSize = *d.Size, true
	}
	if d.Milk != nil {
		h.milk, h.hasMilk = *d.Milk, true
	}
	if d.Length != nil {
		h.length, h.hasLength = *d.Length, true
	}
	if d.DrinkName != nil {
		h.drinkName, h.hasDrinkName = *d.DrinkName, true
	}
	if d.Shots != nil {
		h.shots, h.hasShots = *d.Shots, true
	}
	return h
}

// UpsertSavedDrink saves a person's usual drink, adding a DrinkChange when
// the options changed (drinks.py upsert_saved_drink). One-off guests keep no
// history. changedBy is whoever saved it on the person's behalf, if not
// them.
func UpsertSavedDrink(ctx context.Context, q DBTX, userID string, c menu.Choice, changedBy *string, now Time) error {
	existing, err := GetSavedDrink(ctx, q, userID)
	if err != nil {
		return err
	}
	d := DrinkOf(c)
	if existing == nil {
		_, err = q.ExecContext(ctx, `INSERT INTO saveddrink (user_id, base_id, temp, size, milk, strength, sweetener,
			length, shots, own_cup, notes, drink_name, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			userID, d.BaseID, d.Temp, d.Size, d.Milk, d.Strength, d.Sweetener, d.Length, d.Shots, d.OwnCup,
			d.Notes, d.DrinkName, now)
	} else {
		_, err = q.ExecContext(ctx, `UPDATE saveddrink SET base_id = ?, temp = ?, size = ?, milk = ?, strength = ?,
			sweetener = ?, length = ?, shots = ?, own_cup = ?, notes = ?, drink_name = ?, updated_at = ?
			WHERE user_id = ?`,
			d.BaseID, d.Temp, d.Size, d.Milk, d.Strength, d.Sweetener, d.Length, d.Shots, d.OwnCup,
			d.Notes, d.DrinkName, now, userID)
	}
	if err != nil {
		return err
	}
	if existing != nil && historyOf(existing.Drink) == historyOf(d) {
		return nil
	}
	u, found, err := GetUser(ctx, q, userID)
	if err != nil || !found || u.OneOff {
		return err
	}
	if changedBy != nil && *changedBy == userID {
		changedBy = nil
	}
	_, err = q.ExecContext(ctx, `INSERT INTO drinkchange (user_id, changed_at, changed_by, base_id, temp, size, milk,
		strength, sweetener, length, shots, own_cup, drink_name) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		userID, now, changedBy, d.BaseID, d.Temp, d.Size, d.Milk, d.Strength, d.Sweetener, d.Length, d.Shots,
		d.OwnCup, d.DrinkName)
	return err
}
