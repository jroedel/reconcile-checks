package checkfiles_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
	"github.com/jroedel/reconcile-checks/business/domain/check/stores/checkfiles"
)

func TestSaveRenameRemove(t *testing.T) {
	dir := t.TempDir()
	f := checkfiles.New(dir)

	if err := f.Save("checking-a", 1043, []byte("%PDF-"), []byte("png")); err != nil {
		t.Fatal(err)
	}

	pdf := filepath.Join(dir, "checking-a", "1043.pdf")
	if b, err := os.ReadFile(pdf); err != nil || string(b) != "%PDF-" {
		t.Fatalf("the PDF is %q (%v)", b, err)
	}

	// Nothing but the two files: no temporary file left behind.
	if es, _ := os.ReadDir(filepath.Join(dir, "checking-a")); len(es) != 2 {
		t.Errorf("%d files in the account's folder, want 2", len(es))
	}

	if err := f.Save("checking-a", 1044, []byte("other"), []byte("other")); err != nil {
		t.Fatal(err)
	}

	if err := f.Rename("checking-a", 1043, 1044); err == nil {
		t.Error("a rename overwrote another check's files")
	}

	if err := f.Rename("checking-a", 1043, 1042); err != nil {
		t.Fatal(err)
	}

	if b, _ := os.ReadFile(filepath.Join(dir, "checking-a", "1042.pdf")); string(b) != "%PDF-" {
		t.Error("the PDF did not move to 1042")
	}

	// Again, after it already moved: nothing to do, and no error.
	if err := f.Rename("checking-a", 1043, 1042); err != nil {
		t.Errorf("a rename run again: %v", err)
	}

	if err := f.Remove("checking-a", 1042); err != nil {
		t.Fatal(err)
	}

	if err := f.Remove("checking-a", 1042); err != nil {
		t.Errorf("removing files already gone: %v", err)
	}
}

func TestAKeyCantLeaveTheFolder(t *testing.T) {
	f := checkfiles.New(t.TempDir())

	for _, key := range []string{"../elsewhere", "a/b", `a\b`, "", "con"} {
		if err := f.Save(key, 1, nil, nil); err == nil {
			t.Errorf("saved under the account %q", key)
		}
	}
}

func TestAttachmentsFollowTheirCheckAndGoWithIt(t *testing.T) {
	dir := t.TempDir()
	f := checkfiles.New(dir)
	d := checkfiles.NewDrafts(filepath.Join(dir, "..drafts"), f)

	draft := strings.Repeat("a", 32)
	if _, err := d.Add(draft, checkbus.Attachment{Name: "invoice.pdf", Type: "application/pdf", SHA256: strings.Repeat("b", 64), Size: 5}, []byte("%PDF-")); err != nil {
		t.Fatal(err)
	}

	kept, err := d.Copy(draft, "checking-a", 1043)
	if err != nil || len(kept) != 1 || kept[0].Position != 1 {
		t.Fatalf("Copy = %v (%v)", kept, err)
	}

	p, err := f.AttachmentPath("checking-a", 1043, kept[0])
	if err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(dir, "checking-a", "1043.files", "01-bbbbbbbbbbbb.pdf"); p != want {
		t.Errorf("the attachment is at %s; want %s", p, want)
	}

	if b, _ := os.ReadFile(p); string(b) != "%PDF-" {
		t.Errorf("the attachment holds %q", b)
	}

	if err := f.Save("checking-a", 1043, []byte("%PDF-"), []byte("png")); err != nil {
		t.Fatal(err)
	}

	if err := f.Rename("checking-a", 1043, 1042); err != nil {
		t.Fatal(err)
	}

	moved, _ := f.AttachmentPath("checking-a", 1042, kept[0])
	if _, err := os.Stat(moved); err != nil {
		t.Errorf("the attachment did not move with its check: %v", err)
	}

	if err := f.Remove("checking-a", 1042); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Dir(moved)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the attachments' folder is still there after Remove (%v)", err)
	}

	// The draft still has what the check copied.
	if got, _ := d.List(draft); len(got) != 1 {
		t.Errorf("the draft has %d files after the copy, want its 1", len(got))
	}
}

func TestADraftAndItsFilesCantLeaveTheirFolder(t *testing.T) {
	dir := t.TempDir()
	f := checkfiles.New(dir)
	d := checkfiles.NewDrafts(filepath.Join(dir, "drafts"), f)

	for _, bad := range []string{"", "..", "../x", strings.Repeat("a", 31), strings.Repeat("A", 32), strings.Repeat("a", 32) + "/.."} {
		if _, err := d.Add(bad, checkbus.Attachment{Name: "a", Type: "application/pdf", SHA256: strings.Repeat("c", 64)}, []byte("x")); err == nil {
			t.Errorf("a file was added to the draft %q", bad)
		}

		if _, err := d.List(bad); err == nil {
			t.Errorf("the draft %q was read", bad)
		}
	}

	// A name that is a path is only a name: it is never where the file goes.
	draft := strings.Repeat("d", 32)
	if _, err := d.Add(draft, checkbus.Attachment{Name: "../../../evil", Type: "application/pdf", SHA256: strings.Repeat("c", 64), Size: 1}, []byte("x")); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(dir, "evil")); err == nil {
		t.Error("a file's name made a path")
	}

	// A type this program doesn't name has no place to be kept.
	if _, err := f.AttachmentPath("checking-a", 1, checkbus.Attachment{Position: 1, Type: "text/html", SHA256: strings.Repeat("c", 64)}); err == nil {
		t.Error("an attachment of an unnamed type got a path")
	}
}

func TestADraftNumbersItsFilesOnceAndForgetsTheRemovedOnes(t *testing.T) {
	dir := t.TempDir()
	d := checkfiles.NewDrafts(dir, checkfiles.New(dir))
	draft := strings.Repeat("e", 32)

	var positions []int

	for i := range 3 {
		a, err := d.Add(draft, checkbus.Attachment{Name: "f", Type: "application/pdf", SHA256: strings.Repeat(string(rune('a'+i)), 64), Size: 1}, []byte("x"))
		if err != nil {
			t.Fatal(err)
		}

		positions = append(positions, a.Position)
	}

	if err := d.Remove(draft, positions[1]); err != nil {
		t.Fatal(err)
	}

	// Again, and for one that never was: nothing to do, and no error.
	if err := d.Remove(draft, positions[1]); err != nil {
		t.Errorf("removing a file already gone: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, draft, strconv.Itoa(positions[1]))); err == nil {
		t.Error("a removed file is still on the disk")
	}

	next, _ := d.Add(draft, checkbus.Attachment{Name: "g", Type: "application/pdf", SHA256: strings.Repeat("z", 64), Size: 1}, []byte("x"))
	if next.Position != positions[2]+1 {
		t.Errorf("the next file is number %d, want %d: numbers are never reused", next.Position, positions[2]+1)
	}

	got, _ := d.List(draft)
	if len(got) != 3 || got[0].Position != positions[0] || got[1].Position != positions[2] || got[2].Position != next.Position {
		t.Errorf("the draft lists %+v", got)
	}

	// Nothing but the manifest and the three files: no temporary file left behind.
	if es, _ := os.ReadDir(filepath.Join(dir, draft)); len(es) != 4 {
		t.Errorf("%d entries in the draft's folder, want 4", len(es))
	}
}
