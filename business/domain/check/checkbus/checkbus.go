// Package checkbus is the register's rules (docs/06-writing-a-check.md): which
// number a check is proposed, refusing a number twice, what is asked about
// again before printing, and void, reprint and correcting a number.
//
// A check enters the register at the press of Print, in the state "printing",
// and is answered by the person: printed, or void. Nothing is written before
// that press, so a page left half filled leaves nothing behind; and nothing is
// ever deleted after it, but for the one case below where the claim never
// reached the printer.
//
// The register is this computer's alone. What the other computer printed is
// Reconcile's to say, and arrives with the Reconcile client (docs/09); until
// then the paper in the tray is the guard that always works, and every
// proposal here is only a proposal.
package checkbus

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jroedel/reconcile-checks/business/domain/layout/layoutbus"
	"github.com/jroedel/reconcile-checks/business/types/money"
	"github.com/jroedel/reconcile-checks/foundation/render"
)

// State is where a check is between the press of Print and the books.
type State string

const (
	// Printing is from the press of Print until "Did it print correctly?" is
	// answered. A check left here (the program closed or crashed first) is
	// asked about again at the next start, and an update waits for it.
	Printing State = "printing"

	// Printed is a check the person says came out right.
	Printed State = "printed"

	// Void is a check jammed, misprinted, or voided later. Its number is
	// used for good.
	Void State = "void"
)

// Check is one row of the register.
type Check struct {
	Account   string // this computer's key for the account, never Reconcile's id
	Number    int
	WrittenOn time.Time // the date on the check; only the day means anything
	Payee     string
	Amount    money.Cents
	Memo      string
	StubNote  string

	State      State
	CreatedAt  time.Time // the press of Print
	PrintedAt  time.Time // "Yes, it printed correctly"
	VoidedAt   time.Time
	VoidReason string
	ReprintOf  int // the number this check replaced, or 0

	Send Send
}

// Send is what Reconcile has said about a check (docs/09-reconcile-api.md).
// Every field is here from the first version, empty until the Reconcile
// client fills it, so that the register never has to be rewritten when it
// arrives (docs/06, "The register").
type Send struct {
	SentAt     time.Time
	VoidSentAt time.Time
	ID         string // Reconcile's id for the check
	URL        string
	Attempts   int
	NextTry    time.Time
	Refusal    string // Reconcile's last refusal, as Reconcile wrote it
	Conflict   string // the other check's details, as Reconcile gave them
}

// Account is what the register's rules need to know about an account.
type Account struct {
	Key     string
	Last4   string
	Stock   string      // the layout's name
	Ceiling money.Cents // above it, an amount is asked about again

	// OffsetX and OffsetY move the paper's ink to correct this computer's
	// printer, in millimetres. The PDF kept is the one printed, so it carries
	// them; the image doesn't (docs/07-the-image.md).
	OffsetX, OffsetY float64
}

// DefaultCeiling is an account's ceiling unless the config says otherwise
// (docs/04-stock-and-layout.md).
const DefaultCeiling money.Cents = 10_000_00

