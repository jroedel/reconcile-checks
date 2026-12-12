package muxer_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jroedel/reconcile-checks/app/sdk/mid"
	"github.com/jroedel/reconcile-checks/app/sdk/muxer"
	"github.com/jroedel/reconcile-checks/app/sdk/page"
	"github.com/jroedel/reconcile-checks/app/sdk/presence"
	"github.com/jroedel/reconcile-checks/business/domain/books/booksbus"
	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
	"github.com/jroedel/reconcile-checks/business/domain/check/stores/checkdb"
	"github.com/jroedel/reconcile-checks/business/domain/check/stores/checkfiles"
	"github.com/jroedel/reconcile-checks/business/domain/envelope/envelopebus"
	"github.com/jroedel/reconcile-checks/business/domain/payee/payeebus"
	"github.com/jroedel/reconcile-checks/business/domain/payee/stores/payeedb"
	"github.com/jroedel/reconcile-checks/business/domain/print/printbus"
	"github.com/jroedel/reconcile-checks/business/domain/settings/settingsbus"
	"github.com/jroedel/reconcile-checks/business/domain/settings/stores/settingsfile"
	"github.com/jroedel/reconcile-checks/business/domain/signin/signinbus"
	"github.com/jroedel/reconcile-checks/business/domain/update/updatebus"
	"github.com/jroedel/reconcile-checks/business/sdk/reconcile"
	"github.com/jroedel/reconcile-checks/business/sdk/reconcile/reconciletest"
	"github.com/jroedel/reconcile-checks/foundation/ipp"
	"github.com/jroedel/reconcile-checks/foundation/ipp/ipptest"
	"github.com/jroedel/reconcile-checks/foundation/mdns"
	"github.com/jroedel/reconcile-checks/foundation/secretstore"
	"github.com/jroedel/reconcile-checks/foundation/sqldb"
)

const host = "127.0.0.1:7461"

type fixture struct {
	h        http.Handler
	sessions *mid.Sessions
	keys     mid.Keys
	quit     chan struct{}
	printer  *ipptest.Server
	config   string
	settings *settingsbus.Business
	checks   *checkbus.Business
	books    *reconciletest.Server // a Reconcile, with two invented accounts
}

// finder "finds" the fake printer, as mDNS would find a real one.
type finder struct{ s *ipptest.Server }

func (f finder) Browse(_ context.Context, service string) ([]mdns.Service, error) {
	if service != "_ipp._tcp" {
		return nil, nil
	}

	u, _ := url.Parse(f.s.Server.URL)
	port, _ := strconv.Atoi(u.Port())

	return []mdns.Service{{
		Instance: "HP LaserJet M612 [46CBDF]", Type: service, Host: u.Hostname(), Port: port,
		TXT: map[string]string{"rp": "ipp/print", "ty": "HP LaserJet M612"},
	}}, nil
}

