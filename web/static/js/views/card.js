import { clear, h, icon, loadingIn, setBusy } from "../dom.js";
import { agentLogo } from "../agents.js";
import { markdown } from "../markdown.js";
import { canClose, toQueue, toUnqueue, unblockTargets } from "../rules.js";
import {
  LABELS,
  activePick,
  assignMark,
  boardHash,
  expiryTimer,
  pickLabel,
  pickTip,
  queuedText,
  typeMark,
} from "./board.js";
import { TYPES } from "../model.js";
import {
  AC_HINT,
  AGENT_HINT,
  MODEL_HINT,
  checkAssign,
  field,
  openCreate,
  parentChoices,
  parentOptions,
  parseAC,
  sentence,
  trackDirty,
} from "./create.js";

const VERBS = {
  created: "created the card",
  comment: "commented",
  pick: "picked the card",
  reorder: "reordered the card",
  close: "closed the card",
  edit: "edited the card",
  link: "linked the card",
  merge: "ran the merge check",
  block: "blocked the card",
  queue: "queued the card",
  unqueue: "unqueued the card",
};

// The server's own writes (the merge check) carry kind "system".
export const actorName = (actor) =>
  actor.kind === "system" ? "CardOut" : actor.name;

export function activityHeading(a) {
  const who = actorName(a.actor);
  if (a.kind === "status" && a.from && a.to)
    return `${who} moved it from ${LABELS[a.from].toLowerCase()} to ${LABELS[a.to].toLowerCase()}`;
  return `${who} ${VERBS[a.kind] ?? "changed the card"}`;
}

// Only http(s) links with a host become hrefs. Like Go's url.Parse (the
// server's check), a host needs "//" after the scheme: "http:foo" has none.
export function safeHref(url) {
  if (typeof url !== "string" || !/^https?:\/\/[^/]/i.test(url.trim()))
    return null;
  try {
    const u = new URL(url);
    return u.host ? u.href : null;
  } catch {
    return null;
  }
}

export const moveLabel = (to) => `Move to ${LABELS[to].toLowerCase()}`;

// The server refuses edits to a merged or closed card (UpdateCard).
export const canEdit = (card) =>
  card.status !== "merged" && card.status !== "closed";

// An epic's or story's derived status moves only with its children: no unblock.
export const statusTargets = (card) =>
  card.derived ? [] : unblockTargets(card);

// The unblock form's starting target: the one asked for (a drop on a
// column), else the first.
export const unblockChoice = (targets, to) =>
  targets.includes(to) ? to : targets[0];

export const DERIVED_TIP =
  "Epics and stories take their status from their nested cards";

// The edit form's starting values, as the form controls hold them.
export function editValues(card) {
  return {
    subject: card.subject,
    type: card.type,
    summary: card.summary ?? "",
    ac: (card.ac ?? []).join("\n"),
    parent: card.parent ?? "",
    branch: card.branch ?? "",
    pr: card.pr ?? "",
    agent: card.agent ?? "",
    model: card.model ?? "",
  };
}

const sameList = (a, b) =>
  a.length === b.length && a.every((x, i) => x === b[i]);

// The PATCH body: only the fields whose value differs from the card.
// Empty parent, branch, pull request, agent or model clear it (null).
export function editPatch(card, values) {
  const patch = {};
  const subject = values.subject.trim();
  if (subject !== card.subject) patch.subject = subject;
  const summary = values.summary.trim();
  if (summary !== (card.summary ?? "").trim()) patch.summary = summary;
  if (values.type !== card.type) patch.type = values.type;
  const ac = parseAC(values.ac);
  if (!sameList(ac, parseAC((card.ac ?? []).join("\n")))) patch.ac = ac;
  const parent = values.parent || null;
  if (parent !== (card.parent ?? null)) patch.parent = parent;
  for (const name of ["branch", "pr", "agent", "model"]) {
    let value = values[name].trim() || null;
    if (name === "agent" && value) value = value.toLowerCase();
    if (value !== (card[name] ?? null)) patch[name] = value;
  }
  return patch;
}

