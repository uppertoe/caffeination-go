package store

import (
	"database/sql/driver"
	"fmt"
	"strings"
	"time"
)

// timeLayout is how SQLAlchemy writes a DATETIME to SQLite: naive UTC with
// six digits of microseconds. The Go app writes the same text, so that the
// Python app can still read a database the Go app has written to.
const timeLayout = "2006-01-02 15:04:05.000000"

// Time is a UTC time stored as SQLAlchemy's DATETIME text. Its zero value
// is NULL, so it serves for nullable columns too: IsZero reports NULL.
type Time struct{ time.Time }

// At wraps t, in UTC.
func At(t time.Time) Time { return Time{t.UTC()} }

// Now is the current time, truncated to microseconds as SQLite keeps it.
func Now() Time { return Time{time.Now().UTC().Truncate(time.Microsecond)} }

// Value writes the time as SQLAlchemy does, or NULL for the zero time.
func (t Time) Value() (driver.Value, error) {
	if t.IsZero() {
		return nil, nil
	}
	return t.UTC().Format(timeLayout), nil
}

// Scan reads SQLAlchemy's text, with or without fractional seconds, and a
// "T" separator or a zone suffix, which other writers may have used.
func (t *Time) Scan(v any) error {
	switch x := v.(type) {
	case nil:
		*t = Time{}
		return nil
	case time.Time:
		*t = Time{x.UTC()}
		return nil
	case []byte:
		return t.parse(string(x))
	case string:
		return t.parse(x)
	}
	return fmt.Errorf("store: cannot read %T as a time", v)
}

func (t *Time) parse(s string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		*t = Time{}
		return nil
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999",
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02",
	} {
		if p, err := time.Parse(layout, s); err == nil {
			*t = Time{p.UTC()}
			return nil
		}
	}
	return fmt.Errorf("store: %q is not a time", s)
}
