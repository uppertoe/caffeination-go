package web

// The buyer's order, advance orders and the owner's side of sharing, ported
// from the Python app's tests/test_order_flow.py, test_advance_orders.py,
// test_sharing.py and the buyer's side of test_joining.py. A colleague
// joining by code is simulated with the joining package directly, since the
// join pages are not part of this port yet.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uppertoe/caffeination-go/internal/joining"
	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/sharing"
	"github.com/uppertoe/caffeination-go/internal/store"
)

// ---- helpers ----------------------------------------------------------------

// tomorrow4pm is 4:00 pm tomorrow, Melbourne time, as a datetime-local value.
func (a *testApp) tomorrow4pm() string {
	return sharing.LocalInputValue(a.clock.now().Add(24*time.Hour), melbourne)[:11] + "16:00"
}

// plan plans an advance order, as Python's _plan: the defaults, overridden
// by kv.
func (c *client) plan(kv ...string) int64 {
	c.app.t.Helper()
	f := form("when", "chosen", "closes_at", c.app.tomorrow4pm(), "name", "Tuesday education meeting",
		"max_drinks", "12")
	for i := 0; i+1 < len(kv); i += 2 {
		f.Set(kv[i], kv[i+1])
	}
	w := c.post("/orders", f)
	if w.Code != 204 {
		c.app.t.Fatalf("planning: %d %.500s", w.Code, w.Body.String())
	}
	loc := w.Header().Get("HX-Redirect")
	id, err := strconv.ParseInt(loc[strings.LastIndex(loc, "/")+1:], 10, 64)
	if err != nil {
		c.app.t.Fatalf("HX-Redirect %q", loc)
	}
	return id
}

func (a *testApp) order(id int64) *store.Order {
	a.t.Helper()
	o, err := store.GetOrder(context.Background(), a.st.DB(), id)
	if err != nil {
		a.t.Fatal(err)
	}
	return o
}

// everyday is the person's live everyday order, or nil.
func (a *testApp) everyday(name string) *store.Order {
	a.t.Helper()
	o, err := store.LiveOrder(context.Background(), a.st.DB(), a.userID(name), nil)
	if err != nil {
		a.t.Fatal(err)
	}
	return o
}

var codeText = regexp.MustCompile(`class="share-code-text"[^>]*>([A-Z]{3} [A-Z]{3})<`)

// codeIn is the code the sharing panel shows, "BKT WQR".
func codeIn(t *testing.T, body string) string {
	t.Helper()
	m := codeText.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no code in %.2000s", body)
	}
	return m[1]
}

// share shares the everyday order at once, returning its code.
func (c *client) share(kv ...string) string {
	c.app.t.Helper()
	f := form("when", "soon")
	for i := 0; i+1 < len(kv); i += 2 {
		f.Set(kv[i], kv[i+1])
	}
	w := c.post("/order/share", f)
	wantStatus(c.app.t, w, 200)
	return strings.ReplaceAll(codeIn(c.app.t, T(w)), " ", "")
}

// guest is a colleague joining the order by code as a guest, from the device
// key, as POST /j/<code>/guest did in the Python tests.
func (a *testApp) guest(o *store.Order, key, name string, location *string, drink ...string) store.User {
	a.t.Helper()
	f := menu.FormFromValues(form(drink...))
	choice, ok := menu.Normalize(f["base_id"], f)
	if !ok {
		a.t.Fatalf("no drink in %v", drink)
	}
	u, err := joining.JoinAsGuest(context.Background(), a.st.DB(), o, key, name, choice, location, a.clock.now())
	if err != nil {
		a.t.Fatalf("%s joining: %v", name, err)
	}
	return u
}

// joinUsual is a named colleague joining with their usual drink.
func (a *testApp) joinUsual(o *store.Order, name string) {
	a.t.Helper()
	u, found, err := store.GetUser(context.Background(), a.st.DB(), a.userID(name))
	if err != nil || !found {
		a.t.Fatalf("%s: %v", name, err)
	}
	if err := joining.JoinAsSelf(context.Background(), a.st.DB(), o, u, nil, nil, false, a.clock.now()); err != nil {
		a.t.Fatalf("%s joining: %v", name, err)
	}
}

func headerIs(t *testing.T, w *httptest.ResponseRecorder, name, want string) {
	t.Helper()
	if got := w.Header().Get(name); got != want {
		t.Fatalf("%s %q, want %q", name, got, want)
	}
}

// ---- test_order_flow.py -----------------------------------------------------

func TestRosterListsOtherUserWhoHasSavedDrink(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	bob.onboard("Bob")
	wantIn(t, T(bob.get("/")), "Alice", "oat latte")
}

func TestRosterExcludesUsersWithoutSavedDrinks(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice")
	bob.onboard("Bob")
	page := T(bob.get("/"))
	// Alice's name is still taken, so the add form knows of her, but she is
	// not on the roster.
	wantNotIn(t, page, `id="roster-`+a.userID("Alice")+`"`, "<strong>Alice</strong>")
}

func TestAddThenRemoveTargetFromOrder(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "flat_white", "size", "large", "milk", "oat")
	bob.onboard("Bob", "base_id", "espresso")
	aliceID := a.userID("Alice")
	w := bob.post("/order/add/"+aliceID, nil)
	wantStatus(t, w, 200)
	wantIn(t, T(w), "espresso", "large oat flat white")
	w = bob.post("/order/remove/"+aliceID, nil)
	wantStatus(t, w, 200)
	wantIn(t, T(w), `hx-post="/order/add/`)
}

func TestSavingOwnDrinkTriggersOrderSectionRefresh(t *testing.T) {
	alice := newApp(t).client()
	alice.onboard("Alice")
	w := alice.post("/me/drink", form("base_id", "latte", "size", "regular", "milk", "oat"))
	wantStatus(t, w, 200)
	headerIs(t, w, "HX-Trigger", "order-refresh")
	wantIn(t, T(alice.get("/order")), "Alice", "oat latte")
}

func TestOwnerCantAddSelfToOrderViaAddEndpoint(t *testing.T) {
	a := newApp(t)
	alice := a.client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	w := alice.post("/order/add/"+a.userID("Alice"), nil)
	wantStatus(t, w, 200)
	// Alice appears once, as the owner's row; adding herself changes nothing.
	if n := strings.Count(T(w), "Alice"); n != 1 {
		t.Fatalf("Alice appears %d times", n)
	}
}

func TestOwnerCanRemoveSelfThenAddBack(t *testing.T) {
	a := newApp(t)
	alice := a.client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	aliceID := a.userID("Alice")
	w := alice.post("/order/remove/"+aliceID, nil)
	wantStatus(t, w, 200)
	wantNotIn(t, T(w), "1x regular oat latte")
	wantIn(t, T(w), "Your order is empty.", `hx-post="/order/add/`+aliceID+`"`)
	w = alice.post("/order/add/"+aliceID, nil)
	wantStatus(t, w, 200)
	wantIn(t, T(w), "1x regular oat latte")
	wantNotIn(t, T(w), `hx-post="/order/add/`+aliceID+`"`)
}

func TestSelfRemovalSurvivesRerenderAndOnlyAffectsOwnOrder(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	bob.onboard("Bob", "base_id", "espresso")
	aliceID := a.userID("Alice")
	alice.post("/order/remove/"+aliceID, nil)
	wantNotIn(t, T(alice.get("/")), "1x regular oat latte")
	// Bob can still add Alice to his own order.
	wantIn(t, T(bob.post("/order/add/"+aliceID, nil)), "regular oat latte")
}

func TestClearOrderResetsSelfRemoval(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	bob.onboard("Bob", "base_id", "espresso")
	aliceID, bobID := a.userID("Alice"), a.userID("Bob")
	alice.post("/order/remove/"+aliceID, nil)
	alice.post("/order/add/"+bobID, nil)
	w := alice.post("/order/clear", nil)
	// The cleared order is back to the default: Alice in it, Bob not (his
	// espresso is a roster line again, not a till line).
	wantIn(t, T(w), "1x regular oat latte")
	wantNotIn(t, T(w), "1x espresso", `hx-post="/order/remove/`+bobID+`"`)
}

