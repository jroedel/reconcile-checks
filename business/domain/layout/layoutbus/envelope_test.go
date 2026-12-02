package layoutbus_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jroedel/reconcile-checks/business/domain/layout/layoutbus"
	"github.com/jroedel/reconcile-checks/foundation/render"
)

// An invented address and return address. Never a real payee or address
// (CLAUDE.md, "This repository is public").
var (
	to   = []string{"Payee A Plumbing", "Attn: Accounts", "100 Main St, Suite 4", "Town, ST 00000-0000"}
	from = []string{"Organization A", "1 Example Rd.", "Town, ST 00000"}
)

func envelope(t *testing.T) layoutbus.Envelope {
	t.Helper()

	e, err := layoutbus.LoadEnvelope("number-10")
	if err != nil {
		t.Fatal(err)
	}

	return e
}

// texts is the text drawn on d.
func texts(d render.Doc) []render.Text {
	var out []render.Text
	for _, it := range d.Items {
		if t, ok := it.(render.Text); ok {
			out = append(out, t)
		}
	}

	return out
}

func TestTheEnvelopeIsNeverAStock(t *testing.T) {
	if got := layoutbus.Envelopes(); !slices.Equal(got, []string{"number-10"}) {
		t.Errorf("envelopes %q", got)
	}

	for _, n := range layoutbus.Names() {
		if strings.Contains(n, "envelope") || n == "number-10" {
			t.Errorf("%q is offered as a check's stock", n)
		}
	}

	if _, err := layoutbus.Load("number-10"); err == nil {
		t.Error("the envelope loaded as a stock")
	}
}

// The #10, as tried on a real envelope (docs/04, "The envelope").
func TestTheAddressIsWhereTheEnvelopeWasTried(t *testing.T) {
	e := envelope(t)

	if e.Page.Width != 241.3 || e.Page.Height != 104.775 || e.Page.Media != "na_number-10_4.125x9.5in" {
		t.Errorf("the #10 is %g by %g, %s", e.Page.Width, e.Page.Height, e.Page.Media)
	}

	d, err := e.Paper(to, nil)
	if err != nil {
		t.Fatal(err)
	}

	got := texts(d)
	if len(got) != len(to) {
		t.Fatalf("%d lines drawn for %d; a return address not asked for was printed?", len(got), len(to))
	}

	for i, line := range got {
		if line.X != 102 || line.Baseline != 58+6*float64(i) || line.Size != 12 || line.Font != render.Pagella || line.S != to[i] {
			t.Errorf("line %d is %+v", i+1, line)
		}
	}

	if d.Turn != 0 {
		t.Error("the envelope turned itself; that is the printer's feed, the caller's")
	}
}

func TestTheReturnAddressIsInSmallCapitals(t *testing.T) {
	d, err := envelope(t).Paper(to, from)
	if err != nil {
		t.Fatal(err)
	}

	var first []render.Text
	for _, line := range texts(d) {
		if line.Baseline == 15 {
			first = append(first, line)
		}
	}

	// "Organization A": O full, RGANIZATION small, " A" full. The space
	// isn't a small letter, so it joins the capital after it.
	want := []struct {
		s    string
		size float64
	}{{"O", 10}, {"RGANIZATION", 8}, {" A", 10}}

	if len(first) != len(want) {
		t.Fatalf("the first line is drawn as %+v", first)
	}

	for i, w := range want {
		if first[i].S != w.s || first[i].Size != w.size {
			t.Errorf("run %d is %q at %g; want %q at %g", i, first[i].S, first[i].Size, w.s, w.size)
		}

		if i > 0 && first[i].X <= first[i-1].X {
			t.Errorf("run %d starts at %g, not after %g", i, first[i].X, first[i-1].X)
		}
	}
}

