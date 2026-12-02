package writeapp

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
	"github.com/jroedel/reconcile-checks/business/domain/envelope/envelopebus"
	"github.com/jroedel/reconcile-checks/business/domain/layout/layoutbus"
	"github.com/jroedel/reconcile-checks/business/domain/print/printbus"
)

// The envelope step (docs/06-writing-a-check.md, "The envelope"): offered
// straight after Yes, and on a printed check's page on the Checks screen.
// Nothing about the check waits on it; Next check is always there.

type envelopeView struct {
	Draft envelopebus.Draft

	Notice  string // what became of the check, when the page follows Yes
	Address string // the box, one line a line
	Return  bool   // the return-address box
	Field   string
	Error   string
	Preview template.URL

	// After Print envelope: the job, followed as a check's is.
	Printed   bool
	Sent      printbus.Sent
	State     string
	Asked     string
	Refresh   bool
	JobURL    string
	Uncertain bool

	Next  string // the next check's address
	Again string // this page's, for a form posted back to it
}

// Envelope is the envelope step for a printed check.
//
//	sent       what became of sending the check, after Yes (checkbus.Sent*)
//	printer    after Print envelope: the printer and its job, to follow
//	job
//	uncertain  1 when the printer stopped answering after the envelope was sent
func (a *App) Envelope(w http.ResponseWriter, r *http.Request) {
	account, number, ok := a.key(w, r)
	if !ok {
		return
	}

	d, err := a.cfg.Envelopes.Draft(r.Context(), account, number)
	if err != nil {
		a.noEnvelope(w, r, err)
		return
	}

	q := r.URL.Query()
	v := envelopeView{Draft: d, Address: strings.Join(d.Address, "\n"), Return: d.Return}

	job, _ := strconv.Atoi(q.Get("job"))
	if job > 0 || q.Get("uncertain") != "" {
		v.Printed, v.Uncertain = true, q.Get("uncertain") != ""
		v.Sent = printbus.Sent{Printer: q.Get("printer"), Job: job}
		v.Return = q.Get("return") == "1"
	}

	if v.Sent.Job > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()

		st, err := a.cfg.Print.Status(ctx, v.Sent)
		v.State, v.Asked = stateText(st), sentence(err)
		v.JobURL = fmt.Sprintf("/checks/%s/%d/job?%s", url.PathEscape(account), number,
			url.Values{"printer": {v.Sent.Printer}, "job": {strconv.Itoa(v.Sent.Job)}}.Encode())

		// Without a script, the page asks again by reloading itself, as
		// the check's does, while the job is under way.
		v.Refresh = err == nil && !st.Done()
	}

	a.envelope(w, r, http.StatusOK, v)
}

// PrintEnvelope prints the envelope, once the person has said the checks
// are out of the tray, and keeps the address for the payee.
func (a *App) PrintEnvelope(w http.ResponseWriter, r *http.Request) {
	account, number, ok := a.key(w, r)
	if !ok {
		return
	}

	d, err := a.cfg.Envelopes.Draft(r.Context(), account, number)
	if err != nil {
		a.noEnvelope(w, r, err)
		return
	}

	req := envelopebus.Request{
		Account:   account,
		Number:    number,
		To:        layoutbus.Lines(r.PostFormValue("address")),
		Return:    r.PostFormValue("return") == "1",
		TrayReady: r.PostFormValue("tray") == "1",
	}

	v := envelopeView{Draft: d, Address: r.PostFormValue("address"), Return: req.Return}

	sent, err := a.cfg.Envelopes.Print(r.Context(), req)
	if err != nil {
		if inv, ok := errors.AsType[envelopebus.Invalid](err); ok {
			v.Field, v.Error = inv.Field, inv.Sentence
			a.envelope(w, r, http.StatusUnprocessableEntity, v)

			return
		}

		// The printer refused, or can't be reached, or stopped answering:
		// an envelope costs an envelope, so the page says what happened
		// and the person looks at the tray.
		v.Error = sentence(err)
		a.envelope(w, r, http.StatusBadGateway, v)

		return
	}

	q := url.Values{"printer": {sent.Printer}, "job": {strconv.Itoa(sent.Job)}}
	if req.Return {
		q.Set("return", "1")
	}
	if s := r.URL.Query().Get("sent"); s != "" {
		q.Set("sent", s)
	}

	http.Redirect(w, r, fmt.Sprintf("/checks/%s/%d/envelope?%s", url.PathEscape(account), number, q.Encode()), http.StatusSeeOther)
}

// envelope renders the step, with what the page around it needs.
func (a *App) envelope(w http.ResponseWriter, r *http.Request, status int, v envelopeView) {
	c := v.Draft.Check
	q := r.URL.Query()
	sent := q.Get("sent") // on the page, and on the form's own address when it is posted back

	if sent != "" {
		v.Notice = a.printed(r, c.Account, strconv.Itoa(c.Number), sent)
	}

	next := url.Values{"account": {c.Account}}
	if v.Printed {
		next.Set("envelope", "1")
	}
	v.Next = "/?" + next.Encode()

	again := url.Values{}
	if sent != "" {
		again.Set("sent", sent)
	}
	v.Again = fmt.Sprintf("/checks/%s/%d/envelope", url.PathEscape(c.Account), c.Number)
	if len(again) > 0 {
		v.Again += "?" + again.Encode()
	}

	pq := url.Values{"account": {c.Account}, "address": {v.Address}}
	if v.Return {
		pq.Set("return", "1")
	}
	v.Preview = template.URL("/envelope.png?" + pq.Encode())

	a.cfg.Render.Render(w, r, status, "envelope", v)
}

// noEnvelope answers a check that has none, or that isn't there.
func (a *App) noEnvelope(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, checkbus.ErrNotFound):
		http.NotFound(w, r)
	case errors.Is(err, envelopebus.ErrNoEnvelope):
		a.form(w, r, http.StatusConflict, formView{Error: "Only a check that printed correctly has an envelope."})
	default:
		a.fail(w, r, err)
	}
}