// keyPattern is what an account key may be. The key names a folder
// (checks/<key>/), so it is held to letters, digits and hyphens: nothing a
// file system on either system reads specially.
var keyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// reserved is the names Windows keeps for devices, which no folder may have
// there, whatever follows them.
var reserved = regexp.MustCompile(`^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)

// ValidKey reports whether key may name an account.
func ValidKey(key string) bool { return keyPattern.MatchString(key) && !reserved.MatchString(key) }

// --- errors -----------------------------------------------------------------

// ErrNotFound is a check the register doesn't have.
var ErrNotFound = errors.New("there is no such check in the register")

// ErrUnknownAccount is an account this computer doesn't print for.
var ErrUnknownAccount = errors.New("that account is not one this computer prints for; add it in Settings")

// Invalid is a field refused, with the sentence to show beside it.
type Invalid struct {
	Field    string
	Sentence string
}

func (e Invalid) Error() string { return e.Sentence }

// NumberUsed is a number the register already has on that account.
type NumberUsed struct {
	Number int
	State  State
}

func (e NumberUsed) Error() string {
	what := "printed"
	switch e.State {
	case Void:
		what = "voided"
	case Printing:
		what = "being printed"
	}

	return fmt.Sprintf("Check %d was already %s on this account. Look at the number on the paper in the tray, and type that one.", e.Number, what)
}

// WrongState is an action that doesn't fit where the check is: confirming a
// check already answered, voiding one already void, correcting the number of
// one Reconcile already has.
type WrongState struct {
	Number   int
	Sentence string
}

func (e WrongState) Error() string { return e.Sentence }

// --- storage ----------------------------------------------------------------

// Storer is the register's storage (stores/checkdb).
//
// The conditional writes (Printed, Void) change a row only from the states the
// rule allows, in the statement itself, and answer ErrNotFound when no row
// matched; the business reads the row afterwards to say why.
type Storer interface {
	// Claim inserts a check in the state printing. It is the one statement
	// that takes a number: when the number is taken, it answers NumberUsed
	// and changes nothing.
	Claim(ctx context.Context, c Check) error

	// Unclaim removes a check still printing, for the one case where the
	// claim never reached the printer.
	Unclaim(ctx context.Context, account string, number int) error

	Get(ctx context.Context, account string, number int) (Check, error)
	Printed(ctx context.Context, account string, number int, at time.Time) error
	Void(ctx context.Context, account string, number int, reason string, at time.Time) error

	// Renumber moves a check not yet sent to another number, and every check
	// that names it as the one it replaced. NumberUsed when the new number is
	// taken.
	Renumber(ctx context.Context, account string, from, to int) error

	// Highest is the highest number on the account, or 0.
	Highest(ctx context.Context, account string) (int, error)

	// Recent is the account's last n checks, the most recently written first.
	Recent(ctx context.Context, account string, n int) ([]Check, error)

	// LastTo is the most recent check to the payee, matched without regard to
	// case, or ErrNotFound.
	LastTo(ctx context.Context, payee string) (Check, error)

	// Payees is up to n payees whose name contains q, the most recently paid
	// first.
	Payees(ctx context.Context, q string, n int) ([]string, error)

	// LastAccount is the account of the most recent check, or "".
	LastAccount(ctx context.Context) (string, error)

	// InState is every check in the state, oldest first.
	InState(ctx context.Context, s State) ([]Check, error)

	// Latest is the last n checks on every account, the most recently
	// written first.
	Latest(ctx context.Context, n int) ([]Check, error)

	// Unsent is every check Reconcile doesn't have yet: printed or void and
	// never sent, or void and the void never sent. Oldest first.
	Unsent(ctx context.Context) ([]Check, error)

	// MarkSent keeps Reconcile having taken the check, and clears any
	// refusal and the tries. Only a check not yet sent.
	MarkSent(ctx context.Context, account string, number int, id, url string, at time.Time) error

	// MarkVoidSent keeps Reconcile having voided it.
	MarkVoidSent(ctx context.Context, account string, number int, at time.Time) error

	// MarkFailed keeps a try that failed: how many there have been, when to
	// try next (zero for not by itself), and Reconcile's refusal and what
	// it has instead, if it refused.
	MarkFailed(ctx context.Context, account string, number int, attempts int, next time.Time, refusal, conflict string) error

	// AddFiles lists the files kept with a check, numbered from 1 in the
	// order they are sent: all or none.
	AddFiles(ctx context.Context, account string, number int, files []Attachment) error

	// WithUnsentFiles is every check Reconcile has taken, not void, with a
	// file it hasn't, oldest first. Apart from Unsent on purpose: that is
	// what the Checks screen counts as waiting, and a check whose files
	// Reconcile can't take yet would stay in the count for ever.
	WithUnsentFiles(ctx context.Context) ([]Check, error)

	// MarkFileSent keeps Reconcile having taken one of a check's files.
	MarkFileSent(ctx context.Context, account string, number int, position int, at time.Time) error

	// FilesOf is the files kept with a check, in order. None is an empty
	// list, not an error.
	FilesOf(ctx context.Context, account string, number int) ([]Attachment, error)

	// Unsend forgets that a check was sent, for a void Reconcile has no
	// check for. Never once its void is sent.
	Unsend(ctx context.Context, account string, number int) error
}

// Files keeps each check's PDF and PNG (stores/checkfiles): the only copy of
// the PDF ever, and of the image until Reconcile has it (docs/02).
// Remove and Rename take the check's attachments, the folder beside the PDF
// and PNG, along with them.
type Files interface {
	Read(account string, number int, ext string) ([]byte, error)
	ReadAttachment(account string, number int, a Attachment) ([]byte, error)
	Save(account string, number int, pdf, png []byte) error
	SavePNG(account string, number int, png []byte) error
	Rename(account string, from, to int) error
	Remove(account string, number int) error
}

// Accounts answers what this computer knows about an account: from the
// config today, mapped to Reconcile's accounts once signed in.
type Accounts interface {
	Account(key string) (Account, error) // ErrUnknownAccount
}

// --- the business -----------------------------------------------------------

// Config is what the business needs.
type Config struct {
	Store    Storer
	Files    Files
	Accounts Accounts
	Now      func() time.Time // time.Now unless a test says otherwise

	// Books is Reconcile (books.go); nil prints from the register alone.
	// Sender sends to it (send.go); nil keeps every check here.
	Books  Books
	Sender Sender

	// Drafts is where picked attachments wait for Print (attachments.go);
	// nil keeps none, and the form offers none.
	Drafts Drafts
}

// Business is the register's rules.
type Business struct {
	store    Storer
	files    Files
	accounts Accounts
	books    Books
	sender   Sender
	drafts   Drafts
	now      func() time.Time

	// sendMu makes sending one thing at a time: the queue at start, the
	// minute's pass and the press of Yes never send one check twice at
	// once. nudge asks Run to send now.
	sendMu sync.Mutex
	nudge  chan struct{}

	// filesNotTaken is Reconcile having said, once, that it takes no files.
	// It is said by the program's own client until Reconcile can, which is
	// a new version of the program, so it is remembered for this run and
	// the files are not read from the disk every minute to be told again.
	filesNotTaken atomic.Bool

	// draftMu makes adding to and removing from a draft one at a time, so
	// that two files picked at once cannot both be the tenth.
	draftMu sync.Mutex
}

// New makes one.
func New(cfg Config) *Business {
	now := cfg.Now
	if now == nil {
		now = time.Now
	}

	return &Business{
		store: cfg.Store, files: cfg.Files, accounts: cfg.Accounts, books: cfg.Books, sender: cfg.Sender, drafts: cfg.Drafts, now: now,
		nudge: make(chan struct{}, 1),
	}
}

// ImageDPI is the image's resolution: enough for a person to read a check on a
// screen, small enough to send in a moment (docs/07-the-image.md).
const ImageDPI = 200

// Recent is how many of an account's last numbers are shown beside the number
// field, so that a gap or a second checkbook is seen rather than hidden in one
// proposed number (docs/06, "Numbering").
const Recent = 5

// Proposal is the number proposed for the next check, and the last few
// numbers it came from.
type Proposal struct {
	Next int // 0 when neither the register nor Reconcile has a number on the account yet

	// Last is the last few numbers: the register's in the order they were
	// written, so a second checkbook stands out; with Reconcile's, which
	// come highest first, both computers' together, highest first.
	Last []int

	// Books is whether Reconcile's numbers are in it: false offline, or
	// for an account not linked to Reconcile.
	Books bool
}

// Propose is the next number on the account: one more than the highest of
// the register's and Reconcile's, which has the other computer's checks and
// the bank's (docs/06, "Numbering"). Offline, the register's alone. The
// person confirms it against the paper either way.
func (b *Business) Propose(ctx context.Context, account string) (Proposal, error) {
	high, err := b.store.Highest(ctx, account)
	if err != nil {
		return Proposal{}, err
	}

	recent, err := b.store.Recent(ctx, account, Recent)
	if err != nil {
		return Proposal{}, err
	}

	p := Proposal{}

	var last []int
	for _, c := range recent {
		last = append(last, c.Number)
	}

	if b.books != nil {
		theirs, err := fromBooks(ctx, func(ctx context.Context) (Numbers, error) { return b.books.Numbers(ctx, account) })
		if err == nil {
			p.Books = true
			high = max(high, theirs.Highest)
			last = joinNumbers(last, theirs.Last, Recent)
		}
	}

	if high > 0 {
		p.Next = high + 1
	}

	p.Last = last

	return p, nil
}

// Defaults is the payee's last check, whose amount, memo and stub note are
// offered for the next one (docs/06, "Payees"); false when the register has
// never paid them.
func (b *Business) Defaults(ctx context.Context, payee string) (Check, bool, error) {
	c, err := b.store.LastTo(ctx, strings.TrimSpace(payee))

	switch {
	case errors.Is(err, ErrNotFound):
		return Check{}, false, nil
	case err != nil:
		return Check{}, false, err
	}

	return c, true, nil
}

// PayeeKnown is which list knows a payee's name (docs/06, "Payees"): the
// line under Pay to, and whether Print asks about a new payee.
type PayeeKnown int

const (
	// PayeeNew is a name neither the register nor Reconcile has, asked about
	// once on Print.
	PayeeNew PayeeKnown = iota

	// PayeeInRegister has been paid from this computer, and its last check
	// comes with it.
	PayeeInRegister

	// PayeeInReconcile is one of Reconcile's payees on the account, spelt
	// any way but its case, not yet paid from this computer.
	PayeeInReconcile
)

// Known is which list knows payee, with the register's last check to them
// when it is the register. The register is asked first and Reconcile only
// when the register doesn't know the name, so a payee paid before costs no
// call. A Reconcile that can't be reached, or an account not linked to it,
// knows nobody: the answer is a hint, and the question on Print is what
// catches a typo.
func (b *Business) Known(ctx context.Context, account, payee string) (PayeeKnown, Check, error) {
	payee = strings.TrimSpace(payee)
	if payee == "" {
		return PayeeNew, Check{}, nil
	}

	c, ok, err := b.Defaults(ctx, payee)
	switch {
	case err != nil:
		return PayeeNew, Check{}, err
	case ok:
		return PayeeInRegister, c, nil
	case b.knownToBooks(ctx, account, payee):
		return PayeeInReconcile, Check{}, nil
	}

	return PayeeNew, Check{}, nil
}

// Payees completes a payee's name from the register.
func (b *Business) Payees(ctx context.Context, q string, n int) ([]string, error) {
	return b.store.Payees(ctx, strings.TrimSpace(q), n)
}

// LastAccount is the account the form starts on: the one used last.
func (b *Business) LastAccount(ctx context.Context) (string, error) {
	return b.store.LastAccount(ctx)
}

// LeftPrinting is every check whose "Did it print correctly?" was never
// answered: asked about again when the program opens.
func (b *Business) LeftPrinting(ctx context.Context) ([]Check, error) {
	return b.store.InState(ctx, Printing)
}

// Busy reports whether a check is printing, which an update waits for
// (docs/10-install-update-and-releases.md).
func (b *Business) Busy(ctx context.Context) (bool, error) {
	cs, err := b.store.InState(ctx, Printing)
	return len(cs) > 0, err
}

// Unsent is every check waiting for Reconcile, oldest first.
func (b *Business) Unsent(ctx context.Context) ([]Check, error) {
	return b.store.Unsent(ctx)
}

// Get is one check.
func (b *Business) Get(ctx context.Context, account string, number int) (Check, error) {
	return b.store.Get(ctx, account, number)
}

// Latest is the last n checks on every account, the most recent first.
func (b *Business) Latest(ctx context.Context, n int) ([]Check, error) {
	return b.store.Latest(ctx, n)
}

// Image is the check's PNG, as Reconcile is sent it.
func (b *Business) Image(ctx context.Context, account string, number int) ([]byte, error) {
	if _, err := b.store.Get(ctx, account, number); err != nil {
		return nil, err
	}

	return b.files.Read(account, number, "png")
}

// NewCheck is the form, as typed and confirmed.
type NewCheck struct {
	Account   string
	Number    int
	WrittenOn time.Time
	Payee     string
	Amount    money.Cents
	Memo      string
	StubNote  string
	ReprintOf int

	// Draft is the id of the files picked for this check (attachments.go),
	// or "" for none.
	Draft string

	// Answered is the questions the person has already said yes to.
	Answered []Code
}

// Write claims the number and makes the check's PDF and image: what the press
// of Print does before anything reaches the printer. It returns the PDF to
// print, shifted by the account's offset, and keeps that same PDF: the only
// copy there will be of what went to the printer (docs/02).
//
// The order is the point. Everything that can refuse the check, the questions
// included, is asked before the number is taken; the number is taken in one
// statement, so two presses of Print can't both have it; and the files are
// written only once the number is this check's, so a refused number never
// overwrites the files of the check that has it.
func (b *Business) Write(ctx context.Context, nc NewCheck) (Check, []byte, error) {
	acct, layout, err := b.account(nc.Account)
	if err != nil {
		return Check{}, nil, err
	}

	c, err := b.validate(nc)
	if err != nil {
		return Check{}, nil, err
	}

	if nc.Draft != "" && !ValidDraft(nc.Draft) {
		return Check{}, nil, invalidFile("These files belong to a form that is no longer open. Reload the page and add them again.")
	}

	// A number this register already has is refused here, before Reconcile
	// is asked: its own sentence says which of this computer's checks.
	if have, err := b.store.Get(ctx, c.Account, c.Number); err == nil {
		return Check{}, nil, NumberUsed{Number: have.Number, State: have.State}
	} else if !errors.Is(err, ErrNotFound) {
		return Check{}, nil, err
	}

	// Then Reconcile, which has the other computer's checks: a refusal
	// before any question, so nobody answers questions about a check that
	// won't print.
	unchecked, err := b.numberQuestion(ctx, nc)
	if err != nil {
		return Check{}, nil, err
	}

	qs, err := b.Questions(ctx, nc)
	if err != nil {
		return Check{}, nil, err
	}

	if unchecked != nil && !slices.Contains(nc.Answered, unchecked.Code) {
		qs = append(qs, *unchecked)
	}

	if len(qs) > 0 {
		return Check{}, nil, Asked{Questions: qs}
	}

	paper, err := layout.Paper(placed(c, acct))
	if err != nil {
		return Check{}, nil, err
	}

	pdf, err := render.PDF(paper.Shift(acct.OffsetX, acct.OffsetY))
	if err != nil {
		return Check{}, nil, err
	}

	img, err := image(layout, c, acct)
	if err != nil {
		return Check{}, nil, err
	}

	c.State = Printing
	c.CreatedAt = b.now()

	if err := b.store.Claim(ctx, c); err != nil {
		return Check{}, nil, err
	}

	// The number is this check's now. If its files can't be kept, nothing
	// has gone to the printer, so the claim is taken back rather than left
	// as a check that never existed: the one removal from the register.
	if err := b.files.Save(c.Account, c.Number, pdf, img); err != nil {
		if uerr := b.store.Unclaim(ctx, c.Account, c.Number); uerr != nil {
			return Check{}, nil, fmt.Errorf("%w; and taking back check %d failed too: %w", err, c.Number, uerr)
		}

		return Check{}, nil, fmt.Errorf("the check's files could not be kept, so it was not printed: %w", err)
	}

	// The attachments go with it, or the check is taken back whole: a check
	// that printed without the invoice picked for it would be sent without.
	if err := b.keepAttachments(ctx, c, nc.Draft); err != nil {
		rerr := b.files.Remove(c.Account, c.Number)

		if uerr := b.store.Unclaim(ctx, c.Account, c.Number); uerr != nil {
			return Check{}, nil, fmt.Errorf("%w; and taking back check %d failed too: %w", err, c.Number, errors.Join(uerr, rerr))
		}

		return Check{}, nil, fmt.Errorf("%w, so the check was not printed", errors.Join(err, rerr))
	}

	return c, pdf, nil
}

// Abandon takes back a check that never reached the printer: the printer
// refused the job outright, or couldn't be reached. Only a check still
// printing can be taken back, and its files go with it.
func (b *Business) Abandon(ctx context.Context, account string, number int) error {
	if err := b.store.Unclaim(ctx, account, number); err != nil {
		if errors.Is(err, ErrNotFound) {
			return b.why(ctx, account, number, "taken back")
		}

		return err
	}

	return b.files.Remove(account, number)
}

// Confirm is "Yes, it printed correctly".
func (b *Business) Confirm(ctx context.Context, account string, number int) error {
	err := b.store.Printed(ctx, account, number, b.now())
	if errors.Is(err, ErrNotFound) {
		return b.why(ctx, account, number, "confirmed")
	}

	return err
}

// Void voids a check, printing or printed, and draws "VOID" across its image.
// The reason is the person's: "jam", "misaligned", or anything typed.
func (b *Business) Void(ctx context.Context, account string, number int, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Invalid{Field: "reason", Sentence: "Say why the check is void: a jam, misaligned, or anything else."}
	}

	if err := b.store.Void(ctx, account, number, reason, b.now()); err != nil {
		if errors.Is(err, ErrNotFound) {
			return b.why(ctx, account, number, "voided")
		}

		return err
	}

	return b.redraw(ctx, account, number)
}

// Reprint is the voided check's form again, on the next number: the same
// payee, amount, memo and stub note (docs/06, "Void and reprint"). The person
// still confirms the number against the paper.
func (b *Business) Reprint(ctx context.Context, account string, number int) (NewCheck, error) {
	c, err := b.store.Get(ctx, account, number)
	if err != nil {
		return NewCheck{}, err
	}

	if c.State != Void {
		return NewCheck{}, WrongState{Number: number, Sentence: fmt.Sprintf("Check %d is not void, so there is nothing to reprint.", number)}
	}

	p, err := b.Propose(ctx, account)
	if err != nil {
		return NewCheck{}, err
	}

	// The files it was sent with are picked again for the new number, from
	// a draft of their own: the voided check keeps its own.
	var draft string

	if have, err := b.store.FilesOf(ctx, account, number); err != nil {
		return NewCheck{}, err
	} else if len(have) > 0 && b.drafts != nil {
		draft = NewDraft()

		if err := b.drafts.Seed(draft, account, number, have); err != nil {
			return NewCheck{}, fmt.Errorf("the check's attachments could not be carried over: %w", err)
		}
	}

	return NewCheck{
		Draft:     draft,
		Account:   c.Account,
		Number:    p.Next,
		WrittenOn: c.WrittenOn,
		Payee:     c.Payee,
		Amount:    c.Amount,
		Memo:      c.Memo,
		StubNote:  c.StubNote,
		ReprintOf: c.Number,
	}, nil
}

// Renumber corrects a check's number to the one on the paper: after two
// computers used one number, or one was mistyped (docs/06, "When Reconcile
// refuses the number after printing"). A check Reconcile already has keeps its
// number here; correcting it there is a void and a new check.
//
// The PDF keeps its bytes, since the number is pre-printed and not in it; the
// image is drawn again, since it shows the number.
func (b *Business) Renumber(ctx context.Context, account string, from, to int) error {
	if to < 1 || to > MaxNumber {
		return Invalid{Field: "number", Sentence: "A check number is a whole number from 1 to ten digits."}
	}

	c, err := b.store.Get(ctx, account, from)
	if err != nil {
		return err
	}

	switch {
	case c.State == Printing:
		return WrongState{Number: from, Sentence: fmt.Sprintf("Check %d is still printing. Say whether it printed correctly first.", from)}
	case !c.Send.SentAt.IsZero():
		return WrongState{Number: from, Sentence: fmt.Sprintf("Reconcile already has check %d, so its number can't be corrected here. Void it, and write it again on the right number.", from)}
	}

	if err := b.store.Renumber(ctx, account, from, to); err != nil {
		return err
	}

	if err := b.files.Rename(account, from, to); err != nil {
		// The register moved and the files didn't: move the register back,
		// so that the two never disagree about which check is which.
		if rerr := b.store.Renumber(ctx, account, to, from); rerr != nil {
			return fmt.Errorf("%w; and putting check %d back on %d failed too: %w", err, to, from, rerr)
		}

		return err
	}

	return b.redraw(ctx, account, to)
}

// --- helpers ----------------------------------------------------------------

func (b *Business) account(key string) (Account, layoutbus.Layout, error) {
	acct, err := b.accounts.Account(key)
	if err != nil {
		return Account{}, layoutbus.Layout{}, err
	}

	layout, err := layoutbus.Load(acct.Stock)
	if err != nil {
		return Account{}, layoutbus.Layout{}, err
	}

	return acct, layout, nil
}

// What Reconcile takes (docs/09-reconcile-api.md, "The calls"), refused here
// before printing rather than by Reconcile after: a check on paper that
// Reconcile won't keep is one the person has to void. The layout's boxes
// hold fewer characters than these today, so the layout refuses first; these
// hold whatever stock comes later to the contract.
const (
	MaxNumber = 9_999_999_999 // ten digits: Reconcile's longest check number
	MaxPayee  = 100           // characters
	MaxMemo   = 100           // characters
)

// validate refuses what can never be printed, and returns the check as it
// will be kept.
func (b *Business) validate(nc NewCheck) (Check, error) {
	c := Check{
		Account:   nc.Account,
		Number:    nc.Number,
		WrittenOn: day(nc.WrittenOn),
		Payee:     strings.TrimSpace(nc.Payee),
		Amount:    nc.Amount,
		Memo:      strings.TrimSpace(nc.Memo),
		StubNote:  strings.TrimRight(strings.ReplaceAll(nc.StubNote, "\r\n", "\n"), "\n "),
		ReprintOf: nc.ReprintOf,
	}

	switch {
	case c.Number < 1:
		return Check{}, Invalid{Field: "number", Sentence: "A check number is a whole number, 1 or more. Type the number on the paper in the tray."}
	case c.Number > MaxNumber:
		return Check{}, Invalid{Field: "number", Sentence: "A check number is at most ten digits. Type the number on the paper in the tray."}
	case utf8.RuneCountInString(strings.Join(strings.Fields(c.Payee), " ")) > MaxPayee:
		return Check{}, Invalid{Field: "payee", Sentence: fmt.Sprintf("A payee is at most %d characters.", MaxPayee)}
	case utf8.RuneCountInString(strings.Join(strings.Fields(c.Memo), " ")) > MaxMemo:
		return Check{}, Invalid{Field: "memo", Sentence: fmt.Sprintf("A memo is at most %d characters.", MaxMemo)}
	case nc.WrittenOn.IsZero():
		return Check{}, Invalid{Field: "date", Sentence: "Give the check a date."}
	case c.Payee == "":
		return Check{}, Invalid{Field: "payee", Sentence: "Say who the check is to."}
	case c.Amount <= 0:
		return Check{}, Invalid{Field: "amount", Sentence: "The amount must be more than zero."}
	case c.Amount > money.Max:
		return Check{}, Invalid{Field: "amount", Sentence: "That amount is more than this program can write in words."}
	}

	return c, nil
}

// why explains a conditional write that matched no row.
func (b *Business) why(ctx context.Context, account string, number int, verb string) error {
	c, err := b.store.Get(ctx, account, number)
	if err != nil {
		return err
	}

	return WrongState{Number: number, Sentence: fmt.Sprintf("Check %d is already %s, so it can't be %s.", number, c.State, verb)}
}

// redraw draws the check's image again from the register: after a void, or a
// corrected number.
func (b *Business) redraw(ctx context.Context, account string, number int) error {
	c, err := b.store.Get(ctx, account, number)
	if err != nil {
		return err
	}

	acct, layout, err := b.account(account)
	if err != nil {
		return err
	}

	img, err := image(layout, c, acct)
	if err != nil {
		return err
	}

	return b.files.SavePNG(account, number, img)
}

// placed is the check as the layout needs it.
func placed(c Check, acct Account) layoutbus.Check {
	return layoutbus.Check{
		Number:   c.Number,
		Date:     c.WrittenOn,
		Payee:    c.Payee,
		Amount:   c.Amount,
		Memo:     c.Memo,
		StubNote: c.StubNote,
		Last4:    acct.Last4,
		Void:     c.State == Void,
	}
}

// image is the check's PNG, the face only, as Reconcile will be sent it.
func image(l layoutbus.Layout, c Check, acct Account) ([]byte, error) {
	doc, area, err := l.Image(placed(c, acct))
	if err != nil {
		return nil, err
	}

	img, err := render.PNG(doc, ImageDPI, area)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("drawing the check's image: %w", err)
	}

	return buf.Bytes(), nil
}

// day is the date alone, as a day in no particular place: a check is dated a
// day, not a moment.
func day(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}

	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
