package writeapp

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
	"github.com/jroedel/reconcile-checks/business/domain/envelope/envelopebus"
	"github.com/jroedel/reconcile-checks/business/domain/layout/layoutbus"
	"github.com/jroedel/reconcile-checks/business/domain/payee/payeebus"
	"github.com/jroedel/reconcile-checks/business/domain/print/printbus"
	"github.com/jroedel/reconcile-checks/business/domain/settings/settingsbus"
)

// The envelope (docs/06-writing-a-check.md, "The envelope" and "An envelope
// without a check"): one page, two ways in. Offered straight after Yes, and
// on a printed check's page, for the check's payee; and from the menu's
// Print an envelope, or a payee's Print envelope, on its own. Nothing about
// a check waits on it.

type envelopeView struct {
	Draft envelopebus.Draft

	// Alone is an envelope without a check: the name is chosen here, and
	// with more than one account, the account (its printer and return
	// address).
	Alone    bool
	Accounts []settingsbus.Account
	Payees   []string // the names the Name field completes from
	Known    string   // under Name: whether the program knows the name

	Notice  string // what became of the check, when the page follows Yes
	Name    string
	Address string // the lines after the name, one a line
	Return  string // the return address chosen: an ID, empty for none

	// ReturnAddresses are the computer's, for the menu; none, no menu.
	ReturnAddresses []settingsbus.ReturnAddress
	Field           string
	Error           string
	Preview         template.URL

	// After Print envelope: the job, followed as a check's is.
	Printed   bool
	Sent      printbus.Sent
	State     string
	Asked     string
	Refresh   bool
	JobURL    string
	Uncertain bool

	Next    string // the next check's address
	Another string // a new envelope's, alone
	Again   string // this page's, for the form posted back to it
}

// Envelope is the envelope for a printed check.
//
//	sent       what became of sending the check, after Yes (checkbus.Sent*)
//	printer    after Print envelope: the printer and its job, to follow
//	job
//	return     1 when the envelope was printed with the return address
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

	a.envelope(w, r, http.StatusOK, a.printedView(r, newView(d)))
}

// EnvelopeAlone is an envelope without a check.
//
//	account   whose printer and return address; the one used last by default
//	payee     who it is to, with their kept address (from Payees)
//	address   the lines after the name, kept when the account is changed
//	return    the return address chosen, kept likewise
//	printer, job, return, uncertain   after Print envelope, as above
func (a *App) EnvelopeAlone(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	account, ok := a.envelopeAccount(r.Context(), q.Get("account"))
	if !ok {
		http.Redirect(w, r, "/", http.StatusSeeOther) // the form says to add an account in Settings
		return
	}

	d, err := a.cfg.Envelopes.DraftFor(r.Context(), account, q.Get("payee"))
	if err != nil {
		a.fail(w, r, err)
		return
	}

	v := newView(d)
	v.Alone = true

	// The choice is kept when the account is changed: the account picks the
	// printer, not the return address.
	if q.Has("return") {
		v.Return = q.Get("return")
	}

	if address, ok := q["address"]; ok {
		v.Address = strings.Join(layoutbus.Lines(strings.Join(address, "\n")), "\n")
	}

	a.envelope(w, r, http.StatusOK, a.printedView(r, v))
}

// newView is the page for a draft, before anything is posted.
func newView(d envelopebus.Draft) envelopeView {
	return envelopeView{Draft: d, Name: d.Name, Address: strings.Join(d.Address, "\n"), Return: d.ReturnID}
}

// printedView adds, after Print envelope, the job and its state.
func (a *App) printedView(r *http.Request, v envelopeView) envelopeView {
	q := r.URL.Query()

	job, _ := strconv.Atoi(q.Get("job"))
	if job == 0 && q.Get("uncertain") == "" {
		return v
	}

	v.Printed, v.Uncertain = true, q.Get("uncertain") != ""
	v.Sent = printbus.Sent{Printer: q.Get("printer"), Job: job}
	v.Return = q.Get("return")

	if v.Sent.Job > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()

		st, err := a.cfg.Print.Status(ctx, v.Sent)
		v.State, v.Asked = stateText(st), sentence(err)
		job := url.Values{"printer": {v.Sent.Printer}, "job": {strconv.Itoa(v.Sent.Job)}}.Encode()
		v.JobURL = "/envelope/job?" + job
		if v.Draft.Check.Number > 0 {
			v.JobURL = fmt.Sprintf("/checks/%s/%d/job?%s", url.PathEscape(v.Draft.Check.Account), v.Draft.Check.Number, job)
		}

		// Without a script, the page asks again by reloading itself, as a
		// check's does, while the job is under way.
		v.Refresh = err == nil && !st.Done()
	}

	return v
}

// PrintEnvelope prints the envelope for a printed check.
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

	a.printEnvelope(w, r, d, false)
}

// PrintAlone prints an envelope without a check.
func (a *App) PrintAlone(w http.ResponseWriter, r *http.Request) {
	account := r.PostFormValue("account")

	d, err := a.cfg.Envelopes.DraftFor(r.Context(), account, r.PostFormValue("name"))
	if errors.Is(err, settingsbus.ErrNoAccount) {
		d, err = a.cfg.Envelopes.DraftFor(r.Context(), a.defaultAccount(r.Context()), "")
	}

	if err != nil {
		a.fail(w, r, err)
		return
	}

	a.printEnvelope(w, r, d, true)
}

