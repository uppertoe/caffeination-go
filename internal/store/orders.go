package store

import (
	"context"
	"database/sql"
	"errors"
)

// DefaultMaxDrinks is a new order's cap (models.py Order.max_drinks).
const DefaultMaxDrinks = 8

// LiveOrder is the owner's live everyday order or, given orderID, that live
// order of theirs; nil when there is none (orders.py live_order).
func LiveOrder(ctx context.Context, q DBTX, ownerID string, orderID *int64) (*Order, error) {
	var row *sql.Row
	if orderID == nil {
		row = q.QueryRowContext(ctx, `SELECT `+OrderColumns+` FROM grouporder
			WHERE owner_id = ? AND status IN `+liveIn+` AND kind = 'everyday'`, ownerID)
	} else {
		row = q.QueryRowContext(ctx, `SELECT `+OrderColumns+` FROM grouporder
			WHERE owner_id = ? AND status IN `+liveIn+` AND id = ?`, ownerID, *orderID)
	}
	return orderOrNil(row)
}

// GetOrder reads an order by id; nil when there is none.
func GetOrder(ctx context.Context, q DBTX, id int64) (*Order, error) {
	return orderOrNil(q.QueryRowContext(ctx, `SELECT `+OrderColumns+` FROM grouporder WHERE id = ?`, id))
}

// LiveOrderByCode is the live order using the code; nil when there is none.
func LiveOrderByCode(ctx context.Context, q DBTX, code string) (*Order, error) {
	return orderOrNil(q.QueryRowContext(ctx, `SELECT `+OrderColumns+` FROM grouporder
		WHERE code = ? AND status IN `+liveIn, code))
}

