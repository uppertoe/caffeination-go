package stats

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// The parity cases in testdata/methods.json are made by
// tools/parity/gen_stats_cases.py from the Python app's own code. Draws and
// arithmetic must match to the last bit; anything that passes through the
// C maths library (exp, log, lgamma, erfc, pow) must match to 1e-12, since
// Go's library and the platform's may differ in the last bit.

type methodCase struct {
	Fn     string            `json:"fn"`
	Args   []json.RawMessage `json:"args"`
	Result json.RawMessage   `json:"result"`
}

func loadCases(t *testing.T) []methodCase {
	t.Helper()
	b, err := os.ReadFile("testdata/methods.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []methodCase
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

func arg[T any](t *testing.T, c methodCase, i int) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(c.Args[i], &v); err != nil {
		t.Fatalf("%s arg %d: %v", c.Fn, i, err)
	}
	return v
}

func result[T any](t *testing.T, c methodCase) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(c.Result, &v); err != nil {
		t.Fatalf("%s result: %v", c.Fn, err)
	}
	return v
}

// close reports whether a and b agree to within tol, relative to their size.
func close(a, b, tol float64) bool {
	if a == b {
		return true
	}
	return math.Abs(a-b) <= tol*math.Max(1, math.Max(math.Abs(a), math.Abs(b)))
}

func checkFloats(t *testing.T, c methodCase, got, want []float64, tol float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: got %d values, want %d", c.Fn, len(got), len(want))
		return
	}
	for i := range got {
		if !close(got[i], want[i], tol) {
			t.Errorf("%s [%d]: got %v, want %v", c.Fn, i, got[i], want[i])
			return
		}
	}
}

