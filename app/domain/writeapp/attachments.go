package writeapp

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
)

// The files picked on the form (docs/06, "Attachments"). Each is sent to this
// program by the page's script when it is chosen, one to a request, and kept
// in the form's draft; Print then carries only the draft's name. The list on
// the page is always what the program holds, so a form that comes back for a
// question or an error draws the same files.

// uploadPrefix and uploadSuffix are the shape of the route a file is sent to.
const (
	uploadPrefix = "/write/drafts/"
	uploadSuffix = "/files"
)

// IsUpload reports whether a request is a file being sent to a draft: the one
// route whose body may be larger than a form (the muxer's body limit asks).
func IsUpload(r *http.Request) bool {
	return r.Method == http.MethodPost &&
		strings.HasPrefix(r.URL.Path, uploadPrefix) &&
		strings.HasSuffix(r.URL.Path, uploadSuffix)
}

// fileView is one file of the list, as the page and its script show it.
type fileView struct {
	Position int    `json:"position"`
	Name     string `json:"name"`
	Size     string `json:"size"`
}

// filesAnswer is what the script is told after each change: the whole list,
// and the sentence saying why a file was not taken.
type filesAnswer struct {
	Files []fileView `json:"files"`
	Max   int        `json:"max"`
	Error string     `json:"error"`
}

func (a *App) filesOf(draft string) []fileView {
	have, err := a.cfg.Checks.Attachments(draft)
	if err != nil {
		return nil
	}

	out := make([]fileView, 0, len(have))
	for _, f := range have {
		out = append(out, fileView{Position: f.Position, Name: f.Name, Size: sizeText(f.Size)})
	}

	return out
}

func (a *App) answerFiles(w http.ResponseWriter, status int, draft string, err error) {
	out := filesAnswer{Files: a.filesOf(draft), Max: checkbus.MaxAttachments}

	if err != nil {
		out.Error = fileSentence(err)
	}

	replyStatus(w, status, out)
}

// Upload keeps one file, sent as the whole body of the request, in the form's
// draft. The name is sent beside it, percent-encoded, and is only ever shown:
// no path here is made from it.
func (a *App) Upload(w http.ResponseWriter, r *http.Request) {
	draft := r.PathValue("draft")

	name, err := url.PathUnescape(r.Header.Get("X-File-Name"))
	if err != nil || strings.TrimSpace(name) == "" {
		name = "file"
	}

	_, err = a.cfg.Checks.AddAttachment(r.Context(), draft, name, r.Body)

	switch {
	case err == nil:
		a.answerFiles(w, http.StatusOK, draft, nil)
	case isTheirs(err):
		a.answerFiles(w, http.StatusUnprocessableEntity, draft, err)
	default:
		a.answerFiles(w, http.StatusInternalServerError, draft, err)
	}
}

// Unattach takes one file out of the draft.
func (a *App) Unattach(w http.ResponseWriter, r *http.Request) {
	draft := r.PathValue("draft")

	n, err := strconv.Atoi(r.PathValue("position"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	if err := a.cfg.Checks.RemoveAttachment(draft, n); err != nil {
		a.answerFiles(w, http.StatusInternalServerError, draft, err)
		return
	}

	a.answerFiles(w, http.StatusOK, draft, nil)
}

// Attached is the draft's list, for a script that wants it drawn again.
func (a *App) Attached(w http.ResponseWriter, r *http.Request) {
	a.answerFiles(w, http.StatusOK, r.PathValue("draft"), nil)
}

// fileSentence is why a file was not taken, as a person reads it. What the
// rules refuse says itself; anything else is this computer's trouble, and the
// detail of it (a path, a system's words) is not for the page.
func fileSentence(err error) string {
	if inv, ok := errors.AsType[checkbus.Invalid](err); ok {
		return inv.Sentence
	}

	if errors.Is(err, checkbus.ErrNoAttachments) {
		return "This computer is not set up to keep attachments."
	}

	return "That file could not be kept. Try adding it again."
}

// sizeText is a file's size as a person reads it.
func sizeText(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", (n+1<<10-1)>>10)
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}

// withFiles is the button's ending: ", with 3 files".
func withFiles(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return ", with 1 file"
	default:
		return fmt.Sprintf(", with %d files", n)
	}
}
