package web

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/uppertoe/vps-app-kit/device"

	"github.com/uppertoe/caffeination-go/internal/joining"
)

// joinedKept is how many orders the joined cookie remembers: only the last
// few matter, since older entries point at orders long finished.
const joinedKept = 10

// joinedCookie is what a device remembers of the orders it joined
// (joining.py JoinCookie), in the device cookie "joined". The Python app's
// "join" cookie, salt "join", is read through AcceptItsDangerous, so that
// someone part way through an order at the move keeps their lines.
//
// The orders are kept in the order they were first added, as a Python dict
// keeps them, so that the oldest are the ones dropped when the cookie is
// written.
type joinedCookie struct {
	joining.Cookie
	keys []string
}

// setOrder records the device's joiner id in the order with key.
func (c *joinedCookie) setOrder(key, joinerID string) {
	if c.Orders == nil {
		c.Orders = map[string]string{}
	}
	if _, ok := c.Orders[key]; !ok {
		c.keys = append(c.keys, key)
	}
	c.Orders[key] = joinerID
}

// dropOrder forgets the order with key.
func (c *joinedCookie) dropOrder(key string) {
	if _, ok := c.Orders[key]; !ok {
		return
	}
	delete(c.Orders, key)
	for i, k := range c.keys {
		if k == key {
			c.keys = append(c.keys[:i:i], c.keys[i+1:]...)
			break
		}
	}
}

// setSelf records a guest's own line in the order with key.
func (c *joinedCookie) setSelf(key, targetID string) {
	if c.Selves == nil {
		c.Selves = map[string]string{}
	}
	c.Selves[key] = targetID
}

// known is the set of orders the device joined, for FindOrderByCode.
func (c *joinedCookie) known() map[string]bool {
	m := make(map[string]bool, len(c.Orders))
	for k := range c.Orders {
		m[k] = true
	}
	return m
}

// MarshalJSON writes the cookie as joining.py write_join_cookie does: the
// last ten orders, the location, and the guests' own lines in those orders.
func (c joinedCookie) MarshalJSON() ([]byte, error) {
	keys := c.keys
	if len(keys) > joinedKept {
		keys = keys[len(keys)-joinedKept:]
	}
	var b bytes.Buffer
	b.WriteString(`{"o":{`)
	kept := make(map[string]bool, len(keys))
	for i, k := range keys {
		kept[k] = true
		if i > 0 {
			b.WriteByte(',')
		}
		kj, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		vj, err := json.Marshal(c.Orders[k])
		if err != nil {
			return nil, err
		}
		b.Write(kj)
		b.WriteByte(':')
		b.Write(vj)
	}
	b.WriteString(`},"l":`)
	lj, err := json.Marshal(c.Location)
	if err != nil {
		return nil, err
	}
	b.Write(lj)
	selves := map[string]string{}
	for k, v := range c.Selves {
		if kept[k] {
			selves[k] = v
		}
	}
	sj, err := json.Marshal(selves)
	if err != nil {
		return nil, err
	}
	b.WriteString(`,"s":`)
	b.Write(sj)
	b.WriteByte('}')
	return b.Bytes(), nil
}

// UnmarshalJSON reads the kit's cookie and the Python app's alike, keeping
// the orders in the order they were written.
func (c *joinedCookie) UnmarshalJSON(data []byte) error {
	var raw struct {
		O json.RawMessage   `json:"o"`
		L *string           `json:"l"`
		S map[string]string `json:"s"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*c = joinedCookie{}
	c.Location, c.Selves = raw.L, raw.S
	if len(raw.O) == 0 || string(raw.O) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw.O))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return errors.New("joined cookie: the orders are not an object")
	}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		k, _ := kt.(string)
		var v string
		if err := dec.Decode(&v); err != nil {
			return err
		}
		c.setOrder(k, v)
	}
	return nil
}

// setUpJoin makes the joined cookie, the code attempt counter and the key
// that signs joiner tokens.
func (s *Server) setUpJoin() {
	var opts []device.Option
	if s.cfg.LegacySecretKey != "" {
		opts = append(opts, device.AcceptItsDangerous("join", s.cfg.LegacySecretKey, "join"))
	}
	s.joined = device.New[joinedCookie](s.jar, "joined", joining.CookieMaxAge, opts...)
	s.attempts = joining.NewCodeAttempts(s.now)
	key := s.cfg.DeviceKey
	if key == "" {
		key = "route-list-only-key-never-used-to-sign"
	}
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte("caffeine joiner token v1"))
	s.tokenKey = m.Sum(nil)
}

// readJoined is the device's joined cookie, or an empty one. It never
// writes: as in the Python app, the cookie is written only when something
// changes.
func (s *Server) readJoined(r *http.Request) *joinedCookie {
	c, ok := s.joined.Read(nil, r)
	if !ok {
		return &joinedCookie{}
	}
	return &c
}

// writeJoined sets the joined cookie. A cookie too large to send is not
// sent, and the device keeps the one it has.
func (s *Server) writeJoined(w http.ResponseWriter, r *http.Request, c *joinedCookie) {
	if err := s.joined.Write(w, *c); err != nil {
		s.log.Warn("join: the joined cookie was not written", "route", r.Pattern, "err", err)
	}
}

// joinerToken signs a joiner id for the guest form of a device that has
// none yet, so that a second tap sent before the first answer (and its
// cookie) arrives is recognised as the same device (joining.py
// joiner_token).
func (s *Server) joinerToken(joinerID string) string {
	return joinerID + "." + base64.RawURLEncoding.EncodeToString(s.tokenMAC(joinerID))
}

// readJoinerToken is the joiner id a token signs, or "" for a missing,
// forged or malformed one.
func (s *Server) readJoinerToken(token string) string {
	i := strings.LastIndexByte(token, '.')
	if i < 0 {
		return ""
	}
	id := token[:i]
	sig, err := base64.RawURLEncoding.DecodeString(token[i+1:])
	if err != nil || !hmac.Equal(sig, s.tokenMAC(id)) || !strings.HasPrefix(id, "g_") {
		return ""
	}
	return id
}

func (s *Server) tokenMAC(id string) []byte {
	m := hmac.New(sha256.New, s.tokenKey)
	m.Write([]byte(id))
	return m.Sum(nil)
}
