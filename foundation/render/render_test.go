package render_test

import (
	"errors"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jroedel/reconcile-checks/foundation/render"
)

func sample() render.Doc {
	return render.Doc{Width: 215.9, Height: 279.4, Items: []render.Item{
		render.Text{X: 20, Baseline: 30, Size: 11, S: "Pay to Peña (Ñandú) & Co. \\ 50% — “ok”"},
		render.Line{X1: 20, Y1: 32, X2: 120, Y2: 32, Width: 0.3},
		render.Rect{X: 10, Y: 10, W: 100, H: 40, Width: 0.5, Gray: 0.4},
	}}
}

// The PDF is one a strict checker accepts, and its text reads back as written
// -- which proves the font, the WinAnsi encoding and the escapes together.
func TestThePDFIsValidAndItsTextReadsBack(t *testing.T) {
	b, err := render.PDF(sample())
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "page.pdf")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := exec.LookPath("qpdf"); err == nil {
		if out, err := exec.Command("qpdf", "--check", path).CombinedOutput(); err != nil {
			t.Errorf("qpdf --check: %v\n%s", err, out)
		}
	} else {
		t.Log("qpdf is not installed; the PDF's structure was not checked")
	}

	if _, err := exec.LookPath("pdftotext"); err == nil {
		out, err := exec.Command("pdftotext", "-enc", "UTF-8", path, "-").Output()
		if err != nil {
			t.Fatalf("pdftotext: %v", err)
		}

		if want := "Pay to Peña (Ñandú) & Co. \\ 50% — “ok”"; !strings.Contains(string(out), want) {
			t.Errorf("pdftotext read %q, want %q", out, want)
		}
	} else {
		t.Log("pdftotext is not installed; the PDF's text was not read back")
	}
}

func TestTheSameDocMakesTheSameBytes(t *testing.T) {
	a, err := render.PDF(sample())
	if err != nil {
		t.Fatal(err)
	}

	b, err := render.PDF(sample())
	if err != nil {
		t.Fatal(err)
	}

	if string(a) != string(b) {
		t.Error("two PDFs of one page differ")
	}
}

func TestACharacterOutsideWinAnsiIsRefused(t *testing.T) {
	d := render.Doc{Width: 100, Height: 100, Items: []render.Item{render.Text{X: 1, Baseline: 10, Size: 10, S: "Łódź"}}}

	_, err := render.PDF(d)
	if ce, ok := errors.AsType[render.ErrCharacter](err); !ok || ce.Char != 'Ł' {
		t.Errorf("err = %v, want ErrCharacter for Ł", err)
	}

	if err := render.Printable(render.GoRegular, "Łódź"); err == nil {
		t.Error("Printable accepted Ł")
	}

	if err := render.Printable(render.GoRegular, "José Núñez"); err != nil {
		t.Errorf("Printable refused a Spanish name: %v", err)
	}
}

func TestWidthGrowsWithTheTextAndTheSize(t *testing.T) {
	w1, err := render.Width(render.GoRegular, "Payee", 10)
	if err != nil {
		t.Fatal(err)
	}

	w2, _ := render.Width(render.GoRegular, "Payee A", 10)
	w3, _ := render.Width(render.GoRegular, "Payee", 20)

	if !(w1 > 0 && w2 > w1) {
		t.Errorf("widths %g, %g: a longer string should be wider", w1, w2)
	}

	if d := w3 - 2*w1; d > 1e-9 || d < -1e-9 {
		t.Errorf("at twice the size, %g mm; want twice %g", w3, w1)
	}
}

// The PNG puts ink where the Doc says, and nowhere it doesn't: a line drawn at
// 32 mm is dark in its row, and the page's corner stays white.
func TestThePNGDrawsWhereTheDocSays(t *testing.T) {
	d := sample()

	img, err := render.PNG(d, 200, d.Whole())
	if err != nil {
		t.Fatal(err)
	}

	px := func(mm float64) int { return int(mm / 25.4 * 200) }

	if c := color.GrayModel.Convert(img.At(px(70), px(32))).(color.Gray); c.Y > 64 {
		t.Errorf("the line at 32 mm is not drawn: gray %d", c.Y)
	}

	if c := color.GrayModel.Convert(img.At(2, 2)).(color.Gray); c.Y != 255 {
		t.Errorf("the corner is not white: %d", c.Y)
	}

	area := render.Area{X: 10, Y: 10, W: 100, H: 40}
	part, err := render.PNG(d, 200, area)
	if err != nil {
		t.Fatal(err)
	}

	if got, want := part.Bounds().Dx(), px(100); got < want-1 || got > want+1 {
		t.Errorf("an area 100 mm wide is %d px at 200 dpi, want %d", got, want)
	}
}