// setup is the whole program on fakes, in temporary folders of the test's
// own. Every test here runs in parallel because nothing in a fixture is
// shared: a test that needs something global leaves out t.Parallel and says
// why.
func setup(t *testing.T) *fixture {
	t.Helper()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	db, err := sqldb.Open(filepath.Join(t.TempDir(), "register.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	if err := sqldb.Init(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	if err := checkdb.Init(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	if err := payeedb.Init(t.Context(), db); err != nil {
		t.Fatal(err)
	}

	keys := mid.NewKeys()
	sessions := mid.New(keys)

	render, err := page.New(log, sessions, "v0.0.0-test")
	if err != nil {
		t.Fatal(err)
	}

	quit := make(chan struct{}, 1)

	printer := ipptest.New()
	t.Cleanup(printer.Close)

	config := filepath.Join(t.TempDir(), "config.toml")
	settings := settingsbus.New(settingsfile.New(config))

	books := reconciletest.New(
		reconciletest.Account{ID: "acc1", Name: "Checking A", Last4: "1234", Currency: "USD", Organization: "Parish A"},
		reconciletest.Account{ID: "acc2", Name: "Checking B", Last4: "5678", Currency: "USD"},
	)
	t.Cleanup(books.Close)

	client, err := reconcile.New(books.URL, "v0.0.0-test")
	if err != nil {
		t.Fatal(err)
	}

	signIn := signinbus.New(signinbus.Config{Client: client, Store: secretstore.File(filepath.Join(t.TempDir(), "key")), Device: "Office"})

	inBooks := booksbus.New(booksbus.Config{SignIn: signIn, Settings: settings})

	kept := checkfiles.New(filepath.Join(t.TempDir(), "checks"))

	checks := checkbus.New(checkbus.Config{
		Store:    checkdb.NewStore(db),
		Files:    kept,
		Drafts:   checkfiles.NewDrafts(filepath.Join(t.TempDir(), "drafts"), kept),
		Accounts: settings.ForChecks(),
		Books:    inBooks,
		Sender:   inBooks,
	})

	printing := printbus.New(settings, &ipp.Client{User: "reconcile-checks"})
	payees := payeebus.New(payeebus.Config{Store: payeedb.NewStore(db), Checks: checks})

	h, err := muxer.New(muxer.Config{
		Log:      log,
		Version:  "v0.0.0-test",
		Port:     func() string { return "7461" },
		Sessions: sessions,
		Render:   render,
		Presence: presence.New(time.Hour, "v0.0.0-test"),
		DB:       db,
		Schema:   sqldb.Infrastructure,
		Quit:     func() { quit <- struct{}{} },
		Settings: settings,
		Print:    printing,
		Finder:   finder{printer},
		Checks:   checks,
		Payees:   payees,
		Envelopes: envelopebus.New(envelopebus.Config{
			Checks: checks, Payees: payees, Settings: settings, Print: printing,
		}),
		Updates: updatebus.New(updatebus.Config{Version: "v0.0.0-test", Data: t.TempDir()}),
		Context: t.Context(),
		SignIn:  signIn,
	})
	if err != nil {
		t.Fatal(err)
	}

	return &fixture{h: h, sessions: sessions, keys: keys, quit: quit, printer: printer, config: config, settings: settings, checks: checks, books: books}
}

type req struct {
	method, path string
	host         string
	session      bool
	site, origin string
	form         url.Values
}

func (f *fixture) do(r req) *httptest.ResponseRecorder {
	var body io.Reader
	if r.form != nil {
		body = strings.NewReader(r.form.Encode())
	}

	q := httptest.NewRequest(r.method, r.path, body)
	q.Host = host
	if r.host != "" {
		q.Host = r.host
	}
	if r.form != nil {
		q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if r.session {
		q.AddCookie(f.sessions.Cookie())
	}
	if r.site != "" {
		q.Header.Set("Sec-Fetch-Site", r.site)
	}
	if r.origin != "" {
		q.Header.Set("Origin", r.origin)
	}

	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, q)

	return w
}

func (f *fixture) token() url.Values {
	return url.Values{mid.FormField: {f.sessions.FormToken()}}
}

// Each route, reached the wrong way, is refused by the gate that should
// refuse it -- and reached the right way, is answered.
func TestTheGates(t *testing.T) {
	t.Parallel()

	f := setup(t)

	cases := []struct {
		name string
		r    req
		want int
	}{
		{"home with the session", req{method: "GET", path: "/", session: true}, http.StatusOK},
		{"home without it", req{method: "GET", path: "/"}, http.StatusUnauthorized},
		{"home, rebound name", req{method: "GET", path: "/", host: "evil.example:7461", session: true}, http.StatusMisdirectedRequest},
		{"settings with the session", req{method: "GET", path: "/settings", session: true}, http.StatusOK},
		{"an unknown page with the session", req{method: "GET", path: "/nowhere", session: true}, http.StatusNotFound},
		{"an unknown page without it", req{method: "GET", path: "/nowhere"}, http.StatusUnauthorized},
		{"healthz, no session needed", req{method: "GET", path: "/healthz"}, http.StatusOK},
		{"healthz, rebound name", req{method: "GET", path: "/healthz", host: "evil.example:7461"}, http.StatusMisdirectedRequest},
		{"quit from another website", req{method: "POST", path: "/quit", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"quit without the form token", req{method: "POST", path: "/quit", session: true, site: "same-origin", origin: "http://" + host, form: url.Values{}}, http.StatusForbidden},
		{"quit with a stale form token", req{method: "POST", path: "/quit", session: true, site: "same-origin", origin: "http://" + host, form: url.Values{mid.FormField: {"stale"}}}, http.StatusForbidden},
		{"quit without the session", req{method: "POST", path: "/quit", site: "same-origin", origin: "http://" + host, form: f.token()}, http.StatusUnauthorized},
		{"launch with no key", req{method: "POST", path: "/launch", form: url.Values{}}, http.StatusForbidden},
		{"launch with the wrong key", req{method: "POST", path: "/launch", form: url.Values{"key": {base64.RawURLEncoding.EncodeToString([]byte("wrong"))}}}, http.StatusForbidden},
		{"launch from another website, even with the key", req{method: "POST", path: "/launch", site: "cross-site", origin: "https://evil.example", form: url.Values{"key": {base64.RawURLEncoding.EncodeToString(f.keys.Launch)}}}, http.StatusForbidden},
		{"open with a token never made", req{method: "GET", path: "/open?k=nonsense"}, http.StatusForbidden},
		{"a preview with the session", req{method: "GET", path: "/preview.png?payee=Payee+A&amount=12.50", session: true}, http.StatusOK},
		{"a whole-page preview", req{method: "GET", path: "/preview.png?payee=Payee+A&amount=12.50&whole=1", session: true}, http.StatusOK},
		{"a preview without the session", req{method: "GET", path: "/preview.png?payee=Payee+A"}, http.StatusUnauthorized},
		{"a preview of an amount that isn't one", req{method: "GET", path: "/preview.png?amount=12.345", session: true}, http.StatusUnprocessableEntity},
		{"adding a printer from another website", req{method: "POST", path: "/settings/printers", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"adding a printer without the session", req{method: "POST", path: "/settings/printers", site: "same-origin", origin: "http://" + host, form: f.token()}, http.StatusUnauthorized},
		{"update now from another website", req{method: "POST", path: "/settings/update", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"update now with no session", req{method: "POST", path: "/settings/update", site: "same-origin", origin: "http://" + host}, http.StatusUnauthorized},
		{"a calibration page from another website", req{method: "POST", path: "/settings/printer/calibrate", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"a printer that isn't there", req{method: "GET", path: "/settings/printer?name=Nowhere", session: true}, http.StatusNotFound},
		{"an account that isn't there", req{method: "GET", path: "/settings/accounts/nowhere", session: true}, http.StatusNotFound},
		{"the callback with a state nobody made", req{method: "GET", path: "/callback?code=x&state=forged&iss=x", site: "cross-site"}, http.StatusBadRequest},
		{"the callback, rebound name", req{method: "GET", path: "/callback?code=x&state=forged", host: "evil.example:7461"}, http.StatusMisdirectedRequest},
		{"keeping a key without the session", req{method: "GET", path: "/settings/reconcile/keep?h=x"}, http.StatusUnauthorized},
		{"keeping a key nobody handed off", req{method: "GET", path: "/settings/reconcile/keep?h=x", session: true}, http.StatusUnprocessableEntity},
		{"signing in without the session", req{method: "GET", path: "/settings/reconcile/sign-in"}, http.StatusUnauthorized},
		{"signing out from another website", req{method: "POST", path: "/settings/reconcile/sign-out", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"signing out without the session", req{method: "POST", path: "/settings/reconcile/sign-out", site: "same-origin", origin: "http://" + host, form: f.token()}, http.StatusUnauthorized},
		{"send now from another website", req{method: "POST", path: "/checks/send", session: true, site: "cross-site", origin: "https://evil.example", form: f.token()}, http.StatusForbidden},
		{"send now without the session", req{method: "POST", path: "/checks/send", site: "same-origin", origin: "http://" + host, form: f.token()}, http.StatusUnauthorized},
		{"a preview of a payee too long", req{method: "GET", path: "/preview.png?amount=1&payee=" + strings.Repeat("x", 300), session: true}, http.StatusUnprocessableEntity},
	}

	for _, c := range cases {
		if got := f.do(c.r).Code; got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

func TestQuitFromOurOwnPageCloses(t *testing.T) {
	t.Parallel()

	f := setup(t)

	w := f.do(req{method: "POST", path: "/quit", session: true, site: "same-origin", origin: "http://" + host, form: f.token()})
	if w.Code != http.StatusOK {
		t.Fatalf("quit: %d %s", w.Code, w.Body)
	}

	select {
	case <-f.quit:
	default:
		t.Error("quit answered but did not close the program")
	}
}

// A second start: the launch key buys a fresh token, the token buys the
// session cookie once, and only once.
func TestASecondStartGetsInWithTheLaunchKey(t *testing.T) {
	t.Parallel()

	f := setup(t)

	w := f.do(req{method: "POST", path: "/launch", form: url.Values{"key": {base64.RawURLEncoding.EncodeToString(f.keys.Launch)}}})
	if w.Code != http.StatusOK {
		t.Fatalf("launch: %d %s", w.Code, w.Body)
	}

	path := w.Body.String()
	if !strings.HasPrefix(path, "/open?k=") {
		t.Fatalf("launch answered %q", path)
	}

	first := f.do(req{method: "GET", path: path})
	if first.Code != http.StatusSeeOther {
		t.Fatalf("open: %d", first.Code)
	}

	var cookie *http.Cookie
	for _, c := range first.Result().Cookies() {
		if c.Name == mid.CookieName {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie = %+v; want HttpOnly and SameSite=Strict", cookie)
	}

	if again := f.do(req{method: "GET", path: path}); again.Code != http.StatusForbidden {
		t.Errorf("the same token twice: %d, want 403", again.Code)
	}

	if to := first.Header().Get("Location"); to != "/" {
		t.Errorf("open went to %q, want home", to)
	}
}

// The first start after installing opens at Settings; nothing else in the
// query can send the browser anywhere.
func TestTheFirstStartOpensAtSettings(t *testing.T) {
	t.Parallel()

	f := setup(t)

	for to, want := range map[string]string{"settings": "/settings", "https://evil.example": "/", "/checks": "/"} {
		w := f.do(req{method: "GET", path: "/open?k=" + url.QueryEscape(f.sessions.Mint()) + "&to=" + url.QueryEscape(to)})
		if got := w.Header().Get("Location"); w.Code != http.StatusSeeOther || got != want {
			t.Errorf("to=%s: %d to %q, want %q", to, w.Code, got, want)
		}
	}
}

func TestEveryAnswerCarriesThePolicy(t *testing.T) {
	t.Parallel()

	f := setup(t)

	w := f.do(req{method: "GET", path: "/", session: true})

	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("CSP = %q", csp)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
}

// The page links its own files, and each is served under its hash, for ever.
func TestTheEmbeddedFilesAreServedUnderTheirHash(t *testing.T) {
	t.Parallel()

	f := setup(t)

	page := f.do(req{method: "GET", path: "/", session: true}).Body.String()

	for _, name := range []string{"app.css", "app.mjs", "img/icon.svg"} {
		link := find(page, name)
		if link == "" {
			t.Errorf("the page does not link %s", name)
			continue
		}

		w := f.do(req{method: "GET", path: link})
		if w.Code != http.StatusOK {
			t.Errorf("%s: %d", link, w.Code)
		}
		if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
			t.Errorf("%s: Cache-Control = %q", link, cc)
		}
	}

	if ct := f.do(req{method: "GET", path: find(page, "app.mjs")}).Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("the script is served as %q; a module script must be JavaScript", ct)
	}
}

// find returns the /static/ link in page that ends in name.
func find(page, name string) string {
	for part := range strings.SplitSeq(page, `"`) {
		if strings.HasPrefix(part, "/static/") && strings.HasSuffix(part, "/"+name) {
			return part
		}
	}

	return ""
}

// A printer is found, added and asked what it offers; how checks go through it
// is set and its calibration page reaches it with those options, before any
// account exists; then an account is set up on it -- all through the pages,
// as a person would.
func TestSettingUpAPrinterCalibratingItAndAddingAnAccount(t *testing.T) {
	t.Parallel()

	f := setup(t)

	post := func(path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()

		for k, v := range f.token() {
			form[k] = v
		}

		return f.do(req{method: "POST", path: path, session: true, site: "same-origin", origin: "http://" + host, form: form})
	}

	get := func(path string) string {
		t.Helper()

		w := f.do(req{method: "GET", path: path, session: true})
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: %d\n%s", path, w.Code, w.Body)
		}

		return w.Body.String()
	}

	found := get("/settings/printers/find")
	if !strings.Contains(found, "HP LaserJet M612 [46CBDF]") || !strings.Contains(found, f.printer.URL) {
		t.Fatalf("the printer on the network is not listed:\n%s", found)
	}

	w := post("/settings/printers", url.Values{"name": {"Office M612"}, "url": {f.printer.URL}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("adding the printer: %d\n%s", w.Code, w.Body)
	}

	if page := get(w.Header().Get("Location")); !strings.Contains(page, "HP LaserJet M612") || !strings.Contains(page, `<option value="tray-1">`) {
		t.Errorf("the printer's page doesn't offer its own trays:\n%s", page)
	}

	checks := url.Values{
		"name": {"Office M612"}, "tray": {"tray-1"}, "media_type": {"stationery-preprinted"},
		"feed": {"face down, top edge in first"}, "offset_x": {"0.5"}, "offset_y": {"-1"},
	}

	far := url.Values{}
	for k, v := range checks {
		far[k] = v
	}
	far["offset_y"] = []string{"12"}

	if w := post("/settings/printer/checks", far); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "at most 10 mm") {
		t.Errorf("an offset of 12 mm was not refused: %d", w.Code)
	}

	if w := post("/settings/printer/checks", checks); w.Code != http.StatusSeeOther {
		t.Fatalf("saving how checks go through the printer: %d\n%s", w.Code, w.Body)
	}

	// Before any account: the printer is checked on its own.
	if w := post("/settings/printer/calibrate", url.Values{"name": {"Office M612"}, "stock": {"walmart-voucher-top"}}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "job 1") {
		t.Fatalf("the calibration page: %d\n%s", w.Code, w.Body)
	}

	printed := f.printer.Printed()
	if len(printed) != 1 {
		t.Fatalf("%d pages reached the printer", len(printed))
	}

	if got := printed[0].Job["media-col/media-source"]; len(got) != 1 || got[0] != "tray-1" {
		t.Errorf("printed from %q", got)
	}

	// An invented account (CLAUDE.md, "This repository is public").
	account := url.Values{
		"key": {"checking-a"}, "name": {"Checking A"}, "last4": {"1234"},
		"stock": {"walmart-voucher-top"}, "printer": {"Office M612"}, "ceiling": {"5,000"},
	}

	bad := url.Values{}
	for k, v := range account {
		bad[k] = v
	}
	bad["last4"] = []string{"123456789"}

	if w := post("/settings/accounts", bad); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "last four digits") {
		t.Errorf("a whole account number was not refused: %d", w.Code)
	}

	if w := post("/settings/accounts", account); w.Code != http.StatusSeeOther {
		t.Fatalf("adding the account: %d\n%s", w.Code, w.Body)
	}

	if acct, err := f.settings.CheckAccount("checking-a"); err != nil || acct.OffsetX != 0.5 || acct.OffsetY != -1 {
		t.Errorf("the account prints with %+v (%v), not its printer's offset", acct, err)
	}

	if page := get("/settings/job?printer=Office+M612&job=1"); !strings.Contains(page, "completed") {
		t.Errorf("the job's page:\n%s", page)
	}

	if page := get("/settings"); !strings.Contains(page, "Checking A") || !strings.Contains(page, "Office M612") {
		t.Errorf("the overview doesn't list the account and printer:\n%s", page)
	}
}

// post is a write from one of this server's own pages.
func (f *fixture) post(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	for k, v := range f.token() {
		form[k] = v
	}

	return f.do(req{method: "POST", path: path, session: true, site: "same-origin", origin: "http://" + host, form: form})
}

func (f *fixture) get(t *testing.T, path string) string {
	t.Helper()

	w := f.do(req{method: "GET", path: path, session: true})
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d\n%s", path, w.Code, w.Body)
	}

	return w.Body.String()
}

// account sets up the fake printer and an invented account on it.
func (f *fixture) account(t *testing.T) {
	t.Helper()

	if err := f.settings.SavePrinter("", settingsbus.Printer{
		Name: "Office", URL: f.printer.URL, Tray: "tray-1", MediaType: "stationery-preprinted", Feed: "face down",
	}); err != nil {
		t.Fatal(err)
	}

	if err := f.settings.SaveAccount(settingsbus.Account{
		Key: "checking-a", Name: "Checking A", Last4: "1234", Stock: "walmart-voucher-top", Printer: "Office",
	}, true); err != nil {
		t.Fatal(err)
	}
}

// answers is the questions' answers the page carries, as it carries them.
func answers(page string) []string {
	var out []string
	for _, part := range strings.Split(page, `name="answered" value="`)[1:] {
		v, _, _ := strings.Cut(part, `"`)
		out = append(out, strings.ReplaceAll(v, "&#43;", "+"))
	}

	return out
}

// An invented check (CLAUDE.md, "This repository is public").
func check(number string) url.Values {
	return url.Values{
		"account": {"checking-a"}, "number": {number}, "date": {time.Now().Format(time.DateOnly)},
		"payee": {"Payee A Plumbing"}, "amount": {"1234.50"}, "memo": {"Kitchen drain repair"},
		"stub_note": {"Invoice 8812"},
	}
}

// A check is written, asked about, printed, confirmed; the next is jammed,
// voided and reprinted; the register shows both; and every way printing can
// fail leaves the register telling the truth.
func TestWritingAndPrintingAChecksThroughThePages(t *testing.T) {
	t.Parallel()

	f := setup(t)
	f.account(t)

	if page := f.get(t, "/"); !strings.Contains(page, "ending 1234") || !strings.Contains(page, "On Office, tray-1: face down.") {
		t.Fatalf("the form doesn't show the account:\n%s", page)
	}

	// A payee never paid is asked about, and nothing is printed until it is
	// answered.
	w := f.post(t, "/checks", check("1043"))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Payee A Plumbing is new. Keep it?") {
		t.Fatalf("not asked about the new payee: %d\n%s", w.Code, w.Body)
	}

	if n := len(f.printer.Printed()); n != 0 {
		t.Fatalf("%d checks printed before the question was answered", n)
	}

	yes := check("1043")
	yes["answered"] = answers(w.Body.String())

	// An answer is about what was asked: a changed payee is asked about anew.
	other := check("1043")
	other["payee"] = []string{"Payee B Gardening"}
	other["answered"] = yes["answered"]
	if w := f.post(t, "/checks", other); !strings.Contains(w.Body.String(), "Payee B Gardening is new.") {
		t.Errorf("an answer about one payee was taken for another")
	}

	w = f.post(t, "/checks", yes)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/checks/checking-a/1043/printing?") {
		t.Fatalf("printing 1043: %d %s\n%s", w.Code, w.Header().Get("Location"), w.Body)
	}

	printed := f.printer.Printed()
	if len(printed) != 1 || printed[0].Operation["job-name"][0] != "Check 1043" {
		t.Fatalf("the printer got %d jobs, named %q", len(printed), printed[0].Operation["job-name"])
	}

	if page := f.get(t, w.Header().Get("Location")); !strings.Contains(page, "Did it print correctly?") || !strings.Contains(page, "has printed it") {
		t.Errorf("the printing page:\n%s", page)
	}

	w = f.post(t, "/checks/checking-a/1043/printed", url.Values{})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("yes: %d\n%s", w.Code, w.Body)
	}

	// Yes offers the envelope, which Next check skips, back to the form on
	// the next number.
	if w.Header().Get("Location") != "/checks/checking-a/1043/envelope?sent=unlinked" {
		t.Errorf("yes goes to %q", w.Header().Get("Location"))
	}

	if page := f.get(t, w.Header().Get("Location")); !strings.Contains(page, "Check 1043 printed.") || !strings.Contains(page, `<a href="/?account=checking-a" id="next">Next check</a>`) {
		t.Errorf("after yes, the envelope step:\n%s", page)
	}

	if page := f.get(t, "/?account=checking-a"); !strings.Contains(page, `value="1044"`) || strings.Contains(page, "An envelope was printed last") {
		t.Errorf("next check, without an envelope, doesn't propose 1044 alone:\n%s", page)
	}

	// The next one jams, and is voided and reprinted on the number after.
	if w := f.post(t, "/checks", check("1044")); w.Code != http.StatusSeeOther {
		t.Fatalf("printing 1044: %d\n%s", w.Code, w.Body)
	}

	w = f.post(t, "/checks/checking-a/1044/reprint", url.Values{"reason": {"jam"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("no: %d\n%s", w.Code, w.Body)
	}

	page := f.get(t, w.Header().Get("Location"))
	if !strings.Contains(page, "Check 1044 is void.") || !strings.Contains(page, `value="1045"`) ||
		!strings.Contains(page, `value="Payee A Plumbing"`) || !strings.Contains(page, `name="reprint_of" value="1044"`) {
		t.Errorf("the reprint form:\n%s", page)
	}

	// The register.
	list := f.get(t, "/checks")
	if !strings.Contains(list, ">1043<") || !strings.Contains(list, ">1044<") || !strings.Contains(list, `class="void"`) {
		t.Errorf("the register:\n%s", list)
	}

	if page := f.get(t, "/checks/checking-a/1043"); !strings.Contains(page, "Waiting to be sent to Reconcile.") {
		t.Errorf("check 1043's page:\n%s", page)
	}

	if w := f.do(req{method: "GET", path: "/checks/checking-a/1043/image.png", session: true}); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" {
		t.Errorf("the image: %d %s", w.Code, w.Header().Get("Content-Type"))
	}

	// 1043 was really 1042 on the paper.
	if w := f.post(t, "/checks/checking-a/1043/renumber", url.Values{"to": {"1042"}}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/checks/checking-a/1042?done=renumbered" {
		t.Errorf("renumbering: %d %s", w.Code, w.Header().Get("Location"))
	}

	// A printer that refuses: nothing printed, and the number given back.
	f.printer.Refuse("print-scaling")

	w = f.post(t, "/checks", check("1045"))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Nothing was printed.") {
		t.Errorf("a refused job: %d\n%s", w.Code, w.Body)
	}

	if _, err := f.checks.Get(t.Context(), "checking-a", 1045); err == nil {
		t.Error("a check the printer refused kept its number")
	}

	// A printer that stops answering mid-job: the check may be on paper, so it
	// stays, and the person is asked.
	f.printer.Refuse("")
	f.printer.DropAfter("Print-Job")

	w = f.post(t, "/checks", check("1045"))
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "uncertain=1") {
		t.Fatalf("an uncertain job: %d %s\n%s", w.Code, w.Header().Get("Location"), w.Body)
	}

	if page := f.get(t, w.Header().Get("Location")); !strings.Contains(page, "may or may not have printed") {
		t.Errorf("the uncertain page:\n%s", page)
	}

	if page := f.get(t, "/"); !strings.Contains(page, "Check 1045 to Payee A Plumbing was sent to the printer, and nobody said") {
		t.Errorf("the form doesn't ask about the unanswered check:\n%s", page)
	}
}

