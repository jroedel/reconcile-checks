// Package envelopebus is the envelope a printed check is mailed in
// (docs/06-writing-a-check.md, "The envelope"): which address is offered,
// what must be true before one is printed, and keeping the address for the
// payee once it is.
//
// It is offered, never assumed, and nothing about a check waits on it: no
// row of the register changes, nothing goes to Reconcile, and a misprinted
// envelope costs an envelope.
package envelopebus

import (
	"context"
	"errors"
	"fmt"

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
	Field    string // address, return, tray
	Sentence string
}

func (e Invalid) Error() string { return e.Sentence }

// ErrNoEnvelope is a check that has none: void, or not yet said to have
// printed correctly.
var ErrNoEnvelope = errors.New("only a check that printed correctly has an envelope")

// Draft is the envelope step as it opens for a check.
type Draft struct {
	Check   checkbus.Check
	Account settingsbus.Account
	Printer settingsbus.Printer
	Feed    settingsbus.EnvelopeFeed

	// Address is the payee's kept address, or their name alone the first
	// time (Kept false).
	Address []string
	Kept    bool

	// Return is whether the return-address box starts ticked: the
	// account's setting, and only when it has a return address.
	Return bool
}

// Draft is the envelope for a printed check, as the step offers it.
func (b *Business) Draft(ctx context.Context, account string, number int) (Draft, error) {
	c, err := b.printed(ctx, account, number)
	if err != nil {
		return Draft{}, err
	}

	acct, err := b.cfg.Settings.Account(account)
	if err != nil {
		return Draft{}, err
	}

	p, err := b.cfg.Settings.Printer(acct.Printer)
	if err != nil {
		return Draft{}, err
	}

	d := Draft{
		Check: c, Account: acct, Printer: p, Feed: p.Envelope(),
		Address: []string{c.Payee},
		Return:  acct.EnvelopeReturnAddress && len(acct.ReturnAddress) > 0,
	}

	kept, ok, err := b.cfg.Payees.Address(ctx, c.Payee)
	if err != nil {
		return Draft{}, err
	}

	if ok {
		d.Address, d.Kept = kept.Lines, true
	}

	return d, nil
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

// Paper is the envelope to to, with the account's return address when
// withReturn: as it will be printed, wide, not yet turned onto its paper.
// What doesn't fit is refused with which field and why.
func (b *Business) Paper(account string, to []string, withReturn bool) (layoutbus.Envelope, render.Doc, error) {
	e, from, err := b.lines(account, to, withReturn)
	if err != nil {
		return e, render.Doc{}, err
	}

	d, err := e.Paper(to, from)

	return e, d, err
}

// Preview is the envelope as the step's picture shows it: the paper with
// the envelope's edge, and nothing printed on it beforehand.
func (b *Business) Preview(account string, to []string, withReturn bool) (render.Doc, error) {
	e, from, err := b.lines(account, to, withReturn)
	if err != nil {
		return render.Doc{}, err
	}

	return e.Preview(to, from)
}

// lines is the envelope, and the return address to print on it (none
// unless withReturn), once both are known to fit.
func (b *Business) lines(account string, to []string, withReturn bool) (layoutbus.Envelope, []string, error) {
	e, err := layoutbus.LoadEnvelope(settingsbus.Envelope)
	if err != nil {
		return e, nil, err
	}

	if len(to) == 0 {
		return e, nil, Invalid{Field: "address", Sentence: "Say who the envelope is to: the payee's name, then the address."}
	}

	// The address alone first, so that a line too long is said to be the
	// address's, not the return address's.
	if _, err := e.Paper(to, nil); err != nil {
		return e, nil, refused("address", err)
	}

	if !withReturn {
		return e, nil, nil
	}

	acct, err := b.cfg.Settings.Account(account)
	if err != nil {
		return e, nil, err
	}

	if len(acct.ReturnAddress) == 0 {
		return e, nil, Invalid{Field: "return", Sentence: acct.Name + " has no return address. Add one on its page in Settings, or leave the box unticked."}
	}

	if _, err := e.Paper(to, acct.ReturnAddress); err != nil {
		return e, nil, refused("return", err)
	}

	return e, acct.ReturnAddress, nil
}

// refused is a layout's refusal as the field it belongs to.
func refused(field string, err error) error {
	_, long := errors.AsType[layoutbus.TooLong](err)
	_, many := errors.AsType[layoutbus.TooManyLines](err)
	_, bad := errors.AsType[layoutbus.BadCharacter](err)

	if long || many || bad {
		return Invalid{Field: field, Sentence: err.Error()}
	}

	return err
}

// Request is an envelope asked to be printed.
type Request struct {
	Account string
	Number  int
	To      []string
	Return  bool

	// TrayReady is the person saying the checks are out of the tray and one
	// envelope is in. The printer doesn't check what is in the tray
	// (docs/05, "The envelope job"), so nothing prints without it.
	TrayReady bool
}

// Print keeps the address for the payee and sends the envelope to the
// account's printer. An ipp.Uncertain error is an envelope that may have
// printed; it costs an envelope to find out.
func (b *Business) Print(ctx context.Context, r Request) (printbus.Sent, error) {
	c, err := b.printed(ctx, r.Account, r.Number)
	if err != nil {
		return printbus.Sent{}, err
	}

	e, paper, err := b.Paper(r.Account, r.To, r.Return)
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

	if err := b.cfg.Payees.Keep(ctx, c.Payee, r.To); err != nil {
		return printbus.Sent{}, err
	}

	return b.cfg.Print.Envelope(ctx, r.Account, r.Number, e, paper)
}