func TestInactiveUsersCollapseBehindExpander(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	bob.onboard("Bob", "base_id", "espresso")
	aliceID := a.userID("Alice")
	a.exec(`UPDATE user SET last_active_at = ? WHERE id = ?`, store.At(a.clock.now().Add(-120*24*time.Hour)), aliceID)
	page := T(bob.get("/"))
	// Alice is offered, as a collapsed inactive entry. Python's count sat in
	// x-text="inactive.length"; the Go template names the component's
	// inactiveCount instead.
	wantIn(t, page, "roster-expand", `x-text="inactiveCount">1</span> inactive`,
		`hx-post="/order/add/`+aliceID+`"`, "inactive-row")
}

func TestActiveUsersHaveNoExpander(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	bob.onboard("Bob", "base_id", "espresso")
	wantNotIn(t, T(bob.get("/")), "roster-expand", "inactive-row")
}

func TestBeingAddedToAnOrderReactivatesAUser(t *testing.T) {
	a := newApp(t)
	alice, bob, carol := a.client(), a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	bob.onboard("Bob", "base_id", "espresso")
	carol.onboard("Carol", "base_id", "flat_white", "size", "regular", "milk", "oat")
	aliceID := a.userID("Alice")
	a.exec(`UPDATE user SET last_active_at = ? WHERE id = ?`, store.At(a.clock.now().Add(-120*24*time.Hour)), aliceID)
	// Bob picks Alice for his run: a sign of life.
	bob.post("/order/add/"+aliceID, nil)
	page := T(carol.get("/"))
	wantNotIn(t, page, "roster-expand", "inactive-row")
	wantIn(t, page, `hx-post="/order/add/`+aliceID+`"`)
}

func TestVisitingRefreshesOwnActivity(t *testing.T) {
	a := newApp(t)
	alice := a.client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	aliceID := a.userID("Alice")
	a.exec(`UPDATE user SET last_active_at = ? WHERE id = ?`, store.At(a.clock.now().Add(-120*24*time.Hour)), aliceID)
	alice.get("/")
	u, _, err := store.GetUser(context.Background(), a.st.DB(), aliceID)
	if err != nil {
		t.Fatal(err)
	}
	if age := a.clock.now().Sub(u.LastActiveAt.Time); age >= 5*time.Minute {
		t.Fatalf("last active %v ago", age)
	}
}

func TestAddingUnknownTargetIsNoop(t *testing.T) {
	alice := newApp(t).client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	w := alice.post("/order/add/nonexistent", nil)
	wantStatus(t, w, 200)
	if n := strings.Count(T(w), "Alice"); n != 1 {
		t.Fatalf("Alice appears %d times", n)
	}
}

func TestAddingSomeoneElsesOneOffIsNoop(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte", "size", "regular", "milk", "oat")
	bob.onboard("Bob", "base_id", "espresso")
	alice.post("/people", form("display_name", "Guest", "base_id", "latte", "one_off", "1"))
	guestID := a.userID("Guest")
	w := bob.post("/order/add/"+guestID, nil)
	wantStatus(t, w, 200)
	wantNotIn(t, T(w), `hx-post="/order/remove/`+guestID+`"`, "Guest")
}

func TestAddFromRosterRowReturnsOnlyChangedArticlesOOB(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "flat_white", "size", "large", "milk", "oat")
	bob.onboard("Bob", "base_id", "espresso")
	aliceID := a.userID("Alice")
	page := T(bob.get("/"))
	wantIn(t, page, `id="roster-`+aliceID+`"`, `hx-target="closest li"`, `hx-swap="outerHTML"`)

	w := bob.post("/order/add/"+aliceID, nil, "HX-Target", "roster-"+aliceID)
	wantStatus(t, w, 200)
	body := T(w)
	// The row comes back selected, in place, with a Remove button...
	wantIn(t, body, `id="roster-`+aliceID+`"`, "is-selected",
		`hx-post="/order/remove/`+aliceID+`" hx-target="closest li"`)
	// ...with both changed articles out of band; no roster, no section.
	if n := strings.Count(body, `hx-swap-oob="true"`); n != 2 {
		t.Errorf("%d out-of-band swaps", n)
	}
	wantIn(t, body, `id="order-list"`, `id="till-summary"`, "1x large oat flat white")
	wantNotIn(t, body, `id="order-section"`, "roster-list")

	// Removing from the row deselects it the same way.
	w = bob.post("/order/remove/"+aliceID, nil, "HX-Target", "roster-"+aliceID)
	body = T(w)
	wantIn(t, body, `id="roster-`+aliceID+`"`, `hx-post="/order/add/`+aliceID+`"`)
	wantNotIn(t, body, "is-selected")
	wantNotIn(t, after(t, body, `id="till-summary"`), "large oat flat white")

	// The selected person stays on the roster rather than disappearing.
	bob.post("/order/add/"+aliceID, nil)
	page = T(bob.get("/"))
	wantIn(t, page, `id="roster-`+aliceID+`"`, "is-selected")
}

func TestAddWithoutRowTargetReturnsFullSection(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte")
	bob.onboard("Bob", "base_id", "espresso")
	body := T(bob.post("/order/add/"+a.userID("Alice"), nil))
	wantIn(t, body, `id="order-section"`, `id="roster-picker"`)
	// The right-hand column is its own element, so it comes back out of band
	// with the section; nothing else does.
	if n := strings.Count(body, "hx-swap-oob"); n != 1 {
		t.Errorf("%d out-of-band swaps", n)
	}
	wantIn(t, body, `id="order-side" class="order-side" hx-swap-oob="true"`)
}

func TestRemoveFromYourOrderSwapsOnlyWhatChanged(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "flat_white", "size", "large", "milk", "oat")
	bob.onboard("Bob", "base_id", "espresso")
	aliceID := a.userID("Alice")
	bob.post("/order/add/"+aliceID, nil)
	page := T(bob.get("/"))
	wantIn(t, page, `hx-post="/order/remove/`+aliceID+`?from=list"`, `hx-swap="none"`)

	body := T(bob.post("/order/remove/"+aliceID+"?from=list", nil))
	// The order list, the till summary and Alice's roster row, all out of
	// band; never the section, so the roster and the scroll stay put.
	if n := strings.Count(body, `hx-swap-oob="true"`); n != 3 {
		t.Errorf("%d out-of-band swaps", n)
	}
	wantNotIn(t, body, `id="order-section"`, "roster-list")
	wantIn(t, body, `id="roster-`+aliceID+`" hx-swap-oob="true"`)
	row := between(t, body, `id="roster-`+aliceID+`"`, "</li>")
	wantNotIn(t, row, "is-selected")
	wantNotIn(t, between(t, body, `id="till-summary"`, "</article>"), "large oat flat white")
}

func TestTheDashboardHasASectionBarWithTheDrinkCount(t *testing.T) {
	a := newApp(t)
	alice, bob := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte")
	bob.onboard("Bob", "base_id", "flat_white")
	bob.post("/order/add/"+a.userID("Alice"), nil)
	page := T(bob.get("/"))
	nav := between(t, page, `<nav class="dash-sections"`, "</nav>")
	for _, l := range [][2]string{{"#dash-you", "You"}, {"#order-list", "Order"}, {"#share-panel", "Shared"},
		{"#roster-picker", "Add"}} {
		wantIn(t, nav, `<a href="`+l[0]+`">`+l[1])
	}
	wantIn(t, nav, "data-drink-count>2</span>")
	wantIn(t, page, `id="dash-you"`, `data-drinks="2"`)
}

// ---- test_advance_orders.py -------------------------------------------------

