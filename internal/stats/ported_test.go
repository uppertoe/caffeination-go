package stats

import (
	"math"
	"testing"
)

// Python's tests/test_stats.py, the statistical methods against known
// values.

func approx(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func TestChiSquareFindsARealLinkAndNotAFalseOne(t *testing.T) {
	var linked []Pair
	for range 10 {
		linked = append(linked, Pair{"iced", "large"})
	}
	for range 10 {
		linked = append(linked, Pair{"hot", "small"})
	}
	r := ChiSquareTest(linked, 499, 0)
	if r.PPermutation >= 0.01 || r.CramersV <= 0.8 {
		t.Errorf("linked: p %v, V %v", r.PPermutation, r.CramersV)
	}
	var even []Pair
	for range 5 {
		even = append(even, Pair{"iced", "large"}, Pair{"iced", "small"}, Pair{"hot", "large"}, Pair{"hot", "small"})
	}
	r = ChiSquareTest(even, 499, 0)
	if r.PPermutation <= 0.5 || !approx(r.CramersV, 0, 1e-12) {
		t.Errorf("even: p %v, V %v", r.PPermutation, r.CramersV)
	}
	if ChiSquareTest([]Pair{{"hot", "small"}, {"hot", "small"}}, 499, 0) != nil {
		t.Error("one value each: there is nothing to test")
	}
}

func TestUnusualnessRanksRareOptionsAboveCommonOnes(t *testing.T) {
	domains := []Domain{{"base_id", []string{"latte", "piccolo", "mocha"}}, {"milk", []string{"full_cream", "oat"}}}
	var drinks []map[string]string
	for range 8 {
		drinks = append(drinks, map[string]string{"base_id": "latte", "milk": "full_cream"})
	}
	drinks = append(drinks, map[string]string{"base_id": "piccolo", "milk": "oat"})
	m := NewUnusualnessModel(drinks, domains)
	common := m.Surprisal(map[string]string{"base_id": "latte", "milk": "full_cream"})
	rare := m.Surprisal(map[string]string{"base_id": "piccolo", "milk": "oat"})
	unseen := m.Surprisal(map[string]string{"base_id": "mocha", "milk": "oat"})
	if !(common < rare && rare < unseen && !math.IsInf(unseen, 1)) {
		t.Errorf("%v %v %v", common, rare, unseen)
	}
	// An option that does not apply to a drink is left out, not penalised.
	if m.Surprisal(map[string]string{"base_id": "latte"}) >= common {
		t.Error("a missing option was penalised")
	}
}

func TestHolmAdjustmentMatchesAWorkedExample(t *testing.T) {
	got := HolmAdjust([]float64{0.01, 0.04, 0.03, 0.005})
	for i, want := range []float64{0.03, 0.06, 0.06, 0.02} {
		if !approx(got[i], want, 1e-12) {
			t.Errorf("%v", got)
		}
	}
}

func TestEvenSpreadTestFlagsARealFavouriteAndNotNoise(t *testing.T) {
	if p := EvenSpreadP([]int{5, 1, 4, 4, 4}, 1999, 0); p <= 0.3 {
		t.Errorf("noise: %v", p)
	}
	if p := EvenSpreadP([]int{14, 1, 1, 1, 1}, 1999, 0); p >= 0.01 {
		t.Errorf("favourite: %v", p)
	}
}

func TestHalfWindowFindsTheBusyStretchAndCrossesMidnight(t *testing.T) {
	// Six morning rounds and two in the afternoon: four of the eight sit in
	// the quarter hours from 9:45 to 10:15.
	s, e, _ := HalfWindow([]int{570, 585, 600, 615, 600, 585, 840, 870}, 15)
	if s != 585 || e != 615 {
		t.Errorf("%d to %d", s, e)
	}
	// Three of five around midnight: from 11:30 pm to 12:15 am.
	s, e, _ = HalfWindow([]int{1410, 1425, 0, 720, 900}, 15)
	if s != 1410 || e != 1440+15 {
		t.Errorf("%d to %d", s, e)
	}
}

func TestCaffeineWordingAndRowsAgreeInHalfShots(t *testing.T) {
	// 40 mg and 54 mg are both about half a shot; neither is "about one shot".
	if describeMg(40) != "about half a shot" || describeMg(54) != "about half a shot" {
		t.Error(describeMg(40), describeMg(54))
	}
	if describeMg(107) != "about one shot" || describeMg(160) != "about one and a half shots" {
		t.Error(describeMg(107), describeMg(160))
	}
	for _, mg := range []float64{0, 5, 40, 54, 80, 107, 160, 214, 321} {
		if describeMg(mg) != lowerASCII(caffeineRows[halfShots(mg)]) {
			t.Errorf("%v mg", mg)
		}
	}
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

func TestChi2TailMatchesTables(t *testing.T) {
	for _, c := range []struct {
		x    float64
		df   int
		want float64
		tol  float64
	}{{3.841459, 1, 0.05, 1e-6}, {9.487729, 4, 0.05, 1e-6}, {2.0, 10, 0.99634, 1e-5}, {0, 3, 1, 0}} {
		if got := ChiSF(c.x, c.df); !approx(got, c.want, c.tol) {
			t.Errorf("ChiSF(%v, %d) = %v", c.x, c.df, got)
		}
	}
}

func TestChiSquareWorkingAddsUp(t *testing.T) {
	var pairs []Pair
	for _, c := range []struct {
		r, c string
		n    int
	}{{"oat", "large", 6}, {"oat", "small", 2}, {"dairy", "large", 3}, {"dairy", "small", 9}} {
		for range c.n {
			pairs = append(pairs, Pair{c.r, c.c})
		}
	}
	r := ChiSquareTest(pairs, 499, 0)
	sum, expected := 0.0, 0.0
	for i := range 2 {
		for j := range 2 {
			sum += r.Contribution(i, j)
			expected += r.Expected[i][j]
		}
	}
	if !approx(sum, r.Chi2, 1e-9) || !approx(expected, float64(r.N), 1e-9) {
		t.Errorf("sum %v, chi2 %v, expected %v", sum, r.Chi2, expected)
	}
	if r.DF != 1 || len(r.Null) != 499 || !approx(r.PPermutation, float64(r.AsExtreme()+1)/500, 1e-12) {
		t.Errorf("df %d, null %d, p %v", r.DF, len(r.Null), r.PPermutation)
	}
	if r.SparseCells() != 2 { // oat-large 3.6 and oat-small 4.4
		t.Errorf("sparse %d", r.SparseCells())
	}
}

func TestRandomAllocationsGiveEvenlySpreadBaselinePValues(t *testing.T) {
	rng := newPyRandom(3)
	values := make([]float64, 60)
	groups := make([]string, 60)
	for i := range values {
		values[i] = float64(rng.uint32()) / (1 << 32)
		groups[i] = string("abc"[rng.randbelow(3)])
	}
	ps := RandomisedBaselinePs([]Variable{{Numbers: values}, {Categories: groups}}, 600, 0)
	for j := range 2 {
		below := 0
		for _, row := range ps {
			if row[j] < 0.05 {
				below++
			}
		}
		if share := float64(below) / float64(len(ps)); share <= 0.02 || share >= 0.09 {
			t.Errorf("variable %d: %v below 0.05", j, share)
		}
	}
}

func TestPowerCalculationsMatchTextbookValues(t *testing.T) {
	// 2 × (1.96 + 0.84)² ÷ 0.5² = 62.8, so 63 a group.
	if n := NPerGroupForMeans(0.5, 1.0); n != 63 {
		t.Errorf("%d", n)
	}
}

func TestRoundMethodsMatchReferenceValues(t *testing.T) {
	if p := TSF(2.228139, 10); !approx(p, 0.025, 1e-5) {
		t.Errorf("t_sf %v", p)
	}
	w := WelchTest([]float64{1, 2, 3, 4, 5}, []float64{2, 3, 4, 5, 9}) // R: p = 0.2937, df = 6.452
	if !approx(w.P, 0.2937, 1e-4) || !approx(w.DF, 6.452, 1e-3) {
		t.Errorf("welch p %v df %v", w.P, w.DF)
	}
	dist := PoissonBinomial([]float64{0.5, 0.5})
	if !approx(dist[0], 0.25, 1e-12) || !approx(dist[1], 0.5, 1e-12) || !approx(dist[2], 0.25, 1e-12) {
		t.Errorf("%v", dist)
	}
	lo, hi := Wilson(5, 20)
	if !approx(lo, 0.1119, 1e-4) || !approx(hi, 0.4687, 1e-4) {
		t.Errorf("wilson %v %v", lo, hi)
	}
	steps := KaplanMeier([]float64{1, 2, 2, 3, 4, 5, 6, 7, 8, 9},
		[]bool{true, true, false, true, true, false, true, true, true, false})
	want := []float64{1.0, 0.9, 0.8, 0.686, 0.571, 0.429, 0.286, 0.143}
	for i, s := range steps {
		if math.Round(s.Survival*1000)/1000 != want[i] {
			t.Errorf("step %d: %v", i, s.Survival)
		}
	}
	if m, _, _ := KMMedian(steps); m == nil || *m != 6 {
		t.Errorf("median %v", m)
	}
	if _, g := Lorenz([]float64{0, 0, 0, 4}); !approx(g, 0.75, 1e-12) {
		t.Errorf("gini %v", g)
	}
}

func TestClockWordsTheTime(t *testing.T) {
	for m, want := range map[float64]string{570: "9:30 am", 660: "11 am", 720: "midday", 0: "midnight",
		1440: "midnight", 855: "2:15 pm", 779.6: "1 pm"} {
		if got := clock(m); got != want {
			t.Errorf("clock(%v) = %q, want %q", m, got, want)
		}
	}
}

func TestOddsKeepTwoSignificantFigures(t *testing.T) {
	for bits, want := range map[float64]string{1: "2", 3.2: "9", 3.33: "10", 9.3: "630", 10: "1,000", 16.2: "75,000"} {
		if got := odds(bits); got != want {
			t.Errorf("odds(%v) = %q, want %q", bits, got, want)
		}
	}
}
