package stats

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/uppertoe/caffeination-go/internal/menu"
)

// The department-now sections (stats_view.py): what the department drinks,
// how unusual a drink is, and caffeine, laid out as plain numbers (SVG
// coordinates included) so that the templates only draw.

const (
	// MinRounds is the number of rounds from which the round charts appear.
	MinRounds = 5
	// MinForPairing is the number of drinks needed before a pairing is
	// tested.
	MinForPairing = 12

	// ChartW and the bean sizes are the SVG geometry the bean charts share,
	// in viewBox units.
	ChartW  = 600
	BeanW   = 18
	BeanH   = 12
	beanGap = 2
)

// drinkLabels are the menu's drinks apart from the one named in free text,
// in menu order (DRINK_LABELS).
var drinkLabels = func() menu.Labels {
	var l menu.Labels
	for _, d := range menu.Drinks() {
		if !d.Named {
			l = append(l, menu.Option{Value: d.ID, Label: d.Display})
		}
	}
	return l
}()

var (
	lengthLabels = menu.Labels{{Value: menu.LengthShort, Label: "Short"}, {Value: menu.LengthLong, Label: "Long"}}
	shotLabels   = menu.Labels{{Value: "1", Label: "Single"}, {Value: "2", Label: "Double"}}
)

func values(l menu.Labels) []string {
	out := make([]string, len(l))
	for i, o := range l {
		out[i] = o.Value
	}
	return out
}

// domains are the options with every value each can take (DOMAINS).
var domains = []Domain{
	{"base_id", values(drinkLabels)},
	{"temp", menu.Temps},
	{"size", menu.Sizes},
	{"milk", menu.Milks},
	{"strength", menu.Strengths},
	{"sweetener", menu.Sweeteners},
	{"length", menu.Lengths},
	{"shots", []string{"1", "2"}},
}

// ---------------------------------------------------------------------------
// Bean charts.

// Bean is one colleague's usual drink on a bean chart.
type Bean struct {
	X, Y float64
	Tip  string
	Mine bool
}

// BeanChart is a chart of stacked beans.
type BeanChart struct {
	Beans  []Bean
	Height int
}

type beanItem struct {
	col  int
	tip  string
	mine bool
}

// stackBeans lays out items as bottom-up stacks of beans; the viewer's own
// bean goes on top of its stack, where it is easy to find.
func stackBeans(items []beanItem, columns, minRows int) BeanChart {
	sorted := append([]beanItem(nil), items...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].col != sorted[j].col {
			return sorted[i].col < sorted[j].col
		}
		return !sorted[i].mine && sorted[j].mine
	})
	heights := map[int]int{}
	colW := float64(ChartW) / float64(columns)
	type placed struct {
		col, row int
		tip      string
		mine     bool
	}
	var ps []placed
	tallest := minRows
	for _, it := range sorted {
		ps = append(ps, placed{it.col, heights[it.col], it.tip, it.mine})
		heights[it.col]++
		tallest = max(tallest, heights[it.col])
	}
	height := tallest * (BeanH + beanGap)
	chart := BeanChart{Height: height}
	for _, p := range ps {
		chart.Beans = append(chart.Beans, Bean{
			X:    float64(float64(p.col)*colW) + (colW-BeanW)/2,
			Y:    float64(height-(p.row+1)*(BeanH+beanGap)) + float64(beanGap)/2,
			Tip:  p.tip,
			Mine: p.mine,
		})
	}
	return chart
}

// ---------------------------------------------------------------------------
// How unusual a drink is. The page leads with this.

// OptionScore is one option's part in a drink's unusualness score.
type OptionScore struct {
	Label  string // "Milk"
	Value  string // "Oat"
	Set    bool   // false when the option does not apply
	Count  int    // usual drinks with this option
	Total  int    // usual drinks for which the option applies
	Basis  string // what Total counts: "made with milk"
	Bits   float64
	Rarest bool
}

// Unusual is how unusual one drink is against the department's.
type Unusual struct {
	N              int // usual drinks compared against: everyone's but the viewer's
	Line           string
	MoreOrdinary   int // of those, how many score as more ordinary
	ExcludesViewer bool
	Working        []OptionScore
	Bits           float64
	OneIn          string // "630": the score as odds, 2 ** bits
	Chart          BeanChart
	MarkerX        float64
}

const unusualColumns = 30

