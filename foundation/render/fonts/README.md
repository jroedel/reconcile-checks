# The envelope's font

`reconcile-checks-pagella.ttf` is TeX Gyre Pagella, version 2.501 (8 May
2018), by the GUST e-foundry: a Palatino-like face, chosen to sit beside the
return address printed on the envelopes in use
(`docs/04-stock-and-layout.md`, "The envelope").

It is **converted and renamed**, by `scripts/fonts/pagella-to-truetype.py`,
from `texgyrepagella-regular.otf` as Debian's `fonts-texgyre` (20180621)
ships it. The original's outlines are PostScript (CFF), and some of its
letters use CFF "flex" curves, which Go's font reader does not draw: the
envelope's preview came out with most of its letters missing. Converted to
TrueType outlines, the same file serves the preview and the PDF. The
conversion changes the curves to within one font unit of a 1000-unit em,
leaves out the kerning and ligature tables, which nothing here uses, and
changes the names, as the licence asks of a changed font.

It is under the GUST Font License, `GUST-FONT-LICENSE.txt` beside it, an
instance of the LaTeX Project Public License. The original's readme is
`README-TeX-Gyre-Pagella.txt`.

The check keeps Go Regular, from `golang.org/x/image`; this font goes into a
PDF only when the page uses it.
