package web

import (
	"context"
	"net/http"

	"github.com/uppertoe/vps-app-kit/router"

	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/orders"
	"github.com/uppertoe/caffeination-go/internal/sharing"
	"github.com/uppertoe/caffeination-go/internal/stats"
	"github.com/uppertoe/caffeination-go/internal/store"
)

// homeRoutes registers the home page, onboarding, the person's own settings
// and the people they create (main.py).
func (s *Server) homeRoutes(rt *router.Router) {
	rt.HandleFunc("GET /{$}", member, s.index)
	rt.HandleFunc("POST /logout", member, s.logout)
	rt.HandleFunc("POST /onboard/claim/{user_id}", member, s.claim)
	rt.HandleFunc("POST /me/name", member, s.setName)
	rt.HandleFunc("GET /me/header", member, s.dashHeader)
	rt.HandleFunc("GET /me/name/edit", member, s.nameEditForm)
	rt.HandleFunc("POST /me/rename", member, s.rename)
	rt.HandleFunc("GET /me/delete", member, s.deleteConfirm)
	rt.HandleFunc("POST /me/delete", member, s.deleteMe)
	rt.HandleFunc("GET /me/drink", member, s.drinkCard)
	rt.HandleFunc("GET /me/drink/edit", member, s.drinkFormPage)
	rt.HandleFunc("POST /me/drink", member, s.saveDrink)
	rt.HandleFunc("POST /people", member, s.createPerson)
	rt.HandleFunc("GET /people/{person_id}/edit", member, s.editPersonForm)
	rt.HandleFunc("POST /people/{person_id}/drink", member, s.editPersonDrink)
}

// orderRefresh is the header that tells the order section to refetch itself
// after a change made outside it.
func orderRefresh(w http.ResponseWriter) { w.Header().Set("HX-Trigger", "order-refresh") }

// homeData is the home page: the dashboard for a named person, onboarding
// otherwise.
type homeData struct {
	Dashboard *orderPage
	Onboard   *onboardData
}

type onboardData struct {
	NamedUsers []store.NamedUser
	Error      string
	Submitted  string
	Confirm    *store.NamedUser
}

func (s *Server) onboard(ctx context.Context) (*onboardData, error) {
	named, err := store.NamedUsersWithLines(ctx, s.store.DB())
	return &onboardData{NamedUsers: named}, err
}

// fillDrinkCard fills in the drink card (main.py _drink_card_ctx).
func (s *Server) fillDrinkCard(ctx context.Context, p *orderPage, userID string) error {
	saved, err := store.GetSavedDrink(ctx, s.store.DB(), userID)
	if err != nil {
		return err
	}
	p.Saved = saved
	if saved != nil {
		p.TillLine = menu.FormatLine(saved.Choice())
	}
	return nil
}

// dashboard is the dashboard's context (main.py _dashboard_ctx).
func (s *Server) dashboard(ctx context.Context, user store.User) (*orderPage, error) {
	var card orderPage
	if err := s.fillDrinkCard(ctx, &card, user.ID); err != nil {
		return nil, err
	}
	p, err := s.orderSection(ctx, user, nil)
	if err != nil {
		return nil, err
	}
	p.Saved, p.TillLine = card.Saved, card.TillLine
	if p.NewPerson, err = s.newPersonForm(ctx, nil); err != nil {
		return nil, err
	}
	p.Headline, err = stats.DepartmentHeadline(ctx, s.store.DB(), s.now())
	return p, err
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var data homeData
	if u.Name() != "" {
		data.Dashboard, err = s.dashboard(r.Context(), u)
	} else {
		data.Onboard, err = s.onboard(r.Context())
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, page{Name: "index.html", Data: data})
}

// logout unbinds the device and goes back to onboarding. The person and
// their drink stay, so that they can be claimed again.
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if _, err := s.currentUser(w, r); err != nil {
		s.fail(w, r, err)
		return
	}
	data, err := s.onboard(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.clearIdentity(w)
	s.renderPartial(w, r, http.StatusOK, "_onboard.html", data)
}

