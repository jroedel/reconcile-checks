package settingsapp

import (
	"errors"
	"net/http"
	"strings"

	"github.com/jroedel/reconcile-checks/business/domain/layout/layoutbus"
	"github.com/jroedel/reconcile-checks/business/domain/settings/settingsbus"
)

// The return addresses an envelope may carry (docs/03, "Settings"; docs/06,
// "The envelope"): a list for the computer, with one the envelopes start with
// or none. Making one the default is a button on its row, not a form to
// save, so what is the default is read off the list.

type returnAddressView struct {
	New         bool
	Address     settingsbus.ReturnAddress
	Lines       string // the box's text, one line a line
	Default     bool   // the one envelopes start with
	MakeDefault bool   // the tick on a new one
	Error       string
	Field       string
}

// NewReturnAddress is the form for a return address to add.
func (a *App) NewReturnAddress(w http.ResponseWriter, r *http.Request) {
	a.returnAddress(w, r, http.StatusOK, true, settingsbus.ReturnAddress{}, false, nil)
}

// ReturnAddress is the form for one kept.
func (a *App) ReturnAddress(w http.ResponseWriter, r *http.Request) {
	addr, err := a.cfg.Settings.ReturnAddress(r.PathValue("id"))
	if err != nil {
		a.notFound(w, r)
		return
	}

	a.returnAddress(w, r, http.StatusOK, false, addr, false, nil)
}

// SaveReturnAddress adds a return address, or changes the one named by the
// form's id.
func (a *App) SaveReturnAddress(w http.ResponseWriter, r *http.Request) {
	addr := settingsbus.ReturnAddress{
		ID:    r.PostFormValue("id"),
		Label: r.PostFormValue("label"),
		Lines: layoutbus.Lines(r.PostFormValue("lines")),
	}

	makeDefault := r.PostFormValue("make_default") == "1"

	if _, err := a.cfg.Settings.SaveReturnAddress(addr, makeDefault); err != nil {
		if errors.Is(err, settingsbus.ErrNoReturnAddress) {
			a.notFound(w, r)
			return
		}

		status := http.StatusInternalServerError
		if _, ok := errors.AsType[settingsbus.Invalid](err); ok {
			status = http.StatusUnprocessableEntity
		}

		a.returnAddress(w, r, status, addr.ID == "", addr, makeDefault, err)

		return
	}

	http.Redirect(w, r, "/settings?saved=return-address#return-addresses", http.StatusSeeOther)
}

// RemoveReturnAddress removes one. Removing the default leaves none, and the
// page says so.
func (a *App) RemoveReturnAddress(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	s, err := a.cfg.Settings.Settings()
	if err != nil {
		a.fail(w, r, err)
		return
	}

	wasDefault := s.DefaultReturnAddress == id

	if err := a.cfg.Settings.RemoveReturnAddress(id); err != nil {
		if errors.Is(err, settingsbus.ErrNoReturnAddress) {
			a.notFound(w, r)
			return
		}

		a.fail(w, r, err)

		return
	}

	saved := "return-address-removed"
	if wasDefault {
		saved = "return-address-removed-default"
	}

	http.Redirect(w, r, "/settings?saved="+saved+"#return-addresses", http.StatusSeeOther)
}

// DefaultReturnAddress makes the one envelopes start with: the form's id, or
// none when it is empty.
func (a *App) DefaultReturnAddress(w http.ResponseWriter, r *http.Request) {
	id := r.PostFormValue("id")

	if err := a.cfg.Settings.SetDefaultReturnAddress(id); err != nil {
		if errors.Is(err, settingsbus.ErrNoReturnAddress) {
			a.notFound(w, r)
			return
		}

		a.fail(w, r, err)

		return
	}

	saved := "default"
	if id == "" {
		saved = "default-none"
	}

	http.Redirect(w, r, "/settings?saved="+saved+"#return-addresses", http.StatusSeeOther)
}

func (a *App) returnAddress(w http.ResponseWriter, r *http.Request, status int, isNew bool, addr settingsbus.ReturnAddress, makeDefault bool, failed error) {
	v := returnAddressView{
		New: isNew, Address: addr, Lines: strings.Join(addr.Lines, "\n"), MakeDefault: makeDefault, Error: sentence(failed),
	}

	if inv, ok := errors.AsType[settingsbus.Invalid](failed); ok {
		v.Field = inv.Field
	}

	if s, err := a.cfg.Settings.Settings(); err == nil {
		v.Default = !isNew && addr.ID != "" && s.DefaultReturnAddress == addr.ID
	}

	a.cfg.Render.Render(w, r, status, "returnaddr", v)
}
