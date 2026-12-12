// Package settingsfile keeps the printers and accounts in config.toml, as its
// [[printer]] and [[account]] tables (docs/02-architecture.md, "The config,
// sketched"), beside the settings main reads from the same file.
//
// Saving rewrites the file: it reads every key there is, replaces the two
// tables, and writes the whole file again, so a setting this package knows
// nothing about (the port, the data folder) is kept. Comments are not: no
// TOML library keeps them, and config.example.toml says so.
package settingsfile

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/jroedel/reconcile-checks/business/domain/settings/settingsbus"
	"github.com/jroedel/reconcile-checks/business/types/money"
)

// File is config.toml.
type File struct{ path string }

// New keeps the settings in the file at path, which need not exist yet.
func New(path string) *File { return &File{path: path} }

var _ settingsbus.Storer = (*File)(nil)

// The tables as TOML has them.
type (
	tables struct {
		Printer       []printer       `toml:"printer"`
		Account       []account       `toml:"account"`
		ReturnAddress []returnAddress `toml:"return_address"`
	}

	// returnAddress is one of the computer's return addresses; the
	// default's ID is a top-level key beside the tables.
	returnAddress struct {
		ID    string `toml:"id"`
		Label string `toml:"label"`
		Lines string `toml:"lines"`
	}

	// head is the top-level keys this package reads.
	head struct {
		DefaultReturnAddress string `toml:"default_return_address"`
	}

	printer struct {
		Name      string `toml:"name"`
		URL       string `toml:"url"`
		Pin       string `toml:"pin,omitempty"`
		Tray      string `toml:"tray,omitempty"`
		MediaType string `toml:"media_type,omitempty"`
		Feed      string `toml:"feed,omitempty"`
		Offset    offset `toml:"offset_mm"`

		EnvelopeFeed string `toml:"envelope_feed,omitempty"`
	}

	account struct {
		Key         string `toml:"key"`
		Name        string `toml:"name"`
		Last4       string `toml:"last4"`
		Stock       string `toml:"stock"`
		Printer     string `toml:"printer"`
		Ceiling     string `toml:"ceiling,omitempty"`
		ReconcileID string `toml:"reconcile_id,omitempty"`

		// The return address used to belong to the account. It is only
		// read, to be carried over (see Load); it is never written.
		ReturnAddress         string `toml:"return_address,omitempty"`
		EnvelopeReturnAddress bool   `toml:"envelope_return_address,omitempty"`
	}

	offset struct {
		X float64 `toml:"x"`
		Y float64 `toml:"y"`
	}
)

// Load reads the printers and accounts.
func (f *File) Load() (settingsbus.Settings, error) {
	var t tables

	_, err := toml.DecodeFile(f.path, &t)

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return settingsbus.Settings{}, nil
	case err != nil:
		return settingsbus.Settings{}, fmt.Errorf("reading %s: %w", f.path, err)
	}

	var h head

	if _, err := toml.DecodeFile(f.path, &h); err != nil {
		return settingsbus.Settings{}, fmt.Errorf("reading %s: %w", f.path, err)
	}

	var s settingsbus.Settings

	for _, p := range t.Printer {
		s.Printers = append(s.Printers, settingsbus.Printer{
			Name: p.Name, URL: p.URL, Pin: p.Pin,
			Tray: p.Tray, MediaType: p.MediaType, Feed: p.Feed,
			Offset:       settingsbus.Offset{X: p.Offset.X, Y: p.Offset.Y},
			EnvelopeFeed: p.EnvelopeFeed,
		})
	}

	for _, a := range t.Account {
		var ceiling money.Cents
		if a.Ceiling != "" {
			c, err := money.Parse(a.Ceiling)
			if err != nil {
				return settingsbus.Settings{}, fmt.Errorf("%s: the account %s has the ceiling %q, which is not an amount", f.path, a.Key, a.Ceiling)
			}
			ceiling = c
		}

		s.Accounts = append(s.Accounts, settingsbus.Account{
			Key: a.Key, Name: a.Name, Last4: a.Last4,
			Stock: a.Stock, Printer: a.Printer,
			Ceiling:     ceiling,
			ReconcileID: a.ReconcileID,
		})
	}

	s.ReturnAddresses, s.DefaultReturnAddress = returnAddresses(t, h)

	return s, nil
}

