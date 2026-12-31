// The card view: one card's detail, tree and activity in a modal over the
// board, its edit form and its action dialogs (comment, queue, close, unblock).
import {
  clear,
  copyText,
  errorLine,
  h,
  icon,
  iconAction,
  loadingIn,
  modalFocus,
  relabel,
  setBusy,
  withTip,
} from "../lib/dom.js";
import { agentLogo } from "../lib/agents.js";
import { menu } from "../lib/menu.js";
import { markdown, safeHref } from "../lib/markdown.js";
import { shortKey } from "../lib/cardkey.js";
import {
  canClose,
  leaf,
  toQueue,
  toUnqueue,
  unblockTargets,
} from "../lib/rules.js";
import {
  LABELS,
  activePick,
  assignMark,
  boardHash,
  cancelAction,
  expiryTimer,
  hierarchyMark,
  pickTip,
  queuedText,
  retryAction,
  routineMark,
  routineText,
  stageName,
  typeMark,
} from "./board.js";
import { BOARD_STATUSES, STEPS, TYPES } from "../lib/model.js";
import { stepTarget } from "../lib/dnd.js";
import {
  acHint,
  agentHint,
  modelHint,
  assignField,
  checkAssign,
  checkSteps,
  field,
  fieldMessage,
  openCreate,
  parentChoices,
  parentOptions,
  parseAC,
  routineToggle,
  sentence,
  stepFields,
  STEP_FIELDS,
  STEP_KEYS,
  trackDirty,
} from "./create.js";
import { currentStep, ownSteps, stepShown, waitsFor } from "./steps.js";
import { formatDate, getLocale, t, tn } from "../lib/i18n.js";
import { closedLabel, isClosed } from "../lib/review.js";
import { parse } from "../lib/router.js";
import { openConvert } from "./convert.js";
import { reviewNotice } from "./repo-form.js";
import { proposalOf } from "../lib/proposal.js";
import {
  PROPOSAL_ICON,
  openFileProposal,
  proposalLabel,
  proposalTip,
} from "./file-proposal.js";

const VERBS = new Set([
  "created",
  "comment",
  "reply",
  "pick",
  "reorder",
  "close",
  "edit",
  "link",
  "merge",
  "block",
  "queue",
  "unqueue",
  "reinit",
]);

const lower = (label) => label.toLocaleLowerCase(getLocale());

// The server's own writes (the merge check) carry kind "system"; an agent
// working with a member's agent token shows as "member / agent".
export const actorName = (actor) => {
  if (actor.kind === "system") return "CardOut";
  return actor.member ? `${actor.member} / ${actor.name}` : actor.name;
};

export function activityHeading(a) {
  const who = actorName(a.actor);
  if (a.kind === "status" && a.from && a.to)
    return t("activity.moved", {
      who,
      from: lower(LABELS[a.from]),
      to: lower(LABELS[a.to]),
    });
  return t(`activity.${VERBS.has(a.kind) ? a.kind : "changed"}`, { who });
}

export const moveLabel = (to) =>
  t("card.moveTo", { status: lower(LABELS[to]) });

// The server refuses edits to a merged or closed card (UpdateCard).
export const canEdit = (card) =>
  card.status !== "merged" && card.status !== "closed";

// A blocked epic or story with cards unblocks only to verifying or merged, an
// empty one only to initial or queued (rules.js).
export const statusTargets = (card) => unblockTargets(card);

// The unblock form's starting target: the one asked for (a drop on a
// column), else the first.
export const unblockChoice = (targets, to) =>
  targets.includes(to) ? to : targets[0];

export const derivedTip = () => t("card.derivedTip");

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
    dependsOn: (card.dependsOn ?? []).join(", "),
    routine: Boolean(card.routine),
    steps: card.steps ?? null,
  };
}

// Card keys typed into the "Depends on" field: split on commas or spaces,
// upper-cased, without repeats.
export function parseDeps(text) {
  const keys = text
    .split(/[\s,]+/)
    .map((k) => k.trim().toUpperCase())
    .filter(Boolean);
  return [...new Set(keys)];
}

const sameList = (a, b) =>
  a.length === b.length && a.every((x, i) => x === b[i]);

// The step settings that differ between two cards' steps, as [step, key] pairs.
const changedSteps = (a, b) =>
  STEPS.flatMap((step) =>
    STEP_KEYS.filter(
      (key) => String(a?.[step]?.[key]) !== String(b?.[step]?.[key]),
    ).map((key) => [step, key]),
  );

// A PATCH replaces every step, so what the form changed from `start` to
// `typed` goes onto `latest`, the card's steps now; null when none is left.
export function mergeSteps(start, typed, latest) {
  const out = structuredClone(latest ?? {});
  for (const [step, key] of changedSteps(start, typed)) {
    const value = typed?.[step]?.[key];
    out[step] ??= {};
    if (value === undefined) delete out[step][key];
    else out[step][key] = value;
    if (Object.keys(out[step]).length === 0) delete out[step];
  }
  return Object.keys(out).length > 0 ? out : null;
}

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
  const deps = parseDeps(values.dependsOn);
  if (!sameList(deps, card.dependsOn ?? [])) patch.dependsOn = deps;
  if (values.routine !== undefined && values.routine !== Boolean(card.routine))
    patch.routine = values.routine;
  if (changedSteps(card.steps, values.steps).length > 0)
    patch.steps = values.steps;
  return patch;
}

