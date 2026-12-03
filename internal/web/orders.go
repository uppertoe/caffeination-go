package web

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/uppertoe/vps-app-kit/router"

	"github.com/uppertoe/caffeination-go/internal/joining"
	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/orders"
	"github.com/uppertoe/caffeination-go/internal/sharing"
	"github.com/uppertoe/caffeination-go/internal/store"
)

// orderRoutes registers the buyer's order: the everyday order on the home
// page (/order/...) and advance orders on their own pages
// (/orders/{order_id}/...), with the owner's sharing controls
// (order_routes.py). Most handlers serve both; under /order there is no
// order id.
func (s *Server) orderRoutes(rt *router.Router) {
	both := func(method, suffix string, h http.HandlerFunc) {
		rt.HandleFunc(method+" /order"+suffix, member, h)
		rt.HandleFunc(method+" /orders/{order_id}"+suffix, member, h)
	}
	rt.HandleFunc("GET /orders/new", member, s.planForm)
	rt.HandleFunc("POST /orders", member, s.planSubmit)
	rt.HandleFunc("GET /orders/{order_id}", member, s.advancePage)
	rt.HandleFunc("GET /order", member, s.orderSectionPage)
	both("POST", "/add/{target_id}", s.orderAdd)
	both("POST", "/remove/{target_id}", s.orderRemove)
	rt.HandleFunc("GET /orders/{order_id}/delete", member, s.advanceDeleteConfirm)
	both("POST", "/clear", s.orderClear)
	both("GET", "/live", s.orderLive)
	both("GET", "/share/panel", s.sharePanel)
	rt.HandleFunc("POST /order/share", member, s.shareSubmit)
	rt.HandleFunc("POST /order/share/stop", member, s.shareStop)
	both("POST", "/joins/extend", s.sharedOrderAction(func(r *http.Request, tx store.DBTX, o *store.Order, f menu.Form) error {
		return sharing.ExtendJoins(r.Context(), tx, o, s.now())
	}))
	both("POST", "/joins/close", s.sharedOrderAction(func(r *http.Request, tx store.DBTX, o *store.Order, f menu.Form) error {
		return sharing.CloseJoins(r.Context(), tx, o, s.now())
	}))
	both("POST", "/code/replace", s.sharedOrderAction(func(r *http.Request, tx store.DBTX, o *store.Order, f menu.Form) error {
		return sharing.ReplaceCode(r.Context(), tx, o)
	}))
	both("POST", "/cap", s.sharedOrderAction(func(r *http.Request, tx store.DBTX, o *store.Order, f menu.Form) error {
		return sharing.SetMaxDrinks(r.Context(), tx, o, f["max_drinks"])
	}))
	both("POST", "/closing", s.sharedOrderAction(func(r *http.Request, tx store.DBTX, o *store.Order, f menu.Form) error {
		return sharing.SetClosingTime(r.Context(), tx, o, f["closes_at"], s.now(), s.tz)
	}))
	both("POST", "/location", s.sharedOrderActionTo("_share_place_done.html", func(r *http.Request, tx store.DBTX, o *store.Order, f menu.Form) error {
		return sharing.SetLocation(r.Context(), tx, o, f["location"])
	}))
	both("POST", "/status", s.orderStatus)
}

// pathOrderID is the advance order's id from the path, or nil under /order.
// ok is false for an id that is not a number.
func pathOrderID(r *http.Request) (*int64, bool) {
	raw := r.PathValue("order_id")
	if raw == "" {
		return nil, true
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil, false
	}
	return &n, true
}

// badOrderID answers an order id that is not a number as FastAPI's
// validation did.
func badOrderID(w http.ResponseWriter, raw string) {
	type detail struct {
		Type  string   `json:"type"`
		Loc   []string `json:"loc"`
		Msg   string   `json:"msg"`
		Input string   `json:"input"`
	}
	body, _ := json.Marshal(struct {
		Detail []detail `json:"detail"`
	}{[]detail{{"int_parsing", []string{"path", "order_id"},
		"Input should be a valid integer, unable to parse string as an integer", raw}}})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnprocessableEntity)
	_, _ = w.Write(body)
}

// orderRequest reads the person and the order id that every order handler
// needs; false when it has already answered.
func (s *Server) orderRequest(w http.ResponseWriter, r *http.Request) (store.User, *int64, bool) {
	orderID, ok := pathOrderID(r)
	if !ok {
		badOrderID(w, r.PathValue("order_id"))
		return store.User{}, nil, false
	}
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return store.User{}, nil, false
	}
	return u, orderID, true
}

