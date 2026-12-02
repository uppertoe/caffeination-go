package stats

import (
	"math"
	"sort"
)

// The statistical methods behind the statistics page, ported from the
// Python app's app/stats.py: pure functions over plain values, with no
// database. Department samples are small (tens of people), so each method is
// chosen to stay honest at that size: permutation tests and a bias-corrected
// Cramér's V beside the χ² asymptotics, a smoothed model for how unusual a
// drink is, resampling by person for the round log, and circular statistics
// for time of day. Each returns its working as well as its answer, because
// the page shows both.

// ChiSF is the upper tail of the χ² distribution, P(X ≥ x): the textbook
// p-value. It is the regularised upper incomplete gamma Q(df/2, x/2), by its
// series below the mean and its continued fraction above (Numerical
// Recipes, 6.2).
func ChiSF(x float64, df int) float64 {
	if x <= 0 {
		return 1.0
	}
	a := float64(df) / 2
	x = x / 2
	lg, _ := math.Lgamma(a)
	logFront := float64(-x+float64(a*math.Log(x))) - lg
	if x < a+1 {
		term := 1 / a
		total := term
		ap := a
		for range 1000 {
			ap++
			term *= x / ap
			total += term
			if math.Abs(term) < float64(math.Abs(total)*1e-15) {
				break
			}
		}
		return math.Max(0.0, 1-float64(total*math.Exp(logFront)))
	}
	const tiny = 1e-300
	b := x + 1 - a
	c, d := 1/tiny, 1/b
	h := d
	for i := 1; i < 1000; i++ {
		an := -float64(i) * (float64(i) - a)
		b += 2
		d = float64(an*d) + b
		if math.Abs(d) <= tiny {
			d = tiny
		}
		d = 1 / d
		c = b + an/c
		if math.Abs(c) <= tiny {
			c = tiny
		}
		h *= d * c
		if math.Abs(float64(d*c)-1) < 1e-15 {
			break
		}
	}
	return math.Min(1.0, float64(math.Exp(logFront)*h))
}

// ChiSquare is a χ² test of independence with all of its working, for the
// page to show: the observed and expected tables, the statistic, the
// textbook p-value and the permutation one, and the shuffled statistics
// behind it.
type ChiSquare struct {
	Rows, Cols   []string
	Observed     [][]int
	Expected     [][]float64
	N            int
	Chi2         float64
	DF           int
	PTextbook    float64
	PPermutation float64
	Null         []float64 // χ² of every shuffled table
	CramersV     float64
}

// Contribution is (O − E)² / E for one cell; the cells sum to χ².
func (t *ChiSquare) Contribution(i, j int) float64 {
	o, e := float64(t.Observed[i][j]), t.Expected[i][j]
	return (o - e) * (o - e) / e
}

// Residual is the Pearson residual (O − E) / √E: positive where a
// combination is more common than independence predicts.
func (t *ChiSquare) Residual(i, j int) float64 {
	o, e := float64(t.Observed[i][j]), t.Expected[i][j]
	return (o - e) / math.Sqrt(e)
}

// SparseCells counts the cells expected to hold fewer than 5, where the
// textbook p-value stops being trustworthy (Cochran's rule).
func (t *ChiSquare) SparseCells() int {
	n := 0
	for _, row := range t.Expected {
		for _, e := range row {
			if e < 5 {
				n++
			}
		}
	}
	return n
}

// AsExtreme counts the shuffled tables with a χ² at least as large as the
// real one.
func (t *ChiSquare) AsExtreme() int {
	n := 0
	for _, x := range t.Null {
		if x >= t.Chi2-1e-9 {
			n++
		}
	}
	return n
}

// biasCorrectedV is Bergsma's bias-corrected Cramér's V. The plain
// statistic is biased upwards in small samples and sparse tables, enough to
// suggest a strong link between options that are in fact unrelated.
func biasCorrectedV(chi2 float64, n, r, k int) float64 {
	if n < 2 {
		return 0.0
	}
	fn, fr, fk := float64(n), float64(r), float64(k)
	phi2 := math.Max(0.0, chi2/fn-float64((fk-1)*(fr-1))/(fn-1))
	rCorr := fr - (fr-1)*(fr-1)/(fn-1)
	kCorr := fk - (fk-1)*(fk-1)/(fn-1)
	denom := math.Min(rCorr-1, kCorr-1)
	if denom > 0 {
		return math.Sqrt(phi2 / denom)
	}
	return 0.0
}

