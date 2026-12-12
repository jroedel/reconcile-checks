package checkbus

// Attachments: up to ten images or PDFs picked on the form, kept with the
// check, and sent to Reconcile after it (docs/06-writing-a-check.md,
// "Attachments"; docs/09-reconcile-api.md, "Attachments").
//
// This file is the rules and what storage must offer. How a file travels to
// Reconcile is not here and not decided: Reconcile has no way to take one
// yet, and its contract is its own to write.
//
// A file has two lives. Picked, it sits in a *draft*: a folder named by a
// random id that the form carries, so that a form which comes back for a
// question or an error still has its files, which a file field cannot do.
// Printed, the draft's files are copied beside the check's PDF and PNG and
// listed in the register, and they are as much the register's as the image.
// The copy is a copy, not a move, on purpose: if the printer then refuses
// the job the number is given back and the form comes back with its files,
// which it could not if the press of Print had taken them out of the draft.
// A draft untouched for DraftLife is deleted instead.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The limits. The size and the types are what Reconcile's send takes today
// (docs/09, "The calls"); a file Reconcile will not keep is one the person
// would find out about only after the check had printed. The count is the
// feature's. The draft's total is this program's own, so that a draft can't
// fill the disk, and is an assumption until Reconcile says its own.
const (
	MaxAttachments    = 10
	MaxAttachmentSize = 20 << 20
	MaxDraftSize      = 100 << 20
	MaxNameRunes      = 100

	// DraftLife is how long a draft nobody touched is kept.
	DraftLife = 24 * time.Hour
)

// Attachment is one file picked for a check.
//
// In a draft, Position is the file's number in the draft: never reused, so
// that removing the second of three leaves the others where they were on the
// page. On a check it is the place in the order they are sent, from 1,
// without gaps.
type Attachment struct {
	Position int
	Name     string // as the person had it, cleaned; for display and for Reconcile
	Type     string // a MIME type, from the content
	SHA256   string // of the content, in hex
	Size     int64
	SentAt   time.Time // zero until Reconcile has taken it
}

// Drafts is where picked files wait until the check prints (stores/checkfiles).
// A draft is named by NewDraft's kind of id; the store trusts nothing else.
type Drafts interface {
	// Add keeps the file and answers it with its Position in the draft.
	Add(draft string, a Attachment, data []byte) (Attachment, error)

	// List is the draft's files, in the order they were picked. An
	// unknown draft is empty, not an error.
	List(draft string) ([]Attachment, error)

	// Remove takes one file out of the draft by its Position. A file
	// already gone is not an error.
	Remove(draft string, position int) error

	// Copy keeps the draft's files with the check, in the order they were
	// picked, and answers them numbered from 1. The draft is left as it is.
	Copy(draft, account string, number int) ([]Attachment, error)

	// Seed fills a draft with the files an earlier check kept, in order,
	// for a reprint.
	Seed(draft, account string, number int, from []Attachment) error

	// Sweep deletes the drafts last touched before the time.
	Sweep(before time.Time) error
}

// ErrNoAttachments is a program built without a place to keep them.
var ErrNoAttachments = errors.New("this computer is not set up to keep attachments")

// draftPattern is what a draft's id may be. The id names a folder, so it is
// held to what NewDraft makes.
var draftPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ValidDraft reports whether id is a draft's id.
func ValidDraft(id string) bool { return draftPattern.MatchString(id) }

// NewDraft makes the id of a new, empty draft. Nothing is kept until a file
// is added to it.
func NewDraft() string {
	var b [16]byte

	// crypto/rand does not fail on the systems this runs on, and a draft
	// id is not a secret worth a panic: the worst a collision does is two
	// forms sharing a list of files, one in 2^128.
	_, _ = rand.Read(b[:])

	return hex.EncodeToString(b[:])
}

// invalidFile is a refusal of a file, shown beside the attachments.
func invalidFile(format string, args ...any) error {
	return Invalid{Field: "attachments", Sentence: fmt.Sprintf(format, args...)}
}

// AddAttachment keeps one picked file in the draft, if it is one the check may
// carry: an image or a PDF by what is in it, not by its name, not empty, not
// too large, not one already there, and not more than ten.
func (b *Business) AddAttachment(ctx context.Context, draft, name string, r io.Reader) (Attachment, error) {
	if b.drafts == nil {
		return Attachment{}, ErrNoAttachments
	}

	if !ValidDraft(draft) {
		return Attachment{}, invalidFile("These files belong to a form that is no longer open. Reload the page and add them again.")
	}

	// One more byte than is allowed, to tell a file of exactly the limit
	// from one past it without reading the rest of it.
	data, err := io.ReadAll(io.LimitReader(r, MaxAttachmentSize+1))
	if err != nil {
		return Attachment{}, fmt.Errorf("reading an attachment: %w", err)
	}

	typ, err := attachmentType(data)
	if err != nil {
		return Attachment{}, err
	}

	sum := sha256.Sum256(data)
	a := Attachment{Name: CleanName(name), Type: typ, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(data))}

	// The count, the total and the repeat are read and the file added under
	// one lock: two files picked at once must not both be the tenth.
	b.draftMu.Lock()
	defer b.draftMu.Unlock()

	have, err := b.drafts.List(draft)
	if err != nil {
		return Attachment{}, err
	}

	total := a.Size

	for _, h := range have {
		total += h.Size

		if h.SHA256 == a.SHA256 {
			return Attachment{}, invalidFile("%s is already attached.", h.Name)
		}
	}

	switch {
	case len(have) >= MaxAttachments:
		return Attachment{}, invalidFile("A check takes at most %d files. Remove one to add another.", MaxAttachments)
	case total > MaxDraftSize:
		return Attachment{}, invalidFile("Together the files may be at most %d MB. Remove one to add this one.", MaxDraftSize>>20)
	}

	return b.drafts.Add(draft, a, data)
}

