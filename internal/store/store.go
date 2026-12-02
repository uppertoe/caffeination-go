// Package store holds caffeine's data in SQLite, in the database the Python
// app created and still could read. Keep one file per concern. Every query
// takes its values as parameters: never build SQL from strings.
package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"

	"github.com/uppertoe/vps-app-kit/sqlitex"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Store wraps the database.
type Store struct {
	db   *sql.DB
	path string
}

// Open opens the database at path, checks it, runs the migrations and the
// Python app's start-up tidy-ups.
func Open(ctx context.Context, path string) (*Store, error) {
	db, err := sqlitex.Open(path)
	if err != nil {
		return nil, err
	}
	if err := sqlitex.Check(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	sub, _ := fs.Sub(migrations, "migrations")
	if err := sqlitex.Migrate(ctx, db, sub); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db: db, path: path}
	if err := s.tidy(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Path is the live database's path, for the snapshot.
func (s *Store) Path() string { return s.path }

// DB is the database, for the packages that hold their own queries.
func (s *Store) DB() *sql.DB { return s.db }

// tidy does what the Python app's init_db does on every start once the
// tables exist: it removes unnamed people left from before unnamed visitors
// stopped being written (with their orders and drinks), and gives every
// roster drink saved before the drink history existed a first history row,
// while that history is empty. Both are no-ops on a current database.
func (s *Store) tidy(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM orderitem WHERE order_id IN (SELECT g.id FROM grouporder g JOIN user u ON u.id = g.owner_id WHERE u.display_name IS NULL)`,
		`DELETE FROM grouporder WHERE owner_id IN (SELECT id FROM user WHERE display_name IS NULL)`,
		`DELETE FROM saveddrink WHERE user_id IN (SELECT id FROM user WHERE display_name IS NULL)`,
		`DELETE FROM user WHERE display_name IS NULL`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("store: start-up tidy: %w", err)
		}
	}
	var one int
	switch err := tx.QueryRowContext(ctx, `SELECT 1 FROM drinkchange LIMIT 1`).Scan(&one); err {
	case sql.ErrNoRows:
		if _, err := tx.ExecContext(ctx, `INSERT INTO drinkchange (user_id, changed_at, base_id, temp, size, milk,
			strength, sweetener, length, shots, own_cup)
			SELECT s.user_id, s.updated_at, s.base_id, s.temp, s.size, s.milk,
			s.strength, s.sweetener, s.length, s.shots, s.own_cup
			FROM saveddrink s JOIN user u ON u.id = s.user_id WHERE u.one_off = 0`); err != nil {
			return fmt.Errorf("store: seeding the drink history: %w", err)
		}
	case nil:
	default:
		return err
	}
	return tx.Commit()
}
