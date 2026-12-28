// The New card dialog and the form fields it shares with the card's edit form
// (parent, AC, agent, model, routine, steps).
import {
  clear,
  errorLine,
  h,
  iconAction,
  modalFocus,
  setBusy,
} from "../lib/dom.js";
import { byRank, STEPS, TYPES } from "../lib/model.js";
import { LABELS } from "./board.js";
import { stepName } from "./steps.js";
import { t } from "../lib/i18n.js";
import { reviewOption } from "../lib/review.js";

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
  const own = cards.filter((c) => c.repo === repo).sort(byRank);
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
    h("option", { value: "" }, t("create.noParent")),
    ...options.map((o) =>
      h("option", { value: o.value, selected: o.value === selected }, o.label),
    ),
  ];
}

export const acHint = () => t("create.acHint");
export const agentHint = () => t("create.agentHint");
export const modelHint = () => t("create.modelHint");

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
        t("form.tooLong", {
          what: t("field.agent"),
          n: [...a].length,
          max: 40,
        })) ||
      (!AGENT.test(a) && t("form.badAgent"));
  const m = (model ?? "").trim();
  if (m)
    errors.model =
      ([...m].length > 100 &&
        t("form.tooLong", {
          what: t("field.model"),
          n: [...m].length,
          max: 100,
        })) ||
      (!MODEL.test(m) && t("form.badModel"));
  return Object.fromEntries(Object.entries(errors).filter(([, v]) => v));
}

// The routine checkbox both forms share: only a task can be routine, so it is
// off and disabled while `typeSelect` names another type (starting from
// `type`). Read input.checked for the value.
export function routineToggle(typeSelect, type, checked = false) {
  const input = h("input", {
    type: "checkbox",
    name: "routine",
    class: "routine-input",
  });
  input.checked = checked;
  const sync = (now) => {
    input.disabled = now !== "task";
    if (input.disabled) input.checked = false;
  };
  typeSelect.addEventListener("change", () => sync(typeSelect.value));
  sync(type);
  const field = h(
    "label",
    { class: "routine-field" },
    input,
    h("span", {}, t("create.routine")),
    h("span", { class: "field-hint" }, t("create.routineHint")),
  );
  return { input, field };
}

// What each step sets.
export const STEP_KEYS = ["agent", "model", "skills"];

// The step fields' names, as the server's messages call them: steps.plan.agent.
export const STEP_FIELDS = STEPS.flatMap((step) =>
  STEP_KEYS.map((key) => `steps.${step}.${key}`),
);

// A card's steps from what the fields hold, or null when they set nothing:
// value(name) is a field's text and off(step) whether the step runs no skills.
export function parseSteps(value, off) {
  const steps = {};
  for (const step of STEPS) {
    const [agent, model, skills] = STEP_KEYS.map((key) =>
      value(`steps.${step}.${key}`).trim(),
    );
    const set = {};
    if (agent) set.agent = agent.toLowerCase();
    if (model) set.model = model;
    const names = skills.split(/[\s,，、]+/).filter(Boolean);
    if (off(step)) set.skills = [];
    else if (names.length > 0) set.skills = names;
    if (Object.keys(set).length > 0) steps[step] = set;
  }
  return Object.keys(steps).length > 0 ? steps : null;
}

// checkAssign for each step; the skills are the server's to check.
export function checkSteps(steps) {
  return Object.fromEntries(
    STEPS.flatMap((step) =>
      Object.entries(checkAssign(steps?.[step] ?? {})).map(([key, message]) => [
        `steps.${step}.${key}`,
        message,
      ]),
    ),
  );
}

// The step fields both forms share, folded until `steps` (the card's) or an
// error needs them. `id` starts their error ids. → { field, controls, errors,
// value }: the inputs and error lines by STEP_FIELDS name, and value() the
// steps typed.
export function stepFields(steps, id) {
  const controls = {};
  const errors = {};
  const none = {};
  const input = (step, key, hint) => {
    const name = `steps.${step}.${key}`;
    const value = steps?.[step]?.[key] ?? "";
    errors[name] = h("p", { class: "field-error", id: `${id}-${name}-error` });
    controls[name] = h("input", {
      name,
      type: "text",
      autocomplete: "off",
      spellcheck: "false",
      "aria-describedby": `${id}-${name}-error`,
    });
    controls[name].value = Array.isArray(value) ? value.join(", ") : value;
    return h(
      "div",
      { class: `edit-field step-${key}` },
      field(t(`field.${key}`), controls[name], hint),
      errors[name],
    );
  };
  const group = (step) => {
    const skills = input(step, "skills", t("create.stepSkillsHint"));
    const box = h("input", { type: "checkbox", name: `steps.${step}.none` });
    box.checked = steps?.[step]?.skills?.length === 0;
    const sync = () => {
      controls[`steps.${step}.skills`].disabled = box.checked;
    };
    box.addEventListener("change", sync);
    sync();
    none[step] = box;
    return h(
      "fieldset",
      { class: "step-set" },
      h("legend", { class: "field-label" }, stepName(step)),
      h(
        "div",
        { class: "edit-row" },
        input(step, "agent"),
        input(step, "model"),
      ),
      skills,
      h(
        "label",
        { class: "routine-field" },
        box,
        h("span", {}, t("create.stepNoSkills")),
      ),
    );
  };
  return {
    controls,
    errors,
    value: () =>
      parseSteps(
        (name) => controls[name].value,
        (step) => none[step].checked,
      ),
    field: h(
      "details",
      { class: "step-fields", open: steps ? true : null },
      h("summary", { class: "create-more-summary" }, t("create.steps")),
      h("p", { class: "field-hint" }, t("create.stepsHint")),
      STEPS.map(group),
    ),
  };
}

