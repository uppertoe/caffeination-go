package web

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"net/url"
	"strconv"
	"time"

	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/orders"
	"github.com/uppertoe/caffeination-go/internal/sharing"
	"github.com/uppertoe/caffeination-go/internal/stats"
	"github.com/uppertoe/caffeination-go/internal/store"
)

// orderPage is what the order section's templates show: the order itself
// (order_routes.py order_section_ctx), the flags its partials are included
// with, and, on a whole page, the rest of the dashboard or the advance
// order's page.
type orderPage struct {
	User           store.User
	Rows           []orders.Row
	SelfExcluded   bool
	Roster         []orders.RosterEntry
	RosterInactive []orders.RosterEntry
	TillLines      []string
	DrinkCount     int
	Share          *sharing.View
	CodeJoins      []codeJoin
	RowGroups      []rowGroup
	Live           bool
	OrderID        *int64
	Order          *store.Order
	OB, OQ         string
	Advance        []advanceEntry
	Reminders      []advanceEntry
	LiveVersion    string
	// Joined is how many people (not drinks) joined by code.
	Joined   int
	JoinURL  string
	JoinHost string
	QR       *qrDrawing

	// Flags, set as Jinja's {% with %} did.
	OOB, SideOOB, Frozen bool
	Completed            bool
	ReadyNow             bool
	ReadyMessage         string
	ClosingError         string
	ClosingValue         string
	Entry                *orders.RosterEntry
	EntryInactive        bool

	// The dashboard's other parts.
	Saved     *store.SavedDrink
	TillLine  string
	NewPerson *drinkForm
	Headline  *stats.Headline
	// The advance order's page.
	OrderTitle      string
	ShareClosesText string
}

type codeJoin struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Drink string `json:"drink"`
}

type rowGroup struct {
	Label string
	Rows  []orders.Row
}

type advanceEntry struct {
	ID    int64
	Share *sharing.View
}

// qrDrawing is the join link's QR code as the template draws it.
type qrDrawing struct {
	Width int
	Path  string
}

// AdvanceName is the advance order's name on its own page, or "".
func (p *orderPage) AdvanceName() string {
	if p.OrderID != nil && p.Order != nil && p.Order.Name != nil {
		return *p.Order.Name
	}
	return ""
}

// OrderIDValue is the advance order's id, or 0.
func (p *orderPage) OrderIDValue() int64 {
	if p.OrderID == nil {
		return 0
	}
	return *p.OrderID
}

// RosterNames are the roster's names in lower case, for the filter.
func (p *orderPage) RosterNames() []string { return lowerNames(p.Roster) }

// InactiveNames are the inactive group's names in lower case.
func (p *orderPage) InactiveNames() []string { return lowerNames(p.RosterInactive) }

func lowerNames(entries []orders.RosterEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = menu.Lower(e.DisplayName)
	}
	return out
}

// gone reports an advance order that is no longer live.
func (p *orderPage) gone() bool { return p.OrderID != nil && p.Order == nil }

func orderBase(orderID *int64) string {
	if orderID == nil {
		return "/order"
	}
	return "/orders/" + strconv.FormatInt(*orderID, 10)
}

func orderQuery(orderID *int64) string {
	if orderID == nil {
		return ""
	}
	return "?order=" + strconv.FormatInt(*orderID, 10)
}

// parseOrderID reads an order id as order_routes.py parse_order_id does:
// nil for nothing or anything that is not a number.
func parseOrderID(raw string) *int64 {
	if raw == "" {
		return nil
	}
	n, ok := menu.Int(raw)
	if !ok {
		return nil
	}
	id := int64(n)
	return &id
}

