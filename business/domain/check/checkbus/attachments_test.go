package checkbus_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
)

// Invented files of each kind the check takes. n makes each one's bytes its
// own, so that two of them are two files.
func pngFile(t *testing.T, n int) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: uint8(n), G: uint8(n >> 8), A: 255})

	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}

	return b.Bytes()
}

func jpegFile(t *testing.T, n int) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(1, 1, color.RGBA{R: uint8(n), A: 255})

	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}

	return b.Bytes()
}

func pdfFile(n int) []byte { return fmt.Appendf(nil, "%%PDF-1.4\n%% invoice %d\n%%%%EOF\n", n) }

func heicFile(n int) []byte {
	return append([]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"), byte(n))
}

func webpFile(n int) []byte {
	return append([]byte("RIFF\x1a\x00\x00\x00WEBPVP8 \x0e\x00\x00\x00"), bytes.Repeat([]byte{byte(n)}, 14)...)
}

func (e *env) attach(t *testing.T, draft, name string, data []byte) (checkbus.Attachment, error) {
	t.Helper()

	return e.bus.AddAttachment(t.Context(), draft, name, bytes.NewReader(data))
}

func (e *env) mustAttach(t *testing.T, draft, name string, data []byte) checkbus.Attachment {
	t.Helper()

	a, err := e.attach(t, draft, name, data)
	if err != nil {
		t.Fatalf("attaching %s: %v", name, err)
	}

	return a
}

func names(as []checkbus.Attachment) []string {
	var out []string
	for _, a := range as {
		out = append(out, a.Name)
	}

	return out
}

func TestAFileIsJudgedByWhatIsInItNotByItsName(t *testing.T) {
	t.Parallel()

	e := setup(t)
	draft := checkbus.NewDraft()

	for _, tc := range []struct {
		name string
		data []byte
		typ  string
	}{
		{"invoice.png", pngFile(t, 1), "image/png"},
		{"photo.jpg", jpegFile(t, 2), "image/jpeg"},
		{"scan.webp", webpFile(3), "image/webp"},
		{"camera.heic", heicFile(4), "image/heic"},
		{"invoice 8812.pdf", pdfFile(5), "application/pdf"},
		// The name lies the other way: a PDF called .txt is a PDF.
		{"notes.txt", pdfFile(6), "application/pdf"},
	} {
		a, err := e.attach(t, draft, tc.name, tc.data)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}

		if a.Type != tc.typ || a.Name != tc.name || a.Size != int64(len(tc.data)) || len(a.SHA256) != 64 {
			t.Errorf("%s was kept as %+v; want type %s", tc.name, a, tc.typ)
		}
	}

	for name, data := range map[string][]byte{
		"program.pdf":  []byte("MZ\x90\x00 not a PDF, whatever it is called"),
		"page.png":     []byte("<html><body>not a picture</body></html>"),
		"empty.pdf":    nil,
		"too-big.pdf":  append([]byte("%PDF-1.4\n"), make([]byte, checkbus.MaxAttachmentSize)...),
		"notes.txt":    []byte("plain words"),
		"almost.heic":  []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00"),
		"archive.zip":  []byte("PK\x03\x04 and the rest"),
		"movie.gif":    []byte("GIF89a\x01\x00\x01\x00"),
		"unknown.jpeg": nil,
	} {
		_, err := e.attach(t, draft, name, data)

		inv, ok := errors.AsType[checkbus.Invalid](err)
		if !ok || inv.Field != "attachments" || inv.Sentence == "" {
			t.Errorf("%s: err = %v; want a refusal beside the attachments", name, err)
		}
	}

	if got, _ := e.bus.Attachments(draft); len(got) != 6 {
		t.Errorf("%d files in the draft after the refusals, want the 6 that were taken", len(got))
	}
}