// What the page's script asks as the form is typed: the server's own answers,
// from the code that prints.
func TestWhatTheScriptAsks(t *testing.T) {
	t.Parallel()

	f := setup(t)
	f.account(t)

	if body := f.get(t, "/write/amount?amount=1234.5"); !strings.Contains(body, `"figures":"$1,234.50"`) ||
		!strings.Contains(body, `"words":"One thousand two hundred thirty-four and 50/100"`) {
		t.Errorf("the amount: %s", body)
	}

	if body := f.get(t, "/write/amount?amount=12.345"); !strings.Contains(body, `"error":"`) || strings.Contains(body, `"error":""`) {
		t.Errorf("an amount that isn't one: %s", body)
	}

	if body := f.get(t, "/write/proposal?account=checking-a"); body != "{\"next\":0,\"last\":[],\"books\":false}\n" {
		t.Errorf("the proposal on an empty register: %s", body)
	}

	if body := f.get(t, "/write/defaults?account=checking-a&payee=Payee+A+Plumbing"); !strings.Contains(body, `"known":"New payee.","new":true`) ||
		strings.Contains(body, `"found":true`) {
		t.Errorf("a payee never paid: %s", body)
	}

	if body := f.get(t, "/write/defaults?account=checking-a&payee=+"); !strings.Contains(body, `"known":"","new":false`) {
		t.Errorf("no payee has a line: %s", body)
	}

	// Without the script, the form asking about a new payee says so under
	// the field too.
	if w := f.post(t, "/checks", check("1043")); !strings.Contains(w.Body.String(), `id="payee-known" aria-live="polite">New payee.</p>`) {
		t.Errorf("the form asking about a new payee has no line under Pay to:\n%s", w.Body)
	}

	yes := check("1043")
	yes["answered"] = []string{"new-payee=payee a plumbing"}
	if w := f.post(t, "/checks", yes); w.Code != http.StatusSeeOther {
		t.Fatalf("printing: %d\n%s", w.Code, w.Body)
	}

	if body := f.get(t, "/write/proposal?account=checking-a"); body != "{\"next\":1044,\"last\":[1043],\"books\":false}\n" {
		t.Errorf("the proposal after 1043: %s", body)
	}

	if body := f.get(t, "/write/defaults?account=checking-a&payee=payee+a+plumbing"); !strings.Contains(body, `"found":true`) ||
		!strings.Contains(body, `"amount":"1,234.50"`) || !strings.Contains(body, `"memo":"Kitchen drain repair"`) ||
		!strings.Contains(body, `"known":"Paid before: $1,234.50 on `) || !strings.Contains(body, `, check 1043.","new":false`) {
		t.Errorf("the payee's last check: %s", body)
	}

	if body := f.get(t, "/checks/checking-a/1043/job?printer=Office&job=1"); !strings.Contains(body, `"done":true`) || !strings.Contains(body, `"state":"completed"`) {
		t.Errorf("the job: %s", body)
	}

	if w := f.do(req{method: "GET", path: "/write/amount?amount=1"}); w.Code != http.StatusUnauthorized {
		t.Errorf("the amount without the session: %d", w.Code)
	}
}