const runes = (text) => [...text].length;
const BRANCH = /^[A-Za-z0-9._/-]+$/;

// The server's limits, checked before sending; field name -> message.
export function checkEdit(patch) {
  const errors = {};
  const tooLong = (text, what, max) =>
    runes(text) > max &&
    `${what} is ${runes(text)} characters, the limit is ${max}`;
  if (patch.subject !== undefined)
    errors.subject =
      patch.subject === ""
        ? "Subject is required"
        : tooLong(patch.subject, "Subject", 200);
  if (patch.summary !== undefined)
    errors.summary = tooLong(patch.summary, "Summary", 20000);
  if (patch.ac !== undefined)
    errors.ac =
      patch.ac.length > 100
        ? `There are ${patch.ac.length} criteria, the limit is 100`
        : patch.ac
            .map((x, i) => tooLong(x, `Criterion ${i + 1}`, 1000))
            .find(Boolean);
  if (patch.branch)
    errors.branch =
      tooLong(patch.branch, "Branch", 200) ||
      ((!BRANCH.test(patch.branch) ||
        patch.branch.startsWith("-") ||
        patch.branch.includes("..")) &&
        "Branch takes letters, digits and . _ / - only, not a leading - or ..");
  if (patch.pr)
    errors.pr =
      tooLong(patch.pr, "Pull request", 2000) ||
      (!safeHref(patch.pr) && "Pull request must be an http or https URL");
  Object.assign(errors, checkAssign(patch));
  return Object.fromEntries(Object.entries(errors).filter(([, v]) => v));
}

const ERROR_FIELDS = [
  [/^subject\b/, "subject"],
  [/^summary\b/, "summary"],
  [/^ac\b/, "ac"],
  [/^bad type\b/, "type"],
  [/\bparent\b/, "parent"],
  [/\bbranch\b/, "branch"],
  [/^pr\b/, "pr"],
  [/^agent\b/, "agent"],
  [/^model\b/, "model"],
];

// The edit field a server error message is about, or null for the whole form.
export function errorField(message) {
  return ERROR_FIELDS.find(([re]) => re.test(message))?.[1] ?? null;
}

// One action: a required text box, optional controls, a submit button.
// focusAfter(name) runs before the API call: the redraw it triggers restores focus.
function actionForm({
  name,
  title,
  label,
  button,
  primary,
  controls,
  targets,
  run,
  focusAfter,
  toast,
}) {
  const id = `action-${name}`;
  const error = h("p", { class: "form-error", role: "alert" });
  const submit = h(
    "button",
    { type: "submit", class: `button${primary ? " button-primary" : ""}` },
    button,
  );
  const form = h(
    "form",
    {
      class: "action-form",
      dataset: { action: name, ...(targets && { targets }) },
      novalidate: true,
      "aria-labelledby": id,
      onSubmit: async (e) => {
        e.preventDefault();
        const data = new FormData(form);
        error.textContent = "";
        setBusy(submit, true);
        focusAfter(name);
        dirty.clear();
        try {
          await run(data);
        } catch (err) {
          dirty.check();
          focusAfter(null);
          error.textContent = sentence(err.message);
          toast(sentence(err.message), "error");
          form.querySelector("textarea").focus();
        } finally {
          setBusy(submit, false);
        }
      },
    },
    h("h2", { class: "section-title", id }, title),
    controls,
    h(
      "label",
      { class: "field" },
      h("span", { class: "field-label" }, label),
      h("textarea", { name: "text", rows: 3, required: true }),
    ),
    error,
    h("div", { class: "action-buttons" }, submit),
  );
  const dirty = trackDirty(form);
  return { form, submit };
}

