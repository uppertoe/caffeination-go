package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uppertoe/vps-app-kit/gateway"

	"github.com/uppertoe/caffeination-go/internal/config"
	"github.com/uppertoe/caffeination-go/internal/store"
)

const origin = "https://caffeine.example.org"

// A coffee_id cookie as the Python app signs it: itsdangerous 2.2.0's
// URLSafeSerializer("test-secret-key-32-bytes-long-xx", salt="identity")
// .dumps("Ab3_xyz-12chars").
const (
	pySecret   = "test-secret-key-32-bytes-long-xx"
	pyUserID   = "Ab3_xyz-12chars"
	pyIdentity = "IkFiM194eXotMTJjaGFycyI.FF5F7FgivLI5Ban6lOHMnLn0how"
)

func newTestServer(t *testing.T) (http.Handler, *store.Store) {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg := config.Config{PublicURL: origin, DeviceKey: "0123456789abcdef0123456789abcdef",
		LegacySecretKey: pySecret, Timezone: "Australia/Melbourne"}
	srv, err := New(Deps{Config: cfg, Store: st, Log: slog.New(slog.NewTextHandler(os.Stderr, nil)),
		Site: NewSite("caffeine@RCH", "Fuelling smooth anaesthesia since 2026", "Department of Anaesthesia", "help@example.org")})
	if err != nil {
		t.Fatal(err)
	}
	return srv.Handler(), st
}

// request sends a request as the hospital network admits it (roles user,
// no address) when network is true, and with no identity otherwise.
func request(h http.Handler, method, path string, network bool, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	if network {
		r.Header.Set(gateway.HeaderRoles, "user")
	}
	if method != "GET" {
		r.Header.Set("Origin", origin)
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func cookieNamed(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestNetworkVisitorGetsADevice(t *testing.T) {
	h, _ := newTestServer(t)
	w := request(h, "GET", "/", true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "caffeine") {
		t.Fatalf("status %d: %.300s", w.Code, w.Body.String())
	}
	c := cookieNamed(w, "__Host-coffee")
	if c == nil || !c.HttpOnly || !c.Secure {
		t.Fatalf("no device cookie: %v", w.Result().Cookies())
	}
	// The same device is the same (still transient) person next time.
	w2 := request(h, "GET", "/", true, &http.Cookie{Name: c.Name, Value: c.Value})
	if cookieNamed(w2, "__Host-coffee") != nil {
		t.Fatal("a fresh cookie is not rewritten on the next visit")
	}
}

func TestNobodyIsRefused(t *testing.T) {
	h, _ := newTestServer(t)
	if w := request(h, "GET", "/", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("status %d", w.Code)
	}
}

func TestPythonCookieMovesAcross(t *testing.T) {
	h, st := newTestServer(t)
	if _, err := st.DB().Exec(`INSERT INTO user (id, display_name, created_at, one_off) VALUES (?, ?, ?, 0)`,
		pyUserID, "Ann", store.Now()); err != nil {
		t.Fatal(err)
	}
	w := request(h, "GET", "/", true, &http.Cookie{Name: "coffee_id", Value: pyIdentity})
	if !strings.Contains(w.Body.String(), "Ann") {
		t.Fatalf("the Python cookie did not name Ann: %.400s", w.Body.String())
	}
	if c := cookieNamed(w, "__Host-coffee"); c == nil || c.MaxAge <= 0 {
		t.Fatal("the person was not rewritten into the kit's cookie")
	}
	if c := cookieNamed(w, "coffee_id"); c == nil || c.MaxAge >= 0 {
		t.Fatal("the Python cookie was not expired")
	}
}

func TestOpenPaths(t *testing.T) {
	h, _ := newTestServer(t)
	for path, want := range map[string]string{
		"/privacy":           "What caffeine holds",
		"/site.webmanifest":  `"name":"caffeine@RCH"`,
		"/static/coffee.css": "/static/fonts/fraunces-latin.woff2?v=",
	} {
		w := request(h, "GET", path, false)
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: status %d, want %q in %.200s", path, w.Code, want, w.Body.String())
		}
	}
	if w := request(h, "GET", "/static/coffee.css", false); strings.Contains(w.Body.String(), "__ASSET_V__") {
		t.Error("the stylesheet still holds the version placeholder")
	}
}

func TestServiceWorkerAndTiming(t *testing.T) {
	h, _ := newTestServer(t)
	w := request(h, "GET", "/sw.js", true)
	body, _ := io.ReadAll(w.Body)
	if w.Code != 200 || len(body) == 0 || w.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("sw.js: %d %q", w.Code, w.Header().Get("Cache-Control"))
	}
	if !strings.HasPrefix(w.Header().Get("Server-Timing"), "app;dur=") {
		t.Fatalf("Server-Timing %q", w.Header().Get("Server-Timing"))
	}
}
