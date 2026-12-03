package web

// The joiner's pages, ported from the Python app's tests/test_joining.py:
// the page, route and cookie tests that the joining package's own tests
// left for the join pages.

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/uppertoe/caffeination-go/internal/store"
)

var hx = []string{"HX-Request", "true"}

// items is every order line, as (target, joined_by, base_id, location).
type itemRow struct {
	Target   string
	JoinedBy *string
	BaseID   *string
	Location *string
}

func (a *testApp) items() []itemRow {
	a.t.Helper()
	rows, err := a.st.DB().Query(`SELECT target_user_id, joined_by, base_id, location FROM orderitem ORDER BY added_at`)
	if err != nil {
		a.t.Fatal(err)
	}
	defer rows.Close()
	var out []itemRow
	for rows.Next() {
		var it itemRow
		if err := rows.Scan(&it.Target, &it.JoinedBy, &it.BaseID, &it.Location); err != nil {
			a.t.Fatal(err)
		}
		out = append(out, it)
	}
	return out
}

func (a *testApp) savedBase(id string) string {
	a.t.Helper()
	var base string
	if err := a.st.DB().QueryRow(`SELECT base_id FROM saveddrink WHERE user_id = ?`, id).Scan(&base); err != nil {
		a.t.Fatal(err)
	}
	return base
}

var joinPollURL = regexp.MustCompile(`hx-get="([^"]*\?v=[0-9a-f]+)"`)

func pollOf(t *testing.T, page string) string {
	t.Helper()
	m := joinPollURL.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no poll in %.2000s", page)
	}
	return m[1]
}

// ---- J0 to J2: typing a code ------------------------------------------------

func TestTheJoinPageAsksForACode(t *testing.T) {
	w := newApp(t).client().get("/join")
	wantStatus(t, w, 200)
	wantIn(t, T(w), "Enter the code from the person buying:", `<a href="/" class="back-link">Back to the home page</a>`)
}

func TestATypedCodeInAnyCaseGoesToTheOrder(t *testing.T) {
	a := newApp(t)
	sarah, c := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "latte")
	code := sarah.share()
	w := c.get("/join?code=" + strings.ToLower(code[:3]) + "%20" + strings.ToLower(code[3:]))
	wantStatus(t, w, 303)
	headerIs(t, w, "Location", "/j/"+code)
}

func TestAnUnknownCodeSaysSo(t *testing.T) {
	w := newApp(t).client().get("/join?code=bktwqv")
	wantStatus(t, w, 404)
	wantIn(t, T(w), "No open order uses the code BKT WQV. Please double-check the code with the person buying.")
}

func TestTheHomePageOpensTheJoinFormInADialog(t *testing.T) {
	sarah := newApp(t).client()
	sarah.onboard("Sarah", "base_id", "latte")
	home := sarah.get("/")
	w := sarah.get("/join?dialog=1", hx...)
	wantIn(t, home.Body.String(), `hx-get="/join?dialog=1" hx-target="#join-dialog"`, `<div id="join-dialog"></div>`)
	wantIn(t, w.Body.String(), "<dialog open", `name="dialog" value="1"`)
	wantIn(t, T(w), "Enter the code from the person buying:")
	wantNotIn(t, w.Body.String(), "<html")
}

func TestACodeTypedInTheDialogGoesToTheOrder(t *testing.T) {
	a := newApp(t)
	sarah, c := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "latte")
	code := sarah.share()
	w := c.get("/join?dialog=1&code="+strings.ToLower(code), hx...)
	wantStatus(t, w, 200)
	headerIs(t, w, "HX-Redirect", "/j/"+code)
}

func TestAnUnknownCodeInTheDialogSaysSoInTheDialog(t *testing.T) {
	w := newApp(t).client().get("/join?dialog=1&code=bktwqv", hx...)
	wantStatus(t, w, 404)
	wantIn(t, T(w), "<dialog open", "No open order uses the code BKT WQV.")
}

func TestTheDialogFlagWithoutHtmxStillGivesThePage(t *testing.T) {
	w := newApp(t).client().get("/join?dialog=1")
	wantIn(t, w.Body.String(), "<html")
	wantNotIn(t, w.Body.String(), "<dialog")
}

func TestTooManyUnknownCodesAreRefusedForAMinute(t *testing.T) {
	c := newApp(t).client()
	for range 10 {
		c.get("/j/BBBBBB")
	}
	w := c.get("/j/CCCCCC")
	wantStatus(t, w, 429)
	wantIn(t, T(w), "This device has tried too many codes. You can try again in a minute.")
}

// ---- J3, J3b, J4, J4b -------------------------------------------------------

