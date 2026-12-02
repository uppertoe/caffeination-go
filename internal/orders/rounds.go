package orders

import (
	"context"
	"database/sql"
	"time"

	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/store"
)

// RecordRound logs an order as a round, ahead of its lines being deleted
// (rounds.py record_round). Only an order someone else was added to counts:
// an owner on their own has not placed a group order. A line's one-off drink
// is logged in place of the person's usual.
func RecordRound(ctx context.Context, q store.DBTX, o *store.Order) error {
	all, err := store.RoundLines(ctx, q, o.ID)
	if err != nil {
		return err
	}
	var lines []store.RoundLine
	for _, l := range all {
		if l.Item.TargetUserID != o.OwnerID {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	type entry struct {
		userID string
		guest  bool
		drink  *store.Drink
	}
	var entries []entry
	for _, l := range lines {
		entries = append(entries, entry{l.Item.TargetUserID, l.Guest, LineDrink(l.Item, l.Usual)})
	}
	if o.OwnerExcludedAt.IsZero() {
		own, err := store.GetSavedDrink(ctx, q, o.OwnerID)
		if err != nil {
			return err
		}
		var d *store.Drink
		if own != nil {
			d = &own.Drink
		}
		entries = append(entries, entry{o.OwnerID, false, d})
	}
	var drinks []store.RoundDrink
	for _, e := range entries {
		if e.drink == nil {
			continue
		}
		d := e.drink
		rd := store.RoundDrink{BaseID: d.BaseID, Temp: d.Temp, Size: d.Size, Milk: d.Milk, Strength: d.Strength,
			Sweetener: d.Sweetener, Length: d.Length, Shots: d.Shots, OwnCup: d.OwnCup,
			HasNotes: d.Notes != nil && menu.Strip(*d.Notes) != "", Guest: e.guest}
		if !e.guest {
			// A guest is deleted with the order, so their id would dangle.
			rd.UserID = ptr(e.userID)
		}
		drinks = append(drinks, rd)
	}
	if len(drinks) == 0 {
		return nil
	}
	// Stamped with the last change to who is in it, which includes the
	// owner taking themselves out.
	var last time.Time
	for _, l := range lines {
		if l.Item.AddedAt.After(last) {
			last = l.Item.AddedAt.Time
		}
	}
	if !o.OwnerExcludedAt.IsZero() && o.OwnerExcludedAt.After(last) {
		last = o.OwnerExcludedAt.Time
	}
	r := &store.Round{PlacedAt: store.At(last), DrinkCount: len(drinks), OwnerID: ptr(o.OwnerID)}
	return store.InsertRound(ctx, q, r, drinks)
}

// DeleteUser removes a person and everything hanging off them (users.py
// delete_user). Their live orders are cancelled, unrecorded, and kept a day
// so that anyone who joined is told; their other orders go, with any guests
// in them. People they created stay, detached from them, and their rounds
// stay in the statistics without the link to them.
func DeleteUser(ctx context.Context, db *sql.DB, userID string, now time.Time) error {
	_, found, err := store.GetUser(ctx, db, userID)
	if err != nil || !found {
		return err
	}
	return store.InTxWithoutForeignKeys(ctx, db, func(tx *sql.Tx) error {
		owned, err := store.OrdersOwnedBy(ctx, tx, userID)
		if err != nil {
			return err
		}
		var others []int64
		for i := range owned {
			if store.IsLive(owned[i].Status) {
				if err := Close(ctx, tx, &owned[i], store.StatusCancelled, false, now); err != nil {
					return err
				}
				continue
			}
			others = append(others, owned[i].ID)
		}
		if err := store.DeleteLines(ctx, tx, others); err != nil {
			return err
		}
		for _, id := range others {
			if err := store.DeleteOrder(ctx, tx, id); err != nil {
				return err
			}
		}
		return store.DeleteUserRows(ctx, tx, userID)
	})
}
