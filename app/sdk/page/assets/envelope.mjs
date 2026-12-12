// The envelope page, live (docs/06-writing-a-check.md, "The envelope"): the
// picture of what will be printed drawn again a moment after the name, the
// address or the return address chosen changes, with the sentence saying what
// doesn't fit. On its own (data-alone), the name also completes from the
// payees, says whether the program knows it, and brings the address kept
// for it into an address box left empty; and another account is opened
// with what was typed so far.
//
// The page works without it: the picture is drawn for what the page came
// with, and Print envelope says what doesn't fit. Everything shown here is
// asked of the server, from the code that prints.
import { debounce } from "./form.mjs";

const form = document.getElementById("envelope");
const img = document.getElementById("envelope-preview");
const problem = document.getElementById("preview-problem");

if (form && img) {
  const name = form.elements.name;
  const address = form.elements.address;
  const account = () => form.elements.account?.value || form.dataset.account;
  const ask = async (path) => (await fetch(path, { headers: { Accept: "application/json" } })).json();

  let shown = null; // the picture's object URL, to let go of when replaced
  let drawing = 0;

  async function redraw() {
    const to = [name.value, address.value].join("\n");
    const q = new URLSearchParams({ account: account(), address: to });
    if (form.elements.return?.value) q.set("return", form.elements.return.value);

    const mine = ++drawing;
    img.classList.add("stale");

    const r = await fetch(`/envelope.png?${q}`);
    if (mine !== drawing) return; // a later change is already being drawn

    if (r.ok) {
      const next = URL.createObjectURL(await r.blob());
      img.src = next;
      if (shown) URL.revokeObjectURL(shown);
      shown = next;
      img.classList.remove("stale");
      if (problem) problem.hidden = true;
    } else if (problem) {
      problem.textContent = await r.text();
      problem.hidden = false;
    }
  }

  const soon = debounce(() => redraw().catch(() => {}), 250);
  name.addEventListener("input", soon);
  address.addEventListener("input", soon);
  form.elements.return?.addEventListener("change", soon);

  if (form.dataset.alone) {
    const list = document.getElementById("payees");
    const known = document.getElementById("payee-known");
    let filled = ""; // the address this script put in, which a new name may replace
    let asked = 0;

    // The payees as the name is typed, and whether it is one the program
    // knows: shown only once it is, since every name is new until its last
    // letter.
    async function complete() {
      const mine = ++asked;
      const q = new URLSearchParams({ account: account(), q: name.value, addresses: "1" });
      const [j, k] = await Promise.all([ask(`/write/payees?${q}`), ask(`/write/defaults?${new URLSearchParams({ account: account(), payee: name.value })}`)]);
      if (mine !== asked) return;

      list?.replaceChildren(...j.payees.map((n) => Object.assign(document.createElement("option"), { value: n })));
      if (known) known.textContent = k.new ? "" : k.known;
    }

    // A name chosen, or typed and left: the name as it was last printed
    // ("payee a plumbing" is Payee A Plumbing), and its kept address, into
    // a box left empty or holding the last one this script filled.
    async function bringAddress() {
      const j = await ask(`/write/address?${new URLSearchParams({ payee: name.value })}`);
      if (!j.kept) return;

      name.value = j.name;
      if (address.value.trim() === "" || address.value === filled) address.value = filled = j.address.join("\n");
      soon();
    }

    name.addEventListener("input", debounce(() => complete().catch(() => {}), 200));
    name.addEventListener("change", () => bringAddress().catch(() => {}));

    // Another account has another printer: open the
    // page on it, with what was typed.
    form.elements.account?.addEventListener?.("change", () => {
      const q = new URLSearchParams({ account: account(), payee: name.value, address: address.value });
      if (form.elements.return?.value) q.set("return", form.elements.return.value);
      location.assign(`/envelope?${q}`);
    });
  }
}
