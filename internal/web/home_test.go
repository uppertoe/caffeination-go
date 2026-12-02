package web

// The home page, onboarding, the person's own settings and the people they
// create, ported from the Python app's tests/test_name_flow.py,
// test_people_flow.py, test_manage_flow.py, test_oneoff_and_edit.py, the
// route parts of test_other_drink.py and the HTTP parts of test_drinks.py.

import (
	"context"
	"database/sql"
	"errors"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uppertoe/vps-app-kit/gateway"

	"github.com/uppertoe/caffeination-go/internal/config"
	"github.com/uppertoe/caffeination-go/internal/store"
)

// testClock is the server's clock: real time, moved on by the tests that
// need hours to pass, where the Python tests backdated rows.
type testClock struct {
	mu     sync.Mutex
	offset time.Duration
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.offset)
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.offset += d
}

// testApp is one server, as the Python tests' create_app() over one
// database, with its clock.
type testApp struct {
	t     *testing.T
	h     http.Handler
	st    *store.Store
	clock *testClock
}

func newApp(t *testing.T) *testApp {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	clock := &testClock{}
	cfg := config.Config{PublicURL: origin, DeviceKey: "0123456789abcdef0123456789abcdef",
		LegacySecretKey: pySecret, Timezone: "Australia/Melbourne"}
	srv, err := New(Deps{Config: cfg, Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Site: NewSite("caffeine@RCH", "Fuelling smooth anaesthesia since 2026", "Department of Anaesthesia",
			"help@example.org"), Now: clock.now})
	if err != nil {
		t.Fatal(err)
	}
	return &testApp{t: t, h: srv.Handler(), st: st, clock: clock}
}

// client is one person's browser, as the Python TestClient: it keeps the
// cookies each response sets and sends them with the next request.
type client struct {
	app *testApp
	jar map[string]*http.Cookie
}

func (a *testApp) client() *client { return &client{app: a, jar: map[string]*http.Cookie{}} }

// form is a form's fields, as name, value pairs.
func form(kv ...string) url.Values {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Add(kv[i], kv[i+1])
	}
	return v
}

// do sends a request from the hospital network with the client's cookies.
// headers are name, value pairs.
func (c *client) do(method, path string, body url.Values, headers ...string) *httptest.ResponseRecorder {
	var r *http.Request
	if body != nil {
		r = httptest.NewRequest(method, path, strings.NewReader(body.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	r.Header.Set(gateway.HeaderRoles, "user")
	if method != "GET" {
		r.Header.Set("Origin", origin)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	for _, ck := range c.jar {
		r.AddCookie(&http.Cookie{Name: ck.Name, Value: ck.Value})
	}
	w := httptest.NewRecorder()
	c.app.h.ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		if ck.MaxAge < 0 || (!ck.Expires.IsZero() && ck.Expires.Before(time.Now())) {
			delete(c.jar, ck.Name)
		} else {
			c.jar[ck.Name] = ck
		}
	}
	return w
}

func (c *client) get(path string, headers ...string) *httptest.ResponseRecorder {
	return c.do("GET", path, nil, headers...)
}

func (c *client) post(path string, body url.Values, headers ...string) *httptest.ResponseRecorder {
	if body == nil {
		body = url.Values{}
	}
	return c.do("POST", path, body, headers...)
}

// T is the response's text with entities decoded ("Sarah's", not
// "Sarah&#39;s"), as the Python tests' T().
func T(w *httptest.ResponseRecorder) string { return html.UnescapeString(w.Body.String()) }

// onboard names the person and, given a drink form, saves their usual.
func (c *client) onboard(name string, drink ...string) {
	c.app.t.Helper()
	c.get("/")
	if w := c.post("/me/name", form("display_name", name)); w.Code != 200 {
		c.app.t.Fatalf("naming %s: %d %.300s", name, w.Code, w.Body.String())
	}
	if len(drink) > 0 {
		if w := c.post("/me/drink", form(drink...)); w.Code != 200 {
			c.app.t.Fatalf("saving %s's drink: %d %.300s", name, w.Code, w.Body.String())
		}
	}
}

// userID is the id of the person with the name, or "".
func (a *testApp) userID(name string) string {
	a.t.Helper()
	var id string
	err := a.st.DB().QueryRow(`SELECT id FROM user WHERE display_name = ? LIMIT 1`, name).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		a.t.Fatal(err)
	}
	return id
}

func (a *testApp) exec(query string, args ...any) {
	a.t.Helper()
	if _, err := a.st.DB().Exec(query, args...); err != nil {
		a.t.Fatal(err)
	}
}

func (a *testApp) count(query string, args ...any) int {
	a.t.Helper()
	var n int
	if err := a.st.DB().QueryRow(query, args...).Scan(&n); err != nil {
		a.t.Fatal(err)
	}
	return n
}

// between is the text after the first from and before the next to, or ""
// when from is missing.
func between(t *testing.T, s, from, to string) string {
	t.Helper()
	_, after, ok := strings.Cut(s, from)
	if !ok {
		t.Fatalf("no %q in %.2000s", from, s)
	}
	before, _, _ := strings.Cut(after, to)
	return before
}

func after(t *testing.T, s, from string) string {
	t.Helper()
	_, rest, ok := strings.Cut(s, from)
	if !ok {
		t.Fatalf("no %q in %.2000s", from, s)
	}
	return rest
}

func wantIn(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %.3000s", want, body)
		}
	}
}

