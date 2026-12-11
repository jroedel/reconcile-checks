package checkfiles

// A check's attachments (docs/06-writing-a-check.md, "Attachments"): the files
// picked for it, kept in a folder beside its PDF and PNG,
//
//	checks/<account>/<number>.files/<position>-<sha256 start>.<ext>
//
// and, before it prints, in a draft under <data>/drafts/<id>/ that the form
// carries. Neither name is made from anything the person typed: a file's own
// name is kept in the register and in the draft's manifest, to be shown, and
// is never a path.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
)

// attachmentsExt makes the folder's name, <number>.files, in Path's way.
const attachmentsExt = "files"

// extensions are what a kept file is named with, by its type. A person
// browsing the backup should be able to open one.
var extensions = map[string]string{
	"image/png":       "png",
	"image/jpeg":      "jpg",
	"image/webp":      "webp",
	"image/heic":      "heic",
	"application/pdf": "pdf",
}

// AttachmentPath is where a check's attachment is kept.
func (f *Files) AttachmentPath(account string, number int, a checkbus.Attachment) (string, error) {
	dir, err := f.Path(account, number, attachmentsExt)
	if err != nil {
		return "", err
	}

	ext, ok := extensions[a.Type]
	if !ok || a.Position < 1 || len(a.SHA256) < 12 {
		return "", fmt.Errorf("attachment %d of check %d (%q) can't be kept: not a type or a place this program names", a.Position, number, a.Type)
	}

	return filepath.Join(dir, fmt.Sprintf("%02d-%s.%s", a.Position, a.SHA256[:12], ext)), nil
}

// ReadAttachment is a check's attachment, to be sent.
func (f *Files) ReadAttachment(account string, number int, a checkbus.Attachment) ([]byte, error) {
	p, err := f.AttachmentPath(account, number, a)
	if err != nil {
		return nil, err
	}

	b, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("reading check %d's attachment %d: %w", number, a.Position, err)
	}

	return b, nil
}

// Drafts is the folder of drafts. One at a time, a manifest being read, changed
// and written back.
type Drafts struct {
	dir   string
	files *Files
	mu    sync.Mutex
}

// NewDrafts keeps drafts under dir, normally <data>/drafts, and copies a
// draft's files into files' folder of checks when the check prints.
func NewDrafts(dir string, files *Files) *Drafts { return &Drafts{dir: dir, files: files} }

var _ checkbus.Drafts = (*Drafts)(nil)

// manifest is a draft's list, <draft>/manifest.json. Next is the number the
// next file will have, so that a number is never reused.
type manifest struct {
	Next  int     `json:"next"`
	Files []entry `json:"files"`
}

