// The files picked on the Write a check form (docs/06, "Attachments").
//
// Each file is sent to the program when it is chosen, one to a request, and
// the list under the memo is drawn from what the program answers with: so
// what the page shows is what the program holds, and a form that comes back
// for a question or an error shows the same list. The form posts only the
// draft's name. The program judges every file (type, size, count); this
// script only sends them and says what it answers.
//
// A file's name is the person's and is put on the page as text, never as
// markup.

import { countText, removeRequest, uploadRequest } from "./form.mjs";

const form = document.getElementById("write");
const box = document.getElementById("attachments");

if (form && box) {
  const list = document.getElementById("attachment-list");
  const count = document.getElementById("attachment-count");
  const input = document.getElementById("attachment-input");
  const add = document.getElementById("attachment-add");
  const problem = document.getElementById("attachment-problem");
  const max = Number(box.dataset.max);
  const draft = () => form.elements.draft.value;
  const token = () => form.elements.form_token.value;

  const say = (text) => {
    problem.textContent = text;
    problem.hidden = text === "";
  };

  function draw(files) {
    list.replaceChildren(
      ...files.map((f) => {
        const li = document.createElement("li");
        li.dataset.position = f.position;

        const name = document.createElement("span");
        name.className = "file-name";
        name.textContent = f.name;

        const size = document.createElement("span");
        size.className = "hint";
        size.textContent = f.size;

        const remove = document.createElement("button");
        remove.type = "button";
        remove.className = "link";
        remove.dataset.remove = f.position;
        remove.textContent = "Remove";

        li.append(name, " ", size, " ", remove);
        return li;
      }),
    );

    count.textContent = countText(files.length, max);
    add.disabled = files.length >= max;
    form.dispatchEvent(new Event("attachments"));
  }

  // The program's answer to every request is the list and, when a file was
  // refused, the sentence saying why.
  async function ask([path, options]) {
    let r;
    try {
      r = await fetch(path, options);
    } catch {
      say("Reconcile Checks did not answer. Is the program still running?");
      return;
    }

    if (r.status === 403) {
      say("This page is from before Reconcile Checks last started. Reload it and try again.");
      return;
    }

    const j = await r.json().catch(() => null);
    if (!j) {
      say("That file could not be kept. Try adding it again.");
      return;
    }

    draw(j.files);
    return j.error;
  }

  add.hidden = false;
  add.addEventListener("click", () => input.click());

  input.addEventListener("change", async () => {
    const chosen = [...input.files];
    input.value = ""; // the same file may be chosen again after a Remove
    say("");
    add.disabled = true;

    // One at a time, in the order chosen: the order is the order they are
    // sent to Reconcile in, and two at once could both be the tenth.
    const refused = [];
    for (const file of chosen) {
      const why = await ask(uploadRequest(draft(), file, token()));
      if (why) refused.push(why.includes(file.name) ? why : `${file.name}: ${why}`);
    }

    add.disabled = list.children.length >= max;
    if (refused.length) say(refused.join(" "));
  });

  list.addEventListener("click", async (e) => {
    const b = e.target.closest?.("button[data-remove]");
    if (!b) return;

    say("");
    b.disabled = true;
    await ask(removeRequest(draft(), b.dataset.remove, token()));
  });

  add.disabled = list.children.length >= max;
}
