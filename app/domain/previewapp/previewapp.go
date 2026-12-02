// Package previewapp draws the check as it will print, for the live preview
// (docs/03-the-local-app.md, "The screens"): GET /preview.png with the check's
// fields in the query, answered with a picture, or with the sentence saying
// what doesn't fit. GET /envelope.png does the same for the envelope a check
// is mailed in (docs/06, "The envelope").
//
// The picture is drawn by the same code as the paper and the image sent to
// Reconcile (business/domain/layout/layoutbus), so a payee that runs into the
// amount is seen here before it is printed.
package previewapp

import (
	"bytes"
	"errors"
	"image/png"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jroedel/reconcile-checks/business/domain/envelope/envelopebus"
	"github.com/jroedel/reconcile-checks/business/domain/layout/layoutbus"
	"github.com/jroedel/reconcile-checks/business/domain/settings/settingsbus"
	"github.com/jroedel/reconcile-checks/business/types/money"
	"github.com/jroedel/reconcile-checks/foundation/render"
)

// Resolutions: the face sharp enough to read a memo, the whole page small
// enough to send at every pause in typing.
const (
	faceDPI  = 150
	wholeDPI = 90
)

// Accounts says which stock an account prints on, and its last four for the
// image (settingsbus).
type Accounts interface {
	Account(key string) (settingsbus.Account, error)
}

// Config is what the app needs.
type Config struct {
	// Stock is the layout drawn on when no account is named, or the one
	// named isn't there.
	Stock string

	Accounts Accounts

	// Envelopes draws the envelope a check is mailed in; nil answers its
	// picture with 404.
	Envelopes *envelopebus.Business
}

// App holds the handlers.
type App struct {
	cfg    Config
	layout layoutbus.Layout
}

// New loads the default layout.
func New(cfg Config) (*App, error) {
	l, err := layoutbus.Load(cfg.Stock)
	if err != nil {
		return nil, err
	}

	return &App{cfg: cfg, layout: l}, nil
}

// Preview answers GET /preview.png.
//
//	date      YYYY-MM-DD, default today
//	payee, amount, memo, note
//	number    the check number, drawn where the stock prints it
//	whole     1 for the whole page with both stubs; otherwise the check alone
//	account   the account's key: its stock, and its last four on the image
func (a *App) Preview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	layout := a.layout

	c := layoutbus.Check{
		Date:     time.Now(),
		Payee:    q.Get("payee"),
		Memo:     q.Get("memo"),
		StubNote: strings.ReplaceAll(q.Get("note"), "\r\n", "\n"),
	}

	if d := q.Get("date"); d != "" {
		t, err := time.Parse(time.DateOnly, d)
		if err != nil {
			refuse(w, "The date should look like 2026-11-20.")
			return
		}
		c.Date = t
	}

	if s := q.Get("amount"); s != "" {
		amount, err := money.Parse(s)
		if err != nil {
			refuse(w, err.Error())
			return
		}
		c.Amount = amount
	}

	if n, err := strconv.Atoi(q.Get("number")); err == nil && n > 0 {
		c.Number = n
	}

	if key := q.Get("account"); key != "" && a.cfg.Accounts != nil {
		if acct, err := a.cfg.Accounts.Account(key); err == nil {
			if l, err := layoutbus.Load(acct.Stock); err == nil {
				layout = l
			}
			c.Last4 = acct.Last4
		}
	}

	var (
		doc  render.Doc
		area render.Area
		dpi  float64
		err  error
	)

	if q.Get("whole") == "1" {
		doc, err = layout.Preview(c)
		area, dpi = doc.Whole(), wholeDPI
	} else {
		doc, area, err = layout.Image(c)
		dpi = faceDPI
	}

	if err != nil {
		if _, ok := errors.AsType[layoutbus.TooLong](err); ok {
			refuse(w, err.Error())
			return
		}
		if _, ok := errors.AsType[layoutbus.BadCharacter](err); ok {
			refuse(w, err.Error())
			return
		}

		http.Error(w, "The preview could not be drawn.", http.StatusInternalServerError)

		return
	}

	img, err := render.PNG(doc, dpi, area)
	if err != nil {
		http.Error(w, "The preview could not be drawn.", http.StatusInternalServerError)
		return
	}

	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		http.Error(w, "The preview could not be drawn.", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.Write(b.Bytes())
}

// refuse answers 422 with a sentence the page shows beside the field.
func refuse(w http.ResponseWriter, sentence string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusUnprocessableEntity)
	w.Write([]byte(sentence))
}

// envelopeDPI draws a #10 about as wide as the check's face.
const envelopeDPI = 100

// Envelope answers GET /envelope.png: the envelope as it will print, wide,
// as it is read.
//
//	account   the account's key: its return address
//	address   the address block, one line a line
//	return    1 to print the account's return address
func (a *App) Envelope(w http.ResponseWriter, r *http.Request) {
	if a.cfg.Envelopes == nil {
		http.NotFound(w, r)
		return
	}

	q := r.URL.Query()

	d, err := a.cfg.Envelopes.Preview(q.Get("account"), layoutbus.Lines(q.Get("address")), q.Get("return") == "1")
	if err != nil {
		if inv, ok := errors.AsType[envelopebus.Invalid](err); ok {
			refuse(w, inv.Sentence)
			return
		}

		http.Error(w, "The preview could not be drawn.", http.StatusInternalServerError)

		return
	}

	img, err := render.PNG(d, envelopeDPI, d.Whole())
	if err != nil {
		http.Error(w, "The preview could not be drawn.", http.StatusInternalServerError)
		return
	}

	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		http.Error(w, "The preview could not be drawn.", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.Write(b.Bytes())
}
