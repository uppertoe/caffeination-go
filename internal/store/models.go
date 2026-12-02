package store

// One struct per table, field for field as the Python app's models.py has
// them. A nullable column is a pointer, or a Time whose zero value is NULL.

// Order statuses. Live orders are open (taking drinks), or placed at the
// café and not yet back; a buyer has at most one live everyday order.
const (
	StatusOpen      = "open"
	StatusOrdered   = "ordered"
	StatusOnTheWay  = "on_the_way"
	StatusReady     = "ready"
	StatusCancelled = "cancelled"
	StatusExpired   = "expired"

	KindEveryday = "everyday"
	KindAdvance  = "advance"
)

// LiveStatuses are the statuses of an order that is still under way.
var LiveStatuses = []string{StatusOpen, StatusOrdered, StatusOnTheWay}

// IsLive reports whether status is one of LiveStatuses.
func IsLive(status string) bool {
	for _, s := range LiveStatuses {
		if s == status {
			return true
		}
	}
	return false
}

// User is a person: on the roster once named, or a one-off guest in their
// creator's order. Unnamed visitors are never written.
type User struct {
	ID          string
	DisplayName *string
	CreatedAt   Time
	// CreatedBy is who created this person on someone else's behalf; nil
	// when they named themselves.
	CreatedBy *string
	// OneOff guests live only in their creator's order: kept off the roster
	// and the name search, and deleted on removal.
	OneOff bool
	// LastActiveAt is the last sign of life, which drives the roster's
	// active and inactive split. NULL only on rows from before the column.
	LastActiveAt Time
}

// Name is the display name, or "" for an unnamed visitor.
func (u User) Name() string {
	if u.DisplayName == nil {
		return ""
	}
	return *u.DisplayName
}

// Drink holds the option columns that saveddrink, orderitem, rounddrink and
// drinkchange share. Enum values are stored as their string ids.
type Drink struct {
	BaseID    string
	Temp      string
	Size      *string
	Milk      *string
	Strength  string
	Sweetener string
	Length    *string // macchiato only: "short" or "long"
	Shots     *int    // only for drinks with shot choices
	OwnCup    bool
	Notes     *string
	DrinkName *string // the "Something else" drink, as typed
}

// SavedDrink is a person's usual drink: one per person.
type SavedDrink struct {
	UserID string
	Drink
	UpdatedAt Time
}

// Order is a group order, stored in grouporder ("order" is an SQL keyword).
// The row outlives its lines: closing an order deletes its items but keeps
// the row with its closing status, so that people who joined can be told how
// it ended. Closed rows are pruned after a day.
type Order struct {
	ID      int64
	OwnerID string
	Kind    string // KindEveryday or KindAdvance
	Status  string
	// OwnerExcludedAt is set while the owner is buying for others but not
	// themselves; otherwise the owner is in the order implicitly.
	OwnerExcludedAt Time
	CreatedAt       Time
	ClosedAt        Time

	// Sharing: an order is shared once it has a code, unique among live
	// orders and released when the order closes.
	Code         *string
	PreviousCode *string
	JoinsCloseAt Time
	MaxDrinks    int
	Name         *string
	Location     *string

	// The buyer's latest update to everyone who joined.
	StatusMessage *string
	StatusAt      Time
}

// OrderItem is one person in an order, never the owner. The line uses the
// person's usual drink unless BaseID is set, when the option fields are a
// one-off for this order.
type OrderItem struct {
	OrderID      int64
	TargetUserID string
	AddedAt      Time
	// Location is where to bring the drink; nil means it is collected from
	// the buyer.
	Location *string
	// JoinedBy is who added the line by code: a user id, or a guest device's
	// joiner id. Nil for lines the buyer added from the roster.
	JoinedBy *string

	// A one-off drink for this order, all nil for the person's usual.
	BaseID    *string
	Temp      *string
	Size      *string
	Milk      *string
	Strength  *string
	Sweetener *string
	Length    *string
	Shots     *int
	OwnCup    *bool
	Notes     *string
	DrinkName *string
	// DrinkFixed is set when Ordered copied the usual drink into the fields
	// above, so a later change to the usual cannot change what was ordered.
	DrinkFixed bool
}

// PlaceName is a delivery location someone typed, kept to suggest next time.
// It deliberately holds no link to any person or order.
type PlaceName struct {
	Key        string // the name, case-folded
	Name       string // as most recently typed
	Uses       int
	LastUsedAt Time
}

// Round is one closed order in the statistics.
type Round struct {
	ID         int64
	PlacedAt   Time
	DrinkCount int
	OwnerID    *string
}

// RoundDrink is one drink in a round, as it was ordered.
type RoundDrink struct {
	ID        int64
	RoundID   int64
	UserID    *string // nil for guests and detached rows
	BaseID    string
	Temp      string
	Size      *string
	Milk      *string
	Strength  string
	Sweetener string
	Length    *string
	Shots     *int
	OwnCup    bool
	HasNotes  bool
	Guest     bool
}

// DrinkChange is a usual drink as it stood after a save that changed it.
type DrinkChange struct {
	ID        int64
	UserID    string
	ChangedAt Time
	ChangedBy *string // nil when the person saved it themselves
	BaseID    string
	Temp      string
	Size      *string
	Milk      *string
	Strength  string
	Sweetener string
	Length    *string
	Shots     *int
	OwnCup    bool
	DrinkName *string
}
