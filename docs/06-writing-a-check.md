# 06 — Writing a check

The **Write a check** screen ([03](03-the-local-app.md)), field by field, and
what happens after Print.

## The form

| Field | Default | Rules |
|---|---|---|
| **Account** | The only account, or the one used last | One of the accounts this computer prints for (Settings, [08](08-signing-in.md)) |
| **Check no.** | Proposed; see "Numbering" | The person looks at the paper and confirms or corrects |
| **Date** | Today | A date more than a week either side of today, or any date in the future (a post-dated check), is asked about again, not refused |
| **Pay to** | — | Completes from payees already paid, and says underneath whether the name is one the program knows; see "Payees" |
| **Amount** | — | `1234.5`, `1,234.50` and `$1234.50` are all `$1,234.50`. More than two decimals, zero or negative is refused; over the account's ceiling ([04](04-stock-and-layout.md)) is asked about a second time, with the amount in words. Shown in words underneath as it is typed, so a slipped digit is read before it is printed |
| **Memo** | The payee's last memo | Optional, but asked; the accountants need the *what for* ([07](07-the-image.md)) |
| **Stub note** | The payee's last stub note | Optional. Printed on both stubs: the detail the memo is too short for ([04](04-stock-and-layout.md)) |
| **Attachments** | None | Optional. Up to 10 images or PDFs that document the check, such as the invoice it pays; see "Attachments" |

A payee or memo too long for its line is refused with how many characters fit
([04](04-stock-and-layout.md)); the live preview has already shown it running
over.

Then one button, which says what it will do:

```
[ Print check 1043 to Payee A for $1,234.50 ]
```

**Nothing prints without that press.** Leaving the page, or closing it,
leaves nothing behind: nothing is written to the register until the check is
printed.

## Numbering

The number on the paper is the truth; the program's number is a proposal.

- **Proposed**: one more than the highest number known, taking the highest
  of what Reconcile reports for the account (its highest number and its last
  few, [09](09-reconcile-api.md)) and what the local register holds. Offline,
  the register alone. The last few numbers are shown beside the field, so a
  gap or a second checkbook is visible rather than hidden in one number.
- **Confirmed by the person**, who looks at the next check in the tray. A
  new box of stock, or checks written by hand from the same book, both break
  the sequence, and that is fine: any number may be typed.
- **Refused** if the register already has it on that account, printed or
  voided, or if Reconcile already has it ([09](09-reconcile-api.md)).

### Two computers, one stack

The rector prints from another computer, on the same accounts, from the same
stack of checks ([01](01-overview.md)). Each computer has its own register,
and neither knows what the other printed until Reconcile tells it. Three
things keep one number from being used twice:

1. **The paper.** There is one stack, so the next check in the tray is the
   next number whichever computer prints it. The confirmation at the tray is
   the guard that always works, online or not.
2. **Reconcile, before printing.** When online, the program asks Reconcile
   about the number before printing: already sent or voided by either
   computer, or already paid by the bank with no image (a check written by
   hand from the same book), and refuses it if so
   ([09](09-reconcile-api.md), "Asking about the number before printing").
3. **Sending at once.** A check is sent the moment it is confirmed printed,
   voids included, so the window in which the other computer can't see it
   is seconds, not days.

**Offline, it prints with a warning** (decided 2026-11-20): *"Check 1043
couldn't be checked against the other computer's checks: Reconcile can't be
reached just now. Make sure 1043 is the number on the paper in the tray.
Print it?"* Refusing to print would make the program useless exactly when it
should just work.

As built:

- The register is asked first, then Reconcile, then the questions, so that
  nobody answers questions about a check that won't print. A number
  Reconcile has is refused with what it holds: the check's payee, amount and
  day; a voided number; or what the bank paid and when.
- The warning is one of the form's questions, answered once for that
  number on that account. It is asked when Reconcile can't be reached,
  answers with anything but the number's state, or when this computer is
  signed out; the reason is in the sentence.
- An account not linked to Reconcile, or a program with no Reconcile, is not
  asked about and not warned: there is nothing to check against.
