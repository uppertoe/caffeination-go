package web

import (
	"crypto/sha1"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"

	"github.com/uppertoe/vps-app-kit/access"
	"github.com/uppertoe/vps-app-kit/router"
	"github.com/uppertoe/vps-app-kit/secure"

	"github.com/uppertoe/caffeination-go/internal/joining"
	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/orders"
	"github.com/uppertoe/caffeination-go/internal/sharing"
	"github.com/uppertoe/caffeination-go/internal/store"
)

// The joiner's pages (join_page.py): /join to type a code, /j/<code> to add
// a drink and follow the order, and /join/save/<code> for a guest to keep
// their drink as their usual. States J0 to J18 in the join-by-code plan.
//
// Every form on /j/<code> posts back to a route here and gets the page body
// (#join-body) back, so the joiner never leaves the page. The rules live in
// package joining; this file decides which state to show and renders it.

// joinLinks is the access level of /j/: a colleague taps a link shared in a
// group chat, on a phone off the hospital network. The pages read the
// identity cookie but never issue one.
var joinLinks = access.Public("join links for a shared coffee order; the code admits a colleague to that one live order only")

func (s *Server) joinRoutes(rt *router.Router) {
	rt.HandleFunc("GET /join", member, s.joinEntry)
	// Behind the gateway, unlike /j/, so that only staff join the roster.
	// The join link itself never gives an app identity.
	rt.HandleFunc("GET /join/save/{code}", member, s.joinSaveUsual)
	rt.HandleFunc("POST /join/save/{code}/claim", member, s.joinSaveClaim)
	rt.HandleFunc("POST /join/save/{code}/new", member, s.joinSaveNew)

	rt.HandleFunc("GET /j/{code}", joinLinks, s.joinOrder)
	rt.HandleFunc("POST /j/{code}/usual", joinLinks, s.joinUsual)
	rt.HandleFunc("POST /j/{code}/one-off", joinLinks, s.joinOneOff)
	rt.HandleFunc("POST /j/{code}/guest", joinLinks, s.joinGuest)
	rt.HandleFunc("POST /j/{code}/line/{target_id}/location", joinLinks, s.joinLineLocation)
	rt.HandleFunc("POST /j/{code}/line/{target_id}/usual", joinLinks, s.joinLineUsual)
	rt.HandleFunc("POST /j/{code}/line/{target_id}/remove", joinLinks, s.joinLineRemove)
}

// joinModes are the page's modes, from ?mode= or a refused form.
var joinModes = map[string]bool{"usual": true, "oneoff": true, "guest": true, "new_usual": true,
	"colleague": true, "change": true, "location": true}

var statusTitles = map[string]string{store.StatusOrdered: "Ordered", store.StatusOnTheWay: "On the way",
	store.StatusReady: "Ready", store.StatusCancelled: "Cancelled"}

// joinRefusals are the messages for a refused join shown on its own form;
// other refusals (closed, full, finished, already in) show as the page's
// state.
var joinRefusals = map[string]string{
	"joiner_max": "Each person can add up to two drinks.",
	"no_drink":   "Please choose a drink.",
}

// upper is Jinja's upper filter, for the code as typed.
func init() { addFunc("upper", strings.ToUpper) }

func isHX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

// lastQuery is a query parameter as Starlette reads it: the last value
// sent, and whether it was sent at all.
func lastQuery(r *http.Request, name string) (string, bool) {
	vs, ok := r.URL.Query()[name]
	if !ok || len(vs) == 0 {
		return "", false
	}
	return vs[len(vs)-1], true
}

// clientKey is the address the code attempts are counted against.
func clientKey(r *http.Request) string { return secure.ClientAddr(r).String() }

// seeOther redirects as Starlette's RedirectResponse does: no body.
func seeOther(w http.ResponseWriter, to string) {
	w.Header().Set("Location", to)
	w.WriteHeader(http.StatusSeeOther)
}

// ---- the page's data ----------------------------------------------------------