// Settings says whether this copy updates itself, and a copy that can't
// refuses Update now, saying why rather than pretending to look.
func TestSettingsSaysWhetherThisCopyUpdates(t *testing.T) {
	t.Parallel()

	f := setup(t)

	if page := f.get(t, "/settings"); !strings.Contains(page, "<h2>Updates</h2>") || !strings.Contains(page, "development build") {
		t.Errorf("the Updates section:\n%s", page)
	}

	w := f.post(t, "/settings/update", url.Values{})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "development build") {
		t.Errorf("Update now on a development build: %d\n%s", w.Code, w.Body)
	}

	if page := f.get(t, "/settings/update/status"); !strings.Contains(page, `"state":"idle"`) || !strings.Contains(page, "development build") {
		t.Errorf("the status for the script: %s", page)
	}
}

// signIn goes through signing in as the browser does: Settings' link, to
// Reconcile, back to /callback without the cookie, and on to keep the key
// with it.
func (f *fixture) signIn(t *testing.T) {
	t.Helper()

	w := f.do(req{method: "GET", path: "/settings/reconcile/sign-in", session: true, site: "same-origin"})
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), f.books.URL+reconciletest.AuthorizePath+"?") {
		t.Fatalf("Sign in: %d to %q", w.Code, w.Header().Get("Location"))
	}

	to, _ := url.Parse(w.Header().Get("Location"))
	if got := to.Query().Get("redirect_uri"); got != "http://127.0.0.1:7461/callback" {
		t.Errorf("the redirect sent is %q", got)
	}

	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	resp, err := noFollow.Get(to.String())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	back, _ := url.Parse(resp.Header.Get("Location"))

	// Back from Reconcile's site, so without the cookie.
	w = f.do(req{method: "GET", path: back.RequestURI(), site: "cross-site"})
	if w.Code != http.StatusOK {
		t.Fatalf("the callback: %d\n%s", w.Code, w.Body)
	}

	keep, ok := strings.CutPrefix(w.Header().Get("Refresh"), "0; url=")
	if !ok || !strings.HasPrefix(keep, "/settings/reconcile/keep?h=") || !strings.Contains(w.Body.String(), keep[:20]) {
		t.Fatalf("the callback moves on to %q", w.Header().Get("Refresh"))
	}

	// Moved on by its own page, so with the cookie.
	w = f.do(req{method: "GET", path: keep, session: true, site: "same-origin"})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/settings?saved=signed-in" {
		t.Fatalf("keeping the key: %d to %q\n%s", w.Code, w.Header().Get("Location"), w.Body)
	}

	// The handoff is good once.
	if w := f.do(req{method: "GET", path: keep, session: true, site: "same-origin"}); w.Code == http.StatusSeeOther {
		t.Error("the same handoff kept a key twice")
	}
}

// Signed in, Settings offers Reconcile's accounts, and one becomes an
// account here, its name, last four and key filled in; one already here is
// linked; and signing out forgets the key.
func TestSigningInAndPrintingOnReconcilesAccounts(t *testing.T) {
	t.Parallel()

	f := setup(t)

	page := f.get(t, "/settings")
	if !strings.Contains(page, `href="/settings/reconcile/sign-in">Sign in to Reconcile</a>`) {
		t.Fatalf("Settings doesn't offer to sign in:\n%s", page)
	}

	if err := f.settings.SavePrinter("", settingsbus.Printer{Name: "Office", URL: f.printer.URL}); err != nil {
		t.Fatal(err)
	}

	f.signIn(t)

	page = f.get(t, "/settings?saved=signed-in")
	for _, want := range []string{
		"Signed in to Reconcile.",
		"as this computer, “Office”",
		`href="/settings/accounts/new?reconcile=acc1"`,
		`href="/settings/accounts/new?reconcile=acc2"`,
		"Parish A",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("Settings, signed in, lacks %q", want)
		}
	}

	form := f.get(t, "/settings/accounts/new?reconcile=acc1")
	for _, want := range []string{`value="checking-a"`, `value="Checking A"`, `value="1234"`, `<option value="acc1" selected>`} {
		if !strings.Contains(form, want) {
			t.Errorf("the new account's form lacks %q", want)
		}
	}

	account := url.Values{"key": {"checking-a"}, "name": {"Checking A"}, "last4": {"1234"}, "stock": {"walmart-voucher-top"}, "printer": {"Office"}, "reconcile_id": {"acc1"}}

	// An account the key doesn't reach is refused.
	bogus := url.Values{}
	for k, v := range account {
		bogus[k] = v
	}
	bogus.Set("reconcile_id", "acc-somebody-elses")

	if w := f.post(t, "/settings/accounts", bogus); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "doesn&#39;t offer that account") {
		t.Errorf("an account the key doesn't reach: %d", w.Code)
	}

	if w := f.post(t, "/settings/accounts", account); w.Code != http.StatusSeeOther {
		t.Fatalf("adding Reconcile's account: %d\n%s", w.Code, w.Body)
	}

	if a, _ := f.settings.Account("checking-a"); a.ReconcileID != "acc1" {
		t.Errorf("the account is linked to %q", a.ReconcileID)
	}

	page = f.get(t, "/settings")
	if !strings.Contains(page, "in Reconcile as Checking A") || strings.Contains(page, "new?reconcile=acc1") {
		t.Errorf("Settings doesn't show the account linked, or still offers it:\n%s", page)
	}

	// Reconcile away: the account can still be edited, and keeps its link.
	f.books.SetAccounts()
	account.Set("name", "Checking A, operating")

	if w := f.post(t, "/settings/accounts/checking-a", account); w.Code != http.StatusSeeOther {
		t.Fatalf("editing a linked account Reconcile no longer offers: %d\n%s", w.Code, w.Body)
	}

	if !strings.Contains(f.get(t, "/settings"), "Reconcile no longer offers its account") {
		t.Error("Settings doesn't say the account is gone from the key")
	}

	// Revoked on Reconcile: Settings asks to sign in again.
	f.books.RevokeAll()

	if page := f.get(t, "/settings"); !strings.Contains(page, "Sign in to Reconcile again") {
		t.Errorf("after the key was revoked, Settings doesn't ask to sign in again:\n%s", page)
	}

	f.signIn(t)

	if w := f.post(t, "/settings/reconcile/sign-out", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("signing out: %d", w.Code)
	}

	if page := f.get(t, "/settings?saved=signed-out"); !strings.Contains(page, "Signed out of Reconcile on this computer.") || !strings.Contains(page, ">Sign in to Reconcile</a>") {
		t.Errorf("after signing out:\n%s", page)
	}

	if a, _ := f.settings.Account("checking-a"); a.ReconcileID != "acc1" {
		t.Errorf("signing out unlinked the account: %q", a.ReconcileID)
	}
}

// The person saying no on Reconcile's page comes back to a page that says
// so, signed in to nothing.
func TestASignInTurnedDownSaysSo(t *testing.T) {
	t.Parallel()

	f := setup(t)
	f.books.Deny(true)

	w := f.do(req{method: "GET", path: "/settings/reconcile/sign-in", session: true, site: "same-origin"})

	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	resp, err := noFollow.Get(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	back, _ := url.Parse(resp.Header.Get("Location"))

	w = f.do(req{method: "GET", path: back.RequestURI(), site: "cross-site"})
	if w.Code != http.StatusOK || w.Header().Get("Refresh") != "" || !strings.Contains(w.Body.String(), "turned down on Reconcile") {
		t.Errorf("a sign-in turned down: %d, refresh %q\n%s", w.Code, w.Header().Get("Refresh"), w.Body)
	}
}

// Signed in, with the account linked: the number proposed takes Reconcile's,
// a number Reconcile has is refused before anything prints, payees complete
// from Reconcile, and with Reconcile away the check prints once the warning
// is answered.
func TestTheNumberIsCheckedWithReconcileBeforePrinting(t *testing.T) {
	t.Parallel()

	f := setup(t)
	f.account(t)
	f.signIn(t)

	a, _ := f.settings.Account("checking-a")
	a.ReconcileID = "acc1"
	if err := f.settings.SaveAccount(a, false); err != nil {
		t.Fatal(err)
	}

	f.books.SetAccounts(reconciletest.Account{ID: "acc1", Name: "Checking A", Last4: "1234", Currency: "USD", Highest: "1042", LastNumbers: []string{"1042", "1041"}})
	f.books.AddCheck("acc1", reconciletest.Check{Number: "1043", Amount: "120.00", Payee: "Payee B", WrittenOn: "2026-11-18"})
	f.books.SetPayees("acc1", "Payee A Plumbing", "Payee B Hardware")

	if page := f.get(t, "/?account=checking-a"); !strings.Contains(page, `value="1043"`) || !strings.Contains(page, "from both computers: 1042, 1041") {
		t.Errorf("the form doesn't propose 1043 from Reconcile's 1042")
	}

	if body := f.get(t, "/write/payees?account=checking-a&q=hard"); !strings.Contains(body, `"Payee B Hardware"`) {
		t.Errorf("completing a payee: %s", body)
	}

	form := check("1043")
	form.Add("answered", "new-payee=payee a plumbing")

	w := f.post(t, "/checks", form)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Check 1043 is already in Reconcile: to Payee B for $120.00") {
		t.Fatalf("printing on a number Reconcile has: %d\n%s", w.Code, w.Body)
	}

	if jobs := f.printer.Printed(); len(jobs) != 0 {
		t.Errorf("%d jobs reached the printer", len(jobs))
	}

	// Reconcile away: asked, then printed.
	f.books.Down(true)

	form = check("1044")
	form.Add("answered", "new-payee=payee a plumbing")

	w = f.post(t, "/checks", form)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "couldn&#39;t be checked against the other computer&#39;s checks") {
		t.Fatalf("offline: %d\n%s", w.Code, w.Body)
	}

	for _, a := range answers(w.Body.String()) {
		form.Add("answered", a)
	}

	if w := f.post(t, "/checks", form); w.Code != http.StatusSeeOther {
		t.Fatalf("offline, answered: %d\n%s", w.Code, w.Body)
	}
}