const runes = (text) => [...text].length;
const BRANCH = /^[A-Za-z0-9._/-]+$/;

// The server's limits, checked before sending; field name -> message.
export function checkEdit(patch) {
  const errors = {};
  const tooLong = (text, what, max) =>
    runes(text) > max && t("form.tooLong", { what, n: runes(text), max });
  if (patch.subject !== undefined)
    errors.subject =
      patch.subject === ""
        ? t("form.subjectRequired")
        : tooLong(patch.subject, t("field.subject"), 200);
  if (patch.summary !== undefined)
    errors.summary = tooLong(patch.summary, t("field.summary"), 20000);
  if (patch.ac !== undefined)
    errors.ac =
      patch.ac.length > 100
        ? t("form.tooManyAc", { n: patch.ac.length, max: 100 })
        : patch.ac
            .map((x, i) => tooLong(x, t("form.criterion", { n: i + 1 }), 1000))
            .find(Boolean);
  if (patch.branch)
    errors.branch =
      tooLong(patch.branch, t("field.branch"), 200) ||
      ((!BRANCH.test(patch.branch) ||
        patch.branch.startsWith("-") ||
        patch.branch.includes("..")) &&
        t("form.badBranch"));
  if (patch.pr)
    errors.pr =
      tooLong(patch.pr, t("field.pr"), 2000) ||
      (!safeHref(patch.pr) && t("form.badPr"));
  Object.assign(errors, checkAssign(patch), checkSteps(patch.steps));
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
  [/\bdepend/, "dependsOn"],
];

// The edit field a server error message is about, or null for the whole form.
export function errorField(message) {
  return (
    assignField(message) ??
    ERROR_FIELDS.find(([re]) => re.test(message))?.[1] ??
    null
  );
}

// Each dialog action's send button icon.
const DIALOG_ICONS = {
  comment: "comment",
  close: "archive",
  unblock: "unblock",
};

// A Comment, Close or Unblock dialog in `dialog` (the shared #dialog): one
// required text box under optional controls. Cancel or Escape sends nothing;
// a sent one closes it. On close, focus goes back to `opener` while it is
// still on the page, else to `fallback()`.
export function openActionDialog(
  dialog,
  {
    name,
    title,
    label,
    button,
    primary,
    controls,
    run,
    opener,
    fallback,
    toast,
  },
) {
  const error = errorLine();
  const text = h("textarea", { name: "text", rows: 4, required: true });
  const submit = iconAction("button", {
    type: "submit",
    name: DIALOG_ICONS[name],
    label: button,
    className: primary ? "icon-button-primary" : "",
  });
  const form = h(
    "form",
    {
      class: "card-action",
      dataset: { action: name },
      novalidate: true,
      "aria-labelledby": "card-action-title",
      onInput: () => {
        if (text.value.trim()) form.setAttribute("data-dirty", "");
        else form.removeAttribute("data-dirty");
      },
      onSubmit: async (e) => {
        e.preventDefault();
        if (!text.value.trim()) {
          error.textContent = t("form.required", { what: label });
          text.focus();
          return;
        }
        error.textContent = "";
        setBusy(submit, true);
        try {
          await run(text.value);
        } catch (err) {
          setBusy(submit, false);
          error.textContent = sentence(err.message);
          toast(sentence(err.message), "error");
          text.focus();
          return;
        }
        setBusy(submit, false);
        form.removeAttribute("data-dirty");
        dialog.close();
      },
    },
    h("h2", { class: "dialog-title", id: "card-action-title" }, title),
    controls,
    field(label, text),
    error,
    h(
      "div",
      { class: "dialog-actions" },
      cancelAction(() => dialog.close()),
      submit,
    ),
  );
  dialog.replaceChildren(form);
  dialog.addEventListener("close", () => form.removeAttribute("data-dirty"), {
    once: true,
  });
  modalFocus(dialog, { opener, fallback });
  dialog.showModal();
  text.focus();
  return form;
}

// The queue actions the detail offers and how many cards each would move;
// `below` is every card nested under it (an epic or story with cards acts on
// those; an empty one moves itself).
export function queueActions(card, below = []) {
  return [
    { name: "queue", count: toQueue(card, below).length },
    { name: "unqueue", count: toUnqueue(card, below).length },
  ].filter((a) => a.count > 0);
}

// What Queue or Unqueue does, said over its button; `count` cards would move.
export function queueNote(run, card, count) {
  if (run === "queue")
    return leaf(card)
      ? t("card.queueNote.single")
      : tn("card.queueNote.nested", count);
  return leaf(card)
    ? t("card.unqueueNote.single")
    : tn("card.unqueueNote.nested", count);
}

// The accessible name of Queue or Unqueue; an epic or story with cards moves
// `count` cards.
export function queueLabel(run, card, count) {
  const key = run === "queue" ? "card.queueLabel" : "card.unqueueLabel";
  if (leaf(card)) return t(key);
  return tn(`${key}.n`, count);
}

export function when(at) {
  return h(
    "time",
    { datetime: at },
    formatDate(at, {
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
      hourCycle: "h23",
    }),
  );
}

function status(s, tipId) {
  return stageName(s, { tipId, className: `status-tag status-${s}` });
}

