// Package checksapp is the Checks screen (docs/03-the-local-app.md, "The
// screens"): the register, most recent first, with what Reconcile has of
// each; one check with its image; voiding a check later; and correcting a
// number to the one on the paper.
package checksapp

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jroedel/reconcile-checks/app/sdk/page"
	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
)

//go:embed templates
var templates embed.FS

// Config is what the app needs.
type Config struct {
	Render *page.Renderer
	Checks *checkbus.Business
}

// App holds the handlers.
type App struct{ cfg Config }

// New parses the app's pages.
func New(cfg Config) (*App, error) {
	for name, file := range map[string]string{
		"checks": "templates/checks.html",
		"check":  "templates/check.html",
	} {
		if err := cfg.Render.Add(name, templates, file); err != nil {
			return nil, err
		}
	}

	return &App{cfg: cfg}, nil
}

// shown is how many checks the register screen lists: a few months of
// checks, which is what anyone looks back over here. Reconcile is the books.
const shown = 200

type listView struct {
	Checks  []checkbus.Check
	Files   map[string]string // by "account/number": "3 files, 2 sent", for a check that has any
	Waiting string            // "2 files waiting for Reconcile", or empty
	Show    string            // all, void, unsent
	Unsent  int
	Error   string
	Notice  string // after Send now
}

// List is the register.
func (a *App) List(w http.ResponseWriter, r *http.Request) {
	show := r.URL.Query().Get("show")

	all, err := a.cfg.Checks.Latest(r.Context(), shown)
	unsent, uerr := a.cfg.Checks.Unsent(r.Context())

	v := listView{Show: show, Unsent: len(unsent), Error: sentence(errors.Join(err, uerr))}

	if q := r.URL.Query(); q.Has("sent") {
		n, _ := strconv.Atoi(q.Get("sent"))
		v.Notice = fmt.Sprintf("Sent %d %s to Reconcile.", n, plural(n, "check", "checks"))

		if stopped := q.Get("stopped"); stopped != "" {
			v.Error = "Sending stopped: " + stopped
		}
	}

	v.Files = a.fileLines(r.Context(), checksOf(all, unsent, show))

	if n, ferr := a.cfg.Checks.FilesWaiting(r.Context()); ferr == nil && n > 0 {
		v.Waiting = fmt.Sprintf("%d %s waiting for Reconcile.", n, plural(n, "file", "files"))
	}

	switch show {
	case "void":
		for _, c := range all {
			if c.State == checkbus.Void {
				v.Checks = append(v.Checks, c)
			}
		}
	case "unsent":
		v.Checks = unsent
	default:
		v.Show = "all"
		v.Checks = all
	}

	a.cfg.Render.Render(w, r, http.StatusOK, "checks", v)
}

type fileView struct {
	Name, Size, State string
}

type checkView struct {
	Files   []fileView
	Check   checkbus.Check
	Error   string
	Field   string
	Notice  string
	Sending string // what Reconcile has of it, in words
}

// Check is one check, with its image.
func (a *App) Check(w http.ResponseWriter, r *http.Request) {
	c, ok := a.get(w, r)
	if !ok {
		return
	}

	notice := ""
	switch r.URL.Query().Get("done") {
	case "void":
		notice = fmt.Sprintf("Check %d is void. Write VOID across the paper, if you have it, and keep it.", c.Number)
	case "renumbered":
		notice = fmt.Sprintf("This check is now number %d.", c.Number)
	}

	a.show(w, r, http.StatusOK, checkView{Check: c, Notice: notice})
}

// Image is the check's PNG.
func (a *App) Image(w http.ResponseWriter, r *http.Request) {
	account, number, ok := key(w, r)
	if !ok {
		return
	}

	b, err := a.cfg.Checks.Image(r.Context(), account, number)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", "image/png")
	w.Write(b)
}

// Void voids a check later: lost in the mail, written in error, never cashed.
func (a *App) Void(w http.ResponseWriter, r *http.Request) {
	c, ok := a.get(w, r)
	if !ok {
		return
	}

	if err := a.cfg.Checks.Void(r.Context(), c.Account, c.Number, r.PostFormValue("reason")); err != nil {
		a.show(w, r, http.StatusUnprocessableEntity, checkView{Check: c, Error: sentence(err), Field: "reason"})
		return
	}

	// Sent, then voided, in Reconcile by the register's own pass.
	a.cfg.Checks.Nudge()

	http.Redirect(w, r, checkPage(c.Account, c.Number)+"?done=void", http.StatusSeeOther)
}

// Renumber corrects the check's number to the one on the paper.
func (a *App) Renumber(w http.ResponseWriter, r *http.Request) {
	c, ok := a.get(w, r)
	if !ok {
		return
	}

	to, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("to")))
	if err != nil {
		to = 0
	}

	if err := a.cfg.Checks.Renumber(r.Context(), c.Account, c.Number, to); err != nil {
		a.show(w, r, http.StatusUnprocessableEntity, checkView{Check: c, Error: sentence(err), Field: "to"})
		return
	}

	// The corrected number goes to Reconcile afresh.
	a.cfg.Checks.Nudge()

	http.Redirect(w, r, checkPage(c.Account, to)+"?done=renumbered", http.StatusSeeOther)
}