// Printed and confirmed, a check reaches Reconcile at once, with its image
// and through this computer's key; offline it waits, and Send now sends it;
// voided later, its void follows it.
func TestAPrintedCheckIsSentToReconcile(t *testing.T) {
	t.Parallel()

	f := setup(t)
	f.account(t)
	f.signIn(t)

	a, _ := f.settings.Account("checking-a")
	a.ReconcileID = "acc1"
	if err := f.settings.SaveAccount(a, false); err != nil {
		t.Fatal(err)
	}

	print := func(number string) {
		t.Helper()

		form := check(number)
		form.Add("answered", "new-payee=payee a plumbing")

		w := f.post(t, "/checks", form)
		if w.Code == http.StatusOK { // asked: offline, the number couldn't be checked
			for _, a := range answers(w.Body.String()) {
				form.Add("answered", a)
			}

			w = f.post(t, "/checks", form)
		}

		if w.Code != http.StatusSeeOther {
			t.Fatalf("printing %s: %d\n%s", number, w.Code, w.Body)
		}
	}

	print("1043")

	w := f.post(t, "/checks/checking-a/1043/printed", url.Values{})
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "sent=outstanding") {
		t.Fatalf("yes: %d to %q", w.Code, w.Header().Get("Location"))
	}

	if page := f.get(t, w.Header().Get("Location")); !strings.Contains(page, "Check 1043 printed and sent: it is in Reconcile on Checking A, outstanding") {
		t.Errorf("after yes:\n%s", page)
	}

	sent := f.books.Checks("acc1")["1043"]
	if sent.Payee != "Payee A Plumbing" || sent.Amount != "1234.50" || sent.Memo != "Kitchen drain repair" || !strings.HasPrefix(string(sent.Image), "\x89PNG") || !strings.HasPrefix(sent.Key, "rcn_") {
		t.Errorf("Reconcile has %+v", sent)
	}

	if page := f.get(t, "/checks/checking-a/1043"); !strings.Contains(page, "Reconcile has it.") || !strings.Contains(page, sent.URL) {
		t.Errorf("the check's page doesn't say Reconcile has it, with its link")
	}

	// Offline: kept, and sent by Send now.
	f.books.Down(true)
	print("1044")

	w = f.post(t, "/checks/checking-a/1044/printed", url.Values{})
	if !strings.Contains(w.Header().Get("Location"), "sent=later") {
		t.Fatalf("yes, offline: %q", w.Header().Get("Location"))
	}

	if page := f.get(t, "/checks/checking-a/1044"); !strings.Contains(page, "Waiting to be sent: Reconcile couldn&#39;t be reached (tried 1 time)") {
		t.Errorf("the waiting check's page:\n%s", page)
	}

	f.books.Down(false)

	w = f.post(t, "/checks/send", url.Values{})
	if w.Code != http.StatusSeeOther || !strings.Contains(f.get(t, w.Header().Get("Location")), "Sent 1 check to Reconcile.") {
		t.Errorf("send now: %d to %q", w.Code, w.Header().Get("Location"))
	}

	if _, ok := f.books.Checks("acc1")["1044"]; !ok {
		t.Error("send now didn't send 1044")
	}

	// Voided later: the void follows.
	if w := f.post(t, "/checks/checking-a/1043/void", url.Values{"reason": {"lost in the mail"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("void: %d", w.Code)
	}

	f.post(t, "/checks/send", url.Values{})

	if got := f.books.Checks("acc1")["1043"].State; got != "void" {
		t.Errorf("1043 in Reconcile is %q after its void", got)
	}

	if page := f.get(t, "/checks/checking-a/1043"); !strings.Contains(page, "Reconcile has it, voided.") {
		t.Errorf("the voided check's page doesn't say Reconcile has it voided")
	}

	// Another computer's check on a number: refused, side by side.
	f.books.AddCheck("acc1", reconciletest.Check{Number: "1046", Amount: "120.00", Payee: "Payee B", WrittenOn: "2026-11-18"})
	f.books.Down(true) // so the number isn't asked about before printing
	print("1046")
	f.books.Down(false)

	w = f.post(t, "/checks/checking-a/1046/printed", url.Values{})
	if !strings.Contains(w.Header().Get("Location"), "sent=refused") {
		t.Fatalf("yes, on a number another check has: %q", w.Header().Get("Location"))
	}

	page := f.get(t, "/checks/checking-a/1046")
	for _, want := range []string{"Reconcile refused it: Check 1046 in this account says something else", "Reconcile&#39;s check 1046: to Payee B for $120.00, written November 18, 2026.", "Correct its number"} {
		if !strings.Contains(page, want) {
			t.Errorf("the refused check's page lacks %q", want)
		}
	}
}

// The envelope after a check (docs/06, "The envelope"): offered after Yes,
// printed only once the person says the checks are out of the tray, sent
// as an envelope through the checks' tray, its address kept for the payee;
// and the next check asks whether the checks are back.
func TestAnEnvelopeAfterACheck(t *testing.T) {
	t.Parallel()

	f := setup(t)
	f.account(t)

	yes := check("1043")
	yes["answered"] = []string{"new-payee=payee a plumbing"}
	if w := f.post(t, "/checks", yes); w.Code != http.StatusSeeOther {
		t.Fatalf("printing: %d\n%s", w.Code, w.Body)
	}

	w := f.post(t, "/checks/checking-a/1043/printed", url.Values{})
	step := w.Header().Get("Location")

	page := f.get(t, step)
	for _, want := range []string{
		"Envelope for Payee A Plumbing?",
		`<input type="text" id="name" name="name" value="Payee A Plumbing" required autocomplete="off">`,
		`<textarea id="address" name="address" rows="4"></textarea>`,
		"The checks are out of tray-1, and one envelope is in",
		"tray-1: face up, the stamp end in first.",
		`src="/envelope.png?account=checking-a&amp;address=Payee&#43;A&#43;Plumbing"`,
		`aria-label="Tray seen from above: the envelope face up, the stamp end in first"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the envelope step lacks %q", want)
		}
	}

	if strings.Contains(page, "Print the return address") {
		t.Error("an account with no return address offers to print one")
	}

	address := "Attn: Accounts\n100 Main St\nTown, ST 00000"
	name := "Payee A Plumbing"

	// Not before the checks are out of the tray.
	w = f.post(t, "/checks/checking-a/1043/envelope?sent=unlinked", url.Values{"name": {name}, "address": {address}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Take the checks out of tray-1 and put in one envelope") {
		t.Fatalf("an envelope with the checks still in the tray: %d\n%s", w.Code, w.Body)
	}

	if n := len(f.printer.Printed()); n != 1 {
		t.Fatalf("the printer got %d jobs; the envelope was sent without the tray emptied", n)
	}

	// Nor an address that doesn't fit, which is said beside it.
	six := url.Values{"name": {name}, "address": {address + "\nLine 4\nLine 5"}, "tray": {"1"}}
	if w := f.post(t, "/checks/checking-a/1043/envelope", six); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), "The address has more lines than an envelope takes: at most 4 below the name.") {
		t.Errorf("six lines: %d\n%s", w.Code, w.Body)
	}

	w = f.post(t, "/checks/checking-a/1043/envelope?sent=unlinked", url.Values{"name": {name}, "address": {address}, "tray": {"1"}})
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/checks/checking-a/1043/envelope?") {
		t.Fatalf("printing the envelope: %d %q\n%s", w.Code, w.Header().Get("Location"), w.Body)
	}

	jobs := f.printer.Printed()
	if len(jobs) != 2 {
		t.Fatalf("the printer got %d jobs", len(jobs))
	}

	env := jobs[1]
	for attr, want := range map[string]string{
		"media-col/media-size/x-dimension": "10477",
		"media-col/media-size/y-dimension": "24130",
		"media-col/media-type":             "envelope",
		"media-col/media-source":           "tray-1",
		"print-scaling":                    "none",
		"sides":                            "one-sided",
	} {
		if got := env.Job[attr]; len(got) != 1 || got[0] != want {
			t.Errorf("the envelope job's %s is %q; want %s", attr, got, want)
		}
	}

	if got := env.Operation["job-name"]; len(got) != 1 || got[0] != "Envelope for check 1043" {
		t.Errorf("the envelope job is named %q", got)
	}

	// The page drawn tall, the envelope turned onto it, as the M612 feeds.
	if !strings.Contains(string(env.Document), "/MediaBox [0 0 297 684]") || !strings.Contains(string(env.Document), "q 0 1 -1 0 297 0 cm") {
		t.Error("the envelope's PDF isn't a tall page with the envelope turned onto it")
	}

	page = f.get(t, w.Header().Get("Location"))
	for _, want := range []string{"Put the checks back in tray-1.", "Print it again", `href="/?account=checking-a&amp;envelope=1"`, "Check 1043 printed."} {
		if !strings.Contains(page, want) {
			t.Errorf("after the envelope, the step lacks %q:\n%s", want, page)
		}
	}

	if page := f.get(t, "/?account=checking-a&envelope=1"); !strings.Contains(page, "An envelope was printed last. Are the checks back in tray-1?") {
		t.Errorf("the next check doesn't ask about the tray:\n%s", page)
	}

	// The address is kept for the payee, however typed, and said to be.
	if page := f.get(t, "/checks/checking-a/1043/envelope"); !strings.Contains(page, ">"+address+"</textarea>") || !strings.Contains(page, "The address last printed to Payee A Plumbing.") {
		t.Errorf("the address isn't offered again:\n%s", page)
	}

	if body := f.get(t, "/write/defaults?account=checking-a&payee=PAYEE+A+PLUMBING"); !strings.Contains(body, "check 1043. Address kept for envelopes.") {
		t.Errorf("the line under Pay to: %s", body)
	}

	// The preview: a picture, or why not.
	if w := f.do(req{method: "GET", path: "/envelope.png?account=checking-a&address=Payee+A", session: true}); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" {
		t.Errorf("the envelope's preview: %d %s", w.Code, w.Header().Get("Content-Type"))
	}

	if w := f.do(req{method: "GET", path: "/envelope.png?account=checking-a&address=", session: true}); w.Code != http.StatusOK {
		t.Errorf("a blank envelope, as Print an envelope opens: %d %s", w.Code, w.Body)
	}

	if w := f.do(req{method: "GET", path: "/envelope.png?address=Payee+A&return=gone", session: true}); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), "That return address was removed. Choose another.") {
		t.Errorf("a return address that isn't there: %d %s", w.Code, w.Body)
	}

	// With none saved there is no menu, and a line saying where to add one.
	if page := f.get(t, "/checks/checking-a/1043/envelope"); strings.Contains(page, `name="return"`) || !strings.Contains(page, `add one in Settings`) {
		t.Errorf("the envelope step with no return address saved:\n%s", page)
	}

	// The Checks screen offers it for a printed check.
	if page := f.get(t, "/checks/checking-a/1043"); !strings.Contains(page, `href="/checks/checking-a/1043/envelope" id="print-envelope"`) {
		t.Errorf("the check's page has no Print envelope")
	}

	// A void check has none.
	if w := f.post(t, "/checks/checking-a/1043/void", url.Values{"reason": {"lost in the mail"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("voiding: %d\n%s", w.Code, w.Body)
	}

	if w := f.do(req{method: "GET", path: "/checks/checking-a/1043/envelope", session: true}); w.Code != http.StatusConflict {
		t.Errorf("a void check's envelope: %d", w.Code)
	}
}

// An envelope without a check (docs/06, "An envelope without a check"):
// from the menu, to anyone; refused without the tray box; printed as an
// envelope named "Envelope"; its address kept under its name, and brought
// back for that name next time.
func TestAnEnvelopeWithoutACheck(t *testing.T) {
	t.Parallel()

	f := setup(t)
	f.account(t)

	if page := f.get(t, "/"); !strings.Contains(page, `<a href="/envelope">Print an envelope</a>`) {
		t.Error("the menu has no Print an envelope")
	}

	page := f.get(t, "/envelope")
	for _, want := range []string{
		"<h1>Print an envelope</h1>",
		`<input type="hidden" name="account" value="checking-a">`,
		`list="payees"`,
		"The checks are out of tray-1, and one envelope is in",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}

	letter := url.Values{"account": {"checking-a"}, "name": {"Donor C"}, "address": {"12 Elm St\nTown, ST 00000"}}

	if w := f.post(t, "/envelope", letter); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Take the checks out of tray-1") {
		t.Fatalf("without the tray box: %d\n%s", w.Code, w.Body)
	}

	if w := f.post(t, "/envelope", url.Values{"account": {"checking-a"}, "tray": {"1"}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Say who the envelope is to.") {
		t.Errorf("no name: %d\n%s", w.Code, w.Body)
	}

	if n := len(f.printer.Printed()); n != 0 {
		t.Fatalf("%d jobs printed before the envelope was asked for properly", n)
	}

	letter.Set("tray", "1")
	w := f.post(t, "/envelope", letter)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/envelope?") {
		t.Fatalf("printing: %d %q\n%s", w.Code, w.Header().Get("Location"), w.Body)
	}

	jobs := f.printer.Printed()
	if len(jobs) != 1 {
		t.Fatalf("%d jobs", len(jobs))
	}

	if got := jobs[0].Operation["job-name"]; len(got) != 1 || got[0] != "Envelope" {
		t.Errorf("the job is named %q", got)
	}

	if got := jobs[0].Job["media-col/media-type"]; len(got) != 1 || got[0] != "envelope" {
		t.Errorf("the job's media type is %q", got)
	}

	page = f.get(t, w.Header().Get("Location"))
	for _, want := range []string{"Put the checks back in tray-1.", `id="another"`, `value="Donor C"`, ">12 Elm St\nTown, ST 00000</textarea>"} {
		if !strings.Contains(page, want) {
			t.Errorf("after printing, the page lacks %q:\n%s", want, page)
		}
	}

	// Kept under the name, however it is typed next time.
	if body := f.get(t, "/write/address?payee=donor+c"); body != `{"kept":true,"name":"Donor C","address":["12 Elm St","Town, ST 00000"]}`+"\n" {
		t.Errorf("the kept address: %s", body)
	}

	if body := f.get(t, "/write/address?payee=Nobody"); body != `{"kept":false,"name":"","address":[]}`+"\n" {
		t.Errorf("a name with no address: %s", body)
	}

	if page := f.get(t, "/envelope?payee=DONOR+C"); !strings.Contains(page, `value="Donor C"`) || !strings.Contains(page, "The address last printed to Donor C.") {
		t.Errorf("from a payee, the address isn't brought:\n%s", page)
	}

	// Its job is followed at its own address.
	if body := f.get(t, "/envelope/job?printer=Office&job=1"); !strings.Contains(body, `"state":"completed"`) {
		t.Errorf("the job: %s", body)
	}
}

// The Payees screen (docs/03, "Payees"): the payees paid from here and the
// names with an address kept, newest first; Reconcile's found by a search;
// a payee's page with their checks, and their address saved or forgotten.
func TestThePayeesScreen(t *testing.T) {
	t.Parallel()

	f := setup(t)
	f.account(t)

	if page := f.get(t, "/payees"); !strings.Contains(page, `<a href="/payees">Payees</a>`) || !strings.Contains(page, "No payees yet.") {
		t.Errorf("an empty Payees screen:\n%s", page)
	}

	yes := check("1043")
	yes["answered"] = []string{"new-payee=payee a plumbing"}
	if w := f.post(t, "/checks", yes); w.Code != http.StatusSeeOther {
		t.Fatalf("printing: %d\n%s", w.Code, w.Body)
	}
	f.post(t, "/checks/checking-a/1043/printed", url.Values{})

	if w := f.post(t, "/envelope", url.Values{"account": {"checking-a"}, "name": {"Donor C"}, "address": {"12 Elm St\nTown, ST 00000"}, "tray": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("an envelope to a donor: %d\n%s", w.Code, w.Body)
	}

	page := f.get(t, "/payees")
	donor, plumber := strings.Index(page, "Donor C"), strings.Index(page, "Payee A Plumbing")
	if donor < 0 || plumber < 0 || donor > plumber {
		t.Errorf("not both, newest first:\n%s", page)
	}

	for _, want := range []string{
		"12 Elm St, Town, ST 00000",
		`<a href="/checks/checking-a/1043">$1,234.50, `,
		`, check 1043</a>`,
		"None kept",
		`href="/envelope?account=checking-a&amp;payee=Donor&#43;C">Print envelope</a>`,
		`href="/payees/payee?name=Payee&#43;A&#43;Plumbing"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the list lacks %q", want)
		}
	}

	// The envelope page completes from the donor too, the form doesn't.
	if body := f.get(t, "/write/payees?account=checking-a&q=don&addresses=1"); !strings.Contains(body, `"Donor C"`) {
		t.Errorf("the envelope's completion: %s", body)
	}
	if body := f.get(t, "/write/payees?account=checking-a&q=don"); strings.Contains(body, "Donor C") {
		t.Errorf("Pay to completes a name never paid: %s", body)
	}

	// A payee's page: their checks, and an address saved without printing.
	page = f.get(t, "/payees/payee?name=payee+a+plumbing")
	if !strings.Contains(page, `<a href="/checks/checking-a/1043">1043</a>`) || strings.Contains(page, "Forget the address") {
		t.Errorf("the payee's page:\n%s", page)
	}

	long := url.Values{"payee": {"Payee A Plumbing"}, "name": {strings.Repeat("Payee A Plumbing ", 8)}, "address": {"100 Main St"}}
	if w := f.post(t, "/payees/address", long); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "The name is too long to print") {
		t.Errorf("a name too long for the envelope: %d\n%s", w.Code, w.Body)
	}

	w := f.post(t, "/payees/address", url.Values{"payee": {"Payee A Plumbing"}, "name": {"Payee A Plumbing"}, "address": {"Attn: Accounts\n100 Main St\nTown, ST 00000"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/payees/payee?done=saved&name=Payee+A+Plumbing" {
		t.Fatalf("saving: %d %q\n%s", w.Code, w.Header().Get("Location"), w.Body)
	}

	page = f.get(t, w.Header().Get("Location"))
	if !strings.Contains(page, "Address saved.") || !strings.Contains(page, ">Attn: Accounts\n100 Main St\nTown, ST 00000</textarea>") || !strings.Contains(page, "Forget the address") {
		t.Errorf("after saving:\n%s", page)
	}

	if body := f.get(t, "/write/address?payee=payee+a+plumbing"); !strings.Contains(body, `"address":["Attn: Accounts","100 Main St","Town, ST 00000"]`) {
		t.Errorf("the envelope doesn't get the saved address: %s", body)
	}

	// Forgotten: the donor, known only by the address, leaves the list;
	// the plumber, paid from here, stays without one.
	for _, name := range []string{"Donor C", "Payee A Plumbing"} {
		if w := f.post(t, "/payees/forget", url.Values{"payee": {name}}); w.Code != http.StatusSeeOther {
			t.Fatalf("forgetting %s: %d", name, w.Code)
		}
	}

	page = f.get(t, "/payees")
	if strings.Contains(page, "Donor C") || !strings.Contains(page, "Payee A Plumbing") || strings.Contains(page, "100 Main St") {
		t.Errorf("after forgetting:\n%s", page)
	}

	// A search asks Reconcile too, on the linked account: its payees not
	// known here are listed after, once each.
	f.signIn(t)

	a, _ := f.settings.Account("checking-a")
	a.ReconcileID = "acc1"
	if err := f.settings.SaveAccount(a, false); err != nil {
		t.Fatal(err)
	}

	f.books.SetPayees("acc1", "Payee A Plumbing", "Payee R Roofing")

	page = f.get(t, "/payees?q=payee")
	if strings.Count(page, ">Payee A Plumbing</a>") != 1 || !strings.Contains(page, "<td>Payee R Roofing</td>") || !strings.Contains(page, "One of Reconcile's payees") {
		t.Errorf("searching, with Reconcile:\n%s", page)
	}

	if page := f.get(t, "/payees?q=nobody"); !strings.Contains(page, "No payee here or in Reconcile matches") {
		t.Errorf("a search that finds nobody:\n%s", page)
	}
}

// upload is a file sent from the form's script: the file as the body, its name
// beside it, and the form token in the header.
func (f *fixture) upload(draft, name string, body []byte, token bool) *httptest.ResponseRecorder {
	q := httptest.NewRequest("POST", "/write/drafts/"+draft+"/files", bytes.NewReader(body))
	q.Host = host
	q.AddCookie(f.sessions.Cookie())
	q.Header.Set("Sec-Fetch-Site", "same-origin")
	q.Header.Set("Origin", "http://"+host)
	q.Header.Set("X-File-Name", url.PathEscape(name))

	if token {
		q.Header.Set(mid.FormHeader, f.sessions.FormToken())
	}

	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, q)

	return w
}

