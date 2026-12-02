// Package orders is the buyer's group order: who is in it, its till summary,
// closing it and the round log (the Python app's orders.py, rounds.py and
// the parts of users.py that change orders).
package orders

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"

	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/store"
)

const (
	// TTL is how long an order lasts after it started ageing: its first
	// line, the owner taking themselves out, its latest update, or its
	// closing time, whichever is latest.
	TTL = 12 * time.Hour
	// ActiveWindow splits the roster: anyone without a sign of life in it
	// is listed as inactive.
	ActiveWindow = 90 * 24 * time.Hour
	// ClosedOrderKeep is how long a closed order row is kept, so that
	// people who joined can be told how it ended.
	ClosedOrderKeep = 24 * time.Hour
	// EditWindow is how long after creating a roster person their creator
	// may still edit their usual.
	EditWindow = 2 * time.Hour
)

func ptr[T any](v T) *T { return &v }

// LineDrink is the drink an order line stands for: its one-off drink when
// it has one, otherwise the person's usual (drinks.py line_drink). Nil when
// there is neither.
func LineDrink(item store.OrderItem, usual *store.SavedDrink) *store.Drink {
	if item.BaseID == nil {
		if usual == nil {
			return nil
		}
		d := usual.Drink
		return &d
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	return &store.Drink{BaseID: *item.BaseID, Temp: str(item.Temp), Size: item.Size, Milk: item.Milk,
		Strength: str(item.Strength), Sweetener: str(item.Sweetener), Length: item.Length, Shots: item.Shots,
		OwnCup: item.OwnCup != nil && *item.OwnCup, Notes: item.Notes, DrinkName: item.DrinkName}
}

// LineFor is a line's till text, or the note for a person without a drink.
func LineFor(d *store.Drink) string {
	if d == nil {
		return "(no drink saved yet)"
	}
	return menu.FormatLine(d.Choice())
}

// CanEditPerson reports whether ownerID may edit target's usual: only their
// creator may, a one-off guest for their whole life and a roster person for
// EditWindow after they were created.
func CanEditPerson(ownerID string, target *store.User, now time.Time) bool {
	if target == nil || target.CreatedBy == nil || *target.CreatedBy != ownerID {
		return false
	}
	if target.OneOff {
		return true
	}
	return now.Sub(target.CreatedAt.Time) < EditWindow
}

// Touch records a sign of life, at most once an hour (users.py
// touch_last_active).
func Touch(ctx context.Context, q store.DBTX, u store.User, now time.Time) error {
	if !u.LastActiveAt.IsZero() && now.Sub(u.LastActiveAt.Time) < store.TouchInterval {
		return nil
	}
	return store.SetLastActive(ctx, q, u.ID, store.At(now))
}

// OrderForWrite is the live order a change applies to. The everyday order is
// created on the first change that needs one; an advance order must already
// exist (nil if it does not, or is no longer live). A visitor who has not
// named themselves has no row and gets no order: Python made one that named
// no one, which foreign keys now refuse and start-up deleted anyway.
func OrderForWrite(ctx context.Context, q store.DBTX, ownerID string, orderID *int64, now time.Time) (*store.Order, error) {
	o, err := store.LiveOrder(ctx, q, ownerID, orderID)
	if err != nil || o != nil || orderID != nil {
		return o, err
	}
	if _, found, err := store.GetUser(ctx, q, ownerID); err != nil || !found {
		return nil, err
	}
	o = &store.Order{OwnerID: ownerID, Kind: store.KindEveryday, Status: store.StatusOpen,
		CreatedAt: store.At(now), MaxDrinks: store.DefaultMaxDrinks}
	if err := store.InsertOrder(ctx, q, o); err != nil {
		// A request alongside this one made it first; the unique index
		// refused a second.
		if strings.Contains(err.Error(), "UNIQUE") {
			return store.LiveOrder(ctx, q, ownerID, nil)
		}
		return nil, err
	}
	return o, nil
}

// Add puts a person in the owner's order (orders.py add_to_order). Adding
// yourself ends any opt-out.
func Add(ctx context.Context, db *sql.DB, ownerID, targetID string, orderID *int64, now time.Time) error {
	if targetID == ownerID {
		o, err := store.LiveOrder(ctx, db, ownerID, orderID)
		if err != nil || o == nil || o.OwnerExcludedAt.IsZero() {
			return err
		}
		o.OwnerExcludedAt = store.Time{}
		return store.UpdateOrder(ctx, db, o)
	}
	target, found, err := store.GetUser(ctx, db, targetID)
	if err != nil || !found || target.DisplayName == nil {
		return err
	}
	if target.OneOff {
		// A one-off belongs to its creator's order, and only one of them.
		if target.CreatedBy == nil || *target.CreatedBy != ownerID {
			return nil
		}
		in, err := store.ItemsWithTarget(ctx, db, targetID)
		if err != nil || in {
			return err
		}
	}
	added := false
	err = store.InTx(ctx, db, func(tx *sql.Tx) error {
		o, err := OrderForWrite(ctx, tx, ownerID, orderID, now)
		if err != nil || o == nil {
			return err
		}
		existing, err := store.GetOrderItem(ctx, tx, o.ID, targetID)
		if err != nil || existing != nil {
			return err
		}
		added = true
		return store.InsertOrderItem(ctx, tx, &store.OrderItem{OrderID: o.ID, TargetUserID: targetID, AddedAt: store.At(now)})
	})
	if err != nil || !added {
		return err
	}
	// Being picked for a coffee run is a sign of life.
	return Touch(ctx, db, target, now)
}

// Remove takes a person out of the owner's order (orders.py
// remove_from_order). Removing yourself records the opt-out, creating the
// everyday order if need be; a one-off guest is deleted with their line.
func Remove(ctx context.Context, db *sql.DB, ownerID, targetID string, orderID *int64, now time.Time) error {
	return store.InTx(ctx, db, func(tx *sql.Tx) error {
		if targetID == ownerID {
			o, err := OrderForWrite(ctx, tx, ownerID, orderID, now)
			if err != nil || o == nil || !o.OwnerExcludedAt.IsZero() {
				return err
			}
			o.OwnerExcludedAt = store.At(now)
			return store.UpdateOrder(ctx, tx, o)
		}
		o, err := store.LiveOrder(ctx, tx, ownerID, orderID)
		if err != nil || o == nil {
			return err
		}
		removed, err := store.DeleteOrderItem(ctx, tx, o.ID, targetID)
		if err != nil || !removed {
			return err
		}
		target, found, err := store.GetUser(ctx, tx, targetID)
		if err != nil || !found || !target.OneOff || target.CreatedBy == nil || *target.CreatedBy != ownerID {
			return err
		}
		return store.DeleteGuest(ctx, tx, targetID)
	})
}

// Close ends a live order: it records it as a round (unless record is
// false), deletes its lines and their one-off guests unless it is Ready, and
// keeps the row with its closing status (orders.py close_order).
func Close(ctx context.Context, q store.DBTX, o *store.Order, status string, record bool, now time.Time) error {
	if record {
		if err := RecordRound(ctx, q, o); err != nil {
			return err
		}
	}
	if status != store.StatusReady {
		if err := store.DeleteLines(ctx, q, []int64{o.ID}); err != nil {
			return err
		}
	}
	o.Status = status
	o.ClosedAt = store.At(now)
	return store.UpdateOrder(ctx, q, o)
}

// CloseInTx is Close in a transaction of its own.
func CloseInTx(ctx context.Context, db *sql.DB, o *store.Order, status string, record bool, now time.Time) error {
	return store.InTx(ctx, db, func(tx *sql.Tx) error { return Close(ctx, tx, o, status, record, now) })
}

// Clear cancels the owner's everyday order, or the advance order orderID,
// recording it as a round (orders.py clear_order).
func Clear(ctx context.Context, db *sql.DB, ownerID string, orderID *int64, now time.Time) error {
	return store.InTx(ctx, db, func(tx *sql.Tx) error {
		o, err := store.LiveOrder(ctx, tx, ownerID, orderID)
		if err != nil || o == nil {
			return err
		}
		return Close(ctx, tx, o, store.StatusCancelled, true, now)
	})
}

// Expired reports whether the order has run out: TTL after it started
// ageing or, for a shared order, after its joins close, whichever is later
// (orders.py _expired). firstAdded is when its first line was added, zero
// for none.
func Expired(o store.Order, firstAdded store.Time, now time.Time) bool {
	var started time.Time
	for _, t := range []store.Time{firstAdded, o.OwnerExcludedAt} {
		if !t.IsZero() && (started.IsZero() || t.Before(started)) {
			started = t.Time
		}
	}
	for _, t := range []store.Time{o.StatusAt, o.JoinsCloseAt} {
		if !t.IsZero() && (started.IsZero() || t.After(started)) {
			started = t.Time
		}
	}
	if started.IsZero() {
		return false
	}
	return now.Sub(started) >= TTL
}

// PurgeExpired closes the owner's order if it has expired, reporting
// whether it did (orders.py purge_expired_order).
func PurgeExpired(ctx context.Context, db *sql.DB, ownerID string, orderID *int64, now time.Time) (bool, error) {
	o, err := store.LiveOrder(ctx, db, ownerID, orderID)
	if err != nil || o == nil {
		return false, err
	}
	first, err := store.FirstLineAdded(ctx, db, o.ID)
	if err != nil || !Expired(*o, first, now) {
		return false, err
	}
	return true, CloseInTx(ctx, db, o, store.StatusExpired, true, now)
}

// PurgeAllExpired closes (and so records) every buyer's expired order, and
// prunes closed orders older than ClosedOrderKeep, returning how many it
// closed (orders.py purge_all_expired_orders).
func PurgeAllExpired(ctx context.Context, db *sql.DB, now time.Time) (int, error) {
	live, firsts, err := store.LiveOrdersWithFirstLine(ctx, db)
	if err != nil {
		return 0, err
	}
	closed := 0
	for i := range live {
		if !Expired(live[i], firsts[i], now) {
			continue
		}
		if err := CloseInTx(ctx, db, &live[i], store.StatusExpired, true, now); err != nil {
			return closed, err
		}
		closed++
	}
	if closed == 0 {
		return 0, nil
	}
	return closed, store.InTx(ctx, db, func(tx *sql.Tx) error {
		old, err := store.ClosedOrdersBefore(ctx, tx, store.At(now.Add(-ClosedOrderKeep)))
		if err != nil {
			return err
		}
		if err := store.DeleteLines(ctx, tx, old); err != nil {
			return err
		}
		for _, id := range old {
			if err := store.DeleteOrder(ctx, tx, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// Row is one person in the order section.
type Row struct {
	User store.User
	// Drink is the drink on the line, usual or one-off; nil for none.
	Drink   *store.Drink
	Line    string
	IsSelf  bool
	CanEdit bool
	// Location is where to bring the drink; nil means collected.
	Location *string
	// ViaCode is set when someone added the line with the join code.
	ViaCode bool
	// OneOffDrink is a drink for this order only, not their usual.
	OneOffDrink bool
	JoinedBy    *string
}

// RosterEntry is one person the buyer can add.
type RosterEntry struct {
	ID          string
	DisplayName string
	Line        string
	InOrder     bool
}

// AdvanceSummary is one of the buyer's advance orders with its drink count.
type AdvanceSummary struct {
	Order      store.Order
	DrinkCount int
}

// View is everything the order section shows (orders.py OrderView).
type View struct {
	Rows []Row
	// Order is nil until the owner first changes it.
	Order          *store.Order
	SelfExcluded   bool
	OwnerDrink     *store.SavedDrink
	Roster         []RosterEntry
	RosterInactive []RosterEntry
	// Advance is the owner's live advance orders, soonest closing first
	// (loaded with the everyday order only).
	Advance []AdvanceSummary
}

// Load loads the owner's order section, closing any of their orders that
// have expired first (orders.py load_order_view).
func Load(ctx context.Context, db *sql.DB, owner store.User, orderID *int64, now time.Time) (View, error) {
	var view View
	var listed []*store.ViewOrder
	var err error
	if orderID != nil {
		listed, err = store.LiveOrdersWithLines(ctx, db, owner.ID, orderID)
	} else {
		listed, err = store.LiveOrdersWithLines(ctx, db, owner.ID, nil)
	}
	if err != nil {
		return view, err
	}
	var kept []*store.ViewOrder
	for _, vo := range listed {
		var first store.Time
		for _, l := range vo.Lines {
			if first.IsZero() || l.Item.AddedAt.Before(first.Time) {
				first = l.Item.AddedAt
			}
		}
		if Expired(vo.Order, first, now) {
			o := vo.Order
			if err := CloseInTx(ctx, db, &o, store.StatusExpired, true, now); err != nil {
				return view, err
			}
			continue
		}
		kept = append(kept, vo)
	}
	var main *store.ViewOrder
	for _, vo := range kept {
		if (orderID != nil && vo.Order.ID == *orderID) || (orderID == nil && vo.Order.Kind == store.KindEveryday) {
			main = vo
			break
		}
	}
	var joined []store.ViewLine
	if main != nil {
		o := main.Order
		view.Order = &o
		joined = main.Lines
		view.SelfExcluded = !o.OwnerExcludedAt.IsZero()
	}
	if view.OwnerDrink, err = store.GetSavedDrink(ctx, db, owner.ID); err != nil {
		return view, err
	}
	if orderID == nil {
		for _, vo := range kept {
			if vo.Order.Kind != store.KindAdvance {
				continue
			}
			n := 0
			for _, l := range vo.Lines {
				if l.Person != nil && LineDrink(l.Item, l.Usual) != nil {
					n++
				}
			}
			if vo.Order.OwnerExcludedAt.IsZero() && view.OwnerDrink != nil {
				n++
			}
			view.Advance = append(view.Advance, AdvanceSummary{Order: vo.Order, DrinkCount: n})
		}
		sortAdvance(view.Advance)
	}
	if view.OwnerDrink != nil && !view.SelfExcluded {
		d := view.OwnerDrink.Drink
		view.Rows = append(view.Rows, Row{User: owner, Drink: &d, Line: LineFor(&d), IsSelf: true})
	}
	inOrder := map[string]bool{}
	for _, l := range joined {
		inOrder[l.Item.TargetUserID] = true
		if l.Person == nil {
			continue
		}
		d := LineDrink(l.Item, l.Usual)
		view.Rows = append(view.Rows, Row{User: *l.Person, Drink: d, Line: LineFor(d),
			CanEdit: CanEditPerson(owner.ID, l.Person, now), Location: l.Item.Location,
			ViaCode: l.Item.JoinedBy != nil, JoinedBy: l.Item.JoinedBy,
			OneOffDrink: l.Item.BaseID != nil && !l.Item.DrinkFixed})
	}
	roster, err := store.RosterWithDrinks(ctx, db, owner.ID)
	if err != nil {
		return view, err
	}
	cutoff := now.Add(-ActiveWindow)
	for _, e := range roster {
		entry := RosterEntry{ID: e.ID, DisplayName: e.DisplayName, Line: e.Line, InOrder: inOrder[e.ID]}
		if !e.LastSeen.Before(cutoff) {
			view.Roster = append(view.Roster, entry)
		} else {
			view.RosterInactive = append(view.RosterInactive, entry)
		}
	}
	return view, nil
}

// sortAdvance orders advance orders by closing time (none last), then id.
func sortAdvance(a []AdvanceSummary) {
	less := func(x, y AdvanceSummary) bool {
		xc, yc := x.Order.JoinsCloseAt, y.Order.JoinsCloseAt
		switch {
		case xc.IsZero() && yc.IsZero():
		case xc.IsZero():
			return false
		case yc.IsZero():
			return true
		case !xc.Equal(yc.Time):
			return xc.Before(yc.Time)
		}
		return x.Order.ID < y.Order.ID
	}
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && less(a[j], a[j-1]); j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// TillSummary groups the rows into till lines, "2x small latte" (orders.py
// till_summary). A drink with notes is always its own line, after the
// grouped ones.
func TillSummary(rows []Row) []string {
	type key struct {
		base, temp, strength, sweetener, name string
		size, milk, length                    string
		shots                                 int
		ownCup                                bool
	}
	sv := func(p *string) string {
		if p == nil {
			return "\x00"
		}
		return *p
	}
	var keys []key
	counts := map[key]int{}
	lines := map[key]string{}
	var standalone []string
	for _, r := range rows {
		d := r.Drink
		if d == nil {
			continue
		}
		if d.Notes != nil && *d.Notes != "" {
			standalone = append(standalone, r.Line)
			continue
		}
		k := key{base: d.BaseID, temp: d.Temp, strength: d.Strength, sweetener: d.Sweetener,
			size: sv(d.Size), milk: sv(d.Milk), length: sv(d.Length), shots: -1, ownCup: d.OwnCup}
		if d.Shots != nil {
			k.shots = *d.Shots
		}
		if d.DrinkName != nil {
			k.name = menu.Casefold(*d.DrinkName)
		}
		if _, ok := counts[k]; !ok {
			keys = append(keys, k)
			lines[k] = r.Line
		}
		counts[k]++
	}
	out := make([]string, 0, len(keys)+len(standalone))
	for _, k := range keys {
		out = append(out, strconv.Itoa(counts[k])+"x "+lines[k])
	}
	for _, l := range standalone {
		out = append(out, "1x "+l)
	}
	return out
}
