package stats

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/uppertoe/caffeination-go/internal/store"
)

// When rounds happen, from the round log (stats_view.build_rounds).

var weekdays = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

// DayShare is one weekday's share of rounds with its Wilson interval.
type DayShare struct {
	Day                string
	Count              int
	Share, Low, High   float64
}

// Wedge is one quarter hour on the 24-hour dial.
type Wedge struct{ Path, Tip string }

// DialLabel is an hour label on the dial, placed by percent.
type DialLabel struct {
	X, Y  float64
	Label string
}

// Rounds is the "When rounds happen" section.
type Rounds struct {
	N     int
	Ready bool
	// HalfWindow is the stretch holding half of all rounds, as ("9:30 am",
	// "11 am").
	HalfWindow [2]string
	BusiestDay string // "" unless one day stands out beyond chance
	DayShares  []DayShare
	EvenShare  float64 // each day's share if rounds were spread evenly
	DayScale   float64 // the share drawn at full height
	EvenSpread float64 // the p-value against an even spread
	Dial       []Wedge
	DialArc    string
	DialLabels []DialLabel
}

// clock is "9:30 am", "11 am", "midday" or "2:15 pm".
func clock(minutes float64) string {
	t := pyMod(pyRound(minutes), 1440)
	h, m := t/60, t%60
	switch {
	case h == 12 && m == 0:
		return "midday"
	case h == 0 && m == 0:
		return "midnight"
	}
	hour := pyMod(h-1, 12) + 1
	s := strconv.Itoa(hour)
	if m != 0 {
		s += fmt.Sprintf(":%02d", m)
	}
	if h < 12 {
		return s + " am"
	}
	return s + " pm"
}

const (
	dialC   = 120
	dialIn  = 46
	dialLen = 66
)

func polar(minute, r float64) (float64, float64) {
	a := float64(minute/1440*2*math.Pi) - math.Pi/2 // midnight at the top
	return dialC + float64(r*math.Cos(a)), dialC + float64(r*math.Sin(a))
}

func dial(minutes []int, start, end int) ([]Wedge, string, []DialLabel) {
	perSlot := map[int]int{}
	peak := 0
	for _, m := range minutes {
		perSlot[m/15]++
		peak = max(peak, perSlot[m/15])
	}
	slots := make([]int, 0, len(perSlot))
	for s := range perSlot {
		slots = append(slots, s)
	}
	sort.Ints(slots)
	var wedges []Wedge
	for _, slot := range slots {
		k := perSlot[slot]
		a0, a1 := float64(slot*15)+1.5, float64(slot*15)+13.5
		r1 := dialIn + float64(float64(k)/float64(peak)*dialLen)
		x0, y0 := polar(a0, dialIn)
		x1, y1 := polar(a1, dialIn)
		x2, y2 := polar(a1, r1)
		x3, y3 := polar(a0, r1)
		path := fmt.Sprintf("M%s,%s A%d,%d 0 0 1 %s,%s L%s,%s A%s,%s 0 0 0 %s,%s Z",
			ff(x0, 1), ff(y0, 1), dialIn, dialIn, ff(x1, 1), ff(y1, 1), ff(x2, 1), ff(y2, 1),
			ff(r1, 1), ff(r1, 1), ff(x3, 1), ff(y3, 1))
		t0 := float64(slot * 15)
		wedges = append(wedges, Wedge{path, clock(t0) + " to " + clock(t0+15) + ": " + plural(k, "round", "rounds")})
	}
	r := dialIn - 7
	sx, sy := polar(float64(start), float64(r))
	ex, ey := polar(float64(end), float64(r))
	large := 0
	if pyMod(end-start, 1440) > 720 {
		large = 1
	}
	arc := fmt.Sprintf("M%s,%s A%d,%d 0 %d 1 %s,%s", ff(sx, 1), ff(sy, 1), r, r, large, ff(ex, 1), ff(ey, 1))
	var labels []DialLabel
	for h := 0; h < 24; h += 3 {
		x, y := polar(float64(h*60), dialIn+dialLen+12)
		labels = append(labels, DialLabel{x / (2 * dialC) * 100, y / (2 * dialC) * 100, clock(float64(h * 60))})
	}
	return wedges, arc, labels
}

// plural is "1 round" or "3 rounds".
func plural(k int, one, many string) string {
	if k == 1 {
		return strconv.Itoa(k) + " " + one
	}
	return strconv.Itoa(k) + " " + many
}

// BuildRounds reads the round log for the "When rounds happen" section.
// The statement is the Python app's, so that rows come in the same order,
// which settles ties for the busiest day.
func BuildRounds(ctx context.Context, db *sql.DB, tz *time.Location) (Rounds, error) {
	rows, err := db.QueryContext(ctx, "SELECT round.placed_at, round.drink_count \nFROM round")
	if err != nil {
		return Rounds{}, err
	}
	defer rows.Close()
	var local []time.Time
	for rows.Next() {
		var at store.Time
		var count int
		if err := rows.Scan(&at, &count); err != nil {
			return Rounds{}, err
		}
		local = append(local, at.In(tz))
	}
	if err := rows.Err(); err != nil {
		return Rounds{}, err
	}
	return buildRounds(local), nil
}

func buildRounds(local []time.Time) Rounds {
	out := Rounds{N: len(local), Ready: len(local) >= MinRounds}
	if !out.Ready {
		return out
	}
	minutes := make([]int, len(local))
	for i, t := range local {
		minutes[i] = t.Hour()*60 + t.Minute()
	}
	ws, we, _ := HalfWindow(minutes, 15)
	out.HalfWindow = [2]string{clock(float64(ws)), clock(float64(we))}

	// Weekdays as Python numbers them, Monday 0, counted in the order each
	// first appears, as a Python Counter keeps them.
	days := map[int]int{}
	var firstSeen []int
	for _, t := range local {
		d := (int(t.Weekday()) + 6) % 7
		if days[d] == 0 {
			firstSeen = append(firstSeen, d)
		}
		days[d]++
	}
	shown := 5
	if days[5] > 0 || days[6] > 0 {
		shown = 7
	}
	counts := make([]int, shown)
	for d := range shown {
		counts[d] = days[d]
	}
	out.EvenSpread = EvenSpreadP(counts, 1999, 0)
	if out.EvenSpread < 0.05 {
		best := firstSeen[0]
		for _, d := range firstSeen {
			if days[d] > days[best] {
				best = d
			}
		}
		out.BusiestDay = weekdays[best]
	}
	n := len(local)
	for d := range shown {
		lo, hi := Wilson(days[d], n)
		out.DayShares = append(out.DayShares, DayShare{weekdays[d], days[d], float64(days[d]) / float64(n), lo, hi})
		out.DayScale = math.Max(out.DayScale, hi)
	}
	out.EvenShare = 1 / float64(shown)
	out.Dial, out.DialArc, out.DialLabels = dial(minutes, ws, we)
	return out
}