// Pair is one drink's values of two options.
type Pair struct{ Row, Col string }

// ChiSquareTest is a χ² test of independence between two categorical
// options, with a permutation p-value beside the textbook one.
//
// Shuffling one column keeps both sets of margins fixed, which is the exact
// reference distribution for small, sparse tables where the χ²
// approximation is unreliable. Seeded so the page reads the same on every
// load. It returns nil when either option takes only one value, since there
// is nothing to test.
func ChiSquareTest(pairs []Pair, permutations int, seed int64) *ChiSquare {
	n := len(pairs)
	rows := distinctSorted(pairs, func(p Pair) string { return p.Row })
	cols := distinctSorted(pairs, func(p Pair) string { return p.Col })
	if n == 0 || len(rows) < 2 || len(cols) < 2 {
		return nil
	}
	rowIx, colIx := index(rows), index(cols)
	rowTot, colTot := make([]int, len(rows)), make([]int, len(cols))
	observed := make([][]int, len(rows))
	for i := range observed {
		observed[i] = make([]int, len(cols))
	}
	for _, p := range pairs {
		i, j := rowIx[p.Row], colIx[p.Col]
		rowTot[i]++
		colTot[j]++
		observed[i][j]++
	}
	expected := make([][]float64, len(rows))
	var invExpected []float64
	for i := range rows {
		expected[i] = make([]float64, len(cols))
		for j := range cols {
			expected[i][j] = float64(rowTot[i]*colTot[j]) / float64(n)
			invExpected = append(invExpected, 1/expected[i][j])
		}
	}

	// Shuffling keeps both margins, so every expected count is fixed and
	// χ² = Σ O²/E − n: score shuffles by Σ O²/E over integer cell codes
	// rather than rebuilding the table each time.
	k := len(cols)
	rowCodes, rightCodes := make([]int, n), make([]int, n)
	for i, p := range pairs {
		rowCodes[i] = rowIx[p.Row] * k
		rightCodes[i] = colIx[p.Col]
	}
	cells := make([]int, len(invExpected))
	terms := make([]float64, len(invExpected))
	chi2Of := func(colCodes []int) float64 {
		clear(cells)
		for i, a := range rowCodes {
			cells[a+colCodes[i]]++
		}
		for i, o := range cells {
			terms[i] = float64(float64(o*o) * invExpected[i])
		}
		return pySum(terms) - float64(n)
	}
	stat := chi2Of(rightCodes)
	rng := newPyRandom(seed)
	null := make([]float64, 0, permutations)
	atLeast := 0
	for range permutations {
		shuffle(rng, rightCodes)
		x := chi2Of(rightCodes)
		null = append(null, x)
		if x >= stat-1e-9 {
			atLeast++
		}
	}
	df := (len(rows) - 1) * (len(cols) - 1)
	return &ChiSquare{
		Rows: rows, Cols: cols, Observed: observed, Expected: expected, N: n,
		Chi2: stat, DF: df, PTextbook: ChiSF(stat, df),
		PPermutation: float64(atLeast+1) / float64(permutations+1),
		Null:         null,
		CramersV:     biasCorrectedV(stat, n, len(rows), len(cols)),
	}
}