- Reconcile is given five seconds, for the proposal and for the press of
  Print alike.

A shared register (a file on a network share) was considered and rejected:
SQLite over a network share corrupts, and Reconcile is already the place
both computers reach.

### When Reconcile refuses the number after printing

An offline check sent later can still collide. Reconcile answers
([09](09-reconcile-api.md)):

- **Already there**, with the same details: a retry of a send whose answer
  was lost. Marked sent; nothing to do.
- **Number used** by another check: the two computers used one number, or a
  number was mistyped. The check is marked on the Checks screen with both
  checks side by side, and the person **corrects the number** to the one on
  the paper (the stub shows what was printed). The corrected check is sent
  again.
- **Amount differs**: the bank already paid a check with this number, for
  another amount. Almost always a mistyped number. The same correction.

## Payees

Names complete from Reconcile's payees as they are typed, so one plumber
doesn't become three spellings; then the register's, for payees only this
computer has paid; offline, or before signing in, the register's alone. The
matches are listed under the field.

A payee already in the register brings its last check with it: the amount,
memo and stub note are offered as defaults. A payee paid the same amount for
the same thing every week is a check of a few keystrokes; the date and number
still come fresh.

A payee neither list knows (Reconcile's matched without regard to case) is asked about once: *"Payee B Plumbing is new.
Keep it?"*, which catches a typo before it is printed on paper.

**A line under the field says which list knows the name**, as it is typed
(decided 2026-12-01). The matches under the field are a `<datalist>`, which
the browser draws exactly like its own memory of what was typed in other
forms, so a name offered there was no sign that the program knew it:

| The name is | The line says |
|---|---|
| In the register | *Paid before: $120.00 on November 3, check 1041.* Its amount, memo and stub note are offered, as above |
| One of Reconcile's payees, not yet paid from this computer | *One of Reconcile's payees.* |
| In neither | *New payee.* It is still asked about once on Print |

Either of the first two adds *"Address kept for envelopes"* when the
payee has one (below). The line is a hint, never a refusal; offline, or
before signing in, Reconcile's list isn't asked, and a name only Reconcile
knows shows as new, as the question on Print already treats it.

## Attachments

*Built, and sent to Reconcile ([09](09-reconcile-api.md), "Attachments").*
The paper that justifies a check (the invoice, the
quote, the receipt) is picked on this form and goes to Reconcile with the
check, so that whoever looks at the charge later sees the check and why it
was written ([07](07-the-image.md), "Attachments").

- **Up to 10 files**, each an image (PNG, JPEG, WebP, HEIC) or a PDF, of at
  most 20 MB. The type is judged by what is in the file, not by its name. An
  eleventh, a file of another kind or one too large is refused on the spot,
  in a sentence that says which and what to do.
- **Under the memo**: *Add files*, then a list of what was chosen with each
  name and size and a *Remove*, and a count, "3 of 10". The order of the
  list is the order they are sent in.
- **Kept as they are chosen.** Each file is uploaded to this computer's own
  program when it is picked and kept in a draft, so a form that comes back
  for a question or an error still has
  them, which a file field cannot do by itself. The list is drawn from what
  the program holds, not from what the browser remembers. **Print** sends
  the form and the draft's name, never the files.
- **Nothing is kept for a check that never prints.** A draft untouched for a
  day is deleted. Leaving the page leaves nothing in the register, as
  before.
- **At Print** the draft's files are kept with the check, beside its PDF and
  PNG, and are as much the register's as the image is. **Void and reprint**
  carries them to the new number, so they are not picked again.
- **The button says so**: "Print check 1043 to Payee A for $1,234.50, with 3
  files". The preview and the paper are unchanged; nothing about the files is
  drawn on the check.
- **Sent after the check.** The check is sent as it is today. Its files are
  sent when it has been taken, one at a time, in order, with the same
  waiting and trying again as the check ([09](09-reconcile-api.md),
  "Attachments"). A check is never held back, and never counted as unsent,
  for want of a file. The Checks screen says "3 files, 2 sent" beside a
  check and "N files waiting for Reconcile" above the list; a check's page
  lists each file with where it is (sent, waiting for the check, waiting for
  Reconcile, or not sent because the check is void), and says so when Reconcile
  refused one, in Reconcile's words. *Built.* The files themselves cannot yet be
  opened from the page; they are in the check's folder.
- **Needs the page's script.** Every other step of this form is a plain
  post; a file field cannot be kept across a form that comes back, so the
  files are sent by the script as they are chosen. With the script off, the
  list is shown and nothing can be added.
- **File names are the person's, and untrusted**: shown as text, never as
  markup, and never used to build a path on this computer.

## After it prints

The page follows the job ([05](05-printing.md)) and then asks:

```
Printed on tray 1.  Did it print correctly?
[ Yes ]   [ No — void it and reprint on 1044 ]
```

Two things can happen before that question, and both leave the register
telling the truth:

- **The printer refuses the job, or can't be reached, before it is sent**
  (a tray it doesn't have, an option it won't honour, the printer off):
  nothing printed, so the number is given back and the form stays as typed,
  with the printer's reason.
- **The printer stops answering after the job was sent**: it may or may not
  have printed. The check stays in the register, and the page says to look
  at the tray, then asks the same question.

The page follows the job by reloading itself every two seconds, until the
printer says it is done or two minutes have passed. The page's script does
the same without the reloads. Either way the question is there from the
start: the person's eye is the check.

- **Yes**: the check is final. Its image is sent to Reconcile at once, or
  saved to send later ([07](07-the-image.md)). Then the envelope is
  offered (below); either way, **Next check** clears the form for the next
  check, keeping the account and proposing the next number.
- **No**: void and reprint, below.

## The envelope

Most checks are mailed, so straight after **Yes** the page offers the
envelope for the check just printed (decided 2026-12-01). It is offered,
never assumed: **Next check** skips it, and nothing about a check waits on
it. The check has already been sent to Reconcile when the offer appears.

There is one envelope, the **#10** (9½ × 4⅛ in), with the return address
already printed on it ([04](04-stock-and-layout.md), "The envelope"). Another
size is added when another envelope is bought, not before.

```
┌─────────────────────────────────────────┬────────────────────────────────────────┐
│ Check 1043 printed, and sent.           │  ┌──────────────────────────────────┐  │
│                                         │  │                                  │  │
│ Envelope for Payee A?                   │  │              Payee A             │  │
│ ┌─────────────────────────────────────┐ │  │              100 Main St         │  │
│ │ Payee A                             │ │  │              Town ST 00000       │  │
│ │ 100 Main St                         │ │  └──────────────────────────────────┘  │
│ │ Town ST 00000                       │ │      what will be printed, live        │
│ └─────────────────────────────────────┘ │                                        │
│ Return address: [ None ▾ ]              │   ┌─ tray 1 ──────────┐                │
│                                         │   │  ▭ face up,       │  how to put    │
│ Take the checks out of tray 1 and put   │   │    flap …         │  it in         │
│ in one #10 envelope.                    │   └───────────────────┘                │
│                                         │                                        │
│ [ Print envelope ]   [ Next check ]     │                                        │
└─────────────────────────────────────────┴────────────────────────────────────────┘
```

- **Name** and **Address** (decided 2026-12-02, one shape for every
  envelope): the name is the payee's, as the address kept for them last
  printed it; the address is the lines below it, up to four, kept from last
  time or empty the first. Each line must fit the envelope's address block;
  one that doesn't is refused with how many characters fit, as a long
  payee is.
- **Return address**, a menu: *None (the envelope has it printed)*, then
  each of the computer's return addresses by its label (Settings,
  [03](03-the-local-app.md)). It starts on the default, which is none unless
  one was made the default. The envelopes in use have it printed already;
  the menu is for a plain one. With no return address saved there is no
  menu, only a line saying where to add one. One removed since the page was
  drawn is refused with "That return address was removed. Choose another."
  and nothing is printed.