// sendWithin is how long Send now waits for Reconcile.
const sendWithin = time.Minute

// SendNow sends everything waiting, refused or not yet due included: the
// person has looked, and perhaps fixed what Reconcile refused there.
func (a *App) SendNow(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), sendWithin)
	defer cancel()

	n, err := a.cfg.Checks.SendDue(ctx, true)
	if err != nil {
		http.Redirect(w, r, "/checks?show=unsent&sent="+strconv.Itoa(n)+"&stopped="+url.QueryEscape(sentence(err)), http.StatusSeeOther)
		return
	}

	http.Redirect(w, r, "/checks?show=unsent&sent="+strconv.Itoa(n), http.StatusSeeOther)
}

func (a *App) show(w http.ResponseWriter, r *http.Request, status int, v checkView) {
	v.Sending = sending(v.Check)

	if files, err := a.cfg.Checks.CheckAttachments(r.Context(), v.Check.Account, v.Check.Number); err == nil {
		for _, f := range files {
			v.Files = append(v.Files, fileView{Name: f.Name, Size: page.Size(f.Size), State: fileState(v.Check, f)})
		}
	}

	a.cfg.Render.Render(w, r, status, "check", v)
}

// checksOf is the checks the screen is about to list.
func checksOf(all, unsent []checkbus.Check, show string) []checkbus.Check {
	switch show {
	case "void":
		return slices.DeleteFunc(slices.Clone(all), func(c checkbus.Check) bool { return c.State != checkbus.Void })
	case "unsent":
		return unsent
	}

	return all
}

// fileLines is, for each check listed that has files, "3 files, 2 sent". One
// small query a check, on a register of at most `shown` rows on this
// computer's own disk, which is cheaper than a second query to keep in step.
func (a *App) fileLines(ctx context.Context, checks []checkbus.Check) map[string]string {
	out := map[string]string{}

	for _, c := range checks {
		files, err := a.cfg.Checks.CheckAttachments(ctx, c.Account, c.Number)
		if err != nil || len(files) == 0 {
			continue
		}

		sent := 0
		for _, f := range files {
			if !f.SentAt.IsZero() {
				sent++
			}
		}

		out[fmt.Sprintf("%s/%d", c.Account, c.Number)] = fmt.Sprintf("%d %s, %d sent", len(files), plural(len(files), "file", "files"), sent)
	}

	return out
}

// fileState says where a file is, in the order things happen to it: taken, or
// not to be sent for a void check, or held back until its check is, or waiting
// for Reconcile.
func fileState(c checkbus.Check, f checkbus.Attachment) string {
	switch {
	case !f.SentAt.IsZero():
		return "sent to Reconcile"
	case c.State == checkbus.Void:
		return "not sent: the check is void"
	case c.Send.SentAt.IsZero():
		return "waiting for the check to be sent"
	default:
		return "waiting for Reconcile"
	}
}

// sending says what Reconcile has of the check.
func sending(c checkbus.Check) string {
	switch {
	case c.State == checkbus.Printing:
		return "Not yet: nobody has said whether it printed correctly."
	case c.Send.Refusal != "" && !c.Send.SentAt.IsZero():
		// The check was taken; what was refused is one of its files.
		return "Reconcile has it, but refused a file: " + c.Send.Refusal
	case c.Send.Refusal != "":
		return "Reconcile refused it: " + c.Send.Refusal
	case !c.Send.NextTry.IsZero():
		return fmt.Sprintf("Waiting to be sent: Reconcile couldn't be reached (tried %d %s). It is tried again %s, or with Send now.",
			c.Send.Attempts, plural(c.Send.Attempts, "time", "times"), c.Send.NextTry.Format("at 3:04 PM"))
	case c.State == checkbus.Void && !c.Send.VoidSentAt.IsZero():
		return "Reconcile has it, voided."
	case !c.Send.SentAt.IsZero() && c.State == checkbus.Void:
		return "Reconcile has it; the void is waiting to be sent."
	case !c.Send.SentAt.IsZero():
		return "Reconcile has it."
	default:
		return "Waiting to be sent to Reconcile."
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}

	return many
}

func (a *App) get(w http.ResponseWriter, r *http.Request) (checkbus.Check, bool) {
	account, number, ok := key(w, r)
	if !ok {
		return checkbus.Check{}, false
	}

	c, err := a.cfg.Checks.Get(r.Context(), account, number)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, checkbus.ErrNotFound) {
			status = http.StatusNotFound
		}

		a.cfg.Render.Render(w, r, status, "checks", listView{Show: "all", Error: sentence(err)})

		return checkbus.Check{}, false
	}

	return c, true
}

func key(w http.ResponseWriter, r *http.Request) (string, int, bool) {
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		http.NotFound(w, r)
		return "", 0, false
	}

	return r.PathValue("account"), n, true
}

func checkPage(account string, number int) string {
	return fmt.Sprintf("/checks/%s/%d", url.PathEscape(account), number)
}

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