func distinctSorted[T any](xs []T, key func(T) string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		k := key(x)
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func index(xs []string) map[string]int {
	m := make(map[string]int, len(xs))
	for i, x := range xs {
		m[x] = i
	}
	return m
}

// ---------------------------------------------------------------------------
// Randomisation and the baseline table. Allocating people to two arms at
// random and testing the arms against each other at baseline produces
// p-values spread evenly between 0 and 1: any "significant" difference is
// chance by construction. Carlisle used the same fact to find trials whose
// baseline tables were too good, or too bad, to be true.

// Allocate gives arm 0 or 1 to each of n people, as near half and half as
// n allows.
func Allocate(n int, seed int64) []int {
	arms := make([]int, n)
	for i := range arms {
		arms[i] = i % 2
	}
	shuffle(newPyRandom(seed), arms)
	return arms
}

func normalSF(z float64) float64 { return 0.5 * math.Erfc(z/math.Sqrt(2)) }

// RankSumP is the two-sided Wilcoxon rank-sum (Mann–Whitney) p-value, by
// the normal approximation with a correction for ties.
func RankSumP(a, b []float64) float64 {
	n1, n2 := len(a), len(b)
	if n1 == 0 || n2 == 0 {
		return 1.0
	}
	type item struct {
		x float64
		g int
	}
	pooled := make([]item, 0, n1+n2)
	for _, x := range a {
		pooled = append(pooled, item{x, 0})
	}
	for _, x := range b {
		pooled = append(pooled, item{x, 1})
	}
	sort.SliceStable(pooled, func(i, j int) bool {
		if pooled[i].x != pooled[j].x {
			return pooled[i].x < pooled[j].x
		}
		return pooled[i].g < pooled[j].g
	})
	ranks := make([]float64, len(pooled))
	ties := 0.0
	for i := 0; i < len(pooled); {
		j := i
		for j+1 < len(pooled) && pooled[j+1].x == pooled[i].x {
			j++
		}
		for k := i; k <= j; k++ {
			ranks[k] = float64(i+j)/2 + 1
		}
		t := float64(j - i + 1)
		ties += t*t*t - t
		i = j + 1
	}
	var r1s []float64
	for i, p := range pooled {
		if p.g == 0 {
			r1s = append(r1s, ranks[i])
		}
	}
	r1 := pySum(r1s)
	f1, f2 := float64(n1), float64(n2)
	u := r1 - float64(n1*(n1+1))/2
	n := float64(n1 + n2)
	v := float64(f1*f2) / 12 * ((n + 1) - ties/float64(n*(n-1)))
	if v <= 0 {
		return 1.0
	}
	z := (math.Abs(u-float64(f1*f2)/2) - 0.5) / math.Sqrt(v) // continuity correction
	return math.Min(1.0, 2*normalSF(math.Max(z, 0.0)))
}

// ChiTextbookP is the textbook χ² p-value for one categorical variable
// across the two arms.
func ChiTextbookP(values []string, arms []int) float64 {
	n := len(values)
	rows := distinctSorted(values, func(s string) string { return s })
	armsSeen := map[int]bool{}
	for _, a := range arms {
		armsSeen[a] = true
	}
	if n == 0 || len(rows) < 2 || len(armsSeen) < 2 {
		return 1.0
	}
	counts := map[Pair]int{}
	rowTot := map[string]int{}
	armTot := map[int]int{}
	for i, v := range values {
		counts[Pair{v, armKey(arms[i])}]++
		rowTot[v]++
		armTot[arms[i]]++
	}
	var terms []float64
	for _, r := range rows {
		for _, a := range []int{0, 1} {
			e := float64(rowTot[r]*armTot[a]) / float64(n)
			d := float64(counts[Pair{r, armKey(a)}]) - e
			terms = append(terms, d*d/e)
		}
	}
	return ChiSF(pySum(terms), len(rows)-1)
}

func armKey(a int) string {
	if a == 0 {
		return "0"
	}
	return "1"
}

// Variable is one baseline variable: a number for each person, or a
// category.
type Variable struct {
	Numbers    []float64
	Categories []string
}

func (v Variable) isNumber() bool { return v.Categories == nil }

func (v Variable) len() int {
	if v.isNumber() {
		return len(v.Numbers)
	}
	return len(v.Categories)
}

// BaselineP compares the two arms on one baseline variable: rank-sum for a
// number, χ² for a category, as a trial's Table 1 would.
func BaselineP(v Variable, arms []int) float64 {
	if v.isNumber() {
		var a, b []float64
		for i, x := range v.Numbers {
			if arms[i] == 0 {
				a = append(a, x)
			} else if arms[i] == 1 {
				b = append(b, x)
			}
		}
		return RankSumP(a, b)
	}
	return ChiTextbookP(v.Categories, arms)
}

// RandomisedBaselinePs gives the baseline p-values of every variable for
// each of many random allocations of the same people.
func RandomisedBaselinePs(variables []Variable, randomisations int, seed int64) [][]float64 {
	n := 0
	if len(variables) > 0 {
		n = variables[0].len()
	}
	out := make([][]float64, 0, randomisations)
	for r := range randomisations {
		arms := Allocate(n, seed+int64(r))
		row := make([]float64, len(variables))
		for i, v := range variables {
			row[i] = BaselineP(v, arms)
		}
		out = append(out, row)
	}
	return out
}

// percentile interpolates linearly between the closest ranks.
func percentile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return math.NaN()
	}
	pos := float64(float64(len(sorted)-1) * q)
	lo := int(math.Floor(pos))
	hi := min(lo+1, len(sorted)-1)
	return sorted[lo] + float64((sorted[hi]-sorted[lo])*(pos-float64(lo)))
}

