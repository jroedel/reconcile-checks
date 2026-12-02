// Package payeedb keeps the payees' addresses in the register, beside the
// checks (docs/06-writing-a-check.md, "Payee addresses").
package payeedb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jroedel/reconcile-checks/business/domain/payee/payeebus"
	"github.com/jroedel/reconcile-checks/foundation/sqldb"
)

// Store is the SQLite implementation of payeebus.Storer.
type Store struct {
	db *sql.DB
}

// NewStore makes one.
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

var _ payeebus.Storer = (*Store)(nil)

// Expected is what CheckSchema verifies at startup and on every /healthz.
var Expected = sqldb.Expected{
	"payee_addresses": {"key", "payee", "address", "updated_at"},
}

// Init creates the table. Idempotent, run at every startup, after the
// checks' (it refers to nothing, so the order is only tidiness).
//
// The address is the block as printed, its lines joined by newlines: it is
// only ever read and written whole. updated_at is Unix milliseconds.
func Init(ctx context.Context, db *sql.DB) error {
	const schema = `
CREATE TABLE IF NOT EXISTS payee_addresses (
    -- The payee's name folded for case and spaces (payeebus.Key).
    key         TEXT    NOT NULL PRIMARY KEY,
    payee       TEXT    NOT NULL,
    address     TEXT    NOT NULL,
    updated_at  INTEGER NOT NULL
) STRICT;
`

	if _, err := db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("creating the register's payee addresses table: %w", err)
	}

	return nil
}

// Address is the address kept under key.
func (s *Store) Address(ctx context.Context, key string) (payeebus.Address, error) {
	var (
		a       payeebus.Address
		address string
		updated int64
	)

	err := s.db.QueryRowContext(ctx, `SELECT payee, address, updated_at FROM payee_addresses WHERE key = ?`, key).
		Scan(&a.Payee, &address, &updated)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return payeebus.Address{}, payeebus.ErrNotFound
	case err != nil:
		return payeebus.Address{}, fmt.Errorf("reading a payee's address: %w", err)
	}

	a.Lines = strings.Split(address, "\n")
	a.UpdatedAt = time.UnixMilli(updated)

	return a, nil
}

// Keep keeps a under key, replacing what was there: one statement, so two
// envelopes printed at once leave one address or the other, never half.
func (s *Store) Keep(ctx context.Context, key string, a payeebus.Address) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO payee_addresses (key, payee, address, updated_at) VALUES (?, ?, ?, ?)
ON CONFLICT (key) DO UPDATE SET payee = excluded.payee, address = excluded.address, updated_at = excluded.updated_at`,
		key, a.Payee, strings.Join(a.Lines, "\n"), a.UpdatedAt.UnixMilli())
	if err != nil {
		return fmt.Errorf("keeping a payee's address: %w", err)
	}

	return nil
}