func TestSomeoneWithAUsualJoinsInOneTapPage(t *testing.T) {
	a := newApp(t)
	sarah, priya := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white", "milk", "oat")
	priya.onboard("Priya", "base_id", "latte", "milk", "oat")
	code := sarah.share()
	landing := T(priya.get("/j/" + code))
	wantIn(t, landing, "<h2>Sarah's order</h2>", "Sarah is taking orders until", "Add my usual drink", "oat latte",
		"If you leave this blank, you can collect your drink from Sarah.")
	joined := T(priya.post("/j/"+code+"/usual", form("location", "Theatre 3")))
	wantIn(t, joined, "Your drink is in Sarah's order.", "Theatre 3", "2 of 8 drinks")
	wantIn(t, T(priya.get("/j/"+code)), "Your drink is in Sarah's order.")
	it := a.items()[0]
	if *it.JoinedBy != a.userID("Priya") || it.Target != a.userID("Priya") || *it.Location != "Theatre 3" || it.BaseID != nil {
		t.Fatalf("%+v", it)
	}
}

func TestAOneOffDrinkLeavesTheUsualAlonePage(t *testing.T) {
	a := newApp(t)
	sarah, priya := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white", "milk", "oat")
	priya.onboard("Priya", "base_id", "latte", "size", "small")
	code := sarah.share()
	wantIn(t, T(priya.get("/j/"+code+"?mode=oneoff")), "Save this as my usual drink", "Add my usual drink instead")
	wantIn(t, T(priya.post("/j/"+code+"/one-off", form("base_id", "long_black", "mode", "oneoff"))), "One-off: long black")
	wantIn(t, T(sarah.get("/")), "1x long black")
	if a.savedBase(a.userID("Priya")) != "latte" {
		t.Fatal("the usual changed")
	}
}

func TestAOneOffCanBeSavedAsTheUsualPage(t *testing.T) {
	a := newApp(t)
	sarah, priya := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	priya.onboard("Priya", "base_id", "latte")
	code := sarah.share()
	priya.post("/j/"+code+"/one-off", form("base_id", "piccolo", "save_usual", "1"))
	if a.savedBase(a.userID("Priya")) != "piccolo" || a.items()[0].BaseID != nil {
		t.Fatal("not saved as the usual")
	}
}

func TestSomeoneWithNoUsualIsOfferedTheBuilderSavingByDefault(t *testing.T) {
	a := newApp(t)
	sarah, ben := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	ben.onboard("Ben")
	page := T(ben.get("/j/" + sarah.share()))
	wantIn(t, page, `name="save_usual" value="1" checked`, "Add my drink")
	wantNotIn(t, page, "Your name:")
}

func TestAGuestJoinsWithANameAndADrinkPage(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	wantIn(t, T(tom.get("/j/"+code)), "Your name:")
	missing := tom.post("/j/"+code+"/guest", form("display_name", " ", "base_id", "latte"))
	wantStatus(t, missing, 422)
	wantIn(t, T(missing), "Please enter your name.")
	wantIn(t, T(tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "long_black"))),
		"Your drink is in Sarah's order.")
	wantIn(t, T(sarah.get("/")), "Tom", `class="via-code"`)
	other := a.client()
	other.onboard("Other")
	wantNotIn(t, other.get("/").Body.String(), "Tom")
}

func TestAGuestsFirstDrinkIsTheirOwnAndTheNextAColleaguesPage(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	mine := T(tom.get("/j/" + code))
	wantIn(t, mine, "Remove my drink")
	wantNotIn(t, mine, "Tom (guest)")
	both := T(tom.post("/j/"+code+"/guest", form("display_name", "Ben", "base_id", "piccolo", "mode", "colleague")))
	wantIn(t, both, "Remove my drink", "Remove Ben's drink", "Ben (guest)")
}

// ---- J5, J6, J7 ---------------------------------------------------------------

func TestClosedFullAndFinishedOrdersTurnJoinersAwayPolitely(t *testing.T) {
	a := newApp(t)
	sarah, priya := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	priya.onboard("Priya", "base_id", "latte")
	code := sarah.share("max_drinks", "1")
	wantIn(t, T(priya.get("/j/"+code)), "Sarah's order has reached its limit of one drink. If you still need a coffee, you can start your own order.")
	refused := priya.post("/j/"+code+"/usual", nil)
	wantStatus(t, refused, 409)
	wantIn(t, T(refused), "reached its limit")
	sarah.post("/order/cap", form("max_drinks", "8"))
	sarah.post("/order/joins/close", nil)
	wantIn(t, T(priya.get("/j/"+code)), "Sarah's order is closed to new drinks. If you still need a coffee, you can start your own order.")
	sarah.post("/order/clear", nil)
	finished := priya.get("/j/" + code)
	wantStatus(t, finished, 404)
	wantIn(t, T(finished), "No open order uses the code "+code[:3]+" "+code[3:]+".")
}