func TestShiftMovesEverything(t *testing.T) {
	d := sample().Shift(1.5, -2)

	if tx := d.Items[0].(render.Text); tx.X != 21.5 || tx.Baseline != 28 {
		t.Errorf("text at %g, %g", tx.X, tx.Baseline)
	}

	if l := d.Items[1].(render.Line); l.X1 != 21.5 || l.Y2 != 30 {
		t.Errorf("line at %+v", l)
	}

	if orig := sample().Items[0].(render.Text); orig.X != 20 {
		t.Error("Shift changed the original")
	}
}

// The envelope's font covers every character the check's does, so a payee
// who can be printed on a check can be printed on the envelope that mails it.
func TestTheEnvelopesFontCoversTheChecks(t *testing.T) {
	for c := rune(0x20); c <= 0x17f; c++ {
		s := string(c)
		if render.Printable(render.GoRegular, s) != nil {
			continue
		}

		if err := render.Printable(render.Pagella, s); err != nil {
			t.Errorf("%q is printable on a check but not on an envelope", c)
		}
	}

	for _, s := range []string{"€", "“ok”", "—"} {
		if render.Printable(render.GoRegular, s) == nil && render.Printable(render.Pagella, s) != nil {
			t.Errorf("%q is printable on a check but not on an envelope", s)
		}
	}
}

// A font goes into a PDF only when the page uses it, under its own name, and
// text in the envelope's font reads back.
func TestAPDFEmbedsTheFontsItUses(t *testing.T) {
	envelope := render.Doc{Width: 241.3, Height: 104.775, Items: []render.Item{
		render.Text{X: 102, Baseline: 58, Size: 12, S: "Payee Peña (Ñandú) & Co.", Font: render.Pagella},
	}}

	cases := []struct {
		name      string
		doc       render.Doc
		has, hasn []string
	}{
		{"a check's", sample(), []string{"/F1 5 0 R", "/BaseFont /GoRegular"}, []string{"/F2", "Pagella"}},
		{"an envelope's", envelope, []string{"/F2 5 0 R", "/BaseFont /ReconcileChecksPagella-Regular"}, []string{"/F1", "GoRegular"}},
		{"both", render.Doc{Width: 100, Height: 100, Items: append(sample().Items, envelope.Items...)},
			[]string{"/F1 5 0 R /F2 8 0 R", "/GoRegular", "/ReconcileChecksPagella-Regular"}, nil},
	}

	for _, c := range cases {
		b, err := render.PDF(c.doc)
		if err != nil {
			t.Fatal(err)
		}

		for _, s := range c.has {
			if !strings.Contains(string(b), s) {
				t.Errorf("%s PDF has no %q", c.name, s)
			}
		}

		for _, s := range c.hasn {
			if strings.Contains(string(b), s) {
				t.Errorf("%s PDF has %q, a font it doesn't use", c.name, s)
			}
		}
	}

	b, err := render.PDF(envelope)
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "envelope.pdf")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := exec.LookPath("qpdf"); err == nil {
		if out, err := exec.Command("qpdf", "--check", path).CombinedOutput(); err != nil {
			t.Errorf("qpdf --check: %v\n%s", err, out)
		}
	}

	if _, err := exec.LookPath("pdftotext"); err == nil {
		out, err := exec.Command("pdftotext", "-enc", "UTF-8", path, "-").Output()
		if err != nil {
			t.Fatalf("pdftotext: %v", err)
		}

		if want := "Payee Peña (Ñandú) & Co."; !strings.Contains(string(out), want) {
			t.Errorf("pdftotext read %q, want %q", out, want)
		}
	}
}

// A turned page is the other way round on the paper, and its drawing is
// turned onto it whole; a PNG is never turned.
func TestATurnedPage(t *testing.T) {
	d := render.Doc{Width: 241.3, Height: 104.775, Turn: 1, Items: []render.Item{
		render.Text{X: 102, Baseline: 58, Size: 12, S: "Payee A", Font: render.Pagella},
	}}

	b, err := render.PDF(d)
	if err != nil {
		t.Fatal(err)
	}

	// 104.775 mm is 297 points; 241.3 mm is 684.
	if !strings.Contains(string(b), "/MediaBox [0 0 297 684]") {
		t.Errorf("a turned #10 isn't tall: %s", b[:300])
	}

	content, err := render.Content(d)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasPrefix(content, "q 0 1 -1 0 297 0 cm\n") || !strings.HasSuffix(content, "Q\n") {
		t.Errorf("the drawing isn't turned a quarter anticlockwise onto the paper:\n%s", content)
	}

	if shifted := d.Shift(1, 1); shifted.Turn != 1 {
		t.Error("shifting a page forgot its turn")
	}

	img, err := render.PNG(d, 50, d.Whole())
	if err != nil {
		t.Fatal(err)
	}

	if b := img.Bounds(); b.Dx() <= b.Dy() {
		t.Errorf("the PNG of a wide page is %v: turned", b)
	}

	d.Turn = 4
	if _, err := render.PDF(d); err == nil {
		t.Error("a page turned four quarters was drawn")
	}
}