// orderSection loads the order section's context (order_section_ctx).
func (s *Server) orderSection(ctx context.Context, user store.User, orderID *int64) (*orderPage, error) {
	now := s.now()
	v, err := orders.Load(ctx, s.store.DB(), user, orderID, now)
	if err != nil {
		return nil, err
	}
	p := &orderPage{User: user, Rows: v.Rows, Roster: v.Roster, RosterInactive: v.RosterInactive,
		Order: v.Order, OrderID: orderID, OB: orderBase(orderID), OQ: orderQuery(orderID)}
	p.SelfExcluded = v.SelfExcluded && v.OwnerDrink != nil
	p.TillLines = orders.TillSummary(v.Rows)
	byCode := 0
	joiners := map[string]bool{}
	for _, r := range v.Rows {
		if r.Drink != nil {
			p.DrinkCount++
		}
		if r.ViaCode {
			byCode++
			joiners[*r.JoinedBy] = true
			name := r.User.Name()
			if r.User.DisplayName == nil {
				name = "A colleague"
			}
			p.CodeJoins = append(p.CodeJoins, codeJoin{r.User.ID, name, r.Line})
		}
	}
	p.Joined = len(joiners)
	if p.CodeJoins == nil {
		p.CodeJoins = []codeJoin{}
	}
	ownerName := user.Name()
	if ownerName == "" {
		ownerName = "The buyer"
	}
	p.Share = sharing.ShareView(v.Order, p.DrinkCount, byCode, ownerName, now, s.tz)
	for _, a := range v.Advance {
		o := a.Order
		if sv := sharing.ShareView(&o, a.DrinkCount, 0, ownerName, now, s.tz); sv != nil {
			e := advanceEntry{o.ID, sv}
			p.Advance = append(p.Advance, e)
			if sv.Closed && !sv.Placed() {
				p.Reminders = append(p.Reminders, e)
			}
		}
	}
	p.RowGroups = rowGroups(v.Rows, p.Share)
	p.Live = p.Share != nil && v.Order != nil && v.Order.Status == store.StatusOpen
	if p.Share != nil {
		p.JoinURL = s.cfg.PublicURL + p.Share.JoinPath
		if u, err := url.Parse(s.cfg.PublicURL); err == nil {
			p.JoinHost = u.Host
		}
		if qr, err := sharing.EncodeQR(p.JoinURL); err == nil {
			p.QR = &qrDrawing{Width: qr.Size() + 4, Path: qr.SVGPath(2)}
		}
	}
	p.LiveVersion = liveVersion(p)
	return p, nil
}

// rowGroups groups the rows by location for the delivery run when a shared
// order has drinks going to different places; otherwise one unlabelled
// group. Drinks collected from the buyer are listed last.
func rowGroups(rows []orders.Row, share *sharing.View) []rowGroup {
	anyLocation := false
	for _, r := range rows {
		if r.Location != nil && *r.Location != "" {
			anyLocation = true
		}
	}
	if share == nil || share.Location != nil || !anyLocation {
		return []rowGroup{{Rows: rows}}
	}
	var groups []rowGroup
	index := map[string]int{}
	var collected []orders.Row
	hasCollected := false
	for _, r := range rows {
		if r.Location == nil {
			collected = append(collected, r)
			hasCollected = true
			continue
		}
		i, ok := index[*r.Location]
		if !ok {
			i = len(groups)
			index[*r.Location] = i
			groups = append(groups, rowGroup{Label: *r.Location})
		}
		groups[i].Rows = append(groups[i].Rows, r)
	}
	// A location typed as "" is a group without a label, which Python drops.
	var out []rowGroup
	for _, g := range groups {
		if g.Label != "" {
			out = append(out, g)
		}
	}
	if hasCollected {
		out = append(out, rowGroup{Label: "Collected from you", Rows: collected})
	}
	return out
}

// liveVersion is the fingerprint of what the buyer's live parts show, so
// that a poll that finds nothing new swaps nothing (_live_version).
func liveVersion(p *orderPage) string {
	rows := make([]any, len(p.Rows))
	for i, r := range p.Rows {
		rows[i] = pyTuple{r.User.ID, r.User.DisplayName, r.Line, r.Location, r.ViaCode, r.OneOffDrink}
	}
	var share any = pyNone{}
	if sh := p.Share; sh != nil {
		share = pyTuple{sh.Code, sh.ClosesLabel, sh.Closed, sh.Full, sh.DrinkCount, sh.MaxDrinks, sh.ByCode,
			sh.Location, sh.Name, sh.Status, sh.StatusLabel, sh.StatusMessage}
	}
	facts := pyTuple{p.TillLines, rows, p.SelfExcluded, share}
	if p.TillLines == nil {
		facts[0] = []string{}
	}
	sum := sha1.Sum([]byte(pyRepr(facts)))
	return hex.EncodeToString(sum[:])[:12]
}

// drinkForm is the drink builder: starting from a saved drink, or showing
// a refused form again. The same struct serves the new person form and the
// person editor.
type drinkForm struct {
	Initial initialDrink
	Error   string

	// The new person form.
	Open            bool
	SubmittedName   string
	SubmittedOneOff bool
	OrderID         *int64
	Existing        map[string]existingPerson
	// The person editor.
	Person *store.User
	OB, OQ string
}

// AddBase is where the new person form adds a person already on the list.
func (f *drinkForm) AddBase() string { return orderBase(f.OrderID) }

// Drinks is the menu.
func (f *drinkForm) Drinks() []menu.Drink { return menu.Drinks() }

// MilkOptions, StrengthOptions and SweetenerOptions are the options' labels.
func (f *drinkForm) MilkOptions() menu.Labels      { return menu.MilkLabels }
func (f *drinkForm) StrengthOptions() menu.Labels  { return menu.StrengthLabels }
func (f *drinkForm) SweetenerOptions() menu.Labels { return menu.SweetenerLabels }