// The agent, model or step field a server error message is about, or null.
export const assignField = (message) =>
  /^(agent|model|steps\.(?:plan|process|verify)\.(?:agent|model|skills))\b/.exec(
    String(message),
  )?.[1] ?? null;

// A server message as shown beside its field: a step's field needs no key.
export const fieldMessage = (message) =>
  sentence(String(message).replace(/^steps\.\w+\./, ""));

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
export function render(root, { api, toast, preset = {}, onCreated }) {
  let turn = 0;

  const error = errorLine();
  const repoSelect = h("select", { name: "repo" });
  const parentSelect = h("select", { name: "parent" });
  const subject = h("input", {
    name: "subject",
    type: "text",
    required: true,
    autocomplete: "off",
  });
  const typeSelect = h(
    "select",
    { name: "type" },
    TYPES.map((v) =>
      h("option", { value: v, selected: v === "task" }, LABELS[v]),
    ),
  );
  const routine = routineToggle(typeSelect, "task");

  const steps = stepFields(null, "create");
  const assign = { ...steps.controls };
  const assignErrors = { ...steps.errors };
  const assignNames = ["agent", "model", ...STEP_FIELDS];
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
    for (const name of assignNames) {
      assignErrors[name].textContent = found[name] ?? "";
      if (found[name]) assign[name].setAttribute("aria-invalid", "true");
      else assign[name].removeAttribute("aria-invalid");
    }
    const first = assignNames.find((name) => found[name]);
    if (first) {
      more.open = true;
      if (STEP_FIELDS.includes(first)) steps.field.open = true;
      assign[first].focus();
    }
    return first;
  }

  function showError(err) {
    const name = assignField(err.message);
    if (name) showAssignErrors({ [name]: fieldMessage(err.message) });
    else error.textContent = sentence(err.message);
    toast(sentence(err.message), "error");
  }

  async function fillParents(repo, selected = null) {
    const mine = ++turn;
    const cards = await api.listCards({ repo });
    if (mine !== turn) return;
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
    const stepsSet = steps.value();
    if (showAssignErrors({ ...checkAssign(values), ...checkSteps(stepsSet) }))
      return;
    if (button) setBusy(button, true);
    dirty.clear();
    try {
      const card = await api.createCard({
        repo: data.get("repo"),
        type: data.get("type"),
        subject: data.get("subject"),
        summary: data.get("summary").trim(),
        ac: parseAC(data.get("ac")),
        parent: data.get("parent") || null,
        agent: values.agent.trim() || null,
        model: values.model.trim() || null,
        ...(stepsSet && { steps: stepsSet }),
        routine: routine.input.checked,
        place: data.get("place"),
      });
      root.close?.();
      toast(t("create.created"));
      onCreated?.(card);
    } catch (err) {
      dirty.check();
      showError(err);
      if (/subject/.test(err.message)) subject.focus();
    } finally {
      if (button) setBusy(button, false);
    }
  }

  // What most cards need shows first; where it goes and who may take it wait
  // behind More options, open from the start when a parent is preset.
  const more = h(
    "details",
    { class: "create-more", open: preset.parent ? true : null },
    h("summary", { class: "create-more-summary" }, t("create.more")),
    field(t("field.repo"), repoSelect),
    field(t("field.parent"), parentSelect),
    h(
      "div",
      { class: "edit-row" },
      ...["agent", "model"].map((name) =>
        h(
          "div",
          { class: `edit-field create-${name}` },
          field(
            t(`field.${name}`),
            assign[name],
            name === "agent" ? agentHint() : modelHint(),
          ),
          assignErrors[name],
        ),
      ),
    ),
    steps.field,
    routine.field,
    h(
      "fieldset",
      { class: "field place" },
      h("legend", { class: "field-label" }, t("create.place")),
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
          t(`create.place.${p}`),
        ),
      ),
    ),
  );

  const form = h(
    "form",
    {
      class: "create-form",
      novalidate: true,
      "aria-labelledby": "create-title",
      "aria-keyshortcuts": "Control+Enter Meta+Enter",
      onSubmit: submit,
      // Ctrl+Enter (⌘+Enter on a Mac) files the card from any field.
      onKeydown: (e) => {
        if (e.key !== "Enter" || !(e.ctrlKey || e.metaKey)) return;
        e.preventDefault();
        form.requestSubmit?.();
      },
    },
    h("h2", { class: "dialog-title", id: "create-title" }, t("create.title")),
    field(t("field.type"), typeSelect),
    field(t("field.subject"), subject),
    field(t("field.summary"), h("textarea", { name: "summary", rows: 3 })),
    field(t("field.ac"), h("textarea", { name: "ac", rows: 4 }), acHint()),
    more,
    error,
    h(
      "div",
      { class: "dialog-actions" },
      iconAction("button", {
        name: "close",
        label: t("common.cancel"),
        onClick: () => root.close?.(),
      }),
      iconAction("button", {
        type: "submit",
        name: "deal",
        label: t("create.submit"),
        className: "icon-button-primary icon-button-labelled",
        hint: t("create.submitTip"),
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
      if (repos.length === 0) throw new Error(t("create.noRepos"));
      const repo = repos.some((r) => r.hash === preset.repo)
        ? preset.repo
        : repos[0].hash;
      repoSelect.append(
        ...repos.map((r) =>
          h(
            "option",
            { value: r.hash, selected: r.hash === repo },
            reviewOption(r),
          ),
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
  const opener = document.activeElement;
  const dialog = document.getElementById("dialog");
  const cleanup = render(dialog, { ...ctx, preset });
  dialog.addEventListener("close", () => cleanup(), { once: true });
  modalFocus(dialog, { opener });
  dialog.showModal();
  dialog.querySelector("[name=subject]").focus();
}
