// The Blocked and Closed views: the cards waiting on a person, grouped by
// cause, with replies, retries, batch actions and the recent run reports.
import { clear, h, iconAction, withTip } from "../lib/dom.js";
import {
  blockEvent,
  blockSummary,
  causeGroup,
  causeLabel,
  noReason,
} from "../lib/blockreason.js";
import { enableDrag } from "../lib/dnd.js";
import { SIDE_STATUSES } from "../lib/model.js";
import { emptyGoal, nests, unblockTargets } from "../lib/rules.js";
import {
  LABELS,
  blockedOf,
  cancelAction,
  carry,
  cardFace,
  enableDrops,
  heldRedraw,
  loadOrShow,
  parseBoardQuery,
  sideCounts,
  sideLinks,
  stageName,
  subbar,
  typeMark,
} from "./board.js";
import { formatDate, getLocale, t, tn } from "../lib/i18n.js";
import { markdown, safeHref } from "../lib/markdown.js";
import { shortKey } from "../lib/cardkey.js";
import { batchResults, createBatch } from "./batch.js";
import { acHint, field, parseAC } from "./create.js";
import { checkEdit } from "./card.js";
import { proposalOf } from "../lib/proposal.js";
import { isClosed } from "../lib/review.js";
import { reviewNotice } from "./repo-form.js";
import { openFileProposal, proposalButton } from "./file-proposal.js";

export { noReason };

const UNITS = [
  ["year", 365 * 24 * 3600],
  ["month", 30 * 24 * 3600],
  ["week", 7 * 24 * 3600],
  ["day", 24 * 3600],
  ["hour", 3600],
  ["minute", 60],
];

export function relativeTime(at, now = new Date()) {
  const seconds = (new Date(at) - now) / 1000;
  const fmt = new Intl.RelativeTimeFormat(getLocale(), { numeric: "auto" });
  for (const [unit, size] of UNITS)
    if (Math.abs(seconds) >= size)
      return fmt.format(Math.round(seconds / size), unit);
  return t("time.justNow");
}

export function absoluteTime(at) {
  return formatDate(at, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });
}

export const unblockHash = (card) => `#/card/${card.key}?action=unblock`;

// A reason longer than this many lines or characters, or one with a fenced
// code block, starts folded.
const FOLD_LINES = 6;
const FOLD_CHARS = 400;