func TestAFullOrderAtTheDefaultCapMentionsCarrying(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	for n := range 7 {
		a.client().post("/j/"+code+"/guest", form("display_name", "G"+string(rune('0'+n)), "base_id", "latte"))
	}
	wantIn(t, T(a.client().get("/j/"+code)), "Sarah's order already has eight drinks, which is about as many as one person can carry.")
}

// ---- J8, J9, J10 ----------------------------------------------------------------

func TestAJoinerCanAddOneDrinkForAColleagueAndNoMorePage(t *testing.T) {
	a := newApp(t)
	sarah, priya := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	priya.onboard("Priya", "base_id", "latte")
	code := sarah.share()
	priya.post("/j/"+code+"/usual", nil)
	wantIn(t, T(priya.get("/j/"+code+"?mode=colleague")), "Your colleague's name:", "Add your colleague's drink",
		"If you leave this blank, your colleague can collect the drink from Sarah.")
	r := T(priya.post("/j/"+code+"/guest", form("display_name", "Ben", "base_id", "piccolo", "mode", "colleague")))
	wantIn(t, r, "Your drinks are in Sarah's order.", "Ben (guest)", "Each person can add up to two drinks.")
	wantNotIn(t, r, "Add a drink for a colleague")
	third := priya.post("/j/"+code+"/guest", form("display_name", "Cy", "base_id", "latte", "mode", "colleague"))
	wantStatus(t, third, 409)
	wantIn(t, T(third), "Each person can add up to two drinks.")
	if n := len(a.items()); n != 2 {
		t.Fatalf("%d lines", n)
	}
}

func TestAJoinerCanChangeTheirLocationAndRemoveTheirDrinkPage(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	tomID := a.userID("Tom")
	wantIn(t, T(tom.get("/j/"+code+"?mode=location&line="+tomID)), "Save where to deliver")
	wantIn(t, T(tom.post("/j/"+code+"/line/"+tomID+"/location", form("location", "Tearoom"))), "Tearoom")
	removed := T(tom.post("/j/"+code+"/line/"+tomID+"/remove", nil))
	wantIn(t, removed, "Your name:", "Your drink has been removed from Sarah's order.")
	wantNotIn(t, removed, "has removed your drink")
	if len(a.items()) != 0 {
		t.Fatal("the line is still there")
	}
}

func TestALockedOrderKeepsTheDrinkAndFreezesItPage(t *testing.T) {
	a := newApp(t)
	sarah, priya := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	priya.onboard("Priya", "base_id", "latte")
	code := sarah.share()
	priya.post("/j/"+code+"/usual", nil)
	sarah.post("/order/joins/close", nil)
	r := T(priya.get("/j/" + code))
	wantIn(t, r, "Sarah has locked the order. Your drink is in it.")
	wantNotIn(t, r, "Remove my drink", "Add a drink for a colleague")
}

func TestSomeoneTheBuyerAlreadyAddedIsToldSo(t *testing.T) {
	a := newApp(t)
	sarah, priya := a.client(), a.client()
	priya.onboard("Priya", "base_id", "latte")
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.post("/order/add/"+a.userID("Priya"), nil)
	code := sarah.share()
	wantIn(t, T(priya.get("/j/"+code)), "Sarah has already added your usual drink to the order.",
		"Add where to deliver", "Change to a one-off drink")
	priya.post("/j/"+code+"/one-off", form("base_id", "piccolo", "mode", "change"))
	if it := a.items(); len(it) != 1 || *it[0].BaseID != "piccolo" {
		t.Fatalf("%+v", it)
	}
}

// ---- J14, J15, J17 ----------------------------------------------------------------

func TestAJoinerRemovedByTheBuyerIsTold(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	sarah.post("/order/remove/"+a.userID("Tom"), nil)
	wantIn(t, T(tom.get("/j/"+code)), "Sarah has removed your drink from the order. If you still need a coffee, you can speak to Sarah or start your own order.")
}

func TestAJoinerIsToldWhenTheBuyerCancels(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	sarah.post("/order/clear", nil)
	r := T(tom.get("/j/" + code))
	wantIn(t, r, "Sarah has cancelled the order. Your drink has not been ordered.", "<title>Cancelled · Sarah's order</title>")
	a.clock.advance(2 * time.Hour)
	wantIn(t, T(tom.get("/j/"+code)), "Sarah's order has finished.")
}

func TestTheBuyerScanningTheirOwnCodeGoesHome(t *testing.T) {
	sarah := newApp(t).client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	w := sarah.get("/j/" + sarah.share())
	wantStatus(t, w, 303)
	headerIs(t, w, "Location", "/")
}

