// Package payeebus is the payees as this computer knows them: the ones it
// has paid, the addresses it keeps for envelopes, and, when asked, the ones
// Reconcile has (docs/06-writing-a-check.md, "Payee addresses", and
// docs/03, "Payees").
//
// Reconcile keeps no addresses, so they are this computer's alone: kept the
// moment an envelope is printed with one, or saved on a payee's page,
// offered the next time, and never sent anywhere or drawn on a check's
// image. One address a name, whichever account paid them, and "Payee A" and
// "payee  a" are one payee.
package payeebus

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
)

// Address is the address an envelope to a payee was last printed with.
type Address struct {
	Payee     string   // the payee's name, as last printed
	Lines     []string // the address block, the name first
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

	// List is the addresses whose payee or lines contain q (every one for
	// ""), the most recently kept first, at most n.
	List(ctx context.Context, q string, n int) ([]Address, error)

	// Forget removes the address kept under key; none there is no error.
	Forget(ctx context.Context, key string) error
}

// Config is what the payees need. Checks is the register, for the payees
// paid from this computer and Reconcile's; nil lists addresses alone.
type Config struct {
	Store  Storer
	Checks *checkbus.Business
	Now    func() time.Time // time.Now when nil
}

// Business is the payees' rules.
type Business struct{ cfg Config }

// New makes one.
func New(cfg Config) *Business {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	return &Business{cfg: cfg}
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

	a, err := b.cfg.Store.Address(ctx, key)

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

	return b.cfg.Store.Keep(ctx, key, Address{
		Payee:     strings.TrimSpace(payee),
		Lines:     lines,
		UpdatedAt: b.cfg.Now(),
	})
}

// Forget forgets the address kept for payee. The payee's checks stay in
// the register, so a payee paid from here stays on the list, without one.
func (b *Business) Forget(ctx context.Context, payee string) error {
	key := Key(payee)
	if key == "" {
		return nil
	}

	return b.cfg.Store.Forget(ctx, key)
}

// Named is the names with an address kept that contain q, as their
// envelopes print them, the most recently kept first: for completing a
// name on the envelope page, where a donor is as good as a payee.
func (b *Business) Named(ctx context.Context, q string, n int) ([]string, error) {
	addresses, err := b.cfg.Store.List(ctx, strings.TrimSpace(q), n)
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(addresses))
	for _, a := range addresses {
		if len(a.Lines) > 0 {
			names = append(names, a.Lines[0])
		}
	}

	return names, nil
}

// Payee is one row of the Payees screen: a name this computer knows, by
// any of three ways, and what it knows of them.
type Payee struct {
	Name string // as last printed, or as Reconcile spells it

	// Last is the register's last check to them; Number 0 when this
	// computer has never paid them.
	Last checkbus.Check

	// Address is the address kept, the name first; nil for none.
	Address []string

	// InReconcile is a name found in Reconcile's list by the search, and
	// not otherwise known here.
	InReconcile bool
}

// listed is how many payees the screen shows: more than anyone scrolls
// through, and the search finds the rest.
const listed = 200

// Payees is the payees whose names contain q (every one for ""): the ones
// paid from this computer and the ones with an address kept, the most
// recent first; then, for a search, Reconcile's on the account that aren't
// either. One row a payee, however their name was typed.
func (b *Business) Payees(ctx context.Context, account, q string) ([]Payee, error) {
	q = strings.TrimSpace(q)

	rows := map[string]*Payee{}
	when := map[string]time.Time{} // the latest of a check printed or an address kept
	var order []string

	add := func(name string) *Payee {
		key := Key(name)
		if p, ok := rows[key]; ok {
			return p
		}

		rows[key] = &Payee{Name: name}
		order = append(order, key)

		return rows[key]
	}

	if b.cfg.Checks != nil {
		names, err := b.cfg.Checks.Payees(ctx, q, listed)
		if err != nil {
			return nil, err
		}

		for _, name := range names {
			c, ok, err := b.cfg.Checks.Defaults(ctx, name)
			if err != nil {
				return nil, err
			}

			p := add(name)
			if ok {
				p.Last = c
				when[Key(name)] = c.CreatedAt
			}
		}
	}

	addresses, err := b.cfg.Store.List(ctx, q, listed)
	if err != nil {
		return nil, err
	}

	for _, a := range addresses {
		p := add(a.Payee)
		p.Address = a.Lines

		if a.UpdatedAt.After(when[Key(a.Payee)]) {
			when[Key(a.Payee)] = a.UpdatedAt
		}

		if len(a.Lines) > 0 {
			p.Name = a.Lines[0] // the name as the envelope printed it
		}
	}

	// The most recent first: a check printed, or an address kept.
	slices.SortStableFunc(order, func(x, y string) int { return when[y].Compare(when[x]) })

	local := make([]Payee, 0, len(order))
	for _, key := range order {
		local = append(local, *rows[key])
	}

	if b.cfg.Checks == nil || q == "" {
		return local, nil
	}

	var theirs []Payee
	for _, name := range b.cfg.Checks.PayeesInBooks(ctx, account, q) {
		if _, ok := rows[Key(name)]; ok {
			continue
		}

		rows[Key(name)] = &Payee{}
		theirs = append(theirs, Payee{Name: name, InReconcile: true})
	}

	slices.SortFunc(theirs, func(x, y Payee) int { return cmp.Compare(Key(x.Name), Key(y.Name)) })

	return append(local, theirs...), nil
}
