package checkdb_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
	"github.com/jroedel/reconcile-checks/business/domain/check/stores/checkdb"
	"github.com/jroedel/reconcile-checks/foundation/sqldb"
)

// Init runs at every start, on a register that already holds checks.
func TestInitRunsAgainOnARegisterWithChecks(t *testing.T) {
	db, err := sqldb.Open(filepath.Join(t.TempDir(), "register.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := checkdb.Init(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	if _, err := db.ExecContext(t.Context(), `
INSERT INTO checks (account, number, written_on, payee, amount, state, created_at)
VALUES ('checking-a', 1043, '2026-11-20', 'Payee A Plumbing', 123450, 'printed', 1)`); err != nil {
		t.Fatal(err)
	}

	if err := checkdb.Init(t.Context(), db); err != nil {
		t.Fatalf("a second Init: %v", err)
	}

	if err := sqldb.CheckSchema(t.Context(), db, checkdb.Expected); err != nil {
		t.Fatal(err)
	}

	var n int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM checks`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d checks after a second Init (%v); want the one", n, err)
	}
}

// What is true of every check there will ever be is refused by the table
// itself, whatever writes to it.
func TestTheTableRefusesANumberOrAmountBelowOne(t *testing.T) {
	db, err := sqldb.Open(filepath.Join(t.TempDir(), "register.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := checkdb.Init(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	for _, row := range [][2]int{{0, 100}, {-1, 100}, {1043, 0}, {1043, -100}} {
		_, err := db.ExecContext(t.Context(), `
INSERT INTO checks (account, number, written_on, payee, amount, state, created_at)
VALUES ('checking-a', ?, '2026-11-20', 'Payee A', ?, 'printed', 1)`, row[0], row[1])
		if err == nil {
			t.Errorf("number %d, amount %d was accepted", row[0], row[1])
		}
	}
}

// The register as it stood before check_files, written out literally and not
// taken from Init: a register that already holds checks must open on the
// version that adds the table (CLAUDE.md, "When there is a database").
const registerBeforeAttachments = `
CREATE TABLE checks (
    account        TEXT    NOT NULL,
    number         INTEGER NOT NULL CHECK (number > 0),
    written_on     TEXT    NOT NULL,
    payee          TEXT    NOT NULL,
    amount         INTEGER NOT NULL CHECK (amount > 0),
    memo           TEXT    NOT NULL DEFAULT '',
    stub_note      TEXT    NOT NULL DEFAULT '',
    state          TEXT    NOT NULL,
    created_at     INTEGER NOT NULL,
    printed_at     INTEGER,
    voided_at      INTEGER,
    void_reason    TEXT    NOT NULL DEFAULT '',
    reprint_of     INTEGER,
    sent_at        INTEGER,
    void_sent_at   INTEGER,
    reconcile_id   TEXT    NOT NULL DEFAULT '',
    reconcile_url  TEXT    NOT NULL DEFAULT '',
    send_attempts  INTEGER NOT NULL DEFAULT 0,
    next_try       INTEGER,
    refusal        TEXT    NOT NULL DEFAULT '',
    conflict       TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (account, number)
) STRICT;
CREATE INDEX checks_created ON checks (created_at);
INSERT INTO checks (account, number, written_on, payee, amount, state, created_at)
VALUES ('checking-a', 1043, '2026-11-20', 'Payee A Plumbing', 123450, 'printed', 1);
`

func TestARegisterFromBeforeAttachmentsGainsTheTableAndKeepsItsChecks(t *testing.T) {
	db, err := sqldb.Open(filepath.Join(t.TempDir(), "register.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.ExecContext(t.Context(), registerBeforeAttachments); err != nil {
		t.Fatal(err)
	}

	if err := checkdb.Init(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	if err := sqldb.CheckSchema(t.Context(), db, checkdb.Expected); err != nil {
		t.Fatal(err)
	}

	s := checkdb.NewStore(db)

	if _, err := s.Get(t.Context(), "checking-a", 1043); err != nil {
		t.Fatalf("the check from before is gone: %v", err)
	}

	if files, err := s.FilesOf(t.Context(), "checking-a", 1043); err != nil || len(files) != 0 {
		t.Errorf("a check from before has files %v (%v)", files, err)
	}
}

func TestAChecksFilesFollowItsNumberAndGoWhenItDoes(t *testing.T) {
	db, err := sqldb.Open(filepath.Join(t.TempDir(), "register.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := checkdb.Init(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	s := checkdb.NewStore(db)

	for _, n := range []int{1043, 1044} {
		if err := s.Claim(ctx, checkbus.Check{
			Account: "checking-a", Number: n, WrittenOn: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC),
			Payee: "Payee A Plumbing", Amount: 123450, State: checkbus.Printing, CreatedAt: time.UnixMilli(1),
		}); err != nil {
			t.Fatal(err)
		}
	}

	files := []checkbus.Attachment{
		{Position: 1, Name: "invoice.pdf", Type: "application/pdf", SHA256: strings.Repeat("a", 64), Size: 10},
		{Position: 2, Name: "quote.png", Type: "image/png", SHA256: strings.Repeat("b", 64), Size: 20},
	}

	if err := s.AddFiles(ctx, "checking-a", 1043, files); err != nil {
		t.Fatal(err)
	}

	// All or none: a second file at a place taken keeps nothing of the batch.
	bad := []checkbus.Attachment{files[0], files[1]}
	bad[0].Position, bad[1].Position = 5, 5

	if err := s.AddFiles(ctx, "checking-a", 1044, bad); err == nil {
		t.Error("two files at one place were listed")
	}

	if got, _ := s.FilesOf(ctx, "checking-a", 1044); len(got) != 0 {
		t.Errorf("a refused batch left %d files", len(got))
	}

	got, err := s.FilesOf(ctx, "checking-a", 1043)
	if err != nil || len(got) != 2 || got[0].Name != "invoice.pdf" || got[1].Position != 2 || got[1].Type != "image/png" || got[0].Size != 10 || !got[0].SentAt.IsZero() {
		t.Fatalf("FilesOf = %+v (%v)", got, err)
	}

	// A file of a check that isn't there has no check to belong to.
	if err := s.AddFiles(ctx, "checking-a", 999, files[:1]); err == nil {
		t.Error("a file was listed for a check that does not exist")
	}

	if err := s.Renumber(ctx, "checking-a", 1043, 1042); err != nil {
		t.Fatal(err)
	}

	if got, _ := s.FilesOf(ctx, "checking-a", 1042); len(got) != 2 {
		t.Errorf("%d files under the corrected number, want 2", len(got))
	}

	if got, _ := s.FilesOf(ctx, "checking-a", 1043); len(got) != 0 {
		t.Errorf("%d files still under the old number", len(got))
	}

	if err := s.Unclaim(ctx, "checking-a", 1042); err != nil {
		t.Fatal(err)
	}

	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM check_files`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d files listed for a check taken back (%v)", n, err)
	}
}
