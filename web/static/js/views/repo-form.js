import { h } from "../dom.js";
import { sentence, trackDirty } from "./create.js";

const HASH = /^[0-9A-F]{8}$/;

// Form values → createRepo input; throws with a field message when invalid.
export function repoInput(name, hash) {
  const n = String(name ?? "").trim();
  const x = String(hash ?? "")
    .trim()
    .toUpperCase();
  if (n === "")
    throw Object.assign(new Error("name is required"), { field: "name" });
  if (x !== "" && !HASH.test(x))
    throw Object.assign(new Error("hash must be 8 hex digits"), {
      field: "hash",
    });
  return x ? { name: n, hash: x } : { name: n };
}

// Small register-repo form; onCreated(repo) runs after the toast.
export function repoForm({ api, toast, onCreated }) {
  const error = h("p", { class: "form-error", role: "alert" });
  const name = h("input", {
    name: "name",
    type: "text",
    required: true,
    autocomplete: "off",
    placeholder: "owner/repo",
  });
  const hash = h("input", {
    name: "hash",
    type: "text",
    autocomplete: "off",
    spellcheck: "false",
    maxlength: 8,
    "aria-describedby": "repo-hash-hint",
  });
  const submit = h(
    "button",
    { type: "submit", class: "button button-primary" },
    "Register repository",
  );
  const form = h(
    "form",
    {
      class: "repo-form",
      novalidate: true,
      onSubmit: async (e) => {
        e.preventDefault();
        error.textContent = "";
        let input;
        try {
          input = repoInput(name.value, hash.value);
        } catch (err) {
          error.textContent = sentence(err.message);
          (err.field === "hash" ? hash : name).focus();
          return;
        }
        submit.disabled = true;
        dirty.clear();
        try {
          const repo = await api.createRepo(input);
          toast(`Registered ${repo.name}`);
          onCreated?.(repo);
        } catch (err) {
          dirty.check();
          error.textContent = sentence(err.message);
          toast(sentence(err.message), "error");
          (/hash/.test(err.message) ? hash : name).focus();
        } finally {
          submit.disabled = false;
        }
      },
    },
    h(
      "label",
      { class: "field" },
      h("span", { class: "field-label" }, "Name"),
      name,
    ),
    h(
      "label",
      { class: "field" },
      h("span", { class: "field-label" }, "Hash"),
      h(
        "span",
        { class: "field-hint", id: "repo-hash-hint" },
        "Optional, 8 hex digits. Leave it empty to generate one.",
      ),
      hash,
    ),
    error,
    h("div", { class: "dialog-actions" }, submit),
  );
  const dirty = trackDirty(form);
  return form;
}
