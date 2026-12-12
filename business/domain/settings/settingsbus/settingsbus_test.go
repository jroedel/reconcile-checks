package settingsbus_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
	"github.com/jroedel/reconcile-checks/business/domain/settings/settingsbus"
	"github.com/jroedel/reconcile-checks/business/domain/settings/stores/settingsfile"
)

func setup(t *testing.T, existing string) (*settingsbus.Business, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.toml")
	if existing != "" {
		if err := os.WriteFile(path, []byte(existing), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return settingsbus.New(settingsfile.New(path)), path
}

var printer = settingsbus.Printer{
	Name: "Office M612", URL: "ipps://printer.local/ipp/print", Pin: strings.Repeat("ab", 32),
	Tray: "tray-1", MediaType: "stationery-preprinted", Feed: "face down, top edge in first",
	Offset:       settingsbus.Offset{X: 0.4, Y: -0.6},
	EnvelopeFeed: "face-up-return-end-first",
}

// An invented account. Never a real one (CLAUDE.md, "This repository is
// public").
func account() settingsbus.Account {
	return settingsbus.Account{
		Key: "checking-a", Name: "Checking A", Last4: "1234",
		Stock: "walmart-voucher-top", Printer: "Office M612",
	}
}

func TestSettingsAreKeptBesideTheRestOfTheConfig(t *testing.T) {
	b, path := setup(t, "# by hand\nport = 7462\nclose_after = \"5m\"\n")

	if err := b.SavePrinter("", printer); err != nil {
		t.Fatal(err)
	}

	if err := b.SaveAccount(account(), true); err != nil {
		t.Fatal(err)
	}

	s, err := b.Settings()
	if err != nil {
		t.Fatal(err)
	}

	if len(s.Printers) != 1 || s.Printers[0] != printer {
		t.Errorf("printers %+v", s.Printers)
	}

	want := account()
	want.Ceiling = checkbus.DefaultCeiling
	if len(s.Accounts) != 1 || !reflect.DeepEqual(s.Accounts[0], want) {
		t.Errorf("accounts\n %+v\nwant\n %+v", s.Accounts, want)
	}

	// What main reads from the same file is still there.
	var rest struct {
		Port       int    `toml:"port"`
		CloseAfter string `toml:"close_after"`
	}

	if _, err := toml.DecodeFile(path, &rest); err != nil || rest.Port != 7462 || rest.CloseAfter != "5m" {
		t.Errorf("the rest of the config is %+v (%v)", rest, err)
	}

	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 && os.Getenv("OS") != "Windows_NT" {
		t.Errorf("the config is readable by others: %v", info.Mode())
	}
}

func TestAPrinterIsNamedAndReachedByIPP(t *testing.T) {
	b, _ := setup(t, "")

	for _, p := range []settingsbus.Printer{
		{Name: "", URL: "ipp://printer.local/ipp/print"},
		{Name: "A", URL: "socket://192.0.2.1:9100"},
		{Name: "A", URL: "http://printer.local"},
		{Name: "A", URL: "ipp://"},
	} {
		if _, ok := errors.AsType[settingsbus.Invalid](b.SavePrinter("", p)); !ok {
			t.Errorf("%+v was accepted", p)
		}
	}

	if err := b.SavePrinter("", printer); err != nil {
		t.Fatal(err)
	}

	if _, ok := errors.AsType[settingsbus.Invalid](b.SavePrinter("", printer)); !ok {
		t.Error("a second printer by the same name was accepted")
	}
}

func TestAnAccountIsRefusedWhatItCantPrintWith(t *testing.T) {
	cases := map[string]func(*settingsbus.Account){
		"key":     func(a *settingsbus.Account) { a.Key = "Checking A" },
		"name":    func(a *settingsbus.Account) { a.Name = " " },
		"last4":   func(a *settingsbus.Account) { a.Last4 = "123456789" },
		"stock":   func(a *settingsbus.Account) { a.Stock = "no-such-stock" },
		"printer": func(a *settingsbus.Account) { a.Printer = "Another" },
	}

	for field, change := range cases {
		t.Run(field, func(t *testing.T) {
			b, _ := setup(t, "")
			if err := b.SavePrinter("", printer); err != nil {
				t.Fatal(err)
			}

			a := account()
			change(&a)

			inv, ok := errors.AsType[settingsbus.Invalid](b.SaveAccount(a, true))
			if !ok || inv.Field != field {
				t.Errorf("err = %v; want the %s refused", inv, field)
			}
		})
	}
}

func TestAnAccountsKeyIsKept(t *testing.T) {
	b, _ := setup(t, "")
	if err := b.SavePrinter("", printer); err != nil {
		t.Fatal(err)
	}

	a := account()
	if err := b.SaveAccount(a, true); err != nil {
		t.Fatal(err)
	}

	if _, ok := errors.AsType[settingsbus.Invalid](b.SaveAccount(a, true)); !ok {
		t.Error("a second account with the same key was added")
	}

	a.Name = "Checking A, operating"
	if err := b.SaveAccount(a, false); err != nil {
		t.Fatal(err)
	}

	got, _ := b.Account("checking-a")
	if got.Name != "Checking A, operating" {
		t.Errorf("the name is %q after an edit", got.Name)
	}

	other := account()
	other.Key = "checking-b"
	if err := b.SaveAccount(other, false); !errors.Is(err, settingsbus.ErrNoAccount) {
		t.Errorf("editing an account that isn't there: %v", err)
	}
}

func TestAPrinterInUseIsNotRemovedAndARenameIsFollowed(t *testing.T) {
	b, _ := setup(t, "")
	if err := b.SavePrinter("", printer); err != nil {
		t.Fatal(err)
	}

	if err := b.SaveAccount(account(), true); err != nil {
		t.Fatal(err)
	}

	if _, ok := errors.AsType[settingsbus.Invalid](b.RemovePrinter("Office M612")); !ok {
		t.Error("a printer an account prints on was removed")
	}

	renamed := printer
	renamed.Name = "Front office"
	if err := b.SavePrinter("Office M612", renamed); err != nil {
		t.Fatal(err)
	}

	if a, _ := b.Account("checking-a"); a.Printer != "Front office" {
		t.Errorf("the account prints on %q after the printer was renamed", a.Printer)
	}
}

func TestTheRegisterSeesTheAccount(t *testing.T) {
	b, _ := setup(t, "")
	if err := b.SavePrinter("", printer); err != nil {
		t.Fatal(err)
	}

	a := account()
	a.Ceiling = 2_500_00
	if err := b.SaveAccount(a, true); err != nil {
		t.Fatal(err)
	}

	got, err := b.CheckAccount("checking-a")
	if err != nil || got != (checkbus.Account{Key: "checking-a", Last4: "1234", Stock: "walmart-voucher-top", Ceiling: 2_500_00, OffsetX: 0.4, OffsetY: -0.6}) {
		t.Errorf("CheckAccount: %+v (%v)", got, err)
	}

	if _, err := b.CheckAccount("savings"); !errors.Is(err, checkbus.ErrUnknownAccount) {
		t.Errorf("an unknown account: %v", err)
	}
}

// The printer is set up and calibrated before any account exists: it is
// refused only what can never print, and its offset is what every account on
// it prints with.
func TestAPrinterKeepsHowChecksGoThroughIt(t *testing.T) {
	b, _ := setup(t, "")

	far := printer
	far.Offset.Y = 12
	if inv, ok := errors.AsType[settingsbus.Invalid](b.SavePrinter("", far)); !ok || inv.Field != "offset" {
		t.Errorf("an offset of 12 mm: %v", inv)
	}

	if err := b.SavePrinter("", printer); err != nil {
		t.Fatal(err)
	}

	moved := printer
	moved.Offset = settingsbus.Offset{X: 1.5, Y: 0}
	if err := b.SavePrinter(printer.Name, moved); err != nil {
		t.Fatal(err)
	}

	if err := b.SaveAccount(account(), true); err != nil {
		t.Fatal(err)
	}

	got, err := b.CheckAccount("checking-a")
	if err != nil || got.OffsetX != 1.5 || got.OffsetY != 0 {
		t.Errorf("the account prints with %+v (%v), not its printer's offset", got, err)
	}
}

func TestAPrinterWithNothingSaidIsGivenTheM612s(t *testing.T) {
	b, _ := setup(t, "")

	if err := b.SavePrinter("", settingsbus.Printer{Name: "Office M612", URL: "ipp://printer.local/ipp/print"}); err != nil {
		t.Fatal(err)
	}

	got, err := b.Printer("Office M612")
	if err != nil {
		t.Fatal(err)
	}

	// Spelled out as well as named: the defaults are the M612's answers
	// (docs/05), and changing them should mean changing this line too.
	if got.Tray != "tray-1" || got.MediaType != "stationery-preprinted" || got.Feed != "face up, stubs in first" {
		t.Errorf("printer %+v, want the M612's tray-1, stationery-preprinted, face up, stubs in first", got)
	}
}

func TestAPrinterKeptWithNothingSaidShowsTheDefaults(t *testing.T) {
	b, _ := setup(t, `
[[printer]]
name = "Office M612"
url = "ipps://printer.local/ipp/print"
`)

	s, err := b.Settings()
	if err != nil {
		t.Fatal(err)
	}

	if len(s.Printers) != 1 || s.Printers[0].Feed != settingsbus.DefaultFeed || s.Printers[0].Tray != settingsbus.DefaultTray {
		t.Errorf("printers %+v", s.Printers)
	}
}

func TestEachOfReconcilesAccountsIsOneAccountHere(t *testing.T) {
	b, _ := setup(t, "")
	if err := b.SavePrinter("", printer); err != nil {
		t.Fatal(err)
	}

	a := account()
	a.ReconcileID = "acc1"
	if err := b.SaveAccount(a, true); err != nil {
		t.Fatal(err)
	}

	other := account()
	other.Key, other.Name, other.ReconcileID = "checking-b", "Checking B", "acc1"

	if inv, ok := errors.AsType[settingsbus.Invalid](b.SaveAccount(other, true)); !ok || inv.Field != "reconcile_id" {
		t.Errorf("a second account here for Reconcile's acc1: %v", inv)
	}

	other.ReconcileID = "acc2"
	if err := b.SaveAccount(other, true); err != nil {
		t.Fatal(err)
	}

	// Unlinking is saving it with none.
	a.ReconcileID = ""
	if err := b.SaveAccount(a, false); err != nil {
		t.Fatal(err)
	}

	if got, _ := b.Account("checking-a"); got.ReconcileID != "" {
		t.Errorf("still linked to %q after unlinking", got.ReconcileID)
	}
}

func TestANewAccountIsOfferedAKeyFromItsName(t *testing.T) {
	b, _ := setup(t, "")
	if err := b.SavePrinter("", printer); err != nil {
		t.Fatal(err)
	}

	if err := b.SaveAccount(account(), true); err != nil {
		t.Fatal(err)
	}

	for give, want := range map[string]string{
		"Checking A":              "checking-a-2", // checking-a is taken
		"Parish Operating (USD)":  "parish-operating-usd",
		"  Ñandú  ":               "and",
		"1043":                    "1043",
		"!!!":                     "account",
		"CON":                     "account",
		strings.Repeat("ab ", 30): "ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab",
	} {
		got := b.NewKey(give)
		if got != want {
			t.Errorf("%q: got %q, want %q", give, got, want)
		}

		if !checkbus.ValidKey(got) {
			t.Errorf("%q: %q isn't a key", give, got)
		}
	}
}

// A printer that hasn't said how envelopes go in is given the M612's way.
func TestAPrintersEnvelopeFeed(t *testing.T) {
	b, _ := setup(t, "")

	p := printer
	p.EnvelopeFeed = ""
	if err := b.SavePrinter("", p); err != nil {
		t.Fatal(err)
	}

	got, err := b.Printer(p.Name)
	if err != nil {
		t.Fatal(err)
	}

	if got.EnvelopeFeed != settingsbus.DefaultEnvelopeFeed || got.Envelope().Turn != 1 || got.Envelope().Words != "face up, the stamp end in first" {
		t.Errorf("a printer that hasn't said feeds envelopes %+v", got.Envelope())
	}
}

func lines(l ...string) []string { return l }

// Return addresses belong to the computer: each has an ID that is made once
// and kept, a label that is its first line unless given, lines that fit the
// envelope, and at most one is the default; removing that one leaves none.
func TestReturnAddressesAreTheComputersWithOneDefault(t *testing.T) {
	b, path := setup(t, "")

	a, err := b.SaveReturnAddress(settingsbus.ReturnAddress{Lines: lines("Organization A", " 1 Example Rd. ", "", "Town, ST 00000")}, true)
	if err != nil {
		t.Fatal(err)
	}

	if a.ID != "organization-a" || a.Label != "Organization A" || !reflect.DeepEqual(a.Lines, lines("Organization A", "1 Example Rd.", "Town, ST 00000")) {
		t.Errorf("the first, as kept: %+v", a)
	}

	// A label of its own, and a second one with the same first line.
	c, err := b.SaveReturnAddress(settingsbus.ReturnAddress{Label: "Parish office", Lines: lines("Organization A", "2 Example St.")}, false)
	if err != nil || c.ID != "parish-office" {
		t.Fatalf("the second: %+v, %v", c, err)
	}

	got, _ := b.Settings()
	if got.DefaultReturnAddress != a.ID || len(got.ReturnAddresses) != 2 {
		t.Errorf("the settings: default %q of %d", got.DefaultReturnAddress, len(got.ReturnAddresses))
	}

	// Editing keeps the ID, even when the label changes.
	e, err := b.SaveReturnAddress(settingsbus.ReturnAddress{ID: c.ID, Label: "Rectory", Lines: c.Lines}, false)
	if err != nil || e.ID != "parish-office" || e.Label != "Rectory" {
		t.Errorf("after a rename: %+v, %v", e, err)
	}

	if _, err := b.ReturnAddress("parish-office"); err != nil {
		t.Errorf("the renamed one is not found by its ID: %v", err)
	}

	// Two with one label would read the same in the menu.
	_, err = b.SaveReturnAddress(settingsbus.ReturnAddress{Label: "rectory", Lines: lines("Somewhere")}, false)
	if inv, ok := errors.AsType[settingsbus.Invalid](err); !ok || inv.Field != "label" {
		t.Errorf("a repeated label: %v", err)
	}

	// Nothing to print, and too long for the envelope.
	_, err = b.SaveReturnAddress(settingsbus.ReturnAddress{Lines: lines("  ", "")}, false)
	if inv, ok := errors.AsType[settingsbus.Invalid](err); !ok || inv.Field != "lines" {
		t.Errorf("no lines: %v", err)
	}

	_, err = b.SaveReturnAddress(settingsbus.ReturnAddress{Lines: lines(strings.Repeat("Organization ", 12))}, false)
	if inv, ok := errors.AsType[settingsbus.Invalid](err); !ok || inv.Field != "lines" || !strings.Contains(inv.Sentence, "first line of the return address is too long") {
		t.Errorf("a line too long for the envelope: %v", err)
	}

	// An ID that isn't there.
	if _, err := b.SaveReturnAddress(settingsbus.ReturnAddress{ID: "nope", Lines: lines("X")}, false); !errors.Is(err, settingsbus.ErrNoReturnAddress) {
		t.Errorf("saving one that isn't there: %v", err)
	}

	// The default is changed to another, and to none; it must exist.
	if err := b.SetDefaultReturnAddress("parish-office"); err != nil {
		t.Fatal(err)
	}

	if err := b.SetDefaultReturnAddress("nope"); !errors.Is(err, settingsbus.ErrNoReturnAddress) {
		t.Errorf("a default that isn't one: %v", err)
	}

	if err := b.SetDefaultReturnAddress(""); err != nil {
		t.Fatal(err)
	}

	if got, _ := b.Settings(); got.DefaultReturnAddress != "" {
		t.Errorf("none by default is %q", got.DefaultReturnAddress)
	}

	// Removing the default leaves none.
	if err := b.SetDefaultReturnAddress(a.ID); err != nil {
		t.Fatal(err)
	}

	if err := b.RemoveReturnAddress(a.ID); err != nil {
		t.Fatal(err)
	}

	got, _ = b.Settings()
	if got.DefaultReturnAddress != "" || len(got.ReturnAddresses) != 1 {
		t.Errorf("after removing the default: %q, %d left", got.DefaultReturnAddress, len(got.ReturnAddresses))
	}

	if err := b.RemoveReturnAddress(a.ID); !errors.Is(err, settingsbus.ErrNoReturnAddress) {
		t.Errorf("removing one twice: %v", err)
	}

	file, _ := os.ReadFile(path)
	if !strings.Contains(string(file), "[[return_address]]") || !strings.Contains(string(file), `id = "parish-office"`) {
		t.Errorf("the file has\n%s", file)
	}
}

// The return addresses were once an account's. A file in that shape is read
// as the new one, the same on every read, and the next save writes only the
// new.
func TestTheOldPerAccountReturnAddressIsCarriedOver(t *testing.T) {
	old := `
[[printer]]
name = "Office M612"
url = "ipps://printer.local/ipp/print"

[[account]]
key = "checking-a"
name = "Checking A"
last4 = "1234"
stock = "walmart-voucher-top"
printer = "Office M612"
return_address = """
Organization A
1 Example Rd.
Town, ST 00000"""
envelope_return_address = true

[[account]]
key = "checking-b"
name = "Checking B"
last4 = "5678"
stock = "walmart-voucher-top"
printer = "Office M612"
return_address = """
Organization A
1 Example Rd.
Town, ST 00000"""

[[account]]
key = "checking-c"
name = "Checking C"
last4 = "9012"
stock = "walmart-voucher-top"
printer = "Office M612"
return_address = """
Organization C
9 Sample Ave."""
`
	b, path := setup(t, old)

	first, err := b.Settings()
	if err != nil {
		t.Fatal(err)
	}

	again, _ := b.Settings()
	if !reflect.DeepEqual(first, again) {
		t.Errorf("two reads differ:\n%+v\n%+v", first, again)
	}

	if len(first.ReturnAddresses) != 2 || first.ReturnAddresses[0].ID != "organization-a" || first.ReturnAddresses[1].ID != "organization-c" ||
		first.ReturnAddresses[0].Label != "Organization A" {
		t.Fatalf("carried over: %+v", first.ReturnAddresses)
	}

	// The tick-box was on for the first account only.
	if first.DefaultReturnAddress != "organization-a" {
		t.Errorf("the default is %q", first.DefaultReturnAddress)
	}

	// Saving anything writes the new shape and drops the old keys.
	if _, err := b.SaveReturnAddress(settingsbus.ReturnAddress{Label: "Rectory", Lines: lines("Rectory")}, false); err != nil {
		t.Fatal(err)
	}

	file, _ := os.ReadFile(path)
	if strings.Contains(string(file), "envelope_return_address") || strings.Count(string(file), "[[return_address]]") != 3 ||
		!strings.Contains(string(file), `default_return_address = "organization-a"`) {
		t.Errorf("after a save the file has\n%s", file)
	}

	after, _ := b.Settings()
	if len(after.ReturnAddresses) != 3 || after.DefaultReturnAddress != "organization-a" {
		t.Errorf("after the save: %+v, default %q", after.ReturnAddresses, after.DefaultReturnAddress)
	}
}

// A file that has its own return addresses and stale per-account keys uses
// its own; and a default that names none is none.
func TestReturnAddressesOfItsOwnWinOverStaleKeys(t *testing.T) {
	b, _ := setup(t, `
default_return_address = "gone"

[[account]]
key = "checking-a"
name = "Checking A"
last4 = "1234"
stock = "walmart-voucher-top"
printer = "Office M612"
return_address = "Old Address"
envelope_return_address = true

[[return_address]]
id = "rectory"
label = "Rectory"
lines = "Rectory\n3 Sample Ln."
`)

	s, err := b.Settings()
	if err != nil {
		t.Fatal(err)
	}

	if len(s.ReturnAddresses) != 1 || s.ReturnAddresses[0].ID != "rectory" || !reflect.DeepEqual(s.ReturnAddresses[0].Lines, lines("Rectory", "3 Sample Ln.")) {
		t.Errorf("its own addresses: %+v", s.ReturnAddresses)
	}

	if s.DefaultReturnAddress != "" {
		t.Errorf("a default that names none is %q", s.DefaultReturnAddress)
	}
}

// Settings' own addresses are not left for a return address to take.
func TestAReturnAddressIsNeverCalledNewOrDefault(t *testing.T) {
	b, _ := setup(t, "")

	for _, label := range []string{"New", "Default"} {
		a, err := b.SaveReturnAddress(settingsbus.ReturnAddress{Label: label, Lines: lines("Somewhere")}, false)
		if err != nil || a.ID == "new" || a.ID == "default" || !strings.HasPrefix(a.ID, strings.ToLower(label)+"-") {
			t.Errorf("%s: %+v, %v", label, a, err)
		}
	}
}
