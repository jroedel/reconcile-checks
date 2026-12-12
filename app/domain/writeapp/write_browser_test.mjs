// Writing a check in a real Chrome against the real program: `make
// test-browser`.
//
// What only a browser can say: that the page's script runs under the header
// policy (a blocked script looks, to everything but a browser, like a page
// that works); that the preview, the amount in words and the Print button
// follow the typing; that the line under Pay to says whether the payee is
// known; that choosing a payee already paid offers its last
// check; that the envelope after it is drawn as it is typed and printed as
// an envelope, and one printed on its own from the menu; that the Payees
// screen lists the payee with the address kept; and that the whole of writing, printing and confirming works
// with the script in the page. The printer is a folder (scripts/testserver.mjs).
//
// Set SCREENSHOTS to a directory to keep pictures of the form.
import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { launch, skip, stage } from "../../../scripts/browser.mjs";
import { sessionCookie, startServer } from "../../../scripts/testserver.mjs";

let server, browser, page;

const today = new Date().toLocaleDateString("en-CA"); // YYYY-MM-DD, here

before(async () => {
  if (skip()) return;

  server = await startServer("write");

  stage("starting Chrome");
  browser = await launch();
  page = await browser.page();
  await page.setCookie(sessionCookie(server.base, server.cookieName, server.cookie));
  stage("ready");
}, { timeout: 300_000 });

after(async () => {
  await browser?.close();
  server?.stop();
});

const fill = async (id, text) => {
  await page.evaluate(`(() => { const e = document.getElementById(${JSON.stringify(id)}); e.focus(); e.select?.(); })()`);
  await page.type(text);
};

const shot = async (name) => {
  if (process.env.SCREENSHOTS) writeFileSync(join(process.env.SCREENSHOTS, name), await page.screenshot());
};

test("the preview, the words and the button follow the typing", { skip: skip() }, async () => {
  await page.goto(`${server.base}/`);
  await page.waitFor(`document.getElementById("write")`);

  await fill("number", "1043");
  await fill("payee", "Payee A Plumbing");
  await fill("amount", "1234.5");
  await fill("memo", "Kitchen drain repair");

  await page.waitFor(`document.getElementById("print").textContent === "Print check 1043 to Payee A Plumbing for $1,234.50"`);
  await page.waitFor(`document.getElementById("words").textContent === "One thousand two hundred thirty-four and 50/100"`);
  await page.waitFor(`document.getElementById("preview").src.startsWith("blob:") && !document.getElementById("preview").classList.contains("stale")`);

  await shot("write.png");

  // Too much to fit: the preview says so, beside the check.
  await fill("payee", "Payee with a very long name ".repeat(8));
  const said = await page.waitFor(`!document.getElementById("preview-problem").hidden && document.getElementById("preview-problem").textContent`);
  assert.match(said, /too long to print/);

  // An amount that isn't one: said under the amount.
  await fill("amount", "12.345");
  await page.waitFor(`document.getElementById("amount").getAttribute("aria-invalid") === "true"`);

  // Chrome logs each refused preview as an error of its own; those two are
  // the ones asked for above, and nothing else may be there.
  const others = page.errors.filter((e) => !/status of 422/.test(e));
  assert.deepEqual(others, [], "the page logged errors");
  page.errors.length = 0;
});

