#!/usr/bin/env python3
"""The envelope's font, made once from TeX Gyre Pagella, and committed.

    python3 -I scripts/fonts/pagella-to-truetype.py texgyrepagella-regular.otf \
        foundation/render/fonts/reconcile-checks-pagella.ttf

Why a conversion at all: Pagella's outlines are PostScript (CFF), and some of
its letters use CFF's "flex" curves, which Go's font reader
(golang.org/x/image/font/sfnt) does not draw; the preview of an envelope came
out with most of its letters missing. TrueType outlines are what both of the
program's drawings read, so the font is converted to them once, here, and
the PDF embeds the same file the preview draws from.

What changes: the curves, from cubic to quadratic, to within one font unit
of a 1000-unit em (fontTools' cu2qu), which no printer can show; the
kerning and ligature tables, which nothing here uses; and the names. The GUST Font License asks that a changed font be given a new name
(foundation/render/fonts/GUST-FONT-LICENSE.txt), so this one is "Reconcile
Checks Pagella". Its metrics, character map and widths are Pagella's.

The method is fontTools' own otf2ttf snippet. Needs fontTools (4.x).
"""
import sys

from fontTools.pens.cu2quPen import Cu2QuPen
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.ttLib import TTFont, newTable

FAMILY = "Reconcile Checks Pagella"
POSTSCRIPT = "ReconcileChecksPagella-Regular"


def quadratic(glyphs, max_err=1.0):
    out = {}
    for name in glyphs.keys():
        tt = TTGlyphPen(glyphs)
        glyphs[name].draw(Cu2QuPen(tt, max_err, reverse_direction=True))
        out[name] = tt.glyph()
    return out


def main(src, dst):
    # The file's own timestamp is kept, so the same input makes the same
    # bytes.
    font = TTFont(src, recalcTimestamp=False)
    assert font.sfntVersion == "OTTO" and "CFF " in font, "not a CFF OpenType font"

    order = font.getGlyphOrder()
    font["loca"] = newTable("loca")
    font["glyf"] = glyf = newTable("glyf")
    glyf.glyphOrder = order
    glyf.glyphs = quadratic(font.getGlyphSet())
    del font["CFF "]
    glyf.compile(font)

    # Kerning, ligatures and FontForge's timestamp: the program draws every
    # glyph at its advance and substitutes nothing (foundation/render), so
    # they would only be carried.
    for tag in ("GPOS", "GSUB", "GDEF", "FFTM"):
        if tag in font:
            del font[tag]

    # The left side bearings follow the new outlines' left edges.
    hmtx = font["hmtx"]
    for name, g in glyf.glyphs.items():
        advance, _ = hmtx.metrics[name]
        hmtx.metrics[name] = (advance, getattr(g, "xMin", 0))

    font["maxp"] = maxp = newTable("maxp")
    maxp.tableVersion = 0x00010000
    for field in ("maxZones",):
        setattr(maxp, field, 1)
    for field in ("maxTwilightPoints", "maxStorage", "maxFunctionDefs", "maxInstructionDefs",
                  "maxStackElements", "maxSizeOfInstructions"):
        setattr(maxp, field, 0)
    maxp.maxComponentElements = max((len(getattr(g, "components", [])) for g in glyf.glyphs.values()), default=0)
    maxp.compile(font)

    post = font["post"]
    post.formatType = 2.0
    post.extraNames, post.mapping, post.glyphOrder = [], {}, order

    font.sfntVersion = "\000\001\000\000"

    names = font["name"]
    for rec in names.names:
        if rec.nameID in (1, 16):
            rec.string = FAMILY
        elif rec.nameID == 3:
            rec.string = "2.501;" + POSTSCRIPT
        elif rec.nameID == 4:
            rec.string = FAMILY + " Regular"
        elif rec.nameID == 6:
            rec.string = POSTSCRIPT

    font.save(dst)


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    main(sys.argv[1], sys.argv[2])
