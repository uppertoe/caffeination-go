package stats

import (
	"context"
	"database/sql"
	"time"

	"github.com/uppertoe/caffeination-go/internal/menu"
)

// Needs are the thresholds the waiting sections name.
type Needs struct {
	Rounds, EachSide, Gaps, Attendance, Size int
}

// Page is everything the statistics page shows (stats_page.stats_context).
type Page struct {
	Who         string
	HasOwn      bool
	Board       Board
	Fingerprint []FingerprintRow
	// Unusual and Caffeine are nil when no one in the group has a usual
	// drink.
	Unusual       *Unusual
	Chosen        Options
	Caffeine      *Caffeine
	Pairs         []*PairView
	Randomisation *Randomisation // nil below MinForPairing drinks
	Seen, Hits    int
	Rounds        Rounds
	RoundPanels   RoundPanels
	Needs         Needs
}

// BuildPage loads the saved drinks and the round log once and builds every
// section, for the colleagues who ("active" or "all") and the viewer. now
// is the clock, and tz the time zone the rounds are counted in.
//
// The Python app first closes every expired order, so that it is logged as
// a round (orders.purge_all_expired_orders). That belongs to the orders
// package, which is not on this branch: the handler should call it before
// BuildPage once it exists.
func BuildPage(ctx context.Context, db *sql.DB, viewerID, who string, now time.Time, tz *time.Location) (*Page, error) {
	everyone, err := LoadUsuals(ctx, db, now)
	if err != nil {
		return nil, err
	}
	usuals := UsualsFor(everyone, who)
	var own *Usual
	for i := range usuals {
		if usuals[i].UserID == viewerID {
			own = &usuals[i]
			break
		}
	}
	board := BuildBoard(usuals)
	// The unusual-drink section starts on the viewer's usual drink, or on
	// the department's most common one for someone who has not saved a
	// drink.
	var chosen Options
	switch {
	case own != nil:
		chosen = own.Options
	case len(usuals) > 0:
		// Not board.TopLine, which is empty when no order is clearly ahead.
		top := mostCommon(countLines(usuals))[0].line
		for _, u := range usuals {
			if u.Line == top {
				chosen = u.Options
				break
			}
		}
	default:
		chosen, _ = ChosenFromForm(menu.Form{"base_id": menu.Drinks()[0].ID})
	}
	p := &Page{
		Who: who, HasOwn: own != nil, Board: board, Chosen: chosen,
		Pairs:         BuildPairs(usuals),
		Randomisation: BuildRandomisation(usuals, 1),
		Seen:          1,
		Needs:         Needs{MinRounds, MinEachSide, MinGaps, MinForAttendance, MinForSize},
	}
	if own != nil {
		p.Fingerprint = BuildFingerprint(board, &own.Options)
	} else {
		p.Fingerprint = BuildFingerprint(board, nil)
	}
	if len(usuals) > 0 {
		p.Unusual = BuildUnusual(usuals, chosen, viewerID)
		p.Caffeine = BuildCaffeine(usuals, viewerID)
	}
	if p.Rounds, err = BuildRounds(ctx, db, tz); err != nil {
		return nil, err
	}
	rounds, err := loadRounds(ctx, db, tz)
	if err != nil {
		return nil, err
	}
	p.RoundPanels = buildRoundPanels(rounds, usuals, viewerID, now)
	return p, nil
}
