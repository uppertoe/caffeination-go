package store

import "context"

// OrdersOwnedBy is every order the person bought, oldest first.
func OrdersOwnedBy(ctx context.Context, q DBTX, ownerID string) ([]Order, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+OrderColumns+` FROM grouporder WHERE owner_id = ? ORDER BY id`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Order
	for rows.Next() {
		o, err := ScanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// DeleteUserRows deletes a person, their lines in other orders, their usual
// drink and its history, detaches the people they created, and keeps their
// rounds without the link to them. Their own orders are dealt with first
// (orders.DeleteUser).
func DeleteUserRows(ctx context.Context, q DBTX, userID string) error {
	for _, stmt := range []string{
		`DELETE FROM orderitem WHERE target_user_id = ?`,
		`UPDATE user SET created_by = NULL WHERE created_by = ?`,
		`DELETE FROM saveddrink WHERE user_id = ?`,
		`DELETE FROM drinkchange WHERE user_id = ?`,
		`UPDATE rounddrink SET user_id = NULL WHERE user_id = ?`,
		`UPDATE round SET owner_id = NULL WHERE owner_id = ?`,
		`DELETE FROM user WHERE id = ?`,
	} {
		if _, err := q.ExecContext(ctx, stmt, userID); err != nil {
			return err
		}
	}
	return nil
}