// ---------------------------------------------------------------------------
// How unusual a drink is.

// UnusualnessModel is the probability of a whole drink under a smoothed
// independence model.
//
// Each option (base, milk, size, ...) is scored by its share among the
// department's drinks for which that option applies, with a Jeffreys
// allowance of half a drink for every value, so an option nobody has chosen
// yet is rare rather than impossible. A drink's probability is the product
// over its options; its surprisal is −log₂ of that. Treating options as
// independent is a simplification, but the full joint table is far too
// sparse to estimate from one department.
type UnusualnessModel struct {
	Domains []Domain
	Counts  map[string]map[string]int
}

// Domain is one option with every value it can take.
type Domain struct {
	Axis   string
	Values []string
}

const unusualPrior = 0.5

// NewUnusualnessModel counts each option's values over the drinks. A drink
// is a map from option to value; an option absent from it does not apply.
func NewUnusualnessModel(drinks []map[string]string, domains []Domain) *UnusualnessModel {
	m := &UnusualnessModel{Domains: domains, Counts: map[string]map[string]int{}}
	for _, d := range domains {
		m.Counts[d.Axis] = map[string]int{}
	}
	for _, drink := range drinks {
		for _, d := range domains {
			if v, ok := drink[d.Axis]; ok {
				m.Counts[d.Axis][v]++
			}
		}
	}
	return m
}

// Total is the number of drinks for which the option applies.
func (m *UnusualnessModel) Total(axis string) int {
	t := 0
	for _, k := range m.Counts[axis] {
		t += k
	}
	return t
}

// OptionProbability is the smoothed share of one option among the drinks
// for which it applies.
func (m *UnusualnessModel) OptionProbability(axis, value string) float64 {
	var size int
	for _, d := range m.Domains {
		if d.Axis == axis {
			size = len(d.Values)
		}
	}
	return (float64(m.Counts[axis][value]) + unusualPrior) / (float64(m.Total(axis)) + unusualPrior*float64(size))
}

// Probability is the drink's probability under the model.
func (m *UnusualnessModel) Probability(drink map[string]string) float64 {
	p := 1.0
	for _, d := range m.Domains {
		if v, ok := drink[d.Axis]; ok { // absent: the option does not apply to this drink
			p *= m.OptionProbability(d.Axis, v)
		}
	}
	return p
}

// Surprisal is −log₂ of the drink's probability, in bits.
func (m *UnusualnessModel) Surprisal(drink map[string]string) float64 {
	return -math.Log2(m.Probability(drink))
}

// ---------------------------------------------------------------------------
// Several tests at once.

// HolmAdjust gives the Holm–Bonferroni adjusted p-values, in the order
// given. It controls the chance of any false finding across the whole set,
// so testing four pairs of options does not quadruple the odds of
// announcing a spurious link.
func HolmAdjust(ps []float64) []float64 {
	m := len(ps)
	order := make([]int, m)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return ps[order[a]] < ps[order[b]] })
	adjusted := make([]float64, m)
	running := 0.0
	for rank, i := range order {
		running = math.Max(running, math.Min(1.0, float64(m-rank)*ps[i]))
		adjusted[i] = running
	}
	return adjusted
}