// attachmentType is the MIME type of a file's content, or the refusal.
func attachmentType(data []byte) (string, error) {
	switch {
	case len(data) == 0:
		return "", invalidFile("That file is empty.")
	case len(data) > MaxAttachmentSize:
		return "", invalidFile("That file is larger than %d MB, the most Reconcile takes for one.", MaxAttachmentSize>>20)
	}

	if typ, ok := sniffAttachment(data); ok {
		return typ, nil
	}

	return "", invalidFile("Attach pictures (PNG, JPEG, WebP or HEIC) or PDFs. That file is neither, whatever its name says.")
}

// heicBrands are the brands of an ISO base media file that a camera's HEIC is
// written with. The standard library does not know the format.
var heicBrands = map[string]bool{
	"heic": true, "heix": true, "hevc": true, "hevx": true,
	"heim": true, "heis": true, "mif1": true, "msf1": true,
}

// sniffAttachment judges a file by its content, as Reconcile does.
func sniffAttachment(data []byte) (string, bool) {
	// A PDF's header may follow a few bytes of other things, within the
	// first kilobyte (the specification allows it and some scanners do it).
	if bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF-")) {
		return "application/pdf", true
	}

	if len(data) >= 12 && string(data[4:8]) == "ftyp" && heicBrands[string(data[8:12])] {
		return "image/heic", true
	}

	switch typ := http.DetectContentType(data); typ {
	case "image/png", "image/jpeg", "image/webp":
		return typ, true
	}

	return "", false
}

// CleanName is a file's name as it will be shown and sent: the last part of
// whatever path the browser gave, without control characters, at most
// MaxNameRunes long. It is for display and for Reconcile and never used to
// name a file on this computer.
func CleanName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}

	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}

		return r
	}, name)

	name = strings.TrimSpace(name)

	if utf8.RuneCountInString(name) > MaxNameRunes {
		name = string([]rune(name)[:MaxNameRunes])
	}

	if name == "" {
		return "file"
	}

	return name
}

// Attachments is the draft's files, in the order they were picked.
func (b *Business) Attachments(draft string) ([]Attachment, error) {
	if b.drafts == nil || !ValidDraft(draft) {
		return nil, nil
	}

	return b.drafts.List(draft)
}

// RemoveAttachment takes one file out of the draft.
func (b *Business) RemoveAttachment(draft string, position int) error {
	if b.drafts == nil || !ValidDraft(draft) {
		return nil
	}

	b.draftMu.Lock()
	defer b.draftMu.Unlock()

	return b.drafts.Remove(draft, position)
}

// CheckAttachments is the files kept with a check, in the order they are sent.
func (b *Business) CheckAttachments(ctx context.Context, account string, number int) ([]Attachment, error) {
	return b.store.FilesOf(ctx, account, number)
}

// FilesWaiting is how many files are kept and not yet taken by Reconcile, on
// checks that are to send them (printed, taken by Reconcile, not void). It is
// what the Checks screen says as "N files waiting for Reconcile", apart from
// the checks waiting, which it never counts.
func (b *Business) FilesWaiting(ctx context.Context) (int, error) {
	queue, err := b.store.WithUnsentFiles(ctx)
	if err != nil {
		return 0, err
	}

	var n int

	for _, c := range queue {
		files, err := b.store.FilesOf(ctx, c.Account, c.Number)
		if err != nil {
			return 0, err
		}

		for _, f := range files {
			if f.SentAt.IsZero() {
				n++
			}
		}
	}

	return n, nil
}

// SweepDrafts deletes the drafts nobody has touched for DraftLife: those of
// forms that were left open and never printed. Run at start.
func (b *Business) SweepDrafts() error {
	if b.drafts == nil {
		return nil
	}

	return b.drafts.Sweep(b.now().Add(-DraftLife))
}

// keepAttachments keeps the draft's files with a check whose number is now
// its own, and lists them in the register. With nothing picked it does
// nothing.
func (b *Business) keepAttachments(ctx context.Context, c Check, draft string) error {
	if draft == "" || b.drafts == nil {
		return nil
	}

	kept, err := b.drafts.Copy(draft, c.Account, c.Number)
	if err != nil {
		return fmt.Errorf("the check's attachments could not be kept: %w", err)
	}

	if len(kept) == 0 {
		return nil
	}

	return b.store.AddFiles(ctx, c.Account, c.Number, kept)
}
