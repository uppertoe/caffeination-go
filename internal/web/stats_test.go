package web

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uppertoe/vps-app-kit/gateway"

	"github.com/uppertoe/caffeination-go/internal/store"
)

// The page tests of Python's tests/test_stats.py. The people and their
// drinks are written straight to the database, since the onboarding pages
// are ported on another branch, and each person is a Python coffee_id
// cookie, signed here as itsdangerous signs it.

// pyCookie is URLSafeSerializer(pySecret, salt="identity").dumps(id).
func pyCookie(id string) *http.Cookie {
	payload, _ := json.Marshal(id)
	value := base64.RawURLEncoding.EncodeToString(payload)
	k := sha1.Sum([]byte("identity" + "signer" + pySecret))
	mac := hmac.New(sha1.New, k[:])
	mac.Write([]byte(value))
	return &http.Cookie{Name: "coffee_id", Value: value + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
}

func TestPyCookieSignsAsPythonDoes(t *testing.T) {
	if got := pyCookie(pyUserID).Value; got != pyIdentity {
		t.Fatalf("got %s, want %s", got, pyIdentity)
	}
}

type drink struct {
	base, temp, strength, sweetener string
	size, milk, length              string // "" for NULL
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// addPerson puts a named person on the roster with a usual drink (base ""
// for none) and returns their id.
func addPerson(t *testing.T, st *store.Store, id, name string, d drink) string {
	t.Helper()
	if id == "" {
		id = store.NewID()
	}
	if _, err := st.DB().Exec(`INSERT INTO user (id, display_name, created_at, one_off, last_active_at) VALUES (?, ?, ?, 0, ?)`,
		id, name, store.Now(), store.Now()); err != nil {
		t.Fatal(err)
	}
	if d.base == "" {
		return id
	}
	if d.temp == "" {
		d.temp = "hot"
	}
	if d.strength == "" {
		d.strength = "regular"
	}
	if d.sweetener == "" {
		d.sweetener = "none"
	}
	if _, err := st.DB().Exec(`INSERT INTO saveddrink (user_id, base_id, temp, size, milk, strength, sweetener, length,
		shots, own_cup, notes, drink_name, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL, 0, NULL, NULL, ?)`,
		id, d.base, d.temp, nullable(d.size), nullable(d.milk), d.strength, d.sweetener, nullable(d.length), store.Now()); err != nil {
		t.Fatal(err)
	}
	return id
}

func get(h http.Handler, path string, as string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Header.Set(gateway.HeaderRoles, "user")
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	if as != "" {
		r.AddCookie(pyCookie(as))
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestStatsPageBeforeAnyoneHasAUsual(t *testing.T) {
	h, _ := newTestServer(t)
	w := get(h, "/stats", "")
	body := w.Body.String()
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	for _, want := range []string{"<title>Department statistics, caffeine@RCH</title>",
		"No one in this group has saved a usual drink yet.", "No rounds have been recorded yet."} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestStatsPageShowsTheDepartmentWithoutNamingAnyone(t *testing.T) {
	h, st := newTestServer(t)
	addPerson(t, st, "", "Alice Zebedee", drink{base: "latte", size: "small", milk: "oat"})
	addPerson(t, st, "", "Bob Quixote", drink{base: "latte", size: "small", milk: "full_cream"})
	me := addPerson(t, st, "", "Me Myself", drink{base: "piccolo", milk: "oat"})
	body := get(h, "/stats", me).Body.String()
	for _, want := range []string{"The controls start on your usual drink.", "Usual drinks saved:", "print-seg",
		"piccolo", "bean-mine"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, name := range []string{"usuals", "Alice", "Zebedee", "Bob", "Quixote"} {
		if strings.Contains(body, name) {
			t.Errorf("the page names %q", name)
		}
	}
}

func TestScoringADrinkReturnsJustTheResult(t *testing.T) {
	h, st := newTestServer(t)
	addPerson(t, st, "", "Alice", drink{base: "latte", size: "small", milk: "oat"})
	me := addPerson(t, st, "", "Me", drink{base: "latte", size: "small", milk: "oat"})
	w := get(h, "/stats/unusual?base_id=matcha_latte&temp=iced&size=large&milk=soy", me)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, `id="unusual-result"`) || strings.Contains(body, "<html") {
		t.Fatalf("status %d: %.300s", w.Code, body)
	}
	for _, want := range []string{"large iced soy matcha latte", "</span>Matcha latte</th>", "<td>0 of 2 usual drinks</td>"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	// A drink named in free text is not scored.
	if w := get(h, "/stats/unusual?base_id=other&drink_name=Tea", me); w.Code != 200 || w.Body.Len() != 0 {
		t.Errorf("free text: %d %q", w.Code, w.Body.String())
	}
}

func TestColleaguesFilterReturnsTheBodyAlone(t *testing.T) {
	h, st := newTestServer(t)
	me := addPerson(t, st, "", "Me", drink{base: "latte", size: "small", milk: "full_cream"})
	body := get(h, "/stats?who=all", me, "HX-Request", "true", "HX-Target", "stats").Body.String()
	if !strings.HasPrefix(strings.TrimLeft(body, " \n"), `<div id="stats"`) || strings.Contains(body, "<html") {
		t.Fatalf("%.300s", body)
	}
}

func addRound(t *testing.T, st *store.Store, at time.Time, count int) int64 {
	t.Helper()
	res, err := st.DB().Exec(`INSERT INTO round (placed_at, drink_count) VALUES (?, ?)`, store.At(at), count)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func TestRoundChartsAppearFromFiveRounds(t *testing.T) {
	h, st := newTestServer(t)
	me := addPerson(t, st, "", "Me", drink{base: "latte", size: "small", milk: "full_cream"})
	if body := get(h, "/stats", me).Body.String(); !strings.Contains(body,
		"The clock of when rounds happen appears once 5 rounds have been recorded.") {
		t.Fatal("no waiting clock")
	}
	base := time.Date(2026, 10, 26, 23, 0, 0, 0, time.UTC) // Tuesday 10 am in Melbourne
	for i := range 5 {
		addRound(t, st, base.Add(time.Duration(i%2)*24*time.Hour+time.Duration(15*i)*time.Minute), 4)
	}
	body := get(h, "/stats", me).Body.String()
	for _, want := range []string{"When rounds happen", `class="dial"`, "Rounds recorded:", "Half of all rounds fall between",
		"No day stands out yet"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	// Three of the five rounds fall on Tuesday in Melbourne (AEDT).
	days := map[string]int{}
	for _, m := range regexp.MustCompile(`data-tip="(\w+day): (\d+) rounds?,`).FindAllStringSubmatch(body, -1) {
		days[m[1]], _ = strconv.Atoi(m[2])
	}
	want := map[string]int{"Monday": 0, "Tuesday": 3, "Wednesday": 2, "Thursday": 0, "Friday": 0}
	for d, n := range want {
		if days[d] != n || len(days) != len(want) {
			t.Fatalf("days %v", days)
		}
	}
}

func TestTryingADrinkNeverSaysWhetherAColleagueHasIt(t *testing.T) {
	// Saying "no one else has this exact drink" would let anyone test a
	// guess about a colleague's order.
	h, st := newTestServer(t)
	addPerson(t, st, "", "Alice", drink{base: "mocha", size: "large", milk: "soy"})
	me := addPerson(t, st, "", "Me", drink{base: "latte", size: "small", milk: "oat"})
	page := get(h, "/stats", me).Body.String()
	probe := get(h, "/stats/unusual?base_id=mocha&size=large&milk=soy", me).Body.String()
	panel := page[strings.Index(page, `id="unusual"`):strings.Index(page, `id="caffeine"`)]
	for _, text := range []string{panel, probe} {
		low := strings.ToLower(text)
		if strings.Contains(low, "exact") || strings.Contains(low, "no one else") {
			t.Errorf("the panel speaks of exact matches")
		}
	}
}

func TestTheWorkingShowsWhatEachOptionAddsToTheScore(t *testing.T) {
	h, st := newTestServer(t)
	addPerson(t, st, "", "A", drink{base: "latte", size: "small", milk: "full_cream"})
	addPerson(t, st, "", "B", drink{base: "latte", size: "small", milk: "full_cream"})
	me := addPerson(t, st, "", "Me", drink{base: "latte", size: "small", milk: "lactose_free"})
	body := get(h, "/stats", me).Body.String()
	rows := regexp.MustCompile(`(?s)<tr class="([^"]*)">\s*<th scope="row"><span class="opt-label">(\w+)</span>(.*?)</tr>`).
		FindAllStringSubmatch(body, -1)
	byLabel := map[string][2]string{}
	for _, r := range rows {
		byLabel[r[2]] = [2]string{r[1], r[3]}
	}
	milk := byLabel["Milk"]
	if milk[0] != "is-rarest" || !strings.Contains(milk[1], "Lactose-free") || !strings.Contains(milk[1], "1 of 3 made with milk") {
		t.Errorf("milk row %q", milk)
	}
	if _, ok := byLabel["Shots"]; ok {
		t.Error("an option that does not apply is listed")
	}
	// Milk is 1 of 3 with six milks and half a drink each: −log₂(1.5 / 6) = 2 bits.
	if !strings.Contains(milk[1], ">2.0</td>") || !strings.Contains(body, "bits, which is as surprising as a 1-in-") {
		t.Errorf("milk row %q", milk[1])
	}
}

func TestSomeoneWithoutADrinkStartsOnTheMostCommonOne(t *testing.T) {
	h, st := newTestServer(t)
	addPerson(t, st, "", "A", drink{base: "cappuccino", size: "small", milk: "full_cream"})
	addPerson(t, st, "", "B", drink{base: "cappuccino", size: "small", milk: "full_cream"})
	me := addPerson(t, st, "", "Me", drink{})
	body := get(h, "/stats", me).Body.String()
	if !strings.Contains(body, "The controls start on the department’s most common usual drink.") ||
		!strings.Contains(body, `<p class="unusual-line">cappuccino</p>`) {
		t.Errorf("%.200s", body[strings.Index(body, "unusual-line"):])
	}
}

func TestSomeoneWithoutADrinkSeesThePageWhenNoOrderLeads(t *testing.T) {
	h, st := newTestServer(t)
	addPerson(t, st, "", "A", drink{base: "cappuccino", size: "small", milk: "full_cream"})
	addPerson(t, st, "", "B", drink{base: "latte", size: "small", milk: "oat"})
	me := addPerson(t, st, "", "Me", drink{})
	w := get(h, "/stats", me)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "No two colleagues share an exact order") ||
		!strings.Contains(w.Body.String(), "The controls start on the department’s most common usual drink.") {
		t.Fatalf("status %d", w.Code)
	}
}

func TestMethodPanelsRenderAndReallocate(t *testing.T) {
	h, st := newTestServer(t)
	me := addPerson(t, st, "", "Me", drink{base: "latte", size: "small", milk: "oat"})
	kinds := []drink{{base: "latte", milk: "full_cream", size: "small"}, {base: "flat_white", milk: "oat", size: "large"},
		{base: "cappuccino", milk: "soy", size: "regular"}, {base: "latte", milk: "full_cream", size: "large"},
		{base: "chai_latte", milk: "oat", size: "small"}, {base: "mocha", milk: "full_cream", size: "regular"}}
	for i := range 18 {
		addPerson(t, st, "", "P"+strconv.Itoa(i), kinds[i%len(kinds)])
	}
	page := get(h, "/stats", me).Body.String()
	again := get(h, "/stats/randomise?allocation=2", "")
	for _, want := range []string{"Options that go together", "χ² = ", "of the shuffled tables had a χ² at least as large",
		"Table 1, allocation 1", "Demonstrating the limits of a p-value"} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q", want)
		}
	}
	a := again.Body.String()
	if again.Code != 200 || !strings.Contains(a, "Table 1, allocation 2") || !strings.Contains(a, "allocation=3") ||
		!strings.Contains(a, "seen=2") {
		t.Errorf("reallocate: %d %.300s", again.Code, a)
	}
	if cookieNamed(again, "__Host-coffee") != nil {
		t.Error("reallocating set a cookie, which the Python app never did")
	}
	if w := get(h, "/stats/randomise?allocation=abc", ""); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), `"type":"int_parsing"`) {
		t.Errorf("a bad allocation: %d %s", w.Code, w.Body.String())
	}
}

// logRounds logs n rounds of the roster's usual drinks, every weekday
// morning and afternoon, with a guest in the first few.
func logRounds(t *testing.T, st *store.Store, n, guests int, base time.Time) {
	t.Helper()
	rows, err := st.DB().Query(`SELECT u.id, s.base_id, s.temp, s.size, s.milk, s.strength, s.sweetener FROM user u
		JOIN saveddrink s ON s.user_id = u.id ORDER BY u.rowid`)
	if err != nil {
		t.Fatal(err)
	}
	type sd struct {
		id, base, temp, strength, sweetener string
		size, milk                          *string
	}
	var people []sd
	for rows.Next() {
		var p sd
		if err := rows.Scan(&p.id, &p.base, &p.temp, &p.size, &p.milk, &p.strength, &p.sweetener); err != nil {
			t.Fatal(err)
		}
		people = append(people, p)
	}
	rows.Close()
	for i := range n {
		placed := base.Add(time.Duration(i/2)*24*time.Hour + time.Duration(4*(i%2))*time.Hour)
		rid := addRound(t, st, placed, 0)
		count := 0
		for j, p := range people {
			if (i+j)%3 == 0 {
				continue
			}
			count++
			if _, err := st.DB().Exec(`INSERT INTO rounddrink (round_id, user_id, base_id, temp, size, milk, strength,
				sweetener, own_cup, has_notes, guest) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, 0, 0)`,
				rid, p.id, p.base, p.temp, p.size, p.milk, p.strength, p.sweetener); err != nil {
				t.Fatal(err)
			}
		}
		if i < guests {
			count++
			if _, err := st.DB().Exec(`INSERT INTO rounddrink (round_id, base_id, temp, size, milk, strength, sweetener,
				own_cup, has_notes, guest) VALUES (?, 'hot_chocolate', 'hot', 'regular', 'full_cream', 'regular', 'none', 0, 0, 1)`,
				rid); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := st.DB().Exec(`UPDATE round SET drink_count = ? WHERE id = ?`, count, rid); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRoundPanelsWaitThenAppear(t *testing.T) {
	h, st := newTestServer(t)
	me := addPerson(t, st, "", "Me", drink{base: "latte", size: "small", milk: "full_cream"})
	for i, base := range []string{"flat_white", "long_black", "cappuccino", "chai_latte", "piccolo", "espresso"} {
		addPerson(t, st, "", "P"+strconv.Itoa(i), drink{base: base, size: "regular", milk: "oat"})
	}
	waiting := get(h, "/stats", me).Body.String()
	logRounds(t, st, 40, 6, time.Date(2026, 9, 1, 23, 0, 0, 0, time.UTC))
	ready := get(h, "/stats", me).Body.String()
	for _, want := range []string{"Waiting for rounds", "appears once colleagues have come back for another round 15 times."} {
		if !strings.Contains(waiting, want) {
			t.Errorf("waiting: missing %q", want)
		}
	}
	for _, want := range []string{"Colleagues resampled, each with all of their drinks", "A Bayesian reading",
		"account for half of the drinks in the rounds", "Rounds you have been in:", "regression to the mean"} {
		if !strings.Contains(ready, want) {
			t.Errorf("ready: missing %q", want)
		}
	}
	if !strings.Contains(ready, "Half of the gaps between a colleague’s rounds") && !strings.Contains(ready, "median gap") {
		t.Error("no time to the next coffee")
	}
	if strings.Contains(ready, "Waiting for") {
		t.Error("a section is still waiting")
	}
	for i := range 6 {
		name := "P" + strconv.Itoa(i)
		if strings.Contains(ready, ">"+name+"<") || strings.Contains(ready, " "+name+" ") {
			t.Errorf("the page names %s", name)
		}
	}
}

func TestRoundSectionsRefreshAndKeepEachViewersCount(t *testing.T) {
	h, st := newTestServer(t)
	me := addPerson(t, st, "", "Me", drink{base: "latte", size: "small", milk: "oat"})
	other := addPerson(t, st, "", "Other", drink{base: "flat_white", size: "small", milk: "oat"})
	for i, base := range []string{"cappuccino", "long_black", "piccolo", "espresso", "chai_latte"} {
		addPerson(t, st, "", "P"+strconv.Itoa(i), drink{base: base, size: "regular", milk: "full_cream"})
	}
	start := time.Date(2026, 9, 1, 23, 0, 0, 0, time.UTC)
	logRounds(t, st, 25, 0, start)
	first := get(h, "/stats", me).Body.String()
	logRounds(t, st, 1, 0, start.Add(30*24*time.Hour))
	second := get(h, "/stats", me).Body.String()
	theirs := get(h, "/stats", other).Body.String()
	count := regexp.MustCompile(`Rounds recorded:</span>\s*<span class="fact-value">(\d+)`)
	if count.FindStringSubmatch(first)[1] != "25" || count.FindStringSubmatch(second)[1] != "26" {
		t.Error("the round count did not refresh")
	}
	mine := regexp.MustCompile(`Rounds you have been in:</span>\s*<span class="fact-value">([^<]+)`)
	for _, c := range []struct {
		page, id string
	}{{second, me}, {theirs, other}} {
		var n int
		if err := st.DB().QueryRow(`SELECT count(*) FROM rounddrink WHERE user_id = ?`, c.id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if got := mine.FindStringSubmatch(c.page)[1]; got != strconv.Itoa(n) {
			t.Errorf("viewer count %s, want %d", got, n)
		}
	}
}