func TestAForgedJoinCookieGrantsNothing(t *testing.T) {
	a := newApp(t)
	sarah, tom, mallory := a.client(), a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	mallory.jar["join"] = &http.Cookie{Name: "join", Value: "not-a-signed-value"}
	mallory.jar["__Host-joined"] = &http.Cookie{Name: "__Host-joined", Value: "1.2.e30.AAAA"}
	mallory.post("/j/"+code+"/line/"+a.userID("Tom")+"/remove", nil)
	if len(a.items()) != 1 {
		t.Fatal("a forged cookie removed a line")
	}
}

// ---- the joined cookie --------------------------------------------------------

// A Python join cookie: itsdangerous 2.2.0's URLSafeSerializer(pySecret,
// salt="join").dumps({"o": {"1.1700000000": "g_pythonjoiner"}, "l": "PACU",
// "s": {"1.1700000000": "pyguest"}}), which itsdangerous compresses.
const pyJoin = ".eJyrVspXsqpWMtQzNDeAAiUrpfT4gsqSjPy8rPzMvNQipVodpRygaICjc6iSjlIxFg0FlemlqcUlSrW1AIXzFog.4oQ1nO5o3nqN8T-s5eNL_0CH8H4"

func TestAPythonJoinCookieKeepsTheJoinersLines(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	// The order, its guest and the line as the Python app left them for a
	// device that joined before the move.
	created := time.Unix(1700000000, 0)
	a.exec(`UPDATE grouporder SET id = 1, created_at = ?`, store.At(created))
	a.exec(`INSERT INTO user (id, display_name, created_at, created_by, one_off, last_active_at) VALUES ('pyguest', 'Tom', ?, ?, 1, ?)`,
		store.Now(), a.userID("Sarah"), store.Now())
	a.exec(`INSERT INTO saveddrink (user_id, base_id, temp, strength, sweetener, own_cup, updated_at) VALUES ('pyguest', 'latte', 'hot', 'regular', 'none', 0, ?)`, store.Now())
	a.exec(`INSERT INTO orderitem (order_id, target_user_id, added_at, joined_by, location, drink_fixed) VALUES (1, 'pyguest', ?, 'g_pythonjoiner', 'PACU', 0)`, store.Now())
	tom := a.client()
	tom.jar["join"] = &http.Cookie{Name: "join", Value: pyJoin}
	page := T(tom.get("/j/" + code))
	wantIn(t, page, "Your drink is in Sarah's order.", "Remove my drink", "Change my drink", "Save this as my usual drink")
	// Reading never writes; the first change writes the kit's cookie with
	// everything the Python one held.
	if c := tom.jar["__Host-joined"]; c != nil {
		t.Fatal("a page view wrote the joined cookie")
	}
	moved := T(tom.post("/j/"+code+"/line/pyguest/location", form("location", "Tearoom")))
	wantIn(t, moved, "Deliver to Tearoom", "Remove my drink")
	if tom.jar["__Host-joined"] == nil {
		t.Fatal("the change wrote no joined cookie")
	}
	delete(tom.jar, "join")
	wantIn(t, T(tom.get("/j/"+code)), "Remove my drink", "Deliver to Tearoom")
}

func TestAJoinCookieForAnEarlierOrderWithTheSameIDIsIgnored(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	// pyJoin names order 1 created at another time.
	a.exec(`UPDATE grouporder SET id = 1`)
	tom.jar["join"] = &http.Cookie{Name: "join", Value: pyJoin}
	r := T(tom.get("/j/" + code))
	wantIn(t, r, "Your name:")
	wantNotIn(t, r, "has removed your drink")
}