// Files are picked on the form, kept in its draft, listed from what the
// program holds, carried by Print as a draft's name alone, and kept with the
// check.
func TestPickingFilesForACheck(t *testing.T) {
	t.Parallel()

	f := setup(t)
	f.account(t)

	// The form comes with a draft of its own, and says what it will print
	// with it.
	page := f.get(t, "/")
	draft := between(page, `name="draft" value="`, `"`)

	if !checkbus.ValidDraft(draft) || !strings.Contains(page, `0 of 10`) {
		t.Fatalf("the form has no draft or no count (draft %q)", draft)
	}

	pdf := []byte("%PDF-1.4\n% an invented invoice\n%%EOF\n")

	// Sent without the token it is refused, and nothing is kept.
	if w := f.upload(draft, "invoice.pdf", pdf, false); w.Code != http.StatusForbidden {
		t.Errorf("a file without the token: %d", w.Code)
	}

	w := f.upload(draft, "Invoice 8812.pdf", pdf, true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"Invoice 8812.pdf"`) {
		t.Fatalf("a file: %d\n%s", w.Code, w.Body)
	}

	// An executable named .pdf is refused, in a sentence, and the list is
	// still the one file.
	w = f.upload(draft, "invoice.pdf", []byte("MZ\x90\x00 not a pdf"), true)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "neither, whatever its name says") ||
		strings.Count(w.Body.String(), `"position"`) != 1 {
		t.Errorf("a file that is not one: %d\n%s", w.Code, w.Body)
	}

	// A name is only shown: markup in it comes back as text.
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	if w = f.upload(draft, `<img src=x onerror=alert(1)>.png`, png, true); w.Code != http.StatusOK {
		t.Fatalf("a png: %d\n%s", w.Code, w.Body)
	}

	post := check("1043")
	post["draft"] = []string{draft}
	post["answered"] = []string{"new-payee=payee a plumbing"}

	// A form back for an error still holds its files.
	bad := check("1043")
	bad["draft"] = []string{draft}
	bad["amount"] = []string{"12.345"}

	if w := f.post(t, "/checks", bad); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), "Invoice 8812.pdf") ||
		strings.Contains(w.Body.String(), "<img src=x") || !strings.Contains(w.Body.String(), "2 of 10") ||
		!strings.Contains(w.Body.String(), `value="`+draft+`"`) {
		t.Errorf("the form back for an error lost its files:\n%s", w.Body)
	}

	// Remove one.
	if w := f.post(t, "/write/drafts/"+draft+"/files/2/remove", url.Values{}); w.Code != http.StatusOK || strings.Count(w.Body.String(), `"position"`) != 1 {
		t.Errorf("remove: %d\n%s", w.Code, w.Body)
	}

	if w := f.post(t, "/checks", post); w.Code != http.StatusSeeOther {
		t.Fatalf("printing: %d\n%s", w.Code, w.Body)
	}

	kept, err := f.checks.CheckAttachments(t.Context(), "checking-a", 1043)
	if err != nil || len(kept) != 1 || kept[0].Name != "Invoice 8812.pdf" {
		t.Errorf("kept with the check: %v, %v", kept, err)
	}
}

// A draft's id is a folder's name, so what is not one is refused before
// anything is made from it; and the file route has its own, larger limit.
func TestTheFileRouteHoldsItsLimits(t *testing.T) {
	t.Parallel()

	f := setup(t)
	f.account(t)

	for _, draft := range []string{"short", strings.Repeat("g", 32), strings.Repeat("A", 32)} {
		if w := f.upload(draft, "a.pdf", []byte("%PDF-1.4\n"), true); w.Code != http.StatusUnprocessableEntity {
			t.Errorf("draft %q: %d\n%s", draft, w.Code, w.Body)
		}
	}

	draft := checkbus.NewDraft()

	big := append([]byte("%PDF-1.4\n"), make([]byte, checkbus.MaxAttachmentSize+1<<20)...)
	if w := f.upload(draft, "big.pdf", big, true); w.Code == http.StatusOK {
		t.Errorf("a file past the limit was taken")
	}

	ok := append([]byte("%PDF-1.4\n"), make([]byte, 5<<20)...)
	if w := f.upload(draft, "five.pdf", ok, true); w.Code != http.StatusOK {
		t.Errorf("a file of 5 MB, far past a form's 64 KB: %d\n%s", w.Code, w.Body)
	}
}

func between(s, from, to string) string {
	_, rest, _ := strings.Cut(s, from)
	v, _, _ := strings.Cut(rest, to)

	return v
}

// A check's files go to Reconcile after it, and are shown where the check is:
// on its page, with where each one is, and on the Checks screen as a count.
func TestTheFilesGoToReconcileAndTheChecksScreenShowsThem(t *testing.T) {
	t.Parallel()

	f := setup(t)
	f.account(t)
	f.signIn(t)

	a, _ := f.settings.Account("checking-a")
	a.ReconcileID = "acc1"
	if err := f.settings.SaveAccount(a, false); err != nil {
		t.Fatal(err)
	}

	pdf := []byte("%PDF-1.4\n% an invented invoice\n%%EOF\n")
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)

	write := func(number string, files map[string][]byte) {
		t.Helper()

		draft := checkbus.NewDraft()

		for _, name := range slices.Sorted(maps.Keys(files)) {
			if w := f.upload(draft, name, files[name], true); w.Code != http.StatusOK {
				t.Fatalf("a file: %d\n%s", w.Code, w.Body)
			}
		}

		yes := check(number)
		yes["draft"] = []string{draft}
		yes["answered"] = []string{"new-payee=payee a plumbing"}

		if w := f.post(t, "/checks", yes); w.Code != http.StatusSeeOther {
			t.Fatalf("printing: %d\n%s", w.Code, w.Body)
		}
	}

	write("1043", map[string][]byte{"Invoice 8812.pdf": pdf})

	// Printed, not yet said to be: the check is not sent, so neither is the file.
	if page := f.get(t, "/checks/checking-a/1043"); !strings.Contains(page, "Invoice 8812.pdf") ||
		!strings.Contains(page, "waiting for the check to be sent") {
		t.Errorf("the check's page before it is confirmed:\n%s", page)
	}

	if f.books.Documents() != 0 {
		t.Fatal("a file reached Reconcile before its check")
	}

	f.post(t, "/checks/checking-a/1043/printed", url.Values{})
	f.post(t, "/checks/send", url.Values{})

	// The check, then its file, as the body, with its name.
	got := f.books.Checks("acc1")["1043"].Documents
	if len(got) != 1 || got[0].Name != "Invoice 8812.pdf" || !bytes.Equal(got[0].Data, pdf) || got[0].Type != "application/pdf" {
		t.Fatalf("what Reconcile has of 1043's files: %+v", got)
	}

	page := f.get(t, "/checks/checking-a/1043")
	if !strings.Contains(page, "Invoice 8812.pdf") || !strings.Contains(page, "sent to Reconcile") || strings.Contains(page, "refused") {
		t.Errorf("the sent check's page:\n%s", page)
	}

	if list := f.get(t, "/checks"); !strings.Contains(list, "1 file, 1 sent") || strings.Contains(list, "waiting for Reconcile.") {
		t.Errorf("the Checks screen:\n%s", list)
	}

	// Sending again is safe: nothing is sent twice, and the check is as it was.
	f.post(t, "/checks/send", url.Values{})

	if n := len(f.books.Checks("acc1")["1043"].Documents); n != 1 {
		t.Errorf("1043 has %d documents after another pass", n)
	}

	// A file Reconcile refuses: the check stays sent, the other file goes,
	// and the page says which was refused, in Reconcile's words.
	write("1044", map[string][]byte{"a.pdf": pdf, "b.png": png})
	f.books.RefuseNextDocument(http.StatusUnsupportedMediaType, "", "", "That is not a kind of file Reconcile keeps, by its content. Nothing was kept.")
	f.post(t, "/checks/checking-a/1044/printed", url.Values{}) // sends it, and its files, at once

	if got := f.books.Checks("acc1")["1044"].Documents; len(got) != 1 || got[0].Name != "b.png" {
		t.Fatalf("what Reconcile has of 1044's files: %+v", got)
	}

	page = f.get(t, "/checks/checking-a/1044")
	if !strings.Contains(page, "Reconcile has it, but refused a file: a.pdf: That is not a kind of file Reconcile keeps") {
		t.Errorf("the page of a check with a refused file:\n%s", page)
	}

	// Send now tries the refused file again, as it does a refused check.
	f.post(t, "/checks/send", url.Values{})

	if got := f.books.Checks("acc1")["1044"].Documents; len(got) != 2 {
		t.Errorf("Send now didn't send the file that was refused: %+v", got)
	}

	// A waiting file never makes its check one that waits.
	if list := f.get(t, "/checks"); !strings.Contains(list, "Waiting for Reconcile (0)") {
		t.Errorf("a check with a file waiting is counted as unsent:\n%s", list)
	}
}

// The return address is chosen on the envelope step from the computer's
// list: the menu starts on the default (none when there is none), the
// preview and the job follow the choice, and one removed since the page was
// drawn is refused in a sentence.
func TestTheReturnAddressIsChosenOnTheEnvelopeStep(t *testing.T) {
	t.Parallel()

	f := setup(t)
	f.account(t)

	office, err := f.settings.SaveReturnAddress(settingsbus.ReturnAddress{Lines: []string{"Organization A", "1 Example Rd.", "Town, ST 00000"}}, true)
	if err != nil {
		t.Fatal(err)
	}

	rectory, err := f.settings.SaveReturnAddress(settingsbus.ReturnAddress{Label: "Rectory", Lines: []string{"Rectory", "2 Sample Ln."}}, false)
	if err != nil {
		t.Fatal(err)
	}

	yes := check("1043")
	yes["answered"] = []string{"new-payee=payee a plumbing"}

	if w := f.post(t, "/checks", yes); w.Code != http.StatusSeeOther {
		t.Fatalf("printing: %d\n%s", w.Code, w.Body)
	}

	f.post(t, "/checks/checking-a/1043/printed", url.Values{})

	// The menu: none first, then each by its label, on the default.
	page := f.get(t, "/checks/checking-a/1043/envelope")
	for _, want := range []string{
		`<select id="return" name="return"`,
		`<option value="">None (the envelope has it printed)</option>`,
		`<option value="` + office.ID + `" selected>Organization A</option>`,
		`<option value="` + rectory.ID + `">Rectory</option>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the envelope step lacks %q:\n%s", want, page)
		}
	}

	// The preview follows the choice.
	for _, id := range []string{"", office.ID, rectory.ID} {
		if w := f.do(req{method: "GET", path: "/envelope.png?address=Payee+A&return=" + id, session: true}); w.Code != http.StatusOK {
			t.Errorf("the preview with %q: %d %s", id, w.Code, w.Body)
		}
	}

	// Printed with none, then with the Rectory's: the jobs differ.
	envelope := func(ret string) []byte {
		t.Helper()

		before := len(f.printer.Printed())
		form := url.Values{"name": {"Payee A Plumbing"}, "address": {"100 Main St"}, "tray": {"1"}, "return": {ret}}

		w := f.post(t, "/checks/checking-a/1043/envelope", form)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("printing the envelope with %q: %d\n%s", ret, w.Code, w.Body)
		}

		if ret != "" && !strings.Contains(w.Header().Get("Location"), "return="+ret) {
			t.Errorf("the redirect doesn't carry the choice: %q", w.Header().Get("Location"))
		}

		jobs := f.printer.Printed()
		if len(jobs) != before+1 {
			t.Fatalf("the printer got %d jobs", len(jobs))
		}

		return jobs[before].Document
	}

	plain, withRectory := envelope(""), envelope(rectory.ID)
	if bytes.Equal(plain, withRectory) {
		t.Error("an envelope printed with a return address is the one printed without")
	}

	// Back on the page after printing, the choice stands, for Print it again.
	if page := f.get(t, "/checks/checking-a/1043/envelope?printer=Office&job=2&return="+rectory.ID); !strings.Contains(page, `<option value="`+rectory.ID+`" selected>`) {
		t.Errorf("the choice isn't kept after printing:\n%s", page)
	}

	// One removed since the page was drawn: said, and nothing printed.
	if err := f.settings.RemoveReturnAddress(rectory.ID); err != nil {
		t.Fatal(err)
	}

	before := len(f.printer.Printed())
	form := url.Values{"name": {"Payee A Plumbing"}, "address": {"100 Main St"}, "tray": {"1"}, "return": {rectory.ID}}

	if w := f.post(t, "/checks/checking-a/1043/envelope", form); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), "That return address was removed. Choose another.") || len(f.printer.Printed()) != before {
		t.Errorf("an envelope with a removed return address: %d\n%s", w.Code, w.Body)
	}
}

