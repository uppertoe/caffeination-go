package web

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/uppertoe/vps-app-kit/secure"
)

// templateFuncs holds the template functions that need no server. An area
// adds its own from an init function in its file, so that adding one never
// touches this file:
//
//	func init() { addFunc("till_line", tillLine) }
var templateFuncs = template.FuncMap{
	// dict builds a map from alternating keys and values, so a partial can
	// be called with several arguments, as a Jinja macro is:
	// {{template "_drink_fields" dict "Form" .Form "Prefix" "x"}}.
	"dict": func(kv ...any) (map[string]any, error) {
		if len(kv)%2 != 0 {
			return nil, errors.New("dict needs pairs of keys and values")
		}
		m := make(map[string]any, len(kv)/2)
		for i := 0; i < len(kv); i += 2 {
			k, ok := kv[i].(string)
			if !ok {
				return nil, fmt.Errorf("dict key %v is not a string", kv[i])
			}
			m[k] = kv[i+1]
		}
		return m, nil
	},
	// list builds a slice, for ranging over a few fixed values.
	"list": func(v ...any) []any { return v },
}

// pages holds one parsed template set per page. Files starting with "_" are
// partials: parsed into every page, and renderable on their own for htmx.
type pages struct {
	byName map[string]*template.Template
}

func parsePages(s *Server) (*pages, error) {
	funcs := template.FuncMap{
		"asset": s.static.URL,
		"brand": s.brand.URL,
		"date":  func(t time.Time) string { return t.In(s.tz).Format("2 January 2006, 3:04 pm") },
	}
	for k, v := range templateFuncs {
		if _, taken := funcs[k]; taken {
			return nil, fmt.Errorf("template function %s is registered twice", k)
		}
		funcs[k] = v
	}
	all, err := fs.Glob(embedded, "templates/*.html")
	if err != nil {
		return nil, err
	}
	var partials []string
	for _, f := range all {
		if strings.HasPrefix(path.Base(f), "_") || path.Base(f) == "layout.html" {
			partials = append(partials, f)
		}
	}
	p := &pages{byName: map[string]*template.Template{}}
	for _, f := range all {
		base := path.Base(f)
		if strings.HasPrefix(base, "_") || base == "layout.html" {
			continue
		}
		t, err := template.New(base).Funcs(funcs).ParseFS(embedded, append(append([]string(nil), partials...), f)...)
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", base, err)
		}
		p.byName[base] = t
	}
	partialSet, err := template.New("partials").Funcs(funcs).ParseFS(embedded, partials...)
	if err != nil {
		return nil, err
	}
	p.byName["_partials"] = partialSet
	return p, nil
}

var melbourne = func() *time.Location {
	l, err := time.LoadLocation("Australia/Melbourne")
	if err != nil {
		return time.UTC
	}
	return l
}()

// view is what every page and partial receives. Data is the area's own view.
type view struct {
	Site  Site
	Nonce string
	// HTMLClass is set on <html>, as the advance order's page does.
	HTMLClass string
	// Scripts are extra files under static/ that a page loads, such as
	// "js/stats.js", after app.js and before Alpine.
	Scripts []string
	Data    any
}

// page is how a handler describes a whole page to render.
type page struct {
	Name      string // the template file, such as "index.html"
	HTMLClass string
	Scripts   []string
	Data      any
}

func (s *Server) newView(r *http.Request, data any) view {
	return view{Site: s.site, Nonce: secure.Nonce(r.Context()), Data: data}
}

// render writes a whole page through layout.html.
func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, p page) {
	t, ok := s.pages.byName[p.Name]
	if !ok {
		s.fail(w, r, fmt.Errorf("no page %s", p.Name))
		return
	}
	v := s.newView(r, p.Data)
	v.HTMLClass, v.Scripts = p.HTMLClass, p.Scripts
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", v); err != nil {
		s.fail(w, r, err)
		return
	}
	writeHTML(w, status, &buf)
}

// renderPartial writes one partial, for an htmx response. The partial
// receives the view, with its own data in .Data.
func (s *Server) renderPartial(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.pages.byName["_partials"].ExecuteTemplate(&buf, name, s.newView(r, data)); err != nil {
		s.fail(w, r, err)
		return
	}
	writeHTML(w, status, &buf)
}

// renderString renders a partial to a string, for a response that joins
// several, or sends one in a header.
//
//lint:ignore U1000 used from Stage 3 of docs/MIGRATION.md
func (s *Server) renderString(r *http.Request, name string, data any) (string, error) {
	var buf bytes.Buffer
	err := s.pages.byName["_partials"].ExecuteTemplate(&buf, name, s.newView(r, data))
	return buf.String(), err
}

func writeHTML(w http.ResponseWriter, status int, buf *bytes.Buffer) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// fail logs the error and shows a plain error page. The error itself is
// never shown to the reader.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if s.log != nil {
		s.log.Error("handler failed", "route", r.Pattern, "err", err)
	}
	http.Error(w, "Something went wrong on our side. Please try again in a moment.", http.StatusInternalServerError)
}

type deniedView struct {
	Heading string
	Body    string
}

// deny is the router's refusal page.
func (s *Server) deny(w http.ResponseWriter, r *http.Request, status int) {
	v := deniedView{Heading: "You do not have access to this page"}
	if s.site.ContactEmail != "" {
		v.Body = "If you need access, you can contact " + s.site.ContactEmail + "."
	}
	if status == http.StatusUnauthorized {
		v = deniedView{
			Heading: "Sign-in is required",
			Body:    "This page will be available only after you have signed in. Please return to the home page and sign in from there.",
		}
	}
	s.render(w, r, status, page{Name: "error.html", Data: v})
}

// addFunc registers a template function, from an area's init function. Two
// areas registering the same name is a mistake that would otherwise surface
// only as a broken page, so it stops the program at start-up.
func addFunc(name string, fn any) {
	if _, taken := templateFuncs[name]; taken {
		panic("template function " + name + " is registered twice")
	}
	templateFuncs[name] = fn
}