export function isLongReason(text) {
  return (
    text.split("\n").length > FOLD_LINES ||
    text.length > FOLD_CHARS ||
    /^ {0,3}(```|~~~)/m.test(text)
  );
}

// Why a card is blocked, as Markdown; a long reason folds behind its
// one-line summary and opens in place.
export function blockReasonView(card) {
  const text = blockEvent(card)?.text?.trim();
  if (!text)
    return h("p", { class: "block-reason block-reason-none" }, noReason());
  const body = markdown(text, "block-reason", { repo: card.repo });
  if (!isLongReason(text)) return body;
  return h(
    "details",
    { class: "block-reason-fold" },
    h(
      "summary",
      { class: "block-reason-summary" },
      h("span", { class: "block-reason-gist" }, blockSummary(card).text ?? ""),
      " ",
      h("span", { class: "block-reason-expand" }, t("status.reasonExpand")),
      h("span", { class: "block-reason-collapse" }, t("status.reasonCollapse")),
    ),
    body,
  );
}

// The status a reply unblocks to unless the human picks another: a
// review-round limit goes back to processing for the reviewer's changes, a
// goal with gaps back to verifying, anything else to queued for the next
// agent; the first target when that one is not offered.
export function defaultTarget(card, targets = unblockTargets(card)) {
  const want =
    card.blockCause === "review_limit"
      ? "processing"
      : card.blockCause === "gaps"
        ? "verifying"
        : "queued";
  return targets.includes(want) ? want : targets[0];
}

// An empty goal blocked on its proposal: Approve or Reject, not a target.
export const decidesProposal = (card) =>
  emptyGoal(card) && card.blockCause === "proposal";

// A card the board blocked at its pick for having no acceptance criteria.
export const needsAc = (card) => card.blockCause === "missing_ac";

// A card blocked because the card it is stacked on was closed without
// merging, still stacked on it: unblocking it clears the stack first.
export const clearsStack = (card) =>
  card.blockCause === "base_closed" && !!card.stackedOn;

const sameList = (a, b) =>
  a.length === b.length && a.every((x, i) => x === b[i]);

// The form a decision row opens in place: a reply, then Unblock to the
// chosen target (Approve to queued or Reject to initial for a proposal) or
// Close. Every send needs a reply. onSend(to, text): to is null for Close.
// A missing_ac card also gets its criteria, one per line, saved on their own
// with onSaveAc(ac): saving never moves the card, and Unblock waits until
// the saved criteria are not empty and no edit is left unsaved. A card that
// clearsStack says so, and its Unblock clears the stack and unblocks.
export function replyForm(
  card,
  { onSend, onCancel, onSaveAc = null, text: typed = "", ac: draft = null },
) {
  const targets = unblockTargets(card);
  const choice = defaultTarget(card, targets);
  const text = h("textarea", {
    name: "text",
    class: "reply-text",
    rows: 3,
    required: true,
  });
  text.value = typed;
  const saved = card.ac ?? [];
  const ac =
    onSaveAc && needsAc(card)
      ? h("textarea", { name: "ac", class: "reply-ac", rows: 4 })
      : null;
  if (ac) ac.value = draft ?? saved.join("\n");
  const select = decidesProposal(card)
    ? null
    : h(
        "select",
        { name: "to", class: "reply-to" },
        targets.map((s) =>
          h("option", { value: s, selected: s === choice }, LABELS[s]),
        ),
      );
  if (select) select.value = choice;
  const send = (name, label, className, to) =>
    iconAction("button", {
      name,
      label,
      className: `${className} reply-send`,
      dataset: { to },
    });
  const unstack = clearsStack(card);
  const sends = select
    ? [
        send(
          "unblock",
          t(unstack ? "status.clearStackSend" : "status.unblockSend"),
          "icon-button-primary",
          "",
        ),
      ]
    : [
        send("queue", t("status.approve"), "icon-button-primary", "queued"),
        send("unqueue", t("status.reject"), "icon-button-secondary", "initial"),
      ];
  const close = iconAction("button", {
    name: "archive",
    label: t("status.closeSend"),
    className: "icon-button-secondary reply-close",
  });
  const save =
    ac &&
    iconAction("button", {
      name: "check",
      label: t("status.saveAc"),
      className: "icon-button-secondary reply-save-ac",
    });
  const note = ac && h("p", { class: "reply-note", "aria-live": "polite" });
  const buttons = [...sends, close];
  const sync = () => {
    const empty = !text.value.trim();
    const typedAc = ac ? parseAC(ac.value) : saved;
    const unsaved = !sameList(typedAc, saved);
    const gated = !!ac && (saved.length === 0 || unsaved);
    for (const b of sends) b.disabled = empty || gated;
    close.disabled = empty;
    if (save) save.disabled = typedAc.length === 0 || !unsaved;
    if (note)
      note.textContent = !gated
        ? ""
        : unsaved
          ? t("status.acUnsaved")
          : t("status.acFirst");
  };
  sync();
  return h(
    "form",
    {
      class: "reply-form",
      novalidate: true,
      draggable: "false",
      onInput: sync,
      onSubmit: (e) => e.preventDefault(),
      onClick: (e) => {
        const button = e.target.closest?.("button");
        if (!button || button.disabled) return;
        if (button === save) return onSaveAc(parseAC(ac.value));
        if (!buttons.includes(button)) return;
        const to =
          button === close ? null : button.dataset.to || select?.value || null;
        onSend(to, text.value.trim());
      },
    },
    ac &&
      h(
        "div",
        { class: "reply-ac-field" },
        field(t("field.ac"), ac, acHint()),
        h("div", { class: "reply-actions" }, save),
        note,
      ),
    unstack &&
      h(
        "p",
        { class: "reply-note reply-stack-note" },
        t("status.stackNote", { base: shortKey(card.stackedOn) }),
      ),
    field(t("status.replyText"), text),
    select && field(t("card.moveToField"), select),
    h("p", { class: "reply-error", role: "alert" }),
    h("div", { class: "reply-actions" }, cancelAction(onCancel), ...buttons),
  );
}

// The form a limit row opens in place: a comment, then Retry (back to
// queued) or Close. Every send needs a comment; a merge-limit card says first
// that a retry clears its pass. An epic or story is only closed here.
// onSend(to, text): to is null for Close.
export function retryForm(card, { onSend, onCancel, text: typed = "" }) {
  const text = h("textarea", {
    name: "text",
    class: "reply-text",
    rows: 3,
    required: true,
  });
  text.value = typed;
  const retry = nests(card)
    ? null
    : iconAction("button", {
        name: "retry",
        label: t("status.retrySend"),
        className: "icon-button-primary reply-send",
        dataset: { to: "queued" },
      });
  const close = iconAction("button", {
    name: "archive",
    label: t("status.retryClose"),
    className: "icon-button-secondary reply-close",
  });
  const buttons = retry ? [retry, close] : [close];
  const sync = () => {
    for (const b of buttons) b.disabled = !text.value.trim();
  };
  sync();
  return h(
    "form",
    {
      class: "reply-form retry-form",
      novalidate: true,
      draggable: "false",
      onInput: sync,
      onSubmit: (e) => e.preventDefault(),
      onClick: (e) => {
        const button = e.target.closest?.("button");
        if (!button || button.disabled || !buttons.includes(button)) return;
        onSend(button === close ? null : "queued", text.value.trim());
      },
    },
    retry &&
      card.blockCause === "merge_limit" &&
      h("p", { class: "reply-note retry-note" }, t("status.retryPassed")),
    field(t("status.retryText"), text),
    h("p", { class: "reply-error", role: "alert" }),
    h("div", { class: "reply-actions" }, cancelAction(onCancel), ...buttons),
  );
}

// Each limit cause's count on the card and the rule that caps it.
const LIMITS = {
  retry_limit: { count: "verifyFailures", max: "maxRetries" },
  merge_limit: { count: "mergeChecks", max: "mergeLimit" },
};

// How far a limit card got toward the limit it hit: { cause, count, max },
// max null when its repo's rules (limits) could not be read; null for a
// card blocked for any other cause.
export function limitCount(card, limits = null) {
  const limit = LIMITS[card.blockCause];
  if (!limit) return null;
  const max = limits?.[limit.max];
  return {
    cause: card.blockCause,
    count: card[limit.count] ?? 0,
    max: Number.isInteger(max) ? max : null,
  };
}

// A limit row's line under its subject: the limit it hit with its count
// ("Failed verifications 3 / 3", only the count without rules) and its
// pull request as a link. Null when there is nothing to show.
export function limitMeta(card, limits = null) {
  const hit = limitCount(card, limits);
  const href = safeHref(card.pr ?? "");
  if (!hit && !href) return null;
  const number = href?.match(/\/pull\/(\d+)\/?$/)?.[1];
  return h(
    "p",
    { class: "blocked-limit" },
    hit &&
      h(
        "span",
        { class: "limit-count", dataset: { cause: hit.cause } },
        hit.max === null
          ? t(`status.limitCount.${hit.cause}`, { count: hit.count })
          : t(`status.limit.${hit.cause}`, { count: hit.count, max: hit.max }),
      ),
    href &&
      withTip(
        h(
          "a",
          {
            class: "limit-pr",
            href,
            rel: "noopener noreferrer",
            target: "_blank",
            draggable: "false",
          },
          number ? t("status.prNumber", { number }) : t("status.pr"),
        ),
        href,
      ),
  );
}

// selectable: the row leads with a checkbox that picks it for a batch.
// onPropose(card, roots, button): a goal whose block proposes cards gets a
// button that opens the File proposed cards dialog. reply: its Unblock
// opens the reply form (a limit row's retry form) in the row instead of the
// card's page. limits: the card's repo rules ({ maxRetries, mergeLimit }) for
// a limit row's count.
export function blockedRow(
  card,
  { selectable = false, onPropose = null, reply = false, limits = null } = {},
) {
  const roots = onPropose ? proposalOf(card) : null;
  const at = blockEvent(card)?.at ?? card.updatedAt;
  const limited = causeGroup(card.blockCause) === "limit";
  return h(
    "li",
    {
      class: "blocked-row",
      dataset: { key: card.key, type: card.type },
      draggable: "true",
    },
    h(
      "p",
      { class: "blocked-head" },
      selectable &&
        h("input", {
          type: "checkbox",
          class: "blocked-select",
          "aria-label": t("batch.pick", { key: shortKey(card) }),
          draggable: "false",
        }),
      typeMark(card.type),
      withTip(h("span", { class: "tile-key" }, shortKey(card)), card.key),
      h(
        "span",
        {
          class: "cause-chip",
          dataset: { group: causeGroup(card.blockCause) },
        },
        causeLabel(card.blockCause),
      ),
      withTip(
        h(
          "time",
          { class: "blocked-when", datetime: at },
          t("status.blockedAt", { when: relativeTime(at) }),
        ),
        absoluteTime(at),
      ),
    ),
    h(
      "a",
      {
        class: "card-subject",
        href: `#/card/${card.key}`,
        draggable: "false",
      },
      card.subject,
    ),
    limited && limitMeta(card, limits),
    blockReasonView(card),
    h(
      "p",
      { class: "blocked-actions" },
      roots && proposalButton((button) => onPropose(card, roots, button)),
      reply
        ? iconAction("button", {
            name: "unblock",
            label: t(limited ? "status.retryTitle" : "status.replyTitle", {
              key: shortKey(card),
            }),
            tip: t(limited ? "status.retry" : "status.reply"),
            // The row's one next step: the accent icon, named in its tip.
            className: "unblock-button icon-button-primary",
            "aria-expanded": "false",
            draggable: "false",
          })
        : iconAction("a", {
            name: "unblock",
            label: t("card.unblockTitle", { key: shortKey(card) }),
            tip: t("menu.unblock"),
            className: "unblock-button icon-button-primary",
            href: unblockHash(card),
            draggable: "false",
          }),
    ),
    reply && h("div", { class: "reply-slot" }),
  );
}

