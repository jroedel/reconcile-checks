package layoutbus

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"

	"github.com/jroedel/reconcile-checks/foundation/ipp"
	"github.com/jroedel/reconcile-checks/foundation/render"
	"github.com/jroedel/reconcile-checks/layouts"
)

// Envelope is an envelope's layout file (layouts/envelope/*.toml): where an
// address and a return address go, in millimetres from the envelope's
// top-left corner as it is read (docs/04-stock-and-layout.md, "The
// envelope").
//
// The page is drawn wide, as the envelope is read. Which way it is turned
// onto the paper depends on how the printer is fed, which is the printer's,
// not the envelope's: the caller sets the Doc's Turn, as it applies a
// check's offset.
type Envelope struct {
	Name string `toml:"name"`

	Page struct {
		Width, Height float64
		Media         string // the envelope's PWG name, for the print job
	} `toml:"page"`

	Address Block `toml:"address"`
	Return  Block `toml:"return"`
}

// Block is lines of text from X, the first on Baseline and the rest Gap
// below each other: at most Lines of them, each at most Width wide, all at
// one size from Size down to MinSize.
type Block struct {
	X        float64 `toml:"x"`
	Baseline float64 `toml:"baseline"`
	Width    float64 `toml:"width"`
	Lines    int     `toml:"lines"`
	Gap      float64 `toml:"gap"`
	Size     float64 `toml:"size"`
	MinSize  float64 `toml:"min_size"`

	// SmallCaps, when not zero, draws the first line in small capitals: its
	// small letters as capitals this much smaller. The PDF writer uses no
	// font features, so small capitals are made, not chosen.
	SmallCaps float64 `toml:"small_caps"`
}

// barcodeStrip is the band along an envelope's bottom edge, 5/8 in high,
// that the post office sprays its barcode on and an address must stay
// above.
const barcodeStrip = 15.875

// Envelopes lists the envelopes the program carries.
func Envelopes() []string {
	entries, _ := fs.ReadDir(layouts.FS, "envelope")

	var names []string
	for _, e := range entries {
		if n, ok := strings.CutSuffix(e.Name(), ".toml"); ok {
			names = append(names, n)
		}
	}

	return names
}

// LoadEnvelope reads an envelope's layout by name, and checks that it
// describes an envelope an address can be printed on.
func LoadEnvelope(name string) (Envelope, error) {
	var e Envelope

	if !slices.Contains(Envelopes(), name) {
		return e, fmt.Errorf("there is no envelope layout called %q; the program has %s", name, strings.Join(Envelopes(), ", "))
	}

	b, err := fs.ReadFile(layouts.FS, path.Join("envelope", name+".toml"))
	if err != nil {
		return e, err
	}

	md, err := toml.NewDecoder(bytes.NewReader(b)).Decode(&e)
	if err != nil {
		return e, fmt.Errorf("the envelope %s: %w", name, err)
	}

	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		return e, fmt.Errorf("the envelope %s has settings this program doesn't know: %v", name, undecoded)
	}

	if e.Page.Width <= 0 || e.Page.Height <= 0 {
		return e, fmt.Errorf("the envelope %s has no usable size", name)
	}

	// The envelope is drawn as it is read and fed short edge first, so its
	// paper's size may be either way round.
	x, y, err := ipp.MediaSize(e.Page.Media)
	if err != nil {
		return e, fmt.Errorf("the envelope %s: %w", name, err)
	}

	near := func(a, b float64) bool { return math.Abs(a-b) <= 1 }
	mx, my := float64(x)/100, float64(y)/100
	if !(near(mx, e.Page.Width) && near(my, e.Page.Height)) && !(near(my, e.Page.Width) && near(mx, e.Page.Height)) {
		return e, fmt.Errorf("the envelope %s is %g by %g mm, but its paper %s is %g by %g mm",
			name, e.Page.Width, e.Page.Height, e.Page.Media, mx, my)
	}

	for _, blk := range []struct {
		what string
		b    Block
	}{{"address", e.Address}, {"return address", e.Return}} {
		b := blk.b
		if b.Lines < 1 || b.Width <= 0 || b.Size <= 0 || b.MinSize <= 0 || b.MinSize > b.Size || (b.Lines > 1 && b.Gap <= 0) {
			return e, fmt.Errorf("the envelope %s has no usable %s", name, blk.what)
		}

		if b.X < 0 || b.X+b.Width > e.Page.Width || b.Baseline-pt2mm(b.Size) < 0 || b.last() > e.Page.Height {
			return e, fmt.Errorf("the envelope %s puts its %s off the envelope", name, blk.what)
		}
	}

	if e.Address.last() > e.Page.Height-barcodeStrip {
		return e, fmt.Errorf("the envelope %s puts the address's last line in the barcode strip, the bottom %g mm",
			name, barcodeStrip)
	}

	return e, nil
}

// last is the baseline of the block's last line.
func (b Block) last() float64 { return b.Baseline + float64(b.Lines-1)*b.Gap }

// pt2mm is a size in points as millimetres.
func pt2mm(pt float64) float64 { return pt / 72 * 25.4 }

// --- what doesn't fit ---------------------------------------------------------------

