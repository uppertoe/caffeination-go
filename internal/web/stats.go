package web

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/uppertoe/vps-app-kit/router"

	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/orders"
	"github.com/uppertoe/caffeination-go/internal/stats"
)

// statsRoutes registers the statistics page (main.py's /stats routes).
func (s *Server) statsRoutes(rt *router.Router) {
	rt.HandleFunc("GET /stats", member, s.statsPage)
	rt.HandleFunc("GET /stats/unusual", member, s.statsUnusual)
	rt.HandleFunc("GET /stats/randomise", member, s.statsRandomise)
}

// statsPage is the statistics page. The colleagues filter re-requests it
// with htmx targeting #stats, which gets the body alone.
func (s *Server) statsPage(w http.ResponseWriter, r *http.Request) {
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	who := stats.Who(lastValue(r.URL.Query(), "who"))
	// Every expired order is closed first, so that it is logged as a round
	// (orders.purge_all_expired_orders).
	if _, err := orders.PurgeAllExpired(r.Context(), s.store.DB(), s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := stats.BuildPage(r.Context(), s.store.DB(), u.ID, who, s.now(), s.tz)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v := statsView{Page: p, Form: unusualForm(p.Chosen)}
	if r.Header.Get("HX-Target") == "stats" {
		s.renderPartial(w, r, http.StatusOK, "stats_body", v)
		return
	}
	s.render(w, r, http.StatusOK, page{Name: "stats.html", Scripts: []string{"js/stats.js"}, Data: v})
}

// statsUnusual re-scores the drink picked in "How unusual a drink is".
func (s *Server) statsUnusual(w http.ResponseWriter, r *http.Request) {
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q := r.URL.Query()
	everyone, err := stats.LoadUsuals(r.Context(), s.store.DB(), s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	usuals := stats.UsualsFor(everyone, stats.Who(lastValue(q, "who")))
	chosen, ok := stats.ChosenFromForm(menu.FormFromValues(q))
	if len(usuals) == 0 || !ok {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		return
	}
	s.renderPartial(w, r, http.StatusOK, "stats_unusual", stats.BuildUnusual(usuals, chosen, u.ID))
}

// statsRandomise is another random allocation for the baseline table.
// seen and hits carry the viewer's running tally of allocations drawn and
// those with a baseline p-value below 0.05, before this one. As in the
// Python app, it reads no identity.
func (s *Server) statsRandomise(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ints, ok := queryInts(w, q, []queryInt{{"allocation", 1}, {"seen", 1}, {"hits", 0}})
	if !ok {
		return
	}
	allocation, seen, hits := ints[0], ints[1], ints[2]
	everyone, err := stats.LoadUsuals(r.Context(), s.store.DB(), s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	who := stats.Who(lastValue(q, "who"))
	rnd := stats.BuildRandomisation(stats.UsualsFor(everyone, who), max(1, allocation))
	if rnd == nil {
		// No page offers this for a group too small to allocate; the Python
		// template failed on it with Starlette's plain 500, which this keeps.
		s.log.Warn("stats: too few usual drinks to allocate", "route", r.Pattern)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	s.renderPartial(w, r, http.StatusOK, "stats_randomise", randomiseView{
		R: rnd, Who: who, Seen: int(max(1, seen)), Hits: int(max(0, min(hits, seen-1))),
	})
}

// lastValue is a query parameter as FastAPI reads a single one: the last
// value sent, or "" when there is none.
func lastValue(q url.Values, key string) string {
	if v := q[key]; len(v) > 0 {
		return v[len(v)-1]
	}
	return ""
}

type queryInt struct {
	name string
	def  int64
}

// queryInts reads integer query parameters as FastAPI does: a missing one
// takes its default, and any that is not an integer refuses the request
// with 422 and FastAPI's description of the error.
func queryInts(w http.ResponseWriter, q url.Values, params []queryInt) ([]int64, bool) {
	type problem struct {
		Type  string   `json:"type"`
		Loc   []string `json:"loc"`
		Msg   string   `json:"msg"`
		Input string   `json:"input"`
	}
	var out []int64
	var problems []problem
	for _, p := range params {
		raw := q[p.name]
		if len(raw) == 0 {
			out = append(out, p.def)
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(raw[len(raw)-1]), 10, 64)
		if err != nil {
			problems = append(problems, problem{"int_parsing", []string{"query", p.name},
				"Input should be a valid integer, unable to parse string as an integer", raw[len(raw)-1]})
		}
		out = append(out, v)
	}
	if len(problems) > 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(map[string]any{"detail": problems})
		return nil, false
	}
	return out, true
}

// statsView is what the statistics page and its body render.
type statsView struct {
	*stats.Page
	Form statsDrinkForm
}

// TopOrder is the "Most common exact order" fact.
func (v statsView) TopOrder() string {
	b := v.Board
	switch {
	case b.TopLine != "":
		return fmt.Sprintf("%s, chosen by %d colleagues", b.TopLine, b.TopCount)
	case b.TiedCount < 2:
		return "No two colleagues share an exact order"
	}
	return fmt.Sprintf("%d exact orders are tied, each shared by %d colleagues", b.Tied, b.TiedCount)
}

// ReadyPairs are the pairs of options that could be tested.
func (v statsView) ReadyPairs() []*stats.PairView {
	var out []*stats.PairView
	for _, p := range v.Pairs {
		if p.Ready {
			out = append(out, p)
		}
	}
	return out
}

// RandomiseView is the first allocation, as the page shows it.
func (v statsView) RandomiseView() randomiseView {
	return randomiseView{R: v.Randomisation, Who: v.Who, Seen: v.Seen, Hits: v.Hits}
}

// GiniText is the "Gini coefficient" fact, with its interval.
func (v statsView) GiniText() string {
	t := v.RoundPanels.Attendance
	s := pyFixed(t.Gini, 2)
	if t.HasCI {
		s += " (95% interval " + pyFixed(t.GiniLow, 2) + " to " + pyFixed(t.GiniHigh, 2) + ")"
	}
	return s
}

// MixSentence compares the mix of drinks in the rounds with the
// department's.
func (v statsView) MixSentence() string {
	drift := 0.0
	for _, m := range v.RoundPanels.Attendance.Mix {
		drift = math.Max(drift, math.Abs(m.Census-m.Rounds))
	}
	points := strconv.Itoa(int(math.RoundToEven(drift * 100)))
	if drift >= 0.05 {
		return "The mix of drinks in the rounds differs from the department’s by up to " + points +
			" percentage points, because the rounds draw on the colleagues who come. That difference is selection bias: a study of the rounds alone would describe the people who come for coffee, not the department."
	}
	how := "to within " + points + " percentage points"
	if drift < 0.01 {
		how = "almost exactly"
	}
	return "The mix of drinks in the rounds matches the department’s " + how +
		". Had it differed, that would be selection bias: a study of the rounds alone would describe the people who come for coffee, not the department."
}

// AttendanceWait is the waiting sentence for "Who comes for coffee".
func (v statsView) AttendanceWait() string {
	s := fmt.Sprintf("The spread of rounds across colleagues appears once %d rounds have been recorded.", v.Needs.Attendance)
	if mine := v.RoundPanels.Attendance.Mine; mine > 0 {
		unit := " rounds"
		if mine == 1 {
			unit = " round"
		}
		s += " You have been in " + strconv.Itoa(mine) + unit + " so far."
	}
	return s
}

// randomiseView is one allocation's Table 1 with the viewer's tally.
type randomiseView struct {
	R          *stats.Randomisation
	Who        string
	Seen, Hits int
}

// HitsNow is the tally including this allocation.
func (v randomiseView) HitsNow() int {
	if v.R.AnyBelow {
		return v.Hits + 1
	}
	return v.Hits
}

// NextURL asks for the next allocation, carrying the tally.
func (v randomiseView) NextURL() string {
	return fmt.Sprintf("/stats/randomise?who=%s&allocation=%d&seen=%d&hits=%d", v.Who, v.R.Allocation+1, v.Seen+1, v.HitsNow())
}

// statsDrinkForm is the context of the drink controls in "How unusual a drink
// is" (main.py's _unusual_form_ctx): the drink builder's context, set to
// the drink being scored, with the drinks named in free text left out.
type statsDrinkForm struct {
	Rules            string
	InitialJSON      string
	Drinks           []menu.Drink
	MilkOptions      menu.Labels
	StrengthOptions  menu.Labels
	SweetenerOptions menu.Labels
	DrinkName        string
	Shots            int // 0 for none
}

func unusualForm(chosen stats.Options) statsDrinkForm {
	pick := func(p *string, def string) string {
		if p == nil || *p == "" {
			return def
		}
		return *p
	}
	initial := map[string]string{
		"baseId":    chosen.BaseID,
		"temp":      pick(chosen.Temp, menu.TempHot),
		"size":      pick(chosen.Size, menu.SizeSmall),
		"milk":      pick(chosen.Milk, menu.MilkFullCream),
		"strength":  pick(chosen.Strength, menu.StrengthRegular),
		"sweetener": pick(chosen.Sweetener, menu.SweetenerNone),
		"length":    pick(chosen.Length, menu.LengthShort),
	}
	b, _ := json.Marshal(initial)
	f := statsDrinkForm{
		Rules: menu.RulesJSON(), InitialJSON: string(b),
		MilkOptions: menu.MilkLabels, StrengthOptions: menu.StrengthLabels, SweetenerOptions: menu.SweetenerLabels,
	}
	if chosen.Shots != nil {
		f.Shots = *chosen.Shots
	}
	for _, d := range menu.Drinks() {
		if !d.Named {
			f.Drinks = append(f.Drinks, d)
		}
	}
	return f
}

// ---------------------------------------------------------------------------
// Template functions: Python's number formatting, and the little
// arithmetic the Jinja templates did inline. Each operation is its own
// function call, so it rounds once, as Python's does.

func init() {
	templateFuncs["fx"] = func(x any, places int) string { return pyFixed(num(x), places) }
	templateFuncs["pct"] = func(x float64) string {
		return strconv.Itoa(int(math.RoundToEven(x*100))) + "%"
	}
	templateFuncs["pval"] = func(p float64) string {
		if p < 0.001 {
			return "less than 0.001"
		}
		return pyFixed(p, 3)
	}
	templateFuncs["peq"] = func(p float64) string {
		if p < 0.001 {
			return "p < 0.001"
		}
		return "p = " + pyFixed(p, 3)
	}
	templateFuncs["signed"] = signed
	templateFuncs["shots"] = func(x float64) string {
		s := pyFixed(x, 1)
		if s == "1.0" {
			return s + " shot"
		}
		return s + " shots"
	}
	templateFuncs["lower"] = strings.ToLower
	// article is "An" before a drink whose name starts with a vowel, and
	// "A" otherwise, to start a sentence.
	templateFuncs["article"] = func(label string) string {
		l := strings.ToLower(label)
		if l == "" || strings.ContainsAny(l[:1], "aeiou") {
			return "An"
		}
		return "A"
	}
	templateFuncs["str"] = strconv.Itoa
	templateFuncs["strNonZero"] = func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	templateFuncs["pluralWord"] = func(n int, one, many string) string {
		if n == 1 {
			return one
		}
		return many
	}
	templateFuncs["add"] = func(a, b any) float64 { return num(a) + num(b) }
	templateFuncs["sub"] = func(a, b any) float64 { return num(a) - num(b) }
	templateFuncs["mul"] = func(a, b any) float64 { return num(a) * num(b) }
	templateFuncs["div"] = func(a, b any) float64 { return num(a) / num(b) }
	templateFuncs["neg"] = func(a float64) float64 { return -a }
	templateFuncs["abs"] = math.Abs
	templateFuncs["addInt"] = func(a, b int) int { return a + b }
	templateFuncs["mulInt"] = func(a, b int) int { return a * b }
	templateFuncs["minInt"] = func(a, b int) int { return min(a, b) }
	templateFuncs["modInt"] = func(a, b int) int { return a % b }
	templateFuncs["nonzero"] = func(p *float64) bool { return p != nil && *p != 0 }
	templateFuncs["deref"] = func(p *float64) float64 { return *p }
	templateFuncs["chiSum"] = func(v *stats.PairView) string {
		var parts []string
		for _, line := range v.Cells {
			for _, c := range line {
				parts = append(parts, pyFixed(c.Contribution, 2))
			}
		}
		return strings.Join(parts, " + ")
	}
	templateFuncs["markerEdge"] = func(x float64) string {
		switch {
		case x < 90:
			return "start"
		case x > 510:
			return "end"
		}
		return "middle"
	}
	templateFuncs["bitsWidth"] = func(bits, total float64) string {
		return pyFixed(math.Min(bits/math.Max(total, 0.01), 1)*100, 1)
	}
	templateFuncs["meterWidth"] = func(have, need int) string {
		return pyFixed(math.Min(float64(have)/float64(need), 1)*100, 0)
	}
	templateFuncs["bayesResult"] = func(est, se float64) string {
		wd := 1 / (se * se)
		psd := math.Sqrt(1 / (4 + wd))
		mean := est * wd * psd * psd
		return "The posterior puts the difference at " + signed(mean) + " shots, with a 95% credible interval of " +
			signed(mean-float64(1.96*psd)) + " to " + signed(mean+float64(1.96*psd)) + "."
	}
}

// pyFixed is Python's "%.<places>f" % x.
func pyFixed(x float64, places int) string { return strconv.FormatFloat(x, 'f', places, 64) }

// signed is a number with its sign and two places, with a true minus sign.
func signed(x float64) string {
	s := pyFixed(x, 2)
	if !strings.HasPrefix(s, "-") {
		s = "+" + s
	}
	return strings.ReplaceAll(s, "-", "−")
}

// num reads a template number, int or float, as a float.
func num(x any) float64 {
	switch v := x.(type) {
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case float64:
		return v
	}
	panic(fmt.Sprintf("stats: %T is not a number", x))
}
