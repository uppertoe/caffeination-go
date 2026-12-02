package stats

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/uppertoe/caffeination-go/internal/menu"
)

// The panels that teach a method on the department's own usual drinks
// (stats_panels.py): options that go together (a χ² test) and randomisation
// with the baseline table. Each builds the answer and its working, laid out
// as plain numbers, so that the templates only draw.

// Coarser groupings of the options, so that each table is small enough to
// read and its cells are not all near empty.

var plantMilks = map[string]bool{"oat": true, "soy": true, "almond": true}

// DrinkGroups are the kinds of drink, in display order.
var DrinkGroups = []string{"Milk coffee", "Black coffee", "Chai, matcha or chocolate"}

var drinkGroupOf = func() map[string]string {
	m := map[string]string{}
	for g, ids := range map[string][]string{
		"Milk coffee":               {"latte", "flat_white", "cappuccino", "magic", "piccolo", "macchiato", "mocha"},
		"Black coffee":              {"espresso", "long_black", "filter", "cold_brew"},
		"Chai, matcha or chocolate": {"chai_latte", "dirty_chai", "matcha_latte", "hot_chocolate"},
	} {
		for _, id := range ids {
			m[id] = g
		}
	}
	return m
}()

var sizeNames = []string{"Small", "Regular", "Large"}

func milkKind(o Options) (string, bool) {
	if o.Milk == nil {
		return "", false
	}
	if plantMilks[*o.Milk] {
		return "Plant", true
	}
	return "Dairy", true
}

func drinkGroup(o Options) string { return drinkGroupOf[o.BaseID] }

func strengthGroup(o Options) (string, bool) {
	if (o.Shots != nil && *o.Shots == 2) || (o.Strength != nil && *o.Strength == menu.StrengthExtraShot) {
		return "Extra shot or double", true
	}
	if o.Strength != nil && (*o.Strength == menu.StrengthWeak || *o.Strength == menu.StrengthDecaf) {
		return "Weak or decaf", true
	}
	if o.Strength == nil && o.Shots == nil {
		return "", false
	}
	return "Regular strength", true
}

func sugar(o Options) string {
	if o.Sweetener != nil && *o.Sweetener == menu.SweetenerNone {
		return "No sugar"
	}
	return "Sugar or honey"
}

func sizeName(o Options) (string, bool) {
	if o.Size == nil {
		return "", false
	}
	return menu.SizeLabels.Label(*o.Size)
}

// shotsOf is caffeine in espresso shots, counting other caffeine at a
// shot's mg.
func shotsOf(o Options) float64 {
	n, other := menu.CaffeineParts(o.BaseID, o.Size, o.strength(), o.Shots)
	return n + other/menu.MgPerShot
}

// ---------------------------------------------------------------------------
// Options that go together.

type pairDef struct {
	key, tab, rowName, colName string
	pick                       func(Options) (string, bool, string, bool)
	rows, cols                 []string
	sentence                   func(r, c string) string
	noLink, premise            string
}

var strengthPhrase = map[string]string{
	"Weak or decaf": "weak or decaf", "Extra shot or double": "made with an extra shot or as a double",
	"Regular strength": "regular strength",
}

