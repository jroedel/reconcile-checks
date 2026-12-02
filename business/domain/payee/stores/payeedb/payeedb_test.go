package payeedb_test

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jroedel/reconcile-checks/business/domain/payee/payeebus"
	"github.com/jroedel/reconcile-checks/business/domain/payee/stores/payeedb"
	"github.com/jroedel/reconcile-checks/foundation/sqldb"
)

// An invented payee and address (CLAUDE.md, "This repository is public").
func TestAnAddressIsKeptForAPayeeHoweverTyped(t *testing.T) {
	t.Parallel()

	db, err := sqldb.Open(filepath.Join(t.TempDir(), "register.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Init runs at every start, on a register that already has addresses.
	for range 2 {
		if err := payeedb.Init(t.Context(), db); err != nil {
			t.Fatal(err)
		}
	}

	if err := sqldb.CheckSchema(t.Context(), db, payeedb.Expected); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	b := payeebus.New(payeebus.Config{Store: payeedb.NewStore(db), Now: func() time.Time { return now }})

	if _, ok, err := b.Address(t.Context(), "Payee A Plumbing"); ok || err != nil {
		t.Fatalf("an empty register has an address (%v)", err)
	}

	first := []string{"Payee A Plumbing", "100 Main St", "Town, ST 00000"}
	if err := b.Keep(t.Context(), "Payee A Plumbing", first); err != nil {
		t.Fatal(err)
	}

	a, ok, err := b.Address(t.Context(), "  payee a   PLUMBING ")
	if err != nil || !ok || !slices.Equal(a.Lines, first) || a.Payee != "Payee A Plumbing" || !a.UpdatedAt.Equal(now) {
		t.Fatalf("the address back is %+v, %v, %v", a, ok, err)
	}

	// Printed again with another address: that one is offered next.
	now = now.Add(time.Hour)
	moved := []string{"Payee A Plumbing", "Attn: Accounts", "200 Oak Ave", "Town, ST 00000"}
	if err := b.Keep(t.Context(), "payee a plumbing", moved); err != nil {
		t.Fatal(err)
	}

	if a, _, _ := b.Address(t.Context(), "Payee A Plumbing"); !slices.Equal(a.Lines, moved) || a.Payee != "payee a plumbing" || !a.UpdatedAt.Equal(now) {
		t.Errorf("after moving, %+v", a)
	}

	var n int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM payee_addresses`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d rows for one payee (%v)", n, err)
	}

	// No name, or no lines, keeps nothing.
	if err := b.Keep(t.Context(), " ", first); err != nil {
		t.Fatal(err)
	}
	if err := b.Keep(t.Context(), "Payee B", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := b.Address(t.Context(), "Payee B"); ok {
		t.Error("an empty address was kept")
	}
}

func TestAddressesAreListedNewestFirstAndForgotten(t *testing.T) {
	t.Parallel()

	db, err := sqldb.Open(filepath.Join(t.TempDir(), "register.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := payeedb.Init(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	b := payeebus.New(payeebus.Config{Store: payeedb.NewStore(db), Now: func() time.Time { return now }})

	for _, a := range [][]string{
		{"Payee A Plumbing", "100 Main St", "Town, ST 00000"},
		{"Donor C", "12 Elm St", "Town, ST 00000"},
		{"100% Payee_D", "1 Oak Ave", "City, ST 00000"},
	} {
		now = now.Add(time.Minute)
		if err := b.Keep(t.Context(), a[0], a); err != nil {
			t.Fatal(err)
		}
	}

	store := payeedb.NewStore(db)
	names := func(q string) []string {
		t.Helper()

		got, err := store.List(t.Context(), q, 10)
		if err != nil {
			t.Fatal(err)
		}

		var out []string
		for _, a := range got {
			out = append(out, a.Payee)
		}

		return out
	}

	if got := names(""); !slices.Equal(got, []string{"100% Payee_D", "Donor C", "Payee A Plumbing"}) {
		t.Errorf("every address, newest first: %q", got)
	}

	// By name or by a line of the address, ignoring case; % and _ are
	// letters, not wildcards.
	if got := names("ELM"); !slices.Equal(got, []string{"Donor C"}) {
		t.Errorf("by a line: %q", got)
	}
	if got := names("0%"); !slices.Equal(got, []string{"100% Payee_D"}) {
		t.Errorf("%%: %q", got)
	}
	if got := names("e_d"); !slices.Equal(got, []string{"100% Payee_D"}) {
		t.Errorf("_: %q", got)
	}

	if err := b.Forget(t.Context(), "donor  c"); err != nil {
		t.Fatal(err)
	}
	if err := b.Forget(t.Context(), "Nobody"); err != nil {
		t.Errorf("forgetting what isn't there: %v", err)
	}

	if got := names(""); !slices.Equal(got, []string{"100% Payee_D", "Payee A Plumbing"}) {
		t.Errorf("after forgetting Donor C: %q", got)
	}
}