var working = []struct {
	axis, label string
	labels      menu.Labels
	basis       string
}{
	{"base_id", "Drink", drinkLabels, "usual drinks"},
	{"size", "Size", menu.SizeLabels, "that come in a size"},
	{"milk", "Milk", menu.MilkLabels, "made with milk"},
	{"strength", "Strength", menu.StrengthLabels, "with a strength choice"},
	{"temp", "Temperature", menu.TempLabels, "that offer a choice of temperature"},
	{"sweetener", "Sweetener", menu.SweetenerLabels, "usual drinks"},
	{"shots", "Shots", shotLabels, "espressos"},
	{"length", "Length", lengthLabels, "macchiatos"},
}

// odds is 2 ** bits to two significant figures, with thousands separated.
func odds(bits float64) string {
	x := math.Pow(2, bits)
	if x < 10 {
		return ff(x, 0)
	}
	// round(x, -digits) with digits = floor(log10(x)) - 1 keeps two
	// significant figures; strconv's 'e' format rounds the exact value
	// half to even, as Python's round does.
	v, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'e', 1, 64), 64)
	return thousands(int64(v))
}

// BuildUnusual scores the chosen drink against the usual drinks
// (build_unusual).
func BuildUnusual(usuals []Usual, chosen Options, viewerID string) *Unusual {
	drinks := make([]map[string]string, len(usuals))
	for i, u := range usuals {
		drinks[i] = u.Options.asMap()
	}
	model := NewUnusualnessModel(drinks, domains)
	scores := make([]float64, len(drinks))
	for i, d := range drinks {
		scores[i] = model.Surprisal(d)
	}
	cm := chosen.asMap()
	score := model.Surprisal(cm)
	top := math.Max(score, 1.0)
	for _, s := range scores {
		top = math.Max(top, s)
	}
	top *= 1.08
	colOf := func(s float64) int { return min(unusualColumns-1, int(s/top*unusualColumns)) }
	items := make([]beanItem, len(usuals))
	var others []float64
	for i, u := range usuals {
		mine := u.UserID == viewerID
		tip := "One colleague’s usual drink"
		if mine {
			tip = "Your usual drink"
		} else {
			others = append(others, scores[i])
		}
		items[i] = beanItem{colOf(scores[i]), tip, mine}
	}
	out := &Unusual{
		N: len(others), Line: LineFor(chosen), ExcludesViewer: len(others) < len(usuals),
		Bits: score, OneIn: odds(score), Chart: stackBeans(items, unusualColumns, 4),
		MarkerX: (float64(colOf(score)) + 0.5) * ChartW / unusualColumns,
	}
	for _, s := range others {
		if s < score-1e-9 {
			out.MoreOrdinary++
		}
	}
	rarest := -1
	for _, w := range working {
		value, ok := cm[w.axis]
		total := model.Total(w.axis)
		if !ok {
			out.Working = append(out.Working, OptionScore{Label: w.label, Total: total, Basis: w.basis})
		} else {
			label, _ := w.labels.Label(value)
			out.Working = append(out.Working, OptionScore{
				Label: w.label, Value: label, Set: true, Count: model.Counts[w.axis][value], Total: total,
				Basis: w.basis, Bits: -math.Log2(model.OptionProbability(w.axis, value)),
			})
		}
		i := len(out.Working) - 1
		if rarest < 0 || out.Working[i].Bits > out.Working[rarest].Bits {
			rarest = i
		}
	}
	out.Working[rarest].Rarest = true
	return out
}

// ---------------------------------------------------------------------------
// What the department drinks: exact shares of each option. The saved drinks
// are the whole department, not a sample, so the shares carry no interval.

// ShareRow is one value of an option with its count and share.
type ShareRow struct {
	Label string
	Count int
	Share float64
}

// Facet is one option's shares.
type Facet struct {
	Key, Tab string
	N        int
	Rows     []ShareRow
}

var facets = []struct {
	key, tab string
	labels   menu.Labels
	byCount  bool
}{
	{"base_id", "Drink", drinkLabels, true},
	{"milk", "Milk", menu.MilkLabels, true},
	{"size", "Size", menu.SizeLabels, false},
	{"strength", "Strength", menu.StrengthLabels, true},
	{"temp", "Temperature", menu.TempLabels, false},
	{"sweetener", "Sweetener", menu.SweetenerLabels, true},
}