func TestAnAddressThatDoesntFitIsRefusedWithWhy(t *testing.T) {
	e := envelope(t)

	_, err := e.Paper(append(slices.Clone(to), "Line 5", "Line 6"), nil)
	if tm, ok := errors.AsType[layoutbus.TooManyLines](err); !ok || tm.Most != 5 || tm.Field != "address" {
		t.Errorf("six lines: %v", err)
	}

	long := []string{"Payee A", strings.Repeat("Long Street Name ", 8)}
	_, err = e.Paper(long, nil)
	tl, ok := errors.AsType[layoutbus.TooLong](err)
	if !ok || tl.Field != "second line of the address" || tl.Fits < 30 || tl.Fits > 80 {
		t.Errorf("a long line: %v", err)
	}
	if ok && !strings.HasPrefix(tl.Error(), "The second line of the address is too long to print: about ") {
		t.Errorf("says %q", tl.Error())
	}

	_, err = e.Paper([]string{"Payee A", "Łódź"}, nil)
	if bc, ok := errors.AsType[layoutbus.BadCharacter](err); !ok || bc.Char != 'Ł' || bc.Field != "second line of the address" {
		t.Errorf("a character the font lacks: %v", err)
	}

	_, err = e.Paper(to, []string{strings.Repeat("Organization ", 12)})
	if tl, ok := errors.AsType[layoutbus.TooLong](err); !ok || tl.Field != "first line of the return address" {
		t.Errorf("a long return address: %v", err)
	}
}

// A line a little too long for the size shrinks the whole block, so the
// lines stay one size.
func TestALongLineShrinksTheWholeBlock(t *testing.T) {
	e := envelope(t)

	var line string
	for n := 1; ; n++ {
		line = strings.Repeat("W", n)
		w12, _ := render.Width(render.Pagella, line, 12)
		if w12 > e.Address.Width {
			break
		}
	}

	d, err := e.Paper([]string{"Payee A", line}, nil)
	if err != nil {
		t.Fatalf("%d Ws: %v", len(line), err)
	}

	for _, l := range texts(d) {
		if l.Size >= 12 || l.Size < e.Address.MinSize || l.Size != texts(d)[0].Size {
			t.Errorf("%q at %g pt", l.S, l.Size)
		}
	}
}

func TestAnAddressIsLinesAsTyped(t *testing.T) {
	got := layoutbus.Lines("  Payee A \r\n\n100 Main St\n  \nTown, ST 00000\n")
	if want := []string{"Payee A", "100 Main St", "Town, ST 00000"}; !slices.Equal(got, want) {
		t.Errorf("lines %q; want %q", got, want)
	}

	if got := layoutbus.Lines(" \n "); got != nil {
		t.Errorf("a blank box is %q", got)
	}
}

// The preview is the paper with the envelope's edge: what will be printed,
// and nothing printed beforehand.
func TestThePreviewIsThePaperAndTheEdge(t *testing.T) {
	e := envelope(t)

	paper, err := e.Paper(to, nil)
	if err != nil {
		t.Fatal(err)
	}

	preview, err := e.Preview(to, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(preview.Items) != len(paper.Items)+1 {
		t.Fatalf("the preview has %d items; the paper %d", len(preview.Items), len(paper.Items))
	}

	if r, ok := preview.Items[0].(render.Rect); !ok || r.W != e.Page.Width || r.H != e.Page.Height {
		t.Errorf("the preview's edge is %+v", preview.Items[0])
	}
}

// --- golden files ---------------------------------------------------------------------

func TestGoldenEnvelopePaper(t *testing.T) {
	paper, err := envelope(t).Paper(to, from)
	if err != nil {
		t.Fatal(err)
	}

	content, err := render.Content(paper)
	if err != nil {
		t.Fatal(err)
	}

	golden(t, "envelope.paper.golden.txt", []byte(content))
}

func TestGoldenEnvelopePreview(t *testing.T) {
	d, err := envelope(t).Preview(to, from)
	if err != nil {
		t.Fatal(err)
	}

	img, err := render.PNG(d, 100, d.Whole())
	if err != nil {
		t.Fatal(err)
	}

	goldenImage(t, "envelope.preview.golden.png", "the envelope's preview", img)
}