func TestJoinedCookieKeepsTheLastTenOrdersInOrder(t *testing.T) {
	var c joinedCookie
	for i := range 12 {
		c.setOrder(string(rune('a'+i)), "g")
	}
	c.setOrder("c", "again") // an update keeps its place
	c.setSelf("b", "x")
	c.setSelf("k", "y")
	b, err := c.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"o":{"c":"again","d":"g","e":"g","f":"g","g":"g","h":"g","i":"g","j":"g","k":"g","l":"g"},"l":null,"s":{"k":"y"}}`
	if string(b) != want {
		t.Fatalf("%s", b)
	}
	var back joinedCookie
	if err := back.UnmarshalJSON(b); err != nil || len(back.keys) != 10 || back.keys[0] != "c" {
		t.Fatalf("%v %v", err, back.keys)
	}
}

// ---- the buyer's side and the page's details -------------------------------------

func TestAnOrderWideLocationReplacesTheFieldPage(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share("location", "Seminar room 2", "name", "Tuesday education meeting")
	r := T(tom.get("/j/" + code))
	wantIn(t, r, "Tuesday education meeting", "Pick up from Seminar room 2")
	wantNotIn(t, r, `name="location"`)
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte", "location", "Elsewhere"))
	if a.items()[0].Location != nil {
		t.Fatal("the line has its own location")
	}
}

func TestLocationsAreSuggestedByUse(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	for n, place := range []string{"Tearoom", "tearoom", "PACU"} {
		a.client().post("/j/"+code+"/guest", form("display_name", "G"+string(rune('0'+n)), "base_id", "latte", "location", place))
	}
	r := T(a.client().get("/j/" + code))
	if strings.Index(r, ">tearoom<") > strings.Index(r, ">PACU<") || !strings.Contains(r, ">tearoom<") {
		t.Fatal("places out of order")
	}
}

func TestTheJoinPageOffersARetryMessageWhenOffline(t *testing.T) {
	a := newApp(t)
	sarah, priya := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	priya.onboard("Priya", "base_id", "latte")
	r := T(priya.get("/j/" + sarah.share()))
	wantIn(t, r, "Your drink has not been added, because the server could not be reached. Please try again.",
		`x-on:htmx:send-error="goneOffline"`)
}

// ---- live updates ------------------------------------------------------------------

func TestTheJoinersPageFollowsTheBuyer(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	url := pollOf(t, T(tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))))
	wantStatus(t, tom.get(url, hx...), 204)
	sarah.post("/order/joins/close", nil)
	closed := T(tom.get(url, hx...))
	wantIn(t, closed, "Sarah has locked the order. Your drink is in it.")
	wantNotIn(t, closed, "<html")
	sarah.post("/order/remove/"+a.userID("Tom"), nil)
	removed := T(tom.get(pollOf(t, closed), hx...))
	wantIn(t, removed, "Sarah has removed your drink from the order.")
	wantNotIn(t, removed, "/j/"+code+"?v=")
}

func TestAJoinerTypingIsNeverPolledOver(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	url := pollOf(t, T(tom.get("/j/"+code)))
	a.client().post("/j/"+code+"/guest", form("display_name", "Ann", "base_id", "latte"))
	wantStatus(t, tom.get(url, hx...), 204)
	sarah.post("/order/joins/close", nil)
	closed := T(tom.get(url, hx...))
	wantIn(t, closed, "Sarah's order is closed to new drinks.")
	wantNotIn(t, closed, "Your name:")
	sarah.post("/order/joins/extend", nil)
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	wantNotIn(t, T(tom.get("/j/"+code+"?mode=colleague")), "/j/"+code+"?v=")
}

func TestAJoinerOnAFullOrderSeesItReopen(t *testing.T) {
	a := newApp(t)
	sarah, tom, late := a.client(), a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share("max_drinks", "2")
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	full := T(late.get("/j/" + code))
	wantIn(t, full, "reached its limit of two drinks")
	sarah.post("/order/remove/"+a.userID("Tom"), nil)
	wantIn(t, T(late.get(pollOf(t, full), hx...)), "Your name:")
}

func TestOrderedReachesTheJoiner(t *testing.T) {
	a := newApp(t)
	sarah, tom, late := a.client(), a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	url := pollOf(t, T(tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))))
	sarah.post("/order/status", form("status", "ordered", "message", "About ten minutes, there's a queue."))
	polled := T(tom.get(url, hx...))
	wantIn(t, polled, "<title>Ordered · Sarah's order</title>", "Sarah has ordered your drink.",
		"Message from Sarah:", "About ten minutes")
	wantNotIn(t, polled, "Remove my drink", "Change where to deliver")
	tom.post("/j/"+code+"/line/"+a.userID("Tom")+"/remove", nil)
	if len(a.items()) != 1 {
		t.Fatal("a locked line was removed")
	}
	wantIn(t, T(late.get("/j/"+code)), "closed to new drinks")
	sarah.post("/order/status", form("status", "on_the_way"))
	onWay := T(tom.get("/j/" + code))
	wantIn(t, onWay, "Sarah is bringing the drinks back.", "<title>On the way · Sarah's order</title>")
	wantNotIn(t, onWay, "Message from Sarah:")
}

func TestReadyTellsJoinersThenFinishes(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte", "location", "Theatre 3"))
	sarah.post("/order/status", form("status", "ready", "message", "On the bench in the tearoom."))
	ready := T(tom.get("/j/" + code))
	wantIn(t, ready, "<title>Ready · Sarah's order</title>", "Your drink is ready.", "On the bench in the tearoom.",
		"Theatre 3", "latte")
	wantNotIn(t, ready, "/j/"+code+"?v=")
	a.clock.advance(90 * time.Minute)
	wantIn(t, T(tom.get("/j/"+code)), "Sarah's order has finished.")
	wantStatus(t, a.client().get("/j/"+code), 404)
}

func TestReplacingTheCodeKeepsJoinersOnTheirPage(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	url := pollOf(t, T(tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))))
	sarah.post("/order/code/replace", nil)
	polled := tom.get(url, hx...)
	wantStatus(t, polled, 200)
	wantIn(t, T(polled), "Your drink is in Sarah's order.")
	wantNotIn(t, T(polled), "/j/"+code+"?v=")
	wantStatus(t, a.client().get("/j/"+code), 404)
	sarah.post("/order/clear", nil)
	wantIn(t, T(tom.get("/j/"+code)), "Sarah has cancelled the order.")
}

func TestSomeoneElsesMistypedCodesNeverBlockAJoiner(t *testing.T) {
	a := newApp(t)
	sarah, tom, typo := a.client(), a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	for range 12 {
		typo.get("/j/BBBBBB")
	}
	wantStatus(t, typo.get("/j/"+code), 429)
	wantStatus(t, typo.get("/join?code="+code), 429)
	wantStatus(t, tom.get("/j/"+code), 200)
	wantStatus(t, tom.get("/join?code="+code), 303)
}

func TestAGuestsColleagueStaysTheColleaguesAfterTheGuestLeaves(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	tom.post("/j/"+code+"/guest", form("display_name", "Ben", "base_id", "piccolo", "mode", "colleague"))
	r := T(tom.post("/j/"+code+"/line/"+a.userID("Tom")+"/remove", nil))
	wantIn(t, r, "Ben's drink is in Sarah's order.", "Collect from Sarah")
	r = T(tom.get("/j/" + code))
	wantIn(t, r, "Remove Ben's drink")
	wantNotIn(t, r, "Remove my drink")
	wantNotIn(t, T(tom.post("/j/"+code+"/line/"+a.userID("Ben")+"/remove", nil)), "Your drink has been removed")
}

func TestJoinersAreToldWhenTheBuyerDeletesThemselves(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	sarah.post("/me/delete", nil)
	r := tom.get("/j/" + code)
	wantStatus(t, r, 200)
	wantIn(t, T(r), "has cancelled the order. Your drink has not been ordered.")
}

func TestAJoinerInAFullOrderIsNotToldItIsClosed(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share("max_drinks", "2")
	r := T(tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte")))
	wantIn(t, r, "Taking orders until", "Sarah's order has reached its limit of drinks. Your drink is still in the order.")
	wantNotIn(t, strings.ToLower(r), "closed to new drinks")
}

func TestSomeoneAddedFromTheRosterIsToldWhenTheBuyerCancels(t *testing.T) {
	a := newApp(t)
	sarah, priya := a.client(), a.client()
	priya.onboard("Priya", "base_id", "latte")
	sarah.onboard("Sarah", "base_id", "flat_white")
	sarah.post("/order/add/"+a.userID("Priya"), nil)
	code := sarah.share()
	wantIn(t, T(priya.get("/j/"+code)), "Sarah has already added your usual drink")
	sarah.post("/order/clear", nil)
	wantIn(t, T(priya.get("/j/"+code)), "Sarah has cancelled the order. Your drink has not been ordered.")
}

// ---- the guest form's joiner id ------------------------------------------------------

var joinerToken = regexp.MustCompile(`name="joiner" value="([^"]+)"`)