// The Blocked page's parts, top first.
export const BLOCK_GROUPS = ["decision", "limit"];

// The Blocked page's lists: one section per group with its count, each shown
// even when empty so the page keeps its shape. With a batch (createBatch),
// each row can be picked and each group with cards gets a bar to pick all,
// clear the picks and run each of its actions on the picks one card at a
// time. An action is { name, icon, label, run(card, text) } plus, optionally:
// groups, the only groups it is offered in; text { label, button }, a shared
// comment asked for first in a form and passed to run; blocked(cards), why it
// cannot run on the picked cards, or null; warn(cards), what to know before
// sending, or null; report(list), extra nodes for its run's results.
// hold(promise) wraps an open form and a run so a live redraw waits for them.
// With api ({ unblock, close, getCard, updateCard }), each row answers in
// place, a decision row with replyForm and a limit row with retryForm: a done
// row leaves the page; a failed one shows why and is read again. A missing_ac
// row saves its criteria there too, and a base_closed row's Unblock clears its
// stackedOn before unblocking. A close that blocks stacked cards lists them
// in its group's batch results.
// limitsOf(repo) gives a limit row its repo's rules, or null.
export function blockedSections(
  cards,
  {
    batch = null,
    actions = [],
    hold = (work) => work,
    onPropose = null,
    api = null,
    limitsOf = () => null,
  } = {},
) {
  const byGroup = new Map(
    BLOCK_GROUPS.map((group) => [
      group,
      cards.filter((c) => causeGroup(c.blockCause) === group),
    ]),
  );
  const offered = (group) =>
    actions.filter((a) => !a.groups || a.groups.includes(group));
  const sections = BLOCK_GROUPS.map((group) => {
    const rows = byGroup.get(group);
    return h(
      "section",
      {
        class: "blocked-group",
        dataset: { group },
        "aria-labelledby": `blocked-group-${group}`,
      },
      h(
        "h2",
        { class: "blocked-group-title", id: `blocked-group-${group}` },
        t(`status.group.${group}`),
        " ",
        h("span", { class: "count" }, rows.length),
      ),
      batch && rows.length > 0 && batchBar(group, offered(group)),
      batch && h("div", { class: "batch-form-slot" }),
      batch && h("div", { class: "batch-results-slot" }),
      rows.length > 0
        ? h(
            "ol",
            { class: "stack status-list" },
            rows.map((c) =>
              blockedRow(c, {
                selectable: !!batch,
                onPropose,
                reply: !!api,
                limits: group === "limit" ? limitsOf(c.repo) : null,
              }),
            ),
          )
        : h("p", { class: "empty" }, t("status.groupEmpty")),
    );
  });
  // A row answered in place: a close that blocked stacked cards reports them
  // as a batch close would; the batch bar catches up with the dropped pick.
  const answered = (group, card, to, value) => {
    if (!batch) return;
    if (!to && value?.stackedBlocked?.length)
      batch.record(group, "close", [{ card, ok: true, error: null, value }]);
    paint();
  };
  if (api)
    wireReplies(sections, byGroup, {
      api,
      hold,
      batch,
      onPropose,
      limitsOf,
      answered,
    });
  if (!batch) return sections;

  const cardOf = new Map(cards.map((c) => [c.key, c]));
  const picked = (group) => byGroup.get(group).filter((c) => batch.has(c.key));
  // The open form: { section, action, close() }, or null.
  let open = null;
  const paint = () =>
    paintBatch(sections, batch, {
      picked,
      offered,
      actions,
      open,
      repaint: paint,
    });
  const closeForm = () => {
    if (!open) return;
    open.section.querySelector(".batch-form-slot").replaceChildren();
    open.close();
    open = null;
  };
  const run = async (section, action, text) => {
    const group = section.dataset.group;
    const work = batch.run(
      byGroup.get(group),
      (card) => action.run(card, text),
      action.name,
    );
    const held = hold(work);
    closeForm();
    paint();
    const list = await held;
    for (const r of list ?? []) {
      if (!r.ok) continue;
      section.querySelector(`.blocked-row[data-key="${r.card.key}"]`)?.remove();
      byGroup.set(
        group,
        byGroup.get(group).filter((c) => c.key !== r.card.key),
      );
    }
    paint();
  };
  const openForm = (section, action) => {
    closeForm();
    let close;
    hold(new Promise((resolve) => (close = resolve)));
    open = { section, action, close };
    const form = batchForm(action, {
      onCancel: () => {
        closeForm();
        paint();
      },
      onSend: (text) => run(section, action, text),
      onInput: () => paint(),
    });
    section.querySelector(".batch-form-slot").replaceChildren(form);
    paint();
    form.querySelector(".batch-text").focus();
  };
  for (const section of sections) {
    const group = section.dataset.group;
    section.addEventListener("change", (e) => {
      if (!e.target.classList?.contains("blocked-select")) return;
      const row = e.target.closest(".blocked-row");
      batch.toggle(cardOf.get(row.dataset.key), group, e.target.checked);
      if (open && batch.count(open.section.dataset.group) === 0) closeForm();
      paint();
    });
    section.addEventListener("click", (e) => {
      const button = e.target.closest?.("button");
      if (!button || button.disabled) return;
      if (button.classList.contains("batch-all")) {
        batch.selectAll(byGroup.get(group), group);
        if (open && open.section !== section) closeForm();
        paint();
      } else if (button.classList.contains("batch-clear")) {
        batch.clear();
        closeForm();
        paint();
      } else if (button.classList.contains("batch-action")) {
        const action = offered(group).find(
          (a) => a.name === button.dataset.action,
        );
        if (!action) return;
        if (action.text) openForm(section, action);
        else run(section, action);
      }
    });
  }
  if (batch.state.keys.size > 0 || batch.state.results) paint();
  return sections;
}

