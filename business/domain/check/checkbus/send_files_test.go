package checkbus_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jroedel/reconcile-checks/business/domain/check/checkbus"
)

// A check with three invented files, written and confirmed.
func (e *env) writeWithFiles(t *testing.T, number int) {
	t.Helper()

	draft := checkbus.NewDraft()
	e.mustAttach(t, draft, "invoice.pdf", pdfFile(number))
	e.mustAttach(t, draft, "quote.png", pngFile(t, number))
	e.mustAttach(t, draft, "photo.jpg", jpegFile(t, number))

	nc := form(number)
	nc.Draft = draft
	e.write(t, nc, true)
}

func (e *env) sentFiles(t *testing.T, number int) []bool {
	t.Helper()

	files, err := e.bus.CheckAttachments(t.Context(), "checking-a", number)
	if err != nil {
		t.Fatal(err)
	}

	var out []bool
	for _, f := range files {
		out = append(out, !f.SentAt.IsZero())
	}

	return out
}

func TestTheFilesGoAfterTheCheckInOrderAndOnce(t *testing.T) {
	t.Parallel()

	s := newSender()
	e := setupWith(t, nil, s)
	e.writeWithFiles(t, 1043)

	if sent := e.bus.SendOne(t.Context(), "checking-a", 1043); sent.Err != nil || sent.Code() != checkbus.SentOutstanding {
		t.Fatalf("got %+v", sent)
	}

	if want := []string{"send 1043", "file 1043/1", "file 1043/2", "file 1043/3"}; !slices.Equal(s.calls, want) {
		t.Fatalf("calls = %v; want %v", s.calls, want)
	}

	if got := e.sentFiles(t, 1043); !slices.Equal(got, []bool{true, true, true}) {
		t.Errorf("sent = %v", got)
	}

	// What went is what was kept: the file's own bytes.
	kept, _ := e.bus.CheckAttachments(t.Context(), "checking-a", 1043)
	want, _ := e.files.ReadAttachment("checking-a", 1043, kept[0])

	if string(s.fileData["1043/1"]) != string(want) || !strings.HasPrefix(string(want), "%PDF-") {
		t.Error("the first file sent isn't the first file picked")
	}

	// Nothing is sent twice, however often the queue runs.
	s.calls = nil

	if n, err := e.bus.SendDue(t.Context(), true); n != 0 || err != nil || len(s.calls) != 0 {
		t.Errorf("a second pass: %d, %v, %v", n, err, s.calls)
	}
}

func TestACheckWhoseFilesAreWaitingIsNotWaitingToBeSent(t *testing.T) {
	t.Parallel()

	s := newSender()
	s.notTaken = true
	e := setupWith(t, nil, s)
	e.writeWithFiles(t, 1043)

	// The check goes, and is reported as sent: Reconcile has it.
	if sent := e.bus.SendOne(t.Context(), "checking-a", 1043); sent.Err != nil || sent.Code() != checkbus.SentOutstanding {
		t.Fatalf("got %+v", sent)
	}

	// What the Checks screen counts as waiting is not made longer by files
	// Reconcile can't take yet.
	if q, _ := e.bus.Unsent(t.Context()); len(q) != 0 {
		t.Errorf("%d checks waiting; want none", len(q))
	}

	c := e.get(t, 1043)
	if c.Send.Refusal != "" || c.Send.Attempts != 0 || !c.Send.NextTry.IsZero() {
		t.Errorf("not taking files was kept as a refusal or a try: %+v", c.Send)
	}

	if got := e.sentFiles(t, 1043); !slices.Equal(got, []bool{false, false, false}) {
		t.Errorf("sent = %v; want none", got)
	}

	// Told once, remembered: the disk and Reconcile are not asked every minute.
	s.calls = nil

	for range 3 {
		*e.now = e.now.Add(time.Minute)

		if n, err := e.bus.SendDue(t.Context(), true); n != 0 || err != nil {
			t.Fatalf("a pass: %d, %v", n, err)
		}
	}

	if len(s.calls) != 0 {
		t.Errorf("Reconcile was asked again: %v", s.calls)
	}
}

func TestAFileReconcileRefusesWaitsForThePersonAndTheOthersGo(t *testing.T) {
	t.Parallel()

	s := newSender()
	s.file["1043/2"] = []error{checkbus.Refused{Sentence: "That file is larger than 20 MB."}}
	e := setupWith(t, nil, s)
	e.writeWithFiles(t, 1043)

	if sent := e.bus.SendOne(t.Context(), "checking-a", 1043); sent.Err != nil {
		t.Fatalf("a refused file made the check's send fail: %+v", sent)
	}

	if got := e.sentFiles(t, 1043); !slices.Equal(got, []bool{true, false, true}) {
		t.Fatalf("sent = %v; want the first and third", got)
	}

	c := e.get(t, 1043)
	if c.Send.SentAt.IsZero() || !strings.Contains(c.Send.Refusal, "quote.png: That file is larger than 20 MB.") || !c.Send.NextTry.IsZero() {
		t.Fatalf("the check = %+v; want it sent, with the refusal naming the file, and no try due", c.Send)
	}

	// Left to the person: not tried again by the minute's pass …
	s.calls = nil

	*e.now = e.now.Add(time.Hour)

	if _, err := e.bus.SendDue(t.Context(), false); err != nil || len(s.calls) != 0 {
		t.Errorf("a refused file was tried again by itself: %v, %v", err, s.calls)
	}

	// … but by Send now, and then it goes, and the refusal is forgotten.
	if _, err := e.bus.SendDue(t.Context(), true); err != nil {
		t.Fatal(err)
	}

	if want := []string{"file 1043/2"}; !slices.Equal(s.calls, want) {
		t.Errorf("calls = %v; want only the one refused", s.calls)
	}

	if c := e.get(t, 1043); c.Send.Refusal != "" || c.Send.Attempts != 0 {
		t.Errorf("the refusal outlived the file going: %+v", c.Send)
	}

	if got := e.sentFiles(t, 1043); !slices.Equal(got, []bool{true, true, true}) {
		t.Errorf("sent = %v", got)
	}
}

