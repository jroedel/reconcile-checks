// Package payeesapp is the Payees screen (docs/03-the-local-app.md, "The
// screens"; docs/06, "Payee addresses"): the payees this computer knows,
// paid from here or with an address kept for envelopes, with Reconcile's
// found by the search; and one payee, their checks from here, and their
// address to correct or forget.
//
// An envelope to a payee is printed on the envelope page, by a link: an
// app never imports another.
package payeesapp

import (
	"embed"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/jroedel/reconcile-checks/app/sdk/page"
	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
	"github.com/jroedel/reconcile-checks/business/domain/envelope/envelopebus"
	"github.com/jroedel/reconcile-checks/business/domain/layout/layoutbus"
	"github.com/jroedel/reconcile-checks/business/domain/payee/payeebus"
	"github.com/jroedel/reconcile-checks/business/domain/settings/settingsbus"
)

//go:embed templates
var templates embed.FS

// Config is what the app needs.
type Config struct {
	Render    *page.Renderer
	Payees    *payeebus.Business
	Envelopes *envelopebus.Business
	Checks    *checkbus.Business
	Settings  *settingsbus.Business
}

// App holds the handlers.
type App struct{ cfg Config }

// New parses the app's pages.
func New(cfg Config) (*App, error) {
	for name, file := range map[string]string{
		"payees": "templates/payees.html",
		"payee":  "templates/payee.html",
	} {
		if err := cfg.Render.Add(name, templates, file); err != nil {
			return nil, err
		}
	}

	return &App{cfg: cfg}, nil
}

type listView struct {
	Payees   []row
	Q        string
	Account  settingsbus.Account // whose list in Reconcile the search asks
	Accounts []settingsbus.Account
	Error    string
}

// row is a payee as the list shows them.
type row struct {
	payeebus.Payee
	Below    string // the address's lines after the name, on one line
	Page     string // the payee's page
	Envelope string // Print envelope, to them
}

// List is the payees, or those matching the search.
//
//	q        part of a name, or of an address; also asked of Reconcile
//	account  whose payees in Reconcile the search asks (with several)
func (a *App) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	v := listView{Q: strings.TrimSpace(q.Get("q"))}

	s, err := a.cfg.Settings.Settings()
	if err != nil {
		v.Error = sentence(err)
	}
	v.Accounts = s.Accounts

	if len(s.Accounts) > 0 {
		v.Account = s.Accounts[0]

		want := q.Get("account")
		if want == "" {
			want, _ = a.cfg.Checks.LastAccount(r.Context())
		}

		for _, acct := range s.Accounts {
			if acct.Key == want {
				v.Account = acct
			}
		}
	}

	payees, err := a.cfg.Payees.Payees(r.Context(), v.Account.Key, v.Q)
	if err != nil {
		v.Error = sentence(err)
	}

	for _, p := range payees {
		v.Payees = append(v.Payees, row{
			Payee:    p,
			Below:    below(p.Address),
			Page:     payeePage(p.Name, ""),
			Envelope: envelopePage(p.Name, v.Account.Key),
		})
	}

	a.cfg.Render.Render(w, r, http.StatusOK, "payees", v)
}

type payeeView struct {
	Name    string // the payee, as last printed
	Checks  []checkbus.Check
	Kept    bool
	Address string // the lines after the name, one a line
	Field   string
	Error   string
	Notice  string

	Envelope string
}

// shown is how many checks to one payee their page lists, from the
// register's most recent.
const shown = 10

// Payee is one payee: their checks from this computer, and their address.
//
//	name   the payee
//	done   saved or forgotten, after a change
func (a *App) Payee(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := strings.TrimSpace(q.Get("name"))
	if name == "" {
		http.Redirect(w, r, "/payees", http.StatusSeeOther)
		return
	}

	v := payeeView{Name: name}

	switch q.Get("done") {
	case "saved":
		v.Notice = "Address saved. The next envelope to " + name + " starts with it."
	case "forgotten":
		v.Notice = "Address forgotten."
	}

	a.payee(w, r, http.StatusOK, v, true)
}

// payee renders a payee's page, with their checks and, when fresh, the
// address kept.
func (a *App) payee(w http.ResponseWriter, r *http.Request, status int, v payeeView, fresh bool) {
	ctx := r.Context()

	if kept, ok, err := a.cfg.Payees.Address(ctx, v.Name); err != nil {
		v.Error = sentence(err)
	} else if ok {
		v.Kept = true
		if fresh && len(kept.Lines) > 0 {
			v.Name, v.Address = kept.Lines[0], strings.Join(kept.Lines[1:], "\n")
		}
	}

	latest, err := a.cfg.Checks.Latest(ctx, 200)
	if err != nil {
		v.Error = sentence(err)
	}

	for _, c := range latest {
		if payeebus.Key(c.Payee) == payeebus.Key(v.Name) && len(v.Checks) < shown {
			v.Checks = append(v.Checks, c)
		}
	}

	if !fresh {
		v.Kept = v.Kept || v.Address != ""
	}

	v.Envelope = envelopePage(v.Name, "")

	a.cfg.Render.Render(w, r, status, "payee", v)
}

// Save keeps the address typed on a payee's page, as an envelope would
// print it.
func (a *App) Save(w http.ResponseWriter, r *http.Request) {
	payee := r.PostFormValue("payee")
	name := r.PostFormValue("name")
	address := layoutbus.Lines(r.PostFormValue("address"))

	err := a.cfg.Envelopes.Keep(r.Context(), payee, name, address)
	if err != nil {
		v := payeeView{Name: payee, Address: r.PostFormValue("address"), Error: sentence(err)}
		status := http.StatusInternalServerError

		if inv, ok := errors.AsType[envelopebus.Invalid](err); ok {
			v.Field, v.Error, status = inv.Field, inv.Sentence, http.StatusUnprocessableEntity
		}

		a.payee(w, r, status, v, false)

		return
	}

	http.Redirect(w, r, payeePage(strings.TrimSpace(name), "saved"), http.StatusSeeOther)
}

// Forget forgets a payee's address. Their checks stay in the register.
func (a *App) Forget(w http.ResponseWriter, r *http.Request) {
	payee := r.PostFormValue("payee")

	if err := a.cfg.Payees.Forget(r.Context(), payee); err != nil {
		a.payee(w, r, http.StatusInternalServerError, payeeView{Name: payee, Error: sentence(err)}, true)
		return
	}

	http.Redirect(w, r, payeePage(payee, "forgotten"), http.StatusSeeOther)
}

// below is an address's lines after the name, on one line, for the list.
func below(lines []string) string {
	if len(lines) < 2 {
		return ""
	}

	return strings.Join(lines[1:], ", ")
}

func payeePage(name, done string) string {
	q := url.Values{"name": {name}}
	if done != "" {
		q.Set("done", done)
	}

	return "/payees/payee?" + q.Encode()
}

func envelopePage(name, account string) string {
	q := url.Values{"payee": {name}}
	if account != "" {
		q.Set("account", account)
	}

	return "/envelope?" + q.Encode()
}

// sentence is an error as a sentence a person reads.
func sentence(err error) string {
	if err == nil {
		return ""
	}

	s := err.Error()
	if s == "" {
		return ""
	}

	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}

	return s
}