func TestMethodsMatchPython(t *testing.T) {
	const exact, libm = 0, 1e-12
	counts := map[string]int{}
	for _, c := range loadCases(t) {
		counts[c.Fn]++
		switch c.Fn {
		case "getrandbits32":
			r := newPyRandom(arg[int64](t, c, 0))
			want := result[[]uint32](t, c)
			for i, w := range want {
				if got := r.uint32(); got != w {
					t.Errorf("getrandbits seed %s draw %d: got %d, want %d", c.Args[0], i, got, w)
				}
			}
		case "shuffle":
			r := newPyRandom(arg[int64](t, c, 0))
			xs := make([]int, arg[int](t, c, 1))
			for i := range xs {
				xs[i] = i
			}
			shuffle(r, xs)
			checkInts(t, c, xs, result[[]int](t, c))
		case "randrange":
			r := newPyRandom(arg[int64](t, c, 0))
			want := result[[]int](t, c)
			got := make([]int, len(want))
			for i := range got {
				got[i] = r.randrange(arg[int](t, c, 1))
			}
			checkInts(t, c, got, want)
		case "fsum":
			checkFloats(t, c, []float64{fsum(arg[[]float64](t, c, 0))}, []float64{result[float64](t, c)}, exact)
		case "sum":
			checkFloats(t, c, []float64{pySum(arg[[]float64](t, c, 0))}, []float64{result[float64](t, c)}, exact)
		case "fmean":
			checkFloats(t, c, []float64{fmean(arg[[]float64](t, c, 0))}, []float64{result[float64](t, c)}, exact)
		case "variance":
			checkFloats(t, c, []float64{variance(arg[[]float64](t, c, 0))}, []float64{result[float64](t, c)}, exact)
		case "stdev":
			checkFloats(t, c, []float64{stdev(arg[[]float64](t, c, 0))}, []float64{result[float64](t, c)}, exact)
		case "pstdev":
			checkFloats(t, c, []float64{pstdev(arg[[]float64](t, c, 0))}, []float64{result[float64](t, c)}, exact)
		case "median":
			checkFloats(t, c, []float64{median(arg[[]float64](t, c, 0))}, []float64{result[float64](t, c)}, exact)
		case "quantiles_inclusive":
			checkFloats(t, c, quantilesInclusive(arg[[]float64](t, c, 0), 4), result[[]float64](t, c), exact)
		case "quantiles_exclusive":
			checkFloats(t, c, quantilesExclusive(arg[[]float64](t, c, 0), 4), result[[]float64](t, c), exact)
		case "chi2_sf":
			checkFloats(t, c, []float64{ChiSF(arg[float64](t, c, 0), arg[int](t, c, 1))}, []float64{result[float64](t, c)}, libm)
		case "t_sf":
			checkFloats(t, c, []float64{TSF(arg[float64](t, c, 0), arg[float64](t, c, 1))}, []float64{result[float64](t, c)}, libm)
		case "t_quantile":
			checkFloats(t, c, []float64{TQuantile(arg[float64](t, c, 0), arg[float64](t, c, 1))}, []float64{result[float64](t, c)}, libm)
		case "wilson":
			lo, hi := Wilson(arg[int](t, c, 0), arg[int](t, c, 1))
			checkFloats(t, c, []float64{lo, hi}, result[[]float64](t, c), exact)
		case "chi_square":
			checkChiSquare(t, c)
		case "allocate":
			checkInts(t, c, Allocate(arg[int](t, c, 0), arg[int64](t, c, 1)), result[[]int](t, c))
		case "rank_sum_p":
			checkFloats(t, c, []float64{RankSumP(arg[[]float64](t, c, 0), arg[[]float64](t, c, 1))}, []float64{result[float64](t, c)}, libm)
		case "chi2_textbook_p":
			checkFloats(t, c, []float64{ChiTextbookP(arg[[]string](t, c, 0), arg[[]int](t, c, 1))}, []float64{result[float64](t, c)}, libm)
		case "randomised_baseline_ps":
			vars := []Variable{{Numbers: arg[[]float64](t, c, 0)}, {Categories: arg[[]string](t, c, 1)}}
			got := RandomisedBaselinePs(vars, arg[int](t, c, 2), arg[int64](t, c, 3))
			want := result[[][]float64](t, c)
			for i := range want {
				checkFloats(t, c, got[i], want[i], libm)
			}
		case "holm_adjust":
			checkFloats(t, c, HolmAdjust(arg[[]float64](t, c, 0)), result[[]float64](t, c), exact)
		case "even_spread_p":
			checkFloats(t, c, []float64{EvenSpreadP(arg[[]int](t, c, 0), 1999, 0)}, []float64{result[float64](t, c)}, libm)
		case "half_window":
			s, e, _ := HalfWindow(arg[[]int](t, c, 0), 15)
			checkInts(t, c, []int{s, e}, result[[]int](t, c))
		case "n_per_group_for_means":
			checkInts(t, c, []int{NPerGroupForMeans(arg[float64](t, c, 0), arg[float64](t, c, 1))}, []int{result[int](t, c)})
		case "welch":
			w := WelchTest(arg[[]float64](t, c, 0), arg[[]float64](t, c, 1))
			df := w.DF
			if math.IsInf(df, 1) {
				df = 1e308
			}
			checkFloats(t, c, []float64{w.Difference, w.SE, df, w.P, w.Low, w.High}, result[[]float64](t, c), libm)
		case "cluster_bootstrap_diff":
			var items []Clustered
			for _, raw := range arg[[][]json.RawMessage](t, c, 0) {
				var it Clustered
				_ = json.Unmarshal(raw[0], &it.Cluster)
				_ = json.Unmarshal(raw[1], &it.Group)
				_ = json.Unmarshal(raw[2], &it.Value)
				items = append(items, it)
			}
			var got []float64
			if est, lo, hi, ok := ClusterBootstrapDiff(items, 2000, 0); ok {
				got = []float64{est, lo, hi}
			}
			checkFloats(t, c, got, result[[]float64](t, c), exact)
		case "kaplan_meier":
			steps := KaplanMeier(arg[[]float64](t, c, 0), arg[[]bool](t, c, 1))
			want := result[struct {
				Steps  [][]float64 `json:"steps"`
				Median []float64   `json:"median"`
			}](t, c)
			if len(steps) != len(want.Steps) {
				t.Errorf("kaplan_meier: got %d steps, want %d", len(steps), len(want.Steps))
				continue
			}
			for i, s := range steps {
				checkFloats(t, c, []float64{s.T, s.Survival, s.Low, s.High, float64(s.AtRisk)}, want.Steps[i], libm)
			}
			m, lo, hi := KMMedian(steps)
			var got []float64
			for _, p := range []*float64{m, lo, hi} {
				if p == nil {
					got = append(got, -1)
				} else {
					got = append(got, *p)
				}
			}
			checkFloats(t, c, got, want.Median, exact)
		case "lorenz":
			pts, g := Lorenz(arg[[]float64](t, c, 0))
			want := result[struct {
				Points [][]float64 `json:"points"`
				Gini   float64     `json:"gini"`
			}](t, c)
			var flat, wflat []float64
			for i, p := range pts {
				flat = append(flat, p.X, p.Y)
				wflat = append(wflat, want.Points[i]...)
			}
			checkFloats(t, c, append(flat, g), append(wflat, want.Gini), exact)
		case "share_for_half":
			checkFloats(t, c, []float64{ShareForHalf(arg[[]float64](t, c, 0))}, []float64{result[float64](t, c)}, exact)
		case "cluster_bootstrap_gini":
			clusters := arg[[][]string](t, c, 0)
			ids := arg[[]string](t, c, 1)
			gini := func(pool []string) (float64, bool) {
				n := map[string]int{}
				for _, p := range pool {
					n[p]++
				}
				vals := make([]float64, len(ids))
				for i, id := range ids {
					vals[i] = float64(n[id])
				}
				_, g := Lorenz(vals)
				return g, true
			}
			var got []float64
			if lo, hi, ok := ClusterBootstrap(clusters, gini, 500, 0); ok {
				got = []float64{lo, hi}
			}
			checkFloats(t, c, got, result[[]float64](t, c), exact)
		case "poisson_binomial":
			checkFloats(t, c, PoissonBinomial(arg[[]float64](t, c, 0)), result[[]float64](t, c), exact)
		case "variance_test":
			checkFloats(t, c, []float64{VarianceTest(arg[[]float64](t, c, 0), arg[float64](t, c, 1))}, []float64{result[float64](t, c)}, libm)
		default:
			t.Errorf("no check for %s", c.Fn)
		}
	}
	if len(counts) < 30 {
		t.Errorf("only %d kinds of case were checked", len(counts))
	}
}