func wantNotIn(t *testing.T, body string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(body, u) {
			t.Errorf("unexpected %q", u)
		}
	}
}

func wantStatus(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("status %d, want %d: %.500s", w.Code, code, w.Body.String())
	}
}

// ---- test_name_flow.py ------------------------------------------------------

func TestFirstVisitShowsOnboarding(t *testing.T) {
	c := newApp(t).client()
	w := c.get("/")
	wantStatus(t, w, 200)
	wantIn(t, T(w), "Welcome to caffeine@RCH")
}

func TestSetNameThenDashboardShowsGreeting(t *testing.T) {
	c := newApp(t).client()
	c.get("/")
	w := c.post("/me/name", form("display_name", "Sam"))
	wantStatus(t, w, 200)
	wantIn(t, T(w), "Hi, Sam")
	w = c.get("/")
	wantStatus(t, w, 200)
	wantNotIn(t, T(w), "Welcome to caffeine@RCH")
	wantIn(t, T(w), "Hi, Sam")
}

func TestBlankNameRejected(t *testing.T) {
	c := newApp(t).client()
	c.get("/")
	w := c.post("/me/name", form("display_name", "   "))
	wantStatus(t, w, 422)
	wantIn(t, T(w), "Name must be")
}

func TestLogoutReturnsToOnboarding(t *testing.T) {
	c := newApp(t).client()
	c.onboard("Sam", "base_id", "latte", "size", "regular", "milk", "oat")
	w := c.post("/logout", nil)
	wantStatus(t, w, 200)
	wantIn(t, T(w), "Welcome to caffeine@RCH")
	// The cookie is cleared, so a fresh GET / starts a new, unnamed session...
	w = c.get("/")
	wantIn(t, T(w), "Welcome to caffeine@RCH")
	wantNotIn(t, T(w), "Hi, Sam")
	// ...but Sam's row survives, so Sam can still be claimed from the list.
	wantIn(t, T(w), "Sam")
}

func TestDuplicateNameRejectedCaseInsensitive(t *testing.T) {
	a := newApp(t)
	alice, wannabe := a.client(), a.client()
	alice.onboard("Alice")
	wannabe.get("/")
	w := wannabe.post("/me/name", form("display_name", "ALICE"))
	wantStatus(t, w, 409)
	// The list opens on Alice's card, to choose her or type another name.
	// Python put the card in x-data as "confirming: {...}"; the Go template
	// carries it as JSON in data-confirm, and app.js builds the dialog's
	// "I am Alice" title and "is already on the list." from it.
	confirm := between(t, T(w), `data-confirm="`, `"`+"\n")
	wantIn(t, confirm, `"display_name":"Alice"`)
	wantIn(t, T(w), `x-text="confirmTitle"`, `x-text="claimLabel"`)
}

func TestChoosingANameOnTheListShowsThePersonFirst(t *testing.T) {
	a := newApp(t)
	alice, visitor := a.client(), a.client()
	alice.onboard("Alice")
	page := visitor.get("/").Body.String()
	// Python's inline Alpine expressions are methods of the onboard
	// component in the Go port: choose(u), claim and claimLabel ("Continue
	// as" + the name) in app.js, with no one confirming to start with.
	wantIn(t, page, `x-on:click="choose(u)">That&apos;s me</button>`,
		`data-confirm="null"`, `x-on:click="claim" x-text="claimLabel"`)
}