// The queue actions the detail offers and how many cards each would move;
// `below` is every card nested under it (an epic or story acts on those).
export function queueActions(card, below = []) {
  return [
    { name: "queue", count: toQueue(card, below).length },
    { name: "unqueue", count: toUnqueue(card, below).length },
  ].filter((a) => a.count > 0);
}

// What Queue or Unqueue does, said over its button; `count` cards would move.
export function queueNote(run, card, count) {
  const nests = card.type === "epic" || card.type === "story";
  if (run === "queue")
    return !nests
      ? "Agents can pick it once it is queued."
      : count === 1
        ? "Queues the one initial task or bug under it."
        : `Queues the ${count} initial tasks and bugs under it.`;
  return !nests
    ? "Takes it back to initial, where agents cannot pick it."
    : count === 1
      ? "Takes the one queued task or bug under it back to initial."
      : `Takes the ${count} queued tasks and bugs under it back to initial.`;
}

const QUEUE_TITLES = { queue: "Queue", unqueue: "Unqueue" };

// Queue or Unqueue: a note and one button, no text to type.
function queueForm({ name, note, run, focusAfter, toast }) {
  const id = `action-${name}`;
  const error = h("p", { class: "form-error", role: "alert" });
  const submit = h(
    "button",
    { type: "submit", class: "button" },
    QUEUE_TITLES[name],
  );
  const form = h(
    "form",
    {
      class: "action-form",
      dataset: { action: name },
      "aria-labelledby": id,
      onSubmit: async (e) => {
        e.preventDefault();
        error.textContent = "";
        setBusy(submit, true);
        // The card's other queue action is the control left after the move.
        focusAfter(name === "queue" ? "unqueue" : "queue");
        try {
          await run();
        } catch (err) {
          focusAfter(null);
          error.textContent = sentence(err.message);
          toast(sentence(err.message), "error");
          submit.focus();
        } finally {
          setBusy(submit, false);
        }
      },
    },
    h("h2", { class: "section-title", id }, QUEUE_TITLES[name]),
    h("p", { class: "action-note" }, note),
    error,
    h("div", { class: "action-buttons" }, submit),
  );
  return form;
}

export function when(at) {
  return h(
    "time",
    { datetime: at },
    new Date(at).toLocaleString("en", {
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
      hourCycle: "h23",
    }),
  );
}

function status(s) {
  return h("span", { class: `status-tag status-${s}` }, LABELS[s]);
}

function breadcrumb(card, ancestors, base) {
  return h(
    "nav",
    { class: "breadcrumb", "aria-label": "Parent cards" },
    h(
      "ol",
      {},
      h("li", {}, h("a", { href: base }, "Board")),
      ancestors.map((a) =>
        h("li", {}, h("a", { href: `#/card/${a.key}` }, a.key, " ", a.subject)),
      ),
      h("li", { "aria-current": "page" }, card.key),
    ),
  );
}

// A pull request opens in a new tab; anything but http(s) stays plain text.
export function link(url) {
  const href = safeHref(url);
  return href
    ? h("a", { href, rel: "noopener noreferrer", target: "_blank" }, url)
    : url;
}

function statusValue(card) {
  if (!card.derived) return status(card.status);
  return h(
    "span",
    { class: "status-derived", title: DERIVED_TIP },
    status(card.status),
    h("span", { class: "derived-note" }, "derived from children"),
  );
}

export function fields(card) {
  const rows = [
    ["Status", statusValue(card)],
    ["Type", typeMark(card.type)],
    card.agent && ["Agent", h("code", {}, card.agent)],
    card.model && ["Model", h("code", {}, card.model)],
    card.branch && ["Branch", h("code", {}, card.branch)],
    card.pr && ["Pull request", link(card.pr)],
  ].filter(Boolean);
  return h(
    "dl",
    { class: "fields" },
    rows.map(([term, value]) =>
      h("div", {}, h("dt", {}, term), h("dd", {}, value)),
    ),
  );
}