// Board is the department's usual drinks, option by option.
type Board struct {
	N         int
	Unique    int    // exact orders that no one else shares
	TopLine   string // "" unless one exact order is clearly ahead
	TopCount  int
	Facets    []Facet
	Tied      int // exact orders tied for most common, when none leads
	TiedCount int // colleagues sharing each of those
}

// lineCount is one exact order and how many colleagues share it, in the
// order of first appearance, as a Python Counter keeps them.
type lineCount struct {
	line  string
	count int
}

func countLines(usuals []Usual) []lineCount {
	ix := map[string]int{}
	var out []lineCount
	for _, u := range usuals {
		i, ok := ix[u.Line]
		if !ok {
			i = len(out)
			ix[u.Line] = i
			out = append(out, lineCount{u.Line, 0})
		}
		out[i].count++
	}
	return out
}

// mostCommon is Counter.most_common: by count, ties in first-seen order.
func mostCommon(lines []lineCount) []lineCount {
	out := append([]lineCount(nil), lines...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].count > out[j].count })
	return out
}

// BuildBoard counts the usual drinks option by option (build_board).
func BuildBoard(usuals []Usual) Board {
	var b Board
	for _, f := range facets {
		counts := map[string]int{}
		n := 0
		for _, u := range usuals {
			if v, ok := u.Options.Value(f.key); ok {
				counts[v]++
				n++
			}
		}
		order := values(f.labels)
		if f.byCount { // nominal options read best most-chosen first
			sort.SliceStable(order, func(i, j int) bool { return counts[order[i]] > counts[order[j]] })
		}
		facet := Facet{Key: f.key, Tab: f.tab, N: n}
		for _, v := range order {
			label, _ := f.labels.Label(v)
			share := 0.0
			if n > 0 {
				share = float64(counts[v]) / float64(n)
			}
			facet.Rows = append(facet.Rows, ShareRow{label, counts[v], share})
		}
		b.Facets = append(b.Facets, facet)
	}
	lines := countLines(usuals)
	ranked := mostCommon(lines)
	clear := len(ranked) > 0 && ranked[0].count > 1 && (len(ranked) == 1 || ranked[0].count > ranked[1].count)
	b.N = len(usuals)
	for _, l := range lines {
		if l.count == 1 {
			b.Unique++
		}
	}
	if clear {
		b.TopLine, b.TopCount = ranked[0].line, ranked[0].count
	} else if len(ranked) > 0 {
		for _, l := range lines {
			if l.count == ranked[0].count {
				b.Tied++
			}
		}
		b.TiedCount = ranked[0].count
	}
	return b
}

// Segment is one part of a 100% bar.
type Segment struct {
	Label  string
	Count  int
	Share  float64
	Start  float64 // percent along the bar
	Colour int     // 1–5, a categorical slot; 0 for "Other"
	Mine   bool    // the viewer's own choice
	Tip    string
}

// FingerprintRow is one option's 100% bar.
type FingerprintRow struct {
	Tab      string
	N        int
	Segments []Segment
}

// maxSegments is the most named options a stacked bar holds; the rest fold
// into "Other", so no option ever needs a sixth, generated hue.
const maxSegments = 5

var basis = map[string]string{
	"base_id": "usual drinks", "milk": "usual drinks made with milk",
	"size": "usual drinks that come in a size", "strength": "usual drinks with a strength choice",
	"temp": "usual drinks that offer a choice of temperature", "sweetener": "usual drinks",
}

// BuildFingerprint draws the department's drinks as one 100% bar per
// option, most chosen first for unordered options, with small shares
// folded into Other (build_fingerprint). own is the viewer's usual drink,
// or nil.
func BuildFingerprint(board Board, own *Options) []FingerprintRow {
	var rows []FingerprintRow
	for fi, facet := range board.Facets {
		var chosen []ShareRow
		for _, r := range facet.Rows {
			if r.Count > 0 {
				chosen = append(chosen, r)
			}
		}
		if len(chosen) == 0 {
			continue
		}
		named, rest := chosen, []ShareRow(nil)
		if len(chosen) > maxSegments {
			named, rest = chosen[:maxSegments-1], chosen[maxSegments-1:]
		}
		mineLabel, hasMine := "", false
		if own != nil {
			if v, ok := own.Value(facet.Key); ok {
				mineLabel, hasMine = facets[fi].labels.Label(v)
			}
		}
		var segs []Segment
		start := 0.0
		for i, r := range named {
			segs = append(segs, Segment{
				r.Label, r.Count, r.Share, start * 100, i + 1, hasMine && r.Label == mineLabel,
				r.Label + ": " + strconv.Itoa(r.Count) + " of " + strconv.Itoa(facet.N) + " " + basis[facet.Key],
			})
			start += r.Share
		}
		if len(rest) > 0 {
			k, mine := 0, false
			var parts []string
			for _, r := range rest {
				k += r.Count
				mine = mine || (hasMine && r.Label == mineLabel)
				parts = append(parts, r.Label+" "+strconv.Itoa(r.Count))
			}
			segs = append(segs, Segment{"Other", k, float64(k) / float64(facet.N), start * 100, 0, mine,
				"Other: " + strings.Join(parts, ", ")})
		}
		rows = append(rows, FingerprintRow{facet.Tab, facet.N, segs})
	}
	return rows
}