// EvenSpreadP is the p-value for counts as uneven as these if every
// category (weekday) were equally likely: a χ² goodness-of-fit test. While
// any category expects fewer than 5, the reference distribution is
// simulated so the test stays exact at a handful of rounds; beyond that,
// the textbook χ² distribution is accurate and far cheaper.
func EvenSpreadP(counts []int, simulations int, seed int64) float64 {
	n := 0
	for _, c := range counts {
		n += c
	}
	k := len(counts)
	if n == 0 || k < 2 {
		return 1.0
	}
	expected := float64(n) / float64(k)
	stat := func(cs []int) float64 {
		terms := make([]float64, len(cs))
		for i, c := range cs {
			d := float64(c) - expected
			terms[i] = d * d
		}
		return pySum(terms)
	}
	if expected >= 5 {
		// Cochran's rule holds, so the textbook χ² distribution is accurate
		// and the simulation, which grows with every round, is not needed.
		return ChiSF(stat(counts)/expected, k-1)
	}
	observed := stat(counts) - 1e-9
	rng := newPyRandom(seed)
	atLeast := 0
	sim := make([]int, k)
	for range simulations {
		clear(sim)
		for range n {
			sim[rng.randrange(k)]++
		}
		if stat(sim) >= observed {
			atLeast++
		}
	}
	return float64(atLeast+1) / float64(simulations+1)
}

// ---------------------------------------------------------------------------
// Time of day, which is circular: 23:45 and 00:15 are half an hour apart.

// HalfWindow is the shortest stretch of the clock holding at least half
// the times, as start and end in minutes after midnight; end may pass 1440
// when the stretch crosses midnight. Each time stands for the step that
// follows it, as rounds are logged floored to the quarter hour. ok is false
// for no times.
//
// Unlike a mean and standard deviation, this stays honest when the times
// bunch in two places (a morning run and an afternoon one): it reports
// where half of them actually fall.
func HalfWindow(minutes []int, step int) (start, end int, ok bool) {
	n := len(minutes)
	if n == 0 {
		return 0, 0, false
	}
	ordered := make([]int, n)
	for i, m := range minutes {
		ordered[i] = pyMod(m, 1440)
	}
	sort.Ints(ordered)
	wrapped := append(append([]int(nil), ordered...), make([]int, n)...)
	for i, m := range ordered {
		wrapped[n+i] = m + 1440
	}
	k := (n + 1) / 2 // at least half
	for i := range n {
		s, e := wrapped[i], wrapped[i+k-1]+step
		if !ok || e-s < end-start {
			start, end, ok = s, e, true
		}
	}
	return start, end, ok
}

// ---------------------------------------------------------------------------
// Power, for the panels still waiting on data.

const (
	z975 = 1.959964 // two-sided 5%
	z80  = 0.841621 // 80% power
)

// NPerGroupForMeans is the number of people (or rounds) needed in each of
// two groups to detect a difference in means with 80% power at a two-sided
// 5% level.
func NPerGroupForMeans(difference, sd float64) int {
	r := (z975 + z80) * sd / difference
	return int(math.Ceil(2 * (r * r)))
}

// ---------------------------------------------------------------------------
// Methods for the round log. The rounds are a sample of the department's
// coffee runs, so these report intervals as well as estimates.

// Wilson is the Wilson 95% interval for a proportion k/n; sensible at small
// n and at proportions near 0 or 1, unlike the textbook ±1.96 SE.
func Wilson(k, n int) (float64, float64) {
	if n == 0 {
		return 0.0, 1.0
	}
	fn := float64(n)
	p := float64(k) / fn
	z2 := z975 * z975
	centre := (p + z2/float64(2*fn)) / (1 + z2/fn)
	half := float64(z975*math.Sqrt(float64(p*(1-p))/fn+z2/float64(float64(4*fn)*fn))) / (1 + z2/fn)
	return math.Max(0.0, centre-half), math.Min(1.0, centre+half)
}

// Rayleigh gives the mean time of day (minutes after midnight), the mean
// resultant length R (0 for times spread round the clock, 1 for all at one
// moment), and the Rayleigh test p-value against times spread evenly round
// the clock (Zar's approximation).
func Rayleigh(minutes []float64) (mean, r, p float64) {
	n := len(minutes)
	if n == 0 {
		return math.NaN(), 0.0, 1.0
	}
	cs, ss := make([]float64, n), make([]float64, n)
	for i, m := range minutes {
		a := float64(2*math.Pi*m) / 1440
		cs[i], ss[i] = math.Cos(a), math.Sin(a)
	}
	c, s := pySum(cs), pySum(ss)
	rn := math.Hypot(c, s)
	deg := math.Atan2(s, c) * (180 / math.Pi)
	mean = pyFmod(deg, 360) / 360 * 1440
	fn := float64(n)
	p = math.Exp(math.Sqrt(1+4*fn+float64(4*(float64(fn*fn)-float64(rn*rn)))) - (1 + 2*fn))
	return mean, rn / fn, math.Min(1.0, math.Max(0.0, p))
}