func TestTheHomePageOffersToPlanAnAdvanceOrder(t *testing.T) {
	sarah := newApp(t).client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	wantIn(t, T(sarah.get("/")), "Plan an advance order")
	f := T(sarah.get("/orders/new"))
	wantIn(t, f, "Order name:", `hx-post="/orders"`)
	// An advance order always has a chosen time.
	wantNotIn(t, f, "Order name (optional):", "In 30 minutes")
}

func TestPlanningNeedsANameAndATimeInTheFuture(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	w := sarah.post("/orders", form("closes_at", a.tomorrow4pm(), "name", " "))
	wantStatus(t, w, 422)
	wantIn(t, T(w), "Please enter a name for the order.")
	w = sarah.post("/orders", form("closes_at", "2020-01-01T09:00", "name", "Audit"))
	wantStatus(t, w, 422)
	wantIn(t, T(w), "Please choose a closing time in the future.")
}

func TestAnAdvanceOrderHasItsOwnPageAndLeavesTheEverydayOrderAlone(t *testing.T) {
	a := newApp(t)
	sarah, ben := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	ben.onboard("Ben", "base_id", "latte")
	oid := sarah.plan("location", "Seminar room 2")
	id := strconv.FormatInt(oid, 10)
	page := T(sarah.get("/orders/" + id))
	wantIn(t, page, "<h1>Tuesday education meeting</h1>",
		// A separate session: its own palette, the band with the way back,
		// and headings that name the order.
		`<html lang="en" class="is-advance">`,
		"<span>Back to your order</span>", `<span class="advance-label">Advance order</span>`,
		"Closes ", "<h2>Tuesday education meeting order</h2>", "Add to the Tuesday education meeting order",
		`<nav class="dash-sections dash-sections-three"`, `class="share-code-text"`, "Change closing time",
		"Seminar room 2", `hx-post="/orders/`+id+`/add/`)
	wantNotIn(t, page, `href="#dash-you"`, "Allow 15 more minutes")
	// Adding Ben to the advance order leaves the everyday order empty.
	sarah.post("/orders/"+id+"/add/"+a.userID("Ben"), nil)
	wantIn(t, T(sarah.get("/orders/"+id)), "<strong>Ben</strong>")
	home := T(sarah.get("/"))
	before, _, _ := strings.Cut(home, `id="advance-orders"`)
	wantNotIn(t, before, "<strong>Ben</strong>")
	wantIn(t, home, "Advance orders", "Tuesday education meeting", "2 of 12 drinks") // Sarah and Ben
}

func TestSomeoneElsesAdvanceOrderIsNotReachable(t *testing.T) {
	a := newApp(t)
	sarah, ben := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	ben.onboard("Ben", "base_id", "latte")
	id := strconv.FormatInt(sarah.plan(), 10)
	w := ben.get("/orders/" + id)
	wantStatus(t, w, 303)
	headerIs(t, w, "Location", "/")
	ben.post("/orders/"+id+"/add/"+a.userID("Ben"), nil)
	ben.post("/orders/"+id+"/clear", nil)
	if o := a.order(mustInt(id)); o.Status != "open" {
		t.Fatalf("status %s", o.Status)
	}
}

func mustInt(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }

func TestAClosedAdvanceOrderRemindsTheBuyerUntilItIsPlaced(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	oid := sarah.plan()
	a.guest(a.order(oid), joining.NewJoinerID(), "Tom", nil, "base_id", "latte")
	wantNotIn(t, T(sarah.get("/")), "has not been placed yet")
	a.exec(`UPDATE grouporder SET joins_close_at = ? WHERE id = ?`, store.At(a.clock.now().Add(-5*time.Minute)), oid)
	home := T(sarah.get("/"))
	if !regexp.MustCompile(`Joins for Tuesday education meeting closed at [^.]+\. ` +
		`The order has two drinks and has not been placed yet\.`).MatchString(home) {
		t.Errorf("no reminder in %.3000s", home)
	}
	id := strconv.FormatInt(oid, 10)
	wantIn(t, home, `href="/orders/`+id+`"`, "Open the order")
	sarah.post("/orders/"+id+"/status", form("status", "ordered"))
	placed := T(sarah.get("/"))
	wantNotIn(t, placed, "has not been placed yet")
	wantIn(t, placed, "Ordered at") // the list shows where it has got to
}

func TestTheClosingTimeCanBeMovedOrClosedAtOnce(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	id := strconv.FormatInt(sarah.plan(), 10)
	later := a.tomorrow4pm()[:11] + "17:30"
	wantIn(t, T(sarah.post("/orders/"+id+"/closing", form("closes_at", later))), "5:30 pm")
	tooFar := sharing.LocalInputValue(a.clock.now().Add(9*24*time.Hour), melbourne)
	w := sarah.post("/orders/"+id+"/closing", form("closes_at", tooFar))
	wantStatus(t, w, 422)
	wantIn(t, T(w), "The closing time can be at most seven days ahead.")
	w = sarah.post("/orders/"+id+"/closing", form("closes_at", "2020-01-01T09:00"))
	wantIn(t, T(w), `aria-current="step">Locked</li>`)
}

func TestReadyOnAnAdvanceOrderCompletesItAndItsPageGoesHome(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	oid := sarah.plan()
	id := strconv.FormatInt(oid, 10)
	a.guest(a.order(oid), joining.NewJoinerID(), "Tom", nil, "base_id", "latte")
	page := T(sarah.get("/orders/" + id))
	wantIn(t, page, "Lock the order", `<form class="share-update is-off"`)
	locked := T(sarah.post("/orders/"+id+"/joins/close", nil))
	wantIn(t, locked, `hx-post="/orders/`+id+`/status"`, "Tell colleagues it is ready")
	done := T(sarah.post("/orders/"+id+"/status", form("status", "ready")))
	wantIn(t, done, "This order is complete.", "Back to the home page")
	if s := a.order(oid).Status; s != "ready" {
		t.Fatalf("status %s", s)
	}
	wantStatus(t, sarah.get("/orders/"+id), 303)
}

func TestClearingAnAdvanceOrderGoesHome(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	oid := sarah.plan()
	w := sarah.post("/orders/"+strconv.FormatInt(oid, 10)+"/clear", nil, "HX-Request", "true")
	headerIs(t, w, "HX-Redirect", "/")
	if s := a.order(oid).Status; s != "cancelled" {
		t.Fatalf("status %s", s)
	}
}

func TestAPersonMadeOnAnAdvancePageJoinsThatOrder(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	id := strconv.FormatInt(sarah.plan(), 10)
	wantIn(t, T(sarah.get("/orders/"+id)), `name="order_id" value="`+id+`"`)
	sarah.post("/people", form("display_name", "Visitor", "one_off", "1", "base_id", "latte", "order_id", id))
	wantIn(t, T(sarah.get("/orders/"+id)), "<strong>Visitor</strong>")
	wantNotIn(t, T(sarah.get("/")), "<strong>Visitor</strong>")
}

func TestEditingAPersonFromAnAdvancePageReturnsToIt(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	id := strconv.FormatInt(sarah.plan(), 10)
	sarah.post("/people", form("display_name", "Visitor", "one_off", "1", "base_id", "latte", "order_id", id))
	vid := a.userID("Visitor")
	wantIn(t, T(sarah.get("/orders/"+id)), "/people/"+vid+"/edit?order="+id)
	f := T(sarah.get("/people/" + vid + "/edit?order=" + id))
	wantIn(t, f, `hx-post="/people/`+vid+`/drink?order=`+id+`"`, `hx-get="/orders/`+id+`"`)
	saved := T(sarah.post("/people/"+vid+"/drink?order="+id, form("base_id", "long_black")))
	wantIn(t, saved, "<strong>Visitor</strong> — long black", `hx-post="/orders/`+id+`/remove/`+vid+`?from=list"`)
}