func TestReconcileGoingAwayInTheMiddleOfTheFilesResumesWhereItStopped(t *testing.T) {
	t.Parallel()

	s := newSender()
	s.file["1043/2"] = []error{errors.New("Reconcile can't be reached just now")}
	e := setupWith(t, nil, s)
	e.writeWithFiles(t, 1043)

	if sent := e.bus.SendOne(t.Context(), "checking-a", 1043); sent.Err != nil {
		t.Fatalf("got %+v", sent)
	}

	if got := e.sentFiles(t, 1043); !slices.Equal(got, []bool{true, false, false}) {
		t.Fatalf("sent = %v; want only the first", got)
	}

	c := e.get(t, 1043)
	if c.Send.Attempts != 1 || !c.Send.NextTry.Equal(e.now.Add(time.Minute)) || c.Send.Refusal != "" {
		t.Fatalf("the wait = %+v; want one try and a minute", c.Send)
	}

	// Not due: left alone.
	s.calls = nil

	if _, err := e.bus.SendDue(t.Context(), false); err != nil || len(s.calls) != 0 {
		t.Errorf("before it was due: %v, %v", err, s.calls)
	}

	// Due: the second and third, and not the first again.
	*e.now = e.now.Add(time.Minute)

	if _, err := e.bus.SendDue(t.Context(), false); err != nil {
		t.Fatal(err)
	}

	if want := []string{"file 1043/2", "file 1043/3"}; !slices.Equal(s.calls, want) {
		t.Errorf("calls = %v; want %v", s.calls, want)
	}

	if c := e.get(t, 1043); c.Send.Attempts != 0 || !c.Send.NextTry.IsZero() {
		t.Errorf("the tries were not forgotten: %+v", c.Send)
	}

	if got := e.sentFiles(t, 1043); !slices.Equal(got, []bool{true, true, true}) {
		t.Errorf("sent = %v", got)
	}
}

func TestNoFilesAreSentForACheckReconcileHasNot(t *testing.T) {
	t.Parallel()

	s := newSender()
	s.send[1043] = errors.New("Reconcile can't be reached just now")
	e := setupWith(t, nil, s)
	e.writeWithFiles(t, 1043)

	e.bus.SendOne(t.Context(), "checking-a", 1043)

	if want := []string{"send 1043"}; !slices.Equal(s.calls, want) {
		t.Errorf("calls = %v; want only the check", s.calls)
	}
}

func TestAVoidCheckSendsNoFiles(t *testing.T) {
	t.Parallel()

	s := newSender()
	e := setupWith(t, nil, s)

	// Voided before it was sent: a jam.
	draft := checkbus.NewDraft()
	e.mustAttach(t, draft, "invoice.pdf", pdfFile(1))

	nc := form(1043)
	nc.Draft = draft
	e.write(t, nc, false)

	if err := e.bus.Void(t.Context(), "checking-a", 1043, "jam"); err != nil {
		t.Fatal(err)
	}

	if _, err := e.bus.SendDue(t.Context(), true); err != nil {
		t.Fatal(err)
	}

	if want := []string{"send 1043", "void 1043"}; !slices.Equal(s.calls, want) {
		t.Errorf("calls = %v; want the check and its void, and no file", s.calls)
	}

	if got := e.sentFiles(t, 1043); !slices.Equal(got, []bool{false}) {
		t.Errorf("sent = %v", got)
	}
}

func TestAFileForACheckReconcileHasLostSendsTheCheckAgainFirst(t *testing.T) {
	t.Parallel()

	s := newSender()
	s.file["1043/1"] = []error{checkbus.ErrNoCheck}
	e := setupWith(t, nil, s)
	e.writeWithFiles(t, 1043)

	e.bus.SendOne(t.Context(), "checking-a", 1043)

	if c := e.get(t, 1043); !c.Send.SentAt.IsZero() {
		t.Fatalf("the check is still marked sent after Reconcile said it has none: %+v", c.Send)
	}

	s.calls = nil

	if n, err := e.bus.SendDue(t.Context(), true); n != 1 || err != nil {
		t.Fatalf("the queue: %d, %v", n, err)
	}

	if want := []string{"send 1043", "file 1043/1", "file 1043/2", "file 1043/3"}; !slices.Equal(s.calls, want) {
		t.Errorf("calls = %v; want the check, then every file", s.calls)
	}
}

func TestACheckWithNoFilesIsSentAsItAlwaysWas(t *testing.T) {
	t.Parallel()

	s := newSender()
	e := setupWith(t, nil, s)
	e.write(t, form(1043), true)

	e.bus.SendOne(t.Context(), "checking-a", 1043)

	if want := []string{"send 1043"}; !slices.Equal(s.calls, want) {
		t.Errorf("calls = %v; want %v", s.calls, want)
	}
}