- **What will be printed**: a live preview of the envelope, drawn by the
  same code as the PDF, as the check's preview is ([02](02-architecture.md),
  "Rendering"). It shows only what the program will put on the envelope: a
  return address printed on the envelope beforehand is not drawn, because
  the program doesn't know it; with one chosen, that one is drawn.
- **How to put it in**: a picture of tray 1 with an envelope in it: which
  side faces up, where the flap is, which edge goes in first. It is drawn
  for the printer's envelope feed ([05](05-printing.md), "The envelope
  job"), one picture for each feed the setting offers. A printer that
  hasn't said is given the M612's, as it is given the M612's feed for
  checks.

**Tray 1 is the checks' tray**, and the printer has no envelope feeder. So
the stop between the check and the envelope is when the checks come out and
one envelope goes in. **The printer doesn't check what is in the tray**: it
prints an envelope job on whatever is there, a check included
([05](05-printing.md), "The envelope job"). So the person is the guard, and
the page asks rather than tells:

- **Print envelope** works only once a box is ticked: *"The checks are out
  of tray 1, and one envelope is in."* It is unticked every time the step
  is shown, including for **Print it again**, which needs a fresh envelope
  in the tray too.
- After the envelope prints: *"Put the checks back in tray 1."*
- The next check's page, after an envelope, says the same above its Print
  button: *"An envelope was printed last. Are the checks back in tray 1?"*,
  beside the checks' own feed. A check printed on an envelope is a misprint
  like a jam, voided and reprinted, but it costs a number.

