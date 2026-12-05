import { clear, h, iconAction } from "../dom.js";
import {
  blockEvent,
  blockSummary,
  causeGroup,
  causeLabel,
  noReason,
} from "../blockreason.js";
import { enableDrag } from "../dnd.js";
import { SIDE_STATUSES } from "../model.js";
import {
  LABELS,
  blockedOf,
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
import { formatDate, getLocale, t, tn } from "../i18n.js";
import { markdown } from "../markdown.js";
import { shortKey } from "../cardkey.js";
import { batchResults, createBatch } from "./batch.js";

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

// selectable: the row leads with a checkbox that picks it for a batch.
export function blockedRow(card, { selectable = false } = {}) {
  const at = blockEvent(card)?.at ?? card.updatedAt;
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
      h("span", { class: "tile-key", title: card.key }, shortKey(card)),
      h(
        "span",
        {
          class: "cause-chip",
          dataset: { group: causeGroup(card.blockCause) },
        },
        causeLabel(card.blockCause),
      ),
      h(
        "time",
        { class: "blocked-when", datetime: at, title: absoluteTime(at) },
        t("status.blockedAt", { when: relativeTime(at) }),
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
    blockReasonView(card),
    h(
      "p",
      { class: "blocked-actions" },
      iconAction("a", {
        name: "unblock",
        label: t("card.unblockTitle", { key: shortKey(card) }),
        tip: t("menu.unblock"),
        className: "unblock-button",
        href: unblockHash(card),
        draggable: "false",
      }),
    ),
  );
}

// The Blocked page's parts, top first.
export const BLOCK_GROUPS = ["decision", "limit"];

// The Blocked page's lists: one section per group with its count, each shown
// even when empty so the page keeps its shape. With a batch (createBatch),
// each row can be picked and each group with cards gets a bar to pick all,
// clear the picks and run each of actions ([{ name, icon, label, run(card) }]) on
// the picks one card at a time; hold(promise) wraps a run so a live redraw
// waits for it.
export function blockedSections(
  cards,
  { batch = null, actions = [], hold = (work) => work } = {},
) {
  const byGroup = new Map(
    BLOCK_GROUPS.map((group) => [
      group,
      cards.filter((c) => causeGroup(c.blockCause) === group),
    ]),
  );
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
      batch && rows.length > 0 && batchBar(group, actions),
      batch && h("div", { class: "batch-results-slot" }),
      rows.length > 0
        ? h(
            "ol",
            { class: "stack status-list" },
            rows.map((c) => blockedRow(c, { selectable: !!batch })),
          )
        : h("p", { class: "empty" }, t("status.groupEmpty")),
    );
  });
  if (!batch) return sections;

  const cardOf = new Map(cards.map((c) => [c.key, c]));
  const paint = () => paintBatch(sections, batch);
  const run = async (section, action) => {
    const group = section.dataset.group;
    const work = batch.run(byGroup.get(group), (card) => action.run(card));
    paint();
    const list = await hold(work);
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
  for (const section of sections) {
    const group = section.dataset.group;
    section.addEventListener("change", (e) => {
      if (!e.target.classList?.contains("blocked-select")) return;
      const row = e.target.closest(".blocked-row");
      batch.toggle(cardOf.get(row.dataset.key), group, e.target.checked);
      paint();
    });
    section.addEventListener("click", (e) => {
      const button = e.target.closest?.("button");
      if (!button || button.disabled) return;
      if (button.classList.contains("batch-all")) {
        batch.selectAll(byGroup.get(group), group);
        paint();
      } else if (button.classList.contains("batch-clear")) {
        batch.clear();
        paint();
      } else if (button.classList.contains("batch-action")) {
        const action = actions.find((a) => a.name === button.dataset.action);
        if (action) run(section, action);
      }
    });
  }
  if (batch.state.keys.size > 0 || batch.state.results) paint();
  return sections;
}

// A group's batch bar: how many are picked, pick all, clear, and one button
// per action.
function batchBar(group, actions) {
  return h(
    "div",
    {
      class: "batch-bar",
      role: "group",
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
  );
}

// Brings the sections in line with the batch: the checkboxes, the counts,
// which buttons work and the last run's results.
function paintBatch(sections, batch) {
  const { running, results } = batch.state;
  for (const section of sections) {
    const group = section.dataset.group;
    const picked = batch.count(group);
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
    const count = section.querySelector(".batch-count");
    if (count) count.textContent = tn("batch.count", picked);
    for (const b of section.querySelectorAll(".batch-bar button"))
      b.disabled =
        running || (!b.classList.contains("batch-all") && picked === 0);
    const slot = section.querySelector(".batch-results-slot");
    slot.replaceChildren(
      ...(results?.group === group
        ? [
            batchResults(results.list, {
              onDismiss: () => {
                batch.dismiss();
                paintBatch(sections, batch);
              },
            }),
          ]
        : []),
    );
  }
}

// One card's line in a run report: its key, outcome and why.
function runCard(c) {
  return h(
    "li",
    { class: "run-card", dataset: { outcome: c.outcome } },
    h(
      "a",
      { class: "tile-key", href: `#/card/${c.key}`, title: c.key },
      shortKey(c.key),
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
      h(
        "time",
        { class: "run-when", datetime: run.at, title: absoluteTime(run.at) },
        relativeTime(run.at),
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
        const [side, runs] = await Promise.all([
          api.listCards({ repo: f.repo, status: SIDE_STATUSES, type }),
          api.listRuns({ repo: f.repo }),
        ]);
        return { repos, f, side, runs };
      },
      draw,
    );
    if (!live() || !loaded) return;
    const { repos, f, side, runs } = loaded;
    if (repos.length === 0) return go("#/board");
    const cards = side.filter((c) => c.status === status);
    const blocked = status === "blocked";

    if (blocked)
      batch.prune(
        cards.filter((c) => causeGroup(c.blockCause) === batch.state.group),
      );
    const list = blocked
      ? blockedSections(cards, { batch, hold: (work) => held.hold(work) })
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
