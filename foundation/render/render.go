// Package render draws a page of placed text and lines, in millimetres, two
// ways: as a PDF for a printer, and as a PNG for a screen or an image
// (docs/02-architecture.md, "Rendering: in Go, not Typst").
//
// Both drawings come from the same Doc and measure text with the same font
// file, so text that fits in one fits in the other. That is the property the
// live preview rests on: what a person sees before pressing Print is what the
// paper gets.
//
// What it can draw is deliberately small, because a check needs no more: text
// on a baseline, in one of two fonts at any size, in black or a grey;
// straight lines; outlined rectangles. Lines and rectangles are axis-aligned.
// Text is never kerned, in either drawing: a PDF shows a string's glyphs at
// their advances, and the PNG does the same rather than letting the font
// kern, or the two would place the end of a long payee differently.
//
// It knows nothing about checks or envelopes.
package render

import (
	_ "embed"
	"errors"
	"fmt"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// MM is millimetres; Pt is points (1/72 inch), the unit of a font size.
const (
	mmPerInch = 25.4
	ptPerInch = 72.0
)

// Doc is one page.
type Doc struct {
	Width, Height float64 // mm
	Items         []Item

	// Turn is how many quarter turns, anticlockwise, the drawing is given on
	// the paper: 0 for a page fed as it is drawn. An envelope is drawn as it
	// is read, wide, and fed short edge first, so its paper is tall and the
	// drawing is turned onto it (docs/05-printing.md, "The envelope job").
	// Only the PDF turns; a PNG is always the drawing as it is read.
	Turn int
}

// Item is something drawn on a page: a Text, a Line or a Rect.
type Item interface{ shift(dx, dy float64) Item }

// Text is a string on a baseline, starting at X.
type Text struct {
	X, Baseline float64 // mm from the page's top-left corner
	Size        float64 // points
	S           string
	Gray        float64 // 0 is black, 1 is white
	Font        Font    // the zero value is the check's
}

// Line is a straight line, horizontal or vertical.
type Line struct {
	X1, Y1, X2, Y2 float64 // mm
	Width          float64 // mm
	Gray           float64
}

// Rect is an outlined rectangle.
type Rect struct {
	X, Y, W, H float64 // mm
	Width      float64 // mm, of the outline
	Gray       float64
}

func (t Text) shift(dx, dy float64) Item { t.X += dx; t.Baseline += dy; return t }
func (l Line) shift(dx, dy float64) Item {
	l.X1 += dx
	l.X2 += dx
	l.Y1 += dy
	l.Y2 += dy
	return l
}
func (r Rect) shift(dx, dy float64) Item { r.X += dx; r.Y += dy; return r }

// Shift moves everything on the page by dx, dy millimetres: a printer's
// calibration offset, applied to the paper and never to the layout.
func (d Doc) Shift(dx, dy float64) Doc {
	out := Doc{Width: d.Width, Height: d.Height, Items: make([]Item, len(d.Items)), Turn: d.Turn}
	for i, it := range d.Items {
		out.Items[i] = it.shift(dx, dy)
	}

	return out
}

// --- the fonts ------------------------------------------------------------------

// Font is one of the two faces the program carries.
type Font int

const (
	// GoRegular is the check's font, from golang.org/x/image/font/gofont,
	// under the same BSD licence as Go. A proportional font rather than Go
	// Mono, because a check's date box is narrow (docs/04-stock-and-layout.md)
	// and a long month would not fit in a monospaced one.
	GoRegular Font = iota

	// Pagella is the envelope's font: TeX Gyre Pagella, Palatino-like, so an
	// address and a printed return address sit beside the one already on
	// the envelope without looking borrowed. Converted to TrueType outlines
	// and renamed, because Go's font reader can't draw some of the original's
	// curves (fonts/README.md).
	Pagella
)

//go:embed fonts/reconcile-checks-pagella.ttf
var pagellaTTF []byte

// face is one font file, parsed and measured once.
type face struct {
	file    []byte
	pdfName string // its PostScript name, the PDF's BaseFont

	once sync.Once
	font *sfnt.Font
	adv  map[rune]int // the advance of each character it can draw, in font units
	upem int
	err  error
}

var faces = [...]*face{
	GoRegular: {file: goregular.TTF, pdfName: "GoRegular"},
	Pagella:   {file: pagellaTTF, pdfName: "ReconcileChecksPagella-Regular"},
}

// face is f's file, parsed and measured.
func (f Font) face() (*face, error) {
	if f < 0 || int(f) >= len(faces) {
		return nil, fmt.Errorf("render: there is no font %d", f)
	}

	fc := faces[f]
	fc.once.Do(fc.load)

	return fc, fc.err
}

// load parses the file and measures every character of WinAnsi it has: the
// characters a PDF's simple font can show, and so the only ones either
// drawing draws.
func (fc *face) load() {
	fc.font, fc.err = sfnt.Parse(fc.file)
	if fc.err != nil {
		return
	}

	fc.upem = int(fc.font.UnitsPerEm())
	ppem := fixed.Int26_6(fc.upem << 6) // one pixel per font unit
	var b sfnt.Buffer

	fc.adv = make(map[rune]int, 224)
	for _, r := range winAnsiRunes() {
		gi, err := fc.font.GlyphIndex(&b, r)
		if err != nil || gi == 0 {
			continue // not in the font
		}

		a, err := fc.font.GlyphAdvance(&b, gi, ppem, font.HintingNone)
		if err != nil {
			fc.err = fmt.Errorf("render: measuring %q in %s: %w", r, fc.pdfName, err)
			return
		}

		fc.adv[r] = int(a >> 6)
	}
}

// ErrCharacter is a character this font, or a PDF's WinAnsi encoding, can't
// show.
type ErrCharacter struct{ Char rune }

func (e ErrCharacter) Error() string {
	return fmt.Sprintf("the character %q can't be printed", e.Char)
}

// Printable reports the first character of s that f can't draw, if any.
func Printable(f Font, s string) error {
	fc, err := f.face()
	if err != nil {
		return err
	}

	for _, r := range s {
		if _, ok := fc.adv[r]; !ok {
			return ErrCharacter{Char: r}
		}
	}

	return nil
}

// Width is how wide s is in f at size points, in millimetres, as both
// drawings place it.
func Width(f Font, s string, size float64) (float64, error) {
	fc, err := f.face()
	if err != nil {
		return 0, err
	}

	units := 0
	for _, r := range s {
		w, ok := fc.adv[r]
		if !ok {
			return 0, ErrCharacter{Char: r}
		}
		units += w
	}

	return float64(units) / float64(fc.upem) * size / ptPerInch * mmPerInch, nil
}

// errEmpty is returned for a page with no size.
var errEmpty = errors.New("render: the page has no size")