func TestAGuestSubmittingTwiceAddsOneDrinkPage(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	r := T(tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte")))
	wantIn(t, r, "Your drink is in Sarah's order.", "Remove my drink")
	if len(a.items()) != 1 {
		t.Fatal("two lines")
	}
}

func TestAGuestDoubleTappingBeforeTheCookieArrivesAddsOneDrink(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	m := joinerToken.FindStringSubmatch(tom.get("/j/" + code).Body.String())
	if m == nil {
		t.Fatal("no joiner token")
	}
	f := form("display_name", "Tom", "base_id", "latte", "joiner", m[1])
	tom.post("/j/"+code+"/guest", f)
	saved := tom.jar
	tom.jar = map[string]*http.Cookie{}
	tom.post("/j/"+code+"/guest", f)
	tom.jar = saved
	if len(a.items()) != 1 {
		t.Fatal("two lines")
	}
	wantIn(t, T(tom.get("/j/"+code)), "Remove my drink")
}

func TestAForgedJoinerTokenIsIgnored(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte", "joiner", "g_forged"))
	if *a.items()[0].JoinedBy == "g_forged" {
		t.Fatal("the forged token was used")
	}
}

// ---- public join links -------------------------------------------------------------

func TestAFinishedOrderAnswersOnlyDevicesThatJoinedIt(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	sarah.post("/order/clear", nil)
	joined := tom.get("/j/" + code)
	other := a.client().get("/j/" + code)
	wantStatus(t, joined, 200)
	wantIn(t, T(joined), "Sarah")
	wantStatus(t, other, 404)
	wantNotIn(t, T(other), "Sarah")
}

func TestAJoinLinkNeverGivesAnAppIdentity(t *testing.T) {
	a := newApp(t)
	sarah := a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	// Without the gateway's roles, as Caddy passes /j/ from anywhere.
	h := a.h
	for _, w := range []interface{ Result() *http.Response }{
		request(h, "GET", "/j/"+code, false),
		request(h, "GET", "/j/"+code, false, &http.Cookie{Name: "coffee_id", Value: pyIdentity}),
	} {
		for _, c := range w.Result().Cookies() {
			if strings.Contains(c.Name, "coffee") {
				t.Fatalf("a join link set %s", c.Name)
			}
		}
	}
	tom := a.client()
	tom.get("/j/" + code)
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	tom.get("/j/" + code)
	for name := range tom.jar {
		if strings.Contains(name, "coffee") {
			t.Fatalf("the joiner holds %s", name)
		}
	}
}

var previewTag = regexp.MustCompile(`<meta (?:property|name)="((?:og|twitter):[^"]+)" content="([^"]*)"`)

func preview(page string) map[string]string {
	head, _, _ := strings.Cut(page, "</head>")
	out := map[string]string{}
	for _, m := range previewTag.FindAllStringSubmatch(head, -1) {
		out[m[1]] = m[2]
	}
	return out
}

func TestAJoinLinkPreviewsTheInvitationWhileItTakesDrinks(t *testing.T) {
	a := newApp(t)
	sarah, bot := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	open := preview(T(bot.get("/j/" + code)))
	sarah.post("/order/joins/close", nil)
	locked := preview(T(bot.get("/j/" + code)))
	unknown := preview(T(bot.get("/j/ZZZZZZ")))
	if open["og:title"] != "Add your drink to Sarah's order" || open["twitter:card"] != "summary_large_image" ||
		!regexp.MustCompile(`^Sarah is ordering coffee\. You can add your drink here until \d+:\d\d [ap]m( on \w+ \d+ \w+)?$`).MatchString(open["og:description"]) ||
		!strings.HasPrefix(open["og:image"], origin+"/static/img/share-card.png") {
		t.Fatalf("%v", open)
	}
	for _, tags := range []map[string]string{locked, unknown} {
		if tags["og:image"] != "" || tags["og:description"] != "" || !strings.HasPrefix(tags["og:title"], "caffeine") {
			t.Fatalf("%v", tags)
		}
	}
}

// ---- a guest keeping their drink as their usual ----------------------------------------

func TestAGuestCanSaveTheirDrinkAsTheirUsual(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	page := tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "long_black"))
	wantIn(t, page.Body.String(), `<a class="stats-teaser join-save-usual" href="/join/save/`+code+`">`, "Save this as my usual drink")
	r := tom.get("/join/save/" + code)
	wantStatus(t, r, 303)
	headerIs(t, r, "Location", "/")
	wantIn(t, T(tom.get("/")), "Tom")
	if a.savedBase(a.userID("Tom")) != "long_black" {
		t.Fatal("not saved")
	}
	wantNotIn(t, tom.get("/j/"+code).Body.String(), "Save this as my usual drink")
	headerIs(t, tom.get("/join/save/"+code), "Location", "/")
	n := 0
	for _, it := range a.items() {
		if it.JoinedBy != nil {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d joined lines", n)
	}
}