// The rows' in-place forms, one open on the page at a time: a decision
// row's reply form, a limit row's retry form. The open form holds live
// redraws so the typed text survives them. A done row leaves the page and its
// group's list; a failed one shows why and is read again: still blocked, its
// row is redrawn with the form open and the text kept, otherwise the error
// stays and the form goes. answered(group, card, to, value) follows each done
// send, to null for a close.
function wireReplies(
  sections,
  byGroup,
  { api, hold, batch, onPropose, limitsOf, answered },
) {
  const sectionOf = (group) => sections.find((s) => s.dataset.group === group);
  const cardOf = (group, key) => byGroup.get(group).find((c) => c.key === key);
  let open = null;
  const shut = () => {
    if (!open) return;
    open.row.querySelector(".reply-slot")?.replaceChildren();
    open.row
      .querySelector(".unblock-button")
      ?.setAttribute("aria-expanded", "false");
    open.release();
    open = null;
  };
  const drop = (group, row, card) => {
    row.remove();
    byGroup.set(
      group,
      byGroup.get(group).filter((c) => c.key !== card.key),
    );
    if (batch?.has(card.key)) batch.toggle(card, group, false);
    const section = sectionOf(group);
    section.querySelector(".count").textContent = String(
      section.querySelectorAll(".blocked-row").length,
    );
  };
  // The row drawn again from fresh, its pick kept and its form open.
  const redraw = (group, row, fresh, form) => {
    byGroup.set(
      group,
      byGroup.get(group).map((c) => (c.key === fresh.key ? fresh : c)),
    );
    const next = blockedRow(fresh, {
      selectable: !!batch,
      onPropose,
      reply: true,
      limits: group === "limit" ? limitsOf(fresh.repo) : null,
    });
    if (batch?.has(fresh.key)) {
      next.classList.add("picked");
      next.querySelector(".blocked-select").checked = true;
    }
    shut();
    row.replaceWith(next);
    show(group, next, fresh, form);
  };
  const fail = async (group, row, card, err, kept) => {
    const why = err?.message || String(err);
    // undefined: the card could not be read either, so nothing says it moved: the form stays
    // with what was typed.
    const fresh = await api.getCard(card.key).catch(() => undefined);
    if (fresh === undefined || fresh?.status === "blocked")
      return redraw(group, row, fresh ?? card, { ...kept, error: why });
    shut();
    row.querySelector(".unblock-button").disabled = true;
    row.append(h("p", { class: "reply-error", role: "alert" }, why));
  };
  const busy = (row) => {
    const form = row.querySelector(".reply-form");
    for (const b of form.querySelectorAll("button")) b.disabled = true;
    form.setAttribute("aria-busy", "true");
  };
  // Saves the criteria alone: the card stays blocked and its form open, the
  // reply kept, until the human unblocks it.
  const saveAc = async (group, row, card, ac, text) => {
    const form = row.querySelector(".reply-form");
    const bad = checkEdit({ ac }).ac;
    if (bad) {
      form.querySelector(".reply-error").textContent = bad;
      return;
    }
    busy(row);
    try {
      await hold(api.updateCard(card.key, { ac }));
    } catch (err) {
      await fail(group, row, card, err, { text, ac: ac.join("\n") });
      return;
    }
    const fresh = await api.getCard(card.key).catch(() => null);
    if (fresh?.status === "blocked")
      return redraw(group, row, fresh, { text, notice: t("status.acSaved") });
    shut();
    row.querySelector(".unblock-button").disabled = true;
    row.append(h("p", { class: "reply-note" }, t("status.acSavedMoved")));
  };
  const send = async (group, row, card, to, text) => {
    const ac = row.querySelector(".reply-ac")?.value ?? null;
    busy(row);
    let value;
    try {
      if (to && clearsStack(card)) {
        // The server refuses to queue a card of a repository that is not approved, which must
        // not cost the card its stack; a reply holds redraws, so the repository is read now.
        if (to === "queued") {
          const repos = await api.listRepos();
          if (isClosed(repos.find((r) => r.hash === card.repo)))
            throw new Error(t("api.notApproved"));
        }
        await hold(api.updateCard(card.key, { stackedOn: null }));
      }
      value = await hold(
        to ? api.unblock(card.key, to, text) : api.close(card.key, text),
      );
    } catch (err) {
      await fail(group, row, card, err, { text, ac });
      return;
    }
    shut();
    drop(group, row, card);
    answered(group, card, to, value);
  };
  const show = (
    group,
    row,
    card,
    { text = "", ac = null, error = "", notice = "" } = {},
  ) => {
    shut();
    let release;
    hold(new Promise((resolve) => (release = resolve)));
    open = { row, release };
    const toggle = row.querySelector(".unblock-button");
    const onSend = (to, reply) => send(group, row, card, to, reply);
    const onCancel = () => {
      shut();
      toggle.focus();
    };
    const form =
      group === "limit"
        ? retryForm(card, { text, onSend, onCancel })
        : replyForm(card, {
            text,
            ac,
            onSend,
            onCancel,
            onSaveAc: (list) =>
              saveAc(
                group,
                row,
                card,
                list,
                row.querySelector(".reply-text").value,
              ),
          });
    form.querySelector(".reply-error").textContent = error;
    if (notice) form.querySelector(".reply-note")?.replaceChildren(notice);
    row.querySelector(".reply-slot").replaceChildren(form);
    toggle.setAttribute("aria-expanded", "true");
    form.querySelector(".reply-text").focus();
  };
  for (const section of sections) {
    const group = section.dataset.group;
    section.addEventListener("click", (e) => {
      const toggle = e.target.closest?.(".unblock-button");
      if (!toggle || toggle.disabled) return;
      const row = toggle.closest(".blocked-row");
      if (open?.row === row) return shut();
      const card = cardOf(group, row.dataset.key);
      if (card) show(group, row, card);
    });
  }
}

