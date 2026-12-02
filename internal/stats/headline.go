package stats

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/store"
)

// The dashboard's way into the statistics page: one figure and a slim bar
// of the department's usual drinks (stats_view.py department_headline).

// headlineMinimum is how many usual drinks the card needs before it shows
// the bar.
const headlineMinimum = 3

// headlineSegments is the most segments the bar has; the rest are "Other".
const headlineSegments = 5

// headlineActiveWindow matches the roster's activity window.
const headlineActiveWindow = 90 * 24 * time.Hour

// Headline is the department's most common usual drink and the bar of all
// of them.
type Headline struct {
	Label    string // the most common usual drink
	Share    float64
	N        int
	Segments []HeadlineSegment
}

// HeadlineSegment is one drink's part of the bar.
type HeadlineSegment struct {
	Label  string
	Count  int
	Share  float64
	Start  float64 // percent along the bar
	Colour int     // 1 to 5, a categorical slot; 0 for "Other"
	Tip    string
}

// DepartmentHeadline counts the usual drinks of active colleagues, as the
// statistics page does by default, and returns nil when there are fewer
// than headlineMinimum.
func DepartmentHeadline(ctx context.Context, db *sql.DB, now time.Time) (*Headline, error) {
	rows, err := db.QueryContext(ctx, `SELECT saveddrink.base_id, user.last_active_at, user.created_at
		FROM saveddrink JOIN user ON user.id = saveddrink.user_id
		WHERE user.display_name IS NOT NULL AND user.one_off = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	labels := map[string]string{}
	for _, d := range menu.Drinks() {
		if !d.Named {
			labels[d.ID] = d.Display
		}
	}
	cutoff := now.Add(-headlineActiveWindow)
	type tally struct {
		label string
		k     int
	}
	var order []string
	counts := map[string]int{}
	for rows.Next() {
		var base string
		var last, created store.Time
		if err := rows.Scan(&base, &last, &created); err != nil {
			return nil, err
		}
		seen := last
		if seen.IsZero() {
			seen = created
		}
		if _, ok := labels[base]; !ok || seen.Before(cutoff) {
			continue
		}
		if _, ok := counts[base]; !ok {
			order = append(order, base)
		}
		counts[base]++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var tallies []tally
	n := 0
	for _, b := range order {
		tallies = append(tallies, tally{labels[b], counts[b]})
		n += counts[b]
	}
	// Most common first; drinks with the same count keep the order they
	// were first met, as Python's stable sort does.
	for i := 1; i < len(tallies); i++ {
		for j := i; j > 0 && tallies[j].k > tallies[j-1].k; j-- {
			tallies[j], tallies[j-1] = tallies[j-1], tallies[j]
		}
	}
	if n < headlineMinimum {
		return nil, nil
	}
	named := tallies
	if len(tallies) > headlineSegments {
		named = tallies[:headlineSegments-1]
	}
	h := &Headline{Label: tallies[0].label, Share: float64(tallies[0].k) / float64(n), N: n}
	start := 0.0
	total := strconv.Itoa(n)
	for i, t := range named {
		share := float64(t.k) / float64(n)
		h.Segments = append(h.Segments, HeadlineSegment{Label: t.label, Count: t.k, Share: share, Start: start * 100,
			Colour: i + 1, Tip: t.label + ": " + strconv.Itoa(t.k) + " of " + total + " usual drinks"})
		start += share
	}
	if len(named) < len(tallies) {
		k := n
		for _, t := range named {
			k -= t.k
		}
		h.Segments = append(h.Segments, HeadlineSegment{Label: "Other", Count: k, Share: float64(k) / float64(n),
			Start: start * 100, Tip: "Other drinks: " + strconv.Itoa(k) + " of " + total + " usual drinks"})
	}
	return h, nil
}