type entry struct {
	Position int    `json:"position"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
}

func (d *Drafts) path(draft string, parts ...string) (string, error) {
	// The id names a folder; checkbus makes it to a pattern, and this is
	// the last place a bad one could leave the folder.
	if !checkbus.ValidDraft(draft) {
		return "", fmt.Errorf("%q can't name a draft", draft)
	}

	return filepath.Join(append([]string{d.dir, draft}, parts...)...), nil
}

func (d *Drafts) load(draft string) (manifest, error) {
	p, err := d.path(draft, "manifest.json")
	if err != nil {
		return manifest{}, err
	}

	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return manifest{Next: 1}, nil
	}

	if err != nil {
		return manifest{}, fmt.Errorf("reading a draft's list of files: %w", err)
	}

	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return manifest{}, fmt.Errorf("a draft's list of files is not readable: %w", err)
	}

	return m, nil
}

func (d *Drafts) save(draft string, m manifest) error {
	p, err := d.path(draft, "manifest.json")
	if err != nil {
		return err
	}

	b, err := json.Marshal(m)
	if err != nil {
		return err
	}

	if err := writeAtomic(p, b); err != nil {
		return fmt.Errorf("keeping a draft's list of files: %w", err)
	}

	return nil
}

func (e entry) attachment() checkbus.Attachment {
	return checkbus.Attachment{Position: e.Position, Name: e.Name, Type: e.Type, SHA256: e.SHA256, Size: e.Size}
}

// Add keeps the file. Its data is written first and the list second, so that
// a crash between them leaves a file nobody lists, which the sweep takes, and
// never a list naming a file that isn't there.
func (d *Drafts) Add(draft string, a checkbus.Attachment, data []byte) (checkbus.Attachment, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.add(draft, a, data)
}

func (d *Drafts) add(draft string, a checkbus.Attachment, data []byte) (checkbus.Attachment, error) {
	m, err := d.load(draft)
	if err != nil {
		return checkbus.Attachment{}, err
	}

	a.Position = max(m.Next, 1)

	p, err := d.path(draft, strconv.Itoa(a.Position))
	if err != nil {
		return checkbus.Attachment{}, err
	}

	if err := writeAtomic(p, data); err != nil {
		return checkbus.Attachment{}, fmt.Errorf("keeping a picked file: %w", err)
	}

	m.Next = a.Position + 1
	m.Files = append(m.Files, entry{Position: a.Position, Name: a.Name, Type: a.Type, SHA256: a.SHA256, Size: a.Size})

	return a, d.save(draft, m)
}

// List is the draft's files in the order they were picked.
func (d *Drafts) List(draft string) ([]checkbus.Attachment, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	m, err := d.load(draft)
	if err != nil {
		return nil, err
	}

	out := make([]checkbus.Attachment, 0, len(m.Files))
	for _, e := range m.Files {
		out = append(out, e.attachment())
	}

	return out, nil
}

// Remove takes a file out of the draft: out of the list first, then off the
// disk.
func (d *Drafts) Remove(draft string, position int) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	m, err := d.load(draft)
	if err != nil {
		return err
	}

	n := len(m.Files)

	m.Files = slices.DeleteFunc(m.Files, func(e entry) bool { return e.Position == position })
	if len(m.Files) == n {
		return nil
	}

	if err := d.save(draft, m); err != nil {
		return err
	}

	p, err := d.path(draft, strconv.Itoa(position))
	if err != nil {
		return err
	}

	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing a picked file: %w", err)
	}

	return nil
}

// Copy keeps the draft's files with the check, numbered from 1 in the order
// they were picked. The draft keeps its own, for a printer that refuses the
// job (checkbus, "Attachments").
func (d *Drafts) Copy(draft, account string, number int) ([]checkbus.Attachment, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	m, err := d.load(draft)
	if err != nil {
		return nil, err
	}

	out := make([]checkbus.Attachment, 0, len(m.Files))

	for i, e := range m.Files {
		src, err := d.path(draft, strconv.Itoa(e.Position))
		if err != nil {
			return nil, err
		}

		data, err := os.ReadFile(src)
		if err != nil {
			return nil, fmt.Errorf("reading a picked file to keep it: %w", err)
		}

		a := e.attachment()
		a.Position = i + 1

		dst, err := d.files.AttachmentPath(account, number, a)
		if err != nil {
			return nil, err
		}

		if err := writeAtomic(dst, data); err != nil {
			return nil, fmt.Errorf("keeping check %d's attachment %d: %w", number, a.Position, err)
		}

		out = append(out, a)
	}

	return out, nil
}

// Seed fills a draft from the files kept with a check, in their order.
func (d *Drafts) Seed(draft, account string, number int, from []checkbus.Attachment) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	for _, a := range from {
		src, err := d.files.AttachmentPath(account, number, a)
		if err != nil {
			return err
		}

		data, err := os.ReadFile(src)
		if err != nil {
			return fmt.Errorf("reading check %d's attachment %d: %w", number, a.Position, err)
		}

		if _, err := d.add(draft, a, data); err != nil {
			return err
		}
	}

	return nil
}

// Sweep deletes the drafts last touched before the time. What is not a
// draft's folder is left alone.
func (d *Drafts) Sweep(before time.Time) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	es, err := os.ReadDir(d.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("looking for old drafts: %w", err)
	}

	var errs []error

	for _, e := range es {
		if !e.IsDir() || !checkbus.ValidDraft(e.Name()) {
			continue
		}

		info, err := e.Info()
		if err != nil || !info.ModTime().Before(before) {
			continue
		}

		if err := os.RemoveAll(filepath.Join(d.dir, e.Name())); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}