function miniCard(card) {
  const pick = activePick(card);
  return h(
    "div",
    { class: `mini-card status-${card.status}${pick ? " picked" : ""}` },
    h("span", { class: "card-key" }, card.key),
    h("a", { class: "card-subject", href: `#/card/${card.key}` }, card.subject),
    assignMark(card),
    h(
      "span",
      { class: "card-foot" },
      typeMark(card.type),
      pick &&
        h(
          "span",
          {
            class: "pick-mark",
            role: "img",
            "aria-label": pickTip(pick),
            title: pickTip(pick),
          },
          icon("picked"),
          agentLogo(pick.agent),
        ),
      status(card.status),
    ),
  );
}

function branch(children) {
  return h(
    "ol",
    { class: "tree" },
    children.map((t) =>
      h(
        "li",
        {},
        miniCard(t.card),
        t.children.length > 0 && branch(t.children),
      ),
    ),
  );
}

export function activity(card) {
  return h(
    "ol",
    { class: "activity" },
    [...card.activity]
      .reverse()
      .map((a) =>
        h(
          "li",
          { class: `event event-${a.kind} actor-${a.actor.kind}` },
          h(
            "p",
            { class: "event-head" },
            h(
              "span",
              {},
              a.actor.kind === "system" &&
                h(
                  "span",
                  { class: "event-avatar", "aria-hidden": "true" },
                  icon("gear"),
                ),
              activityHeading(a),
            ),
            when(a.at),
          ),
          a.text && markdown(a.text, "event-text"),
        ),
      ),
  );
}

function section(title, ...body) {
  return h(
    "section",
    { class: "card-section" },
    h("h2", { class: "section-title" }, title),
    ...body,
  );
}

function actions(card, { api, toast, actor, focusAfter, below, to }) {
  const forms = [];

  forms.push(
    actionForm({
      name: "comment",
      focusAfter,
      toast,
      title: "Review",
      label: "Comment",
      button: "Add comment",
      primary: true,
      run: async (data) => {
        await api.comment(card.key, data.get("text"), actor);
        toast("Comment added");
      },
    }).form,
  );

  for (const { name, count } of queueActions(card, below))
    forms.push(
      queueForm({
        name,
        focusAfter,
        toast,
        note: queueNote(name, card, count),
        run: async () => {
          const call = name === "queue" ? api.queueCard : api.unqueueCard;
          const moved = await call(card.key, actor);
          toast(queuedText(name, moved.length));
        },
      }),
    );

  const targets = statusTargets(card);
  if (targets.length > 0) {
    const choice = unblockChoice(targets, to);
    const select = h(
      "select",
      { name: "to" },
      targets.map((s) =>
        h("option", { value: s, selected: s === choice }, LABELS[s]),
      ),
    );
    const { form, submit } = actionForm({
      name: "unblock",
      focusAfter,
      toast,
      title: "Unblock",
      label: "Reason",
      button: moveLabel(choice),
      targets: targets.join(" "),
      controls: h(
        "label",
        { class: "field" },
        h("span", { class: "field-label" }, "Move to"),
        select,
      ),
      run: async (data) => {
        const to = data.get("to");
        await api.unblock(card.key, to, data.get("text"), actor);
        toast(`Card moved to ${LABELS[to].toLowerCase()}`);
      },
    });
    select.addEventListener("change", () => {
      submit.textContent = moveLabel(select.value);
    });
    forms.push(form);
  }

  if (canClose(card))
    forms.push(
      actionForm({
        name: "close",
        focusAfter,
        toast,
        title: "Close",
        label: "Reason",
        button: "Close card",
        run: async (data) => {
          await api.close(card.key, data.get("text"), actor);
          toast("Card closed");
        },
      }).form,
    );

  return forms;
}

