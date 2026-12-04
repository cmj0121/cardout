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
import { formatDate, getLocale, t } from "../i18n.js";
import { markdown } from "../markdown.js";
import { shortKey } from "../cardkey.js";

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

export function blockedRow(card) {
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
// even when empty so the page keeps its shape.
export function blockedSections(cards) {
  return BLOCK_GROUPS.map((group) => {
    const rows = cards.filter((c) => causeGroup(c.blockCause) === group);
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
      rows.length > 0
        ? h("ol", { class: "stack status-list" }, rows.map(blockedRow))
        : h("p", { class: "empty" }, t("status.groupEmpty")),
    );
  });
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

    const list = blocked
      ? blockedSections(cards)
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