// ---------------------------------------------------------------------------
// Caffeine.

// caffeineRows are the rows of the caffeine chart, by the nearest half
// espresso shot. The same steps word the facts and tooltips, so a drink is
// never described one way in its row and another in its label.
var caffeineRows = []string{
	"Little or none", "About half a shot", "About one shot",
	"About one and a half shots", "About two shots", "Two and a half shots or more",
}

// halfShots is caffeine as a whole number of half shots, capped at the
// last row.
func halfShots(mg float64) int {
	return min(len(caffeineRows)-1, int(float64(mg/menu.MgPerShot*2)+0.5))
}

// describeMg is "about one shot": shots only. With single café shots
// ranging fourfold, a milligram figure per drink would claim more
// precision than there is.
func describeMg(mg float64) string { return strings.ToLower(caffeineRows[halfShots(mg)]) }

// CaffeineBean is one bean in a caffeine row.
type CaffeineBean struct {
	Tip  string
	Mine bool
}

// CaffeineRow is one row of the caffeine chart.
type CaffeineRow struct {
	Label string
	Beans []CaffeineBean
}

// Caffeine is the caffeine section.
type Caffeine struct {
	N       int
	Lead    string
	Typical string
	Mine    string // "" when the viewer has no usual drink here
	Decaf   int
	Rows    []CaffeineRow
}

// BuildCaffeine estimates each usual drink's caffeine (build_caffeine).
func BuildCaffeine(usuals []Usual, viewerID string) *Caffeine {
	type mgOf struct {
		mg   float64
		mine bool
	}
	mgs := make([]mgOf, len(usuals))
	all := make([]float64, len(usuals))
	for i, u := range usuals {
		o := u.Options
		mgs[i] = mgOf{menu.EstimatedCaffeineMg(o.BaseID, o.Size, o.strength(), o.Shots), u.UserID == viewerID}
		all[i] = mgs[i].mg
	}
	rows := make([]CaffeineRow, len(caffeineRows))
	for i, l := range caffeineRows {
		rows[i].Label = l
	}
	// The viewer's bean goes last in its row, where it is easy to find.
	sorted := append([]mgOf(nil), mgs...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].mine != sorted[j].mine {
			return !sorted[i].mine
		}
		return sorted[i].mg < sorted[j].mg
	})
	for _, m := range sorted {
		who := "One colleague’s usual drink"
		if m.mine {
			who = "Your usual drink"
		}
		r := halfShots(m.mg)
		rows[r].Beans = append(rows[r].Beans, CaffeineBean{who + ": " + describeMg(m.mg), m.mine})
	}
	biggest := 0
	for i := range rows {
		if len(rows[i].Beans) > len(rows[biggest].Beans) {
			biggest = i
		}
	}
	amount := "little or no caffeine"
	if biggest != 0 {
		amount = strings.ToLower(caffeineRows[biggest]) + " of espresso"
	}
	lead := "The most common amount in the department’s usual drinks is " + amount + "."
	if 2*len(rows[biggest].Beans) > len(usuals) {
		lead = "More than half of the department’s usual drinks contain " + amount + "."
	}
	out := &Caffeine{N: len(usuals), Lead: lead, Typical: describeMg(median(all)), Rows: rows}
	for _, m := range mgs {
		if m.mine {
			out.Mine = describeMg(m.mg)
			break
		}
	}
	for _, u := range usuals {
		if u.Options.Strength != nil && *u.Options.Strength == menu.StrengthDecaf {
			out.Decaf++
		}
	}
	return out
}