// Swaps in the fresh action forms but keeps a dirty one where it is: it is
// never detached, so its typed text, error and focus survive the redraw.
// A kept form built for other status targets is rebuilt instead.
export function placeForms(foot, fresh) {
  const kept = new Map(
    [...foot.children]
      .filter((f) => f.hasAttribute("data-dirty"))
      .map((f) => [f.dataset.action, f]),
  );
  const forms = fresh.map((f) => {
    const k = kept.get(f.dataset.action);
    return k && k.dataset.targets === f.dataset.targets ? k : f;
  });
  for (const old of [...foot.children]) if (!forms.includes(old)) old.remove();
  forms.forEach((f, i) => {
    if (foot.children[i] !== f) foot.insertBefore(f, foot.children[i] ?? null);
  });
}

export const ACTIONS = ["comment", "close", "unblock", "queue", "unqueue"];

// The control a `?action=` query focuses on open; unknown actions focus the title.
// Queue and Unqueue have no text box, so their button takes focus.
export function focusSelector(action) {
  if (action === "queue" || action === "unqueue")
    return `[data-action="${action}"] button`;
  return ACTIONS.includes(action)
    ? `[data-action="${action}"] textarea`
    : ".card-title";
}

// The list view under the modal: the last one shown, else the card's board.
export function baseHash(remembered, card) {
  return remembered ?? (card ? boardHash({ repo: card.repo }) : "#/board");
}

// True when a pointer at (x, y) is outside the dialog box, i.e. on its backdrop.
export function onBackdrop(rect, x, y) {
  return x < rect.left || x > rect.right || y < rect.top || y > rect.bottom;
}

function notFound(key, close) {
  return h(
    "div",
    { class: "modal-missing" },
    h(
      "h2",
      {
        class: "modal-title card-title",
        id: "card-modal-title",
        tabindex: "-1",
      },
      "Card not found",
    ),
    h("p", { class: "empty" }, `There is no card ${key} on this server.`),
    h(
      "p",
      {},
      h(
        "button",
        { type: "button", class: "button", onClick: close },
        "Back to the board",
      ),
    ),
  );
}

function loadFailed(err, retry) {
  return h(
    "div",
    { class: "modal-missing" },
    h(
      "h2",
      {
        class: "modal-title card-title",
        id: "card-modal-title",
        tabindex: "-1",
      },
      "Cannot load this card",
    ),
    h("p", { class: "empty" }, sentence(err.message)),
    h(
      "p",
      {},
      h(
        "button",
        { type: "button", class: "button", onClick: retry },
        "Try again",
      ),
    ),
  );
}

const EDIT_FIELDS = [
  "subject",
  "type",
  "parent",
  "summary",
  "ac",
  "branch",
  "pr",
  "agent",
  "model",
];

