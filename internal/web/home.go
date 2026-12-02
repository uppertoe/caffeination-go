package web

import (
	"net/http"

	"github.com/uppertoe/vps-app-kit/router"
)

// homeRoutes registers the home page, onboarding and the person's own
// settings (main.py). Stage 1 of docs/MIGRATION.md replaces this placeholder.
func (s *Server) homeRoutes(rt *router.Router) {
	rt.HandleFunc("GET /{$}", member, s.index)
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	u, err := s.currentUser(w, r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, page{Name: "index.html", Data: u})
}