test("a check is written, printed and confirmed, with the script in the page", { skip: skip() }, async () => {
  await page.goto(`${server.base}/`);
  await page.waitFor(`document.getElementById("write")`);

  // A refused preview the test before asked for can still be answered
  // after that test cleared the log, and Chrome logs it then. This page is
  // a new one, which nothing of the last can reach, so the log starts here.
  page.errors.length = 0;

  await fill("number", "1043");
  await page.evaluate(`document.getElementById("date").value = ${JSON.stringify(today)}`);
  await fill("payee", "Payee A Plumbing");
  await fill("amount", "1234.50");
  await fill("memo", "Kitchen drain repair");
  await fill("stub_note", "Invoice 8812");
  await page.waitFor(`document.getElementById("print").textContent.startsWith("Print check 1043")`);

  // Left, a name neither list knows says so under the field.
  await page.waitFor(`document.getElementById("payee-known").textContent === "New payee."`);

  stage("pressing Print");
  await page.click("#print");

  // A payee never paid is asked about once.
  await page.waitFor(`document.body.textContent.includes("Payee A Plumbing is new. Keep it?")`);
  await page.click(".notice button[type=submit]");

  await page.waitFor(`location.pathname === "/checks/checking-a/1043/printing"`);
  await page.waitFor(`document.getElementById("job-status")?.textContent.includes("has printed it")`);

  const jobs = readdirSync(server.printer).filter((f) => f.endsWith(".json"));
  assert.equal(jobs.length, 1, `the printer has ${jobs}`);
  const job = JSON.parse(readFileSync(join(server.printer, jobs[0]), "utf8"));
  assert.equal(job.Name, "Check 1043");
  assert.equal(job.Source, "tray-1");
  assert.equal(job.Scaling, "none");

  stage("saying yes");
  await page.click("form[action$='/printed'] button");
  await page.waitFor(`location.pathname === "/checks/checking-a/1043/envelope"`);
  await page.waitFor(`document.body.textContent.includes("Check 1043 printed.")`);

  // Yes offers the envelope: its picture follows the address as it is
  // typed, and it prints, as an envelope, once the tray box is ticked.
  stage("the envelope");
  await page.waitFor(`document.getElementById("name").value === "Payee A Plumbing"`);
  await page.waitFor(`document.querySelector("#tray-picture svg")`);
  await fill("address", "Attn: Accounts\n100 Main St\nTown, ST 00000");
  await page.waitFor(`document.getElementById("envelope-preview").src.startsWith("blob:") && !document.getElementById("envelope-preview").classList.contains("stale")`);

  await shot("envelope.png");

  await page.click("input[name=tray]");
  await page.click("#print-envelope");
  await page.waitFor(`document.body.textContent.includes("Put the checks back in tray-1.")`);

  const all = readdirSync(server.printer).filter((f) => f.endsWith(".json")).sort();
  assert.equal(all.length, 2, `the printer has ${all}`);
  const envelope = JSON.parse(readFileSync(join(server.printer, all[1]), "utf8"));
  assert.equal(envelope.Name, "Envelope for check 1043");
  assert.equal(envelope.Media, "na_number-10_4.125x9.5in");
  assert.equal(envelope.Type, "envelope");
  assert.equal(envelope.Source, "tray-1");

  // Next check asks whether the checks are back, on the next number.
  await page.click("#next");
  await page.waitFor(`document.getElementById("envelope-last")?.textContent.includes("Are the checks back in tray-1?")`);
  assert.equal(await page.evaluate(`document.getElementById("number").value`), "1044");

  // An envelope without a check, from the menu: the payee chosen by name
  // brings the address kept a moment ago.
  stage("an envelope on its own");
  await page.evaluate(`location.assign(document.querySelector('a[href="/envelope"]').href)`);
  await page.waitFor(`location.pathname === "/envelope" && document.getElementById("name")`);
  await fill("name", "payee a plumbing");
  await page.waitFor(`document.getElementById("payee-known").textContent.includes("Address kept for envelopes.")`);
  await page.evaluate(`document.getElementById("address").focus()`); // leaving the name is its change
  await page.waitFor(`document.getElementById("address").value === "Attn: Accounts\\n100 Main St\\nTown, ST 00000"`);
  await page.waitFor(`document.getElementById("name").value === "Payee A Plumbing"`); // as last printed
  await page.waitFor(`document.getElementById("envelope-preview").src.startsWith("blob:") && !document.getElementById("envelope-preview").classList.contains("stale")`);
  await shot("envelope-alone.png");

  await page.click("input[name=tray]");
  await page.click("#print-envelope");
  await page.waitFor(`document.getElementById("another")`);

  const three = readdirSync(server.printer).filter((f) => f.endsWith(".json")).sort();
  assert.equal(three.length, 3, `the printer has ${three}`);
  const alone = JSON.parse(readFileSync(join(server.printer, three[2]), "utf8"));
  assert.equal(alone.Name, "Envelope");
  assert.equal(alone.Type, "envelope");

  // Payees, from the menu: the payee with their address, and Print
  // envelope to them opens the envelope already filled in.
  stage("payees");
  await page.evaluate(`location.assign(document.querySelector('a[href="/payees"]').href)`);
  await page.waitFor(`location.pathname === "/payees" && document.querySelector("table.register")`);
  await page.waitFor(`document.body.textContent.includes("Attn: Accounts, 100 Main St, Town, ST 00000")`);
  await shot("payees.png");
  await page.evaluate(`location.assign([...document.querySelectorAll("a")].find((a) => a.textContent === "Print envelope" && a.href.includes("Plumbing")).href)`);
  await page.waitFor(`location.pathname === "/envelope" && document.getElementById("name")?.value === "Payee A Plumbing"`);
  assert.equal(await page.evaluate(`document.getElementById("address").value`), "Attn: Accounts\n100 Main St\nTown, ST 00000");

  // Back to the form.
  await page.evaluate(`location.assign(document.querySelector("a.button.quiet").href)`);
  await page.waitFor(`document.getElementById("payee")`);

  // The same payee again: as it is typed, the line says it was paid
  // before; left, its last check is offered.
  await fill("payee", "Payee A Plumbing");
  await page.waitFor(`/^Paid before: \\$1,234\\.50 on .*, check 1043\\. Address kept for envelopes\\.$/.test(document.getElementById("payee-known").textContent)`);
  await page.evaluate(`document.getElementById("amount").focus()`); // leaving the payee is its change
  await page.waitFor(`document.getElementById("memo").value === "Kitchen drain repair"`);
  assert.equal(await page.evaluate(`document.getElementById("amount").value`), "1,234.50");
  assert.equal(await page.evaluate(`document.getElementById("stub_note").value`), "Invoice 8812");
  await page.waitFor(`document.getElementById("print").textContent === "Print check 1044 to Payee A Plumbing for $1,234.50"`);

  // The preview is drawn again with what was filled in: wait for the drawing
  // asked for last, then for its picture to be the one shown.
  await page.waitFor(`(() => {
    const img = document.getElementById("preview");
    return img.src.startsWith("blob:") && !img.classList.contains("stale") && img.complete && img.naturalWidth > 0;
  })()`);

  // The picture has ink where the payee goes: more dark pixels than the
  // blank form's stock alone.
  const ink = await page.evaluate(`(() => {
    const img = document.getElementById("preview");
    const c = document.createElement("canvas");
    c.width = img.naturalWidth; c.height = img.naturalHeight;
    const g = c.getContext("2d");
    g.drawImage(img, 0, 0);
    const d = g.getImageData(0, Math.round(c.height * 0.3), Math.round(c.width * 0.6), Math.round(c.height * 0.15)).data;
    let n = 0;
    for (let i = 0; i < d.length; i += 4) if (d[i] < 100) n++;
    return n;
  })()`);
  assert.ok(ink > 200, `the preview's payee line has ${ink} dark pixels: it was not drawn again with the payee`);

  await shot("write-again.png");

  assert.deepEqual(page.errors, [], "the page logged errors");
});

