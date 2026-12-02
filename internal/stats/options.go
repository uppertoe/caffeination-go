package stats

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/store"
)

// Options is a drink as its applicable options only (stats_view.as_options):
// a nil option does not apply to the drink, such as milk on a long black or
// size on a piccolo, and such drinks are left out of that option's shares
// and pairings.
type Options struct {
	BaseID    string
	Temp      *string
	Size      *string
	Milk      *string
	Strength  *string
	Sweetener *string
	Length    *string
	Shots     *int
}

// Axes are the options a drink is made of, in the order of the Python
// app's DOMAINS.
var Axes = []string{"base_id", "temp", "size", "milk", "strength", "sweetener", "length", "shots"}

// Value returns one option's value as text, and false when the option does
// not apply.
func (o Options) Value(axis string) (string, bool) {
	var p *string
	switch axis {
	case "base_id":
		return o.BaseID, true
	case "temp":
		p = o.Temp
	case "size":
		p = o.Size
	case "milk":
		p = o.Milk
	case "strength":
		p = o.Strength
	case "sweetener":
		p = o.Sweetener
	case "length":
		p = o.Length
	case "shots":
		if o.Shots == nil {
			return "", false
		}
		return strconv.Itoa(*o.Shots), true
	}
	if p == nil {
		return "", false
	}
	return *p, true
}

// asMap is the drink as the unusualness model reads it.
func (o Options) asMap() map[string]string {
	m := make(map[string]string, len(Axes))
	for _, a := range Axes {
		if v, ok := o.Value(a); ok {
			m[a] = v
		}
	}
	return m
}

// key identifies the options exactly, for counting equal drinks.
func (o Options) key() string {
	s := ""
	for _, a := range Axes {
		v, ok := o.Value(a)
		if ok {
			s += "1" + v + "\x00"
		} else {
			s += "0\x00"
		}
	}
	return s
}

// AsOptions keeps the options that apply to the drink (as_options).
func AsOptions(baseID, temp string, size, milk *string, strength, sweetener string, length *string, shots *int) Options {
	d, known := menu.Get(baseID)
	o := Options{BaseID: baseID, Sweetener: ptr(sweetener)}
	if known && (d.AllowsIced || d.AllowsExtraHot()) {
		o.Temp = ptr(temp)
	}
	if known && d.Sized {
		o.Size = size
	}
	if known && d.MilkPolicy == menu.MilkRequired {
		o.Milk = milk
	}
	if known && d.AllowsStrength {
		o.Strength = ptr(strength)
	}
	if known && d.HasLength {
		o.Length = length
	}
	if known && len(d.ShotChoices) > 0 {
		o.Shots = shots
	}
	return o
}

func ptr[T any](v T) *T { return &v }

func or(p *string, fallback string) string {
	if p == nil {
		return fallback
	}
	return *p
}

// strength is the strength the caffeine estimate reads: regular where the
// option does not apply.
func (o Options) strength() string { return or(o.Strength, menu.StrengthRegular) }

// LineFor is the order line for a drink's options, without notes or own
// cup (line_for).
func LineFor(o Options) string {
	return menu.FormatLine(menu.Choice{
		BaseID: o.BaseID, Length: o.Length, Size: o.Size, Temp: or(o.Temp, menu.TempHot),
		Strength: o.strength(), Milk: o.Milk, Sweetener: or(o.Sweetener, ""), Shots: o.Shots,
	})
}

// ChosenFromForm is the drink picked in the unusual-drink panel, normalised
// by the same rules as a save (chosen_from_form). ok is false for a drink
// not on the menu or one named in free text.
func ChosenFromForm(form menu.Form) (Options, bool) {
	c, ok := menu.Normalize(form["base_id"], form)
	if !ok {
		return Options{}, false
	}
	if d, _ := menu.Get(c.BaseID); d.Named {
		return Options{}, false
	}
	return AsOptions(c.BaseID, c.Temp, c.Size, c.Milk, c.Strength, c.Sweetener, c.Length, c.Shots), true
}

// Usual is one colleague's usual drink.
type Usual struct {
	UserID  string
	Options Options
	Line    string
	Active  bool // seen within ActiveWindow
}

// ActiveWindow is how recently a colleague must have been seen to count as
// active (orders.ACTIVE_WINDOW).
//
// The merge may find this beside the other agent's headline.go, which needs
// the same window: keep one.
const ActiveWindow = 90 * 24 * time.Hour

// LoadUsuals reads every roster person's usual drink, marking those seen
// within ActiveWindow of now (load_usuals(session, "all")). Drinks no longer
// on the menu and drinks named in free text are left out. The statement is
// the Python app's, word for word, so that SQLite returns the rows in the
// same order: the random allocations follow that order.
//
// The other agent's headline.go loads usual drinks too; the merge may
// reconcile the two.
func LoadUsuals(ctx context.Context, db *sql.DB, now time.Time) ([]Usual, error) {
	rows, err := db.QueryContext(ctx, `SELECT user.id, user.last_active_at, user.created_at, saveddrink.base_id, saveddrink."temp", saveddrink.size, saveddrink.milk, saveddrink.strength, saveddrink.sweetener, saveddrink.length, saveddrink.shots
FROM user JOIN saveddrink ON saveddrink.user_id = user.id
WHERE user.display_name IS NOT NULL AND user.one_off = 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cutoff := now.UTC().Add(-ActiveWindow)
	var out []Usual
	for rows.Next() {
		var (
			id                        string
			last, created             store.Time
			base, temp, strength, swt string
			size, milk, length        *string
			shots                     *int
		)
		if err := rows.Scan(&id, &last, &created, &base, &temp, &size, &milk, &strength, &swt, &length, &shots); err != nil {
			return nil, err
		}
		seen := last
		if seen.IsZero() {
			seen = created
		}
		d, ok := menu.Get(base)
		if !ok || d.Named {
			continue
		}
		o := AsOptions(base, temp, size, milk, strength, swt, length, shots)
		out = append(out, Usual{id, o, LineFor(o), !seen.Before(cutoff)})
	}
	return out, rows.Err()
}

// UsualsFor is everyone for who "all", and active colleagues otherwise.
func UsualsFor(everyone []Usual, who string) []Usual {
	if who == "all" {
		return everyone
	}
	var out []Usual
	for _, u := range everyone {
		if u.Active {
			out = append(out, u)
		}
	}
	return out
}

// Who is the colleagues filter as the page reads it: "all" or "active".
func Who(s string) string {
	if s == "all" {
		return "all"
	}
	return "active"
}