func orderOrNil(row *sql.Row) (*Order, error) {
	o, err := ScanOrder(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// CodeInUse reports whether a live order uses the code.
func CodeInUse(ctx context.Context, q DBTX, code string) (bool, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM grouporder WHERE code = ? AND status IN `+liveIn, code).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// InsertOrder writes a new order and sets its id.
func InsertOrder(ctx context.Context, q DBTX, o *Order) error {
	res, err := q.ExecContext(ctx, `INSERT INTO grouporder (owner_id, kind, status, owner_excluded_at, created_at,
		closed_at, code, previous_code, joins_close_at, max_drinks, name, location, status_message, status_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		o.OwnerID, o.Kind, o.Status, o.OwnerExcludedAt, o.CreatedAt, o.ClosedAt, o.Code, o.PreviousCode,
		o.JoinsCloseAt, o.MaxDrinks, o.Name, o.Location, o.StatusMessage, o.StatusAt)
	if err != nil {
		return err
	}
	o.ID, err = res.LastInsertId()
	return err
}

// UpdateOrder writes every changeable column of the order.
func UpdateOrder(ctx context.Context, q DBTX, o *Order) error {
	_, err := q.ExecContext(ctx, `UPDATE grouporder SET kind = ?, status = ?, owner_excluded_at = ?, closed_at = ?,
		code = ?, previous_code = ?, joins_close_at = ?, max_drinks = ?, name = ?, location = ?, status_message = ?,
		status_at = ? WHERE id = ?`,
		o.Kind, o.Status, o.OwnerExcludedAt, o.ClosedAt, o.Code, o.PreviousCode, o.JoinsCloseAt, o.MaxDrinks,
		o.Name, o.Location, o.StatusMessage, o.StatusAt, o.ID)
	return err
}

// GetOrderItem reads one line; nil when there is none.
func GetOrderItem(ctx context.Context, q DBTX, orderID int64, targetID string) (*OrderItem, error) {
	i, err := ScanOrderItem(q.QueryRowContext(ctx, `SELECT `+OrderItemColumns+` FROM orderitem
		WHERE order_id = ? AND target_user_id = ?`, orderID, targetID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &i, nil
}

// InsertOrderItem writes a new line.
func InsertOrderItem(ctx context.Context, q DBTX, i *OrderItem) error {
	_, err := q.ExecContext(ctx, `INSERT INTO orderitem (order_id, target_user_id, added_at, location, joined_by,
		base_id, temp, size, milk, strength, sweetener, length, shots, own_cup, notes, drink_name, drink_fixed)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		i.OrderID, i.TargetUserID, i.AddedAt, i.Location, i.JoinedBy, i.BaseID, i.Temp, i.Size, i.Milk,
		i.Strength, i.Sweetener, i.Length, i.Shots, i.OwnCup, i.Notes, i.DrinkName, i.DrinkFixed)
	return err
}

// UpdateOrderItem writes every changeable column of the line.
func UpdateOrderItem(ctx context.Context, q DBTX, i *OrderItem) error {
	_, err := q.ExecContext(ctx, `UPDATE orderitem SET location = ?, joined_by = ?, base_id = ?, temp = ?, size = ?,
		milk = ?, strength = ?, sweetener = ?, length = ?, shots = ?, own_cup = ?, notes = ?, drink_name = ?,
		drink_fixed = ? WHERE order_id = ? AND target_user_id = ?`,
		i.Location, i.JoinedBy, i.BaseID, i.Temp, i.Size, i.Milk, i.Strength, i.Sweetener, i.Length, i.Shots,
		i.OwnCup, i.Notes, i.DrinkName, i.DrinkFixed, i.OrderID, i.TargetUserID)
	return err
}

// DeleteOrderItem deletes one line, reporting whether there was one.
func DeleteOrderItem(ctx context.Context, q DBTX, orderID int64, targetID string) (bool, error) {
	res, err := q.ExecContext(ctx, `DELETE FROM orderitem WHERE order_id = ? AND target_user_id = ?`, orderID, targetID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteGuest deletes a one-off guest and their drink. Their lines must
// already be gone.
func DeleteGuest(ctx context.Context, q DBTX, id string) error {
	if _, err := q.ExecContext(ctx, `DELETE FROM saveddrink WHERE user_id = ?`, id); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `DELETE FROM user WHERE id = ?`, id)
	return err
}

// ItemsWithTarget reports whether the person is in any order.
func ItemsWithTarget(ctx context.Context, q DBTX, targetID string) (bool, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT order_id FROM orderitem WHERE target_user_id = ?`, targetID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// SetLinesLocation delivers every line of the order to one place.
func SetLinesLocation(ctx context.Context, q DBTX, orderID int64, location string) error {
	_, err := q.ExecContext(ctx, `UPDATE orderitem SET location = ? WHERE order_id = ?`, location, orderID)
	return err
}

// DeleteLines deletes the lines of the orders and the one-off guests in
// them, with their drinks (orders.py delete_lines). The guests are found
// through the lines, so they are listed before the lines go.
func DeleteLines(ctx context.Context, q DBTX, orderIDs []int64) error {
	var guests []string
	for _, id := range orderIDs {
		rows, err := q.QueryContext(ctx, `SELECT user.id FROM user JOIN orderitem ON orderitem.target_user_id = user.id
			WHERE orderitem.order_id = ? AND user.one_off = 1`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var g string
			if err := rows.Scan(&g); err != nil {
				rows.Close()
				return err
			}
			guests = append(guests, g)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, `DELETE FROM orderitem WHERE order_id = ?`, id); err != nil {
			return err
		}
	}
	for _, g := range guests {
		if err := DeleteGuest(ctx, q, g); err != nil {
			return err
		}
	}
	return nil
}

// ViewLine is one line of an order as the order section loads it: the line,
// its person and their usual drink, any of which the outer joins may leave
// out.
type ViewLine struct {
	Item   OrderItem
	Person *User
	Usual  *SavedDrink
}

// ViewOrder is a live order with its lines.
type ViewOrder struct {
	Order Order
	Lines []ViewLine
}

// LiveOrdersWithLines loads the owner's live orders (or the live order
// orderID) with every line joined to its person and drink, in one
// statement, ordered by when each line was added, as load_order_view does.
// The orders come in the order the statement first meets them.
func LiveOrdersWithLines(ctx context.Context, q DBTX, ownerID string, orderID *int64) ([]*ViewOrder, error) {
	const cols = `grouporder.id, grouporder.owner_id, grouporder.kind, grouporder.status, grouporder.owner_excluded_at,
		grouporder.created_at, grouporder.closed_at, grouporder.code, grouporder.previous_code,
		grouporder.joins_close_at, grouporder.max_drinks, grouporder.name, grouporder.location,
		grouporder.status_message, grouporder.status_at,
		orderitem.order_id, orderitem.target_user_id, orderitem.added_at, orderitem.location, orderitem.joined_by,
		orderitem.base_id, orderitem.temp, orderitem.size, orderitem.milk, orderitem.strength, orderitem.sweetener,
		orderitem.length, orderitem.shots, orderitem.own_cup, orderitem.notes, orderitem.drink_name,
		orderitem.drink_fixed,
		user.id, user.display_name, user.created_at, user.created_by, user.one_off, user.last_active_at,
		saveddrink.user_id, saveddrink.base_id, saveddrink.temp, saveddrink.size, saveddrink.milk,
		saveddrink.strength, saveddrink.sweetener, saveddrink.length, saveddrink.shots, saveddrink.own_cup,
		saveddrink.notes, saveddrink.drink_name, saveddrink.updated_at`
	const from = ` FROM grouporder LEFT OUTER JOIN orderitem ON orderitem.order_id = grouporder.id
		LEFT OUTER JOIN user ON user.id = orderitem.target_user_id
		LEFT OUTER JOIN saveddrink ON saveddrink.user_id = orderitem.target_user_id`
	const order = ` ORDER BY orderitem.added_at, orderitem.target_user_id`
	var rows *sql.Rows
	var err error
	if orderID == nil {
		rows, err = q.QueryContext(ctx, `SELECT `+cols+from+` WHERE grouporder.owner_id = ? AND grouporder.status IN `+
			liveIn+order, ownerID)
	} else {
		rows, err = q.QueryContext(ctx, `SELECT `+cols+from+` WHERE grouporder.owner_id = ? AND grouporder.status IN `+
			liveIn+` AND grouporder.id = ?`+order, ownerID, *orderID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*ViewOrder
	byID := map[int64]*ViewOrder{}
	for rows.Next() {
		var o Order
		var it struct {
			orderID                                                           sql.NullInt64
			target                                                            sql.NullString
			addedAt                                                           Time
			location, joinedBy, baseID, temp, size, milk, strength, sweetener sql.NullString
			length, notes, drinkName                                          sql.NullString
			shots                                                             sql.NullInt64
			ownCup, fixed                                                     sql.NullBool
		}
		var u struct {
			id, name, createdBy sql.NullString
			createdAt, lastSeen Time
			oneOff              sql.NullBool
		}
		var sd struct {
			userID, baseID, temp, size, milk, strength, sweetener, length, notes, drinkName sql.NullString
			shots                                                                           sql.NullInt64
			ownCup                                                                          sql.NullBool
			updatedAt                                                                       Time
		}
		err := rows.Scan(&o.ID, &o.OwnerID, &o.Kind, &o.Status, &o.OwnerExcludedAt, &o.CreatedAt, &o.ClosedAt,
			&o.Code, &o.PreviousCode, &o.JoinsCloseAt, &o.MaxDrinks, &o.Name, &o.Location, &o.StatusMessage,
			&o.StatusAt,
			&it.orderID, &it.target, &it.addedAt, &it.location, &it.joinedBy, &it.baseID, &it.temp, &it.size,
			&it.milk, &it.strength, &it.sweetener, &it.length, &it.shots, &it.ownCup, &it.notes, &it.drinkName,
			&it.fixed,
			&u.id, &u.name, &u.createdAt, &u.createdBy, &u.oneOff, &u.lastSeen,
			&sd.userID, &sd.baseID, &sd.temp, &sd.size, &sd.milk, &sd.strength, &sd.sweetener, &sd.length,
			&sd.shots, &sd.ownCup, &sd.notes, &sd.drinkName, &sd.updatedAt)
		if err != nil {
			return nil, err
		}
		vo := byID[o.ID]
		if vo == nil {
			vo = &ViewOrder{Order: o}
			byID[o.ID] = vo
			out = append(out, vo)
		}
		if !it.orderID.Valid {
			continue
		}
		line := ViewLine{Item: OrderItem{OrderID: it.orderID.Int64, TargetUserID: it.target.String,
			AddedAt: it.addedAt, Location: nullPtr(it.location), JoinedBy: nullPtr(it.joinedBy),
			BaseID: nullPtr(it.baseID), Temp: nullPtr(it.temp), Size: nullPtr(it.size), Milk: nullPtr(it.milk),
			Strength: nullPtr(it.strength), Sweetener: nullPtr(it.sweetener), Length: nullPtr(it.length),
			Notes: nullPtr(it.notes), DrinkName: nullPtr(it.drinkName), DrinkFixed: it.fixed.Bool}}
		if it.shots.Valid {
			n := int(it.shots.Int64)
			line.Item.Shots = &n
		}
		if it.ownCup.Valid {
			b := it.ownCup.Bool
			line.Item.OwnCup = &b
		}
		if u.id.Valid {
			line.Person = &User{ID: u.id.String, DisplayName: nullPtr(u.name), CreatedAt: u.createdAt,
				CreatedBy: nullPtr(u.createdBy), OneOff: u.oneOff.Bool, LastActiveAt: u.lastSeen}
		}
		if sd.userID.Valid {
			s := &SavedDrink{UserID: sd.userID.String, UpdatedAt: sd.updatedAt, Drink: Drink{
				BaseID: sd.baseID.String, Temp: sd.temp.String, Size: nullPtr(sd.size), Milk: nullPtr(sd.milk),
				Strength: sd.strength.String, Sweetener: sd.sweetener.String, Length: nullPtr(sd.length),
				OwnCup: sd.ownCup.Bool, Notes: nullPtr(sd.notes), DrinkName: nullPtr(sd.drinkName)}}
			if sd.shots.Valid {
				n := int(sd.shots.Int64)
				s.Shots = &n
			}
			line.Usual = s
		}
		vo.Lines = append(vo.Lines, line)
	}
	return out, rows.Err()
}

// RoundLine is one line of an order being recorded as a round: the line,
// whether its person is a one-off guest, and their usual drink.
type RoundLine struct {
	Item  OrderItem
	Guest bool
	Usual *SavedDrink
}

// RoundLines loads the order's lines for the round log, in the order the
// Python app's statement returns them (rounds.py record_round).
func RoundLines(ctx context.Context, q DBTX, orderID int64) ([]RoundLine, error) {
	rows, err := q.QueryContext(ctx, `SELECT orderitem.order_id, orderitem.target_user_id, orderitem.added_at,
		orderitem.location, orderitem.joined_by, orderitem.base_id, orderitem.temp, orderitem.size, orderitem.milk,
		orderitem.strength, orderitem.sweetener, orderitem.length, orderitem.shots, orderitem.own_cup,
		orderitem.notes, orderitem.drink_name, orderitem.drink_fixed, user.one_off, saveddrink.user_id
		FROM orderitem LEFT OUTER JOIN user ON user.id = orderitem.target_user_id
		LEFT OUTER JOIN saveddrink ON saveddrink.user_id = orderitem.target_user_id
		WHERE orderitem.order_id = ?`, orderID)
	if err != nil {
		return nil, err
	}
	var out []RoundLine
	var withUsual []int
	for rows.Next() {
		var l RoundLine
		var oneOff sql.NullBool
		var usual sql.NullString
		i := &l.Item
		if err := rows.Scan(&i.OrderID, &i.TargetUserID, &i.AddedAt, &i.Location, &i.JoinedBy, &i.BaseID, &i.Temp,
			&i.Size, &i.Milk, &i.Strength, &i.Sweetener, &i.Length, &i.Shots, &i.OwnCup, &i.Notes, &i.DrinkName,
			&i.DrinkFixed, &oneOff, &usual); err != nil {
			rows.Close()
			return nil, err
		}
		l.Guest = oneOff.Bool
		if usual.Valid {
			withUsual = append(withUsual, len(out))
		}
		out = append(out, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, k := range withUsual {
		if out[k].Usual, err = GetSavedDrink(ctx, q, out[k].Item.TargetUserID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// InsertRound writes a round and its drinks.
func InsertRound(ctx context.Context, q DBTX, r *Round, drinks []RoundDrink) error {
	res, err := q.ExecContext(ctx, `INSERT INTO round (placed_at, drink_count, owner_id) VALUES (?, ?, ?)`,
		r.PlacedAt, r.DrinkCount, r.OwnerID)
	if err != nil {
		return err
	}
	if r.ID, err = res.LastInsertId(); err != nil {
		return err
	}
	for _, d := range drinks {
		if _, err := q.ExecContext(ctx, `INSERT INTO rounddrink (round_id, user_id, base_id, temp, size, milk,
			strength, sweetener, length, shots, own_cup, has_notes, guest) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.ID, d.UserID, d.BaseID, d.Temp, d.Size, d.Milk, d.Strength, d.Sweetener, d.Length, d.Shots,
			d.OwnCup, d.HasNotes, d.Guest); err != nil {
			return err
		}
	}
	return nil
}

// LiveOrdersWithFirstLine is every live order with when its first line was
// added (zero when it has none), for the sweep of expired orders.
func LiveOrdersWithFirstLine(ctx context.Context, q DBTX) ([]Order, []Time, error) {
	rows, err := q.QueryContext(ctx, `SELECT grouporder.id, grouporder.owner_id, grouporder.kind, grouporder.status,
		grouporder.owner_excluded_at, grouporder.created_at, grouporder.closed_at, grouporder.code,
		grouporder.previous_code, grouporder.joins_close_at, grouporder.max_drinks, grouporder.name,
		grouporder.location, grouporder.status_message, grouporder.status_at, min(orderitem.added_at)
		FROM grouporder LEFT OUTER JOIN orderitem ON orderitem.order_id = grouporder.id
		WHERE grouporder.status IN `+liveIn+` GROUP BY grouporder.id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var orders []Order
	var firsts []Time
	for rows.Next() {
		var o Order
		var first Time
		if err := rows.Scan(&o.ID, &o.OwnerID, &o.Kind, &o.Status, &o.OwnerExcludedAt, &o.CreatedAt, &o.ClosedAt,
			&o.Code, &o.PreviousCode, &o.JoinsCloseAt, &o.MaxDrinks, &o.Name, &o.Location, &o.StatusMessage,
			&o.StatusAt, &first); err != nil {
			return nil, nil, err
		}
		orders = append(orders, o)
		firsts = append(firsts, first)
	}
	return orders, firsts, rows.Err()
}

// FirstLineAdded is when the order's first line was added; zero when it has
// none.
func FirstLineAdded(ctx context.Context, q DBTX, orderID int64) (Time, error) {
	var t Time
	err := q.QueryRowContext(ctx, `SELECT min(added_at) FROM orderitem WHERE order_id = ?`, orderID).Scan(&t)
	return t, err
}

// ClosedOrdersBefore is the closed orders that closed before the time, for
// the daily prune.
func ClosedOrdersBefore(ctx context.Context, q DBTX, before Time) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM grouporder WHERE status NOT IN `+liveIn+` AND closed_at < ?`, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// DeleteOrder deletes an order row; its lines must already be gone.
func DeleteOrder(ctx context.Context, q DBTX, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM grouporder WHERE id = ?`, id)
	return err
}

// FixUsualDrinks copies each usual-drink line's drink onto the line, so that
// what was ordered no longer follows changes to the usual
// (sharing.py _fix_usual_drinks).
func FixUsualDrinks(ctx context.Context, q DBTX, orderID int64) error {
	_, err := q.ExecContext(ctx, `UPDATE orderitem SET
		base_id = (SELECT saveddrink.base_id FROM saveddrink WHERE saveddrink.user_id = orderitem.target_user_id),
		temp = (SELECT saveddrink.temp FROM saveddrink WHERE saveddrink.user_id = orderitem.target_user_id),
		size = (SELECT saveddrink.size FROM saveddrink WHERE saveddrink.user_id = orderitem.target_user_id),
		milk = (SELECT saveddrink.milk FROM saveddrink WHERE saveddrink.user_id = orderitem.target_user_id),
		strength = (SELECT saveddrink.strength FROM saveddrink WHERE saveddrink.user_id = orderitem.target_user_id),
		sweetener = (SELECT saveddrink.sweetener FROM saveddrink WHERE saveddrink.user_id = orderitem.target_user_id),
		length = (SELECT saveddrink.length FROM saveddrink WHERE saveddrink.user_id = orderitem.target_user_id),
		shots = (SELECT saveddrink.shots FROM saveddrink WHERE saveddrink.user_id = orderitem.target_user_id),
		own_cup = (SELECT saveddrink.own_cup FROM saveddrink WHERE saveddrink.user_id = orderitem.target_user_id),
		notes = (SELECT saveddrink.notes FROM saveddrink WHERE saveddrink.user_id = orderitem.target_user_id),
		drink_name = (SELECT saveddrink.drink_name FROM saveddrink WHERE saveddrink.user_id = orderitem.target_user_id),
		drink_fixed = 1
		WHERE orderitem.order_id = ? AND orderitem.base_id IS NULL
		AND EXISTS (SELECT * FROM saveddrink WHERE saveddrink.user_id = orderitem.target_user_id)`, orderID)
	return err
}