// The card's own fields as a form over the detail; Save sends only what changed.
function editForm(card, cards, ctx, m) {
  const { api, toast, actor } = ctx;
  const start = editValues(card);
  const errors = {};
  const controls = {};
  const id = (name) => `edit-${name}-error`;
  const text = (name, attrs = {}) =>
    h("input", {
      name,
      type: "text",
      value: start[name],
      autocomplete: "off",
      spellcheck: "false",
      ...attrs,
    });

  controls.subject = text("subject", {
    class: "edit-subject",
    required: true,
    spellcheck: null,
  });
  controls.type = h(
    "select",
    { name: "type" },
    TYPES.map((t) =>
      h("option", { value: t, selected: t === card.type }, LABELS[t]),
    ),
  );
  controls.parent = h(
    "select",
    { name: "parent" },
    parentChoices(
      parentOptions(cards, card.repo, { exclude: card.key, keep: card.parent }),
      card.parent,
    ),
  );
  controls.summary = h("textarea", { name: "summary", rows: 4 });
  controls.summary.value = start.summary;
  controls.ac = h("textarea", { name: "ac", rows: 5 });
  controls.ac.value = start.ac;
  controls.branch = text("branch", { placeholder: "feat/short-name" });
  controls.pr = text("pr", {
    inputmode: "url",
    placeholder: "https://github.com/owner/repo/pull/1",
  });
  controls.agent = text("agent", { placeholder: "claude" });
  controls.model = text("model", { placeholder: "sonnet" });

  const labelled = (name, label, hint) => {
    errors[name] = h("p", { class: "field-error", id: id(name) });
    controls[name].setAttribute("aria-describedby", id(name));
    return h(
      "div",
      { class: `edit-field edit-${name}` },
      field(label, controls[name], hint),
      errors[name],
    );
  };

  const formError = h("p", { class: "form-error", role: "alert" });
  const submit = h(
    "button",
    { type: "submit", class: "button button-primary" },
    "Save changes",
  );

  function showErrors(found) {
    for (const name of EDIT_FIELDS) {
      errors[name].textContent = found[name] ?? "";
      if (found[name]) controls[name].setAttribute("aria-invalid", "true");
      else controls[name].removeAttribute("aria-invalid");
    }
    const first = EDIT_FIELDS.find((name) => found[name]);
    if (first) controls[first].focus();
    return first;
  }

  async function save(e) {
    e.preventDefault();
    const data = new FormData(form);
    const values = Object.fromEntries(
      EDIT_FIELDS.map((name) => [name, String(data.get(name) ?? "")]),
    );
    const patch = editPatch(card, values);
    formError.textContent = "";
    if (showErrors(checkEdit(patch))) return;
    if (Object.keys(patch).length === 0) {
      stopEditing(m, ".card-edit-button");
      toast("No changes to save");
      return;
    }
    setBusy(submit, true);
    dirty.clear();
    try {
      await api.updateCard(card.key, patch, actor);
    } catch (err) {
      dirty.check();
      setBusy(submit, false);
      const message = sentence(err.message);
      const name = errorField(err.message);
      if (name) showErrors({ [name]: message });
      else formError.textContent = message;
      toast(message, "error");
      return;
    }
    toast("Changes saved");
    stopEditing(m, ".card-title");
  }

  const form = h(
    "form",
    {
      class: "card-edit",
      novalidate: true,
      "aria-labelledby": "card-modal-title",
      onSubmit: save,
    },
    h(
      "p",
      { class: "modal-kicker" },
      typeMark(card.type),
      h("span", { class: "card-key" }, card.key),
      h("span", { class: "edit-mark" }, "Editing"),
    ),
    h(
      "h2",
      {
        class: "visually-hidden card-title",
        id: "card-modal-title",
        tabindex: "-1",
      },
      `Edit ${card.key}`,
    ),
    labelled("subject", "Subject"),
    h(
      "div",
      { class: "edit-row" },
      labelled("type", "Type"),
      labelled("parent", "Parent"),
    ),
    labelled("summary", "Summary"),
    labelled("ac", "Acceptance criteria", AC_HINT),
    h(
      "div",
      { class: "edit-row" },
      labelled("branch", "Branch"),
      labelled("pr", "Pull request"),
    ),
    h(
      "div",
      { class: "edit-row" },
      labelled("agent", "Agent", AGENT_HINT),
      labelled("model", "Model", MODEL_HINT),
    ),
    formError,
    h(
      "div",
      { class: "dialog-actions" },
      h(
        "button",
        {
          type: "button",
          class: "button",
          onClick: () => stopEditing(m, ".card-edit-button"),
        },
        "Cancel",
      ),
      submit,
    ),
  );
  const dirty = trackDirty(form);
  return form;
}

async function startEditing(m, card) {
  const { api, toast } = m.ctx;
  let cards;
  try {
    cards = await api.listCards({ repo: card.repo });
  } catch (err) {
    toast(sentence(err.message), "error");
    return;
  }
  m.edit = editForm(card, cards, m.ctx, m);
  m.want = "[name=subject]";
  draw(m);
}

function stopEditing(m, want) {
  m.edit?.removeAttribute("data-dirty");
  m.edit = null;
  m.want = want;
  draw(m);
}