// joinPage is what the joiner's templates show: the code form (State entry,
// unknown or limited) or an order.
type joinPage struct {
	PageTitle string
	State     string
	Typed     string // the code as typed, on the code form
	IsPartial bool

	Mode          string
	Error         string
	Form          menu.Form
	Code          string
	JoinPath      string
	OwnerName     string
	Possessive    string
	OrderName     *string
	OrderLocation *string
	Until         string
	UntilShort    string
	Invite        string
	OGImage       string
	Count         int
	MaxDrinks     int
	DefaultCap    bool
	Me            *store.User
	UsualLine     string
	Lines         []joinLine
	ChangeLine    *joinLine
	QueryLine     string
	Editable      bool
	Accepting     bool
	Full          bool
	RemovedNote   bool
	JoinerMax     bool
	Suggestions   []string
	LastLocation  string
	JoinerToken   string
	Live          bool
	LiveVersion   string
	Status        string
	StatusMessage *string
	Builder       *drinkForm
}

// joinLine is one of the joiner's lines.
type joinLine struct {
	TargetID     string
	Name         *string
	Drink        string
	Location     *string
	IsSelf       bool
	Guest        bool
	OneOffDrink  bool
	AddedByBuyer bool
}

// NameText is the line's person's name.
func (l joinLine) NameText() string {
	if l.Name == nil {
		return "None"
	}
	return *l.Name
}

// HasLocation reports a location to deliver to.
func (l joinLine) HasLocation() bool { return l.Location != nil && *l.Location != "" }

// SelfLine is the joiner's own line, or nil.
func (p *joinPage) SelfLine() *joinLine {
	for i := range p.Lines {
		if p.Lines[i].IsSelf {
			return &p.Lines[i]
		}
	}
	return nil
}

// Several reports more than one line, for "your drinks".
func (p *joinPage) Several() bool { return len(p.Lines) > 1 }

// OneDrink reports a cap of one, for "drink" in the singular.
func (p *joinPage) OneDrink() bool { return p.MaxDrinks == 1 }

// LocationValue is the location field's value: as submitted on a refused
// form, otherwise the location this device last gave.
func (p *joinPage) LocationValue() string {
	if v, ok := p.Form["location"]; ok {
		return v
	}
	return p.LastLocation
}

// HasOrderLocation reports an order-wide location, which replaces the field.
func (p *joinPage) HasOrderLocation() bool { return p.OrderLocation != nil && *p.OrderLocation != "" }

// Preview reports whether the page carries the link's preview: only while
// the order takes drinks.
func (p *joinPage) Preview() bool { return p.Accepting && p.Invite != "" }

// version is a fingerprint of what the joiner's page shows, so that a poll
// that finds nothing new swaps nothing (join_page.py _version). On the
// landing page, where the joiner may be filling in a form, only a change of
// state counts.
func (p *joinPage) version() string {
	var facts pyTuple
	if p.State == "landing" {
		facts = pyTuple{"landing", p.Accepting, p.JoinPath}
	} else {
		lines := make([]any, len(p.Lines))
		for i, l := range p.Lines {
			lines[i] = pyDict{{"target_id", l.TargetID}, {"name", l.Name}, {"drink", l.Drink},
				{"location", l.Location}, {"is_self", l.IsSelf}, {"guest", l.Guest},
				{"one_off_drink", l.OneOffDrink}, {"added_by_buyer", l.AddedByBuyer}}
		}
		facts = pyTuple{p.State, lines, p.Count, p.MaxDrinks, p.Until, p.Accepting, p.Editable,
			p.OrderLocation, p.JoinerMax, p.Status, p.StatusMessage, p.OrderName, p.OwnerName, p.JoinPath}
	}
	sum := sha1.Sum([]byte(pyRepr(facts)))
	return hex.EncodeToString(sum[:])[:12]
}

// ---- /join: typing a code (J0 to J2) ------------------------------------------

// joinCodePage answers with the code form: the page, the page's body for
// htmx, or the home page's dialog.
func (s *Server) joinCodePage(w http.ResponseWriter, r *http.Request, state, typed string, status int, dialog bool) {
	p := &joinPage{PageTitle: "Join an order", State: state, Typed: typed}
	switch {
	case dialog:
		s.renderPartial(w, r, status, "_join_dialog.html", p)
	case isHX(r):
		s.renderPartial(w, r, status, "_join_body.html", p)
	default:
		s.render(w, r, status, page{Name: "join.html", Data: p})
	}
}