func TestTheEverydayOrderAndAnAdvanceOrderCoexistForOneBuyer(t *testing.T) {
	a := newApp(t)
	sarah, ben := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	ben.onboard("Ben", "base_id", "latte")
	first := strconv.FormatInt(sarah.plan(), 10)
	second := strconv.FormatInt(sarah.plan("name", "Friday audit lunch"), 10)
	benID := a.userID("Ben")
	sarah.post("/order/add/"+benID, nil)
	sarah.post("/orders/"+first+"/add/"+benID, nil)
	sarah.post("/orders/"+second+"/add/"+benID, nil)
	home := T(sarah.get("/"))
	if n := strings.Count(home, `class="advance-link"`); n != 2 {
		t.Errorf("%d advance links", n)
	}
	wantIn(t, home, "Friday audit lunch")
}

func TestAnAdvanceOrderNoOneJoinedCanStillBePlacedOrCleared(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	id := strconv.FormatInt(sarah.plan(), 10)
	page := T(sarah.get("/orders/" + id))
	locked := T(sarah.post("/orders/"+id+"/joins/close", nil))
	wantIn(t, page, `hx-post="/orders/`+id+`/joins/close"`)
	wantIn(t, locked, `hx-post="/orders/`+id+`/status"`) // Ready, though no one joined
	// Deleted from the × in the band, whose dialog is fetched as it opens.
	wantIn(t, page, `hx-get="/orders/`+id+`/delete"`, "Drinks allowed:")
	wantNotIn(t, page, "Clear the order")
}

func TestPlanningOpensInADialogAndSharingDoesNot(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	home := T(sarah.get("/"))
	panel := between(t, home, `id="share-panel"`, "</div>\n</div>")
	wantIn(t, panel, "Share this order", "Plan an advance order")
	wantIn(t, home, `id="share-dialog"`)
	f := T(sarah.get("/orders/new"))
	if !strings.HasPrefix(strings.TrimLeft(f, " \t\r\n"), "<dialog") {
		t.Errorf("/orders/new does not start with a dialog: %.200s", f)
	}
	wantIn(t, f, "<h2>Plan an advance order</h2>")
	wantStatus(t, sarah.get("/order/share"), 405)
	// A refused form comes back into the dialog with its error.
	w := sarah.post("/orders", form("closes_at", a.tomorrow4pm(), "name", " "))
	wantStatus(t, w, 422)
	wantIn(t, T(w), "<dialog", "Please enter a name for the order.")
	// Sharing empties the dialog and swaps the panel and the planning button
	// in out of band.
	shared := T(sarah.post("/order/share", nil))
	wantNotIn(t, shared, "new-person-dialog share-dialog")
	wantIn(t, shared, `id="share-panel"`, `class="share-code-text"`, `id="advance-orders" hx-swap-oob="true"`,
		"Plan an advance order")
	sarah.plan()
	if n := strings.Count(T(sarah.get("/")), "Plan an advance order"); n != 1 {
		t.Errorf("Plan an advance order appears %d times", n)
	}
}

func TestAFinishedAdvanceOrderSendsItsPageHomeFromEveryControl(t *testing.T) {
	a := newApp(t)
	sarah, priya := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	priya.onboard("Priya", "base_id", "latte")
	oid := sarah.plan()
	id := strconv.FormatInt(oid, 10)
	page := T(sarah.get("/orders/" + id))
	m := regexp.MustCompile(`/orders/` + id + `/live\?v=([0-9a-f]+)`).FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no poll on the page")
	}
	// Finished elsewhere, in another tab.
	sarah.post("/orders/"+id+"/clear", nil, "HX-Request", "true")
	priyaID := a.userID("Priya")
	hx := []string{"HX-Request", "true"}
	for _, r := range []struct {
		method, path string
		body         []string
	}{
		{"GET", "/orders/" + id + "/live?v=" + m[1], nil},
		{"POST", "/orders/" + id + "/add/" + priyaID, nil},
		{"POST", "/orders/" + id + "/remove/" + priyaID, nil},
		{"POST", "/orders/" + id + "/joins/close", nil},
		{"POST", "/orders/" + id + "/status", []string{"status", "ordered"}},
		{"GET", "/orders/" + id + "/share/panel", nil},
		{"GET", "/people/" + priyaID + "/edit?order=" + id, nil},
	} {
		var w *httptest.ResponseRecorder
		if r.method == "GET" {
			w = sarah.get(r.path, hx...)
		} else {
			w = sarah.post(r.path, form(r.body...), hx...)
		}
		if got := w.Header().Get("HX-Redirect"); got != "/" {
			t.Errorf("%s %s: HX-Redirect %q (status %d)", r.method, r.path, got, w.Code)
		}
	}
}

func TestAnAdvanceOrderIsNeverOfferedStopSharing(t *testing.T) {
	sarah := newApp(t).client()
	sarah.onboard("Sarah", "base_id", "latte")
	w := sarah.get("/orders/" + strconv.FormatInt(sarah.plan(), 10))
	wantStatus(t, w, 200)
	wantNotIn(t, T(w), "Stop sharing")
}

func TestTheDeleteDialogCountsTheOrderAndItsJoiners(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	oid := sarah.plan()
	id := strconv.FormatInt(oid, 10)
	alone := T(sarah.get("/orders/" + id + "/delete"))
	wantIn(t, alone, "<strong>Delete Tuesday education meeting</strong>", "1 drink",
		`hx-post="/orders/`+id+`/clear">Delete order</button>`)
	wantNotIn(t, alone, "joined by code", "cancelled")
	a.guest(a.order(oid), joining.NewJoinerID(), "Tom", nil, "base_id", "latte")
	joined := T(sarah.get("/orders/" + id + "/delete"))
	wantIn(t, joined, "2 drinks", "1 joined by code",
		"Colleagues who joined will see that the order has been cancelled.")
}

func TestDefaultClosingTimes(t *testing.T) {
	// An advance order starts at this time tomorrow, an everyday order's
	// chosen time an hour from now, both on a quarter hour. Python called
	// share_form_ctx; here the two forms are fetched.
	a := newApp(t)
	c := a.client()
	c.onboard("Sarah", "base_id", "latte")
	value := regexp.MustCompile(`name="closes_at"[^>]*value="([^"]+)"`)
	for _, d := range []struct {
		path  string
		ahead time.Duration
	}{{"/orders/new", 24 * time.Hour}} {
		now := a.clock.now()
		m := value.FindStringSubmatch(T(c.get(d.path)))
		if m == nil {
			t.Fatalf("%s: no closing time", d.path)
		}
		if minute, _ := strconv.Atoi(m[1][len(m[1])-2:]); minute%15 != 0 {
			t.Errorf("%s: %s is not on a quarter hour", d.path, m[1])
		}
		when, err := sharing.ParseClosingTime(m[1], now, melbourne, false)
		if err != nil {
			t.Fatal(err)
		}
		if when.Add(time.Minute).Before(now.Add(d.ahead)) || !when.Before(now.Add(d.ahead+15*time.Minute)) {
			t.Errorf("%s: %s for %s ahead", d.path, m[1], d.ahead)
		}
	}
}

// ---- test_sharing.py (the buyer's screens) ----------------------------------

// Share this order shares at once, with no form: thirty minutes, eight
// drinks, no name and no place.
func TestShareThisOrderSharesAtOnceWithTheDefaults(t *testing.T) {
	a := newApp(t)
	me := a.client()
	me.onboard("Me", "base_id", "latte")
	wantIn(t, T(me.get("/")), `hx-post="/order/share"`)
	before := a.clock.now()
	body := T(me.post("/order/share", nil))
	wantIn(t, body, "Colleagues can add a drink with this code:", "<svg", "1 of 8 drinks",
		"Each colleague specifies a delivery location", "Set pick-up location")
	o := a.everyday("Me")
	if o.Code == nil || o.Name != nil || o.Location != nil || o.MaxDrinks != 8 {
		t.Fatalf("code %v, name %v, place %v, cap %d", o.Code, o.Name, o.Location, o.MaxDrinks)
	}
	if d := o.JoinsCloseAt.Sub(before); d <= 29*time.Minute || d > 31*time.Minute {
		t.Fatalf("joins close in %v", d)
	}
}