func TestAtMostTenFilesAndNoFileTwice(t *testing.T) {
	t.Parallel()

	e := setup(t)
	draft := checkbus.NewDraft()

	for i := range checkbus.MaxAttachments {
		e.mustAttach(t, draft, fmt.Sprintf("invoice-%d.pdf", i), pdfFile(i))
	}

	_, err := e.attach(t, draft, "one-more.pdf", pdfFile(99))
	if inv, ok := errors.AsType[checkbus.Invalid](err); !ok || !strings.Contains(inv.Sentence, "at most 10") {
		t.Errorf("an eleventh file: err = %v; want it to say at most 10", err)
	}

	// Removing one makes room, and the one removed is the one that goes.
	got, _ := e.bus.Attachments(draft)
	if err := e.bus.RemoveAttachment(draft, got[3].Position); err != nil {
		t.Fatal(err)
	}

	added := e.mustAttach(t, draft, "one-more.pdf", pdfFile(99))
	if added.Position <= got[9].Position {
		t.Errorf("the new file is number %d, after the last of the old, %d: a number was reused", added.Position, got[9].Position)
	}

	// The same bytes twice, under any name, is one file.
	other := checkbus.NewDraft()
	e.mustAttach(t, other, "a.pdf", pdfFile(1))

	_, err = e.attach(t, other, "b.pdf", pdfFile(1))
	if inv, ok := errors.AsType[checkbus.Invalid](err); !ok || !strings.Contains(inv.Sentence, "already attached") {
		t.Errorf("the same file twice: err = %v", err)
	}
}

func TestAFileForAFormThatIsGoneIsRefused(t *testing.T) {
	t.Parallel()

	e := setup(t)

	for _, draft := range []string{"", "../x", "abc", strings.Repeat("g", 32), strings.Repeat("A", 32)} {
		_, err := e.attach(t, draft, "a.pdf", pdfFile(1))
		if _, ok := errors.AsType[checkbus.Invalid](err); !ok {
			t.Errorf("a file was accepted for the draft %q (%v)", draft, err)
		}
	}

	nc := form(1043)
	nc.Draft = "../../etc"

	if _, _, err := e.bus.Write(t.Context(), nc); err == nil {
		t.Error("a check was written with a draft that is no draft's name")
	}

	if _, err := e.bus.Get(t.Context(), "checking-a", 1043); !errors.Is(err, checkbus.ErrNotFound) {
		t.Error("a refused draft left the number taken")
	}
}

func TestNamesAreCleanedAndNeverMakeAPath(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"invoice.pdf":                  "invoice.pdf",
		`C:\Users\someone\invoice.pdf`: "invoice.pdf",
		"../../etc/passwd":             "passwd",
		"  spaced name.png  ":          "spaced name.png",
		"line\nbreak\x00.pdf":          "linebreak.pdf",
		"":                             "file",
		"/":                            "file",
		strings.Repeat("é", 300):       strings.Repeat("é", checkbus.MaxNameRunes),
	} {
		if got := checkbus.CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q; want %q", in, got, want)
		}
	}
}

func TestTheFilesPrintWithTheCheckInTheOrderPicked(t *testing.T) {
	t.Parallel()

	e := setup(t)
	draft := checkbus.NewDraft()

	e.mustAttach(t, draft, "first.pdf", pdfFile(1))
	second := e.mustAttach(t, draft, "second.png", pngFile(t, 2))
	e.mustAttach(t, draft, "third.jpg", jpegFile(t, 3))

	// Taken out before Print: the rest close up, from 1, without a gap.
	if err := e.bus.RemoveAttachment(draft, second.Position); err != nil {
		t.Fatal(err)
	}

	nc := form(1043)
	nc.Draft = draft
	c := e.write(t, nc, true)

	got, err := e.bus.CheckAttachments(t.Context(), c.Account, c.Number)
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"first.pdf", "third.jpg"}; !equalStrings(names(got), want) {
		t.Fatalf("the check keeps %v; want %v", names(got), want)
	}

	for i, a := range got {
		if a.Position != i+1 || !a.SentAt.IsZero() {
			t.Errorf("file %d is %+v; want position %d, not sent", i, a, i+1)
		}

		p, err := e.files.AttachmentPath(c.Account, c.Number, a)
		if err != nil {
			t.Fatal(err)
		}

		if b, err := os.ReadFile(p); err != nil || int64(len(b)) != a.Size {
			t.Errorf("%s: %d bytes (%v); want %d", filepath.Base(p), len(b), err, a.Size)
		}
	}

	// A check with none picked has none, and is no different for it.
	e.write(t, form(1044), true)

	if none, err := e.bus.CheckAttachments(t.Context(), "checking-a", 1044); err != nil || len(none) != 0 {
		t.Errorf("a check with no files has %v (%v)", none, err)
	}
}