func takenNameSetup(a *testApp) (sarah, tom *client, code string) {
	sarah, tom, old := a.client(), a.client(), a.client()
	old.onboard("Tom", "base_id", "flat_white")
	sarah.onboard("Sarah", "base_id", "flat_white")
	code = sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "tom", "base_id", "long_black"))
	return sarah, tom, code
}

func TestATakenNameShowsTheDrinkThatWouldBeReplaced(t *testing.T) {
	a := newApp(t)
	_, tom, code := takenNameSetup(a)
	r := tom.get("/join/save/" + code)
	wantStatus(t, r, 200)
	wantIn(t, T(r), "<h1>Tom is already on the list.</h1>", `<s class="person-card-old">flat white</s>`, "long black",
		"I am Tom, so replace the drink</button>", `value="tom"`, "Back to the order")
}

func TestIAmTomReplacesTheExistingPersonsDrink(t *testing.T) {
	a := newApp(t)
	_, tom, code := takenNameSetup(a)
	r := tom.post("/join/save/"+code+"/claim", nil)
	wantStatus(t, r, 303)
	headerIs(t, r, "Location", "/")
	wantIn(t, T(tom.get("/")), "Hi, Tom")
	if a.savedBase(a.userID("Tom")) != "long_black" {
		t.Fatal("the drink was not replaced")
	}
}

