// Package payeebus keeps a payee's address, for the envelope a check is
// mailed in (docs/06-writing-a-check.md, "Payee addresses").
//
// Reconcile keeps no addresses, so they are this computer's alone: kept the
// moment an envelope is printed with one, offered the next time, and never
// sent anywhere or drawn on a check's image. One address a payee, whichever
// account paid them, and "Payee A" and "payee  a" are one payee.
package payeebus

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Address is the address an envelope to a payee was last printed with.
type Address struct {
	Payee     string   // the payee's name, as last printed
	Lines     []string // the address block, the name usually first
	UpdatedAt time.Time
}

// ErrNotFound is a payee with no address kept.
var ErrNotFound = errors.New("no address is kept for that payee")

// Storer keeps the addresses (stores/payeedb).
type Storer interface {
	// Address is the address kept under key, or ErrNotFound.
	Address(ctx context.Context, key string) (Address, error)

	// Keep keeps a under key, replacing what was there, in one statement.
	Keep(ctx context.Context, key string, a Address) error
}

// Business is the addresses' rules.
type Business struct {
	store Storer
	now   func() time.Time
}

// New makes one. now is the clock, time.Now when nil.
func New(store Storer, now func() time.Time) *Business {
	if now == nil {
		now = time.Now
	}

	return &Business{store: store, now: now}
}

// Key is a payee's name folded for case and spaces: what one payee's
// address is kept under, however the name was typed. Reconcile matches a
// payee without regard to case too (docs/09).
func Key(payee string) string {
	return strings.ToLower(strings.Join(strings.Fields(payee), " "))
}

// Address is the address kept for payee, and whether there is one.
func (b *Business) Address(ctx context.Context, payee string) (Address, bool, error) {
	key := Key(payee)
	if key == "" {
		return Address{}, false, nil
	}

	a, err := b.store.Address(ctx, key)

	switch {
	case errors.Is(err, ErrNotFound):
		return Address{}, false, nil
	case err != nil:
		return Address{}, false, err
	}

	return a, true, nil
}

// Keep keeps lines as payee's address, the one offered next time. A payee
// with no name, or an address with no lines, keeps nothing.
func (b *Business) Keep(ctx context.Context, payee string, lines []string) error {
	key := Key(payee)
	if key == "" || len(lines) == 0 {
		return nil
	}

	return b.store.Keep(ctx, key, Address{
		Payee:     strings.TrimSpace(payee),
		Lines:     lines,
		UpdatedAt: b.now(),
	})
}