// pyFmod is Python's % for floats: the result takes the divisor's sign.
func pyFmod(a, b float64) float64 {
	m := math.Mod(a, b)
	if m != 0 && (m < 0) != (b < 0) {
		m += b
	}
	return m
}

// The t distribution, via the regularised incomplete beta function.

func betacf(a, b, x float64) float64 {
	const tiny = 1e-300
	qab, qap, qam := a+b, a+1, a-1
	c, d := 1.0, 1-float64(qab*x)/qap
	clamp := func(v float64) float64 {
		if math.Abs(v) > tiny {
			return v
		}
		return tiny
	}
	d = 1 / clamp(d)
	h := d
	for m := 1; m < 300; m++ {
		fm := float64(m)
		m2 := 2 * fm
		aa := float64(fm*(b-fm)*x) / ((qam + m2) * (a + m2))
		d = 1 + float64(aa*d)
		d = 1 / clamp(d)
		c = clamp(1 + aa/c)
		h *= d * c
		aa = float64(-(a+fm)*(qab+fm)*x) / ((a + m2) * (qap + m2))
		d = 1 + float64(aa*d)
		d = 1 / clamp(d)
		c = clamp(1 + aa/c)
		h *= d * c
		if math.Abs(float64(d*c)-1) < 1e-14 {
			break
		}
	}
	return h
}

func betainc(a, b, x float64) float64 {
	if x <= 0 {
		return 0.0
	}
	if x >= 1 {
		return 1.0
	}
	lab, _ := math.Lgamma(a + b)
	la, _ := math.Lgamma(a)
	lb, _ := math.Lgamma(b)
	front := math.Exp(float64(float64(lab-la-lb)+float64(a*math.Log(x))) + float64(b*math.Log(1-x)))
	if x < (a+1)/(a+b+2) {
		return float64(front*betacf(a, b, x)) / a
	}
	return 1 - float64(front*betacf(b, a, 1-x))/b
}

// TSF is the upper tail of Student's t, P(T ≥ t).
func TSF(t, df float64) float64 {
	tail := 0.5 * betainc(df/2, 0.5, df/(df+float64(t*t)))
	if t >= 0 {
		return tail
	}
	return 1 - tail
}

