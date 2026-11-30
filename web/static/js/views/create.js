import { clear, h, iconAction, setBusy } from "../dom.js";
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

// The server refuses a parent stored as closed; a derived "closed" epic is fine.
const closed = (c) => c.status === "closed" && !c.derived;

// Cards of one repo in rank order, children indented under their parent.
// `exclude` drops a card with its whole subtree (a card cannot move under
// itself); closed cards are left out, their children kept, unless `keep`
// names one (the card's current parent).
export function parentOptions(
  cards,
  repo,
  { exclude = null, keep = null } = {},
) {
  const own = cards
    .filter((c) => c.repo === repo)
    .sort((a, b) => a.rank - b.rank);
  const keys = new Set(own.map((c) => c.key));
  const out = [];
  const walk = (parent, depth) => {
    for (const c of own) {
      const root = c.parent === null || !keys.has(c.parent);
      if (parent === null ? !root : c.parent !== parent) continue;
      if (c.key === exclude) continue;
      const listed = !closed(c) || c.key === keep;
      if (listed)
        out.push({
          value: c.key,
          label: `${indent(depth)}${c.key} ${c.subject}`,
        });
      walk(c.key, listed ? depth + 1 : depth);
    }
  };
  walk(null, 0);
  return out;
}

// The parent <select> both forms share: "No parent", then parentOptions.
export function parentChoices(options, selected) {
  return [
    h("option", { value: "" }, "No parent"),
    ...options.map((o) =>
      h("option", { value: o.value, selected: o.value === selected }, o.label),
    ),
  ];
}

export const AC_HINT = "One per line";
export const AGENT_HINT =
  "Agent name prefix, e.g. claude or codex; empty for any";
export const MODEL_HINT =
  "e.g. opus, sonnet or a full model ID; empty for the default";

const AGENT = /^[a-z][a-z0-9-]*$/;
const MODEL = /^[A-Za-z0-9][A-Za-z0-9._:/@[\]-]*$/;

// The server's agent and model rules, checked before sending; field name ->
// message. A blank or null value clears the field and is always fine.
export function checkAssign({ agent, model }) {
  const errors = {};
  const a = (agent ?? "").trim().toLowerCase();
  if (a)
    errors.agent =
      ([...a].length > 40 &&
        `Agent is ${[...a].length} characters, the limit is 40`) ||
      (!AGENT.test(a) &&
        "Agent must start with a letter and hold only letters, digits and -");
  const m = (model ?? "").trim();
  if (m)
    errors.model =
      ([...m].length > 100 &&
        `Model is ${[...m].length} characters, the limit is 100`) ||
      (!MODEL.test(m) &&
        "Model must start with a letter or digit and hold only letters, digits and . _ : / @ [ ] -");
  return Object.fromEntries(Object.entries(errors).filter(([, v]) => v));
}

// The agent or model field a server error message is about, or null.
export const assignField = (message) =>
  /^(agent|model)\b/.exec(String(message))?.[1] ?? null;

const formState = (form) =>
  JSON.stringify([...new FormData(form)].map(([k, v]) => [k, String(v)]));

// Marks `form[data-dirty]` while its values differ from the baseline, so live
// redraws hold off. rebase() takes the current values as the new baseline.
export function trackDirty(form) {
  let start = formState(form);
  const check = () => {
    if (formState(form) !== start) form.setAttribute("data-dirty", "");
    else form.removeAttribute("data-dirty");
  };
  form.addEventListener("input", check);
  form.addEventListener("change", check);
  return {
    check,
    clear: () => form.removeAttribute("data-dirty"),
    rebase() {
      start = formState(form);
      form.removeAttribute("data-dirty");
    },
  };
}

export function sentence(text) {
  const s = String(text);
  return s.charAt(0).toUpperCase() + s.slice(1);
}

export function field(label, control, hint) {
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

  const assign = {};
  const assignErrors = {};
  for (const name of ["agent", "model"]) {
    assignErrors[name] = h("p", {
      class: "field-error",
      id: `create-${name}-error`,
    });
    assign[name] = h("input", {
      name,
      type: "text",
      autocomplete: "off",
      spellcheck: "false",
      "aria-describedby": `create-${name}-error`,
    });
  }

  function showAssignErrors(found) {
    for (const name of ["agent", "model"]) {
      assignErrors[name].textContent = found[name] ?? "";
      if (found[name]) assign[name].setAttribute("aria-invalid", "true");
      else assign[name].removeAttribute("aria-invalid");
    }
    const first = ["agent", "model"].find((name) => found[name]);
    if (first) assign[first].focus();
    return first;
  }

  function showError(err) {
    const name = assignField(err.message);
    if (name) showAssignErrors({ [name]: sentence(err.message) });
    else error.textContent = sentence(err.message);
    toast(sentence(err.message), "error");
  }

  async function fillParents(repo, selected = null) {
    const t = ++turn;
    const cards = await api.listCards({ repo });
    if (t !== turn) return;
    parentSelect.replaceChildren(
      ...parentChoices(parentOptions(cards, repo), selected),
    );
  }

  async function submit(e) {
    e.preventDefault();
    const data = new FormData(e.currentTarget);
    const button = e.currentTarget.querySelector?.("[type=submit]");
    if (button?.disabled) return;
    error.textContent = "";
    const values = { agent: data.get("agent"), model: data.get("model") };
    if (showAssignErrors(checkAssign(values))) return;
    if (button) setBusy(button, true);
    dirty.clear();
    try {
      const card = await api.createCard(
        {
          repo: data.get("repo"),
          type: data.get("type"),
          subject: data.get("subject"),
          summary: data.get("summary").trim(),
          ac: parseAC(data.get("ac")),
          parent: data.get("parent") || null,
          agent: values.agent.trim() || null,
          model: values.model.trim() || null,
          place: data.get("place"),
        },
        actor,
      );
      root.close?.();
      toast("Card created");
      onCreated?.(card);
    } catch (err) {
      dirty.check();
      showError(err);
      if (/subject/.test(err.message)) subject.focus();
    } finally {
      if (button) setBusy(button, false);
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
      AC_HINT,
    ),
    field("Parent", parentSelect),
    h(
      "div",
      { class: "edit-row" },
      ...["agent", "model"].map((name) =>
        h(
          "div",
          { class: `edit-field create-${name}` },
          field(
            name === "agent" ? "Agent" : "Model",
            assign[name],
            name === "agent" ? AGENT_HINT : MODEL_HINT,
          ),
          assignErrors[name],
        ),
      ),
    ),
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
      iconAction("button", {
        name: "close",
        label: "Cancel",
        onClick: () => root.close?.(),
      }),
      iconAction("button", {
        type: "submit",
        name: "add",
        label: "Create card",
        className: "icon-button-primary",
      }),
    ),
  );

  repoSelect.addEventListener("change", () =>
    fillParents(repoSelect.value).catch(showError),
  );

  const dirty = trackDirty(form);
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
    .then(() => {
      if (!form.hasAttribute("data-dirty")) dirty.rebase();
    })
    .catch(showError);

  return () => {
    turn++;
    dirty.clear();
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