function content(card, ancestors, tree, ctx, m) {
  const { api, toast, actor } = ctx;
  const addChild = h(
    "button",
    {
      type: "button",
      class: "button",
      onClick: () => openCreate(ctx, { repo: card.repo, parent: card.key }),
    },
    "Add child",
  );
  const edit =
    canEdit(card) &&
    h(
      "button",
      {
        type: "button",
        class: "button card-edit-button",
        onClick: () => startEditing(m, card),
      },
      "Edit",
    );
  const detail =
    m.edit ??
    h(
      "article",
      { class: "card-detail" },
      h(
        "p",
        { class: "modal-kicker" },
        typeMark(card.type),
        h("span", { class: "card-key" }, card.key),
        edit,
      ),
      h(
        "h2",
        {
          class: "modal-title card-title",
          id: "card-modal-title",
          tabindex: "-1",
        },
        card.subject,
      ),
      activePick(card) &&
        h(
          "p",
          { class: "pick-label" },
          icon("picked"),
          agentLogo(card.pick.agent),
          h("time", { datetime: card.pick.at }, pickLabel(card.pick)),
        ),
      fields(card),
      card.summary && markdown(card.summary, "summary"),
      section(
        "Acceptance criteria",
        card.ac.length > 0
          ? h(
              "ul",
              { class: "ac" },
              card.ac.map((x) => h("li", {}, x)),
            )
          : h("p", { class: "empty" }, "No acceptance criteria yet"),
      ),
    );
  const body = [
    detail,
    section(
      "Nested cards",
      tree.children.length > 0
        ? branch(tree.children)
        : h("p", { class: "empty" }, "No nested cards yet"),
      h("p", {}, addChild),
    ),
    section("Activity", activity(card)),
  ];
  const forms = actions(card, {
    api,
    toast,
    actor,
    below: descendants(tree),
    to: m.to,
    focusAfter: (name) => {
      m.refocus = name;
    },
  });
  return { crumbs: breadcrumb(card, ancestors, m.base), body, forms };
}

const descendants = (node) =>
  node.children.flatMap((n) => [n.card, ...descendants(n)]);

// One card modal at a time; a new key swaps its content in place.
let modal = null;

function createModal(ctx) {
  const crumbs = h("div", { class: "modal-crumbs" });
  const body = h("div", { class: "modal-body" });
  const foot = h("div", { class: "modal-foot" });
  const dialog = h(
    "dialog",
    { class: "card-modal", "aria-labelledby": "card-modal-title" },
    h(
      "header",
      { class: "modal-head" },
      crumbs,
      h(
        "button",
        {
          type: "button",
          class: "modal-close",
          "aria-label": "Close card",
          title: "Close card",
          onClick: () => dialog.close(),
        },
        icon("close"),
      ),
    ),
    body,
    foot,
  );
  const m = {
    ctx,
    dialog,
    crumbs,
    body,
    foot,
    key: null,
    origin: null,
    opener: document.activeElement,
    base: null,
    focus: null,
    refocus: null,
    want: null,
    edit: null,
    silent: false,
    turn: 0,
    unsubscribe: null,
    expiry: null,
  };
  m.expiry = expiryTimer(() => draw(m));

  // While editing, Escape cancels the edit and the backdrop does nothing.
  dialog.addEventListener("cancel", (e) => {
    if (!m.edit) return;
    e.preventDefault();
    stopEditing(m, ".card-edit-button");
  });

  // Backdrop: the press and the release both land outside the box.
  let pressed = false;
  const outside = (e) =>
    !m.edit &&
    e.target === dialog &&
    onBackdrop(dialog.getBoundingClientRect(), e.clientX, e.clientY);
  dialog.addEventListener("pointerdown", (e) => {
    pressed = outside(e);
  });
  dialog.addEventListener("click", (e) => {
    if (pressed && outside(e)) dialog.close();
    pressed = false;
  });
  dialog.addEventListener("close", () => finish(m), { once: true });

  m.unsubscribe = ctx.api.subscribe(() => draw(m));
  document.body.append(dialog);
  dialog.showModal();
  return m;
}