**Print envelope** keeps the address for the payee (below), then sends the
job and follows it as a check's is, without the question: an envelope that
came out wrong is printed again with **Print it again**, at the cost of an
envelope. Nothing about the envelope is written to the check's row in the
register or sent to Reconcile, and the check's image is unchanged.

The envelope can also be printed later, from a printed check's page on the
Checks screen: **Print envelope**, the same step. A void check offers none.

## An envelope without a check

**Print an envelope**, in the menu (decided 2026-12-02), is the same page
with no check behind it: a letter, a donor, or a payee written to without
paying them. It opens blank, the picture a blank envelope.

- **Name** completes from the payees as **Pay to** does, and says the same
  line under it once the name is one the program knows. Choosing a name
  with an address kept brings the name as it was last printed and that
  address, into an Address box left empty.
- **The account**, chosen only when this computer prints for more than one:
  its printer. The one used
  last is the default, as on the form. Changing it opens the page on that
  account with what was typed.
- The return-address menu (kept when the account is changed), the tray box, the picture of the tray and **Print
  it again** are the envelope step's. The job is named *Envelope*, with no
  number, and is followed at its own address.
- **The address is kept under the name**, a payee or not, so the next
  envelope to the same name, however it is typed, starts with it.

## Void and reprint

A jam or a misaligned print is voided, and the same check goes out on the
next number.

1. Check 1043 is marked void in the register, with a reason ("jam",
   "misaligned", or anything typed).
2. It is sent to Reconcile and then voided there, so the number is accounted
   for on both computers and never waits as outstanding
   ([09](09-reconcile-api.md)).
3. The form is filled again with the same payee, amount, memo and stub note
   on 1044, and the person confirms 1044 is the next check in the tray.
4. **The paper gets "VOID" written across it and is kept.**

## Voiding a check later

From the Checks screen: a check lost in the mail, written in error, or never
cashed. It is marked void in the register and in Reconcile, where it leaves
the checks outstanding. Reconcile refuses to void a check that has already
cleared, and the page says so. Stopping payment is between the person and
the bank; the program only records it.

A check printed is never deleted from the register, and its number is never reused.

## The register

One row per check printed, in SQLite ([02](02-architecture.md)):

| Column | |
|---|---|
| account | This computer's **local key** for the account, never Reconcile's id (below) |
| number | Unique per account |
| written on | The date on the check, as text, `YYYY-MM-DD`: a date, not a moment |
| payee, amount (cents), memo, stub note | As printed |
| state | `printing` from the press of Print until "Did it print correctly?" is answered, then `printed` or `void` |
| created at | The press of Print, Unix milliseconds |
| printed at | "Yes, it printed correctly", Unix milliseconds |
| voided at, void reason | Empty unless voided |
| reprint of | The number this check replaced, after a void |
| sent at, void sent at | Empty until Reconcile has it |
| Reconcile's check id and url | From Reconcile's answer |
| send attempts, next try | For sending again with growing waits |
| Reconcile's last refusal, and the other check's details | Shown on the Checks screen, side by side |