func TestClaimExistingUserRebindsCookie(t *testing.T) {
	a := newApp(t)
	alice, visitor := a.client(), a.client()
	alice.onboard("Alice", "base_id", "flat_white", "size", "large", "milk", "oat")
	visitor.get("/")
	w := visitor.post("/onboard/claim/"+a.userID("Alice"), nil)
	wantStatus(t, w, 200)
	wantIn(t, T(w), "Hi, Alice", "large oat flat white")
	wantIn(t, T(visitor.get("/")), "Hi, Alice")
}

func TestClaimNonexistentUserReturns404(t *testing.T) {
	c := newApp(t).client()
	c.get("/")
	wantStatus(t, c.post("/onboard/claim/nonexistent-id", nil), 404)
}

func TestClaimUnnamedUserReturns404(t *testing.T) {
	a := newApp(t)
	visitor := a.client()
	visitor.get("/")
	// A legacy unnamed row (new code never writes these).
	a.exec(`INSERT INTO user (id, display_name, created_at, one_off) VALUES ('ghost-row', NULL, ?, 0)`, store.Now())
	wantStatus(t, visitor.post("/onboard/claim/ghost-row", nil), 404)
}

func TestClaimOneOffGuestReturns404(t *testing.T) {
	a := newApp(t)
	bob, visitor := a.client(), a.client()
	bob.onboard("Bob")
	bob.post("/people", form("display_name", "Guest", "base_id", "latte", "one_off", "1"))
	visitor.get("/")
	wantStatus(t, visitor.post("/onboard/claim/"+a.userID("Guest"), nil), 404)
}

func TestUnnamedVisitorsLeaveNoRows(t *testing.T) {
	a := newApp(t)
	c := a.client()
	c.get("/")
	c.get("/")
	if n := a.count(`SELECT count(*) FROM user`); n != 0 {
		t.Fatalf("%d user rows before naming", n)
	}
	c.post("/me/name", form("display_name", "Sam"))
	if n := a.count(`SELECT count(*) FROM user`); n != 1 || a.userID("Sam") == "" {
		t.Fatalf("%d user rows after naming", n)
	}
}

func TestInitDBPurgesLegacyUnnamedRows(t *testing.T) {
	a := newApp(t)
	c := a.client()
	c.onboard("Sam")
	a.exec(`INSERT INTO user (id, display_name, created_at, one_off) VALUES ('legacy-ghost', NULL, ?, 0)`, store.Now())
	a.exec(`INSERT INTO saveddrink (user_id, base_id, temp, strength, sweetener, own_cup, updated_at)
		VALUES ('legacy-ghost', 'latte', 'hot', 'regular', 'none', 0, ?)`, store.Now())
	// Opening the database again runs the start-up tidy, as init_db did.
	again, err := store.Open(context.Background(), a.st.Path())
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
	if n := a.count(`SELECT count(*) FROM user`); n != 1 || a.userID("Sam") == "" {
		t.Fatalf("%d user rows", n)
	}
	if n := a.count(`SELECT count(*) FROM saveddrink WHERE user_id = 'legacy-ghost'`); n != 0 {
		t.Fatal("the ghost's drink survived")
	}
}

func TestTheDeleteDialogShowsThePersonAndTheirOpenOrders(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte")
	bob.onboard("Bob")
	none := T(alice.get("/me/delete"))
	wantIn(t, none, "Delete Alice?", "latte")
	wantNotIn(t, none, "open order")
	bob.post("/order/add/"+a.userID("Alice"), nil)
	one := T(alice.get("/me/delete"))
	wantIn(t, one, "Removed from one open order", `hx-post="/me/delete"`)
}

// ---- test_people_flow.py ----------------------------------------------------

func TestCreatePersonAddsThemToOrderAndRoster(t *testing.T) {
	a := newApp(t)
	bob, carol := a.client(), a.client()
	bob.onboard("Bob")
	w := bob.post("/people", form("display_name", "Priya", "base_id", "latte", "size", "small", "milk", "oat"))
	wantStatus(t, w, 200)
	// The response is the reset slot; the order section refreshes itself on
	// the order-refresh event.
	if got := w.Header().Get("HX-Trigger"); got != "order-refresh" {
		t.Fatalf("HX-Trigger %q", got)
	}
	// Priya joins Bob's order at once, with her saved drink (small is the
	// default size, so it is not spelled out).
	wantIn(t, T(bob.get("/order")), "Priya", "oat latte")
	// Carol sees her on the roster.
	carol.onboard("Carol")
	wantIn(t, T(carol.get("/")), "Priya", "oat latte")
}

