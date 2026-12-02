package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/uppertoe/caffeination-go/internal/menu"
)

// The roster is every named person who is not a one-off guest
// (users.py ROSTER_FILTER).
const rosterWhere = `user.display_name IS NOT NULL AND user.one_off = 0`

// GetUser reads one person; ok is false when there is none.
func GetUser(ctx context.Context, q DBTX, id string) (User, bool, error) {
	u, err := ScanUser(q.QueryRowContext(ctx, `SELECT `+UserColumns+` FROM user WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	return u, err == nil, err
}

// FindUserByDisplayName finds a roster person by name, ignoring case as
// Python's str.lower() does, which SQLite's lower() cannot (it folds ASCII
// only). ok is false when no one has the name.
func FindUserByDisplayName(ctx context.Context, q DBTX, name string) (User, bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT user.id, user.display_name FROM user WHERE `+rosterWhere)
	if err != nil {
		return User{}, false, err
	}
	target := menu.Lower(menu.Strip(name))
	var match string
	for rows.Next() {
		var id, display string
		if err := rows.Scan(&id, &display); err != nil {
			rows.Close()
			return User{}, false, err
		}
		if match == "" && menu.Lower(display) == target {
			match = id
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil || match == "" {
		return User{}, false, err
	}
	return GetUser(ctx, q, match)
}

// CreateUser writes a new person.
func CreateUser(ctx context.Context, q DBTX, u User) error {
	_, err := q.ExecContext(ctx, `INSERT INTO user (id, display_name, created_at, created_by, one_off, last_active_at)
		VALUES (?, ?, ?, ?, ?, ?)`, u.ID, u.DisplayName, u.CreatedAt, u.CreatedBy, u.OneOff, u.LastActiveAt)
	return err
}

// SetDisplayName names (or renames) a person.
func SetDisplayName(ctx context.Context, q DBTX, id, name string) error {
	_, err := q.ExecContext(ctx, `UPDATE user SET display_name = ? WHERE id = ?`, name, id)
	return err
}

// SetLastActive records a sign of life.
func SetLastActive(ctx context.Context, q DBTX, id string, at Time) error {
	_, err := q.ExecContext(ctx, `UPDATE user SET last_active_at = ? WHERE id = ?`, at, id)
	return err
}

// NamedUser is a roster person with their usual drink's till line ("" when
// they have none), for the onboarding list.
type NamedUser struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	DrinkLine   string `json:"drink_line"`
}

// lineColumns are the saved drink's columns in menu.LineFields order.
const lineColumns = `saveddrink.base_id, saveddrink.length, saveddrink.size, saveddrink.temp, saveddrink.strength,
	saveddrink.milk, saveddrink.sweetener, saveddrink.notes, saveddrink.shots, saveddrink.own_cup, saveddrink.drink_name`

// lineDrink holds lineColumns as read from an outer join, where every column
// may be NULL.
type lineDrink struct {
	baseID, length, size, temp, strength, milk, sweetener, notes, drinkName sql.NullString
	shots                                                                   sql.NullInt64
	ownCup                                                                  sql.NullBool
}

func (l *lineDrink) dest() []any {
	return []any{&l.baseID, &l.length, &l.size, &l.temp, &l.strength, &l.milk, &l.sweetener, &l.notes,
		&l.shots, &l.ownCup, &l.drinkName}
}

func nullPtr(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	return &s.String
}

// line is the till line, or "" when there is no drink.
func (l *lineDrink) line() string {
	if !l.baseID.Valid {
		return ""
	}
	c := menu.Choice{BaseID: l.baseID.String, Temp: l.temp.String, Size: nullPtr(l.size), Milk: nullPtr(l.milk),
		Strength: l.strength.String, Sweetener: l.sweetener.String, Length: nullPtr(l.length),
		Notes: nullPtr(l.notes), DrinkName: nullPtr(l.drinkName), OwnCup: l.ownCup.Bool}
	if l.shots.Valid {
		n := int(l.shots.Int64)
		c.Shots = &n
	}
	return menu.FormatLine(c)
}

// NamedUsersWithLines is every roster person with their drink's line, in the
// Python app's order: SQLite's lower() of the name (users.py
// named_users_with_lines).
func NamedUsersWithLines(ctx context.Context, q DBTX) ([]NamedUser, error) {
	rows, err := q.QueryContext(ctx, `SELECT user.id, user.display_name, `+lineColumns+`
		FROM user LEFT OUTER JOIN saveddrink ON saveddrink.user_id = user.id
		WHERE `+rosterWhere+` ORDER BY lower(user.display_name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NamedUser{}
	for rows.Next() {
		var u NamedUser
		var d lineDrink
		if err := rows.Scan(append([]any{&u.ID, &u.DisplayName}, d.dest()...)...); err != nil {
			return nil, err
		}
		u.DrinkLine = d.line()
		out = append(out, u)
	}
	return out, rows.Err()
}

// RosterEntry is one person the buyer can add: plain columns, as the Python
// app's RosterEntry.
type RosterEntry struct {
	ID          string
	DisplayName string
	Line        string
	InOrder     bool
	// Active is false when they have shown no sign of life within the
	// activity window.
	LastSeen Time
}

// RosterWithDrinks is every roster person with a usual drink apart from
// ownerID, ordered by SQLite's lower() of the name (orders.py
// load_order_view, the roster). LastSeen is their last sign of life, or
// when they were created.
func RosterWithDrinks(ctx context.Context, q DBTX, ownerID string) ([]RosterEntry, error) {
	rows, err := q.QueryContext(ctx, `SELECT user.id, user.display_name, user.last_active_at, user.created_at, `+lineColumns+`
		FROM user JOIN saveddrink ON saveddrink.user_id = user.id
		WHERE `+rosterWhere+` AND user.id != ? ORDER BY lower(user.display_name)`, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RosterEntry
	for rows.Next() {
		var e RosterEntry
		var last, created Time
		var d lineDrink
		if err := rows.Scan(append([]any{&e.ID, &e.DisplayName, &last, &created}, d.dest()...)...); err != nil {
			return nil, err
		}
		e.Line = d.line()
		e.LastSeen = last
		if last.IsZero() {
			e.LastSeen = created
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// OpenOrdersWith counts the live orders of other buyers that the person is
// in, for the Delete dialog.
func OpenOrdersWith(ctx context.Context, q DBTX, userID string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(DISTINCT orderitem.order_id) FROM orderitem
		JOIN grouporder ON grouporder.id = orderitem.order_id
		WHERE orderitem.target_user_id = ? AND grouporder.owner_id != ? AND grouporder.status IN `+liveIn,
		userID, userID).Scan(&n)
	return n, err
}