test("files are picked, kept across an error, removed, and refused when they are not files", { skip: skip() }, async () => {
  await page.goto(`${server.base}/`);
  await page.waitFor(`document.getElementById("attachment-add") && !document.getElementById("attachment-add").hidden`);
  page.errors.length = 0;

  // Invented files; one is named as markup, to be shown as text.
  const dir = mkdtempSync(join(tmpdir(), "attach-"));
  const pdf = join(dir, "Invoice 8812.pdf");
  const png = join(dir, "<b>receipt.png");
  const fake = join(dir, "notes.pdf");
  writeFileSync(pdf, "%PDF-1.4\n% an invented invoice\n%%EOF\n");
  writeFileSync(png, Buffer.concat([Buffer.from("\x89PNG\r\n\x1a\n", "latin1"), Buffer.alloc(40)]));
  writeFileSync(fake, "MZ this is a program, not a pdf");

  await fill("number", "1050");
  // A payee never paid: one already paid would offer its last check's
  // amount when left, and that answer can land in the middle of typing.
  await fill("payee", "Payee C Roofing");
  await fill("amount", "10");

  await page.waitFor(`document.getElementById("print").textContent === "Print check 1050 to Payee C Roofing for $10.00"`);

  await page.setFiles("#attachment-input", [pdf, png]);
  await page.waitFor(`document.querySelectorAll("#attachment-list li").length === 2`);
  assert.equal(await page.evaluate(`document.getElementById("attachment-count").textContent`), "2 of 10");
  await page.waitFor(`document.getElementById("print").textContent === "Print check 1050 to Payee C Roofing for $10.00, with 2 files"`);

  // The name is text: no element came of the markup in it.
  assert.equal(await page.evaluate(`document.querySelectorAll("#attachment-list b").length`), 0);
  assert.equal(await page.evaluate(`document.querySelectorAll("#attachment-list .file-name")[1].textContent`), "<b>receipt.png");

  // A file that is not what its name says is refused, in a sentence, and
  // the list is as it was.
  await page.setFiles("#attachment-input", [fake]);
  await page.waitFor(`!document.getElementById("attachment-problem").hidden`);
  assert.match(await page.evaluate(`document.getElementById("attachment-problem").textContent`), /notes\.pdf: .*neither, whatever its name says/);
  assert.equal(await page.evaluate(`document.querySelectorAll("#attachment-list li").length`), 2);

  await shot("write-attachments.png");

  // Remove the first; the button follows.
  await page.click("#attachment-list li button");
  await page.waitFor(`document.querySelectorAll("#attachment-list li").length === 1`);
  await page.waitFor(`document.getElementById("print").textContent.endsWith(", with 1 file")`);

  // The form back for an error still has its file: nothing about a file
  // field survives a reload by itself.
  await fill("amount", "10.555");
  await page.click("#print");
  await page.waitFor(`document.body.textContent.includes("Amount") && document.querySelectorAll("#attachment-list li").length === 1`);
  assert.equal(await page.evaluate(`document.querySelector("#attachment-list .file-name").textContent`), "<b>receipt.png");

  const others = page.errors.filter((e) => !/status of 42[02]/.test(e));
  assert.deepEqual(others, [], "the page logged errors");
});