// Return addresses are added, changed, made the default and removed from
// Settings, on pages that look like the printers' and accounts', and every
// write is checked for where it came from.
func TestSettingUpReturnAddresses(t *testing.T) {
	t.Parallel()

	f := setup(t)
	f.account(t)

	if page := f.get(t, "/settings"); !strings.Contains(page, "No return addresses. Envelopes print without one") {
		t.Errorf("Settings with none:\n%s", page)
	}

	if page := f.get(t, "/settings/return-addresses/new"); !strings.Contains(page, "Add a return address") || !strings.Contains(page, `name="make_default"`) {
		t.Errorf("the form to add:\n%s", page)
	}

	// Too long for the envelope: said beside the field, and nothing kept.
	long := url.Values{"lines": {strings.Repeat("Organization ", 12)}}
	if w := f.post(t, "/settings/return-addresses", long); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), "first line of the return address is too long") || !strings.Contains(w.Body.String(), `aria-invalid="true"`) {
		t.Errorf("a line too long: %d\n%s", w.Code, w.Body)
	}

	// Added, as the default.
	w := f.post(t, "/settings/return-addresses", url.Values{"lines": {"Organization A\n1 Example Rd.\nTown, ST 00000"}, "make_default": {"1"}})
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/settings?saved=return-address") {
		t.Fatalf("adding: %d %q\n%s", w.Code, w.Header().Get("Location"), w.Body)
	}

	page := f.get(t, "/settings?saved=return-address")
	for _, want := range []string{">Saved.</p>", `href="/settings/return-addresses/organization-a">Organization A</a>`, "1 Example Rd.", "Envelopes start with this one.", "Use none by default"} {
		if !strings.Contains(page, want) {
			t.Errorf("Settings after adding lacks %q:\n%s", want, page)
		}
	}

	// A second, with a name; the default is then moved to it with one click.
	if w := f.post(t, "/settings/return-addresses", url.Values{"label": {"Rectory"}, "lines": {"Rectory\n2 Sample Ln."}}); w.Code != http.StatusSeeOther {
		t.Fatalf("adding the second: %d\n%s", w.Code, w.Body)
	}

	if w := f.post(t, "/settings/return-addresses/default", url.Values{"id": {"rectory"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("making it the default: %d", w.Code)
	}

	if page := f.get(t, "/settings?saved=default"); !strings.Contains(page, "Envelopes now start with Rectory.") {
		t.Errorf("after changing the default:\n%s", page)
	}

	// Edited: the name changes, the address in the URL does not.
	if page := f.get(t, "/settings/return-addresses/rectory"); !strings.Contains(page, "2 Sample Ln.") || !strings.Contains(page, "Remove Rectory") {
		t.Errorf("the page of one kept:\n%s", page)
	}

	if w := f.post(t, "/settings/return-addresses", url.Values{"id": {"rectory"}, "label": {"The rectory"}, "lines": {"Rectory\n2 Sample Ln."}}); w.Code != http.StatusSeeOther {
		t.Fatalf("editing: %d\n%s", w.Code, w.Body)
	}

	if page := f.get(t, "/settings/return-addresses/rectory"); !strings.Contains(page, "<h1>The rectory</h1>") {
		t.Errorf("the rename didn't keep the address:\n%s", page)
	}

	// None by default, then the default removed.
	if w := f.post(t, "/settings/return-addresses/default", url.Values{"id": {""}}); w.Code != http.StatusSeeOther {
		t.Fatalf("none by default: %d", w.Code)
	}

	if page := f.get(t, "/settings?saved=default-none"); !strings.Contains(page, "Envelopes now start with no return address.") || strings.Contains(page, "Use none by default") {
		t.Errorf("none by default:\n%s", page)
	}

	f.post(t, "/settings/return-addresses/default", url.Values{"id": {"rectory"}})

	if w := f.post(t, "/settings/return-addresses/rectory/remove", url.Values{}); w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "saved=return-address-removed-default") {
		t.Fatalf("removing the default: %d %q", w.Code, w.Header().Get("Location"))
	}

	if page := f.get(t, "/settings?saved=return-address-removed-default"); !strings.Contains(page, "Removed. Envelopes now start with no return address.") || strings.Contains(page, "The rectory") {
		t.Errorf("after removing the default:\n%s", page)
	}

	// One that isn't there.
	for _, r := range []req{
		{method: "GET", path: "/settings/return-addresses/rectory", session: true},
	} {
		if w := f.do(r); w.Code != http.StatusNotFound {
			t.Errorf("%s %s: %d", r.method, r.path, w.Code)
		}
	}

	if w := f.post(t, "/settings/return-addresses/rectory/remove", url.Values{}); w.Code != http.StatusNotFound {
		t.Errorf("removing one twice: %d", w.Code)
	}

	// A write from nowhere is refused, whatever it asks.
	if w := f.do(req{method: "POST", path: "/settings/return-addresses/default", session: true, form: url.Values{"id": {""}}}); w.Code != http.StatusForbidden && w.Code != http.StatusUnauthorized {
		t.Errorf("a write without the form token or origin: %d", w.Code)
	}
}