// A group's batch bar: how many are picked, pick all, clear, one button per
// action and a note on why an action cannot run on the picks.
function batchBar(group, actions) {
  return h(
    "div",
    {
      class: "batch-bar",
      role: "group",
      // Until a card is picked the bar offers only Select all.
      dataset: { count: "0" },
      "aria-label": t("batch.bar", { group: t(`status.group.${group}`) }),
    },
    h(
      "span",
      { class: "batch-count", "aria-live": "polite" },
      tn("batch.count", 0),
    ),
    iconAction("button", {
      name: "check",
      label: t("batch.all"),
      className: "icon-button-secondary batch-all",
    }),
    iconAction("button", {
      name: "unfilter",
      label: t("batch.clear"),
      className: "icon-button-secondary batch-clear",
      disabled: true,
    }),
    actions.map((a) =>
      iconAction("button", {
        name: a.icon,
        label: a.label,
        className: "icon-button-primary batch-action",
        dataset: { action: a.name },
        disabled: true,
      }),
    ),
    h("p", { class: "batch-note", "aria-live": "polite" }),
  );
}

// The form an action with text opens: the shared comment, what to know
// before sending, cancel and send. Send works once the comment has text.
function batchForm(action, { onCancel, onSend, onInput }) {
  const text = h("textarea", {
    name: "text",
    class: "batch-text",
    rows: 3,
    required: true,
  });
  const send = iconAction("button", {
    name: action.icon,
    label: action.text.button,
    className: "icon-button-primary batch-send",
    disabled: true,
  });
  return h(
    "form",
    {
      class: "batch-form",
      dataset: { action: action.name },
      novalidate: true,
      onInput,
      onClick: (e) => {
        if (e.target.closest?.("button") === send && !send.disabled)
          onSend(text.value.trim());
      },
    },
    field(action.text.label, text),
    h("p", { class: "batch-warn", role: "alert" }),
    h("div", { class: "batch-form-actions" }, cancelAction(onCancel), send),
  );
}

