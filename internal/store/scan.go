package store

// Column lists and row readers for every table, so that each area of the app
// reads rows the same way. A reader takes anything with Scan: *sql.Row or
// *sql.Rows.

type scanner interface{ Scan(dest ...any) error }

// UserColumns selects a user row, in ScanUser's order.
const UserColumns = `id, display_name, created_at, created_by, one_off, last_active_at`

// ScanUser reads UserColumns.
func ScanUser(r scanner) (User, error) {
	var u User
	err := r.Scan(&u.ID, &u.DisplayName, &u.CreatedAt, &u.CreatedBy, &u.OneOff, &u.LastActiveAt)
	return u, err
}

// SavedDrinkColumns selects a saveddrink row, in ScanSavedDrink's order.
const SavedDrinkColumns = `user_id, base_id, temp, size, milk, strength, sweetener, length, shots, own_cup, notes, drink_name, updated_at`

// ScanSavedDrink reads SavedDrinkColumns.
func ScanSavedDrink(r scanner) (SavedDrink, error) {
	var d SavedDrink
	err := r.Scan(&d.UserID, &d.BaseID, &d.Temp, &d.Size, &d.Milk, &d.Strength, &d.Sweetener,
		&d.Length, &d.Shots, &d.OwnCup, &d.Notes, &d.DrinkName, &d.UpdatedAt)
	return d, err
}

// OrderColumns selects a grouporder row, in ScanOrder's order.
const OrderColumns = `id, owner_id, kind, status, owner_excluded_at, created_at, closed_at, code, previous_code,
	joins_close_at, max_drinks, name, location, status_message, status_at`

// ScanOrder reads OrderColumns.
func ScanOrder(r scanner) (Order, error) {
	var o Order
	err := r.Scan(&o.ID, &o.OwnerID, &o.Kind, &o.Status, &o.OwnerExcludedAt, &o.CreatedAt, &o.ClosedAt,
		&o.Code, &o.PreviousCode, &o.JoinsCloseAt, &o.MaxDrinks, &o.Name, &o.Location, &o.StatusMessage, &o.StatusAt)
	return o, err
}

// OrderItemColumns selects an orderitem row, in ScanOrderItem's order.
const OrderItemColumns = `order_id, target_user_id, added_at, location, joined_by, base_id, temp, size, milk,
	strength, sweetener, length, shots, own_cup, notes, drink_name, drink_fixed`

// ScanOrderItem reads OrderItemColumns.
func ScanOrderItem(r scanner) (OrderItem, error) {
	var i OrderItem
	err := r.Scan(&i.OrderID, &i.TargetUserID, &i.AddedAt, &i.Location, &i.JoinedBy, &i.BaseID, &i.Temp,
		&i.Size, &i.Milk, &i.Strength, &i.Sweetener, &i.Length, &i.Shots, &i.OwnCup, &i.Notes, &i.DrinkName, &i.DrinkFixed)
	return i, err
}

// PlaceNameColumns selects a placename row, in ScanPlaceName's order.
const PlaceNameColumns = `"key", name, uses, last_used_at`

// ScanPlaceName reads PlaceNameColumns.
func ScanPlaceName(r scanner) (PlaceName, error) {
	var p PlaceName
	err := r.Scan(&p.Key, &p.Name, &p.Uses, &p.LastUsedAt)
	return p, err
}

// RoundColumns selects a round row, in ScanRound's order.
const RoundColumns = `id, placed_at, drink_count, owner_id`

// ScanRound reads RoundColumns.
func ScanRound(r scanner) (Round, error) {
	var x Round
	err := r.Scan(&x.ID, &x.PlacedAt, &x.DrinkCount, &x.OwnerID)
	return x, err
}

// RoundDrinkColumns selects a rounddrink row, in ScanRoundDrink's order.
const RoundDrinkColumns = `id, round_id, user_id, base_id, temp, size, milk, strength, sweetener, length, shots,
	own_cup, has_notes, guest`

// ScanRoundDrink reads RoundDrinkColumns.
func ScanRoundDrink(r scanner) (RoundDrink, error) {
	var d RoundDrink
	err := r.Scan(&d.ID, &d.RoundID, &d.UserID, &d.BaseID, &d.Temp, &d.Size, &d.Milk, &d.Strength,
		&d.Sweetener, &d.Length, &d.Shots, &d.OwnCup, &d.HasNotes, &d.Guest)
	return d, err
}

// DrinkChangeColumns selects a drinkchange row, in ScanDrinkChange's order.
const DrinkChangeColumns = `id, user_id, changed_at, changed_by, base_id, temp, size, milk, strength, sweetener,
	length, shots, own_cup, drink_name`

// ScanDrinkChange reads DrinkChangeColumns.
func ScanDrinkChange(r scanner) (DrinkChange, error) {
	var d DrinkChange
	err := r.Scan(&d.ID, &d.UserID, &d.ChangedAt, &d.ChangedBy, &d.BaseID, &d.Temp, &d.Size, &d.Milk,
		&d.Strength, &d.Sweetener, &d.Length, &d.Shots, &d.OwnCup, &d.DrinkName)
	return d, err
}