func TestCreatePersonDuplicateNameRejected(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice")
	bob.onboard("Bob")
	w := bob.post("/people", form("display_name", "ALICE", "base_id", "latte"))
	wantStatus(t, w, 409)
	wantIn(t, T(w), "already on the list")
}

func TestCreatePersonBlankNameRejected(t *testing.T) {
	bob := newApp(t).client()
	bob.onboard("Bob")
	w := bob.post("/people", form("display_name", "   ", "base_id", "latte"))
	wantStatus(t, w, 422)
	wantIn(t, T(w), "Please enter their name.")
}

func TestCreatePersonHonoursDrinkRules(t *testing.T) {
	bob := newApp(t).client()
	bob.onboard("Bob")
	w := bob.post("/people", form("display_name", "Dee", "base_id", "espresso", "size", "large", "milk", "oat"))
	wantStatus(t, w, 200)
	page := T(bob.get("/order"))
	wantIn(t, page, "Dee", "espresso")
	rest := after(t, page, "espresso")
	if len(rest) > 40 {
		rest = rest[:40]
	}
	wantNotIn(t, rest, "oat")
}

// ---- test_manage_flow.py ----------------------------------------------------

func TestRenameUpdatesHeaderAndOrderRow(t *testing.T) {
	c := newApp(t).client()
	c.onboard("Sam", "base_id", "latte", "size", "regular", "milk", "oat")
	w := c.post("/me/rename", form("display_name", "Samantha"))
	wantStatus(t, w, 200)
	wantIn(t, T(w), "Hi, Samantha")
	if got := w.Header().Get("HX-Trigger"); got != "order-refresh" {
		t.Fatalf("HX-Trigger %q", got)
	}
	wantIn(t, T(c.get("/order")), "Samantha")
	page := T(c.get("/"))
	wantIn(t, page, "Hi, Samantha")
	wantNotIn(t, page, "Hi, Sam<")
}

func TestRenameToTakenNameRejected(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice")
	bob.onboard("Bob")
	w := bob.post("/me/rename", form("display_name", "ALICE"))
	wantStatus(t, w, 409)
	wantIn(t, T(w), "already taken")
	wantIn(t, T(bob.get("/")), "Hi, Bob")
}

func TestRenameToOwnNameDifferentCaseAllowed(t *testing.T) {
	c := newApp(t).client()
	c.onboard("sam")
	w := c.post("/me/rename", form("display_name", "Sam"))
	wantStatus(t, w, 200)
	wantIn(t, T(w), "Hi, Sam")
}

func TestRenameBlankRejected(t *testing.T) {
	c := newApp(t).client()
	c.onboard("Sam")
	w := c.post("/me/rename", form("display_name", "   "))
	wantStatus(t, w, 422)
	wantIn(t, T(w), "Name must be")
}

func TestDeleteRemovesUserDrinkAndReturnsToOnboarding(t *testing.T) {
	a := newApp(t)
	c := a.client()
	c.onboard("Sam", "base_id", "latte", "size", "regular", "milk", "oat")
	w := c.post("/me/delete", nil)
	wantStatus(t, w, 200)
	wantIn(t, T(w), "Welcome to")
	if a.userID("Sam") != "" {
		t.Fatal("Sam is still there")
	}
	// A fresh visit: Sam can no longer be claimed.
	wantNotIn(t, T(c.get("/")), "Sam")
}

func TestDeleteRemovesUserFromOtherOpenOrders(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	bob.onboard("Bob", "base_id", "espresso")
	bob.post("/order/add/"+a.userID("Alice"), nil)
	alice.post("/me/delete", nil)
	wantNotIn(t, T(bob.get("/")), "Alice", "oat latte")
}

func TestDeleteKeepsPeopleTheyCreated(t *testing.T) {
	a := newApp(t)
	bob := a.client()
	bob.onboard("Bob", "base_id", "espresso")
	bob.post("/people", form("display_name", "Priya", "base_id", "latte", "size", "small", "milk", "oat"))
	bob.post("/me/delete", nil)
	if a.userID("Bob") != "" {
		t.Fatal("Bob is still there")
	}
	// Priya stays on the roster, detached from her creator.
	if a.userID("Priya") == "" {
		t.Fatal("Priya went with Bob")
	}
}