test("a return address is added in Settings, chosen on the envelope step, and drawn", { skip: skip() }, async () => {
  await page.goto(`${server.base}/settings/return-addresses/new`);
  await page.waitFor(`document.getElementById("lines")`);
  page.errors.length = 0;

  await fill("lines", "Organization A\n1 Example Rd.\nTown, ST 00000");
  await page.evaluate(`document.querySelector("input[name=make_default]").click()`);
  await page.click("form[action=\"/settings/return-addresses\"] button[type=submit]");

  await page.waitFor(`location.pathname === "/settings" && document.body.textContent.includes("Envelopes start with this one.")`);

  // The envelope step starts on the default, and the picture follows a change.
  await page.goto(`${server.base}/envelope`);
  await page.waitFor(`document.getElementById("return")`);
  assert.equal(await page.evaluate(`document.getElementById("return").value`), "organization-a");
  await page.waitFor(`document.getElementById("envelope-preview").src.startsWith("blob:") || document.getElementById("envelope-preview").complete`);

  await fill("name", "Payee A Plumbing");
  await fill("address", "100 Main St");
  await page.waitFor(`document.getElementById("envelope-preview").src.startsWith("blob:") && !document.getElementById("envelope-preview").classList.contains("stale")`);

  const drawn = await page.evaluate(`document.getElementById("envelope-preview").src`);
  await page.evaluate(`(() => { const s = document.getElementById("return"); s.value = ""; s.dispatchEvent(new Event("change", { bubbles: true })); })()`);
  await page.waitFor(`(() => { const i = document.getElementById("envelope-preview"); return i.src !== ${JSON.stringify(drawn)} && i.src.startsWith("blob:") && !i.classList.contains("stale"); })()`);

  assert.deepEqual(page.errors, [], "the page logged errors");
});
