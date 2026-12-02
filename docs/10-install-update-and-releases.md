# 10 — Install, update and releases

Two computers on two operating systems, kept by people who are not
programmers. So: **one file to download, nothing else to install, it keeps
itself up to date, and every merge to `main` is the update it gets.** Most of what follows was learned in
[sion-backup](https://github.com/jroedel/sion-backup), which ships a Go
program to Linux, Windows and macOS and updates it in place. Its pull
requests are cited as sion-backup#N.

## Installing

1. Download `reconcile-checks-windows-amd64.exe` (or `-linux-amd64`) from the
   latest GitHub release. Later, Reconcile's own page can link to it
   ([11](11-later.md)).
2. Run it. On the first run it **installs itself**: it copies itself to
   where its user can write ([02](02-architecture.md), "Where files live"),
   adds a Start menu shortcut (Windows) or a desktop entry (Linux), starts
   from there and opens the browser at Settings to sign in.

No installer, no administrator, no second program, no runtime.

**As built** (`cmd/reconcile-checks/install.go`, `foundation/install`,
`foundation/shortcut`): only a release (a strict `vX.Y.Z`) started as a
person starts it installs itself: never a development build, and never one
started with `--config` (development and the tests) or `--no-install`.

- If a copy is already running, the download hands over to it as any second
  start does, and installs nothing.
- Otherwise it copies itself in when nothing is installed or the installed
  copy is older, writes the shortcut, starts the installed copy, and exits.
  The first start opens Settings, where the printer is set up; a download
  run again over an install just opens the program.
- The shortcut: on Windows `Reconcile Checks.lnk` in the person's own Start
  menu (`%AppData%\Microsoft\Windows\Start Menu\Programs`), written through
  `WScript.Shell` (`github.com/go-ole/go-ole`), with the program's own icon;
  on Linux `reconcile-checks.desktop` in `~/.local/share/applications`, with
  the icon in `~/.local/share/icons/hicolor/256x256/apps`. Every start of
  the installed copy puts it back if it was removed.
- `reconcile-checks install` does the copy and the shortcut without
  starting anything; `reconcile-checks uninstall` removes the program and
  the shortcut, refuses while the program runs, and never touches the data
  or the settings, saying where they are.

Tested by the `first-run` case of `make selfupdate-e2e` on Linux (the
download run as it is, with no config, in a container's own home), and on
Windows in CI (`install`, the `.lnk` read back through `WScript.Shell`,
`uninstall`).

The copy is made by reading and writing the file, not by the system's copy,
so the "downloaded from the internet" mark stays on the download and
doesn't follow the installed program: SmartScreen asks once, not again at
the Start menu.

**Where its user can write, and why.** sion-backup first installed under
`%ProgramFiles%`, where the program can't replace itself, and those machines
never updated again (sion-backup#69). It now installs under
`%LocalAppData%`, and so does this. A program run by its own user, never
elevated, gives up nothing by being in the user's own folder.

**Windows SmartScreen.** A downloaded program without a code-signing
certificate gets *"Windows protected your PC"* the first time it runs:
**More info → Run anyway**, once. Updates are downloaded by the program
itself, not by a browser, so they carry no "downloaded from the internet"
mark and don't ask again. **No certificate** (decided 2026-11-20): it would
remove a warning seen once per computer, for a fee every year.

**Smart App Control**, on some Windows 11 computers, is stricter: when it is
**On**, it blocks an unsigned program with no "Run anyway" at all. Check
*Windows Security → App & browser control → Smart App Control* on each
Windows computer before installing; if it is On, the no-certificate
decision has to be revisited.

## Updating itself

Automatic, because nobody will remember to update two computers.

**When.** At start, at most once a day, in the background: the page is
usable at once and never waits on GitHub. Also **Update now** in Settings,
and `reconcile-checks update`.

**Settings → Updates**, as built (`business/domain/update/updatebus`): the
version; when it last checked; why this copy doesn't update, if it doesn't
(a development build, no key, a folder it can't write); **Update now**,
which checks in the background and opens a page that follows the check,
the install, the wait for printing to finish and the restart, coming back
to Settings by itself when the new version answers; and the versions this
computer gave up on, with **Let it install them again**. Never while a print is being followed or
waiting on *"Did it print correctly?"*.

**How**, in sion-backup's order (`foundation/selfupdate`), which applies as
it is:

1. Ask GitHub for the latest release. Refuse a draft or a pre-release.
2. Accept only a strict `vX.Y.Z` newer than this one. A development build
   (`dev`, a bare commit) never updates and never downgrades. A version on
   the local *refused* list (step 8) is skipped.
3. **Check that the program's own folder is writable** by creating a file
   in it, not by reading permission bits, which ACLs and read-only mounts
   make lie.
4. Download the asset for this system to `reconcile-checks.new` beside the
   binary, so that the swap is a rename on one disk. Hash it while it
   streams.
5. **Verify**: its SHA-256 against `SHA256SUMS` from the same release, **and
   `SHA256SUMS`'s signature against a public key compiled into the
   program** (set at build time: the release has the real key, the tests a
   test key, and a release gate checks the published binary carries the
   real one). sion-backup checks only the hash and says plainly that this
   proves the download whole, not genuine; a signature is the fix it
   intended and never built. Here it is built from the start: an Ed25519
   key, its private half a GitHub Actions secret used only by the release
   job (set by a person, never an agent).
6. **Smoke-test it**: run `reconcile-checks.new version` and require the
   version expected. That catches a truncated download or the wrong
   architecture, which a matching hash can't (if the release itself is
   wrong).
7. **Swap**: rename the running binary to `.old`, then `.new` into its
   place; if the second rename fails, undo the first. Windows lets a running
   program be renamed but not overwritten or deleted, which is why it's two
   renames and not a copy.
8. **Restart into it** when no check is in progress (none `printing`, none
   waiting on *"Did it print correctly?"*): at once if the page is idle, or
   at the next start. There is no service manager to restart a program a
   person opened, so **the old process does it**: it gives up the lock and
   the port, starts the new binary told to wait for the lock, and watches it
   for about 30 seconds. The new one takes the same port, and the open tab
   reconnects with its cookie still good ([03](03-the-local-app.md)).

**Rollback, twice over.**

- **At the restart**: if the new version doesn't answer within those 30
  seconds, the old process swaps back, adds the version to the refused list,
  so it is not fetched again, and starts itself again.
- **Later**, by sion-backup's probation (sion-backup#22), recorded in a
  small file beside the binary, not in the database, which is the likeliest
  thing to be broken: a new version passes probation when it has served a
  page and the register opened. If it fails to three times in a row, the
  program checks `.old` still runs, swaps back, and refuses the version.

**Two updates without a restart between them** can't swap: `.old` is then
the running program, which Windows won't let be removed. The second update
waits for the next start. A rename that fails because Defender is still
scanning the new file is retried. The first update
into a release that has probation is not protected by it; that is a reason
to ship probation in the first release.

**What was rejected**, with sion-backup's reasons: an update address
settable in the config, for testing (it is a setting that hands the program
a binary to run; tests fake GitHub's name and certificate instead); an
"update available, fetch it?" step (one more thing to ignore).

## Push to deploy: a merge to `main` is a release

**Essential** (decided 2026-11-20). Every merge to `main` that changes the
program becomes a release, and every computer picks it up by itself
(above). Nobody tags, nobody uploads, nobody remembers.

Why it matters here more than anywhere:

- **Two computers, two operating systems, kept by people who aren't
  programmers.** A release that waits on someone to cut it is a fix that
  sits on `main` for weeks. With push to deploy, a fix merged is a fix on
  both computers by their next start.
- **One version everywhere.** The two computers print from one stack of
  checks and talk to one Reconcile; they should be running the same code
  within a day of each other, not whichever release someone last remembered
  to make.
- **It is how the sibling projects work** (sum-app, mass-intentions,
  drop-in forms): a merge to `main` deploys. Here "deploy" means "publish
  the release the computers update to".

### The path from a pull request to the computers

1. **A pull request**, opened by an agent or a person. `main` is protected
   on GitHub: a pull request is the only way in, for everyone including the
   owner; no force push; no deleting the branch; conversations resolved
   before merging. Once CI exists, the Linux and Windows test jobs become
   required checks too.
2. **The checks** run on Linux and Windows (below).
3. **A person reviews and merges.** This is the last human gate, so the
   pull request says what the change does to the paper and to what reaches
   Reconcile, not only to the code, and a change to a layout, a renderer or
   the print options says whether it was tried on real stock. An agent never
   merges.
4. **The release workflow**, on the push to `main`:
   - works out the next version: the latest release's `vX.Y.Z` with `Z + 1`,
     or `Y + 1` / `X + 1` when the merged pull request carries the label
     `release: minor` or `release: major`;
   - runs the checks again on the merged commit;
   - builds every target, writes `SHA256SUMS`, signs it;
   - runs the gates (below);
   - creates a **draft** release for that version at that commit, and
     checks that it carries every file built;
   - **publishes** it, which creates the tag.

   Until `release-key.pub` is on `main`, the workflow releases nothing and
   says so as a warning (`.github/workflows/release.yml`, the `ready` job).
5. **The computers** find it at their next start (at most a day), or at
   **Update now**, and swap to it when no check is in progress.

**Merges that change no program don't release**: a pull request touching
only `docs/`, `*.md` or `.claude/` builds nothing a computer could receive.
The workflow's `paths-ignore` says so.

**One release at a time, in order.** The workflow's concurrency group queues
rather than cancels (`cancel-in-progress: false`), so two quick merges become
two releases, in the order merged.

**A failed gate leaves a draft**, invisible to `/releases/latest`, and
nothing reaches a computer. The merge stays on `main`; the next merge that
fixes it releases both.

**Undoing a release is forward**: the computers never downgrade, so a bad
release is undone by a revert pull request, which becomes the next, higher
version. A release that won't even start is caught on the computer by
probation and rolled back there (above), and its version refused.

**Pausing releases**, if ever needed: a person disables the release workflow
in GitHub's Actions page, and enables it again after. Merges then wait on
`main` and go out together with the next one.

### How the release is built

As in sion-backup, hand-rolled with `make` and `gh`, no GoReleaser:

- **Builds**: static and stripped, cross-compiled from one Linux runner
  (`CGO_ENABLED=0 -trimpath -ldflags '-s -w'`), named
  `reconcile-checks-GOOS-GOARCH[.exe]`, with the Windows GUI flag on the
  Windows build ([03](03-the-local-app.md)). Pure Go only, so that a
  cross-built binary runs everywhere, and SQLite through
  `modernc.org/sqlite`.
- **Version** stamped with `-ldflags -X main.version=vX.Y.Z`, the version the
  workflow worked out. A build anywhere else stamps `git describe --tags
  --always --dirty`, which needs `fetch-depth: 0` in CI or every build calls
  itself by a bare hash (sion-backup#4), and is never a strict `vX.Y.Z`, so
  it never updates itself.
- **Tags are made only by publishing a release**, from the workflow. Nobody
  tags by hand, so the hand-tagging script sion-backup needed
  (sion-backup#15, #16, #18) has no place here; its lessons that remain are
  that versions sort by version, not date, and that a release is cut from
  `main` and nothing else.
- **Gates, then a draft, then publish.** sion-backup drafts first and gates
  the draft (sion-backup#20); here every gate runs on `dist/` before the
  draft exists, since none of them needs it, and only "every file built is
  attached" runs on the draft. The traps found there (sion-backup#23, #24)
  apply as they are: a draft has no tag yet, so it is found by id
  and `tag_name`, not `gh release view vX`; GitHub allows several drafts with
  one tag, so a re-run deletes stale drafts and refuses an already-published
  one. GitHub's list of releases can be late to show the draft just made
  (2026-12-02, after an Actions outage, three attempts in a row), so the
  gate asks again for up to two minutes and takes the newest draft; a re-run uses the workflow file from its own commit, so a fix to the
  workflow is a new merge, which push to deploy makes the natural way anyway.
- **Upload everything in `dist/`** and compare what is attached with
  `ls dist`, rather than a list of patterns: sion-backup v0.6.3 shipped
  without its installers because a pattern missed them (sion-backup#50).
  `SHA256SUMS` covers every file but itself, and `SHA256SUMS.sig` signs it.
- **The release job runs the checks, not `make check`**, which formats files
  instead of failing on them, so it would pass a tree CI should have
  refused (sion-backup#4).
- **Gates exit 0 (pass), 1 (the release is wrong: block) or 2 (the gate
  couldn't run: warn and publish)**, and never pass silently when they could
  not look (sion-backup#23, #27).
- **The gates, as built**:
  1. The checks again on the merged commit (`make lint`, `make test-unit`).
  2. `SHA256SUMS.sig` verifies against the committed `release-key.pub`, so
     the secret is the committed key's pair.
  3. Every binary carries the release key: the Linux one's `version` ends
     with `scripts/releasekey fingerprint`, and the Windows one contains
     `release-key.pub`'s text.
  4. `make selfupdate-e2e`, every case, with a throwaway key.
  5. **The previous release updates to this one**: the previous published
     Linux binary, as downloaded, against a fake GitHub serving this
     release signed with the real key, by `update` and by itself while
     running (`scripts/selfupdate-e2e/run --previous --candidate --key`).
     Skipped with a warning on the first release.
  6. The draft carries every file in `dist/`.
- **The version** is worked out by `scripts/releaseversion` from the latest
  published release and the merged pull request's labels; a commit already
  released is not released again on a re-run, and any failure to ask GitHub
  but a 404 stops the release rather than restart at v0.1.0.

## Checks on every pull request

- `make test` on **Linux and Windows** runners (`windows-latest` is a real
  Windows machine, and free here): `go test -race`, `go vet`, a gofmt check,
  and a `go mod tidy` diff. macOS is left out until someone prints from a
  Mac.
- `make cross`: the build for every target type-checks on each push.
- `govulncheck`. `permissions: contents: read`, a concurrency group that
  cancels a stale run, `go-version-file: go.mod`.
- **Side by side, and cached** (decided 2026-12-02). On Linux, four jobs
  at once (lint and the vulnerability scan; the race tests; the pages, the
  IPP interop and the browser tests; the builds) beside the self-update
  end-to-end and Windows, so a pull request waits for the slowest job,
  not the sum. Each job keeps its own Go build cache, written by main only
  and read by every pull request; test results are never taken from it
  (`-count=1`). The register's and the pages' tests run in parallel
  within their packages, since each test has its own register and folders.
- **Not on a pull request that changes only docs** (`docs/`, any `.md`,
  `.claude/`), the same paths that make no release (decided 2026-12-02).
  None of main's checks is required, so a skipped run blocks nothing.
- Dependabot opens pull requests for Go modules and Actions, weekly,
  grouped, and `go-version.yml` one for each Go patch release. **A person
  merges them**, like any other: there is no auto-merge here, because a merge
  is a release to both computers, and a merge made with GitHub's own token
  would not start the release workflow anyway.
- **Golden tests** of the renderers: the PNG of an invented check compared
  with one committed, and the PDF's placed text compared with its
  positions, so that a change which moves a box shows up in the pull
  request, not on a check.
- **The IPP client against a real IPP implementation** (`make ipp-interop`),
  on Linux: CUPS's `ippeveprinter`, on loopback and never announced, which
  spools what it receives. The fake printer in the unit tests decodes with
  the same library the client encodes with, so it can't catch an encoding
  another implementation rejects ([05](05-printing.md)).

## Testing on Windows, and what can't be

Not Docker: Windows programs don't run in Linux containers, and sion-backup
tests Windows on GitHub's hosted Windows runner instead. Docker is used for
the Linux half of the self-update tests.

**On a Windows runner, every pull request:**

1. Build the `.exe`, run it with `--config` pointing at a test config and
   `--no-browser`, and check it **installs itself** where expected and makes
   its shortcut.
2. Check the **single-instance lock**: a second start finds the first and
   exits cleanly.
3. Drive the **local web app** from a Go test client: the launch secret,
   the session cookie, a refused request with a wrong `Host` or a
   cross-site origin, the preview PNG.
4. **Print to a fake IPP printer**, a small IPP server in the test, and
   assert what it received: a PDF, `sides=one-sided`, the tray,
   `print-scaling=none`, the media type. The paper can't be tested, but the
   request that decides where the ink lands can, on both systems.
5. Send to a **stub of Reconcile's routes** ([09](09-reconcile-api.md)):
   sent, already there, number used, amount differs, offline then sent.
6. Check that it **closes** when no page has been connected for the grace
   period ([03](03-the-local-app.md)).

**Self-update, in Docker on every pull request** (`make selfupdate-e2e`,
`scripts/selfupdate-e2e`, ported from sion-backup's): real binaries built
from the commit with a throwaway key made for the run, against a fake
`api.github.com` and `github.com` (Docker network aliases and a test
certificate authority trusted in the container), on an internal network
with no way out to the real GitHub. Cases:

- `reconcile-checks update`: a good release installs, with the previous
  version kept as `.old` and the new one on probation; a bad hash, no
  `SHA256SUMS`, no signature, a signature over other bytes, a signature by
  another key, a truncated, corrupt or hung-up download, no asset, a draft,
  a pre-release, a 403, and a binary that reports another version are each
  refused with nothing changed; a build with no key refuses to update; the
  same version, a downgrade and a dev build have nothing to do; an
  unwritable folder says so.
- **The program running**, as a person uses it: it checks at start,
  installs, lets go of the lock and the port, starts the new version and
  watches it answer `/healthz`; the new one passes probation and the old
  one leaves. And when the new version never answers, the old one stops
  it, puts itself back, refuses that version and starts again.
- **Update now**: the running program, its day's check already made, gets
  the button pressed from its own Settings page (a session from the
  one-time address it printed, the form token, a same-origin POST), restarts
  into the new version, and the same session reads Settings afterwards.
- **Probation**: a version that installs and then fails at every start is
  given up at the fourth, which starts the previous version, and `update`
  won't install it again.

**Self-update on Windows**, by the same fake through a `hosts` entry and the
test authority imported into the runner's certificate store. sion-backup
planned this and never built it; here the rename swap, which is the part
that differs on Windows, is what most needs it. As sion-backup put it,
untested PowerShell in a release gate is worse than a named gap, so it is
written when it can be run, and until then listed here as the gap.

**Before a release**: the previous published release updates itself to the
candidate, on Linux and on Windows, and must come back up serving its page.

**What no test can do**: put ink on check stock. The first print of a new
layout or a change to the print options is a person with a calibration page
and then one real check ([04](04-stock-and-layout.md)).


## The release signing key

Made once, by a person, before the first release: an Ed25519 key pair.

- **The private half lives in `secrets.env`** at the repository's root, as
  `RELEASE_SIGNING_KEY_B64`, the custom of the sibling projects: the file is
  gitignored, kept in the password vault, and a lost checkout plus that one
  file is a working setup again. `secrets.env.example`, tracked, documents
  it. From there it goes to one place, the GitHub Actions secret
  `RELEASE_SIGNING_KEY`, which only the release job reads.
- **The public half is `release-key.pub`**, committed, the base64 of its 32
  bytes. The Makefile builds it into every release (`RELEASE_KEY`), and
  `reconcile-checks version` shows its fingerprint.

In order, by the person, at a terminal (`scripts/releasekey`):

1. `make release-keygen`: makes the pair, writes `secrets.env` (from the
   example, if there is none) and `release-key.pub`. It refuses if
   `secrets.env` already holds a key.
2. Save `secrets.env` in the vault. Commit `release-key.pub` by pull request.
3. `make release-send-secret`: checks the two halves are one pair, then
   `gh secret set RELEASE_SIGNING_KEY`.
4. `make release-status`: the pair, `release-key.pub` on `main`, and the
   secret set.

Losing the private half means a release whose new key the installed copies
can't verify, so each computer would have to be updated by hand once.
Agents never make, read or set it: `.claude/settings.json` denies them
`secrets.env` and these targets ([`CLAUDE.md`](../CLAUDE.md)).

## The signature, as built

`SHA256SUMS.sig` is one line: the standard base64, with padding, of the raw
64-byte Ed25519 signature over the exact bytes of `SHA256SUMS`. The release
job makes it with `scripts/releasekey sign`, from the secret, and checks it
with `scripts/releasekey verify` against the committed `release-key.pub`
before publishing, so a secret that isn't the committed key's pair stops
the release rather than shipping one no computer will install. The
updater checks it before reading any hash out of the file, and an updater
with no key refuses to update at all (`foundation/selfupdate`).

## Open questions

Found while building `foundation/selfupdate`; each has a provisional answer
in the code, to be confirmed or changed when it is wired in.

1. **How the public key gets into the program**: answered provisionally
   when it was wired in. Stamped with `-ldflags -X main.releaseKey=`, as the
   standard base64 of its 32 bytes, which the Makefile reads from
   `release-key.pub` at the repository's root (a person commits it with the
   key). Stamped rather than embedded so that the self-update test builds the
   program unchanged with its own key. `reconcile-checks version` ends with
   `key:` and the first 16 hex digits of the key's SHA-256 (`key:none`
   without one), for the release gate to compare with `release-key.pub`'s.
2. **What "fails three times in a row" counts.** The code counts starts: a
   start on probation that never calls `Passed` has failed, and the fourth
   rolls back. With no service manager, a failed start is a person opening
   the program again; after a rollback the program starts the restored
   version and exits. The start the old process launches at the restart is
   the first.
3. **No update while on probation.** The code waits for the next start not
   only when `.old` can't be removed, but also while the running version
   hasn't passed. So the check at start comes after `Passed`, which is
   called once the program answers its own `/healthz` (as built).
4. **The signature doesn't name the version.** `SHA256SUMS` lists files, so
   what ties a binary to its tag is the smoke test (the binary must report
   the version it was offered as). An old signed release republished under
   a new tag is refused only by that. Should the signed file also carry the
   version?
5. **A draft or pre-release at `/latest`** is an error today; "nothing to
   do" would also be defensible.
6. **Taking a version off the refused list.** `reconcile-checks update
   --forget`, as sion-backup has; no button yet. The list keeps the last 10.
7. **On Windows**, the staged file is `reconcile-checks.new.exe` (it is run
   for the smoke test, so `.exe` stays last), and a rename is retried on
   access denied as well as on a sharing violation.