var pairDefs = []pairDef{
	{
		"milk_size", "Milk and size", "Milk", "Size",
		func(o Options) (string, bool, string, bool) {
			r, rok := milkKind(o)
			c, cok := sizeName(o)
			return r, rok, c, cok
		},
		[]string{"Dairy", "Plant"}, sizeNames,
		func(r, c string) string { return r + " milk drinks are " + strings.ToLower(c) + " more often" },
		"The department’s choice of milk shows no clear link with size.",
		"If milk and size were chosen independently",
	},
	{
		"milk_drink", "Milk and drink", "Milk", "Drink",
		func(o Options) (string, bool, string, bool) {
			r, rok := milkKind(o)
			return r, rok, drinkGroup(o), true
		},
		[]string{"Dairy", "Plant"}, []string{"Milk coffee", "Chai, matcha or chocolate"},
		func(r, c string) string {
			return c + " drinks are made with " + strings.ToLower(r) + " milk more often"
		},
		"The department’s choice of milk shows no clear link with the kind of drink.",
		"If milk and the kind of drink were chosen independently",
	},
	{
		"strength_size", "Strength and size", "Strength", "Size",
		func(o Options) (string, bool, string, bool) {
			r, rok := strengthGroup(o)
			c, cok := sizeName(o)
			return r, rok, c, cok
		},
		[]string{"Weak or decaf", "Regular strength", "Extra shot or double"}, sizeNames,
		func(r, c string) string { return c + " drinks are " + strengthPhrase[r] + " more often" },
		"The department’s choice of strength shows no clear link with size.",
		"If strength and size were chosen independently",
	},
	{
		"sugar_drink", "Sugar and drink", "Sugar", "Drink",
		func(o Options) (string, bool, string, bool) { return sugar(o), true, drinkGroup(o), true },
		[]string{"No sugar", "Sugar or honey"}, DrinkGroups,
		func(r, c string) string {
			how := "with sugar or honey"
			if r == "No sugar" {
				how = "without sugar"
			}
			return c + " drinks come " + how + " more often"
		},
		"The department’s use of sugar shows no clear link with the kind of drink.",
		"If sugar and the kind of drink were chosen independently",
	},
}

// Cell is one cell of a pair's table with its working.
type Cell struct {
	Observed     int
	Expected     float64
	Contribution float64
	Residual     float64
	Tone         string  // "above", "below" or "even"
	Strength     float64 // 0..1, how far from what independence predicts
}

// HistBar is one bar of the permutation histogram.
type HistBar struct {
	X, W, H   float64 // H is 0..1 of the chart height
	AsExtreme bool
}

// Tick is a label placed along an axis, by percent or by viewBox unit.
type Tick struct {
	X     float64
	Label string
}

// PairView is one pair of options with its χ² working.
type PairView struct {
	Key, Tab, RowName, ColName string
	N                          int
	Ready                      bool
	Test                       *ChiSquare
	Rows, Cols                 []string
	RowTotals, ColTotals       []int
	Cells                      [][]Cell
	PHolm                      float64
	Finding                    string
	Hist                       []HistBar
	Curve                      string // SVG path of the χ² density, in the histogram's frame
	MarkerX                    float64
	AxisMax                    float64
	Standout                   [2]string // the cell furthest above expected
	Tests                      int       // pairs in the Holm family
	NoLink, Premise            string
	Ticks                      []Tick // by percent
}

const (
	histH    = 140
	histBins = 24
)

func chi2PDF(x float64, df int) float64 {
	k := float64(df) / 2
	lg, _ := math.Lgamma(k)
	return math.Exp(float64(float64(float64((k-1)*math.Log(x))-x/2)-float64(k*math.Log(2))) - lg)
}

// histogram draws the shuffled χ² values as a density histogram, the
// textbook χ² density over it, and where the real statistic falls.
func histogram(t *ChiSquare) ([]HistBar, string, float64, float64) {
	null := sortedCopy(t.Null)
	q99 := null[int(0.99*float64(len(null)-1))]
	top := math.Max(math.Max(q99, t.Chi2), 3.0*float64(t.DF)) * 1.12
	width := top / histBins
	counts := make([]int, histBins)
	for _, x := range null {
		counts[min(histBins-1, int(x/width))]++
	}
	densities := make([]float64, histBins)
	peak := 0.0
	for b := range densities {
		densities[b] = float64(counts[b]) / float64(float64(len(null))*width)
		peak = math.Max(peak, densities[b])
	}
	xs, ys := make([]float64, 80), make([]float64, 80)
	for i := range xs {
		xs[i] = float64(top*(float64(i)+0.5)) / 80
		ys[i] = chi2PDF(xs[i], t.DF)
		if i >= 2 {
			peak = math.Max(peak, ys[i])
		}
	}
	if peak == 0 {
		peak = 1.0
	}
	toX := func(v float64) float64 { return v / top * ChartW }
	var bars []HistBar
	for b, d := range densities {
		bars = append(bars, HistBar{
			X: float64(toX(float64(float64(b)*width))) + 0.75, W: float64(toX(width)) - 1.5, H: math.Min(1.0, d/peak),
			AsExtreme: float64(float64(b+1)*width) > t.Chi2,
		})
	}
	points := make([]string, len(xs))
	for i := range xs {
		points[i] = ff(toX(xs[i]), 1) + "," + ff(histH-float64(math.Min(1.0, ys[i]/peak)*(histH-4)), 1)
	}
	return bars, "M" + strings.Join(points, " L"), toX(math.Min(t.Chi2, top)), top
}