// returnAddresses are the computer's return addresses and which is the
// default.
//
// There is no migration tool, so the old shape is carried over here, on
// every read, until the next save writes the new one: when the file has no
// return address of its own yet, each account's old address becomes one
// (labelled by its first line, since an account's name names a bank account
// and not a sender; the same text on two accounts is one), and the default
// is the address of the first account whose old tick-box was on. A file that
// has both uses its own and ignores the old keys, which the next save drops.
// The IDs are made the same way each read, so a read after a read agrees.
func returnAddresses(t tables, h head) ([]settingsbus.ReturnAddress, string) {
	var out []settingsbus.ReturnAddress

	if len(t.ReturnAddress) > 0 {
		for _, r := range t.ReturnAddress {
			out = append(out, settingsbus.ReturnAddress{ID: r.ID, Label: r.Label, Lines: lines(r.Lines)})
		}

		return out, h.DefaultReturnAddress
	}

	var def string

	for _, a := range t.Account {
		l := lines(a.ReturnAddress)
		if len(l) == 0 {
			continue
		}

		i := slices.IndexFunc(out, func(r settingsbus.ReturnAddress) bool { return slices.Equal(r.Lines, l) })
		if i < 0 {
			out = append(out, settingsbus.ReturnAddress{ID: settingsbus.NewReturnAddressID(l[0], out), Label: l[0], Lines: l})
			i = len(out) - 1
		}

		if def == "" && a.EnvelopeReturnAddress {
			def = out[i].ID
		}
	}

	return out, def
}

// header is the first lines of every file this package writes.
const header = `# Reconcile Checks' settings, written by its Settings page. Every key is
# documented in config.example.toml. A comment written here by hand is lost
# the next time Settings saves.

`

// Save writes the printers and accounts, keeping every other key.
func (f *File) Save(s settingsbus.Settings) error {
	all := map[string]any{}

	switch _, err := toml.DecodeFile(f.path, &all); {
	case err == nil, errors.Is(err, fs.ErrNotExist):
	default:
		return fmt.Errorf("reading %s: %w", f.path, err)
	}

	var t tables

	for _, p := range s.Printers {
		t.Printer = append(t.Printer, printer{
			Name: p.Name, URL: p.URL, Pin: p.Pin,
			Tray: p.Tray, MediaType: p.MediaType, Feed: p.Feed,
			Offset:       offset{X: p.Offset.X, Y: p.Offset.Y},
			EnvelopeFeed: p.EnvelopeFeed,
		})
	}

	for _, a := range s.Accounts {
		t.Account = append(t.Account, account{
			Key: a.Key, Name: a.Name, Last4: a.Last4,
			Stock: a.Stock, Printer: a.Printer,
			Ceiling:     a.Ceiling.Figures(),
			ReconcileID: a.ReconcileID,
		})
	}

	for _, r := range s.ReturnAddresses {
		t.ReturnAddress = append(t.ReturnAddress, returnAddress{ID: r.ID, Label: r.Label, Lines: strings.Join(r.Lines, "\n")})
	}

	delete(all, "printer")
	delete(all, "account")
	delete(all, "return_address")

	if s.DefaultReturnAddress != "" {
		all["default_return_address"] = s.DefaultReturnAddress
	} else {
		delete(all, "default_return_address")
	}

	var b bytes.Buffer
	b.WriteString(header)

	// The other keys first, then the two tables, so the file reads in the
	// order config.example.toml documents it.
	if len(all) > 0 {
		if err := toml.NewEncoder(&b).Encode(all); err != nil {
			return fmt.Errorf("writing the settings: %w", err)
		}
		b.WriteString("\n")
	}

	if err := toml.NewEncoder(&b).Encode(t); err != nil {
		return fmt.Errorf("writing the settings: %w", err)
	}

	return write(f.path, b.Bytes())
}

// write replaces the file whole: a temporary file beside it, synced, then
// renamed over it, so that a crash leaves the old settings or the new ones.
func write(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("making the folder for %s: %w", path, err)
	}

	tmp, err := os.CreateTemp(dir, ".config-*.toml")
	if err != nil {
		return fmt.Errorf("saving %s: %w", path, err)
	}

	_, werr := tmp.Write(b)
	serr := tmp.Sync()
	cerr := tmp.Close()

	if err := errors.Join(werr, serr, cerr); err != nil {
		os.Remove(tmp.Name())
		return fmt.Errorf("saving %s: %w", path, err)
	}

	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return fmt.Errorf("saving %s: %w", path, err)
	}

	return nil
}

// lines is a multi-line string's lines, trimmed, without blank ones: the
// return address as it is kept, one line of the file's string a line.
func lines(s string) []string {
	var out []string
	for line := range strings.Lines(s) {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}

	return out
}