// Brings the sections in line with the batch: the checkboxes, the counts,
// which buttons work, the open form and the last run's results.
function paintBatch(
  sections,
  batch,
  { picked, offered, actions, open, repaint },
) {
  const { running, results } = batch.state;
  for (const section of sections) {
    const group = section.dataset.group;
    const count = batch.count(group);
    const cards = picked(group);
    if (running) section.setAttribute("aria-busy", "true");
    else section.removeAttribute("aria-busy");
    const rows = section.querySelectorAll(".blocked-row");
    section.querySelector(".count").textContent = String(rows.length);
    for (const row of rows) {
      const on = batch.has(row.dataset.key);
      row.classList.toggle("picked", on);
      const box = row.querySelector(".blocked-select");
      box.checked = on;
      box.disabled = running;
    }
    const counter = section.querySelector(".batch-count");
    if (counter) counter.textContent = tn("batch.count", count);
    const bar = section.querySelector(".batch-bar");
    if (bar) bar.dataset.count = String(count);
    const notes = [];
    for (const b of section.querySelectorAll(".batch-bar button")) {
      const action = offered(group).find((a) => a.name === b.dataset.action);
      const why = count > 0 && action?.blocked ? action.blocked(cards) : null;
      if (why) notes.push(why);
      b.disabled =
        running || !!why || (!b.classList.contains("batch-all") && count === 0);
    }
    const note = section.querySelector(".batch-note");
    if (note) note.textContent = notes.join(" ");
    const form =
      open?.section === section && section.querySelector(".batch-form");
    if (form) {
      const { action } = open;
      const why = action.blocked?.(cards) ?? null;
      form.querySelector(".batch-warn").textContent =
        (count > 0 && action.warn?.(cards)) || "";
      form.querySelector(".batch-send").disabled =
        running ||
        count === 0 ||
        !!why ||
        !form.querySelector(".batch-text").value.trim();
    }
    const slot = section.querySelector(".batch-results-slot");
    slot.replaceChildren(
      ...(results?.group === group
        ? [
            batchResults(results.list, {
              extra:
                actions
                  .find((a) => a.name === results.action)
                  ?.report?.(results.list) ?? [],
              onDismiss: () => {
                batch.dismiss();
                repaint();
              },
            }),
          ]
        : []),
    );
  }
}