func checkInts(t *testing.T, c methodCase, got, want []int) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s %s: got %v, want %v", c.Fn, c.Args, got, want)
		return
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("%s %s: got %v, want %v", c.Fn, c.Args, got, want)
			return
		}
	}
}

func checkChiSquare(t *testing.T, c methodCase) {
	t.Helper()
	var raw [][]string
	if err := json.Unmarshal(c.Args[0], &raw); err != nil {
		t.Fatal(err)
	}
	pairs := make([]Pair, len(raw))
	for i, p := range raw {
		pairs[i] = Pair{p[0], p[1]}
	}
	got := ChiSquareTest(pairs, 499, 0)
	want := result[struct {
		Rows         []string    `json:"rows"`
		Cols         []string    `json:"cols"`
		Observed     [][]int     `json:"observed"`
		Expected     [][]float64 `json:"expected"`
		Chi2         float64     `json:"chi2"`
		DF           int         `json:"df"`
		PTextbook    float64     `json:"p_textbook"`
		PPermutation float64     `json:"p_permutation"`
		Null         []float64   `json:"null"`
		CramersV     float64     `json:"cramers_v"`
		AsExtreme    int         `json:"as_extreme"`
		SparseCells  int         `json:"sparse_cells"`
	}](t, c)
	if got == nil {
		t.Fatalf("chi_square %s: got nil", c.Args[0])
	}
	checkFloats(t, c, got.Null, want.Null, 0)
	checkFloats(t, c, []float64{got.Chi2, got.PPermutation, got.CramersV}, []float64{want.Chi2, want.PPermutation, want.CramersV}, 0)
	checkFloats(t, c, []float64{got.PTextbook}, []float64{want.PTextbook}, 1e-12)
	checkInts(t, c, []int{got.DF, got.AsExtreme(), got.SparseCells()}, []int{want.DF, want.AsExtreme, want.SparseCells})
	for i := range want.Expected {
		checkFloats(t, c, got.Expected[i], want.Expected[i], 0)
		checkInts(t, c, got.Observed[i], want.Observed[i])
	}
}