// A place set once colleagues have joined is the place for every drink,
// including theirs; clearing it leaves the drinks where they were and lets
// colleagues who join later choose.
func TestSettingOnePlaceOverridesEveryDrink(t *testing.T) {
	a := newApp(t)
	sarah, tom, priya := a.client(), a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte", "location", "Theatre 3"))
	body := T(sarah.post("/order/location", form("location", "  Seminar   room 2 ")))
	wantIn(t, body, "Pick up from Seminar room 2", "Change pick-up location", `value="Seminar room 2"`,
		`id="order-list" hx-swap-oob="true"`)
	wantNotIn(t, body, "Theatre 3")
	if o := a.everyday("Sarah"); o.Location == nil || *o.Location != "Seminar room 2" {
		t.Fatalf("order place %v", o.Location)
	}
	for _, i := range a.items() {
		if i.Location == nil || *i.Location != "Seminar room 2" {
			t.Fatalf("a line is going to %v", i.Location)
		}
	}
	wantNotIn(t, T(priya.get("/j/"+code)), `name="location"`)

	cleared := T(sarah.post("/order/location", form("location", " ")))
	wantIn(t, cleared, "Each colleague specifies a delivery location", "Set pick-up location")
	if o := a.everyday("Sarah"); o.Location != nil {
		t.Fatalf("order place %v", o.Location)
	}
	for _, i := range a.items() {
		if i.Location == nil || *i.Location != "Seminar room 2" {
			t.Fatalf("clearing moved a line to %v", i.Location)
		}
	}
	wantIn(t, T(priya.get("/j/"+code)), `name="location"`)
}

func TestAPlaceCannotBeSetOnAnOrderNotShared(t *testing.T) {
	a := newApp(t)
	me := a.client()
	me.onboard("Me", "base_id", "latte")
	wantStatus(t, me.post("/order/location", form("location", "Tearoom")), 200)
	if o := a.everyday("Me"); o != nil && o.Location != nil {
		t.Fatal("an order not shared took a place")
	}
}

func TestSharingAtOnceGivesACodeAndAThirtyMinuteWindow(t *testing.T) {
	a := newApp(t)
	me := a.client()
	me.onboard("Me", "base_id", "latte")
	before := a.clock.now()
	w := me.post("/order/share", form("when", "soon", "max_drinks", "8"))
	wantStatus(t, w, 200)
	body := T(w)
	code := codeIn(t, body)
	wantIn(t, body, "Colleagues can add a drink with this code:", "<svg", "1 of 8 drinks", "0 by code",
		"Each colleague specifies a delivery location")
	o := a.everyday("Me")
	if o.Code == nil || *o.Code != strings.ReplaceAll(code, " ", "") {
		t.Fatalf("code %v, shown %s", o.Code, code)
	}
	if d := o.JoinsCloseAt.Sub(before); d <= 29*time.Minute || d > 31*time.Minute {
		t.Fatalf("joins close in %v", d)
	}
}

func TestTheQRCodeLinksToTheJoinPage(t *testing.T) {
	me := newApp(t).client()
	me.onboard("Me", "base_id", "latte")
	body := T(me.post("/order/share", form("when", "soon")))
	code := strings.ReplaceAll(codeIn(t, body), " ", "")
	// Python compared segno's whole SVG; the Go template draws the same
	// matrix as one path, so the path for the join link is looked for.
	qr, err := sharing.EncodeQR(origin + "/j/" + code)
	if err != nil {
		t.Fatal(err)
	}
	wantIn(t, body, `d="`+qr.SVGPath(2)+`"`)
}

func TestSharingWithAChosenTimeNameLocationAndCap(t *testing.T) {
	a := newApp(t)
	me := a.client()
	me.onboard("Me", "base_id", "latte")
	when := sharing.LocalInputValue(a.clock.now().Add(24*time.Hour), melbourne)
	body := T(me.post("/order/share", form("when", "chosen", "closes_at", when,
		"name", "  Tuesday   education meeting ", "location", "Seminar room 2", "max_drinks", "12")))
	wantIn(t, body, "<h2>Tuesday education meeting</h2>", "Seminar room 2", "1 of 12 drinks")
	wantNotIn(t, body, "Each colleague specifies a delivery location")
	// Not today, so the day is shown with the time.
	if !regexp.MustCompile(`Joins close at \d{1,2}:\d{2} [ap]m, \w{3} \d{1,2} \w{3}`).MatchString(body) {
		t.Errorf("no closing day in %.3000s", body)
	}
	o := a.everyday("Me")
	if o.Name == nil || *o.Name != "Tuesday education meeting" || o.MaxDrinks != 12 {
		t.Fatalf("name %v, cap %d", o.Name, o.MaxDrinks)
	}
}

func TestAClosingTimeInThePastOrTooFarAheadIsRefused(t *testing.T) {
	a := newApp(t)
	me := a.client()
	me.onboard("Me", "base_id", "latte")
	now := a.clock.now()
	past := me.post("/order/share", form("when", "chosen", "closes_at",
		sharing.LocalInputValue(now.Add(-time.Hour), melbourne), "name", "Kept"))
	far := me.post("/order/share", form("when", "chosen", "closes_at",
		sharing.LocalInputValue(now.Add(8*24*time.Hour), melbourne)))
	blank := me.post("/order/share", form("when", "chosen", "closes_at", ""))
	wantStatus(t, past, 422)
	wantIn(t, T(past), "Please choose a closing time in the future.", `value="Kept"`) // what was typed survives
	wantIn(t, T(far), "The closing time can be at most seven days ahead.")
	wantIn(t, T(blank), "Please choose a closing time.")
	if o := a.everyday("Me"); o != nil && o.Code != nil {
		t.Fatal("the order was shared")
	}
}

func TestCancelReturnsToTheShareButton(t *testing.T) {
	me := newApp(t).client()
	me.onboard("Me", "base_id", "latte")
	wantIn(t, T(me.get("/order/share/panel")), `class="share-start"`)
}

func TestClosingAndReopeningJoins(t *testing.T) {
	a := newApp(t)
	me := a.client()
	me.onboard("Me", "base_id", "latte")
	me.post("/order/share", form("when", "soon"))
	closed := T(me.post("/order/joins/close", nil))
	wantIn(t, closed, `aria-current="step">Locked</li>`, "Closed at", "Unlock the order", `class="share-code"`)
	reopened := T(me.post("/order/joins/extend", nil))
	wantIn(t, reopened, "Joins close at")
	if d := a.everyday("Me").JoinsCloseAt.Sub(a.clock.now()); d <= 14*time.Minute || d > 15*time.Minute {
		t.Fatalf("joins close in %v", d)
	}
}

func TestAllowingFifteenMoreMinutesAddsToAnOpenWindow(t *testing.T) {
	a := newApp(t)
	me := a.client()
	me.onboard("Me", "base_id", "latte")
	me.post("/order/share", form("when", "soon"))
	first := a.everyday("Me").JoinsCloseAt
	me.post("/order/joins/extend", nil)
	if d := a.everyday("Me").JoinsCloseAt.Sub(first.Time); d != 15*time.Minute {
		t.Fatalf("moved by %v", d)
	}
}

func TestReplacingTheCodeChangesIt(t *testing.T) {
	me := newApp(t).client()
	me.onboard("Me", "base_id", "latte")
	old := codeIn(t, T(me.post("/order/share", form("when", "soon"))))
	if fresh := codeIn(t, T(me.post("/order/code/replace", nil))); fresh == old {
		t.Fatal("the code did not change")
	}
}