const GOALS = ["epic", "story"];

// Retry: moves each picked limit card back to queued with one shared
// comment. Not for an epic or story; a merge-limit card loses its pass.
export function batchRetry(api) {
  return {
    name: "retry",
    icon: "retry",
    label: t("batch.retry"),
    groups: ["limit"],
    text: { label: t("batch.retryText"), button: t("batch.retrySend") },
    blocked: (cards) =>
      cards.some((c) => GOALS.includes(c.type)) ? t("batch.retryGoal") : null,
    warn: (cards) =>
      cards.some((c) => c.blockCause === "merge_limit")
        ? t("batch.retryPassed")
        : null,
    run: (card, text) => api.unblock(card.key, "queued", text),
  };
}

const OPEN = ["initial", "queued", "planning", "processing", "verifying"];

// Close: closes each picked card with one shared comment, in either group.
// open is the repository's open cards: closing a card blocks those stacked on
// it, so the form names them first and the results list each one with its
// base.
export function batchClose(api, { open = [] } = {}) {
  return {
    name: "close",
    icon: "archive",
    label: t("batch.close"),
    text: { label: t("batch.closeText"), button: t("batch.closeSend") },
    warn: (cards) => {
      const picked = new Set(cards.map((c) => c.key));
      const hit = open.filter(
        (c) => OPEN.includes(c.status) && picked.has(c.stackedOn),
      );
      if (hit.length === 0) return null;
      return t("batch.closeStacked", {
        cards: hit.map((c) => stackedName(c.key, c.stackedOn)).join(", "),
      });
    },
    run: (card, text) => api.close(card.key, text),
    report: (list) => {
      const rows = list.flatMap((r) =>
        r.ok
          ? (r.value?.stackedBlocked ?? []).map((key) => [key, r.card.key])
          : [],
      );
      return rows.length === 0 ? [] : [stackedReport(rows)];
    },
  };
}

const stackedName = (key, base) =>
  t("batch.stackedOn", { key: shortKey(key), base: shortKey(base) });

// The cards a batch close blocked, each with the closed base it sat on.
function stackedReport(rows) {
  return h(
    "div",
    { class: "batch-stacked" },
    h("p", { class: "batch-stacked-head" }, t("batch.stackedHead")),
    h(
      "ul",
      { class: "batch-stacked-list" },
      rows.map(([key, base]) =>
        h(
          "li",
          { class: "batch-stacked-row", dataset: { key, base } },
          withTip(
            h("a", { class: "tile-key", href: `#/card/${key}` }, shortKey(key)),
            key,
          ),
          h(
            "span",
            { class: "batch-stacked-base" },
            t("batch.stackedBase", { base: shortKey(base) }),
          ),
        ),
      ),
    ),
  );
}

// One card's line in a run report: its key, outcome and why.
function runCard(c) {
  return h(
    "li",
    { class: "run-card", dataset: { outcome: c.outcome } },
    withTip(
      h("a", { class: "tile-key", href: `#/card/${c.key}` }, shortKey(c.key)),
      c.key,
    ),
    h("span", { class: "run-outcome" }, c.outcome),
    c.reason ? h("span", { class: "run-card-reason" }, c.reason) : null,
  );
}

// A coordinator's report of one run: its name, when, why it ended, its
// Markdown text and each card's outcome.
export function runReport(run) {
  return h(
    "li",
    { class: "run-report", dataset: { id: String(run.id) } },
    h(
      "p",
      { class: "run-head" },
      h("span", { class: "run-name" }, run.run),
      withTip(
        h(
          "time",
          { class: "run-when", datetime: run.at },
          relativeTime(run.at),
        ),
        absoluteTime(run.at),
      ),
    ),
    h("p", { class: "run-reason" }, t("runs.reason", { reason: run.reason })),
    run.text ? markdown(run.text, "run-text") : null,
    run.cards.length > 0 &&
      h("ul", { class: "run-cards" }, run.cards.map(runCard)),
  );
}

// The repository's newest run reports, below the status list.
export function runsSection(runs) {
  return h(
    "section",
    { class: "runs", "aria-label": t("runs.title") },
    h("h2", { class: "runs-title" }, t("runs.title")),
    runs.length > 0
      ? h("ol", { class: "run-list" }, runs.map(runReport))
      : h("p", { class: "empty" }, t("runs.empty")),
  );
}