func equalStrings(a, b []string) bool { return strings.Join(a, "\x00") == strings.Join(b, "\x00") }

func TestACheckTakenBackTakesItsFilesAndLeavesTheFormWhole(t *testing.T) {
	t.Parallel()

	e := setup(t)
	draft := checkbus.NewDraft()
	e.mustAttach(t, draft, "invoice.pdf", pdfFile(1))

	nc := form(1043)
	nc.Draft = draft
	e.write(t, nc, false)

	kept, _ := e.bus.CheckAttachments(t.Context(), "checking-a", 1043)
	if len(kept) != 1 {
		t.Fatalf("%d files kept, want 1", len(kept))
	}

	dir := filepath.Dir(e.file("checking-a", 1043, "pdf"))
	folder := filepath.Join(dir, "1043.files")

	if !exists(folder) {
		t.Fatal("no folder of attachments beside the check")
	}

	if err := e.bus.Abandon(t.Context(), "checking-a", 1043); err != nil {
		t.Fatal(err)
	}

	if exists(folder) {
		t.Error("the abandoned check's attachments are still on the disk")
	}

	if left, _ := e.bus.CheckAttachments(t.Context(), "checking-a", 1043); len(left) != 0 {
		t.Errorf("the register still lists %d files of a check taken back", len(left))
	}

	// The printer refused, so the form comes back: with its files.
	if got, _ := e.bus.Attachments(draft); len(got) != 1 {
		t.Errorf("the draft has %d files after the check was taken back, want its 1", len(got))
	}

	// And the number can be used again, with the same files.
	e.write(t, nc, true)

	if again, _ := e.bus.CheckAttachments(t.Context(), "checking-a", 1043); len(again) != 1 {
		t.Errorf("printing again kept %d files, want 1", len(again))
	}
}

func TestACorrectedNumberTakesItsFiles(t *testing.T) {
	t.Parallel()

	e := setup(t)
	draft := checkbus.NewDraft()
	e.mustAttach(t, draft, "invoice.pdf", pdfFile(1))
	e.mustAttach(t, draft, "quote.png", pngFile(t, 2))

	nc := form(1043)
	nc.Draft = draft
	e.write(t, nc, true)

	if err := e.bus.Renumber(t.Context(), "checking-a", 1043, 1042); err != nil {
		t.Fatal(err)
	}

	moved, _ := e.bus.CheckAttachments(t.Context(), "checking-a", 1042)
	if want := []string{"invoice.pdf", "quote.png"}; !equalStrings(names(moved), want) {
		t.Fatalf("check 1042 has %v; want %v", names(moved), want)
	}

	for _, a := range moved {
		p, _ := e.files.AttachmentPath("checking-a", 1042, a)
		if !exists(p) {
			t.Errorf("%s did not move with the check", filepath.Base(p))
		}
	}

	if old, _ := e.bus.CheckAttachments(t.Context(), "checking-a", 1043); len(old) != 0 {
		t.Error("files are still listed under the old number")
	}

	if exists(filepath.Join(filepath.Dir(e.file("checking-a", 1042, "pdf")), "1043.files")) {
		t.Error("the old number's folder is still there")
	}
}

