package web

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"time"
)

func (s *Server) privacy(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, page{Name: "privacy.html"})
}

type manifestIcon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose,omitempty"`
}

// webmanifest is the installable app's manifest. It is served from a route,
// not /static, so that the installed name is the server's own APP_NAME.
func (s *Server) webmanifest(w http.ResponseWriter, r *http.Request) {
	m := struct {
		Name            string         `json:"name"`
		ShortName       string         `json:"short_name"`
		Description     string         `json:"description"`
		StartURL        string         `json:"start_url"`
		Display         string         `json:"display"`
		BackgroundColor string         `json:"background_color"`
		ThemeColor      string         `json:"theme_color"`
		Icons           []manifestIcon `json:"icons"`
	}{
		Name: s.site.AppName, ShortName: s.site.AppName, Description: "Sort the office coffee run.",
		StartURL: "/", Display: "standalone", BackgroundColor: "#fff8f0", ThemeColor: "#fff8f0",
		Icons: []manifestIcon{
			{Src: s.static.URL("img/icon-192.png"), Sizes: "192x192", Type: "image/png", Purpose: "any maskable"},
			{Src: s.static.URL("img/icon-512.png"), Sizes: "512x512", Type: "image/png", Purpose: "any maskable"},
			{Src: s.static.URL("img/favicon.svg"), Sizes: "any", Type: "image/svg+xml"},
		},
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	_ = json.NewEncoder(w).Encode(m)
}

// serviceWorker is static/sw.js served from the root, so that its scope
// covers every page. It only shows notifications.
func (s *Server) serviceWorker(w http.ResponseWriter, r *http.Request) {
	b, err := fs.ReadFile(embedded, "static/sw.js")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}

// serverTiming adds the Server-Timing header the Python app sent on every
// response, app;dur=<milliseconds>, so the browser's network panel shows how
// long the app took apart from the network.
func serverTiming(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&timingWriter{ResponseWriter: w, start: time.Now()}, r)
	})
}

type timingWriter struct {
	http.ResponseWriter
	start time.Time
	wrote bool
}

func (t *timingWriter) stamp() {
	if !t.wrote {
		t.wrote = true
		ms := float64(time.Since(t.start).Microseconds()) / 1000
		t.Header().Add("Server-Timing", fmt.Sprintf("app;dur=%.1f", ms))
	}
}

func (t *timingWriter) WriteHeader(code int) { t.stamp(); t.ResponseWriter.WriteHeader(code) }
func (t *timingWriter) Write(b []byte) (int, error) {
	t.stamp()
	return t.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (t *timingWriter) Unwrap() http.ResponseWriter { return t.ResponseWriter }