// TooManyLines is a block given more lines than it takes.
type TooManyLines struct {
	Field string
	Most  int
}

func (e TooManyLines) Error() string {
	return fmt.Sprintf("The %s has more lines than an envelope takes: at most %d.", e.Field, e.Most)
}

// Lines is an address as typed in a box: one line each, spaces at either
// end trimmed, and blank lines left out, since an address has none.
func Lines(s string) []string {
	var out []string
	for line := range strings.Lines(s) {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}

	return out
}

// --- placing an envelope ------------------------------------------------------------

// Paper is what is printed on the envelope: the address to, and the return
// address from when it is given (nil for an envelope that has one printed
// already). Both in the envelope's font.
func (e Envelope) Paper(to, from []string) (render.Doc, error) {
	items, err := e.Address.place("address", to)
	if err != nil {
		return render.Doc{}, err
	}

	if len(from) > 0 {
		ret, err := e.Return.place("return address", from)
		if err != nil {
			return render.Doc{}, err
		}
		items = append(items, ret...)
	}

	return render.Doc{Width: e.Page.Width, Height: e.Page.Height, Items: items}, nil
}

// Preview is the paper with the envelope's edge drawn in, for the page: a
// return address printed on the envelope beforehand is not drawn, because
// the program doesn't know it.
func (e Envelope) Preview(to, from []string) (render.Doc, error) {
	d, err := e.Paper(to, from)
	if err != nil {
		return render.Doc{}, err
	}

	edge := render.Rect{X: 0, Y: 0, W: e.Page.Width, H: e.Page.Height, Width: 0.3, Gray: 0.6}
	d.Items = append([]render.Item{edge}, d.Items...)

	return d, nil
}

// ordinal names a line of a block, for a sentence: "second line of the
// address".
func ordinal(n int, field string) string {
	words := []string{"first", "second", "third", "fourth", "fifth", "sixth", "seventh", "eighth"}
	if n >= 1 && n <= len(words) {
		return words[n-1] + " line of the " + field
	}

	return fmt.Sprintf("line %d of the %s", n, field)
}

// place sets lines in the block at the largest size at which every line
// fits, or says which line doesn't fit even at the smallest.
func (b Block) place(field string, lines []string) ([]render.Item, error) {
	if len(lines) > b.Lines {
		return nil, TooManyLines{Field: field, Most: b.Lines}
	}

	runs := make([][]run, len(lines))
	for i, line := range lines {
		runs[i] = b.runs(i, line)

		for _, r := range runs[i] {
			if err := render.Printable(render.Pagella, r.s); err != nil {
				if ce, ok := errors.AsType[render.ErrCharacter](err); ok {
					return nil, BadCharacter{Field: ordinal(i+1, field), Char: ce.Char}
				}

				return nil, err
			}
		}
	}

	for size := b.Size; size >= b.MinSize-1e-9; size -= 0.5 {
		fits := true
		for _, rs := range runs {
			if w, err := width(rs, size); err != nil {
				return nil, err
			} else if w > b.Width {
				fits = false
				break
			}
		}

		if !fits {
			continue
		}

		var items []render.Item
		for i, rs := range runs {
			x := b.X
			for _, r := range rs {
				items = append(items, render.Text{X: x, Baseline: b.Baseline + float64(i)*b.Gap, Size: size * r.scale, S: r.s, Font: render.Pagella})

				w, err := render.Width(render.Pagella, r.s, size*r.scale)
				if err != nil {
					return nil, err
				}
				x += w
			}
		}

		return items, nil
	}

	for i, rs := range runs {
		if w, _ := width(rs, b.MinSize); w > b.Width {
			return nil, TooLong{Field: ordinal(i+1, field), Fits: b.fits(i, lines[i])}
		}
	}

	return nil, errors.New("layoutbus: a block that fits at no size has no line too long")
}

// run is a stretch of a line drawn at one size: scale times the block's.
type run struct {
	s     string
	scale float64
}

// runs is line i as it is drawn: one run, or, for a first line in small
// capitals, its capitals at full size and its small letters as capitals at
// SmallCaps.
func (b Block) runs(i int, line string) []run {
	if i != 0 || b.SmallCaps == 0 {
		return []run{{s: line, scale: 1}}
	}

	var out []run
	for _, r := range line {
		small := unicode.IsLower(r)
		s, scale := string(r), 1.0
		if small {
			s, scale = strings.ToUpper(s), b.SmallCaps
		}

		if n := len(out); n > 0 && out[n-1].scale == scale {
			out[n-1].s += s
		} else {
			out = append(out, run{s: s, scale: scale})
		}
	}

	return out
}

// width is how wide runs are at size.
func width(runs []run, size float64) (float64, error) {
	total := 0.0
	for _, r := range runs {
		w, err := render.Width(render.Pagella, r.s, size*r.scale)
		if err != nil {
			return 0, err
		}
		total += w
	}

	return total, nil
}

// fits counts how many characters of line i fit the block at its smallest
// size.
func (b Block) fits(i int, line string) int {
	n := 0
	for j := range line {
		if w, err := width(b.runs(i, line[:j]), b.MinSize); err != nil || w > b.Width {
			return n
		}
		n = len([]rune(line[:j]))
	}

	return len([]rune(line))
}
