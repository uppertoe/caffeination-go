package store

import "context"

// OrderWithPreviousCode is the newest of the given orders whose previous
// code was the code; nil when none was.
func OrderWithPreviousCode(ctx context.Context, q DBTX, code string, ids []int64) (*Order, error) {
	var best *Order
	for _, id := range ids {
		o, err := GetOrder(ctx, q, id)
		if err != nil {
			return nil, err
		}
		if o != nil && o.PreviousCode != nil && *o.PreviousCode == code && (best == nil || o.ID > best.ID) {
			best = o
		}
	}
	return best, nil
}

// RecentlyClosedWithCode is the order that most recently closed with the
// code; nil when none has.
func RecentlyClosedWithCode(ctx context.Context, q DBTX, code string) (*Order, error) {
	return orderOrNil(q.QueryRowContext(ctx, `SELECT `+OrderColumns+` FROM grouporder
		WHERE code = ? AND closed_at IS NOT NULL ORDER BY closed_at DESC`, code))
}

// JoinerLines is the order's lines that the joiner added (joined_by is
// joinerKey) or that are the person userID's, with their people and usual
// drinks, oldest first. Either may be "" for none.
func JoinerLines(ctx context.Context, q DBTX, orderID int64, joinerKey, userID string) ([]ViewLine, error) {
	rows, err := q.QueryContext(ctx, `SELECT orderitem.target_user_id FROM orderitem JOIN user ON user.id = orderitem.target_user_id
		WHERE orderitem.order_id = ? AND ((? != '' AND orderitem.joined_by = ?) OR (? != '' AND orderitem.target_user_id = ?))
		ORDER BY orderitem.added_at`, orderID, joinerKey, joinerKey, userID, userID)
	if err != nil {
		return nil, err
	}
	var targets []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			rows.Close()
			return nil, err
		}
		targets = append(targets, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []ViewLine
	for _, t := range targets {
		item, err := GetOrderItem(ctx, q, orderID, t)
		if err != nil {
			return nil, err
		}
		u, found, err := GetUser(ctx, q, t)
		if err != nil {
			return nil, err
		}
		if item == nil || !found {
			continue
		}
		usual, err := GetSavedDrink(ctx, q, t)
		if err != nil {
			return nil, err
		}
		out = append(out, ViewLine{Item: *item, Person: &u, Usual: usual})
	}
	return out, nil
}

// LinesWithDrinks counts the order's lines that have a drink, one-off or
// usual.
func LinesWithDrinks(ctx context.Context, q DBTX, orderID int64) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM orderitem
		LEFT OUTER JOIN saveddrink ON saveddrink.user_id = orderitem.target_user_id
		WHERE orderitem.order_id = ? AND (orderitem.base_id IS NOT NULL OR saveddrink.user_id IS NOT NULL)`,
		orderID).Scan(&n)
	return n, err
}

// LinesJoinedBy counts the order's lines a joiner added.
func LinesJoinedBy(ctx context.Context, q DBTX, orderID int64, joinerKey string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM orderitem WHERE order_id = ? AND joined_by = ?`,
		orderID, joinerKey).Scan(&n)
	return n, err
}

// JoinedItems is the order's lines that were added by code.
func JoinedItems(ctx context.Context, q DBTX, orderID int64) ([]OrderItem, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+OrderItemColumns+` FROM orderitem
		WHERE order_id = ? AND joined_by IS NOT NULL`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OrderItem
	for rows.Next() {
		i, err := ScanOrderItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// RecordPlace counts a use of a delivery location.
func RecordPlace(ctx context.Context, q DBTX, key, name string, now Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO placename ("key", name, uses, last_used_at) VALUES (?, ?, 1, ?)
		ON CONFLICT ("key") DO UPDATE SET name = excluded.name, uses = uses + 1, last_used_at = excluded.last_used_at`,
		key, name, now)
	return err
}

// PlaceNames is the most used location names since the time, most used
// first.
func PlaceNames(ctx context.Context, q DBTX, since Time, limit int) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT name FROM placename WHERE last_used_at >= ?
		ORDER BY uses DESC, name LIMIT ?`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// SameGuest is a guest the joiner already added to the order with this name
// and drink, as their usual; nil when there is none.
func SameGuest(ctx context.Context, q DBTX, orderID int64, joinerKey, name string, drink Drink) (*User, error) {
	rows, err := q.QueryContext(ctx, `SELECT user.id FROM user
		JOIN orderitem ON orderitem.target_user_id = user.id JOIN saveddrink ON saveddrink.user_id = user.id
		WHERE orderitem.order_id = ? AND orderitem.joined_by = ? AND orderitem.base_id IS NULL
		AND user.one_off = 1 AND user.display_name = ?`, orderID, joinerKey, name)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		saved, err := GetSavedDrink(ctx, q, id)
		if err != nil {
			return nil, err
		}
		if saved != nil && sameDrink(saved.Drink, drink) {
			u, _, err := GetUser(ctx, q, id)
			if err != nil {
				return nil, err
			}
			return &u, nil
		}
	}
	return nil, nil
}

func sameDrink(a, b Drink) bool {
	eq := func(x, y *string) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	eqi := func(x, y *int) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	return a.BaseID == b.BaseID && a.Temp == b.Temp && eq(a.Size, b.Size) && eq(a.Milk, b.Milk) &&
		a.Strength == b.Strength && a.Sweetener == b.Sweetener && eq(a.Length, b.Length) && eqi(a.Shots, b.Shots) &&
		a.OwnCup == b.OwnCup && eq(a.Notes, b.Notes) && eq(a.DrinkName, b.DrinkName)
}