// renderSection answers with the order section, or home if the advance
// order has gone.
func (s *Server) renderSection(w http.ResponseWriter, r *http.Request, u store.User, orderID *int64, status int, adjust func(*orderPage)) {
	p, err := s.orderSection(r.Context(), u, orderID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if p.gone() {
		goneResponse(w, r)
		return
	}
	if adjust != nil {
		adjust(p)
	}
	s.renderPartial(w, r, status, "_order_section.html", p)
}

func (s *Server) shareDialog(w http.ResponseWriter, r *http.Request, f *shareForm, status int) {
	s.renderPartial(w, r, status, "_share_dialog.html", f)
}

func (s *Server) planForm(w http.ResponseWriter, r *http.Request) {
	if _, err := s.currentUser(w, r); err != nil {
		s.fail(w, r, err)
		return
	}
	s.shareDialog(w, r, s.newShareForm(menu.Form{}, "", true), http.StatusOK)
}

// planSubmit creates an advance order and goes to its page.
func (s *Server) planSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	form := postForm(r)
	now := s.now()
	if menu.JoinWords(form["name"]) == "" {
		s.shareDialog(w, r, s.newShareForm(form, "Please enter a name for the order.", true), http.StatusUnprocessableEntity)
		return
	}
	closes, err := sharing.ParseClosingTime(form["closes_at"], now, s.tz, false)
	if msg, refused := sharing.IsError(err); refused {
		s.shareDialog(w, r, s.newShareForm(form, msg, true), http.StatusUnprocessableEntity)
		return
	}
	o := &store.Order{OwnerID: u.ID, Kind: store.KindAdvance, Status: store.StatusOpen, CreatedAt: store.At(now),
		MaxDrinks: store.DefaultMaxDrinks}
	name, location := form["name"], form["location"]
	settings := sharing.Settings{ClosesAt: closes, Name: &name, Location: &location, MaxDrinks: maxDrinksField(form)}
	err = store.InTx(ctx, s.store.DB(), func(tx *sql.Tx) error {
		if err := store.InsertOrder(ctx, tx, o); err != nil {
			return err
		}
		return sharing.Share(ctx, tx, o, settings, now)
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("HX-Redirect", "/orders/"+strconv.FormatInt(o.ID, 10))
	w.WriteHeader(http.StatusNoContent)
}

// maxDrinksField is the cap as submitted, or the default when it was not.
func maxDrinksField(form menu.Form) string {
	if v, ok := form["max_drinks"]; ok {
		return v
	}
	return strconv.Itoa(sharing.DefaultMaxDrinks)
}

// advancePage is an advance order's own page or, for htmx, its order
// section.
func (s *Server) advancePage(w http.ResponseWriter, r *http.Request) {
	u, orderID, ok := s.orderRequest(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	p, err := s.orderSection(ctx, u, orderID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if p.gone() {
		goneResponse(w, r)
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		s.renderPartial(w, r, http.StatusOK, "_order_section.html", p)
		return
	}
	if p.NewPerson, err = s.newPersonForm(ctx, nil); err != nil {
		s.fail(w, r, err)
		return
	}
	p.NewPerson.OrderID = orderID
	p.OrderTitle = "Advance order"
	if p.Share != nil {
		if p.Share.Name != nil && *p.Share.Name != "" {
			p.OrderTitle = *p.Share.Name
		}
		p.ShareClosesText = "Closes " + p.Share.ClosesLabel
		if p.Share.Closed {
			p.ShareClosesText = "Locked"
		}
	}
	s.render(w, r, http.StatusOK, page{Name: "order_page.html", HTMLClass: "is-advance", Data: p})
}

// orderSectionPage re-renders the everyday order section, as Cancel does.
func (s *Server) orderSectionPage(w http.ResponseWriter, r *http.Request) {
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderSection(w, r, u, nil, http.StatusOK, nil)
}

// changeResponse answers an add or a remove: from a roster row, that row in
// its new state with the order list and till summary out of band; from
// "Your order" (?from=list), all of them out of band; otherwise the whole
// section.
func (s *Server) changeResponse(w http.ResponseWriter, r *http.Request, u store.User, targetID string, orderID *int64) {
	p, err := s.orderSection(r.Context(), u, orderID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if p.gone() {
		goneResponse(w, r)
		return
	}
	oob := *p
	oob.OOB = true
	for _, group := range []struct {
		entries  []orders.RosterEntry
		inactive bool
	}{{p.Roster, false}, {p.RosterInactive, true}} {
		for i := range group.entries {
			if group.entries[i].ID == targetID {
				oob.Entry, oob.EntryInactive = &group.entries[i], group.inactive
			}
		}
	}
	if r.URL.Query().Get("from") == "list" {
		s.renderPartial(w, r, http.StatusOK, "_order_list_change.html", &oob)
		return
	}
	if oob.Entry != nil && r.Header.Get("HX-Target") == "roster-"+targetID {
		s.renderPartial(w, r, http.StatusOK, "_roster_toggle.html", &oob)
		return
	}
	s.renderPartial(w, r, http.StatusOK, "_order_section.html", p)
}

func (s *Server) orderAdd(w http.ResponseWriter, r *http.Request) {
	u, orderID, ok := s.orderRequest(w, r)
	if !ok {
		return
	}
	target := r.PathValue("target_id")
	if err := orders.Add(r.Context(), s.store.DB(), u.ID, target, orderID, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	s.changeResponse(w, r, u, target, orderID)
}

func (s *Server) orderRemove(w http.ResponseWriter, r *http.Request) {
	u, orderID, ok := s.orderRequest(w, r)
	if !ok {
		return
	}
	target := r.PathValue("target_id")
	if err := orders.Remove(r.Context(), s.store.DB(), u.ID, target, orderID, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	s.changeResponse(w, r, u, target, orderID)
}

// advanceDeleteConfirm is the Delete dialog of an advance order's band,
// with its counts as they stand now.
func (s *Server) advanceDeleteConfirm(w http.ResponseWriter, r *http.Request) {
	u, orderID, ok := s.orderRequest(w, r)
	if !ok {
		return
	}
	p, err := s.orderSection(r.Context(), u, orderID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if p.gone() {
		goneResponse(w, r)
		return
	}
	s.renderPartial(w, r, http.StatusOK, "_advance_delete.html", p)
}

func (s *Server) orderClear(w http.ResponseWriter, r *http.Request) {
	u, orderID, ok := s.orderRequest(w, r)
	if !ok {
		return
	}
	if err := orders.Clear(r.Context(), s.store.DB(), u.ID, orderID, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	if orderID != nil {
		// An advance order's page has nothing left to show.
		goneResponse(w, r)
		return
	}
	s.renderSection(w, r, u, nil, http.StatusOK, nil)
}

// orderLive is the buyer's poll: nothing (204) when the order looks as it
// did, otherwise the order list, till summary and sharing panel out of band.
func (s *Server) orderLive(w http.ResponseWriter, r *http.Request) {
	u, orderID, ok := s.orderRequest(w, r)
	if !ok {
		return
	}
	p, err := s.orderSection(r.Context(), u, orderID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if p.gone() {
		goneResponse(w, r)
		return
	}
	if v := r.URL.Query().Get("v"); v != "" && v == p.LiveVersion {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	p.OOB = true
	s.renderPartial(w, r, http.StatusOK, "_order_live.html", p)
}

// sharePanelResponse answers with the sharing panel, which swaps itself.
func (s *Server) sharePanelResponse(w http.ResponseWriter, r *http.Request, u store.User, orderID *int64, status int, adjust func(*orderPage)) {
	s.sharePanelResponseTo(w, r, "_share_panel.html", u, orderID, status, adjust)
}

// sharePanelResponseTo answers with tmpl, which holds the sharing panel and
// may add other parts out of band.
func (s *Server) sharePanelResponseTo(w http.ResponseWriter, r *http.Request, tmpl string, u store.User, orderID *int64, status int, adjust func(*orderPage)) {
	p, err := s.orderSection(r.Context(), u, orderID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if p.gone() {
		goneResponse(w, r)
		return
	}
	if adjust != nil {
		adjust(p)
	}
	s.renderPartial(w, r, status, tmpl, p)
}

func (s *Server) sharePanel(w http.ResponseWriter, r *http.Request) {
	u, orderID, ok := s.orderRequest(w, r)
	if !ok {
		return
	}
	s.sharePanelResponse(w, r, u, orderID, http.StatusOK, nil)
}

// shareSubmit shares the everyday order. The answer goes into the dialog's
// slot, which it empties; the sharing panel and the advance orders swap in
// out of band.
func (s *Server) shareSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	form := postForm(r)
	now := s.now()
	var closes time.Time
	if form["when"] == "chosen" {
		closes, err = sharing.ParseClosingTime(form["closes_at"], now, s.tz, false)
		if msg, refused := sharing.IsError(err); refused {
			s.shareDialog(w, r, s.newShareForm(form, msg, false), http.StatusUnprocessableEntity)
			return
		}
	}
	stale := false
	err = store.InTx(ctx, s.store.DB(), func(tx *sql.Tx) error {
		o, err := orders.OrderForWrite(ctx, tx, u.ID, nil, now)
		if err != nil {
			return err
		}
		if o == nil || o.Status != store.StatusOpen {
			// A stale form: an order already placed cannot be shared again.
			stale = true
			return nil
		}
		name, location := form["name"], form["location"]
		return sharing.Share(ctx, tx, o, sharing.Settings{ClosesAt: closes, Name: optional(form, "name", name),
			Location: optional(form, "location", location), MaxDrinks: maxDrinksField(form)}, now)
	})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if stale {
		s.sharePanelResponse(w, r, u, nil, http.StatusOK, func(p *orderPage) { p.OOB = true })
		return
	}
	p, err := s.orderSection(ctx, u, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p.OOB = true
	s.renderPartial(w, r, http.StatusOK, "_share_done.html", p)
}

// optional is a form field, or nil when it was not sent.
func optional(form menu.Form, key, value string) *string {
	if _, ok := form[key]; !ok {
		return nil
	}
	return &value
}

// shareStop is the × on the everyday order's sharing panel, once
// confirmed: stop sharing, taking out drinks added by code.
func (s *Server) shareStop(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	o, err := store.LiveOrder(ctx, s.store.DB(), u.ID, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if o != nil && o.Code != nil {
		if _, err := joining.StopSharing(ctx, s.store.DB(), o); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.renderSection(w, r, u, nil, http.StatusOK, nil)
}

// sharedOrderAction is a sharing control on one of the owner's shared, open
// orders; on any other order (a stale page) it changes nothing and shows the
// panel again. A refused closing time comes back with the panel, as 422.
func (s *Server) sharedOrderAction(action func(*http.Request, store.DBTX, *store.Order, menu.Form) error) http.HandlerFunc {
	return s.sharedOrderActionTo("_share_panel.html", action)
}

// sharedOrderActionTo is sharedOrderAction answering with tmpl, for an
// action that changes more than the panel.
func (s *Server) sharedOrderActionTo(tmpl string, action func(*http.Request, store.DBTX, *store.Order, menu.Form) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, orderID, ok := s.orderRequest(w, r)
		if !ok {
			return
		}
		ctx := r.Context()
		o, err := store.LiveOrder(ctx, s.store.DB(), u.ID, orderID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		var closingError, closingValue string
		if o != nil && o.Code != nil && o.Status == store.StatusOpen {
			form := postForm(r)
			err := store.InTx(ctx, s.store.DB(), func(tx *sql.Tx) error { return action(r, tx, o, form) })
			if msg, refused := sharing.IsError(err); refused {
				closingError, closingValue = msg, form["closes_at"]
			} else if err != nil {
				s.fail(w, r, err)
				return
			}
		}
		status := http.StatusOK
		if closingError != "" {
			status = http.StatusUnprocessableEntity
		}
		s.sharePanelResponseTo(w, r, tmpl, u, orderID, status, func(p *orderPage) {
			p.ClosingError, p.ClosingValue = closingError, closingValue
		})
	}
}

// orderStatus sends Ordered, On the way or Ready to everyone who joined.
// It answers with the whole section, because Ready completes the order and
// empties it.
func (s *Server) orderStatus(w http.ResponseWriter, r *http.Request) {
	u, orderID, ok := s.orderRequest(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	form := postForm(r)
	o, err := store.LiveOrder(ctx, s.store.DB(), u.ID, orderID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	status := form["status"]
	// The order as it stands, kept on screen once Ready completes it.
	var before *orderPage
	if o != nil {
		if before, err = s.orderSection(ctx, u, orderID); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	sent := false
	if o != nil && o.Code != nil {
		message := optional(form, "message", form["message"])
		if sent, err = sharing.SendUpdate(ctx, s.store.DB(), o, status, message, s.now()); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	completed := sent && status == store.StatusReady
	if completed && orderID != nil {
		s.renderPartial(w, r, http.StatusOK, "_order_done.html", nil)
		return
	}
	if completed && r.Header.Get("HX-Target") == "share-panel" {
		before.ReadyNow, before.ReadyMessage = true, menu.Strip(form["message"])
		s.renderPartial(w, r, http.StatusOK, "_ready_done.html", before)
		return
	}
	s.renderSection(w, r, u, orderID, http.StatusOK, func(p *orderPage) { p.Completed = completed })
}
