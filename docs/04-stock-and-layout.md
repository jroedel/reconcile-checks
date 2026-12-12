# 04 — Stock and layout

## Pre-printed stock, one per account

Each checking account has its own stock, bought from the bank or a check
printer, with the bank's name, the account holder, the check number and the
MICR line already printed. So each account has its own layout and number
sequence, in the local config ([02](02-architecture.md)). The tray and the
offset are not the account's but the printer's, whichever account's stock is
in it (below).

**The stock** (decided 2026-11-20): ordered from Walmart Checks, **one
check per page, in the top position**, laser stock, with **two perforated stubs below the check**. The exact
product and the positions of its boxes are read from the paper.

**Nothing the stock already carries is printed.**

## Account numbers

Reconcile keeps only the last four of an account, and the stock comes with
the MICR line, the check number, the bank and the account holder printed. So
the program needs no account or routing number at all. The image it sends
shows the account as `XXXXXX1234`, last four only ([07](07-the-image.md)).
The API route takes no account number; the account is named by its id
([09](09-reconcile-api.md)).

Blank stock would need MICR toner and the full account and routing numbers on
this computer. Not supported ([11](11-later.md)).

## What is printed, and where

A **layout** of the check face and its stubs, placed to the stock's printed
boxes: for each field, its position, width, size and alignment in
millimetres. A layout is data, not code (a small file per stock product,
embedded in the binary), so a new stock is a new file, not a new program
([02](02-architecture.md), "Rendering"). The first is the Walmart voucher
check, top position. One layout per stock product, chosen by `stock` in the
account's config.

**On the face:**

| Field | Printed as |
|---|---|
| Date | In the date box, as `November 20, 2026`; `11/20/2026` if the stock's box is too narrow for that |
| Pay to the order of | The payee, on the payee line |
| Amount in figures | In the amount box, padded with `*`: `**1,234.50` |
| Amount in words | On the dollars line, the rest of the line filled with `*` |
| Memo | On the memo line |

**On the stubs** (agreed 2026-11-20; laid out in "As measured" below). A top check with two stubs is a
*voucher* check: the first stub goes in the envelope with the check as the
payee's record of what it paid for (the remittance advice), and the second
stays with the payer as the file copy. Common practice prints the same on
both:

- date, payee, amount (the check number is already printed on each stub,
  in its header);
- the memo;
- the **stub note**, optional: the detail the memo line is too short for,
  which is what the payee's stub is for. For a regular payee, the period
  paid ("Weekly cleaning, Nov 3–24"); for a supplier, the invoice numbers
  paid. Several lines are allowed here, unlike the memo.

Not on the stubs: a category, project or account for the books. Sorting is
Reconcile's job, done once there; printed on paper it is a second copy that
can disagree with the first. The payer's copy matters less than usual,
because Reconcile holds the image, and stays mainly as the paper to write
"VOID" on and file.

**Never:** the check number, on the face or the stubs (it is pre-printed on
all three), any account or routing number, a signature.

The checks are **signed by hand**, one signature at any amount (decided
2026-11-20); nothing is printed on the signature line.

A payee or memo too long for its line at the layout's smallest allowed size
is refused in the form, with how many characters fit, rather than shrunk
until it can't be read or run into the next box.

## Measuring the stock

**The base of measurement is a scan of a blank page of the stock**
(2026-11-20): 300 dpi, flatbed, kept on the development machine and never
committed (below, "This repository is public"). Every position in the
layout is measured from it, in millimetres, and then proved on paper.

What the scan shows, and what it settles:

- **The check is the top 3.5 in** of the letter page, inside a printed
  frame: the date line at the top right, the payee line ending in the `$`
  box, the dollars line ending in "DOLLARS", the memo line, the signature
  line, and the MICR line in the band at the foot.
- **Two stubs below**, each 3.5 in, separated by perforations. Each stub
  carries a pre-printed header: the account holder's name at the left and
  the check number at the right. What the program prints on a stub starts
  below that header.