func TestAFullOrderSaysOnePersonCanCarryItAndTheCapCanBeRaised(t *testing.T) {
	a := newApp(t)
	me := a.client()
	me.onboard("Me", "base_id", "latte")
	addColleague := func(n int) {
		name := "Colleague " + strconv.Itoa(n)
		a.client().onboard(name, "base_id", "espresso")
		me.post("/order/add/"+a.userID(name), nil)
	}
	for n := range 2 {
		addColleague(n)
	}
	body := T(me.post("/order/share", form("when", "soon", "max_drinks", "3")))
	wantIn(t, body, "3 of 3 drinks", "This order has reached its limit of three drinks.")
	me.post("/order/cap", form("max_drinks", "8"))
	for n := 2; n < 7; n++ {
		addColleague(n)
	}
	full := T(me.get("/order/share/panel"))
	wantIn(t, full, "8 of 8 drinks", "This order has eight drinks, which is about as many as one person can carry. "+
		"Colleagues cannot add more unless you allow more drinks.")
	raised := T(me.post("/order/cap", form("max_drinks", "9")))
	wantIn(t, raised, "8 of 9 drinks")
	wantNotIn(t, raised, "one person can carry")
}

func TestACapOfOneReadsInTheSingular(t *testing.T) {
	me := newApp(t).client()
	me.onboard("Me", "base_id", "latte")
	body := T(me.post("/order/share", form("when", "soon", "max_drinks", "1")))
	wantIn(t, body, "1 of 1 drink<", "its limit of one drink.", "1 drink</span>")
}

func TestTheCapIsKeptWithinBounds(t *testing.T) {
	a := newApp(t)
	me := a.client()
	me.onboard("Me", "base_id", "latte")
	me.post("/order/share", form("when", "soon"))
	me.post("/order/cap", form("max_drinks", "0"))
	if n := a.everyday("Me").MaxDrinks; n != 1 {
		t.Errorf("cap %d", n)
	}
	me.post("/order/cap", form("max_drinks", "500"))
	if n := a.everyday("Me").MaxDrinks; n != 40 {
		t.Errorf("cap %d", n)
	}
}

func TestAddingSomeoneUpdatesTheSharedPanelOutOfBand(t *testing.T) {
	a := newApp(t)
	me, alice := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte")
	me.onboard("Me", "base_id", "espresso")
	me.post("/order/share", form("when", "soon"))
	aliceID := a.userID("Alice")
	body := T(me.post("/order/add/"+aliceID, nil, "HX-Target", "roster-"+aliceID))
	wantIn(t, body, `id="share-panel"`, `hx-swap-oob="true"`, "2 of 8 drinks")
}

func TestAnUnsharedOrderLeavesThePanelAloneOnAdd(t *testing.T) {
	a := newApp(t)
	me, alice := a.client(), a.client()
	alice.onboard("Alice", "base_id", "latte")
	me.onboard("Me", "base_id", "espresso")
	aliceID := a.userID("Alice")
	wantNotIn(t, T(me.post("/order/add/"+aliceID, nil, "HX-Target", "roster-"+aliceID)), `id="share-panel"`)
}

func TestControlsOnAnUnsharedOrderChangeNothing(t *testing.T) {
	a := newApp(t)
	me := a.client()
	me.onboard("Me", "base_id", "latte")
	w := me.post("/order/joins/extend", nil)
	wantStatus(t, w, 200)
	wantIn(t, T(w), `class="share-start"`)
	if a.everyday("Me") != nil {
		t.Fatal("an order was made")
	}
}

func TestClearingASharedOrderReleasesTheCode(t *testing.T) {
	me := newApp(t).client()
	me.onboard("Me", "base_id", "latte")
	me.post("/order/share", form("when", "soon"))
	me.post("/order/clear", nil)
	wantIn(t, T(me.get("/")), `class="share-start"`)
}

// ---- test_joining.py (the buyer's side) -------------------------------------

func TestTheBuyerSeesDrinksGroupedByLocation(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.share()
	a.guest(a.everyday("Sarah"), joining.NewJoinerID(), "Ann", joining.CleanLocation("Theatre 3"), "base_id", "latte")
	a.guest(a.everyday("Sarah"), joining.NewJoinerID(), "Bo", nil, "base_id", "latte")
	page := T(sarah.get("/"))
	listing := between(t, page, `<ul class="order-list">`, "</ul>")
	order := []string{"Theatre 3", "<strong>Ann</strong>", "Collected from you", "<strong>Bo</strong>"}
	last := -1
	for _, s := range order {
		i := strings.Index(listing, s)
		if i <= last {
			t.Fatalf("%q out of order in %s", s, listing)
		}
		last = i
	}
	wantIn(t, page, "2 by code")
}

var pollURL = regexp.MustCompile(`hx-get="([^"]*\?v=[0-9a-f]+)"`)

func TestTheBuyersPollSwapsNothingUntilSomeoneJoins(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.share()
	m := pollURL.FindStringSubmatch(T(sarah.get("/")))
	if m == nil || !strings.HasPrefix(m[1], "/order/live?v=") {
		t.Fatalf("poll %v", m)
	}
	wantStatus(t, sarah.get(m[1]), 204)
	a.guest(a.everyday("Sarah"), joining.NewJoinerID(), "Tom", nil, "base_id", "long_black")
	changed := sarah.get(m[1])
	wantStatus(t, changed, 200)
	wantIn(t, T(changed), `id="order-list" hx-swap-oob="true"`, "<strong>Tom</strong>", "1 by code")
	wantNotIn(t, T(changed), `id="roster-picker"`)
}

func TestTheBuyersPollNoticesJoinsClosingOnTheClock(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.share()
	m := pollURL.FindStringSubmatch(T(sarah.get("/")))
	if m == nil {
		t.Fatal("no poll")
	}
	// Python moved joins_close_at into the past; here the clock passes it.
	a.clock.advance(31 * time.Minute)
	w := sarah.get(m[1])
	wantStatus(t, w, 200)
	wantIn(t, T(w), `aria-current="step">Locked</li>`)
}

func TestAnUnsharedOrderIsNotPolled(t *testing.T) {
	sarah := newApp(t).client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	wantNotIn(t, T(sarah.get("/")), "/order/live")
	sarah.share()
	sarah.post("/order/clear", nil)
	wantNotIn(t, T(sarah.get("/")), "/order/live")
}

func TestClearingAnOrderPeopleJoinedAsksFirst(t *testing.T) {
	a := newApp(t)
	sarah, bea := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	bea.onboard("Bea", "base_id", "latte")
	sarah.post("/order/add/"+a.userID("Bea"), nil)
	plain := T(sarah.get("/"))
	// Always confirmed, in a dialog in the title row that counts what goes.
	// Python's @click="clearing = true" is the orderClear component's ask
	// method in the Go template.
	wantIn(t, plain, `x-on:click="ask">Clear the order</button>`, "2 drinks")
	wantNotIn(t, between(t, plain, "Clear the order</strong>", "</dialog>"), "joined by code")
	sarah.share()
	a.guest(a.everyday("Sarah"), joining.NewJoinerID(), "Ann", nil, "base_id", "latte")
	one := T(sarah.get("/"))
	wantIn(t, one, "1 joined by code", "Colleagues who joined will see that the order has been cancelled.",
		"Keep the order")
	a.guest(a.everyday("Sarah"), joining.NewJoinerID(), "Cy", nil, "base_id", "latte")
	wantIn(t, T(sarah.get("/")), "2 joined by code")
}