func (s *Server) joinEntry(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	code, _ := lastQuery(r, "code")
	dialogFlag, _ := lastQuery(r, "dialog")
	// dialog=1: the home page's join dialog, which wants the dialog back
	// and, for a code that matches, an HX-Redirect rather than a 303.
	inDialog := dialogFlag == "1" && isHX(r)
	if code == "" {
		s.joinCodePage(w, r, "entry", "", http.StatusOK, inDialog)
		return
	}
	key := clientKey(r)
	normal := sharing.NormaliseCode(code)
	shown := code
	known := s.readJoined(r).known()
	var o *store.Order
	if normal != "" {
		shown = sharing.FormatCode(normal)
		var err error
		if o, err = joining.FindOrderByCode(ctx, s.store.DB(), normal, s.now(), known); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	// As in loadJoin: a device that joined this order is never refused.
	if s.attempts.Blocked(key) && (o == nil || !known[joining.OrderKey(o)]) {
		s.joinCodePage(w, r, "limited", shown, http.StatusTooManyRequests, inDialog)
		return
	}
	if o == nil {
		s.attempts.Miss(key)
		s.joinCodePage(w, r, "unknown", shown, http.StatusNotFound, inDialog)
		return
	}
	if inDialog {
		w.Header().Set("HX-Redirect", sharing.JoinPath(normal))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		return
	}
	seeOther(w, sharing.JoinPath(normal))
}

// ---- /j/<code>: the order -------------------------------------------------------

// joinIdentity is the visitor's own named person, or nil. The device's
// identity cookie is read but never written here.
func (s *Server) joinIdentity(r *http.Request) (*store.User, error) {
	u, found, err := s.readUser(r)
	if err != nil || !found || u.DisplayName == nil || u.OneOff {
		return nil, err
	}
	return &u, nil
}

// joinState is the order a join page is about, who is looking, and what
// their device remembers.
type joinState struct {
	order  *store.Order
	joiner joining.Joiner
	cookie *joinedCookie
}

// loadJoin finds the order for the path's code (join_page.py _load). ok is
// false when it has already answered: an unknown code, too many tries, or
// the buyer on their own link.
func (s *Server) loadJoin(w http.ResponseWriter, r *http.Request) (*joinState, bool) {
	ctx := r.Context()
	code := r.PathValue("code")
	key := clientKey(r)
	normal := sharing.NormaliseCode(code)
	shown := code
	cookie := s.readJoined(r)
	known := cookie.known()
	var o *store.Order
	if normal != "" {
		shown = sharing.FormatCode(normal)
		var err error
		if o, err = joining.FindOrderByCode(ctx, s.store.DB(), normal, s.now(), known); err != nil {
			s.fail(w, r, err)
			return nil, false
		}
	}
	// The limit is per address, and a department shares one address on the
	// hospital network, so a device that has joined this order is never
	// refused because someone else mistyped a code.
	if s.attempts.Blocked(key) && (o == nil || !known[joining.OrderKey(o)]) {
		s.joinCodePage(w, r, "limited", shown, http.StatusTooManyRequests, false)
		return nil, false
	}
	if o == nil {
		s.attempts.Miss(key)
		s.joinCodePage(w, r, "unknown", shown, http.StatusNotFound, false)
		return nil, false
	}
	user, err := s.joinIdentity(r)
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	if user != nil && user.ID == o.OwnerID {
		// J17: the buyer's own page for this order.
		home := "/"
		if o.Kind != store.KindEveryday {
			home = "/orders/" + strconv.FormatInt(o.ID, 10)
		}
		seeOther(w, home)
		return nil, false
	}
	j := joining.Joiner{User: user, JoinerID: cookie.JoinerFor(o), SelfID: cookie.SelfFor(o)}
	return &joinState{order: o, joiner: j, cookie: cookie}, true
}

// pageOpts are how a join page is shown.
type pageOpts struct {
	mode        string
	err         string
	status      int
	form        menu.Form
	pollVersion *string
	removedNote bool
	// write sets the joined cookie, after a change.
	write bool
}

// joinPageFor answers with the joiner's page for the order (join_page.py
// _page).
func (s *Server) joinPageFor(w http.ResponseWriter, r *http.Request, js *joinState, opts pageOpts) {
	ctx := r.Context()
	db := s.store.DB()
	now := s.now()
	o, j, cookie := js.order, js.joiner, js.cookie
	if opts.status == 0 {
		opts.status = http.StatusOK
	}
	owner, found, err := store.GetUser(ctx, db, o.OwnerID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ownerName := "The buyer"
	if found && owner.DisplayName != nil && *owner.DisplayName != "" {
		ownerName = *owner.DisplayName
	}
	lines, err := joining.OwnLines(ctx, db, o, j)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	key := joining.OrderKey(o)
	// J16: the buyer added this person from the roster. The device
	// remembers the order, so that they are told if it is cancelled (J15).
	_, inCookie := cookie.Orders[key]
	remember := j.User != nil && len(lines) > 0 && store.IsLive(o.Status) && !inCookie
	if remember {
		cookie.setOrder(key, j.User.ID)
	}
	count, err := joining.DrinkCount(ctx, db, o)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	state := joining.State(o, count, now)
	var usual *store.SavedDrink
	if j.User != nil {
		if usual, err = store.GetSavedDrink(ctx, db, j.User.ID); err != nil {
			s.fail(w, r, err)
			return
		}
	}

	recent := joining.RecentlyClosed(o, now)
	var pageState string
	switch {
	case state == joining.Finished:
		// For an hour, someone with a drink in the order is told how it
		// ended (J13, J15); after that, and for everyone else, J7.
		switch {
		case o.Status == store.StatusReady && len(lines) > 0 && recent:
			pageState = "ready"
		case o.Status == store.StatusCancelled && j.JoinerID != "" && recent:
			pageState = "cancelled"
		default:
			pageState = "finished"
		}
	case len(lines) > 0:
		pageState = "joined"
	case j.JoinerID != "":
		pageState = "removed" // J14: the buyer removed what this device added
	case state == joining.Closed || state == joining.Full:
		pageState = state
	default:
		pageState = "landing"
	}

	mode := opts.mode
	if !joinModes[mode] {
		mode = ""
	}
	if pageState == "landing" && mode != "usual" && mode != "oneoff" && mode != "guest" && mode != "new_usual" {
		switch {
		case j.User == nil:
			mode = "guest"
		case usual == nil:
			mode = "new_usual"
		default:
			mode = "usual"
		}
	}
	if pageState == "landing" && j.User == nil && mode != "guest" {
		mode = "guest"
	}

	location := func(l joining.OwnLine) *string {
		if o.Location != nil && *o.Location != "" {
			return o.Location
		}
		return l.Item.Location
	}
	p := &joinPage{}
	addedHere := 0
	for _, l := range lines {
		p.Lines = append(p.Lines, joinLine{
			TargetID: l.Item.TargetUserID, Name: l.Person.DisplayName, Drink: orders.LineFor(l.Drink),
			Location: location(l), IsSelf: l.IsSelf, Guest: l.Person.OneOff,
			OneOffDrink: l.Item.BaseID != nil && !l.Item.DrinkFixed, AddedByBuyer: l.Item.JoinedBy == nil,
		})
		if l.Item.JoinedBy != nil {
			addedHere++
		}
	}
	builder := usual
	// "Change Ben's drink": a guest this device added for a colleague.
	if mode == "change" {
		wanted, _ := lastQuery(r, "line")
		if wanted == "" {
			wanted = opts.form["line"]
		}
		for i, l := range lines {
			if wanted != "" && l.Item.TargetUserID == wanted && !l.IsSelf && l.Person.OneOff {
				p.ChangeLine = &p.Lines[i]
				builder = savedOf(l.Drink)
				break
			}
		}
		if p.ChangeLine == nil && len(lines) > 0 && lines[0].IsSelf {
			builder = savedOf(lines[0].Drink)
		}
	}
	// The tab title leads with the status, so that a joiner with the page
	// in a background tab sees it change.
	title := ownerName + "'s order"
	titleStatus := ""
	if pageState == "joined" {
		titleStatus = statusTitles[o.Status]
	} else if pageState == "ready" || pageState == "cancelled" {
		titleStatus = statusTitles[pageState]
	}
	if titleStatus != "" {
		title = titleStatus + " · " + title
	}

	p.PageTitle, p.State, p.Mode, p.Error, p.Form = title, pageState, mode, opts.err, opts.form
	p.IsPartial = isHX(r)
	p.Builder = newDrinkForm(builder, opts.form)
	p.Status = o.Status
	if o.Status != store.StatusCancelled {
		p.StatusMessage = o.StatusMessage
	}
	p.Code = "None"
	if o.Code != nil {
		p.Code = *o.Code
		if *o.Code != "" {
			p.JoinPath = sharing.JoinPath(*o.Code)
		}
	}
	p.OwnerName, p.Possessive = ownerName, ownerName+"'s"
	p.OrderName, p.OrderLocation = o.Name, o.Location
	if !o.JoinsCloseAt.IsZero() {
		p.Until = sharing.FormatUntil(o.JoinsCloseAt.Time, now, s.tz)
		p.UntilShort = sharing.FormatTime(o.JoinsCloseAt.Time, now, s.tz)
		// The link's preview (join.html), in the words the buyer copied.
		p.Invite = sharing.Invitation(ownerName, o.Name, p.Until)
	}
	p.OGImage = s.cfg.PublicURL + s.static.URL("img/share-card.png")
	p.Count, p.MaxDrinks = count, o.MaxDrinks
	p.DefaultCap = o.MaxDrinks == sharing.DefaultMaxDrinks
	p.Me = j.User
	// Python printed None for someone with no usual who asks for it.
	p.UsualLine = "None"
	if usual != nil {
		p.UsualLine = orders.LineFor(&usual.Drink)
	}
	p.QueryLine, _ = lastQuery(r, "line")
	p.Editable = joining.LinesEditable(o, now)
	p.Accepting = state == joining.Accepting
	p.Full = state == joining.Full
	p.RemovedNote = opts.removedNote
	p.JoinerMax = addedHere >= joining.JoinerMax
	if p.Suggestions, err = joining.SuggestedPlaces(ctx, db, now); err != nil {
		s.fail(w, r, err)
		return
	}
	if cookie.Location != nil {
		p.LastLocation = *cookie.Location
	}
	// The guest form's joiner id, for a device that has none yet.
	if j.Key() == "" {
		p.JoinerToken = s.joinerToken(joining.NewJoinerID())
	}
	// Polled only where nothing is being typed: the joiner's own lines, or
	// a closed or full order that may open up again.
	p.Live = store.IsLive(o.Status) && (pageState == "landing" ||
		((mode == "" || mode == "usual") && (pageState == "joined" || pageState == "closed" || pageState == "full")))
	p.LiveVersion = p.version()

	if remember || opts.write {
		s.writeJoined(w, r, cookie)
	}
	if opts.pollVersion != nil && *opts.pollVersion == p.LiveVersion {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if isHX(r) {
		s.renderPartial(w, r, opts.status, "_join_body.html", p)
		return
	}
	s.render(w, r, opts.status, page{Name: "join.html", Data: p})
}

// savedOf is a line's drink as the drink builder starts from it.
func savedOf(d *store.Drink) *store.SavedDrink {
	if d == nil {
		return nil
	}
	return &store.SavedDrink{Drink: *d}
}

func (s *Server) joinOrder(w http.ResponseWriter, r *http.Request) {
	js, ok := s.loadJoin(w, r)
	if !ok {
		return
	}
	mode, _ := lastQuery(r, "mode")
	opts := pageOpts{mode: mode}
	if v, ok := lastQuery(r, "v"); ok {
		opts.pollVersion = &v
	}
	s.joinPageFor(w, r, js, opts)
}

// afterChange answers a change: the device remembers the order (and the
// location it gave), and the page shows the result.
func (s *Server) afterChange(w http.ResponseWriter, r *http.Request, js *joinState, location *string, remember bool) {
	if location != nil {
		js.cookie.Location = location
	}
	if key := js.joiner.Key(); remember && key != "" {
		js.cookie.setOrder(joining.OrderKey(js.order), key)
	}
	s.joinPageFor(w, r, js, pageOpts{write: true})
}

// refused shows a refused join: on its form, or as the page's state.
func (s *Server) refused(w http.ResponseWriter, r *http.Request, js *joinState, err error, mode string, form menu.Form) {
	reason, ok := joining.RefusedReason(err)
	if !ok {
		s.fail(w, r, err)
		return
	}
	if msg, own := joinRefusals[reason]; own {
		s.joinPageFor(w, r, js, pageOpts{mode: mode, err: msg, status: http.StatusConflict, form: form})
		return
	}
	// Closed, full, finished or already in: the page shows which.
	s.joinPageFor(w, r, js, pageOpts{status: http.StatusConflict})
}

// badDrink shows the form again with the drink's error.
func (s *Server) badDrink(w http.ResponseWriter, r *http.Request, js *joinState, mode string, form menu.Form) {
	s.joinPageFor(w, r, js, pageOpts{mode: mode, err: menu.DrinkError(form, "Please choose a drink."),
		status: http.StatusUnprocessableEntity, form: form})
}

func (s *Server) joinUsual(w http.ResponseWriter, r *http.Request) {
	js, ok := s.loadJoin(w, r)
	if !ok {
		return
	}
	form := postForm(r)
	if js.joiner.User == nil {
		s.joinPageFor(w, r, js, pageOpts{})
		return
	}
	location := joining.CleanLocation(form["location"])
	if err := joining.JoinAsSelf(r.Context(), s.store.DB(), js.order, *js.joiner.User, location, nil, false, s.now()); err != nil {
		s.refused(w, r, js, err, "usual", form)
		return
	}
	s.afterChange(w, r, js, location, true)
}

// joinOneOff is the joiner's own drink from the builder: a one-off, or
// saved as their usual. It also swaps an existing line of theirs to a
// one-off, and changes a guest's drink.
func (s *Server) joinOneOff(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	db := s.store.DB()
	js, ok := s.loadJoin(w, r)
	if !ok {
		return
	}
	form := postForm(r)
	drink, valid := menu.Normalize(form["base_id"], form)
	mode := form["mode"]
	if mode == "" {
		mode = "oneoff"
	}
	j := js.joiner
	if colleague := form["line"]; mode == "change" && colleague != "" {
		// "Change Ben's drink": a guest this device added for a colleague.
		if !valid {
			s.badDrink(w, r, js, mode, form)
			return
		}
		if _, err := joining.SetGuestDrink(ctx, db, js.order, j, colleague, drink, s.now()); err != nil {
			s.fail(w, r, err)
			return
		}
		s.afterChange(w, r, js, nil, true)
		return
	}
	if j.User == nil {
		// A guest changing their own drink ("Change my drink").
		if mode != "change" || j.SelfID == "" {
			s.joinPageFor(w, r, js, pageOpts{})
			return
		}
		if !valid {
			s.badDrink(w, r, js, mode, form)
			return
		}
		if _, err := joining.SetGuestDrink(ctx, db, js.order, j, j.SelfID, drink, s.now()); err != nil {
			s.fail(w, r, err)
			return
		}
		s.afterChange(w, r, js, nil, true)
		return
	}
	if !valid {
		s.badDrink(w, r, js, mode, form)
		return
	}
	location := joining.CleanLocation(form["location"])
	lines, err := joining.OwnLines(ctx, db, js.order, j)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, l := range lines {
		if l.IsSelf {
			if _, err := joining.SetLineDrink(ctx, db, js.order, j, j.User.ID, &drink, s.now()); err != nil {
				s.fail(w, r, err)
				return
			}
			s.afterChange(w, r, js, nil, true)
			return
		}
	}
	err = joining.JoinAsSelf(ctx, db, js.order, *j.User, location, &drink, form["save_usual"] == "1", s.now())
	if err != nil {
		s.refused(w, r, js, err, mode, form)
		return
	}
	s.afterChange(w, r, js, location, true)
}

// joinGuest adds a guest's drink, or a drink for a colleague: a named
// one-off person.
func (s *Server) joinGuest(w http.ResponseWriter, r *http.Request) {
	js, ok := s.loadJoin(w, r)
	if !ok {
		return
	}
	form := postForm(r)
	mode := form["mode"]
	if mode == "" {
		mode = "guest"
	}
	name := menu.JoinWords(form["display_name"])
	if name == "" {
		msg := "Please enter your name."
		if mode == "colleague" {
			msg = "Please enter your colleague's name."
		}
		s.joinPageFor(w, r, js, pageOpts{mode: mode, err: msg, status: http.StatusUnprocessableEntity, form: form})
		return
	}
	drink, valid := menu.Normalize(form["base_id"], form)
	if !valid {
		s.badDrink(w, r, js, mode, form)
		return
	}
	if js.joiner.Key() == "" {
		// A device with no joiner id yet uses the one its form was given.
		id := s.readJoinerToken(form["joiner"])
		if id == "" {
			id = joining.NewJoinerID()
		}
		js.joiner = joining.Joiner{JoinerID: id}
	}
	location := joining.CleanLocation(form["location"])
	guest, err := joining.JoinAsGuest(r.Context(), s.store.DB(), js.order, js.joiner.Key(), name, drink, location, s.now())
	if err != nil {
		s.refused(w, r, js, err, mode, form)
		return
	}
	if mode == "guest" && js.joiner.User == nil {
		// The guest's own drink, as distinct from one for a colleague.
		js.cookie.setSelf(joining.OrderKey(js.order), guest.ID)
		js.joiner = joining.Joiner{JoinerID: js.joiner.JoinerID, SelfID: guest.ID}
	}
	s.afterChange(w, r, js, location, true)
}

func (s *Server) joinLineLocation(w http.ResponseWriter, r *http.Request) {
	js, ok := s.loadJoin(w, r)
	if !ok {
		return
	}
	location := joining.CleanLocation(postForm(r)["location"])
	if _, err := joining.SetLineLocation(r.Context(), s.store.DB(), js.order, js.joiner, r.PathValue("target_id"), location, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	s.afterChange(w, r, js, location, false)
}

func (s *Server) joinLineUsual(w http.ResponseWriter, r *http.Request) {
	js, ok := s.loadJoin(w, r)
	if !ok {
		return
	}
	if _, err := joining.SetLineDrink(r.Context(), s.store.DB(), js.order, js.joiner, r.PathValue("target_id"), nil, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	s.joinPageFor(w, r, js, pageOpts{})
}

func (s *Server) joinLineRemove(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	db := s.store.DB()
	js, ok := s.loadJoin(w, r)
	if !ok {
		return
	}
	target := r.PathValue("target_id")
	before, err := joining.OwnLines(ctx, db, js.order, js.joiner)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	own := false
	for _, l := range before {
		if l.IsSelf && l.Item.TargetUserID == target {
			own = true
		}
	}
	removed, err := joining.RemoveLine(ctx, db, js.order, js.joiner, target, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	key := joining.OrderKey(js.order)
	if target == js.joiner.SelfID {
		delete(js.cookie.Selves, key)
		js.joiner.SelfID = ""
	}
	after, err := joining.OwnLines(ctx, db, js.order, js.joiner)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(after) == 0 {
		// Nothing left from this device: back to the landing page, not
		// "the buyer removed your drink".
		js.cookie.dropOrder(key)
		js.joiner = joining.Joiner{User: js.joiner.User}
	}
	s.joinPageFor(w, r, js, pageOpts{removedNote: removed && own, write: true})
}

// ---- /join/save/<code>: a guest keeps their drink as their usual ---------------

// savingGuest is this device's own guest in the order and their drink, or
// nil; nil too once the device is signed in.
func (s *Server) savingGuest(r *http.Request) (*store.User, *store.SavedDrink, error) {
	ctx := r.Context()
	db := s.store.DB()
	if me, err := s.joinIdentity(r); err != nil || me != nil {
		return nil, nil, err
	}
	normal := sharing.NormaliseCode(r.PathValue("code"))
	if normal == "" {
		return nil, nil, nil
	}
	cookie := s.readJoined(r)
	o, err := joining.FindOrderByCode(ctx, db, normal, s.now(), cookie.known())
	if err != nil || o == nil {
		return nil, nil, err
	}
	selfID := cookie.SelfFor(o)
	if selfID == "" {
		return nil, nil, nil
	}
	guest, found, err := store.GetUser(ctx, db, selfID)
	if err != nil || !found || !guest.OneOff || guest.DisplayName == nil || *guest.DisplayName == "" {
		return nil, nil, err
	}
	drink, err := store.GetSavedDrink(ctx, db, selfID)
	if err != nil || drink == nil {
		return nil, nil, err
	}
	return &guest, drink, nil
}

// saveAs makes the guest's drink person's usual and signs the device in as
// them. As in the Python app only the ordered options are copied: a
// person's own notes stay theirs.
func (s *Server) saveAs(w http.ResponseWriter, r *http.Request, person store.User, drink *store.SavedDrink) {
	ctx := r.Context()
	db := s.store.DB()
	existing, err := store.GetSavedDrink(ctx, db, person.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	c := drink.Choice()
	c.Notes = nil
	if existing != nil {
		c.Notes = existing.Notes
	}
	if err := store.UpsertSavedDrink(ctx, db, person.ID, c, nil, store.At(s.now())); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.setIdentity(w, person.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	seeOther(w, "/")
}

// createNamed makes a new roster person (users.py create_named_user).
func (s *Server) createNamed(r *http.Request, name string) (store.User, error) {
	now := store.At(s.now())
	u := store.User{ID: store.NewID(), DisplayName: &name, CreatedAt: now, LastActiveAt: now}
	return u, store.CreateUser(r.Context(), s.store.DB(), u)
}

// joinSaveData is the page for a guest whose name is already on the
// roster: the existing person's drink and the guest's side by side.
type joinSaveData struct {
	PageTitle string
	Code      string
	Name      string
	OldDrink  string
	NewDrink  string
	Same      bool
	Typed     string
	Error     string
}

func (s *Server) nameTaken(w http.ResponseWriter, r *http.Request, guest *store.User, drink *store.SavedDrink, existing store.User, typed *string, errMsg string, status int) {
	theirs, err := store.GetSavedDrink(r.Context(), s.store.DB(), existing.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := &joinSaveData{PageTitle: "Save your usual drink", Code: r.PathValue("code"), Name: existing.Name(),
		NewDrink: orders.LineFor(&drink.Drink), Typed: guest.Name(), Error: errMsg}
	if typed != nil {
		d.Typed = *typed
	}
	if theirs != nil {
		d.OldDrink = orders.LineFor(&theirs.Drink)
		d.Same = sameOrdered(theirs.Drink, drink.Drink)
	}
	s.render(w, r, status, page{Name: "join_save.html", Data: d})
}

// sameOrdered reports two drinks the same in every option a drink change
// records (drinks.py HISTORY_FIELDS).
func sameOrdered(a, b store.Drink) bool {
	return a.BaseID == b.BaseID && a.Temp == b.Temp && eqStr(a.Size, b.Size) && eqStr(a.Milk, b.Milk) &&
		a.Strength == b.Strength && a.Sweetener == b.Sweetener && eqStr(a.Length, b.Length) &&
		eqInt(a.Shots, b.Shots) && a.OwnCup == b.OwnCup && eqStr(a.DrinkName, b.DrinkName)
}

func eqStr(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
func eqInt(a, b *int) bool    { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func (s *Server) joinSaveUsual(w http.ResponseWriter, r *http.Request) {
	guest, drink, err := s.savingGuest(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if guest == nil {
		seeOther(w, "/")
		return
	}
	existing, found, err := store.FindUserByDisplayName(r.Context(), s.store.DB(), guest.Name())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if found {
		s.nameTaken(w, r, guest, drink, existing, nil, "", http.StatusOK)
		return
	}
	person, err := s.createNamed(r, guest.Name())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.saveAs(w, r, person, drink)
}

// joinSaveClaim is "I am Tom": this device becomes the roster's Tom, whose
// usual drink becomes the guest's. The old drink stays in the drink history.
func (s *Server) joinSaveClaim(w http.ResponseWriter, r *http.Request) {
	guest, drink, err := s.savingGuest(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if guest == nil {
		seeOther(w, "/")
		return
	}
	existing, found, err := store.FindUserByDisplayName(r.Context(), s.store.DB(), guest.Name())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !found {
		if existing, err = s.createNamed(r, guest.Name()); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.saveAs(w, r, existing, drink)
}

func (s *Server) joinSaveNew(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	db := s.store.DB()
	guest, drink, err := s.savingGuest(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if guest == nil {
		seeOther(w, "/")
		return
	}
	typed := menu.Prefix(menu.Strip(postForm(r)["display_name"]), 40)
	existing, found, err := store.FindUserByDisplayName(ctx, db, guest.Name())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	taken := false
	if typed != "" {
		if _, taken, err = store.FindUserByDisplayName(ctx, db, typed); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if typed == "" || taken {
		if !found { // the guest's own name came free meanwhile
			seeOther(w, "/join/save/"+r.PathValue("code"))
			return
		}
		msg := "That name is already on the list."
		if typed == "" {
			msg = "Please enter your name."
		}
		s.nameTaken(w, r, guest, drink, existing, &typed, msg, http.StatusUnprocessableEntity)
		return
	}
	person, err := s.createNamed(r, typed)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.saveAs(w, r, person, drink)
}
