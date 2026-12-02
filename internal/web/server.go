// Package web holds caffeine's pages. Routes are registered in one place,
// Routes below, which calls each area's own function; the Caddy snippet in
// deploy/ is generated from the same list (make generate).
package web

import (
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/uppertoe/vps-app-kit/access"
	"github.com/uppertoe/vps-app-kit/assets"
	"github.com/uppertoe/vps-app-kit/device"
	"github.com/uppertoe/vps-app-kit/router"

	"github.com/uppertoe/caffeination-go/brand"
	"github.com/uppertoe/caffeination-go/internal/config"
	"github.com/uppertoe/caffeination-go/internal/joining"
	"github.com/uppertoe/caffeination-go/internal/store"
)

//go:embed static all:templates
var embedded embed.FS

// Deps are what the server is built from. main.go fills every field.
type Deps struct {
	Config config.Config
	Store  *store.Store
	Log    *slog.Logger
	Site   Site
	// Now is the clock; nil means time.Now. Tests set it.
	Now func() time.Time
}

// Server holds what the handlers share.
type Server struct {
	cfg    config.Config
	store  *store.Store
	log    *slog.Logger
	static *assets.Set
	brand  *assets.Set
	pages  *pages
	site   Site
	now    func() time.Time
	tz     *time.Location

	// jar signs the device cookies. who names the person a device belongs
	// to, as the Python app's coffee_id cookie did (identity.go).
	jar *device.Jar
	who *device.Cookie[string]

	// The joiner's pages (join.go): the orders a device joined, as the
	// Python app's join cookie did; the count of unknown codes tried; and
	// the key that signs the guest form's joiner id.
	joined   *device.Cookie[joinedCookie]
	attempts *joining.CodeAttempts
	tokenKey []byte
}

// Site is what every page shows about the app.
type Site struct {
	// AppName is the per-server name, such as caffeine@RCH. The header shows
	// AppNameHead, then @ and AppNameDomain when there is one.
	AppName       string
	AppNameHead   string
	AppNameDomain string
	Tagline       string
	Organisation  string
	ContactEmail  string
}

// NewSite fills in the parts of the site's name.
func NewSite(appName, tagline, organisation, contact string) Site {
	head, domain, _ := strings.Cut(appName, "@")
	return Site{AppName: appName, AppNameHead: head, AppNameDomain: domain, Tagline: tagline,
		Organisation: organisation, ContactEmail: contact}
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
	if d.Now == nil {
		d.Now = time.Now
	}
	tz, err := time.LoadLocation(d.Config.Timezone)
	if err != nil || d.Config.Timezone == "" {
		tz = melbourne
	}
	s := &Server{cfg: d.Config, store: d.Store, log: d.Log, static: static, brand: brandSet, site: d.Site,
		now: d.Now, tz: tz}
	if err := s.setUpCookies(); err != nil {
		return nil, err
	}
	s.setUpJoin()
	s.pages, err = parsePages(s)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Every page except the open ones needs the Caffeine User role, which the
// gateway gives to staff and to the hospital network. A request admitted by
// the network names nobody, and caffeine never needed it to: a person is who
// their device cookie says, as before.
var member = access.UserOrNetwork()

// Routes registers every route. Read it as the app's access policy: each
// line says who may reach a path. Add a route here and run make generate.
func (s *Server) Routes() *router.Router {
	rt := router.New(router.Options{PublicOrigin: s.cfg.PublicURL, Deny: s.deny})

	rt.Handle("GET /static/", access.Public("stylesheets, scripts, fonts and images"), s.static.Handler())
	rt.Handle("GET /brand/", access.Public("logo and icons"), s.brand.Handler())
	rt.HandleFunc("GET /site.webmanifest", access.Public("the installable app's manifest"), s.webmanifest)
	rt.HandleFunc("GET /privacy", access.Public("the privacy policy"), s.privacy)
	rt.HandleFunc("GET /sw.js", member, s.serviceWorker)

	s.homeRoutes(rt)
	s.orderRoutes(rt)
	s.joinRoutes(rt)
	s.statsRoutes(rt)
	return rt
}

// Handler is Routes as an http.Handler, with the Server-Timing header the
// Python app sent on every response.
func (s *Server) Handler() http.Handler { return serverTiming(s.Routes()) }