func TestADifferentTomSavesUnderAnotherName(t *testing.T) {
	a := newApp(t)
	_, tom, code := takenNameSetup(a)
	taken := tom.post("/join/save/"+code+"/new", form("display_name", "TOM"))
	wantStatus(t, taken, 422)
	wantIn(t, T(taken), "That name is already on the list.")
	empty := tom.post("/join/save/"+code+"/new", form("display_name", " "))
	wantStatus(t, empty, 422)
	wantIn(t, T(empty), "Please enter your name.")
	headerIs(t, tom.post("/join/save/"+code+"/new", form("display_name", "Tom B")), "Location", "/")
	wantIn(t, T(tom.get("/")), "Hi, Tom B")
	if a.userID("Tom") == a.userID("Tom B") {
		t.Fatal("same person")
	}
}

func TestAMatchingDrinkOnlyAsksWhoYouAre(t *testing.T) {
	a := newApp(t)
	sarah, tom, old := a.client(), a.client(), a.client()
	old.onboard("Tom", "base_id", "long_black")
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "long_black"))
	page := T(tom.get("/join/save/" + code))
	wantIn(t, page, "I am Tom</button>")
	wantNotIn(t, page, "<s ", "→")
}

func TestSavingAUsualNeedsAGuestLineOnThisDevice(t *testing.T) {
	a := newApp(t)
	sarah, stranger := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	r := stranger.get("/join/save/" + code)
	wantStatus(t, r, 303)
	headerIs(t, r, "Location", "/")
	wantStatus(t, stranger.get("/join/save/BKTWQV"), 303)
	if n := a.count(`SELECT count(*) FROM user WHERE display_name IS NOT NULL`); n != 1 {
		t.Fatalf("%d named people", n)
	}
}

// ---- changing drinks ------------------------------------------------------------------

func TestAGuestChangesTheirOwnDrinkPage(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	page := T(tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte")))
	wantIn(t, page, "Change my drink")
	wantNotIn(t, page, "Change to a one-off drink")
	wantIn(t, T(tom.get("/j/"+code+"?mode=change")), "Change to this drink")
	r := T(tom.post("/j/"+code+"/one-off", form("mode", "change", "base_id", "long_black")))
	wantIn(t, r, "long black")
	wantNotIn(t, r, "Change to my usual drink")
	if a.savedBase(a.userID("Tom")) != "long_black" {
		t.Fatal("not changed")
	}
	wantIn(t, T(sarah.get("/")), "long black")
}

func TestTheDeliveryFormCanBeCancelled(t *testing.T) {
	a := newApp(t)
	sarah, tom := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	page := T(tom.get("/j/" + code + "?mode=location&line=" + a.userID("Tom")))
	rest := after(t, page, "Save where to deliver</button>")
	wantIn(t, rest, `hx-get="/j/`+code+`"`, ">Cancel</button>")
}

func TestAJoinerChangesAColleaguesDrink(t *testing.T) {
	a := newApp(t)
	sarah, tom, other := a.client(), a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	code := sarah.share()
	tom.post("/j/"+code+"/guest", form("display_name", "Tom", "base_id", "latte"))
	page := T(tom.post("/j/"+code+"/guest", form("display_name", "Ben", "base_id", "piccolo", "mode", "colleague")))
	wantIn(t, page, "Change Ben's drink")
	ben := a.userID("Ben")
	wantIn(t, T(tom.get("/j/"+code+"?mode=change&line="+ben)), "<strong>Ben's drink</strong>", `name="line"`)
	tom.post("/j/"+code+"/one-off", form("mode", "change", "line", ben, "base_id", "long_black"))
	other.post("/j/"+code+"/one-off", form("mode", "change", "line", ben, "base_id", "espresso"))
	if a.savedBase(ben) != "long_black" || a.savedBase(a.userID("Tom")) != "latte" {
		t.Fatal("wrong drinks")
	}
}

func TestAJoinerNamesTheirOwnDrink(t *testing.T) {
	a := newApp(t)
	sarah, priya := a.client(), a.client()
	sarah.onboard("Sarah", "base_id", "flat_white")
	priya.onboard("Priya", "base_id", "other", "drink_name", "Lemon, lime and bitters")
	code := sarah.share()
	blank := priya.post("/j/"+code+"/one-off", form("base_id", "other", "drink_name", "", "mode", "oneoff"))
	wantStatus(t, blank, 422)
	wantIn(t, T(blank), "Enter the name of the drink.")
	priya.post("/j/"+code+"/usual", nil)
	sarah.post("/order/joins/close", nil)
	priya.post("/me/drink", form("base_id", "other", "drink_name", "Kombucha"))
	till := after(t, T(sarah.get("/")), `id="till-summary"`)
	till, _, _ = strings.Cut(till, "</textarea>")
	wantIn(t, till, "1x Lemon, lime and bitters")
	wantNotIn(t, till, "Kombucha")
}
