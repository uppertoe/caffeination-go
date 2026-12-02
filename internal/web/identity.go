package web

import (
	"net/http"
	"time"

	"github.com/uppertoe/vps-app-kit/device"

	"github.com/uppertoe/caffeination-go/internal/store"
)

// whoMaxAge is how long a device keeps its person: a year, as the Python
// app's coffee_id cookie did. The kit renews it while the device is in use.
const whoMaxAge = 365 * 24 * time.Hour

// setUpCookies makes the device cookies. The Python app's cookies are read
// once, with its SECRET_KEY, and rewritten in the kit's format, so that no
// device loses its person at the move.
func (s *Server) setUpCookies() error {
	origin := s.cfg.PublicURL
	if origin == "" {
		origin = "https://generate.invalid" // the route list needs no cookies
	}
	key := s.cfg.DeviceKey
	if key == "" {
		key = "route-list-only-key-never-used-to-sign"
	}
	jar, err := device.NewJar(key, origin)
	if err != nil {
		return err
	}
	s.jar = jar
	var opts []device.Option
	if s.cfg.LegacySecretKey != "" {
		opts = append(opts, device.AcceptItsDangerous("coffee_id", s.cfg.LegacySecretKey, "identity"))
	}
	s.who = device.New[string](jar, "coffee", whoMaxAge, opts...)
	return nil
}

// currentUser resolves the person behind the device cookie, as the Python
// app's get_current_user does. A device without a cookie is given a new id
// at once; its row is written only when it names itself or claims someone,
// so until then the person is transient: a User with only an id. A known
// person's last sign of life is refreshed. Call it before writing the
// response, since it may set the cookie.
func (s *Server) currentUser(w http.ResponseWriter, r *http.Request) (store.User, error) {
	id, ok := s.who.Read(w, r)
	if !ok || id == "" {
		id = store.NewID()
		if err := s.who.Write(w, id); err != nil {
			return store.User{}, err
		}
	}
	u, found, err := s.store.User(r.Context(), id)
	if err != nil {
		return store.User{}, err
	}
	if !found {
		return store.User{ID: id}, nil
	}
	return s.store.TouchLastActive(r.Context(), u, store.At(s.now()))
}

// readUser is the person the device names, without issuing a cookie or
// touching anything: for the open join pages, which read the cookie but
// never set one. ok is false for a device that names nobody stored.
//
//lint:ignore U1000 used from Stage 1 of docs/MIGRATION.md
func (s *Server) readUser(r *http.Request) (store.User, bool, error) {
	id, ok := s.who.Read(nil, r)
	if !ok || id == "" {
		return store.User{}, false, nil
	}
	return s.store.User(r.Context(), id)
}

// setIdentity binds the device to a person (claiming a name).
//
//lint:ignore U1000 used from Stage 1 of docs/MIGRATION.md
func (s *Server) setIdentity(w http.ResponseWriter, id string) error { return s.who.Write(w, id) }

// clearIdentity unbinds the device (signing out, or deleting yourself).
//
//lint:ignore U1000 used from Stage 1 of docs/MIGRATION.md
func (s *Server) clearIdentity(w http.ResponseWriter) { s.who.Clear(w) }