// claim binds the device to a named person already on the list.
func (s *Server) claim(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	target, found, err := store.GetUser(ctx, s.store.DB(), r.PathValue("user_id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if !found || target.DisplayName == nil || target.OneOff {
		data, err := s.onboard(ctx)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		data.Error = "That user doesn't exist."
		s.renderPartial(w, r, http.StatusNotFound, "_onboard.html", data)
		return
	}
	if err := s.setIdentity(w, target.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := s.dashboard(ctx, target)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderPartial(w, r, http.StatusOK, "_dashboard.html", p)
}

// formName is the display_name field, trimmed as Python's str.strip() does.
// A form without it, or with it empty, is refused as FastAPI refused a
// missing required field; ok is false when it has answered.
func formName(w http.ResponseWriter, r *http.Request) (string, bool) {
	raw := r.PostFormValue("display_name")
	if raw == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"detail":[{"type":"missing","loc":["body","display_name"],"msg":"Field required","input":null}]}`))
		return "", false
	}
	return menu.Strip(raw), true
}

func validName(name string) bool { n := menu.Len(name); return n >= 1 && n <= 40 }

const nameLengthError = "Name must be 1–40 characters."

// setName names a new person from onboarding.
func (s *Server) setName(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name, ok := formName(w, r)
	if !ok {
		return
	}
	if !validName(name) {
		data, err := s.onboard(ctx)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		data.Error, data.Submitted = nameLengthError, name
		s.renderPartial(w, r, http.StatusUnprocessableEntity, "_onboard.html", data)
		return
	}
	existing, found, err := store.FindUserByDisplayName(ctx, s.store.DB(), name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if found && existing.ID != u.ID {
		// The name is on the list: the list opens on that person's card.
		data, err := s.onboard(ctx)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		data.Submitted = name
		for i := range data.NamedUsers {
			if data.NamedUsers[i].ID == existing.ID {
				data.Confirm = &data.NamedUsers[i]
			}
		}
		s.renderPartial(w, r, http.StatusConflict, "_onboard.html", data)
		return
	}
	if u, err = s.saveName(ctx, u, name); err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := s.dashboard(ctx, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderPartial(w, r, http.StatusOK, "_dashboard.html", p)
}

// saveName writes the name, creating the person's row if this is their
// first.
func (s *Server) saveName(ctx context.Context, u store.User, name string) (store.User, error) {
	_, found, err := store.GetUser(ctx, s.store.DB(), u.ID)
	if err != nil {
		return u, err
	}
	u.DisplayName = &name
	if found {
		return u, store.SetDisplayName(ctx, s.store.DB(), u.ID, name)
	}
	now := store.At(s.now())
	u.CreatedAt, u.LastActiveAt = now, now
	return u, store.CreateUser(ctx, s.store.DB(), u)
}

type headerData struct{ User store.User }

func (s *Server) dashHeader(w http.ResponseWriter, r *http.Request) {
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderPartial(w, r, http.StatusOK, "_dash_header.html", headerData{u})
}

type nameEditData struct {
	Value string
	Error string
}

func (s *Server) nameEditForm(w http.ResponseWriter, r *http.Request) {
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderPartial(w, r, http.StatusOK, "_name_edit.html", nameEditData{Value: u.Name()})
}

func (s *Server) rename(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	name, ok := formName(w, r)
	if !ok {
		return
	}
	if !validName(name) {
		s.renderPartial(w, r, http.StatusUnprocessableEntity, "_name_edit.html", nameEditData{name, nameLengthError})
		return
	}
	existing, found, err := store.FindUserByDisplayName(ctx, s.store.DB(), name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if found && existing.ID != u.ID {
		msg := "“" + existing.Name() + "” is already taken — pick another name."
		s.renderPartial(w, r, http.StatusConflict, "_name_edit.html", nameEditData{name, msg})
		return
	}
	if u, err = s.saveName(ctx, u, name); err != nil {
		s.fail(w, r, err)
		return
	}
	// The owner's name also shows on their own order row.
	orderRefresh(w)
	s.renderPartial(w, r, http.StatusOK, "_dash_header.html", headerData{u})
}

type deleteData struct {
	// Name is the person's name, or "None" for a visitor who has not named
	// themselves, as the Python template printed it.
	Name  string
	Drink string
	Extra [][]string
}

// deleteConfirm is the Delete dialog's card: the person, their drink and
// how many of other people's open orders they are in.
func (s *Server) deleteConfirm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	open, err := store.OpenOrdersWith(ctx, s.store.DB(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var card orderPage
	if err := s.fillDrinkCard(ctx, &card, u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	data := deleteData{Name: u.Name(), Drink: card.TillLine, Extra: [][]string{}}
	if u.DisplayName == nil {
		data.Name = "None"
	}
	if open > 0 {
		noun := "orders"
		if open == 1 {
			noun = "order"
		}
		data.Extra = append(data.Extra, []string{"people", "Removed from " + sharing.NumberWord(open) + " open " + noun})
	}
	s.renderPartial(w, r, http.StatusOK, "_delete_confirm.html", data)
}

// deleteMe deletes the person entirely and goes back to onboarding.
func (s *Server) deleteMe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := orders.DeleteUser(ctx, s.store.DB(), u.ID, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	data, err := s.onboard(ctx)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.clearIdentity(w)
	s.renderPartial(w, r, http.StatusOK, "_onboard.html", data)
}

// drinkCard renders the drink card, which also cancels an edit.
func (s *Server) drinkCard(w http.ResponseWriter, r *http.Request) {
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var card orderPage
	if err := s.fillDrinkCard(r.Context(), &card, u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderPartial(w, r, http.StatusOK, "_drink_card.html", &card)
}

func (s *Server) drinkFormPage(w http.ResponseWriter, r *http.Request) {
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	saved, err := store.GetSavedDrink(r.Context(), s.store.DB(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.renderPartial(w, r, http.StatusOK, "_drink_form.html", newDrinkForm(saved, nil))
}

// postForm is the submitted form, as the Python app reads it.
func postForm(r *http.Request) menu.Form {
	_ = r.ParseForm()
	return menu.FormFromValues(r.PostForm)
}

func (s *Server) saveDrink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	form := postForm(r)
	choice, ok := menu.Normalize(form["base_id"], form)
	if !ok {
		saved, err := store.GetSavedDrink(ctx, s.store.DB(), u.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		f := newDrinkForm(saved, form)
		f.Error = menu.DrinkError(form, "Unknown drink.")
		s.renderPartial(w, r, http.StatusUnprocessableEntity, "_drink_form.html", f)
		return
	}
	if err := store.UpsertSavedDrink(ctx, s.store.DB(), u.ID, choice, nil, store.At(s.now())); err != nil {
		s.fail(w, r, err)
		return
	}
	var card orderPage
	if err := s.fillDrinkCard(ctx, &card, u.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	orderRefresh(w)
	s.renderPartial(w, r, http.StatusOK, "_drink_card.html", &card)
}

// goneResponse answers for an advance order that is no longer live: back to
// the home page (order_routes.py gone).
func goneResponse(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// As Starlette's RedirectResponse: no body.
	w.Header().Set("Location", "/")
	w.WriteHeader(http.StatusSeeOther)
}

// createPerson creates a person and their usual on someone else's behalf,
// then adds them to the current user's order. Roster people need a name
// no one else has; one-off guests may share names.
func (s *Server) createPerson(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	form := postForm(r)
	name := menu.Strip(form["display_name"])
	oneOff := form["one_off"] != ""
	orderID := parseOrderID(form["order_id"])
	db := s.store.DB()
	if orderID != nil {
		o, err := store.LiveOrder(ctx, db, u.ID, orderID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if o == nil {
			// The advance order has finished, or is not theirs: make no one.
			w.Header().Set("HX-Redirect", "/")
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	refuse := func(message string, status int) {
		f, err := s.newPersonForm(ctx, form)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		f.OrderID, f.Error, f.Open, f.SubmittedName, f.SubmittedOneOff = orderID, message, true, name, oneOff
		s.renderPartial(w, r, status, "_new_person_slot.html", f)
	}
	if name == "" {
		refuse("Please enter their name.", http.StatusUnprocessableEntity)
		return
	}
	if menu.Len(name) > 40 {
		refuse(nameLengthError, http.StatusUnprocessableEntity)
		return
	}
	if !oneOff {
		_, taken, err := store.FindUserByDisplayName(ctx, db, name)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if taken {
			refuse("“"+name+"” is already on the list — pick another name.", http.StatusConflict)
			return
		}
	}
	choice, ok := menu.Normalize(form["base_id"], form)
	if !ok {
		refuse(menu.DrinkError(form, "Unknown drink."), http.StatusUnprocessableEntity)
		return
	}
	now := s.now()
	person := store.User{ID: store.NewID(), DisplayName: &name, CreatedAt: store.At(now), CreatedBy: &u.ID,
		OneOff: oneOff, LastActiveAt: store.At(now)}
	if err := store.CreateUser(ctx, db, person); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := store.UpsertSavedDrink(ctx, db, person.ID, choice, &u.ID, store.At(now)); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := orders.Add(ctx, db, u.ID, person.ID, orderID, now); err != nil {
		s.fail(w, r, err)
		return
	}
	f, err := s.newPersonForm(ctx, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f.OrderID = orderID
	orderRefresh(w)
	s.renderPartial(w, r, http.StatusOK, "_new_person_slot.html", f)
}

// personSection answers the person editor with the order section it was
// opened from, or home if that advance order has finished meanwhile.
func (s *Server) personSection(w http.ResponseWriter, r *http.Request, u store.User, orderID *int64, status int) {
	p, err := s.orderSection(r.Context(), u, orderID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if p.gone() {
		goneResponse(w, r)
		return
	}
	s.renderPartial(w, r, status, "_order_section.html", p)
}

// editTarget is the person being edited, if the current user may edit them.
func (s *Server) editTarget(r *http.Request, u store.User) (*store.User, error) {
	target, found, err := store.GetUser(r.Context(), s.store.DB(), r.PathValue("person_id"))
	if err != nil || !found || !orders.CanEditPerson(u.ID, &target, s.now()) {
		return nil, err
	}
	return &target, nil
}

func (s *Server) editPersonForm(w http.ResponseWriter, r *http.Request) {
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	orderID := parseOrderID(r.URL.Query().Get("order"))
	target, err := s.editTarget(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if target == nil {
		s.personSection(w, r, u, orderID, http.StatusOK)
		return
	}
	saved, err := store.GetSavedDrink(r.Context(), s.store.DB(), target.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f := newDrinkForm(saved, nil)
	f.Person, f.OB, f.OQ = target, orderBase(orderID), orderQuery(orderID)
	s.renderPartial(w, r, http.StatusOK, "_person_edit.html", f)
}

func (s *Server) editPersonDrink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	orderID := parseOrderID(r.URL.Query().Get("order"))
	target, err := s.editTarget(r, u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if target == nil {
		// Python answers 403 here whether or not the person exists. An
		// unknown person gets 404 instead, because a 403 from the app reads
		// to the gateway's checks (kitgate) as the router refusing the route.
		status := http.StatusForbidden
		if _, found, err := store.GetUser(ctx, s.store.DB(), r.PathValue("person_id")); err != nil {
			s.fail(w, r, err)
			return
		} else if !found {
			status = http.StatusNotFound
		}
		s.personSection(w, r, u, orderID, status)
		return
	}
	form := postForm(r)
	choice, ok := menu.Normalize(form["base_id"], form)
	if !ok {
		saved, err := store.GetSavedDrink(ctx, s.store.DB(), target.ID)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		f := newDrinkForm(saved, form)
		f.Person, f.OB, f.OQ = target, orderBase(orderID), orderQuery(orderID)
		f.Error = menu.DrinkError(form, "Unknown drink.")
		s.renderPartial(w, r, http.StatusUnprocessableEntity, "_person_edit.html", f)
		return
	}
	if err := store.UpsertSavedDrink(ctx, s.store.DB(), target.ID, choice, &u.ID, store.At(s.now())); err != nil {
		s.fail(w, r, err)
		return
	}
	s.personSection(w, r, u, orderID, http.StatusOK)
}