// printEnvelope prints, once the person has said the checks are out of the
// tray, and keeps the address.
func (a *App) printEnvelope(w http.ResponseWriter, r *http.Request, d envelopebus.Draft, alone bool) {
	req := envelopebus.Request{
		Account:   d.Account.Key,
		Number:    d.Check.Number,
		Name:      r.PostFormValue("name"),
		Address:   layoutbus.Lines(r.PostFormValue("address")),
		ReturnID:  r.PostFormValue("return"),
		TrayReady: r.PostFormValue("tray") == "1",
	}
	if alone {
		req.Account = r.PostFormValue("account")
	}

	v := envelopeView{Draft: d, Alone: alone, Name: req.Name, Address: r.PostFormValue("address"), Return: req.ReturnID}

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
	if req.ReturnID != "" {
		q.Set("return", req.ReturnID)
	}

	where := fmt.Sprintf("/checks/%s/%d/envelope", url.PathEscape(d.Account.Key), d.Check.Number)
	if alone {
		where = "/envelope"
		q.Set("account", req.Account)
		q.Set("payee", strings.TrimSpace(req.Name))
	} else if s := r.URL.Query().Get("sent"); s != "" {
		q.Set("sent", s)
	}

	http.Redirect(w, r, where+"?"+q.Encode(), http.StatusSeeOther)
}

// envelope renders the page, with what the page around it needs.
func (a *App) envelope(w http.ResponseWriter, r *http.Request, status int, v envelopeView) {
	ctx := r.Context()
	acct := v.Draft.Account.Key

	if all, err := a.cfg.Settings.Settings(); err == nil {
		v.ReturnAddresses = all.ReturnAddresses
	}

	next := url.Values{"account": {acct}}
	if v.Printed {
		next.Set("envelope", "1")
	}
	v.Next = "/?" + next.Encode()

	if v.Alone {
		v.Again = "/envelope"
		v.Another = "/envelope?" + url.Values{"account": {acct}}.Encode()

		s, _ := a.cfg.Settings.Settings()
		v.Accounts = s.Accounts
		v.Payees, _ = a.cfg.Checks.PayeesFor(ctx, acct, "", 200)
		v.Payees = withKept(ctx, a.cfg.Payees, v.Payees, "", 200)
		v.Known = a.known(ctx, acct, v.Name)
	} else {
		c := v.Draft.Check

		// sent is on the page's address, and on the form's own when it is
		// posted back.
		v.Again = fmt.Sprintf("/checks/%s/%d/envelope", url.PathEscape(c.Account), c.Number)
		if sent := r.URL.Query().Get("sent"); sent != "" {
			v.Notice = a.printed(r, c.Account, strconv.Itoa(c.Number), sent)
			v.Again += "?" + url.Values{"sent": {sent}}.Encode()
		}
	}

	to := envelopebus.To(v.Name, strings.Split(v.Address, "\n"))
	pq := url.Values{"account": {acct}, "address": {strings.Join(to, "\n")}}
	if v.Return != "" {
		pq.Set("return", v.Return)
	}
	v.Preview = template.URL("/envelope.png?" + pq.Encode())

	a.cfg.Render.Render(w, r, status, "envelope", v)
}

// envelopeAccount is the account an envelope on its own starts on: the one
// asked for, or the one used last, or the first; false when this computer
// has none.
func (a *App) envelopeAccount(ctx context.Context, asked string) (string, bool) {
	s, err := a.cfg.Settings.Settings()
	if err != nil || len(s.Accounts) == 0 {
		return "", false
	}

	if slices.ContainsFunc(s.Accounts, func(x settingsbus.Account) bool { return x.Key == asked }) {
		return asked, true
	}

	return a.defaultAccount(ctx), true
}

// defaultAccount is the one used last, or the first.
func (a *App) defaultAccount(ctx context.Context) string {
	s, _ := a.cfg.Settings.Settings()

	last, _ := a.cfg.Checks.LastAccount(ctx)
	if slices.ContainsFunc(s.Accounts, func(x settingsbus.Account) bool { return x.Key == last }) {
		return last
	}

	if len(s.Accounts) > 0 {
		return s.Accounts[0].Key
	}

	return ""
}

// Address is the address kept for a name, for the envelope's script to fill
// in when a name is chosen: {"kept":true,"name":"…","address":["…"]}.
func (a *App) Address(w http.ResponseWriter, r *http.Request) {
	out := struct {
		Kept    bool     `json:"kept"`
		Name    string   `json:"name"`
		Address []string `json:"address"`
	}{Address: []string{}}

	lines, ok, err := a.cfg.Envelopes.Kept(r.Context(), r.URL.Query().Get("payee"))
	if err == nil && ok && len(lines) > 0 {
		out.Kept, out.Name, out.Address = true, lines[0], lines[1:]
	}

	reply(w, out)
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

// withKept is names with the names that have an address kept added, once
// each however they are typed, at most n.
func withKept(ctx context.Context, payees *payeebus.Business, names []string, q string, n int) []string {
	kept, err := payees.Named(ctx, q, n)
	if err != nil {
		return names
	}

	for _, k := range kept {
		if len(names) >= n {
			break
		}

		if !slices.ContainsFunc(names, func(x string) bool { return payeebus.Key(x) == payeebus.Key(k) }) {
			names = append(names, k)
		}
	}

	return names
}