// TQuantile is the t value with P(T ≤ t) = q, by bisection.
func TQuantile(q, df float64) float64 {
	lo, hi := -50.0, 50.0
	for range 100 {
		mid := (lo + hi) / 2
		if 1-TSF(mid, df) < q {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2
}

// Welch is Welch's t-test and 95% interval for a difference in means.
type Welch struct {
	Difference float64 // mean(a) − mean(b)
	SE         float64
	DF         float64
	P          float64 // two-sided, for no difference
	Low, High  float64
}

// WelchTest is Welch's t-test and 95% interval for a difference in means,
// without assuming the two groups share a variance. It is nil for fewer
// than two values in either group.
func WelchTest(a, b []float64) *Welch {
	if len(a) < 2 || len(b) < 2 {
		return nil
	}
	va, vb := variance(a)/float64(len(a)), variance(b)/float64(len(b))
	se := math.Sqrt(va + vb)
	diff := fmean(a) - fmean(b)
	if se == 0 {
		p := 0.0
		if diff == 0 {
			p = 1.0
		}
		return &Welch{diff, 0.0, math.Inf(1), p, diff, diff}
	}
	df := ((va + vb) * (va + vb)) / (float64(va*va)/float64(len(a)-1) + float64(vb*vb)/float64(len(b)-1))
	tq := TQuantile(0.975, df)
	return &Welch{diff, se, df, math.Min(1.0, 2*TSF(math.Abs(diff)/se, df)),
		diff - float64(tq*se), diff + float64(tq*se)}
}

// clusterSums is one cluster's sums and counts in group 1 and group 0.
type clusterSums struct {
	s1 float64
	n1 int
	s0 float64
	n0 int
}

// Clustered is one item for ClusterBootstrapDiff: a cluster (person), a
// group (0 or 1) and a value.
type Clustered struct {
	Cluster string
	Group   int
	Value   float64
}

// ClusterBootstrapDiff is the difference in mean value between group 1 and
// group 0, with a 95% percentile interval from resampling whole clusters
// (people) with replacement, so a person's repeat drinks count as one
// person's evidence. ok is false when either group is empty or there is
// only one cluster.
//
// Each cluster is reduced first to its sums and counts in each group, so a
// resample adds up clusters rather than every drink.
func ClusterBootstrapDiff(items []Clustered, resamples int, seed int64) (est, low, high float64, ok bool) {
	totals := map[string]*clusterSums{}
	var order []string
	for _, it := range items {
		t := totals[it.Cluster]
		if t == nil {
			t = &clusterSums{}
			totals[it.Cluster] = t
			order = append(order, it.Cluster)
		}
		if it.Group == 1 {
			t.s1 += it.Value
			t.n1++
		} else {
			t.s0 += it.Value
			t.n0++
		}
	}
	sums := make([]clusterSums, 0, len(order))
	for _, c := range order {
		sums = append(sums, *totals[c])
	}
	sort.SliceStable(sums, func(i, j int) bool {
		a, b := sums[i], sums[j]
		switch {
		case a.s1 != b.s1:
			return a.s1 < b.s1
		case a.n1 != b.n1:
			return a.n1 < b.n1
		case a.s0 != b.s0:
			return a.s0 < b.s0
		}
		return a.n0 < b.n0
	})
	diff := func(rows []clusterSums) (float64, bool) {
		var s1, n1, s0, n0 float64
		for _, r := range rows {
			s1 += r.s1
			n1 += float64(r.n1)
			s0 += r.s0
			n0 += float64(r.n0)
		}
		if n1 == 0 || n0 == 0 {
			return 0, false
		}
		return s1/n1 - s0/n0, true
	}
	est, ok = diff(sums)
	if !ok || len(sums) < 2 {
		return 0, 0, 0, false
	}
	rng := newPyRandom(seed)
	k := len(sums)
	pick := make([]clusterSums, k)
	var out []float64
	for range resamples {
		for i := range pick {
			pick[i] = sums[rng.randrange(k)]
		}
		if d, ok := diff(pick); ok {
			out = append(out, d)
		}
	}
	sort.Float64s(out)
	return est, percentile(out, 0.025), percentile(out, 0.975), true
}

// KMStep is one step of a Kaplan–Meier curve.
type KMStep struct {
	T, Survival, Low, High float64
	AtRisk                 int
}

// KaplanMeier is the Kaplan–Meier estimate with a 95% band from
// Greenwood's variance on the log(−log) scale, which keeps the band inside
// 0 and 1. An event is false for a censored time: someone whose next coffee
// has not happened yet.
func KaplanMeier(durations []float64, events []bool) []KMStep {
	type obs struct {
		t float64
		e bool
	}
	data := make([]obs, len(durations))
	for i := range durations {
		data[i] = obs{durations[i], events[i]}
	}
	sort.SliceStable(data, func(i, j int) bool {
		if data[i].t != data[j].t {
			return data[i].t < data[j].t
		}
		return !data[i].e && data[j].e
	})
	n := len(data)
	steps := []KMStep{{0.0, 1.0, 1.0, 1.0, n}}
	s, greenwood := 1.0, 0.0
	atRisk := n
	for i := 0; i < n; {
		t := data[i].t
		deaths, removed := 0, 0
		for i < n && data[i].t == t {
			if data[i].e {
				deaths++
			}
			removed++
			i++
		}
		if deaths > 0 {
			s *= 1 - float64(deaths)/float64(atRisk)
			if atRisk > deaths {
				greenwood += float64(deaths) / float64(atRisk*(atRisk-deaths))
			}
			var lo, hi float64
			if 0 < s && s < 1 {
				se := math.Sqrt(greenwood) / math.Abs(math.Log(s))
				lo = math.Pow(s, math.Exp(z975*se))
				hi = math.Pow(s, math.Exp(-z975*se))
			} else {
				lo, hi = s, s
			}
			steps = append(steps, KMStep{t, s, lo, hi, atRisk})
		}
		atRisk -= removed
	}
	return steps
}

// KMMedian is the median survival with the 95% interval read off the band:
// the first time each of the estimate, the upper band and the lower band
// reaches one half. A nil is a curve that never does.
func KMMedian(steps []KMStep) (med, low, high *float64) {
	first := func(key func(KMStep) float64) *float64 {
		for _, st := range steps {
			if key(st) <= 0.5 {
				t := st.T
				return &t
			}
		}
		return nil
	}
	return first(func(s KMStep) float64 { return s.Survival }),
		first(func(s KMStep) float64 { return s.Low }),
		first(func(s KMStep) float64 { return s.High })
}

// Point is a point on a chart.
type Point struct{ X, Y float64 }

// Lorenz gives the Lorenz curve's points (share of people, share of the
// total), people in ascending order, and the Gini coefficient: 0 when
// everyone contributes equally, approaching 1 when one person contributes
// everything.
func Lorenz(values []float64) ([]Point, float64) {
	xs := sortedCopy(values)
	n := len(xs)
	total := pySum(xs)
	if n == 0 || total == 0 {
		return []Point{{0, 0}, {1, 1}}, 0.0
	}
	points := []Point{{0, 0}}
	running := 0.0
	for i, x := range xs {
		running += x
		points = append(points, Point{float64(i+1) / float64(n), running / total})
	}
	areas := make([]float64, 0, n)
	for i := 1; i < len(points); i++ {
		p0, p1 := points[i-1], points[i]
		areas = append(areas, float64((p1.X-p0.X)*(p0.Y+p1.Y))/2)
	}
	return points, 1 - 2*pySum(areas)
}

// ShareForHalf is the smallest share of people who account for half the
// total.
func ShareForHalf(values []float64) float64 {
	xs := sortedCopy(values)
	sort.Sort(sort.Reverse(sort.Float64Slice(xs)))
	total := pySum(xs)
	running := 0.0
	for i, x := range xs {
		running += x
		if running >= total/2 {
			return float64(i+1) / float64(len(xs))
		}
	}
	return 1.0
}

// ClusterBootstrap is a 95% percentile interval for any statistic of
// pooled items, resampling whole clusters (people, or rounds) with
// replacement. stat takes the pooled items and returns false for a
// resample it cannot score. ok is false for fewer than two clusters, or
// when fewer than half the resamples could be scored.
func ClusterBootstrap[T any](clusters [][]T, stat func([]T) (float64, bool), resamples int, seed int64) (low, high float64, ok bool) {
	if len(clusters) < 2 {
		return 0, 0, false
	}
	rng := newPyRandom(seed)
	k := len(clusters)
	var out []float64
	var pool []T
	for range resamples {
		pool = pool[:0]
		for range k {
			pool = append(pool, clusters[rng.randrange(k)]...)
		}
		if v, ok := stat(pool); ok && !math.IsInf(v, 0) && !math.IsNaN(v) {
			out = append(out, v)
		}
	}
	if len(out) < resamples/2 {
		return 0, 0, false
	}
	sort.Float64s(out)
	return percentile(out, 0.025), percentile(out, 0.975), true
}

// PoissonBinomial is the distribution of the number of successes among
// independent trials with their own probabilities: the size of a round if
// each colleague joined it independently, at their own rate.
func PoissonBinomial(rates []float64) []float64 {
	dist := []float64{1.0}
	for _, p := range rates {
		next := make([]float64, len(dist)+1)
		for k, q := range dist {
			next[k] += float64(q * (1 - p))
			next[k+1] += float64(q * p)
		}
		dist = next
	}
	return dist
}

// VarianceTest is the two-sided p-value for a sample variance against an
// expected one, using (n − 1)s²/σ² on n − 1 degrees of freedom.
func VarianceTest(values []float64, expectedVar float64) float64 {
	n := len(values)
	if n < 2 || expectedVar <= 0 {
		return 1.0
	}
	stat := float64(float64(n-1)*variance(values)) / expectedVar
	upper := ChiSF(stat, n-1)
	return math.Min(1.0, 2*math.Min(upper, 1-upper))
}