func TestAReprintCarriesTheFilesToADraftOfItsOwn(t *testing.T) {
	t.Parallel()

	e := setup(t)
	draft := checkbus.NewDraft()
	e.mustAttach(t, draft, "invoice.pdf", pdfFile(1))
	e.mustAttach(t, draft, "quote.png", pngFile(t, 2))

	nc := form(1043)
	nc.Draft = draft
	e.write(t, nc, false)

	if err := e.bus.Void(t.Context(), "checking-a", 1043, "jam"); err != nil {
		t.Fatal(err)
	}

	again, err := e.bus.Reprint(t.Context(), "checking-a", 1043)
	if err != nil {
		t.Fatal(err)
	}

	if !checkbus.ValidDraft(again.Draft) || again.Draft == draft {
		t.Fatalf("the reprint's draft is %q; want one of its own", again.Draft)
	}

	got, _ := e.bus.Attachments(again.Draft)
	if want := []string{"invoice.pdf", "quote.png"}; !equalStrings(names(got), want) {
		t.Fatalf("the reprint's draft has %v; want %v", names(got), want)
	}

	// Printed again, the new check keeps them and the voided one still has its own.
	e.write(t, again, true)

	for _, n := range []int{1043, again.Number} {
		if kept, _ := e.bus.CheckAttachments(t.Context(), "checking-a", n); len(kept) != 2 {
			t.Errorf("check %d keeps %d files, want 2", n, len(kept))
		}
	}

	// A check with no files reprints with no draft.
	e.write(t, form(1050), false)
	_ = e.bus.Void(t.Context(), "checking-a", 1050, "jam")

	plain, err := e.bus.Reprint(t.Context(), "checking-a", 1050)
	if err != nil || plain.Draft != "" {
		t.Errorf("a reprint of a check with no files has the draft %q (%v)", plain.Draft, err)
	}
}

func TestADraftNobodyTouchedIsSweptAndOtherFoldersAreLeftAlone(t *testing.T) {
	t.Parallel()

	e := setup(t)
	old, fresh := checkbus.NewDraft(), checkbus.NewDraft()
	e.mustAttach(t, old, "old.pdf", pdfFile(1))
	e.mustAttach(t, fresh, "fresh.pdf", pdfFile(2))

	stray := filepath.Join(e.dir, "drafts", "not-a-draft")
	if err := os.MkdirAll(stray, 0o700); err != nil {
		t.Fatal(err)
	}

	stale := today.Add(-2 * checkbus.DraftLife)
	for _, d := range []string{filepath.Join(e.dir, "drafts", old), stray} {
		if err := os.Chtimes(d, stale, stale); err != nil {
			t.Fatal(err)
		}
	}

	if err := e.bus.SweepDrafts(); err != nil {
		t.Fatal(err)
	}

	if got, _ := e.bus.Attachments(old); len(got) != 0 {
		t.Error("a draft two days old was kept")
	}

	if got, _ := e.bus.Attachments(fresh); len(got) != 1 {
		t.Error("a draft in use was swept")
	}

	if !exists(stray) {
		t.Error("a folder that is no draft's was deleted")
	}
}

// brokenDrafts keeps nothing when a check prints.
type brokenDrafts struct{ checkbus.Drafts }

func (brokenDrafts) Copy(string, string, int) ([]checkbus.Attachment, error) {
	return nil, errors.New("the disk is full")
}

func TestACheckWhoseFilesCantBeKeptIsTakenBackWhole(t *testing.T) {
	t.Parallel()

	e := setup(t)
	draft := checkbus.NewDraft()
	e.mustAttach(t, draft, "invoice.pdf", pdfFile(1))

	bus := checkbus.New(checkbus.Config{
		Store:    e.store,
		Files:    e.files,
		Drafts:   brokenDrafts{checkfilesDrafts(e)},
		Accounts: accounts{"checking-a": {Key: "checking-a", Last4: "1234", Stock: "walmart-voucher-top"}},
		Now:      func() time.Time { return today },
	})

	nc := form(1043)
	nc.Draft = draft

	if _, _, err := bus.Write(t.Context(), nc); err == nil || !strings.Contains(err.Error(), "not printed") {
		t.Errorf("err = %v; want it to say the check was not printed", err)
	}

	if _, err := e.bus.Get(t.Context(), "checking-a", 1043); !errors.Is(err, checkbus.ErrNotFound) {
		t.Error("the claim was left behind")
	}

	if exists(e.file("checking-a", 1043, "pdf")) || exists(e.file("checking-a", 1043, "png")) {
		t.Error("the check's files were left behind")
	}
}
