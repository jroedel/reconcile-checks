// Package envelopebus is an envelope: the one a printed check is mailed in,
// or one printed on its own, to a payee or to anyone (docs/06-writing-a-
// check.md, "The envelope" and "An envelope without a check"). It says which
// address is offered, what must be true before one is printed, and keeps the
// address once it is.
//
// It is offered, never assumed, and nothing about a check waits on it: no
// row of the register changes, nothing goes to Reconcile, and a misprinted
// envelope costs an envelope.
package envelopebus

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
	"github.com/jroedel/reconcile-checks/business/domain/layout/layoutbus"
	"github.com/jroedel/reconcile-checks/business/domain/payee/payeebus"
	"github.com/jroedel/reconcile-checks/business/domain/print/printbus"
	"github.com/jroedel/reconcile-checks/business/domain/settings/settingsbus"
	"github.com/jroedel/reconcile-checks/foundation/render"
)

// Config is what the envelope needs.
type Config struct {
	Checks   *checkbus.Business
	Payees   *payeebus.Business
	Settings *settingsbus.Business
	Print    *printbus.Business
}

// Business is the envelope's rules.
type Business struct{ cfg Config }

// New makes one.
func New(cfg Config) *Business { return &Business{cfg: cfg} }

// Invalid is a field refused, with the sentence to show beside it.
type Invalid struct {
	Field    string // name, address, account, return, tray
	Sentence string
}

func (e Invalid) Error() string { return e.Sentence }

// ErrNoEnvelope is a check that has none: void, or not yet said to have
// printed correctly.
var ErrNoEnvelope = errors.New("only a check that printed correctly has an envelope")

// Draft is the envelope as its page opens.
type Draft struct {
	// Check is the check it is mailed with; zero for an envelope on its
	// own.
	Check checkbus.Check

	Account settingsbus.Account
	Printer settingsbus.Printer
	Feed    settingsbus.EnvelopeFeed

	// Name is who it is to, the address's first line: the check's payee,
	// or the name asked for. Address is the lines after it: the kept
	// address (Kept), or nothing yet.
	Name    string
	Address []string
	Kept    bool

	// ReturnID is the return address the envelope starts with: the
	// computer's default, empty for none (docs/06, "The envelope").
	ReturnID string
}

// Draft is the envelope for a printed check.
func (b *Business) Draft(ctx context.Context, account string, number int) (Draft, error) {
	c, err := b.printed(ctx, account, number)
	if err != nil {
		return Draft{}, err
	}

	d, err := b.DraftFor(ctx, account, c.Payee)
	if err != nil {
		return Draft{}, err
	}

	d.Check = c

	return d, nil
}

// DraftFor is an envelope on its own, to name, through account's printer. A name with an address kept comes with it.
func (b *Business) DraftFor(ctx context.Context, account, name string) (Draft, error) {
	acct, err := b.cfg.Settings.Account(account)
	if err != nil {
		return Draft{}, err
	}

	p, err := b.cfg.Settings.Printer(acct.Printer)
	if err != nil {
		return Draft{}, err
	}

	all, err := b.cfg.Settings.Settings()
	if err != nil {
		return Draft{}, err
	}

	d := Draft{
		Account: acct, Printer: p, Feed: p.Envelope(),
		Name:     strings.TrimSpace(name),
		ReturnID: all.DefaultReturnAddress,
	}

	kept, ok, err := b.cfg.Payees.Address(ctx, name)
	if err != nil {
		return Draft{}, err
	}

	if ok && len(kept.Lines) > 0 {
		d.Name, d.Address, d.Kept = kept.Lines[0], kept.Lines[1:], true
	}

	return d, nil
}

// Kept is the address kept for name, the name first, and whether there is
// one: for the page's script, filling the address as a name is chosen.
func (b *Business) Kept(ctx context.Context, name string) ([]string, bool, error) {
	kept, ok, err := b.cfg.Payees.Address(ctx, name)
	if err != nil || !ok {
		return nil, false, err
	}

	return kept.Lines, true, nil
}

// printed is the check, if it is one that has an envelope.
func (b *Business) printed(ctx context.Context, account string, number int) (checkbus.Check, error) {
	c, err := b.cfg.Checks.Get(ctx, account, number)
	if err != nil {
		return checkbus.Check{}, err
	}

	if c.State != checkbus.Printed {
		return checkbus.Check{}, ErrNoEnvelope
	}

	return c, nil
}

// To is an envelope's address as the page has it: the name, then the
// address's lines, blank ones left out.
func To(name string, address []string) []string {
	var to []string
	if name = strings.TrimSpace(name); name != "" {
		to = append(to, name)
	}

	for _, line := range address {
		if line = strings.TrimSpace(line); line != "" {
			to = append(to, line)
		}
	}

	return to
}

// Paper is the envelope to to, with the return address returnID names (none
// for empty): as it will be printed, wide, not yet turned onto its paper.
// What doesn't fit is refused with which field and why.
func (b *Business) Paper(to []string, returnID string) (layoutbus.Envelope, render.Doc, error) {
	e, from, err := b.lines(to, returnID)
	if err != nil {
		return e, render.Doc{}, err
	}

	d, err := e.Paper(to, from)

	return e, d, err
}

