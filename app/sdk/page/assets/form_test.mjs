// make test-js: the form's pure parts, under Node's own test runner.
import { test } from "node:test";
import assert from "node:assert/strict";

import { countText, debounce, fillEmpty, previewQuery, removeRequest, summary, uploadRequest } from "./form.mjs";

test("the preview's address has the fields typed, and only those", () => {
  const q = previewQuery({ account: "checking-a", number: "1043", payee: "Payee A & Sons", amount: "", stub_note: "line 1\nline 2" });
  const p = new URLSearchParams(q);

  assert.equal(p.get("account"), "checking-a");
  assert.equal(p.get("payee"), "Payee A & Sons");
  assert.equal(p.get("note"), "line 1\nline 2");
  assert.equal(p.has("amount"), false);
  assert.equal(p.has("stub_note"), false);
});

test("the button says what it will print, once it knows", () => {
  assert.equal(summary({ number: "1043", payee: " Payee A " }, "$1,234.50"), "Print check 1043 to Payee A for $1,234.50");
  assert.equal(summary({ number: "1043", payee: "Payee A" }, ""), "Print check");
  assert.equal(summary({ number: "", payee: "Payee A" }, "$1.00"), "Print check");
  assert.equal(summary({ number: "10a", payee: "Payee A" }, "$1.00"), "Print check");
  assert.equal(summary({ number: "1043", payee: "  " }, "$1.00"), "Print check");
});

test("a payee's last check fills what is empty, and nothing typed", () => {
  const last = { found: true, amount: "125.00", memo: "Cleaning", stub_note: "Weekly" };

  assert.deepEqual(fillEmpty({ amount: "", memo: "", stub_note: "" }, last), { amount: "125.00", memo: "Cleaning", stub_note: "Weekly" });
  assert.deepEqual(fillEmpty({ amount: "90", memo: " ", stub_note: "Mine" }, last), { memo: "Cleaning" });
  assert.deepEqual(fillEmpty({ amount: "" }, { found: false, amount: "1.00" }), {});
});

test("debounce waits for a pause", async () => {
  let calls = 0;
  const f = debounce(() => calls++, 20);

  f();
  f();
  f();
  await new Promise((done) => setTimeout(done, 60));

  assert.equal(calls, 1);
});

test("the button says how many files go with the check", () => {
  const f = { number: "1043", payee: "Payee A" };
  assert.equal(summary(f, "$1.00", 0), "Print check 1043 to Payee A for $1.00");
  assert.equal(summary(f, "$1.00", 1), "Print check 1043 to Payee A for $1.00, with 1 file");
  assert.equal(summary(f, "$1.00", 3), "Print check 1043 to Payee A for $1.00, with 3 files");
  assert.equal(summary({ number: "", payee: "x" }, "$1.00", 3), "Print check");
});

test("a file is sent as the body, its name encoded, with the form's token", () => {
  const file = { name: "Invoice #8812 / März.pdf" };
  const [path, options] = uploadRequest("0123abcd", file, "tok");

  assert.equal(path, "/write/drafts/0123abcd/files");
  assert.equal(options.method, "POST");
  assert.equal(options.body, file);
  assert.equal(options.headers["X-Form-Token"], "tok");
  assert.equal(decodeURIComponent(options.headers["X-File-Name"]), file.name);
  assert.doesNotMatch(options.headers["X-File-Name"], /[\s\/#]/);
});

test("removing a file names its place, and the count reads as it does on the page", () => {
  const [path, options] = removeRequest("0123abcd", "2", "tok");
  assert.equal(path, "/write/drafts/0123abcd/files/2/remove");
  assert.equal(options.headers["X-Form-Token"], "tok");
  assert.equal(countText(3, 10), "3 of 10");
});