func TestDeleteCleansUpOwnOneOffs(t *testing.T) {
	a := newApp(t)
	bob := a.client()
	bob.onboard("Bob", "base_id", "espresso")
	bob.post("/people", form("display_name", "Guest", "base_id", "latte", "one_off", "1"))
	bob.post("/me/delete", nil)
	if a.userID("Guest") != "" {
		t.Fatal("the guest survived")
	}
}

func TestClearOrderEmptiesOrderAndRestoresRoster(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "flat_white", "size", "large", "milk", "oat")
	bob.onboard("Bob", "base_id", "espresso")
	aliceID := a.userID("Alice")
	bob.post("/order/add/"+aliceID, nil)
	w := bob.post("/order/clear", nil)
	wantStatus(t, w, 200)
	// Alice is back on the roster with an Add button; the order shows just Bob.
	wantIn(t, T(w), `hx-post="/order/add/`, "large oat flat white")
	wantNotIn(t, T(w), `hx-post="/order/remove/`+aliceID+`"`)
}

func TestClearOrderDeletesOneOffGuests(t *testing.T) {
	a := newApp(t)
	bob := a.client()
	bob.onboard("Bob", "base_id", "espresso")
	bob.post("/people", form("display_name", "Guest", "base_id", "latte", "one_off", "1"))
	if a.userID("Guest") == "" {
		t.Fatal("no guest")
	}
	bob.post("/order/clear", nil)
	if a.userID("Guest") != "" {
		t.Fatal("the guest survived the clear")
	}
}

func TestOrderExpiresAfter12Hours(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	bob.onboard("Bob", "base_id", "espresso")
	aliceID := a.userID("Alice")
	bob.post("/order/add/"+aliceID, nil)
	// Python backdated the line by 13 hours; here the clock moves on.
	a.clock.advance(13 * time.Hour)
	w := bob.get("/")
	wantStatus(t, w, 200)
	// The order is cleared: Alice is offered from the roster again.
	wantIn(t, T(w), `hx-post="/order/add/`)
	wantNotIn(t, T(w), `hx-post="/order/remove/`+aliceID+`"`)
	if n := a.count(`SELECT count(*) FROM orderitem`); n != 0 {
		t.Fatalf("%d lines left", n)
	}
}

func TestFreshOrderSurvivesARender(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	bob.onboard("Bob", "base_id", "espresso")
	bob.post("/order/add/"+a.userID("Alice"), nil)
	wantIn(t, T(bob.get("/")), `hx-post="/order/remove/`)
}

// ---- test_oneoff_and_edit.py ------------------------------------------------

func TestOneOffIsInOrderButNotRosterOrOnboarding(t *testing.T) {
	a := newApp(t)
	bob, carol := a.client(), a.client()
	bob.onboard("Bob")
	w := bob.post("/people", form("display_name", "Guest", "base_id", "latte", "size", "small", "milk", "oat",
		"one_off", "1"))
	wantStatus(t, w, 200)
	if got := w.Header().Get("HX-Trigger"); got != "order-refresh" {
		t.Fatalf("HX-Trigger %q", got)
	}
	wantIn(t, T(bob.get("/order")), "Guest", "oat latte", "one-off")
	// Carol sees the guest neither in onboarding nor on her roster.
	carol.get("/")
	wantNotIn(t, T(carol.get("/")), "Guest")
}

func TestOneOffAllowsDuplicateNames(t *testing.T) {
	bob := newApp(t).client()
	bob.onboard("Bob")
	w1 := bob.post("/people", form("display_name", "Guest", "base_id", "espresso", "one_off", "1"))
	w2 := bob.post("/people", form("display_name", "Guest", "base_id", "long_black", "one_off", "1"))
	wantStatus(t, w1, 200)
	wantStatus(t, w2, 200)
	// Two separate guests, both named Guest, in the order.
	if n := strings.Count(T(bob.get("/")), "Guest"); n != 2 {
		t.Fatalf("Guest appears %d times", n)
	}
}

func TestOneOffNameCanMatchExistingRosterMember(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice")
	bob.onboard("Bob")
	wantStatus(t, bob.post("/people", form("display_name", "Alice", "base_id", "espresso", "one_off", "1")), 200)
}