// Preview is the envelope as the page's picture shows it: the paper with
// the envelope's edge, and nothing printed on it beforehand. Nobody to send
// it to yet is a blank envelope, not a refusal: the page opens that way.
func (b *Business) Preview(to []string, returnID string) (render.Doc, error) {
	if len(to) == 0 {
		e, err := layoutbus.LoadEnvelope(settingsbus.Envelope)
		if err != nil {
			return render.Doc{}, err
		}

		return e.Preview(nil, nil)
	}

	e, from, err := b.lines(to, returnID)
	if err != nil {
		return render.Doc{}, err
	}

	return e.Preview(to, from)
}

// lines is the envelope, and the return address to print on it (none unless
// returnID names one), once both are known to fit. An address fits the
// envelope when it is saved, but the two must fit together too: a long
// recipient beside a return address can be refused when each alone is not.
func (b *Business) lines(to []string, returnID string) (layoutbus.Envelope, []string, error) {
	e, err := layoutbus.LoadEnvelope(settingsbus.Envelope)
	if err != nil {
		return e, nil, err
	}

	if len(to) == 0 {
		return e, nil, Invalid{Field: "name", Sentence: "Say who the envelope is to."}
	}

	// The address alone first, so that a line too long is said to be the
	// address's, not the return address's.
	if _, err := e.Paper(to, nil); err != nil {
		return e, nil, refused(err)
	}

	if returnID == "" {
		return e, nil, nil
	}

	addr, err := b.cfg.Settings.ReturnAddress(returnID)
	if errors.Is(err, settingsbus.ErrNoReturnAddress) {
		return e, nil, Invalid{Field: "return", Sentence: "That return address was removed. Choose another."}
	}

	if err != nil {
		return e, nil, err
	}

	if _, err := e.Paper(to, addr.Lines); err != nil {
		if inv, ok := errors.AsType[Invalid](refused(err)); ok {
			inv.Field = "return"
			return e, nil, inv
		}

		return e, nil, err
	}

	return e, addr.Lines, nil
}

// refused is a layout's refusal said of the page's fields: the name is the
// address's first line, and the Address box holds the lines after it, so
// the layout's "third line of the address" is the box's second.
func refused(err error) error {
	if tl, ok := errors.AsType[layoutbus.TooLong](err); ok {
		field, says := box(tl.Field)
		tl.Field = says
		return Invalid{Field: field, Sentence: tl.Error()}
	}

	if bc, ok := errors.AsType[layoutbus.BadCharacter](err); ok {
		field, says := box(bc.Field)
		bc.Field = says
		return Invalid{Field: field, Sentence: bc.Error()}
	}

	if tm, ok := errors.AsType[layoutbus.TooManyLines](err); ok {
		return Invalid{Field: "address", Sentence: fmt.Sprintf(
			"The address has more lines than an envelope takes: at most %d below the name.", tm.Most-1)}
	}

	return err
}

var ordinals = []string{"first", "second", "third", "fourth", "fifth", "sixth"}

// box is which field a layout's line of the address is in, and what to
// call it there.
func box(line string) (field, says string) {
	for i, o := range ordinals {
		if line != o+" line of the address" {
			continue
		}

		if i == 0 {
			return "name", "name"
		}

		return "address", ordinals[i-1] + " line of the address"
	}

	return "address", line
}

// Request is an envelope asked to be printed.
type Request struct {
	Account string

	// Number is the check it is mailed with; 0 for an envelope on its own.
	Number int

	Name     string
	Address  []string
	ReturnID string // the return address chosen; empty for none

	// TrayReady is the person saying the checks are out of the tray and one
	// envelope is in. The printer doesn't check what is in the tray
	// (docs/05, "The envelope job"), so nothing prints without it.
	TrayReady bool
}

// Print keeps the address and sends the envelope to the account's printer.
// The address is kept under the check's payee, or, for an envelope on its
// own, under its name, so that a name that isn't a payee has one next time
// too. An ipp.Uncertain error is an envelope that may have printed; it
// costs an envelope to find out.
func (b *Business) Print(ctx context.Context, r Request) (printbus.Sent, error) {
	under := r.Name

	if r.Number > 0 {
		c, err := b.printed(ctx, r.Account, r.Number)
		if err != nil {
			return printbus.Sent{}, err
		}
		under = c.Payee
	}

	if _, err := b.cfg.Settings.Account(r.Account); err != nil {
		return printbus.Sent{}, Invalid{Field: "account", Sentence: "Choose the account whose printer and return address the envelope uses."}
	}

	to := To(r.Name, r.Address)

	e, paper, err := b.Paper(to, r.ReturnID)
	if err != nil {
		return printbus.Sent{}, err
	}

	if !r.TrayReady {
		tray := "the tray"
		if acct, err := b.cfg.Settings.Account(r.Account); err == nil {
			if p, err := b.cfg.Settings.Printer(acct.Printer); err == nil {
				tray = p.Tray
			}
		}

		return printbus.Sent{}, Invalid{Field: "tray", Sentence: fmt.Sprintf(
			"Take the checks out of %s and put in one envelope, then tick the box. The printer prints on whatever is in the tray, a check included.", tray)}
	}

	if err := b.cfg.Payees.Keep(ctx, under, to); err != nil {
		return printbus.Sent{}, err
	}

	return b.cfg.Print.Envelope(ctx, r.Account, r.Number, e, paper)
}

// Keep saves an address for payee from their page on the Payees screen,
// without printing: the name and the lines below it, refused as an envelope
// would refuse them, so that what is kept is what will print.
func (b *Business) Keep(ctx context.Context, payee, name string, address []string) error {
	to := To(name, address)

	if _, _, err := b.lines(to, ""); err != nil {
		return err
	}

	return b.cfg.Payees.Keep(ctx, payee, to)
}