function finish(m) {
  m.turn++;
  m.expiry.stop();
  m.unsubscribe();
  m.dialog.remove();
  if (modal === m) modal = null;
  if (!m.silent) m.ctx.go(m.base);
  const tile = document.querySelector(`.view [data-key="${m.origin}"]`);
  returnFocus(tile, m.opener)?.focus();
}

// Where focus goes when the modal closes: the control that opened it, while
// it is still in the card's tile, else the tile's subject. A live redraw can
// replace the tile, detaching the opener; that falls back, never throws.
export function returnFocus(tile, opener) {
  if (!tile) return null;
  if (opener?.isConnected && tile.contains(opener)) return opener;
  return tile.querySelector(".card-subject");
}

async function draw(m) {
  const t = ++m.turn;
  m.expiry.stop();
  const { api } = m.ctx;
  const key = m.key;
  let card, ancestors, tree;
  // An empty body (the modal just opened) shows the loader while it waits.
  const stop = loadingIn(m.body, "Loading the card…");
  try {
    card = await api.getCard(key);
    [ancestors, tree] = card
      ? await Promise.all([api.getAncestors(key), api.getTree(key)])
      : [[], null];
  } catch (err) {
    stop();
    if (t !== m.turn) return;
    m.ctx.toast(sentence(err.message), "error");
    clear(m.crumbs);
    m.body.replaceChildren(loadFailed(err, () => draw(m)));
    clear(m.foot);
    m.body.querySelector(".card-title")?.focus();
    return;
  }
  stop();
  if (t !== m.turn) return;

  // The body scrolls on wide screens, the whole sheet on narrow ones.
  const scroll =
    m.focus || m.want ? [0, 0] : [m.body.scrollTop, m.dialog.scrollTop];
  m.dialog.className = `card-modal status-${card?.status ?? "missing"}${m.edit ? " editing" : ""}`;
  if (card) {
    const parts = content(card, ancestors, tree, m.ctx, m);
    m.crumbs.replaceChildren(parts.crumbs);
    if (m.edit && m.body.firstChild === m.edit) {
      // Keep the open edit form (and its focus); refresh what follows it.
      while (m.edit.nextSibling) m.edit.nextSibling.remove();
      m.body.append(...parts.body.slice(1));
    } else m.body.replaceChildren(...parts.body);
    placeForms(m.foot, parts.forms);
    m.expiry.set([card, ...descendants(tree)]);
  } else {
    m.edit = null;
    clear(m.crumbs);
    m.body.replaceChildren(notFound(key, () => m.dialog.close()));
    clear(m.foot);
  }
  [m.body.scrollTop, m.dialog.scrollTop] = scroll;

  const want =
    m.want ??
    (m.refocus ? focusSelector(m.refocus) : m.focus && focusSelector(m.focus));
  m.want = null;
  m.refocus = null;
  m.focus = null;
  if (want)
    (
      m.dialog.querySelector(want) ?? m.dialog.querySelector(".card-title")
    )?.focus();
}

// Opens the card modal for route #/card/:key over the list view at `base`,
// or swaps the open modal to that card.
export function show(ctx, { base }) {
  const { route, session } = ctx;
  const actor = { kind: "human", name: session.user.login };
  const m = modal ?? (modal = createModal({ ...ctx, actor }));
  if (m.key !== route.params.key) {
    m.edit = null;
    clear(m.foot);
  }
  m.key = route.params.key;
  m.origin ??= m.key;
  m.base = base;
  m.focus = route.query.get("action") || "title";
  m.to = route.query.get("to");
  draw(m);
}

// Closes the modal without navigating (the route already left the card).
export function hide() {
  if (!modal) return;
  modal.silent = true;
  modal.dialog.close();
}