// Whether the modal lies over the dependency flow; its way back then names it.
const overFlow = (base) => parse(base).name === "deps";

function breadcrumb(card, ancestors, base) {
  return h(
    "nav",
    { class: "breadcrumb", "aria-label": t("card.crumbs") },
    h(
      "ol",
      {},
      h(
        "li",
        {},
        h("a", { href: base }, t(overFlow(base) ? "nav.deps" : "nav.board")),
      ),
      ancestors.map((a) =>
        h(
          "li",
          {},
          h("a", { href: `#/card/${a.key}` }, shortKey(a), " ", a.subject),
        ),
      ),
      h("li", { "aria-current": "page" }, shortKey(card)),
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

// The GitHub issue a card is linked to, as #number linking to it.
export function issueLink(issue) {
  const text = `#${issue.number}`;
  const href = safeHref(issue.url);
  return href
    ? h("a", { href, rel: "noopener noreferrer", target: "_blank" }, text)
    : text;
}

// The GitHub issue field: its link and, while the sync to it fails, why and
// when it is tried again.
export function issueField(issue) {
  if (!issue.sync) return issueLink(issue);
  return h(
    "span",
    { class: "issue-field" },
    issueLink(issue),
    syncFailure("card.sync.failing", issue.sync),
  );
}

// The same field while the issue is still to be created: waiting, or why the
// last attempt failed and when the next one is.
export function issuePendingField({ sync }) {
  return sync
    ? syncFailure("card.issue.failing", sync)
    : t("card.issue.waiting");
}

function syncFailure(text, sync) {
  const tries = tn("card.sync.attempts", sync.attempts);
  return h(
    "span",
    { class: "issue-sync" },
    t(text, { tries, error: sync.error }),
    sync.nextAt ? [t("card.sync.next"), when(sync.nextAt)] : null,
  );
}

function statusValue(card) {
  const tipId = `stage-tip-${card.key}`;
  if (!card.derived) return status(card.status, tipId);
  return withTip(
    h(
      "span",
      { class: "status-derived" },
      status(card.status, tipId),
      h("span", { class: "derived-note" }, t("card.derived")),
    ),
    derivedTip(),
  );
}

// Who holds the card now, or who it waits for; an epic or story only while
// its goal is verified.
function holder(card) {
  const pick = activePick(card);
  const waits = waitsFor(card);
  const nobody = () => h("span", { class: "field-none" }, t("card.nobody"));
  if (waits)
    return h(
      "span",
      { class: "stack-field" },
      nobody(),
      h("span", { class: "stack-note" }, waits),
    );
  if (!pick) return nobody();
  return h(
    "span",
    { class: "pick-label" },
    icon("picked"),
    agentLogo(pick.agent),
    h("time", { datetime: pick.at }, pickTip(pick)),
  );
}

// The card a stacked card's branch is built on, linked, with a note while
// its merge check waits for that base to merge. `base` is the base card, or
// null when it could not be read (then only its key is shown).
export function stackField(card, base = null) {
  const key = card.stackedOn;
  const link = h(
    "a",
    { class: "parent-link", href: `#/card/${key}` },
    base ? `${shortKey(key)} ${base.subject}` : shortKey(key),
  );
  const ended = (c) => c.status === "merged" || c.status === "closed";
  if (!base || ended(base) || ended(card)) return link;
  return h(
    "span",
    { class: "stack-field" },
    link,
    h(
      "span",
      { class: "stack-note" },
      t("card.stackPaused", { key: shortKey(key) }),
    ),
  );
}

// The cards this one depends on, each linked, with why it still waits on
// one: not yet passed or merged, or closed. `deps` are the dependency cards
// read so far (key -> card); a missing one shows only its key.
export function dependsField(card, deps = {}) {
  const waiting = new Set(card.waitingOn ?? []);
  const closed = new Set(card.closedDeps ?? []);
  return h(
    "ul",
    { class: "depends-field" },
    card.dependsOn.map((key) => {
      const dep = deps[key];
      const note = closed.has(key)
        ? h("span", { class: "stack-note wait-closed" }, t("card.depClosed"))
        : waiting.has(key) &&
          h("span", { class: "stack-note" }, t("card.depWaiting"));
      return h(
        "li",
        { class: "stack-field" },
        h(
          "a",
          { class: "parent-link", href: `#/card/${key}` },
          dep ? `${shortKey(key)} ${dep.subject}` : shortKey(key),
        ),
        note,
      );
    }),
  );
}

// The card's facts under its title: where it sits and who holds it first,
// then how it is assigned and where its work lives. `parent` is the
// nearest ancestor ({ key, subject }), when there is one; `base` is the card
// it is stacked on, when it is; `deps` the cards it depends on (key -> card).
export function fields(card, parent = null, base = null, deps = {}) {
  const step = stepShown(card);
  const rows = [
    parent && [
      t("field.parent"),
      h(
        "a",
        { class: "parent-link", href: `#/card/${parent.key}` },
        `${shortKey(parent)} ${parent.subject}`,
      ),
    ],
    card.hierarchyViolation && [
      t("board.misplaced"),
      h("span", { class: "hierarchy-reason" }, card.hierarchyViolation),
    ],
    card.stackedOn && [t("field.stackedOn"), stackField(card, base)],
    card.dependsOn?.length > 0 && [
      t("field.dependsOn"),
      dependsField(card, deps),
    ],
    (!card.derived || activePick(card) || waitsFor(card)) && [
      t("field.holder"),
      holder(card),
    ],
    card.agent && [t("field.agent"), h("code", {}, card.agent)],
    card.model && [t("field.model"), h("code", {}, card.model)],
    step && [t("field.step"), currentStep(step)],
    card.steps && [t("field.steps"), ownSteps(card.steps)],
    card.routine && [
      t("field.routine"),
      h("span", { class: "routine-text" }, routineText(card)),
    ],
    card.branch && [t("field.branch"), h("code", {}, card.branch)],
    card.pr && [t("field.pr"), link(card.pr)],
    card.issue && [t("field.issue"), issueField(card.issue)],
    card.issuePending && [
      t("field.issue"),
      issuePendingField(card.issuePending),
    ],
  ].filter(Boolean);
  return h(
    "dl",
    { class: "fields" },
    rows.map(([term, value]) =>
      h("div", {}, h("dt", {}, term), h("dd", {}, value)),
    ),
  );
}

// The full key beside the short one, with a button that copies it;
// onCopy(key, code) runs on a click.
export function fullKeyChip(card, onCopy) {
  const code = h("code", { class: "card-full-key" }, card.key);
  return h(
    "span",
    { class: "full-key" },
    code,
    iconAction("button", {
      name: "copy",
      label: t("card.copyKey", { key: card.key }),
      tip: t("card.copyKeyTip"),
      className: "copy-key",
      onClick: () => onCopy(card.key, code),
    }),
  );
}

// Copies a card's full key, or selects it and says how when the browser
// refuses the clipboard.
export async function copyKey(key, code, toast, clipboard) {
  if (await copyText(key, clipboard)) {
    toast(t("card.keyCopied", { key }));
    return true;
  }
  globalThis.getSelection?.()?.selectAllChildren(code);
  toast(t("setup.copyBlocked"));
  return false;
}

// The card itself, most important first: type, key and status, the subject,
// its facts and summary, then the acceptance criteria. onCopy copies the
// full key (see fullKeyChip).
export function detail(
  card,
  parent = null,
  base = null,
  deps = {},
  onCopy = () => {},
) {
  return h(
    "article",
    { class: "card-detail" },
    h(
      "p",
      { class: "modal-kicker" },
      typeMark(card.type),
      h("span", { class: "card-key" }, shortKey(card)),
      statusValue(card),
      hierarchyMark(card),
      fullKeyChip(card, onCopy),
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
    fields(card, parent, base, deps),
    card.summary && markdown(card.summary, "summary", { repo: card.repo }),
    section(
      t("field.ac"),
      card.ac.length > 0
        ? h(
            "ul",
            { class: "ac" },
            card.ac.map((x) => h("li", {}, x)),
          )
        : h("p", { class: "empty" }, t("card.noAc")),
    ),
  );
}

export function miniCard(card) {
  const pick = activePick(card);
  return h(
    "div",
    {
      class: `mini-card status-${card.status}${pick ? " picked" : ""}`,
      dataset: { type: card.type },
    },
    h("span", { class: "card-key" }, shortKey(card)),
    h("a", { class: "card-subject", href: `#/card/${card.key}` }, card.subject),
    routineMark(card),
    assignMark(card),
    hierarchyMark(card),
    h(
      "span",
      { class: "card-foot" },
      typeMark(card.type),
      pick &&
        withTip(
          h(
            "span",
            { class: "pick-mark", role: "img", "aria-label": pickTip(pick) },
            icon("picked"),
            agentLogo(pick.agent),
          ),
          pickTip(pick),
          { named: true },
        ),
      status(card.status, `stage-tip-mini-${card.key}`),
    ),
  );
}

function branch(children) {
  return h(
    "ol",
    { class: "tree" },
    children.map((n) =>
      h(
        "li",
        {},
        miniCard(n.card),
        n.children.length > 0 && branch(n.children),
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
          a.text && markdown(a.text, "event-text", { repo: card.repo }),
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

// Where the card sits in its board column: the keys of that column's cards,
// in rank order, from `all` (the repository's cards). null when the card is
// not on a board column (blocked, closed) or not in `all`.
export function columnKeys(card, all = []) {
  if (!BOARD_STATUSES.includes(card.status)) return null;
  const keys = all.filter((c) => c.status === card.status).map((c) => c.key);
  return keys.includes(card.key) ? keys : null;
}

// The step a human takes next on a card, in order of precedence: the first
// that applies is the foot's one primary action, its name written out.
export const NEXT_STEPS = ["propose", "unblock", "queue"];

// Marks the next step of `list` primary and moves it to the end of the row,
// where the eye lands last; the rest keep their order.
export function withNextStep(list) {
  const step = NEXT_STEPS.map((n) =>
    list.find((a) => a.name === n && !a.disabled),
  ).find(Boolean);
  if (!step) return list;
  return [...list.filter((a) => a !== step), { ...step, primary: true }];
}

// The foot's icon actions after Comment, in order; only those that apply,
// the next step (withNextStep) last.
// `below` is every card nested under it (an epic or story queues those);
// `column` is its board column's keys (columnKeys), which adds Up and Down;
// `closed`, a repository that is not approved, turns off what files or queues cards.
export function cardActions(card, below = [], column = null, closed = false) {
  const at = column?.indexOf(card.key) ?? -1;
  const off = (a) =>
    closed
      ? {
          ...a,
          label: closedLabel(a.label),
          tip: closedLabel(a.label),
          disabled: true,
        }
      : a;
  return withNextStep(
    [
      canEdit(card) && { name: "edit", icon: "edit", label: t("card.edit") },
      canEdit(card) && {
        name: "convert",
        icon: "convert",
        label: t("card.convert"),
      },
      card.status !== "closed" &&
        off({
          name: "child",
          icon: "add",
          label: t("card.addChild"),
        }),
      at !== -1 && {
        name: "up",
        icon: "up",
        label: t("menu.up"),
        disabled: at === 0,
      },
      at !== -1 && {
        name: "down",
        icon: "down",
        label: t("menu.down"),
        disabled: at === column.length - 1,
      },
      ...queueActions(card, below).map(({ name, count }) => {
        const action = {
          name,
          icon: name,
          label: queueLabel(name, card, count),
          tip: t("card.queueTip", {
            label: queueLabel(name, card, count),
            note: queueNote(name, card, count),
          }),
        };
        return name === "queue" ? off(action) : action;
      }),
      proposalOf(card) &&
        off({
          name: "propose",
          icon: PROPOSAL_ICON,
          label: proposalLabel(),
          tip: proposalTip(),
        }),
      statusTargets(card).length > 0 && {
        name: "unblock",
        icon: "unblock",
        label: t("card.unblock"),
      },
      canClose(card) && {
        name: "close",
        icon: "archive",
        label: t("card.close"),
      },
    ].filter(Boolean),
  );
}

// The actions a card needs least, folded into one ⋯ menu so the row stays a
// few icons: they reshape or reorder it rather than move its work on.
export const MORE_ACTIONS = ["convert", "child", "up", "down"];

// Every action that applies is an icon button in one toolbar, on every
// screen, named in its tip: the frequent ones side by side, MORE_ACTIONS in
// a ⋯ menu (its trigger is data-action="more"), and the next step last as the
// accent stamp. onAct(name) runs one. → the toolbar.
export function actionBar(list, onAct) {
  const button = (a) =>
    iconAction("button", {
      name: a.icon,
      label: a.label,
      tip: a.tip,
      className: a.primary ? "icon-button-primary card-next" : "",
      disabled: a.disabled,
      dataset: { action: a.name },
      onClick: () => onAct(a.name),
    });
  const folded = (a) => !a.primary && MORE_ACTIONS.includes(a.name);
  const extra = list.filter(folded);
  const more =
    extra.length > 0 &&
    menu({
      label: t("card.more"),
      buttonClass: "card-more-button",
      panelClass: "tile-menu card-more-menu",
      items: extra.map(button),
    });
  if (more) more.button.dataset.action = "more";
  const shown = list.filter((a) => !folded(a));
  return h(
    "div",
    {
      class: "card-actions",
      role: "toolbar",
      "aria-label": t("board.menu.tip"),
    },
    shown.filter((a) => !a.primary).map(button),
    more && [more.button, more.panel],
    shown.filter((a) => a.primary).map(button),
  );
}

// Comment, Close and Unblock take a text and open in a dialog; Convert opens
// its own.
export const DIALOG_ACTIONS = ["comment", "close", "unblock", "convert"];
export const ACTIONS = [
  ...DIALOG_ACTIONS,
  "queue",
  "unqueue",
  "edit",
  "child",
  "up",
  "down",
  "propose",
];

// The control a `?action=` query focuses on open: its icon button (a dialog
// action then opens over it), or the ⋯ menu's trigger for one folded into
// it; unknown actions focus the title.
export function focusSelector(action) {
  if (!ACTIONS.includes(action)) return ".card-title";
  return MORE_ACTIONS.includes(action)
    ? '.modal-foot [data-action="more"]'
    : `.modal-foot [data-action="${action}"]`;
}

// The list view under the modal: the last one shown, else the card's board.
// The repository a short key in #/card/CO-<ID> is in: its own ?repo=, else
// the list view's below it; null leaves it to the server (the only match).
export function shortKeyRepo(query, listHash) {
  const own = query.get("repo");
  if (own) return own;
  const at = listHash?.indexOf("?") ?? -1;
  return at === -1
    ? null
    : new URLSearchParams(listHash.slice(at + 1)).get("repo");
}

// The card route for a full key, keeping the query but the ?repo= a short
// key needed.
export function cardHash(key, query) {
  const q = new URLSearchParams(query);
  q.delete("repo");
  const rest = String(q);
  return `#/card/${key}${rest ? `?${rest}` : ""}`;
}

export function baseHash(remembered, card) {
  return remembered ?? (card ? boardHash({ repo: card.repo }) : "#/board");
}

// True when a pointer at (x, y) is outside the dialog box, i.e. on its backdrop.
export function onBackdrop(rect, x, y) {
  return x < rect.left || x > rect.right || y < rect.top || y > rect.bottom;
}

function notFound(key, base, close) {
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
      t("card.notFound"),
    ),
    h("p", { class: "empty" }, t("card.notFound.text", { key })),
    h(
      "p",
      {},
      iconAction("button", {
        name: overFlow(base) ? "deps" : "board",
        label: t(overFlow(base) ? "card.backToDeps" : "card.backToBoard"),
        onClick: close,
      }),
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
      t("card.loadError"),
    ),
    h("p", { class: "empty" }, sentence(err.message)),
    h("p", {}, retryAction(retry)),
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
  "dependsOn",
];
const ERROR_NAMES = [...EDIT_FIELDS, ...STEP_FIELDS];

// The card's own fields as a form over the detail; Save sends only what changed.
function editForm(card, cards, ctx, m) {
  const { api, toast } = ctx;
  const start = editValues(card);
  const steps = stepFields(start.steps, "edit");
  const errors = { ...steps.errors };
  const controls = { ...steps.controls };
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
    TYPES.map((v) =>
      h("option", { value: v, selected: v === card.type }, LABELS[v]),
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
  controls.branch = text("branch", {
    placeholder: t("card.branchPlaceholder"),
  });
  controls.pr = text("pr", {
    inputmode: "url",
    placeholder: "https://github.com/owner/repo/pull/1",
  });
  controls.agent = text("agent", { placeholder: "claude" });
  controls.model = text("model", { placeholder: "sonnet" });
  controls.dependsOn = text("dependsOn", {
    placeholder: t("card.dependsPlaceholder"),
  });
  const routine = routineToggle(controls.type, card.type, start.routine);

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

  const formError = errorLine();
  const submit = iconAction("button", {
    type: "submit",
    name: "check",
    label: t("card.save"),
    className: "icon-button-primary",
  });

  function showErrors(found) {
    for (const name of ERROR_NAMES) {
      errors[name].textContent = found[name] ?? "";
      if (found[name]) controls[name].setAttribute("aria-invalid", "true");
      else controls[name].removeAttribute("aria-invalid");
    }
    const first = ERROR_NAMES.find((name) => found[name]);
    if (STEP_FIELDS.includes(first)) steps.field.open = true;
    if (first) controls[first].focus();
    return first;
  }

  async function save(e) {
    e.preventDefault();
    const data = new FormData(form);
    const values = Object.fromEntries(
      EDIT_FIELDS.map((name) => [name, String(data.get(name) ?? "")]),
    );
    values.routine = routine.input.checked;
    values.steps = steps.value();
    const patch = editPatch(card, values);
    formError.textContent = "";
    if (showErrors(checkEdit(patch))) return;
    if (Object.keys(patch).length === 0) {
      stopEditing(m, EDIT_BUTTON);
      toast(t("card.noChanges"));
      return;
    }
    setBusy(submit, true);
    dirty.clear();
    try {
      // Read again here: the page may lag behind another person's edit.
      if (patch.steps !== undefined) {
        const latest = await api.getCard(card.key);
        patch.steps = mergeSteps(card.steps, values.steps, latest?.steps);
      }
      await api.updateCard(card.key, patch);
    } catch (err) {
      dirty.check();
      setBusy(submit, false);
      const message = sentence(err.message);
      const name = errorField(err.message);
      if (name) showErrors({ [name]: fieldMessage(err.message) });
      else formError.textContent = message;
      toast(message, "error");
      return;
    }
    toast(t("card.saved"));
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
      h("span", { class: "card-key" }, shortKey(card)),
      h("span", { class: "edit-mark" }, t("card.editing")),
    ),
    h(
      "h2",
      {
        class: "visually-hidden card-title",
        id: "card-modal-title",
        tabindex: "-1",
      },
      t("card.editTitle", { key: shortKey(card) }),
    ),
    labelled("subject", t("field.subject")),
    h(
      "div",
      { class: "edit-row" },
      labelled("type", t("field.type")),
      labelled("parent", t("field.parent")),
    ),
    labelled("summary", t("field.summary")),
    labelled("ac", t("field.ac"), acHint()),
    h(
      "div",
      { class: "edit-row" },
      labelled("branch", t("field.branch")),
      labelled("pr", t("field.pr")),
    ),
    h(
      "div",
      { class: "edit-row" },
      labelled("agent", t("field.agent"), agentHint()),
      labelled("model", t("field.model"), modelHint()),
    ),
    steps.field,
    labelled("dependsOn", t("field.dependsOn")),
    routine.field,
    formError,
    h(
      "div",
      { class: "dialog-actions" },
      cancelAction(() => stopEditing(m, EDIT_BUTTON)),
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

function content(card, ancestors, tree, base, deps, column, repo, m) {
  const below = descendants(tree);
  const body = [
    !m.edit && reviewNotice(repo),
    m.edit ??
      detail(card, ancestors.at(-1) ?? null, base, deps, (key, code) =>
        copyKey(key, code, m.ctx.toast),
      ),
    section(
      t("card.nested"),
      tree.children.length > 0
        ? branch(tree.children)
        : h("p", { class: "empty" }, t("card.noNested")),
    ),
    section(t("card.activity"), activity(card)),
  ].filter(Boolean);
  const bar = actionBar(
    cardActions(card, below, column, isClosed(repo)),
    (name) => act(m, name),
  );
  return { crumbs: breadcrumb(card, ancestors, m.base), body, bar };
}

// Runs one action of the shown card: Comment, Close and Unblock open the
// shared dialog; the rest act at once. A sent Close or Unblock removes its
// own button, so the redraw it causes focuses the title instead.
function act(m, name) {
  const { card } = m.shown;
  const { api, toast } = m.ctx;
  // An action from the ⋯ menu hands focus back to its trigger: the item
  // itself hides with the menu.
  const button = m.foot.querySelector(
    MORE_ACTIONS.includes(name)
      ? '[data-action="more"]'
      : `[data-action="${name}"]`,
  );
  const title = () => m.dialog.querySelector(".card-title");
  const dialog = (spec) =>
    openActionDialog(document.getElementById("dialog"), {
      name,
      toast,
      opener: button,
      fallback: title,
      ...spec,
    });

  if (name === "edit") return startEditing(m, card);
  if (name === "child")
    return openCreate(m.ctx, { repo: card.repo, parent: card.key });
  if (name === "queue" || name === "unqueue") return queueRun(m, name, button);
  if (name === "up" || name === "down") return moveRun(m, name, button);
  if (name === "convert")
    return openConvert(document.getElementById("dialog"), {
      card,
      nested: m.shown.below.length > 0,
      api,
      toast,
      opener: button,
      fallback: title,
      onDone: () => {
        m.want = ".card-title";
      },
    });
  if (name === "propose")
    return openFileProposal(document.getElementById("dialog"), {
      card,
      roots: proposalOf(card),
      api,
      toast,
      opener: button,
      fallback: title,
      refresh: () => draw(m),
    });
  if (name === "comment")
    return dialog({
      title: t("card.commentTitle", { key: shortKey(card) }),
      label: t("card.comment"),
      button: t("card.addComment"),
      primary: true,
      opener: m.comment,
      run: async (text) => {
        await api.comment(card.key, text);
        toast(t("card.commentAdded"));
      },
    });
  if (name === "close")
    return dialog({
      title: t("card.closeTitle", { key: shortKey(card) }),
      label: t("card.reason"),
      button: t("card.close"),
      run: async (text) => {
        await api.close(card.key, text);
        m.want = ".card-title";
        toast(t("card.closed"));
      },
    });
  if (name === "unblock") {
    // A closed repository queues no card, so it is not offered.
    const targets = statusTargets(card).filter(
      (s) => !(m.shown.closed && s === "queued"),
    );
    const choice = unblockChoice(targets, m.to);
    const select = h(
      "select",
      { name: "to" },
      targets.map((s) =>
        h("option", { value: s, selected: s === choice }, LABELS[s]),
      ),
    );
    const form = dialog({
      title: t("card.unblockTitle", { key: shortKey(card) }),
      label: t("card.reason"),
      button: moveLabel(choice),
      controls: field(t("card.moveToField"), select),
      run: async (text) => {
        const to = select.value;
        await api.unblock(card.key, to, text);
        m.want = ".card-title";
        toast(t("card.moved", { status: lower(LABELS[to]) }));
      },
    });
    select.addEventListener("change", () => {
      relabel(
        form.querySelector("button[type=submit]"),
        moveLabel(select.value),
      );
    });
  }
}

// Queue or Unqueue: no text to type. Afterwards focus moves to the card's
// other queue action, the control left after the move. It is set once the
// write lands, so a redraw for another change meanwhile does not use it.
async function queueRun(m, name, button) {
  const { card } = m.shown;
  const { api, toast } = m.ctx;
  setBusy(button, true);
  try {
    const call = name === "queue" ? api.queueCard : api.unqueueCard;
    const moved = await call(card.key);
    m.refocus = name === "queue" ? "unqueue" : "queue";
    toast(queuedText(name, moved.length));
  } catch (err) {
    toast(sentence(err.message), "error");
    button.focus();
  } finally {
    setBusy(button, false);
  }
}

// Up or Down: one place in the card's board column, as the board's menu
// moves it. Focus stays on the button; at an end of the column it is disabled
// on the redraw, so focus goes to the other one.
async function moveRun(m, name, button) {
  const { card, column } = m.shown;
  const { api, toast } = m.ctx;
  const target = stepTarget(column ?? [], card.key, name === "up" ? -1 : 1);
  if (!target) return;
  setBusy(button, true);
  try {
    await api.moveCard(card.key, target);
    const at = column.indexOf(card.key) + (name === "up" ? -1 : 1);
    const end = name === "up" ? at === 0 : at === column.length - 1;
    m.refocus = end ? (name === "up" ? "down" : "up") : name;
  } catch (err) {
    toast(sentence(err.message), "error");
  } finally {
    setBusy(button, false);
  }
}

const EDIT_BUTTON = '.modal-foot [data-action="edit"]';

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
      iconAction("button", {
        name: "close",
        label: t("card.closeView"),
        className: "modal-close",
        onClick: () => dialog.close(),
      }),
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
    shown: null,
    comment: null,
    silent: false,
    turn: 0,
    unsubscribe: null,
    expiry: null,
  };
  m.expiry = expiryTimer(() => draw(m));
  m.comment = iconAction("button", {
    name: "comment",
    label: t("card.comment"),
    className: "comment-button",
    dataset: { action: "comment" },
    onClick: () => act(m, "comment"),
  });

  // While editing, Escape cancels the edit and the backdrop does nothing.
  dialog.addEventListener("cancel", (e) => {
    if (!m.edit) return;
    e.preventDefault();
    stopEditing(m, EDIT_BUTTON);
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
  modalFocus(dialog, { opener: null });
  dialog.showModal();
  return m;
}

function finish(m) {
  m.turn++;
  m.expiry.stop();
  m.unsubscribe();
  const action = document.getElementById("dialog");
  if (action?.open && action.querySelector(".card-action")) action.close();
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

// The cards card depends on, key -> card; one that cannot be read is left out.
async function readDeps(api, card) {
  const keys = card.dependsOn ?? [];
  const read = await Promise.all(
    keys.map((k) => api.getCard(k).catch(() => null)),
  );
  return Object.fromEntries(read.filter(Boolean).map((c) => [c.key, c]));
}

async function draw(m) {
  const mine = ++m.turn;
  m.expiry.stop();
  const { api } = m.ctx;
  const key = m.key;
  let card, ancestors, tree, base, deps, all, repos;
  // An empty body (the modal just opened) shows the loader while it waits.
  const stop = loadingIn(m.body, t("card.loading"));
  try {
    card = await api.getCard(key);
    [ancestors, tree, base, deps, all, repos] = card
      ? await Promise.all([
          api.getAncestors(key),
          api.getTree(key),
          card.stackedOn ? api.getCard(card.stackedOn) : null,
          readDeps(api, card),
          BOARD_STATUSES.includes(card.status)
            ? api.listCards({ repo: card.repo })
            : [],
          // Only for its review state: without it the server still refuses.
          api.listRepos().catch(() => []),
        ])
      : [[], null, null, {}, [], []];
  } catch (err) {
    stop();
    if (mine !== m.turn) return;
    m.ctx.toast(sentence(err.message), "error");
    // A background refetch of the card on screen leaves it there.
    if (m.shown?.card.key === key) return;
    clear(m.crumbs);
    m.body.replaceChildren(loadFailed(err, () => draw(m)));
    clear(m.foot);
    m.body.querySelector(".card-title")?.focus();
    return;
  }
  stop();
  if (mine !== m.turn) return;

  // The body scrolls on wide screens, the whole sheet on narrow ones.
  const scroll =
    m.focus || m.want ? [0, 0] : [m.body.scrollTop, m.dialog.scrollTop];
  m.dialog.className = `card-modal status-${card?.status ?? "missing"}${m.edit ? " editing" : ""}`;
  if (card) {
    const column = columnKeys(card, all);
    const repo = repos.find((r) => r.hash === card.repo);
    const parts = content(card, ancestors, tree, base, deps, column, repo, m);
    m.shown = {
      card,
      below: descendants(tree),
      column,
      closed: isClosed(repo),
    };
    m.crumbs.replaceChildren(parts.crumbs);
    if (m.edit && m.body.firstChild === m.edit) {
      // Keep the open edit form (and its focus); refresh what follows it.
      while (m.edit.nextSibling) m.edit.nextSibling.remove();
      m.body.append(...parts.body.slice(1));
    } else m.body.replaceChildren(...parts.body);
    placeBar(m, m.edit ? null : parts.bar);
    m.expiry.set([card, ...descendants(tree)]);
  } else {
    m.edit = null;
    m.shown = null;
    clear(m.crumbs);
    m.body.replaceChildren(notFound(key, m.base, () => m.dialog.close()));
    clear(m.foot);
  }
  [m.body.scrollTop, m.dialog.scrollTop] = scroll;

  const want =
    m.want ??
    (m.refocus ? focusSelector(m.refocus) : m.focus && focusSelector(m.focus));
  const open =
    card && !m.edit && DIALOG_ACTIONS.includes(m.focus) ? m.focus : null;
  m.want = null;
  m.refocus = null;
  m.focus = null;
  if (want) {
    const title = m.dialog.querySelector(".card-title");
    const el = m.dialog.querySelector(want) ?? title;
    el?.focus();
    if (document.activeElement !== el) title?.focus();
  }
  if (open && m.foot.querySelector(`[data-action="${open}"]`)) act(m, open);
}

// The foot: Comment, then the icon actions; none while editing. Comment is
// one button for the modal's life, so a redraw never takes its focus; focus
// on an action moves to the same action in the new toolbar (the ⋯ trigger for
// one in its menu), else (it is gone or disabled) to Comment, so it never
// drops to the page.
function placeBar(m, bar) {
  if (!bar) return clear(m.foot);
  if (m.foot.firstChild !== m.comment) m.foot.replaceChildren(m.comment);
  const old = m.foot.querySelector(".card-actions");
  const active = old?.contains(document.activeElement)
    ? document.activeElement
    : null;
  const held = active?.closest("[data-action]")?.dataset.action;
  if (old) old.replaceWith(bar);
  else m.foot.append(bar);
  // An action in the ⋯ menu hands focus to its trigger: the menu closed.
  const spot = MORE_ACTIONS.includes(held) ? "more" : held;
  const next = spot ? bar.querySelector(`[data-action="${spot}"]`) : null;
  if (next && !next.disabled) next.focus();
  else if (active) m.comment.focus();
}

// Opens the card modal for route #/card/:key over the list view at `base`,
// or swaps the open modal to that card.
export function show(ctx, { base }) {
  const { route, session } = ctx;
  const m = modal ?? (modal = createModal(ctx));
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
// → a promise that settles once it is gone, or null when none was open.
export function hide() {
  if (!modal) return null;
  const { dialog } = modal;
  modal.silent = true;
  const gone = new Promise((done) =>
    dialog.addEventListener("close", () => done(), { once: true }),
  );
  dialog.close();
  return gone;
}