// WithoutNotes is false: only the statistics page leaves the notes out.
func (f *drinkForm) WithoutNotes() bool { return false }

type existingPerson struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Drink string `json:"drink"`
}

// initialDrink is the drink form's starting state.
type initialDrink struct {
	BaseID    string `json:"baseId"`
	Temp      string `json:"temp"`
	Size      string `json:"size"`
	Milk      string `json:"milk"`
	Strength  string `json:"strength"`
	Sweetener string `json:"sweetener"`
	Length    string `json:"length"`
	Notes     string `json:"notes"`
	DrinkName string `json:"-"`
	Shots     *int   `json:"-"`
	OwnCup    bool   `json:"-"`
}

// SingleShot and DoubleShot are which shots radio starts checked.
func (i initialDrink) SingleShot() bool { return i.Shots == nil || *i.Shots == 1 || *i.Shots == 0 }
func (i initialDrink) DoubleShot() bool { return i.Shots != nil && *i.Shots == 2 }

// newDrinkForm is the drink builder's context (main.py _drink_form_ctx),
// from a saved drink; submitted is a refused form being shown again, which
// keeps the chosen drink.
func newDrinkForm(saved *store.SavedDrink, submitted menu.Form) *drinkForm {
	in := initialDrink{BaseID: menu.Drinks()[0].ID, Temp: "hot", Size: "small", Milk: "full_cream",
		Strength: "regular", Sweetener: "none", Length: "short"}
	if saved != nil {
		in.BaseID, in.Temp, in.Strength, in.Sweetener = saved.BaseID, saved.Temp, saved.Strength, saved.Sweetener
		if saved.Size != nil && *saved.Size != "" {
			in.Size = *saved.Size
		}
		if saved.Milk != nil && *saved.Milk != "" {
			in.Milk = *saved.Milk
		}
		if saved.Length != nil && *saved.Length != "" {
			in.Length = *saved.Length
		}
		in.Shots, in.OwnCup = saved.Shots, saved.OwnCup
		if saved.Notes != nil {
			in.Notes = *saved.Notes
		}
		if saved.DrinkName != nil {
			in.DrinkName = *saved.DrinkName
		}
	}
	if submitted != nil {
		if _, ok := menu.Get(submitted["base_id"]); ok {
			in.BaseID = submitted["base_id"]
			in.DrinkName = submitted["drink_name"]
		}
	}
	// The template's own defaults, for values a saved drink left empty.
	for _, f := range []*string{&in.Temp, &in.Strength, &in.Sweetener} {
		if *f == "" {
			switch f {
			case &in.Temp:
				*f = "hot"
			case &in.Strength:
				*f = "regular"
			default:
				*f = "none"
			}
		}
	}
	return &drinkForm{Initial: in}
}

// newPersonForm is the "Add someone" form (main.py _new_person_ctx), with
// every taken name for the check as the name is typed.
func (s *Server) newPersonForm(ctx context.Context, submitted menu.Form) (*drinkForm, error) {
	f := newDrinkForm(nil, submitted)
	named, err := store.NamedUsersWithLines(ctx, s.store.DB())
	if err != nil {
		return nil, err
	}
	f.Existing = map[string]existingPerson{}
	for _, u := range named {
		f.Existing[menu.Lower(u.DisplayName)] = existingPerson{u.ID, u.DisplayName, u.DrinkLine}
	}
	return f, nil
}

// shareForm is the sharing form, blank or as submitted
// (order_routes.py share_form_ctx).
type shareForm struct {
	Advance   bool
	When      string
	ClosesAt  string
	Min, Max  string
	Name      string
	Location  string
	MaxDrinks int
	Error     string
}

func (s *Server) newShareForm(form menu.Form, errMsg string, advance bool) *shareForm {
	now := s.now()
	when := "soon"
	if advance || form["when"] == "chosen" {
		when = "chosen"
	}
	ahead := time.Hour
	if advance {
		ahead = 24 * time.Hour
	}
	closes := form["closes_at"]
	if closes == "" {
		closes = sharing.LocalInputValue(sharing.NextQuarterHour(now.Add(ahead)), s.tz)
	}
	maxDrinks := strconv.Itoa(sharing.DefaultMaxDrinks)
	if v, ok := form["max_drinks"]; ok {
		maxDrinks = v
	}
	return &shareForm{Advance: advance, When: when, ClosesAt: closes,
		Min: sharing.LocalInputValue(now, s.tz), Max: sharing.LocalInputValue(now.Add(sharing.MaxAhead), s.tz),
		Name: form["name"], Location: form["location"], MaxDrinks: sharing.ClampMaxDrinks(maxDrinks), Error: errMsg}
}
