package store

import (
	"context"
	"database/sql"
	"errors"
)

// DBTX is what the query functions need: the database itself or a
// transaction, so that a change of several statements can run as one.
//
// The database has a single connection (sqlitex.Open), so a query function
// never holds rows open while it runs another statement, and a caller never
// runs a statement on the database while it holds a transaction.
type DBTX interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// InTx runs fn in a transaction, committing if it returns nil.
func InTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// InTxWithoutForeignKeys runs fn in a transaction on a connection whose
// foreign keys are not enforced, then enforces them again. Only deleting a
// person needs it: their cancelled orders are kept, still naming them as
// the buyer, so that colleagues who joined are told the order was
// cancelled, as the Python app (which never enforced foreign keys) did.
func InTxWithoutForeignKeys(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer func() {
		if _, e := conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA foreign_keys = ON`); e != nil {
			err = errors.Join(err, e)
		}
	}()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// in is the SQL for "status IN" the live statuses, as a constant so that no
// query is built at run time.
const liveIn = `('open', 'ordered', 'on_the_way')`