func TestRemovingOneOffDeletesIt(t *testing.T) {
	a := newApp(t)
	bob := a.client()
	bob.onboard("Bob")
	bob.post("/people", form("display_name", "Guest", "base_id", "espresso", "one_off", "1"))
	guestID := a.userID("Guest")
	w := bob.post("/order/remove/"+guestID, nil)
	wantStatus(t, w, 200)
	wantNotIn(t, T(w), "Guest")
	if n := a.count(`SELECT count(*) FROM user WHERE id = ?`, guestID); n != 0 {
		t.Fatal("the guest's row survived")
	}
}

func TestCreatorCanEditRosterPersonWithinWindow(t *testing.T) {
	a := newApp(t)
	bob := a.client()
	bob.onboard("Bob")
	bob.post("/people", form("display_name", "Priya", "base_id", "latte", "size", "small", "milk", "oat"))
	priyaID := a.userID("Priya")
	wantIn(t, T(bob.get("/")), "/people/"+priyaID+"/edit")
	w := bob.post("/people/"+priyaID+"/drink", form("base_id", "flat_white", "size", "large", "milk", "oat"))
	wantStatus(t, w, 200)
	wantIn(t, T(w), "large oat flat white")
	wantNotIn(t, T(w), "oat latte")
}

func TestCreatorCannotEditRosterPersonAfterWindow(t *testing.T) {
	a := newApp(t)
	bob := a.client()
	bob.onboard("Bob")
	bob.post("/people", form("display_name", "Priya", "base_id", "latte", "size", "small", "milk", "oat"))
	priyaID := a.userID("Priya")
	// Older than the two-hour window: Python backdated Priya's row.
	a.clock.advance(3 * time.Hour)
	wantNotIn(t, T(bob.get("/")), "/people/"+priyaID+"/edit")
	w := bob.post("/people/"+priyaID+"/drink", form("base_id", "flat_white", "size", "large", "milk", "oat"))
	wantStatus(t, w, 403)
	wantIn(t, T(bob.get("/")), "oat latte")
}

func TestOneOffStaysEditableRegardlessOfAge(t *testing.T) {
	a := newApp(t)
	bob := a.client()
	bob.onboard("Bob")
	bob.post("/people", form("display_name", "Guest", "base_id", "latte", "size", "small", "milk", "oat",
		"one_off", "1"))
	guestID := a.userID("Guest")
	// Well past the window, though short of the 12 hours that would expire
	// the order.
	a.clock.advance(5 * time.Hour)
	w := bob.post("/people/"+guestID+"/drink", form("base_id", "espresso", "notes", "double shot"))
	wantStatus(t, w, 200)
	wantIn(t, T(w), "espresso (double shot)")
}

func TestNonCreatorCannotEdit(t *testing.T) {
	a := newApp(t)
	bob, carol := a.client(), a.client()
	bob.onboard("Bob")
	carol.onboard("Carol")
	bob.post("/people", form("display_name", "Priya", "base_id", "latte", "size", "small", "milk", "oat"))
	priyaID := a.userID("Priya")
	wantNotIn(t, T(carol.get("/")), "/people/"+priyaID+"/edit")
	w := carol.post("/people/"+priyaID+"/drink", form("base_id", "flat_white", "size", "large", "milk", "oat"))
	wantStatus(t, w, 403)
}

// ---- test_other_drink.py (the routes) ---------------------------------------

func TestSaveUsualOtherAndSeeItOnTheCard(t *testing.T) {
	c := newApp(t).client()
	c.onboard("Alice")
	w := c.post("/me/drink", form("base_id", "other", "drink_name", "Peppermint tea"))
	wantStatus(t, w, 200)
	wantIn(t, T(w), "Peppermint tea")
	wantIn(t, T(c.get("/")), "Peppermint tea")
}

// initialBase is the base drink the drink form starts on. Python put it in
// x-data as baseId: "other"; the Go form carries it as JSON in data-initial.
func initialBase(t *testing.T, body string) string {
	t.Helper()
	return between(t, between(t, body, `data-initial="`, `"`+"\n"), `"baseId":"`, `"`)
}

