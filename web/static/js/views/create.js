import { clear, h } from "../dom.js";
import { TYPES } from "../model.js";
import { LABELS } from "./board.js";

export function parseAC(text) {
  return String(text ?? "")
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
}

// Leading plain spaces collapse in <option> text, so indent with no-break spaces.
const indent = (depth) =>
  depth === 0 ? "" : `${"\u00a0\u00a0".repeat(depth)}\u2013 `;

// Cards of one repo in rank order, children indented under their parent.
export function parentOptions(cards, repo) {
  const own = cards
    .filter((c) => c.repo === repo)
    .sort((a, b) => a.rank - b.rank);
  const keys = new Set(own.map((c) => c.key));
  const out = [];
  const walk = (parent, depth) => {
    for (const c of own) {
      const root = c.parent === null || !keys.has(c.parent);
      if (parent === null ? !root : c.parent !== parent) continue;
      out.push({
        value: c.key,
        label: `${indent(depth)}${c.key} ${c.subject}`,
      });
      walk(c.key, depth + 1);
    }
  };
  walk(null, 0);
  return out;
}

export function sentence(text) {
  const s = String(text);
  return s.charAt(0).toUpperCase() + s.slice(1);
}

function field(label, control, hint) {
  return h(
    "label",
    { class: "field" },
    h("span", { class: "field-label" }, label),
    hint && h("span", { class: "field-hint" }, hint),
    control,
  );
}

// ctx.preset = { repo, parent }; ctx.onCreated(card) runs after the toast.
export function render(root, { api, session, toast, preset = {}, onCreated }) {
  const actor = { kind: "human", name: session.user.login };
  let turn = 0;

  const error = h("p", { class: "form-error", role: "alert" });
  const repoSelect = h("select", { name: "repo" });
  const parentSelect = h("select", { name: "parent" });
  const subject = h("input", {
    name: "subject",
    type: "text",
    required: true,
    autocomplete: "off",
  });

  function showError(err) {
    error.textContent = sentence(err.message);
    toast(sentence(err.message), "error");
  }

  async function fillParents(repo, selected = null) {
    const t = ++turn;
    const cards = await api.listCards({ repo });
    if (t !== turn) return;
    clear(parentSelect);
    parentSelect.append(
      h("option", { value: "" }, "No parent"),
      ...parentOptions(cards, repo).map((o) =>
        h(
          "option",
          { value: o.value, selected: o.value === selected },
          o.label,
        ),
      ),
    );
  }

  async function submit(e) {
    e.preventDefault();
    const data = new FormData(e.currentTarget);
    error.textContent = "";
    try {
      const card = await api.createCard(
        {
          repo: data.get("repo"),
          type: data.get("type"),
          subject: data.get("subject"),
          summary: data.get("summary").trim(),
          ac: parseAC(data.get("ac")),
          parent: data.get("parent") || null,
          place: data.get("place"),
        },
        actor,
      );
      root.close?.();
      toast("Card created");
      onCreated?.(card);
    } catch (err) {
      showError(err);
      if (/subject/.test(err.message)) subject.focus();
    }
  }

  const form = h(
    "form",
    {
      class: "create-form",
      novalidate: true,
      "aria-labelledby": "create-title",
      onSubmit: submit,
    },
    h("h2", { class: "dialog-title", id: "create-title" }, "New card"),
    field("Repository", repoSelect),
    field(
      "Type",
      h(
        "select",
        { name: "type" },
        TYPES.map((t) =>
          h("option", { value: t, selected: t === "task" }, LABELS[t]),
        ),
      ),
    ),
    field("Subject", subject),
    field("Summary", h("textarea", { name: "summary", rows: 3 })),
    field(
      "Acceptance criteria",
      h("textarea", { name: "ac", rows: 4 }),
      "One per line",
    ),
    field("Parent", parentSelect),
    h(
      "fieldset",
      { class: "field place" },
      h("legend", { class: "field-label" }, "Place in the list"),
      ["top", "bottom"].map((p) =>
        h(
          "label",
          { class: "radio" },
          h("input", {
            type: "radio",
            name: "place",
            value: p,
            checked: p === "bottom",
          }),
          p === "top" ? "Top" : "Bottom",
        ),
      ),
    ),
    error,
    h(
      "div",
      { class: "dialog-actions" },
      h(
        "button",
        { type: "button", class: "button", onClick: () => root.close?.() },
        "Cancel",
      ),
      h(
        "button",
        { type: "submit", class: "button button-primary" },
        "Create card",
      ),
    ),
  );

  repoSelect.addEventListener("change", () =>
    fillParents(repoSelect.value).catch(showError),
  );

  clear(root);
  root.append(form);

  api
    .listRepos()
    .then((repos) => {
      if (repos.length === 0)
        throw new Error("No repositories to add a card to");
      const repo = repos.some((r) => r.hash === preset.repo)
        ? preset.repo
        : repos[0].hash;
      repoSelect.append(
        ...repos.map((r) =>
          h("option", { value: r.hash, selected: r.hash === repo }, r.name),
        ),
      );
      return fillParents(repo, preset.parent ?? null);
    })
    .catch(showError);

  return () => {
    turn++;
  };
}

// Opens the shared <dialog id="dialog"> with the create form.
export function openCreate(ctx, preset = {}) {
  const dialog = document.getElementById("dialog");
  const cleanup = render(dialog, { ...ctx, preset });
  dialog.addEventListener("close", () => cleanup(), { once: true });
  dialog.showModal();
  dialog.querySelector("[name=subject]").focus();
}
