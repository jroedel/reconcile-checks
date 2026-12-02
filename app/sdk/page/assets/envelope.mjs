// The envelope step, live (docs/06-writing-a-check.md, "The envelope"): the
// picture of what will be printed drawn again a moment after the address or
// the return-address box changes, with the sentence saying what doesn't fit.
//
// The page works without it: the picture is drawn for what the page came
// with, and Print envelope says what doesn't fit. Everything shown here is
// asked of the server, from the code that prints.
import { debounce } from "./form.mjs";

const form = document.getElementById("envelope");
const img = document.getElementById("envelope-preview");
const problem = document.getElementById("preview-problem");

if (form && img) {
  let shown = null; // the picture's object URL, to let go of when replaced
  let drawing = 0;

  async function redraw() {
    const q = new URLSearchParams({ account: form.dataset.account, address: form.elements.address.value });
    if (form.elements.return?.checked) q.set("return", "1");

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
  form.elements.address.addEventListener("input", soon);
  form.elements.return?.addEventListener("change", soon);
}
