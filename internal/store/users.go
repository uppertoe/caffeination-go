package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"
)

// TouchInterval is how often a visit refreshes last_active_at at most, so a
// busy session is not a write per request (users.py TOUCH_INTERVAL).
const TouchInterval = time.Hour

// NewID makes a user id as Python's secrets.token_urlsafe(12) does: twelve
// random bytes as unpadded base64url, sixteen characters.
func NewID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on a supported platform
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// User reads one user; ok is false when there is none.
func (s *Store) User(ctx context.Context, id string) (User, bool, error) {
	u, err := ScanUser(s.db.QueryRowContext(ctx, `SELECT `+UserColumns+` FROM user WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	return u, err == nil, err
}

// TouchLastActive records a sign of life, at most once per TouchInterval,
// and returns the user as stored afterwards (users.py touch_last_active).
func (s *Store) TouchLastActive(ctx context.Context, u User, now Time) (User, error) {
	if !u.LastActiveAt.IsZero() && now.Sub(u.LastActiveAt.Time) < TouchInterval {
		return u, nil
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE user SET last_active_at = ? WHERE id = ?`, now, u.ID); err != nil {
		return u, err
	}
	u.LastActiveAt = now
	return u, nil
}
