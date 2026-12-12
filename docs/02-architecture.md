# 02 — Architecture

## A local program, a client of Reconcile

**One file**: a Go binary with everything inside it (pages, scripts, fonts,
stock layouts), downloaded from GitHub Releases and run on the computer that
prints checks, on Linux or Windows. It serves its own pages to the browser on
`127.0.0.1` ([03](03-the-local-app.md)), keeps its data on that computer, and
reaches Reconcile only through its API, with a key limited to the `checks`
scope ([08](08-signing-in.md), [09](09-reconcile-api.md)). It updates itself
([10](10-install-update-and-releases.md)).

The split of responsibility:

| Lives here | Lives in Reconcile |
|---|---|
| The stock and its layout, per account; each printer's tray and offset | The accounts, their names and last four |
| Rendering and printing (IPP) | The checks outstanding, and attaching an image when its check clears |
| The local register of every check printed or voided | The API contract ([reconcile#166](https://github.com/jroedel/reconcile/issues/166)) |
| The image, until it is sent | The image, once sent, and the payee names |

## The pieces

- **The local web app**: pages rendered by Go, a little plain JavaScript,
  served on `127.0.0.1` to this computer's browser ([03](03-the-local-app.md)).
- **Rendering**: one layout of the check, drawn into a PDF for the printer
  and a PNG for the preview and for Reconcile. Below.
- **Printing**: IPP straight from the program to the printer, with every
  option that matters in the request rather than left to the printer's
  defaults ([05](05-printing.md)). The same on Linux and Windows, and nothing
  in it about one make of printer.
- **The register**: a local SQLite database of every check printed, voided
  and sent. It refuses a number twice on this computer, and holds a check
  that has not reached Reconcile yet.
- **The Reconcile client**: sign-in through OAuth, its redirect landing on
  the app's own server, and the handful of `checks` routes.
- **The updater**: checks GitHub Releases, verifies, and replaces the binary
  ([10](10-install-update-and-releases.md)).

## Rendering: in Go, not Typst

Decided 2026-11-20, replacing Typst, because of what the program became:

- **One file to install.** Typst is a second program. It would be either
  downloaded beside the binary at a pinned version (as sion-backup does with
  restic) or carried inside it and unpacked at run time. Either way there
  are two programs to keep in step, on two operating systems.
- **The live preview** redraws on every change. Starting another program for
  each keystroke costs more than drawing in the same process.
- **The check is simple.** Text at fixed positions in one font, a few
  lines, a line filled with `*`, and a calibration page of crosses and
  rulers. Typst's strength is typesetting prose, and a check has none.

So the program holds **one layout per stock**: data, not code (positions,
widths and sizes in millimetres, [04](04-stock-and-layout.md)), embedded in
the binary. Go places the check's fields on that layout once. Two small
renderers then draw the same placed text:

- **PDF**, for the printer: with the offset, without the stock drawn in.
- **PNG**, for the preview and for Reconcile: without the offset, with the
  stock drawn in ([07](07-the-image.md)).

Both use **one font file embedded in the binary**, an openly licensed one:
Go Regular, from `golang.org/x/image`. Both renderers
measure text with the same font, so a payee that fits in the preview fits
on the paper. A golden test of each keeps them honest
([10](10-install-update-and-releases.md)). Which PDF and font libraries to
use, pure Go only, is decided when the code is written.

**The envelope has a second font** (decided 2026-12-01), so that a printed
return address matches the one printed on the envelopes beforehand, in a
Palatino-like face ([04](04-stock-and-layout.md), "The envelope"). The
check keeps Go Regular, and its PDF embeds only that: the second font goes
into a PDF only when the page uses it, so no check's bytes or goldens
change. The same rule holds for both fonts: the PDF's widths and the PNG's
drawing come from one file, so the preview of an envelope is what prints.

**An envelope is drawn as it is read and turned onto its paper.** Its
layout is wide, in millimetres from the envelope's top-left corner, and the
PNG is that drawing. The printer is fed the envelope short edge first, so
the PDF's page is tall and the drawing is given a quarter turn onto it
(`render.Doc.Turn`). How many quarters is the printer's feed, not the
envelope's ([05](05-printing.md), "The envelope job"), applied by the
caller as a check's offset is.

## Libraries and versions

Decided when the build began (2026-11-20). Pure Go only, so one Linux runner
builds for every system ([10](10-install-update-and-releases.md)).

| Need | Choice | Why |
|---|---|---|
| Go | 1.26, as the sibling projects; 1.27 before v1.0 | Matches the `writing-go` skill; 1.26 leaves support when 1.28 ships |
| SQLite | `modernc.org/sqlite` | As every sibling |
| PDF | Our own small writer in `foundation/render` | A check is text and lines. One TrueType font embedded as a simple font with WinAnsi encoding: deterministic bytes for golden tests, the simplest font for a printer's own PDF interpreter, and no dependency |
| Font and PNG | Go Regular, from `golang.org/x/image` | Openly licensed; the PDF's widths and the PNG's drawing come from the same font file. Proportional rather than Go Mono, which was the first choice: the stock's date box is 31 mm wide, and "November 20, 2026" in a monospaced font needs 36 |
| The envelope's font | TeX Gyre Pagella 2.501, converted to TrueType outlines and renamed "Reconcile Checks Pagella" (decided 2026-12-02; `foundation/render/fonts/`) | Palatino-like, to match the envelope's printed return address. Its original CFF outlines use "flex" curves, which Go's font reader can't draw, so the preview had missing letters; converted once by `scripts/fonts/pagella-to-truetype.py`, the same TrueType file serves the PNG and the PDF, and the PDF writer stays a TrueType one. Renamed because the GUST licence asks it of a changed font. It covers every character the check's font does, which a test keeps true |
| Config and layouts | TOML, `github.com/BurntSushi/toml` | Readable by hand. Settings rewrites the file, so comments written into it by hand don't survive; `config.example.toml` says so |
| IPP | `github.com/OpenPrinting/goipp` to encode, our own HTTP and TLS | The encoding is the fiddly part; the transport is a POST |
| mDNS | Our own, on `golang.org/x/net/dns/dnsmessage` | One-shot queries only ([05](05-printing.md)) |
| Keychain | `github.com/zalando/go-keyring`, with a file fallback | Windows Credential Manager and Linux Secret Service, pure Go |
| Windows shortcut | `WScript.Shell` through `github.com/go-ole/go-ole` | The ordinary way to make a `.lnk` |
| Windows icon | `go-winres`, a committed `.syso` | The exe carries its icon ([12](12-look-and-voice.md)) |

**Characters.** The check's font covers English and the accented letters of
Western European names (ñ, á, é, ü). A payee or memo with a character
outside it is refused in the form, which says which character.

**The Windows build is the same everywhere**: built as a GUI program (no
console window) in CI as in the release, so CI tests what ships. It attaches
to the terminal it was started from, if any, so `version` and `update
--check` print there, and writes its log and any crash to a file in the data
directory.

## Where files live

| What | Linux | Windows |
|---|---|---|
| The program | `~/.local/bin/reconcile-checks` | `%LocalAppData%\Programs\reconcile-checks\reconcile-checks.exe` |
| Settings | `~/.config/reconcile-checks/config.toml` | `%AppData%\reconcile-checks\config.toml` |
| The key | The desktop keyring, or `~/.config/reconcile-checks/key` (0600) | Windows Credential Manager |
| The register, the lock, the log | `~/.local/share/reconcile-checks/` | `%LocalAppData%\reconcile-checks\` |
| Each check's PDF and PNG | `…/checks/<account>/<number>.{pdf,png}` under the data directory | the same |
| A check's attachments (planned) | `…/checks/<account>/<number>.files/` beside them, and a draft of them, before Print, in `…/drafts/<draft>/` | the same |

The program lives where its own user can write, so that it can update
itself without asking for an administrator ([10](10-install-update-and-releases.md)).

The data directory holds the only copy of a check not yet sent, and the
only copy of the PDF ever, and of a check's attachments until Reconcile has
them. Their names and what was sent are in the register's own table, one row
a file ([06](06-writing-a-check.md), "Attachments"). It belongs in the computer's backup.

`--config <path>` points the program at another config, and the config names
its own data directory, so a development run never touches the real register
([05](05-printing.md), "Printing to a file").

## The config, sketched

Written by the Settings screen ([03](03-the-local-app.md)); readable and
editable by hand. `config.example.toml` in this repository is its
documentation.

```toml
reconcile = "http://127.0.0.1:8461"   # unset: the Reconcile the program is built for (08)

[[printer]]
name = "Office M612"
url  = "ipps://NPI46CBDF.local:631/ipp/print"   # "file:<dir>" in development
tray = "tray-1"                    # the printer's media-source for checks
media_type = "stationery-preprinted"
feed = "face up, stubs in first"   # settled with a marked sheet (05)
offset_mm = { x = 0.0, y = 0.0 }   # from its calibration page (04)
envelope_feed = "face-up-stamp-end-first"   # how an envelope goes in, from a short list; unset: the M612's (05)

[[account]]
key     = "checking-a"   # this computer's key for it: the register and checks/<key>/ (06)
reconcile_id = "…"       # Reconcile's id, chosen in Settings once signed in (08)
name    = "Checking A"   # as Reconcile names it
last4   = "1234"
ceiling = "10000.00"     # above it, an amount is asked about again (04)
stock   = "walmart-voucher-top"   # which layout: the account's paper
printer = "Office M612"           # the tray, the feed and the offset are its

default_return_address = "organization-a"   # which an envelope starts with; absent: none, the envelopes have it printed (06)

[[return_address]]               # the computer's, not an account's: any envelope may use any
id    = "organization-a"         # made from the label when added; never changes
label = "Organization A"
lines = """
Organization A
1 Example Rd.
Example City, ST 00000"""        # up to four lines (04)
```

**Return addresses were once an account's** (`return_address` and
`envelope_return_address` on `[[account]]`). With no migration tool, the
file's reader carries them over on every read until the next save writes the
new shape: each account's address becomes one entry, labelled by its first
line (the same text on two accounts is one), and the default is the address
of the first account whose old box was ticked. The old keys are not written
again, so an older release reading the file sees no return addresses.

The real file holds no account or routing number, because the program needs
none ([04](04-stock-and-layout.md), "Account numbers").

## The code, expected

The layering of the sibling projects, with the web layer back, because there
is a web server again ([`CLAUDE.md`](../CLAUDE.md)).

```
cmd/reconcile-checks/                 main: start, the single-instance lock, open the browser, serve
app/domain/<x>app/                    handlers: writeapp, checksapp, settingsapp (signing in too), previewapp. No rules.
app/sdk/                              the plumbing under them: muxer, mid, page
business/domain/check/checkbus/       the rules: numbering, refusing a number twice, void and reprint
business/domain/check/stores/checkdb/ the register (SQLite)
business/domain/layout/layoutbus/     placing a check's fields on a stock's layout
business/domain/signin/signinbus/     signed in or not: the sign-ins begun, the key kept, what it reaches
business/domain/books/booksbus/       Reconcile by this computer's account keys: what makes it checkbus.Books
business/sdk/reconcile/               the client for Reconcile's checks routes and its sign-in; reconciletest, a fake
business/types/money/                 an amount in cents, the figures, and the amount in words
foundation/ipp/                       an IPP client: printer attributes, print a PDF with options, follow the job
foundation/render/                    placed text and lines to PDF and to PNG; knows nothing of checks
foundation/selfupdate/                find, verify, stage and swap a release; knows nothing of checks
foundation/secretstore/               one secret in the system's keychain, or a file only its user reads
foundation/web/, sqldb/, errs/        as in the sibling projects
layouts/                              the stock layouts, as data, embedded
```

## On the command line

A person never needs it. For development and support only:

| Command | Does |
|---|---|
| `reconcile-checks` | Starts (or finds the running copy) and opens the browser |
| `reconcile-checks --no-browser` | Starts and prints the address instead; for tests and CI |
| `reconcile-checks --config <path>` | Uses another config and its data directory |
| `reconcile-checks version` | The version, OS and architecture, and the update key's fingerprint (`key:…`, or `key:none`) |
| `reconcile-checks update [--check] [--forget]` | Updates now, or only says whether there is one; `--forget` lets it install again a version it gave up on |
| `reconcile-checks install` | Copies itself to where it runs from and adds the menu shortcut, without starting (a release does this by itself on its first run) |
| `reconcile-checks uninstall` | Removes the installed program and its shortcut; never the data or the settings |
| `reconcile-checks --settings` | Opens the browser at Settings (the first start after installing) |
| `reconcile-checks --no-install` | Runs a release from where it is, without installing itself |