- **The scale is right.** The two perforations are 88.7 mm apart on the
  scan, against 3.5 in (88.9 mm) on the stock as designed: within 0.2 mm, so
  no correction is applied for the scanner.

How positions are taken:

- **From the stock's own marks, not the scan's edges.** The scanned area is
  8.48 × 10.99 in, a little less than the sheet, so its edges are not the
  paper's. The datum is the first perforation (the foot of the check), 3.5 in
  from the top of the sheet, and the left edge of the check's printed frame.
  A ruler confirms each of those once against the paper itself.
- **Each field gets a box**: where its text starts, how wide it may run,
  and the baseline it sits on, a little above the printed line, never on
  it.
- The measurements go into the stock's layout file. The calibration page,
  printed on plain paper and held to the light against a check, is the
  proof (below); a scan of the calibration page, on the same scanner, can
  check the printer's own scale the same way the perforations checked the
  scanner's.

### As measured (2026-11-20)

From the scan, straightened by 0.24°, the first perforation taken as 88.9 mm
from the top of the sheet: `layouts/walmart-voucher-top.toml`, which says the
same with every number. In millimetres from the sheet's top-left corner:

| On the stock | Where | What is printed there |
|---|---|---|
| The date rule, top right | 26.4 down, 177–209 across | The date, on a baseline at 25.3, from 178, at most 31 wide |
| "PAY TO THE ORDER OF" and its rule, ending in a tick | 38.5 down, 23–168 across | The payee, from 27, at most 139 wide |
| "$", with no box | 173–176 across | The figures, from 177.5 to 210.5, padded with `*` |
| The dollars rule, then "DOLLARS" | 47.2 down, 8–196 across | The words, from 9, filled with `*` to 195.5 |
| "MEMO", **with no rule** | 10–18 across, 70.3 down | The memo, from 20.5 to 130.5, stopping short of the signature rule |
| The signature rule, a fine dotted microprint line | 70.0 down, 135–208 across | Nothing |
| Each stub's header: the holder's name, and the check number at the right | 2.2–6.4 below its perforation | Below it: date and amount, then pay to, memo, and up to six lines of the note |

The date is the tightest fit: "November 20, 2026" prints at 9.5 points
rather than 10, and a longer month falls back to `11/20/2026`.

## Amount in words

- Cents as a fraction: `and 50/100`, always two digits, `and 00/100` for a
  whole amount.
- The dollars in words, the first word capitalized, compound numbers
  hyphenated: `One thousand two hundred thirty-four and 50/100`.
- The rest of the line filled with `*`, so nothing can be written after it.
- Hundreds stay hundreds: 1,100 is `One thousand one hundred`, never
  `Eleven hundred`.
- Under a dollar: `Zero and 05/100`.
- **A ceiling per account**, $10,000 unless set otherwise: an amount above it
  is asked about a second time, with the amount in words, not refused. The
  layout also refuses an amount whose words don't fit on the line.

The amount is held as whole cents throughout (`business/types/money`). A
float never touches it.

Table tests, at least: 0.05, 1.00, 1.10, 11.00, 13.00, 19.99, 21.00, 99.99,
100.00, 101.00, 110.00, 1,000.00, 1,001.00, 1,100.00, 12,000.00, 99,999.99,
100,000.00, 1,000,000.00, and every teen.

## Alignment and calibration

**Print the calibration page**, on a printer's page in Settings, prints a
calibration page **on plain paper**: a stock's boxes outlined, the stock's
own rules, and numbered rulers along two edges. No corner crosses: a sheet's
corners lie inside every printer's unprintable margin. It goes through the
printer's tray for checks with exactly the options a check is printed with,
shifted by the printer's current offset, so it shows where this printer
would put a check's ink now; so the checks come out of the tray first, and
plain paper goes in. It needs no account, so a printer is checked before
signing in to Reconcile; the page asks which stock to draw. Held to the light against a real check, it shows how far off the
printer is. The correction is the printer's offset in the config, `x` and
`y` in millimetres, applied to the whole page, **never edited into the
layout**: the layout describes the stock, and the offset describes this
printer, for every account's checks it prints. Each computer has its own
offsets, since each prints on its own printer.

