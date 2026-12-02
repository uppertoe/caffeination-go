// Package web holds the app's pages. Routes are registered in one place,
// Routes below, each with its access level; the Caddy snippet in deploy/ is
// generated from the same list (make generate).
package web

import (
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/uppertoe/vps-app-kit/access"
	"github.com/uppertoe/vps-app-kit/assets"
	"github.com/uppertoe/vps-app-kit/gateway"
	"github.com/uppertoe/vps-app-kit/mail"
	"github.com/uppertoe/vps-app-kit/router"

	"github.com/uppertoe/vps-app-template/brand"
	"github.com/uppertoe/vps-app-template/internal/config"
	"github.com/uppertoe/vps-app-template/internal/store"
)

//go:embed static all:templates
var embedded embed.FS

// AdminRole is the app role that opens the admin pages. It is declared under
// roles in app.yaml, and the gateway's admin pages decide who holds it.
const AdminRole = "admin"

// Deps are what the server is built from. main.go fills every field.
type Deps struct {
	Config config.Config
	Store  *store.Store
	Log    *slog.Logger
	// HTTP is the only client for outside services. It reaches only the
	// hosts listed under outbound in app.yaml (see docs/RECIPES.md).
	HTTP *http.Client
	// Mail sends email: through SES, to the log, or nowhere, as
	// EMAIL_BACKEND says.
	Mail mail.Sender
	// Members reads a group's members from the gateway, for work done when
	// nobody is signed in. It answers ErrMembersNotConfigured until the
	// platform owner has enabled it for the app (see docs/RECIPES.md).
	Members *gateway.MembersClient
	Site    Site
}

// Server holds what the handlers share.
type Server struct {
	cfg     config.Config
	store   *store.Store
	log     *slog.Logger
	http    *http.Client
	mail    mail.Sender
	members *gateway.MembersClient
	static  *assets.Set
	brand   *assets.Set
	pages   *pages
	site    Site
}

// Site is what every page shows about the app.
type Site struct {
	Title            string
	Organisation     string
	ContactEmail     string
	HealthUnattested bool
	AuthURL          string
	// SignOutURL is the gateway's sign-out page, carrying this app's home
	// page as rd, so that signing in again returns here rather than to the
	// gateway's welcome page. New sets it from AuthURL and PUBLIC_URL.
	SignOutURL string
	AdminRole  string
	// DataClass is app.yaml's data_class: none, personal or health.
	DataClass string
}

// New builds the server. Store may be nil when only the route list is
// needed (make generate), since no handler runs then.
func New(d Deps) (*Server, error) {
	staticFS, _ := fs.Sub(embedded, "static")
	static, err := assets.New(staticFS, "/static/")
	if err != nil {
		return nil, err
	}
	brandSet, err := assets.New(brand.Files(), "/brand/")
	if err != nil {
		return nil, err
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	d.Site.AdminRole = AdminRole
	if d.Site.AuthURL != "" && d.Config.PublicURL != "" {
		d.Site.SignOutURL = d.Site.AuthURL + "/logout?rd=" + url.QueryEscape(d.Config.PublicURL+"/")
	} else if d.Site.AuthURL != "" {
		d.Site.SignOutURL = d.Site.AuthURL + "/logout"
	}
	s := &Server{cfg: d.Config, store: d.Store, log: d.Log, http: d.HTTP, mail: d.Mail, members: d.Members,
		static: static, brand: brandSet, site: d.Site}
	s.pages, err = parsePages(s)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Routes registers every route. Read it as the app's access policy: each
// line says who may reach a path. Add a route here and run make generate.
func (s *Server) Routes() *router.Router {
	rt := router.New(router.Options{PublicOrigin: s.cfg.PublicURL, Deny: s.deny})

	rt.Handle("GET /static/", access.Public("stylesheets, scripts and fonts"), s.static.Handler())
	rt.Handle("GET /brand/", access.Public("logo and icons"), s.brand.Handler())
	rt.HandleFunc("GET /{$}", access.Public("the landing page"), s.home)
	rt.HandleFunc("GET /privacy", access.Public("the privacy policy"), s.privacy)

	rt.HandleFunc("GET /notes", access.Role("user"), s.notes)
	rt.HandleFunc("POST /notes", access.Role("user"), s.addNote)

	rt.HandleFunc("GET /admin", access.Role(AdminRole), s.admin)

	return rt
}

// Handler is Routes as an http.Handler.
func (s *Server) Handler() http.Handler { return s.Routes() }