func TestBlankNameOnYourUsualKeepsSomethingElseChosen(t *testing.T) {
	c := newApp(t).client()
	c.onboard("Alice", "base_id", "latte")
	w := c.post("/me/drink", form("base_id", "other", "drink_name", ""))
	wantStatus(t, w, 422)
	wantIn(t, T(w), "Enter the name of the drink.")
	if got := initialBase(t, T(w)); got != "other" {
		t.Fatalf("the form starts on %q", got)
	}
}

func TestBlankNameWhenAddingSomeone(t *testing.T) {
	c := newApp(t).client()
	c.onboard("Bob")
	w := c.post("/people", form("display_name", "Priya", "base_id", "other", "drink_name", " "))
	wantStatus(t, w, 422)
	wantIn(t, T(w), "Enter the name of the drink.")
	if got := initialBase(t, T(w)); got != "other" {
		t.Fatalf("the form starts on %q", got)
	}
}

func TestSameNameInAnyCaseIsOneTillLine(t *testing.T) {
	c := newApp(t).client()
	c.onboard("Bob", "base_id", "latte")
	for _, p := range [][2]string{{"Priya", "Coke Zero"}, {"Tom", "coke zero"}, {"Dana", "Lemonade"}} {
		wantStatus(t, c.post("/people", form("display_name", p[0], "base_id", "other", "drink_name", p[1])), 200)
	}
	wantIn(t, T(c.get("/order")), "2x Coke Zero", "1x Lemonade")
}

// ---- test_drinks.py (the routes) --------------------------------------------

func TestInitialDashboardOffersToSetDrink(t *testing.T) {
	c := newApp(t).client()
	c.onboard("Sam")
	wantIn(t, T(c.get("/")), "Set up your drink", "Your usual drink")
}

func TestSaveDrinkThenCardShowsTillLine(t *testing.T) {
	c := newApp(t).client()
	c.onboard("Sam")
	w := c.post("/me/drink", form("base_id", "flat_white", "size", "large", "milk", "oat", "strength", "regular",
		"sweetener", "none", "temp", "hot", "notes", ""))
	wantStatus(t, w, 200)
	wantIn(t, T(w), "large oat flat white", "Edit drink")
}

func TestGetEditFormAfterSavedDrinkShowsForm(t *testing.T) {
	c := newApp(t).client()
	c.onboard("Sam", "base_id", "latte", "size", "regular", "milk", "full_cream")
	w := c.get("/me/drink/edit")
	wantStatus(t, w, 200)
	wantIn(t, T(w), "Base drink", `name="base_id"`)
}

func TestCancelReturnsCardWithoutPersistingFormValues(t *testing.T) {
	c := newApp(t).client()
	c.onboard("Sam", "base_id", "espresso", "notes", "double shot")
	w := c.get("/me/drink")
	wantStatus(t, w, 200)
	wantIn(t, T(w), "espresso (double shot)")
}

func TestDrinkHistoryRecordsEachChangeAndWhoMadeIt(t *testing.T) {
	a := newApp(t)
	me, other := a.client(), a.client()
	me.onboard("Me")
	me.post("/me/drink", form("base_id", "latte", "size", "small", "milk", "full_cream"))
	me.post("/me/drink", form("base_id", "latte", "size", "small", "milk", "full_cream"))
	me.post("/me/drink", form("base_id", "latte", "size", "small", "milk", "oat"))
	other.onboard("Other")
	other.post("/people", form("display_name", "Newbie", "base_id", "piccolo", "milk", "soy"))
	other.post("/people", form("display_name", "Visitor", "base_id", "mocha", "one_off", "1"))
	history := func(userID string) []string {
		rows, err := a.st.DB().Query(`SELECT base_id, coalesce(milk, '-'), coalesce(changed_by, '-')
			FROM drinkchange WHERE user_id = ? ORDER BY id`, userID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var b, m, by string
			if err := rows.Scan(&b, &m, &by); err != nil {
				t.Fatal(err)
			}
			out = append(out, b+" "+m+" "+by)
		}
		return out
	}
	if got := strings.Join(history(a.userID("Me")), "; "); got != "latte full_cream -; latte oat -" {
		t.Errorf("Me: %s", got)
	}
	if got := strings.Join(history(a.userID("Newbie")), "; "); got != "piccolo soy "+a.userID("Other") {
		t.Errorf("Newbie: %s", got)
	}
	if got := history(a.userID("Visitor")); len(got) != 0 {
		t.Errorf("Visitor: %v", got)
	}
}