func TestLockThenTellColleaguesStepsNeverMove(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.share()
	open := T(sarah.get("/"))
	wantIn(t, open, `aria-current="step">Taking drinks</li>`, "Lock the order", `<form class="share-update is-off"`,
		"<fieldset disabled>", `class="share-code"`)
	a.guest(a.everyday("Sarah"), joining.NewJoinerID(), "Tom", nil, "base_id", "latte")
	locked := T(sarah.post("/order/joins/close", nil))
	wantIn(t, locked, `aria-current="step">Locked</li>`, `<form class="share-update"`, "<fieldset>",
		`class="share-code"`, "Tell colleagues it is ready", "Unlock the order")
	wantNotIn(t, between(t, locked, `class="share-stages"`, "</ol>"), "Ordered")
}

func TestOrderedClosesJoinsLocksLinesAndTellsTheBuyer(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.share()
	key := joining.NewJoinerID()
	tom := a.guest(a.everyday("Sarah"), key, "Tom", nil, "base_id", "latte")
	panel := T(sarah.post("/order/status", form("status", "ordered", "message", "About ten minutes, there's a queue.")))
	wantIn(t, panel, "Ordered at", "Your message:", "About ten minutes, there's a queue.",
		"<strong>Tom</strong>") // the order is still the buyer's
	wantNotIn(t, panel, `class="share-code-text"`) // no more joins
	// The lines are locked, and newcomers are turned away.
	o := a.everyday("Sarah")
	if ok, err := joining.RemoveLine(context.Background(), a.st.DB(), o, joining.Joiner{JoinerID: key, SelfID: tom.ID},
		tom.ID, a.clock.now()); ok || err != nil {
		t.Fatalf("removed a locked line: %v", err)
	}
	if n := a.count(`SELECT count(*) FROM orderitem`); n != 1 {
		t.Fatalf("%d lines", n)
	}
	count, _ := joining.DrinkCount(context.Background(), a.st.DB(), o)
	if s := joining.State(o, count, a.clock.now()); s != joining.Closed {
		t.Fatalf("state %s", s)
	}
	// On the way replaces the message; going back to Ordered is refused.
	sarah.post("/order/status", form("status", "on_the_way"))
	sarah.post("/order/status", form("status", "ordered", "message", "Back?"))
	o = a.everyday("Sarah")
	if o.Status != store.StatusOnTheWay || o.StatusMessage != nil {
		t.Fatalf("status %s, message %v", o.Status, o.StatusMessage)
	}
}

func TestReadyCompletesTheOrderAndRecordsTheRound(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.share()
	a.guest(a.everyday("Sarah"), joining.NewJoinerID(), "Tom", joining.CleanLocation("Theatre 3"), "base_id", "latte")
	body := T(sarah.post("/order/status", form("status", "ready", "message", "On the bench in the tearoom.")))
	wantIn(t, body, "This order is complete. Colleagues who joined have been told that it is ready.")
	wantNotIn(t, body, "<strong>Tom</strong>") // the buyer's order is empty again
	if n := a.count(`SELECT drink_count FROM round`); n != 2 {
		t.Fatalf("round of %d", n)
	}
	if a.userID("Tom") == "" {
		t.Fatal("Tom went with the order")
	}
}

func TestAFinishedOrderCanBeSharedAgainFromScratch(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.share()
	a.guest(a.everyday("Sarah"), joining.NewJoinerID(), "Tom", nil, "base_id", "latte")
	sarah.post("/order/status", form("status", "ready"))
	wantIn(t, T(sarah.get("/order/share/panel")), "Share this order")
	code := sarah.share()
	o, err := store.LiveOrderByCode(context.Background(), a.st.DB(), code)
	if err != nil || o == nil || o.Status != store.StatusOpen {
		t.Fatalf("the new code finds %v (%v)", o, err)
	}
}

func TestAUsualDrinkIsFixedWhenTheBuyerOrders(t *testing.T) {
	a := newApp(t)
	sarah, ben := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	ben.onboard("Ben", "base_id", "flat_white")
	sarah.share()
	a.joinUsual(a.everyday("Sarah"), "Ben")
	sarah.post("/order/status", form("status", "ordered"))
	ben.post("/me/drink", form("base_id", "long_black"))
	page := T(sarah.get("/"))
	wantIn(t, page, "<strong>Ben</strong> — flat white")
	wantNotIn(t, page, `class="tag">one-off`)
	sarah.post("/order/status", form("status", "ready"))
	if n := a.count(`SELECT count(*) FROM rounddrink WHERE base_id = 'flat_white'`); n != 2 {
		t.Fatalf("%d flat whites in the round", n)
	}
	if n := a.count(`SELECT count(*) FROM rounddrink`); n != 2 {
		t.Fatalf("%d drinks in the round", n)
	}
}

func TestAPlacedOrderCannotBeSharedAgain(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	a.guest(a.everyday("Sarah"), joining.NewJoinerID(), "Tom", nil, "base_id", "latte")
	sarah.post("/order/status", form("status", "ordered"))
	sarah.post("/order/share", form("when", "soon", "max_drinks", "3", "name", "x"))
	if n := a.count(`SELECT count(*) FROM grouporder`); n != 1 {
		t.Fatalf("%d orders", n)
	}
	o := a.everyday("Sarah")
	if o.MaxDrinks != 8 || o.Name != nil || o.Code == nil || *o.Code != code {
		t.Fatalf("cap %d, name %v, code %v", o.MaxDrinks, o.Name, o.Code)
	}
}

func TestAOneOffPersonBelongsToOneOrderOnly(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.post("/people", form("display_name", "Visitor", "one_off", "1", "base_id", "latte"))
	vid := a.userID("Visitor")
	// Too far ahead is refused; one is planned inside the window instead.
	wantStatus(t, sarah.post("/orders", form("closes_at", "2099-01-01T09:00", "name", "Later")), 422)
	id := strconv.FormatInt(sarah.plan("closes_at",
		sharing.LocalInputValue(a.clock.now().Add(24*time.Hour), melbourne), "name", "Later"), 10)
	sarah.post("/orders/"+id+"/add/"+vid, nil)
	wantNotIn(t, T(sarah.get("/orders/"+id)), "<strong>Visitor</strong>")
}

func TestNoOneIsMadeForAFinishedAdvanceOrder(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	w := sarah.post("/people", form("display_name", "Ghost", "one_off", "1", "base_id", "latte", "order_id", "999"))
	headerIs(t, w, "HX-Redirect", "/")
	if a.userID("Ghost") != "" {
		t.Fatal("Ghost was made")
	}
}

func TestTheHomePageAndThePanelSayHowToJoinByTypingTheCode(t *testing.T) {
	sarah := newApp(t).client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	home := T(sarah.get("/"))
	wantIn(t, home, `href="/join"`, "Join an order with a code")
	sarah.share()
	page := T(sarah.get("/"))
	// Python's test server was testserver; the Go test origin is
	// caffeine.example.org.
	wantIn(t, page, "<h2>Shared order</h2>", "Colleagues can also enter the code at caffeine.example.org/join.")
}

func TestTheClearWarningCountsPeopleAndGuestsByCodeAreNotTagged(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.share()
	key := joining.NewJoinerID()
	a.guest(a.everyday("Sarah"), key, "Tom", nil, "base_id", "latte")
	a.guest(a.everyday("Sarah"), key, "Ben", nil, "base_id", "piccolo")
	page := T(sarah.get("/"))
	wantIn(t, page, "1 joined by code", "Clear the order") // people, not drinks
	wantNotIn(t, page, `class="tag">one-off`, ">Clear order<")
}