Then one real check, by hand, from a dummy register, before the program is
trusted with the account.

Which way up the stock goes in the tray is settled once, with a plain sheet
marked "top, this side up", and written in the printer's `feed` in the config
and in [05](05-printing.md).

## The envelope

Offered after a check ([06](06-writing-a-check.md), "The envelope"), and
decided 2026-12-01.

**One envelope: the #10**, 9½ × 4⅛ in, **241.3 × 104.8 mm**, the PWG size
`na_number-10_4.125x9.5in`. The envelopes in use have the return address
printed at the top left, in a Palatino-like face with the name in small
capitals. Measured with a tape, and confirmed by the person on 2026-12-01.

**What is printed**, from a layout file like a stock's
(`layouts/envelope/number-10.toml`, in a folder of its own so that it is
never offered as a check's stock), in millimetres from the envelope's
top-left corner as it is read:

| Block | Where | Printed as |
|---|---|---|
| The address | Its left edge about 4 in (102 mm) from the left; its lines between 2¾ in and ⅝ in above the bottom edge, and at least ½ in from the right | Up to five lines, left-aligned, 12 pt, shrinking to no less than 10 pt before a line is refused with how many characters fit |
| The return address, only when asked for | 12 mm from the left, its first baseline 15 mm from the top | Up to four lines of the return address chosen: the first in small capitals, the rest as written, 10 pt, shrinking to no less than 8 |

Tried on a real envelope on 2026-12-02 ([05](05-printing.md), "The envelope
job"): the address's left edge 102 mm from the envelope's left, its first
baseline 58 mm from the top, lines 6 mm apart at 12 pt. It came out where
the table says, clear of the printed return address and the barcode strip;
the layout starts from those numbers.

The address block sits in the post office's **read area** (the band from ⅝
in to 2¾ in above the bottom, ½ in in from each side), where its machines
look for an address. The strip along the bottom, ⅝ in high, is left clear
for the barcode the post office sprays on. The address is written as typed:
capitals and punctuation are the person's choice.

**The font** is the envelope's own, a Palatino-like openly licensed face, so
a printed return address sits beside the pre-printed one without looking
borrowed ([02](02-architecture.md), "Rendering"). The address uses it too.
Small capitals are drawn as capitals at 0.8 of the size, since the PDF
writer uses no font features. A block's lines are one size: a line a little
too long shrinks the whole block, not itself.

**No calibration.** An address a millimetre or two off is still an address,
and the address block has room on every side. The printer's check offset is
not applied to the envelope: it describes where this printer puts ink on a
check sheet from the same tray, and an envelope is fed differently. If the
first envelope comes out visibly off, the layout's positions are moved, not
an offset added.

**The return addresses live in the config**, a list for the computer with
one as the default or none ([02](02-architecture.md), "The config"). It is never in
the repository, and neither is a photograph of the envelope: the layout
describes the envelope in millimetres, like the stock.

## This repository is public

No image of the real stock is ever committed: a scan or photograph of a check
shows its full account and routing numbers on the MICR line, and the
account holder's name and address. A scan lives in the repository's folder
only under a name `.gitignore` already covers (a `.pdf` or an image), or in
`stock-scans/`, which is ignored whole. The layout
describes the stock in millimetres, measured from the paper; positions, not
pictures.

## Open questions

1. **The positions**, measured from the scan into the layout (above). The
   check number and MICR line are confirmed pre-printed, on the face and on
   both stubs.
2. **A ruler on the paper**, once: the first perforation's distance from the
   top of the sheet (3.5 in assumed), and the left edge of the check's
   frame from the left edge of the sheet.
3. **One stock for all accounts**, or a different product for another
   account?