// The columns a blocked card can be dropped on to unblock it; shown only
// while a drag that one of them accepts runs (the row's Unblock… is the
// keyboard way).
export function dropRail() {
  return h(
    "div",
    { class: "drop-rail", "aria-hidden": "true" },
    h(
      "span",
      { class: "drop-rail-label", dataset: { dragKeep: "" } },
      t("card.moveToField"),
    ),
    ["initial", "queued"].map((s) =>
      h(
        "span",
        { class: "side-link drop-target", dataset: { status: s } },
        LABELS[s],
      ),
    ),
  );
}

// The status page's own controls: which off-board list, and the drop rail
// where a dragged card goes. The repo and general actions live in the navbar.
export function statusBar({ filter, status, side }) {
  return subbar(
    sideLinks(sideCounts(side), filter, status, null, blockedOf(side)),
    status === "blocked" && dropRail(),
  );
}

export function render(root, { api, route, go, toast }) {
  const status = route.params.status;
  let turn = 0;
  let detach = [];
  // The Blocked page's picks and last batch results, kept across redraws.
  const batch = createBatch();
  // Each repo's rules, read once per page load for its limit rows' counts;
  // a failed read is null and the rows show only their counts.
  const rules = new Map();
  const rulesOf = (repo) => {
    if (!rules.has(repo))
      rules.set(
        repo,
        Promise.resolve()
          .then(() => api.rules({ repo }))
          .catch(() => null),
      );
    return rules.get(repo);
  };
  const unhook = () => {
    for (const fn of detach) fn();
    detach = [];
  };

  async function draw() {
    const mine = ++turn;
    const live = () => mine === turn;
    const loaded = await loadOrShow(
      root,
      { toast, live, label: t("status.loading") },
      async () => {
        const repos = await api.listRepos();
        if (repos.length === 0) return { repos };
        const f = parseBoardQuery(route.query, repos);
        const type = f.type.length ? f.type : undefined;
        const [side, runs, open] = await Promise.all([
          api.listCards({ repo: f.repo, status: SIDE_STATUSES, type }),
          api.listRuns({ repo: f.repo }),
          // The Blocked page's close warns about the open cards stacked on a pick.
          status === "blocked"
            ? api.listCards({ repo: f.repo, status: OPEN })
            : [],
        ]);
        const limitRepos = [
          ...new Set(
            side
              .filter(
                (c) =>
                  status === "blocked" &&
                  c.status === "blocked" &&
                  causeGroup(c.blockCause) === "limit",
              )
              .map((c) => c.repo),
          ),
        ];
        const limits = new Map(
          await Promise.all(
            limitRepos.map(async (repo) => [repo, await rulesOf(repo)]),
          ),
        );
        return { repos, f, side, runs, open, limits };
      },
      draw,
    );
    if (!live() || !loaded) return;
    const { repos, f, side, runs, open, limits } = loaded;
    if (repos.length === 0) return go("#/board");
    const cards = side.filter((c) => c.status === status);
    const blocked = status === "blocked";

    if (blocked)
      batch.prune(
        cards.filter((c) => causeGroup(c.blockCause) === batch.state.group),
      );
    const list = blocked
      ? blockedSections(cards, {
          batch,
          actions: [batchRetry(api), batchClose(api, { open })],
          api,
          hold: (work) => held.hold(work),
          limitsOf: (repo) => limits.get(repo) ?? null,
          onPropose: (card, roots, opener) =>
            openFileProposal(document.getElementById("dialog"), {
              card,
              roots,
              api,
              toast,
              opener,
              // A redraw replaces the row: focus its new button, else the
              // Blocked link once the row is gone.
              fallback: () =>
                root.querySelector(
                  `.blocked-row[data-key="${card.key}"] .proposal-button`,
                ) ?? root.querySelector(".side-link[data-status=blocked]"),
              refresh: draw,
            }),
        })
      : cards.length > 0
        ? h(
            "ol",
            { class: "stack status-list" },
            cards.map((c) => cardFace(c)),
          )
        : h("p", { class: "empty" }, t(`status.empty.${status}`));
    unhook();
    clear(root);
    root.append(
      statusBar({ filter: f, status, side }),
      ...[reviewNotice(repos.find((r) => r.hash === f.repo))].filter(Boolean),
      h(
        "main",
        { class: `page status-page status-page-${status}` },
        h(
          "h1",
          { class: "page-title" },
          stageName(status, { tipId: `stage-tip-page-${status}` }),
        ),
        list,
        runsSection(runs),
      ),
    );
    if (!blocked) return;
    for (const el of root.querySelectorAll(".status-list"))
      detach.push(enableDrag(el));
    detach.push(
      ...enableDrops(root, {
        all: side,
        below: () => [],
        // A blocked card only opens the close or unblock form.
        onCarry: (card, action, to) => carry({ go }, card, action, to, null),
      }),
    );
  }

  draw();
  // A live change waits for a drag in progress, so its row stays put.
  const held = heldRedraw(() => draw());
  const unsubscribe = api.subscribe(held.onChange);
  return () => {
    turn++;
    unsubscribe();
    held.stop();
    unhook();
  };
}