func pairView(def pairDef, kept []Pair) *PairView {
	v := &PairView{Key: def.key, Tab: def.tab, RowName: def.rowName, ColName: def.colName, N: len(kept),
		NoLink: def.noLink, Premise: def.premise, Tests: 1}
	if len(kept) < MinForPairing {
		return v
	}
	t := ChiSquareTest(kept, 499, 0)
	if t == nil {
		return v
	}
	v.Ready, v.Test = true, t
	rowIx, colIx := index(t.Rows), index(t.Cols)
	for _, r := range def.rows {
		if _, ok := rowIx[r]; ok {
			v.Rows = append(v.Rows, r)
		}
	}
	for _, c := range def.cols {
		if _, ok := colIx[c]; ok {
			v.Cols = append(v.Cols, c)
		}
	}
	for _, r := range v.Rows {
		v.RowTotals = append(v.RowTotals, sumInts(t.Observed[rowIx[r]]))
	}
	for _, c := range v.Cols {
		k := 0
		for _, r := range v.Rows {
			k += t.Observed[rowIx[r]][colIx[c]]
		}
		v.ColTotals = append(v.ColTotals, k)
	}
	best := math.Inf(-1)
	for _, r := range v.Rows {
		var line []Cell
		for _, c := range v.Cols {
			i, j := rowIx[r], colIx[c]
			res := t.Residual(i, j)
			tone := "even"
			if math.Abs(res) >= 0.5 {
				tone = "below"
				if res > 0 {
					tone = "above"
				}
			}
			line = append(line, Cell{t.Observed[i][j], t.Expected[i][j], t.Contribution(i, j), res, tone,
				math.Min(1.0, math.Abs(res)/2.5)})
			if res > best {
				best, v.Standout = res, [2]string{r, c}
			}
		}
		v.Cells = append(v.Cells, line)
	}
	v.Hist, v.Curve, v.MarkerX, v.AxisMax = histogram(t)
	step := 0
	for _, st := range []int{1, 2, 5, 10, 20, 50, 100} {
		if v.AxisMax/float64(st) <= 6 {
			step = st
			break
		}
	}
	if step == 0 {
		step = 100 // Python stops here with an error; no department reaches it
	}
	for x := 0; x <= int(v.AxisMax); x += step {
		v.Ticks = append(v.Ticks, Tick{float64(x) / v.AxisMax * 100, strconv.Itoa(x)})
	}
	return v
}

func sumInts(xs []int) int {
	n := 0
	for _, x := range xs {
		n += x
	}
	return n
}