func TestStoppingSharingBeforeAnyoneJoinsTakesTheOrderBackToPrivate(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "latte")
	code := sarah.share("name", "Morning run", "location", "Tearoom", "max_drinks", "5")
	wantIn(t, T(sarah.get("/")), "Stop sharing")
	w := sarah.post("/order/share/stop", nil, "HX-Request", "true")
	wantStatus(t, w, 200)
	wantIn(t, T(w), "Share this order", `id="share-panel"`, `id="advance-orders"`)
	wantNotIn(t, T(w), "Stop sharing")
	// The code no longer finds the order (Python asked /join?code=).
	o, err := joining.FindOrderByCode(context.Background(), a.st.DB(), code, a.clock.now(), nil)
	if err != nil || o != nil {
		t.Fatalf("the code still finds %v (%v)", o, err)
	}
	// Sharing again starts afresh, with a new code and default settings.
	if again := sarah.share(); again == code {
		t.Fatal("the code came back")
	}
	if n := a.count(`SELECT count(*) FROM grouporder`); n != 1 {
		t.Fatalf("%d orders", n)
	}
	o = a.everyday("Sarah")
	if o.Name != nil || o.Location != nil || o.MaxDrinks != 8 {
		t.Fatalf("name %v, location %v, cap %d", o.Name, o.Location, o.MaxDrinks)
	}
}

func TestStoppingSharingAfterJoinsRemovesTheirDrinks(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "latte")
	code := sarah.share()
	key := joining.NewJoinerID()
	a.guest(a.everyday("Sarah"), key, "Tom", nil, "base_id", "latte")
	home := T(sarah.get("/"))
	// The × asks first and says what will happen.
	wantIn(t, home, `aria-label="Stop sharing"`, "The code and link will stop working.",
		"The drink added by code will be removed from your order, and those colleagues will see that their drink was removed.",
		"Your own order stays as it is.")
	body := T(sarah.post("/order/share/stop", nil, "HX-Request", "true"))
	wantIn(t, body, "Share this order")
	wantNotIn(t, body, "<strong>Tom</strong>")
	if n := a.count(`SELECT count(*) FROM orderitem`); n != 0 {
		t.Fatalf("%d lines", n)
	}
	// Tom's device still finds the order (Python's join page then said his
	// drink was removed).
	o := a.everyday("Sarah")
	found, err := joining.FindOrderByCode(context.Background(), a.st.DB(), code, a.clock.now(),
		map[string]bool{joining.OrderKey(o): true})
	if err != nil || found == nil || found.ID != o.ID {
		t.Fatalf("Tom's device finds %v (%v)", found, err)
	}
}

func TestStopSharingIsOfferedAfterClosingWhileNobodyHasJoined(t *testing.T) {
	sarah := newApp(t).client()
	sarah.onboard("Sarah", "base_id", "latte")
	sarah.share()
	wantIn(t, T(sarah.post("/order/joins/close", nil)), "Unlock the order", "Stop sharing")
}

func TestTheSharePanelOffersTheJoinLinkToCopy(t *testing.T) {
	sarah := newApp(t).client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	home := T(sarah.get("/"))
	wantIn(t, home, "Copy invitation", "Share link", origin+"/j/"+code)
	// The sentence that goes with the link, ending in a colon before it.
	// Python put it in x-data as text: "..."; the Go template carries it in
	// data-text.
	if !regexp.MustCompile(`data-text="Sarah is ordering coffee\. You can add your drink here until \d+:\d\d [ap]m( on \w+ \d+ \w+)?:"`).
		MatchString(home) {
		t.Errorf("no invitation in %.3000s", home)
	}
}

func TestReplacingTheCodeIsConfirmedInADialog(t *testing.T) {
	sarah := newApp(t).client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.share()
	panel := T(sarah.get("/"))
	// Python's @click="confirming = true" is the shareReplace component's
	// ask method in the Go template.
	wantIn(t, between(t, panel, `class="share-replace"`, "<dialog"), `x-on:click="ask"`)
	wantIn(t, panel, "Colleagues who have not joined will need the new code.", `class="share-cells replace-old"`, "<s>")
	dialog := between(t, panel, `class="share-replace-dialog"`, "</dialog>")
	wantIn(t, dialog, `hx-post="/order/code/replace">Replace the code</button>`)
}

func TestTheSharePanelListsDrinksAddedByCodeForNotices(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.share()
	empty := sarah.get("/").Body.String()
	// html/template writes the attribute with escaped quotes, where Jinja
	// wrote data-joins='[]'.
	wantIn(t, empty, `data-joins="[]"`, "Notify me when a colleague adds a drink")
	a.guest(a.everyday("Sarah"), joining.NewJoinerID(), "Tom", nil, "base_id", "long_black")
	var joins []codeJoin
	if err := json.Unmarshal([]byte(between(t, T(sarah.get("/")), `data-joins="`, `" data-order`)), &joins); err != nil {
		t.Fatal(err)
	}
	if len(joins) != 1 || joins[0].Name != "Tom" || !strings.Contains(strings.ToLower(joins[0].Drink), "long black") {
		t.Fatalf("joins %+v", joins)
	}
}

func TestAddingSomeoneWhoseNameIsTakenOffersThatPerson(t *testing.T) {
	a := newApp(t)
	tom, sarah := a.client(), a.client()
	tom.onboard("Tom", "base_id", "long_black")
	sarah.onboard("Sarah", "base_id", "flat_white")
	page := T(sarah.get("/"))
	// Python's x-data held existing: {...}; the Go template carries it in
	// data-existing, and app.js builds the "Add Tom to the order" button.
	var existing map[string]existingPerson
	if err := json.Unmarshal([]byte(between(t, page, `data-existing="`, `"`+"\n")), &existing); err != nil {
		t.Fatal(err)
	}
	if got := existing["tom"]; got != (existingPerson{a.userID("Tom"), "Tom", "long black"}) {
		t.Fatalf("tom: %+v", got)
	}
	wantIn(t, page, `data-order-base="/order"`)
}

func TestReadyKeepsTheOrderOnScreen(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.share()
	a.guest(a.everyday("Sarah"), joining.NewJoinerID(), "Tom", nil, "base_id", "latte")
	sarah.post("/order/joins/close", nil)
	body := T(sarah.post("/order/status", form("status", "ready"), "HX-Target", "share-panel", "HX-Request", "true"))
	wantIn(t, body, `aria-current="step">Ready</li>`, "<span>Close</span>",
		`hx-get="/order" hx-target="#order-section"`)
	frozen := after(t, body, `<article id="order-list" hx-swap-oob="true"`)
	frozen, _, _ = strings.Cut(frozen, `<section id="till-summary"`)
	frozen, _, _ = strings.Cut(frozen, `<article id="till-summary"`)
	wantIn(t, frozen, "<strong>Tom</strong>", "Remove")
	if b, d := strings.Count(frozen, "<button"), strings.Count(frozen, "<button disabled"); b != d {
		t.Errorf("%d buttons, %d disabled", b, d) // kept, but inert
	}
	// The order itself is complete: the next page load starts afresh.
	wantNotIn(t, between(t, T(sarah.get("/")), `id="order-list"`, "</article>"), "<strong>Tom</strong>")
}

func TestLockingKeepsTheNameOfADrinkTheJoinerNamed(t *testing.T) {
	a := newApp(t)
	sarah, priya := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	priya.onboard("Priya", "base_id", "other", "drink_name", "Lemon, lime and bitters")
	sarah.share()
	a.joinUsual(a.everyday("Sarah"), "Priya")
	sarah.post("/order/joins/close", nil)
	// Changing the usual after the lock leaves the order as it was.
	priya.post("/me/drink", form("base_id", "other", "drink_name", "Kombucha"))
	till := between(t, T(sarah.get("/")), `id="till-summary"`, "</textarea>")
	wantIn(t, till, "1x Lemon, lime and bitters")
	wantNotIn(t, till, "Kombucha")
}

// A locked order can still stop being shared.
func TestALockedOrderCanStopSharing(t *testing.T) {
	a := newApp(t)
	me := a.client()
	me.onboard("Me", "base_id", "latte")
	me.share()
	wantIn(t, T(me.post("/order/joins/close", nil)), "Unlock the order", `class="secondary outline share-stop"`)
	wantIn(t, T(me.post("/order/share/stop", nil)), `class="share-start"`)
	if o := a.everyday("Me"); o.Code != nil {
		t.Fatal("the order is still shared")
	}
}