**Every column exists from the first version**, before Reconcile is reached
([09](09-reconcile-api.md)), because the register on both computers will
already hold real checks by then, and a register that must be rewritten
when Reconcile arrives is one that can lose a check.

**Accounts by a local key.** Checks are printed before this computer has
ever signed in to Reconcile, so the register and the `checks/<account>/`
folders name an account by a short key this computer gave it ("checking-a"),
and Settings maps each key to Reconcile's id once signed in. Nothing is
renamed when that happens.

**A check is never deleted from the register**, with one exception: a
check that never reached the printer. If its PDF and image can't be saved,
or the printer refuses the job outright or can't be reached, the number is
given back, since no paper carries it.

**A check left `printing`** (the program closed or crashed before the
question was answered) is asked about again when the program next opens. An
update never restarts the program while a check is `printing`
([10](10-install-update-and-releases.md)).

The register is what refuses a number twice on this computer, what is sent
from, and what the Checks screen shows. It is not the books: Reconcile is.


### Payee addresses

The addresses for envelopes, in a second table in the same register
(decided 2026-12-01): one row per payee, written each time an envelope is
printed with an address, so the address last printed is the one offered
next. An envelope with a check keeps it under the check's payee; one
without, under its name, so that a name that is not a payee has an
address too.

| Column | |
|---|---|
| key | The payee's name folded for case and spaces, so "Payee A" and "payee  a" are one payee, as Reconcile's matching treats them |
| payee | The name as last printed |
| address | The address block as last printed, the name first, up to five lines |
| updated at | Unix milliseconds |

Saving is one statement (`INSERT … ON CONFLICT DO UPDATE`). **Kept across
accounts**: a payee paid from two accounts has one address. **Kept on this
computer only**: Reconcile keeps no addresses, so the other computer has
its own, and nothing here is sent to Reconcile or drawn on a check's image.
An address is also saved or forgotten from the payee's page on **Payees**
(below), without printing; a saved one is refused as an envelope would
refuse it, so that what is kept is what will print.

### The Payees screen

**Payees**, in the menu (decided 2026-12-02), is everyone this computer
knows by name, in one list, one row a payee however the name was typed:

- **the payees paid from here**, from the register, each with its last
  check;
- **the names with an address kept**, a payee or not: a donor written to
  with **Print an envelope** is on the list from then on, until the
  address is forgotten;
- **and, for a search, Reconcile's** on the account chosen (the one used
  last by default), after the others and marked as Reconcile's. Reconcile
  answers a search, never a whole list, and holds no addresses
  ([09](09-reconcile-api.md)), so it adds names only.

The newest first: a check printed or an address kept, whichever is later. A
search matches part of a name or of an address. At most 200 rows; the
search finds the rest.

Each row has **Print envelope**, which opens **Print an envelope** filled in
with the name and the kept address. The name opens the payee's page: the
address to edit (**Save address**), **Forget the address**, and the last
checks to them, each linked to its page. Forgetting an address changes
nothing in the register: a payee paid from here stays on the list,
without one.

**Name** on **Print an envelope** completes from the names with an address
kept as well as from the payees, so that a donor is found as a payee is.

## Open questions

1. **Attachments on a check that is voided.** *Decided in the first build:*
   a void check's files are not sent. Voided after it was sent, its files
   are in Reconcile already; voided before (a jam), the check goes with
   "VOID" across it to explain the skipped number, and the invoice belongs
   to the reprint, which carries the files to the new number.
2. **Attaching after printing**, from the Checks screen, for the invoice that
   arrives later. Left out of the first version; it needs Reconcile to take a
   file for a check that was sent long ago, which the design already needs.
3. **The limits.** 10 files, 20 MB each and a total cap on a draft (about
   100 MB, assumed) are this program's. Reconcile's own may differ; its
   answer wins ([09](09-reconcile-api.md), "Attachments").