// BuildPairs runs every pair's χ² test, Holm-adjusted across the pairs
// that could be tested (build_pairs). A finding is stated only when it
// survives that. Pairs that can be tested come first, strongest evidence
// first.
func BuildPairs(usuals []Usual) []*PairView {
	views := make([]*PairView, len(pairDefs))
	for i, def := range pairDefs {
		var kept []Pair
		for _, u := range usuals {
			r, rok, c, cok := def.pick(u.Options)
			if rok && cok {
				kept = append(kept, Pair{r, c})
			}
		}
		sort.Slice(kept, func(a, b int) bool {
			if kept[a].Row != kept[b].Row {
				return kept[a].Row < kept[b].Row
			}
			return kept[a].Col < kept[b].Col
		})
		views[i] = pairView(def, kept)
	}
	var tested []*PairView
	var ps []float64
	for _, v := range views {
		if v.Ready {
			tested = append(tested, v)
			ps = append(ps, v.Test.PPermutation)
		}
	}
	for i, p := range HolmAdjust(ps) {
		tested[i].PHolm, tested[i].Tests = p, len(tested)
	}
	for i, v := range views {
		if v.Ready && v.PHolm < 0.05 {
			v.Finding = pairDefs[i].sentence(v.Standout[0], v.Standout[1])
		}
	}
	ordered := append([]*PairView(nil), views...)
	rank := func(v *PairView) (int, float64) {
		if v.Ready {
			return 0, v.PHolm
		}
		return 1, 1.0
	}
	sort.SliceStable(ordered, func(a, b int) bool {
		ra, pa := rank(ordered[a])
		rb, pb := rank(ordered[b])
		if ra != rb {
			return ra < rb
		}
		return pa < pb
	})
	return ordered
}

// ---------------------------------------------------------------------------
// Randomisation and the baseline table.

const (
	randomisations = 1000
	pBins          = 20
)

type baselineDef struct {
	label    string
	number   func(Options) float64
	category func(Options) string
	levels   []string
}

var baselineDefs = []baselineDef{
	{label: "Caffeine, in espresso shots", number: shotsOf},
	{label: "Drink", category: drinkGroup, levels: DrinkGroups},
	{label: "Milk", category: func(o Options) string {
		if k, ok := milkKind(o); ok {
			return k
		}
		return "No milk"
	}, levels: []string{"Dairy", "Plant", "No milk"}},
	{label: "Size", category: func(o Options) string {
		if s, ok := sizeName(o); ok {
			return s
		}
		return "No size"
	}, levels: append(append([]string(nil), sizeNames...), "No size")},
	{label: "Sugar", category: sugar, levels: []string{"No sugar", "Sugar or honey"}},
}

// BaselineRow is one row of the baseline table.
type BaselineRow struct {
	Label string
	Arms  [2]string // "12 (52%)" or "1 (1 to 1.5)"
	Level bool      // an indented level under a categorical variable
}

// BaselineVariable is one variable of the baseline table.
type BaselineVariable struct {
	Label   string
	Summary string // how the arms are summarised
	Rows    []BaselineRow
	P       float64
}

// PBar is one bar of the histogram of baseline p-values.
type PBar struct {
	X, H  float64
	Count int
}

// Randomisation is one random allocation's Table 1, and the p-values of a
// thousand.
type Randomisation struct {
	N                 int
	ArmSizes          [2]int
	Allocation        int // which allocation is shown; the button asks for the next
	Variables         []BaselineVariable
	AnyBelow          bool // this table has a p below 0.05
	PBars             []PBar
	ExpectedX         float64 // height 0..1 of the even-spread line
	ShareBelow        float64 // of all baseline p-values, the share below 0.05
	TablesWithAny     float64 // share of tables with at least one below 0.05
	TablesWithAnyHolm float64 // the same after a Holm correction per table
}

func fmtShots(x float64) string {
	return strings.TrimRight(strings.TrimRight(ff(x, 1), "0"), ".")
}

func numberCell(values []float64) string {
	if len(values) == 0 {
		return "None"
	}
	q := []float64{values[0], values[0], values[0]}
	if len(values) > 1 {
		q = quantilesInclusive(values, 4)
	}
	return fmtShots(median(values)) + " (" + fmtShots(q[0]) + " to " + fmtShots(q[2]) + ")"
}

