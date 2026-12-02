package stats

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/store"
)

// The round-log panels (stats_rounds.py): the rounds are a sample of the
// department's coffee runs, linked to the people in them, so these report
// intervals and handle a person's repeat drinks as one person's. Each panel
// waits, with a power calculation, until there are enough rounds to say
// anything. Nothing here names anyone: only aggregates, and the viewer's
// own counts.

const chartH = 160

type loggedDrink struct {
	person  string // user id, or a one-off key for a guest or a detached drink
	options Options
	shots   float64
	guest   bool
}

type loggedRound struct {
	placed time.Time // local time
	size   int
	drinks []loggedDrink
}

func (r loggedRound) afternoon() bool { return r.placed.Hour() >= 12 }
func (r loggedRound) minutes() int    { return r.placed.Hour()*60 + r.placed.Minute() }

// loadRounds reads every round with its drinks, oldest first, in one
// statement, which is the Python app's word for word so that the drinks of
// a round come in the same order.
func loadRounds(ctx context.Context, db *sql.DB, tz *time.Location) ([]loggedRound, error) {
	rows, err := db.QueryContext(ctx, `SELECT round.id, round.placed_at, round.drink_count, rounddrink.id AS id_1, rounddrink.user_id, rounddrink.guest, rounddrink.base_id, rounddrink."temp", rounddrink.size, rounddrink.milk, rounddrink.strength, rounddrink.sweetener, rounddrink.length, rounddrink.shots
FROM round JOIN rounddrink ON rounddrink.round_id = round.id ORDER BY round.placed_at, round.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []loggedRound
	ix := map[int64]int{}
	for rows.Next() {
		var (
			rid, did                  int64
			placed                    store.Time
			size                      int
			uid                       *string
			guest                     *bool
			base, temp, strength, swt string
			sz, milk, length          *string
			shots                     *int
		)
		if err := rows.Scan(&rid, &placed, &size, &did, &uid, &guest, &base, &temp, &sz, &milk, &strength, &swt,
			&length, &shots); err != nil {
			return nil, err
		}
		i, ok := ix[rid]
		if !ok {
			i = len(out)
			ix[rid] = i
			out = append(out, loggedRound{placed: placed.In(tz), size: size})
		}
		if d, ok := menu.Get(base); !ok || d.Named {
			continue
		}
		o := AsOptions(base, temp, sz, milk, strength, swt, length, shots)
		person := "drink-" + strconv.FormatInt(did, 10)
		if uid != nil && *uid != "" {
			person = *uid
		}
		out[i].drinks = append(out[i].drinks, loggedDrink{person, o, shotsOf(o), guest != nil && *guest})
	}
	return out, rows.Err()
}

// ticks are round-number ticks from 0 to top, as (percent, label).
func ticks(top float64, count int) []Tick {
	step := 0.0
	for _, s := range []float64{0.1, 0.2, 0.25, 0.5, 1, 2, 5, 10, 20, 50, 100} {
		if top/s <= float64(count) {
			step = s
			break
		}
	}
	var out []Tick
	for v := 0.0; v <= top+1e-9; v += step {
		out = append(out, Tick{v / top * 100, fg(v)})
	}
	return out
}

// ---------------------------------------------------------------------------
// Caffeine through the day: before and after midday.

// MinEachSide is the number of drinks needed either side of midday.
const MinEachSide = 20

// Dot is one spot on a scatter chart.
type Dot struct {
	X, Y float64
	Tip  string
	R    float64 // larger where several rounds share the spot
}

// Bar3 is an error bar as percentages of an axis: estimate, low and high.
type Bar3 [3]float64

// Afternoon is the "Caffeine through the day" section.
type Afternoon struct {
	Ready         bool
	Before, After int // drinks before and after midday
	Needed        int // drinks either side for 80% power to detect half a shot
	MeanBefore    float64
	MeanAfter     float64
	Naive         *Welch // treating every drink as independent
	// Clustered is the difference with its interval from resampling people.
	Clustered      *[3]float64
	People         int
	NaiveWidth     float64
	ClusteredWidth float64 // 0 without Clustered
	// Posterior is the difference and its standard error, for the slider;
	// nil without Clustered.
	Posterior    *[2]float64
	Dots         []Dot // each round's mean, by time of day
	DotTicks     []Tick
	MiddayX      float64
	Axis         []Tick
	BarNaive     Bar3
	BarClustered Bar3
}

func colleagueDrinks(rounds []loggedRound) (out []struct {
	r *loggedRound
	d loggedDrink
}) {
	for i := range rounds {
		for _, d := range rounds[i].drinks {
			if !d.guest {
				out = append(out, struct {
					r *loggedRound
					d loggedDrink
				}{&rounds[i], d})
			}
		}
	}
	return out
}

func buildAfternoon(rounds []loggedRound, usuals []Usual) Afternoon {
	drinks := colleagueDrinks(rounds)
	var before, after []float64
	for _, x := range drinks {
		if x.r.afternoon() {
			after = append(after, x.d.shots)
		} else {
			before = append(before, x.d.shots)
		}
	}
	censusSD := 0.7
	if len(usuals) > 1 {
		census := make([]float64, len(usuals))
		for i, u := range usuals {
			census[i] = shotsOf(u.Options)
		}
		censusSD = stdev(census)
	}
	out := Afternoon{
		Ready:  len(before) >= MinEachSide && len(after) >= MinEachSide,
		Before: len(before), After: len(after),
		Needed: NPerGroupForMeans(0.5, math.Max(censusSD, 0.1)),
	}
	if !out.Ready {
		return out
	}
	out.MeanBefore, out.MeanAfter = fmean(before), fmean(after)
	out.Naive = WelchTest(after, before)
	items := make([]Clustered, len(drinks))
	people := map[string]bool{}
	for i, x := range drinks {
		g := 0
		if x.r.afternoon() {
			g = 1
		}
		items[i] = Clustered{x.d.person, g, x.d.shots}
		people[x.d.person] = true
	}
	if est, lo, hi, ok := ClusterBootstrapDiff(items, 2000, 0); ok {
		out.Clustered = &[3]float64{est, lo, hi}
		out.ClusteredWidth = hi - lo
		out.Posterior = &[2]float64{est, math.Max((hi-lo)/(2*1.96), 1e-3)}
	}
	out.People = len(people)
	out.NaiveWidth = out.Naive.High - out.Naive.Low

	// Each round's mean shots against its time of day.
	loT, hiT := 7*60, 17*60
	for _, r := range rounds {
		loT, hiT = min(loT, r.minutes()), max(hiT, r.minutes())
	}
	type spotKey struct {
		slot int
		m    float64
	}
	spots := map[spotKey]int{}
	top := 3.0
	var means []struct {
		r    loggedRound
		mean float64
	}
	for _, r := range rounds {
		var xs []float64
		for _, d := range r.drinks {
			if !d.guest {
				xs = append(xs, d.shots)
			}
		}
		if len(xs) == 0 {
			continue
		}
		m := fmean(xs)
		top = math.Max(top, m)
		means = append(means, struct {
			r    loggedRound
			mean float64
		}{r, m})
	}
	// Rounds in the same quarter hour with the same average to a quarter of
	// a shot share one dot, sized by how many, so the chart stays the same
	// size however many rounds are logged.
	for _, x := range means {
		spots[spotKey{x.r.minutes() / 15, float64(pyRound(x.mean*4)) / 4}]++
	}
	keys := make([]spotKey, 0, len(spots))
	for k := range spots {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].slot != keys[j].slot {
			return keys[i].slot < keys[j].slot
		}
		return keys[i].m < keys[j].m
	})
	span := float64(hiT - loT)
	for _, k := range keys {
		n := spots[k]
		r := 4.5
		if n != 1 {
			r = 4.5 + float64(2*math.Sqrt(float64(n-1)))
		}
		s := "s"
		if n == 1 {
			s = ""
		}
		out.Dots = append(out.Dots, Dot{
			float64(float64(k.slot*15)+7.5-float64(loT)) / span * ChartW,
			chartH - float64(k.m/top*(chartH-6)),
			fmt.Sprintf("%d round%s averaging %s shots a drink", n, s, ff(k.m, 1)),
			r,
		})
	}
	for t := loT - loT%120 + 120; t < hiT; t += 120 {
		out.DotTicks = append(out.DotTicks, Tick{float64(t-loT) / span * 100, clock(float64(t))})
	}
	out.MiddayX = float64(12*60-loT) / span * ChartW

	// The two intervals on one axis.
	ends := []float64{out.Naive.Low, out.Naive.High}
	if out.Clustered != nil {
		ends = append(ends, out.Clustered[1], out.Clustered[2])
	}
	big := 0.0
	for _, v := range ends {
		big = math.Max(big, math.Abs(v))
	}
	axisSpan := math.Max(0.5, big) * 1.15
	pct := func(v float64) float64 { return (v + axisSpan) / (2 * axisSpan) * 100 }
	for _, v := range []float64{-axisSpan, -axisSpan / 2, 0, axisSpan / 2, axisSpan} {
		label := "0"
		if math.Abs(v) > 1e-9 {
			label = fsigned(v, 1)
		}
		out.Axis = append(out.Axis, Tick{pct(v), label})
	}
	out.BarNaive = Bar3{pct(out.Naive.Difference), pct(out.Naive.Low), pct(out.Naive.High)}
	if out.Clustered != nil {
		out.BarClustered = Bar3{pct(out.Clustered[0]), pct(out.Clustered[1]), pct(out.Clustered[2])}
	}
	return out
}

// ---------------------------------------------------------------------------
// Time to the next coffee: Kaplan–Meier over the gaps between a person's
// rounds, with the gap still open at the end of the log censored.

// MinGaps is the number of return visits the curve waits for.
const (
	MinGaps = 15
	kmDays  = 42
)

// Censor is a censored gap's tick on the curve.
type Censor struct{ X, Y int }

// AtRisk is the number of gaps still at risk at a tick, placed by percent.
type AtRisk struct {
	X float64
	N int
}

// NextCoffee is the "Time to the next coffee" section.
type NextCoffee struct {
	Ready    bool
	Gaps     int // completed gaps between one person's rounds
	Censored int
	People   int
	// Median and its interval; nil where the curve never reaches one half.
	Median, MedianLow, MedianHigh *float64
	Path, Band                    string
	CensorMarks                   []Censor
	Ticks                         []Tick
	AtRisk                        []AtRisk
	HalfY                         float64
}

func buildNextCoffee(rounds []loggedRound, now time.Time) NextCoffee {
	times := map[string][]time.Time{}
	var order []string
	for _, r := range rounds {
		for _, d := range r.drinks {
			if !strings.HasPrefix(d.person, "drink-") && !d.guest {
				if _, ok := times[d.person]; !ok {
					order = append(order, d.person)
				}
				times[d.person] = append(times[d.person], r.placed)
			}
		}
	}
	var durations []float64
	var events []bool
	for _, p := range order {
		seen := uniqueTimes(times[p])
		for i := 1; i < len(seen); i++ {
			durations = append(durations, days(wallSub(seen[i], seen[i-1])))
			events = append(events, true)
		}
		durations = append(durations, math.Max(days(wallSub(now.In(seen[0].Location()), seen[len(seen)-1])), 0.01))
		events = append(events, false)
	}
	nEvents := 0
	for _, e := range events {
		if e {
			nEvents++
		}
	}
	out := NextCoffee{Ready: nEvents >= MinGaps, Gaps: nEvents, Censored: len(events) - nEvents, People: len(times),
		HalfY: chartH / 2}
	if !out.Ready {
		return out
	}
	steps := KaplanMeier(durations, events)
	out.Median, out.MedianLow, out.MedianHigh = KMMedian(steps)
	longest := 0.0
	for _, d := range durations {
		longest = math.Max(longest, d)
	}
	span := math.Min(kmDays, math.Max(7.0, longest))
	x := func(t float64) float64 { return math.Min(t, span) / span * ChartW }
	y := func(s float64) float64 { return chartH - float64(s*(chartH-4)) }
	// The curve and its band are drawn on a fixed grid of columns, one every
	// 2 units across, so the chart's size does not grow with the number of
	// gaps: each column takes the estimate in force at its right-hand edge.
	const columns = ChartW / 2
	j := 0
	current := steps[0]
	path := []string{"M0," + ff(y(1), 1)}
	var upper, lower [][2]float64
	lastS := 1.0
	for i := range columns {
		t := float64(float64(i+1)*span) / columns
		for j+1 < len(steps) && steps[j+1].T <= t {
			j++
			current = steps[j]
		}
		x0 := float64(i * 2)
		if current.Survival != lastS {
			path = append(path, fmt.Sprintf("H%d V%s", i*2, ff(y(current.Survival), 1)))
			lastS = current.Survival
		}
		upper = append(upper, [2]float64{x0, y(current.High)}, [2]float64{x0 + 2, y(current.High)})
		lower = append(lower, [2]float64{x0, y(current.Low)}, [2]float64{x0 + 2, y(current.Low)})
	}
	path = append(path, fmt.Sprintf("H%d", ChartW))
	out.Path = strings.Join(path, " ")
	for i := len(lower) - 1; i >= 0; i-- {
		upper = append(upper, lower[i])
	}
	pts := make([]string, len(upper))
	for i, p := range upper {
		pts[i] = ff(p[0], 0) + "," + ff(p[1], 1)
	}
	out.Band = "M" + strings.Join(pts, " L") + " Z"
	survivalAt := func(t float64) float64 {
		for i := len(steps) - 1; i >= 0; i-- {
			if steps[i].T <= t {
				return steps[i].Survival
			}
		}
		return 1.0
	}
	marks := map[Censor]bool{}
	for i, t := range durations {
		if !events[i] && t <= span {
			marks[Censor{pyRound(x(t)/2) * 2, pyRound(y(survivalAt(t)))}] = true
		}
	}
	for m := range marks {
		out.CensorMarks = append(out.CensorMarks, m)
	}
	sort.Slice(out.CensorMarks, func(a, b int) bool {
		ca, cb := out.CensorMarks[a], out.CensorMarks[b]
		if ca.X != cb.X {
			return ca.X < cb.X
		}
		return ca.Y < cb.Y
	})
	step := 2
	if span > 14 {
		step = 7
	}
	for t := 0; t <= int(span); t += step {
		at := 0
		for _, d := range durations {
			if d >= float64(t) {
				at++
			}
		}
		out.Ticks = append(out.Ticks, Tick{float64(t) / span * 100, strconv.Itoa(t)})
		out.AtRisk = append(out.AtRisk, AtRisk{float64(t) / span * 100, at})
	}
	out.HalfY = y(0.5)
	return out
}

// wallSub is a − b as Python subtracts two datetimes in the same time
// zone: by their wall clocks, so a gap across a change of daylight saving
// is an hour longer or shorter than the time that passed.
func wallSub(a, b time.Time) time.Duration { return naive(a).Sub(naive(b)) }

func naive(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
}

// days is a duration in days, as timedelta.total_seconds() / 86400 gives
// it: whole microseconds.
func days(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1e6 / 86400
}

func uniqueTimes(ts []time.Time) []time.Time {
	s := append([]time.Time(nil), ts...)
	sort.SliceStable(s, func(i, j int) bool { return naive(s[i]).Before(naive(s[j])) })
	var out []time.Time
	for i, t := range s {
		if i == 0 || !naive(t).Equal(naive(s[i-1])) {
			out = append(out, t)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Who comes for coffee: how concentrated the drinks are, and how the rounds'
// mix differs from the census.

// MinForAttendance is the number of rounds the section waits for.
const MinForAttendance = 20

// Mix is one kind of drink's share in the census and in the rounds.
type Mix struct {
	Group          string
	Census, Rounds float64
}

// Attendance is the "Who comes for coffee" section.
type Attendance struct {
	Ready  bool
	Rounds int
	Mine   int // the viewer's own rounds, shown only to them; 0 for none
	Gini   float64
	// GiniLow and GiniHigh are the interval; HasCI is false without one.
	GiniLow, GiniHigh float64
	HasCI             bool
	HalfShare         float64 // share of colleagues behind half the drinks
	HasHalfShare      bool
	People            int // colleagues on the roster in the comparison
	LorenzPath        string
	Mix               []Mix
}

func buildAttendance(rounds []loggedRound, usuals []Usual) Attendance {
	counts := map[string]int{}
	for _, x := range colleagueDrinks(rounds) {
		counts[x.d.person]++
	}
	out := Attendance{Ready: len(rounds) >= MinForAttendance, Rounds: len(rounds)}
	if !out.Ready || len(usuals) == 0 {
		return out
	}
	ids := make([]string, len(usuals))
	perPerson := make([]float64, len(usuals))
	for i, u := range usuals {
		ids[i] = u.UserID
		perPerson[i] = float64(counts[u.UserID])
	}
	points, gini := Lorenz(perPerson)
	out.Gini = gini
	perRound := make([][]string, len(rounds))
	for i, r := range rounds {
		perRound[i] = []string{}
		for _, d := range r.drinks {
			if !d.guest {
				perRound[i] = append(perRound[i], d.person)
			}
		}
	}
	giniOf := func(pool []string) (float64, bool) {
		c := map[string]int{}
		for _, p := range pool {
			c[p]++
		}
		vals := make([]float64, len(ids))
		for i, id := range ids {
			vals[i] = float64(c[id])
		}
		_, g := Lorenz(vals)
		return g, true
	}
	out.GiniLow, out.GiniHigh, out.HasCI = ClusterBootstrap(perRound, giniOf, 500, 0)
	out.HalfShare, out.HasHalfShare = ShareForHalf(perPerson), true
	out.People = len(usuals)
	pts := make([]string, len(points))
	for i, p := range points {
		pts[i] = ff(p.X*200, 1) + "," + ff(200-float64(p.Y*200), 1)
	}
	out.LorenzPath = "M" + strings.Join(pts, " L")
	census, logged := map[string]int{}, map[string]int{}
	nLogged := 0
	for _, u := range usuals {
		census[drinkGroup(u.Options)]++
	}
	for _, x := range colleagueDrinks(rounds) {
		logged[drinkGroup(x.d.options)]++
		nLogged++
	}
	for _, g := range DrinkGroups {
		share := 0.0
		if nLogged > 0 {
			share = float64(logged[g]) / float64(nLogged)
		}
		out.Mix = append(out.Mix, Mix{g, float64(census[g]) / float64(len(usuals)), share})
	}
	return out
}

// ---------------------------------------------------------------------------
// Round size: against independent joining, and regression to the mean.

// MinForSize is the number of rounds the section waits for.
const MinForSize = 20

// SizeBar is one bar of the round-size chart: rounds of one size, and the
// count expected if each colleague joined independently at their own rate.
type SizeBar struct {
	X, W, H  float64
	K        int
	Expected float64
}

// RTMDot is one dot of the regression-to-the-mean scatter.
type RTMDot struct {
	X, Y, R float64
	K       int
}

// RoundSize is the "Round size" section.
type RoundSize struct {
	Ready         bool
	Rounds        int
	Mean          float64
	Ratio         float64 // variance to mean
	ExpectedRatio float64 // if each colleague joined independently
	RatioP        float64 // two-sided, observed variance against expected
	Bars          []SizeBar
	SizeTicks     []Tick
	HasRTM        bool
	RTMR          float64
	Big           int // threshold for a "big" round
	AfterBig      float64
	HasAfterBig   bool
	RTMDots       []RTMDot
	RTMLine       [4]float64
}

func buildRoundSize(rounds []loggedRound) RoundSize {
	out := RoundSize{Ready: len(rounds) >= MinForSize, Rounds: len(rounds)}
	if !out.Ready {
		return out
	}
	sizes := make([]float64, len(rounds))
	isizes := make([]int, len(rounds))
	for i, r := range rounds {
		for _, d := range r.drinks {
			if !d.guest {
				isizes[i]++
			}
		}
		sizes[i] = float64(isizes[i])
	}
	out.Mean = fmean(sizes)
	joins := map[string]int{}
	var order []string
	for _, x := range colleagueDrinks(rounds) {
		if joins[x.d.person] == 0 {
			order = append(order, x.d.person)
		}
		joins[x.d.person]++
	}
	rates := make([]float64, len(order))
	terms := make([]float64, len(order))
	for i, p := range order {
		rates[i] = math.Min(1.0, float64(joins[p])/float64(len(rounds)))
		terms[i] = rates[i] * (1 - rates[i])
	}
	expectedVar := pySum(terms)
	out.Ratio = 1.0
	if out.Mean != 0 {
		out.Ratio = variance(sizes) / out.Mean
	}
	out.ExpectedRatio = 1.0
	if len(rates) > 0 {
		out.ExpectedRatio = expectedVar / pySum(rates)
	}
	out.RatioP = VarianceTest(sizes, expectedVar)
	topK := 0
	seen := map[int]int{}
	for _, s := range isizes {
		topK = max(topK, s)
		seen[s]++
	}
	topK++
	dist := PoissonBinomial(rates)
	expected := make([]float64, topK+1)
	peak := 0.0
	for k := range expected {
		if k < len(dist) {
			expected[k] = dist[k] * float64(len(sizes))
		}
		peak = math.Max(peak, math.Max(float64(seen[k]), expected[k]))
	}
	w := float64(ChartW) / float64(topK+1)
	for k := range expected {
		out.Bars = append(out.Bars, SizeBar{float64(float64(k)*w) + 2, w - 4, float64(seen[k]) / peak, seen[k], expected[k] / peak})
	}
	tickStep := 1
	if topK > 12 {
		tickStep = 2
	}
	for k := 0; k <= topK; k += tickStep {
		out.SizeTicks = append(out.SizeTicks, Tick{(float64(k) + 0.5) / float64(topK+1) * 100, strconv.Itoa(k)})
	}

	if len(sizes)-1 >= 5 && pstdev(sizes) > 0 {
		xs, ys := sizes[:len(sizes)-1], sizes[1:]
		mx, my := fmean(xs), fmean(ys)
		sxxTerms := make([]float64, len(xs))
		sxyTerms := make([]float64, len(xs))
		for i := range xs {
			sxxTerms[i] = (xs[i] - mx) * (xs[i] - mx)
			sxyTerms[i] = (xs[i] - mx) * (ys[i] - my)
		}
		sxx := pySum(sxxTerms)
		slope := 0.0
		if sxx != 0 {
			slope = pySum(sxyTerms) / sxx
		}
		out.HasRTM = true
		if py := pstdev(ys); py != 0 {
			out.RTMR = float64(slope*pstdev(xs)) / py
		}
		out.Big = int(math.Ceil(quantilesExclusive(sizes, 4)[2]))
		var after []float64
		for i := range xs {
			if xs[i] >= float64(out.Big) {
				after = append(after, ys[i])
			}
		}
		if len(after) > 0 {
			out.AfterBig, out.HasAfterBig = fmean(after), true
		}
		m := float64(topK)
		scale := func(v float64) float64 { return v / m * 200 }
		// Sizes are whole numbers, so repeated pairs share one dot, sized by
		// how many.
		type pair struct{ a, b int }
		pairs := map[pair]int{}
		for i := 1; i < len(isizes); i++ {
			pairs[pair{isizes[i-1], isizes[i]}]++
		}
		keys := make([]pair, 0, len(pairs))
		for k := range pairs {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].a != keys[j].a {
				return keys[i].a < keys[j].a
			}
			return keys[i].b < keys[j].b
		})
		for _, k := range keys {
			n := pairs[k]
			out.RTMDots = append(out.RTMDots, RTMDot{scale(float64(k.a)), 200 - scale(float64(k.b)),
				3.2 + float64(1.6*math.Sqrt(float64(n-1))), n})
		}
		out.RTMLine = [4]float64{0, 200 - scale(my-float64(slope*mx)), 200, 200 - scale(my+float64(slope*(m-mx)))}
	}
	return out
}

// RoundPanels are the round-log sections that resample.
type RoundPanels struct {
	Afternoon  Afternoon
	NextCoffee NextCoffee
	Attendance Attendance
	Size       RoundSize
}

// The round sections take tens of milliseconds to compute, from their
// resampling, and change only when a round is logged or the roster does,
// so the last few results are kept, keyed on both. The time to the next
// coffee also depends on today's date, which is part of the key; as in the
// Python app, its "now" is the moment the day's first viewer asked.
var panelsCache = newMemo[RoundPanels](4)

// buildRoundPanels builds the round sections, with the viewer's own count.
func buildRoundPanels(rounds []loggedRound, usuals []Usual, viewerID string, now time.Time) RoundPanels {
	var key strings.Builder
	for _, r := range rounds {
		fmt.Fprintf(&key, "%d/%d/", r.placed.UnixMicro(), r.size)
		for _, d := range r.drinks {
			key.WriteString(d.person)
			key.WriteByte(',')
		}
		key.WriteByte(';')
	}
	key.WriteByte('|')
	for _, u := range usuals {
		fmt.Fprintf(&key, "%s/%s/%t;", u.UserID, u.Line, u.Active)
	}
	key.WriteString(now.UTC().Format("|2006-01-02"))
	panels := panelsCache.get(key.String(), func() RoundPanels {
		return RoundPanels{
			Afternoon:  buildAfternoon(rounds, usuals),
			NextCoffee: buildNextCoffee(rounds, now),
			Attendance: buildAttendance(rounds, usuals),
			Size:       buildRoundSize(rounds),
		}
	})
	// The viewer's own count is the one part that differs between viewers.
	panels.Attendance.Mine = 0
	for _, r := range rounds {
		for _, d := range r.drinks {
			if d.person == viewerID {
				panels.Attendance.Mine++
			}
		}
	}
	return panels
}

// Headline is the difference the section leads with, with its interval:
// the resampled one where there is one, and Welch's otherwise.
func (a Afternoon) Headline() [3]float64 {
	if a.Clustered != nil {
		return *a.Clustered
	}
	return [3]float64{a.Naive.Difference, a.Naive.Low, a.Naive.High}
}

// CIRow is one interval on the figure's shared axis.
type CIRow struct {
	Label     string
	Bar       Bar3
	Low, High float64
}

// CIRows are the intervals the figure draws: Welch's, and the resampled
// one where there is one.
func (a Afternoon) CIRows() []CIRow {
	rows := []CIRow{{"Every drink treated as independent", a.BarNaive, a.Naive.Low, a.Naive.High}}
	if a.Clustered != nil {
		rows = append(rows, CIRow{"Colleagues resampled, each with all of their drinks", a.BarClustered,
			a.Clustered[1], a.Clustered[2]})
	}
	return rows
}