// BuildRandomisation draws allocation number allocation of the usual
// drinks into two arms, with its baseline table and the p-values of a
// thousand allocations (build_randomisation). It is nil for fewer than
// MinForPairing drinks.
func BuildRandomisation(usuals []Usual, allocation int64) *Randomisation {
	if len(usuals) < MinForPairing {
		return nil
	}
	variables := make([]Variable, len(baselineDefs))
	for i, def := range baselineDefs {
		for _, u := range usuals {
			if def.number != nil {
				variables[i].Numbers = append(variables[i].Numbers, def.number(u.Options))
			} else {
				variables[i].Categories = append(variables[i].Categories, def.category(u.Options))
			}
		}
	}
	arms := Allocate(len(usuals), allocation)
	var sizes [2]int
	for _, a := range arms {
		sizes[a]++
	}
	out := &Randomisation{N: len(usuals), ArmSizes: sizes, Allocation: int(allocation)}
	for i, def := range baselineDefs {
		v := variables[i]
		p := BaselineP(v, arms)
		if v.isNumber() {
			var cells [2]string
			for arm := range 2 {
				var xs []float64
				for j, x := range v.Numbers {
					if arms[j] == arm {
						xs = append(xs, x)
					}
				}
				cells[arm] = numberCell(xs)
			}
			out.Variables = append(out.Variables, BaselineVariable{def.label, "Median (interquartile range)",
				[]BaselineRow{{def.label, cells, false}}, p})
			continue
		}
		var rows []BaselineRow
		for _, level := range def.levels {
			var cells [2]string
			present := false
			for arm := range 2 {
				k := 0
				for j, x := range v.Categories {
					if x == level {
						present = true
						if arms[j] == arm {
							k++
						}
					}
				}
				cells[arm] = strconv.Itoa(k) + " (" + strconv.Itoa(pyRound(float64(100*k)/float64(sizes[arm]))) + "%)"
			}
			if present {
				rows = append(rows, BaselineRow{level, cells, true})
			}
		}
		out.Variables = append(out.Variables, BaselineVariable{def.label, "Number (%)", rows, p})
	}
	for _, v := range out.Variables {
		out.AnyBelow = out.AnyBelow || v.P < 0.05
	}

	all := baselinePs(variables)
	bins := make([]int, pBins)
	flat, below, withAny, withAnyHolm := 0, 0, 0, 0
	for _, row := range all {
		minP, minHolm := math.Inf(1), math.Inf(1)
		for _, p := range row {
			bins[min(pBins-1, int(p*pBins))]++
			flat++
			if p < 0.05 {
				below++
			}
			minP = math.Min(minP, p)
		}
		for _, p := range HolmAdjust(row) {
			minHolm = math.Min(minHolm, p)
		}
		if minP < 0.05 {
			withAny++
		}
		if minHolm < 0.05 {
			withAnyHolm++
		}
	}
	even := float64(flat) / pBins
	peak := even
	for _, b := range bins {
		peak = math.Max(peak, float64(b))
	}
	for b, k := range bins {
		out.PBars = append(out.PBars, PBar{float64(b*ChartW) / pBins, float64(k) / peak, k})
	}
	out.ExpectedX = even / peak
	out.ShareBelow = float64(below) / float64(flat)
	out.TablesWithAny = float64(withAny) / float64(len(all))
	out.TablesWithAnyHolm = float64(withAnyHolm) / float64(len(all))
	return out
}

// baselinePs are the baseline p-values of RandomisedBaselinePs for the
// page's thousand allocations, kept for the last few departments, since
// every "Allocate again" asks for the same thousand.
func baselinePs(variables []Variable) [][]float64 {
	var b strings.Builder
	for _, v := range variables {
		for _, x := range v.Numbers {
			b.WriteString(strconv.FormatFloat(x, 'g', -1, 64))
			b.WriteByte(',')
		}
		b.WriteString(strings.Join(v.Categories, ","))
		b.WriteByte('|')
	}
	return psCache.get(b.String(), func() [][]float64 {
		return RandomisedBaselinePs(variables, randomisations, 10_000)
	})
}

var psCache = newMemo[[][]float64](8)
