// The board view: a repo's cards as tiles in status columns, with filters,
// search, the tile menu, drag and drop between columns and the phone's column
// picker.
import {
  clear,
  errorLine,
  h,
  icon,
  iconAction,
  illustration,
  loadingIn,
  modalFocus,
  setIcon,
  tip,
  withTip,
} from "../lib/dom.js";
import {
  afterCarry,
  carrying,
  enableDropZone,
  enableReorder,
} from "../lib/dnd.js";
import { menu } from "../lib/menu.js";
import { blockTipBody } from "../lib/blockreason.js";
import { agentLogo } from "../lib/agents.js";
import { matchesSearch, shortKey } from "../lib/cardkey.js";
import {
  awayText,
  awayTracker,
  deferHidden,
  disableNotify,
  enableNotify,
  notifyState,
} from "../lib/away.js";
import { REDUCED_MOTION, landingSeed, measure, play } from "../lib/flip.js";
import { joinTouched, trackPress } from "../lib/live.js";
import { BOARD_STATUSES, SIDE_STATUSES, TYPES, byRank } from "../lib/model.js";
import { inWorkspace } from "../lib/router.js";
import {
  activePick,
  canClose,
  canQueue,
  canUnqueue,
  leaf,
  mergedCount,
  nests,
  unblockTargets,
} from "../lib/rules.js";
import { clockTime, formatDay, labelTable, t, tn } from "../lib/i18n.js";
import { closedLabel, isClosed } from "../lib/review.js";
import { addRepoButton } from "./add-repo.js";
import { openCreate, sentence } from "./create.js";
import { NOTICE_MS, notice } from "../lib/toast.js";
import { authNotice, linkSignIn, readState } from "./repo-form.js";
import { waitsFor } from "./steps.js";

export const LABELS = labelTable("label", [
  "initial",
  "queued",
  "planning",
  "processing",
  "verifying",
  "merged",
  "closed",
  "blocked",
  "epic",
  "story",
  "task",
  "bug",
]);

// What a status means, who moves a card on and what comes next: the tip
// beside its name. Hidden from the host's name; the host's aria-describedby
// reads it as the description.
export function stageTip(status, id) {
  return tip(t(`stage.${status}`), { id, "aria-hidden": "true" });
}

// A status's name that explains it on hover and keyboard focus.
export function stageName(status, { tipId, className, ...attrs }) {
  return h(
    "span",
    {
      ...attrs,
      class: className ? `stage ${className}` : "stage",
      tabindex: "0",
      "aria-describedby": tipId,
    },
    LABELS[status],
    stageTip(status, tipId),
  );
}

export function pickRepo(query, repos) {
  const want = query.get("repo");
  return (repos.find((r) => r.hash === want) ?? repos[0]).hash;
}

// Whether the query leaves a view on `repo`, the one it shows. A repo= missing
// from `repos` does not: it may have been added since that list was read.
export function keepsRepo(query, repos, repo) {
  return (query.get("repo") || repos[0].hash) === repo;
}

// Comma list from the query, kept to `allowed` and in its order; [] means all.
function listParam(query, name, allowed) {
  const want = (query.get(name) ?? "").split(",");
  const out = allowed.filter((v) => want.includes(v));
  return out.length === allowed.length ? [] : out;
}

// The column a link asks to bring in front (`column=`), or null.
export function frontColumn(query) {
  const want = query.get("column");
  return BOARD_STATUSES.includes(want) ? want : null;
}

// The pick states the filter tells apart; "" is any.
export const PICKED = ["yes", "no"];

// Every board column always shows; an old `status` param is ignored. Besides
// the types, the filter keeps the cards of one agent (assigned or picking),
// picked or not, and the cards under one epic or story (`parent`, with it).
export function parseBoardQuery(query, repos) {
  const picked = query.get("picked");
  return {
    repo: pickRepo(query, repos),
    type: listParam(query, "type", TYPES),
    agent: query.get("agent") ?? "",
    picked: PICKED.includes(picked) ? picked : "",
    parent: query.get("parent") ?? "",
  };
}

// Whether `f` hides any card: a type, agent, pick state or parent is set.
export const isFiltered = (f) =>
  f.type.length > 0 || !!f.agent || !!f.picked || !!f.parent;

// The keys of the parent filter's family, the parent and every card nested
// under it (below is nestedUnder's), worked out once a board; null with no
// parent filter.
export function familyOf(f, below) {
  if (!f.parent) return null;
  return new Set([f.parent, ...below(f.parent).map((c) => c.key)]);
}

// Whether `card` passes the filter beyond its type. family: familyOf's keys.
export function matchesFilter(card, f, family = null, now = new Date()) {
  const pick = activePick(card, now);
  if (f.agent && card.agent !== f.agent && pick?.agent !== f.agent)
    return false;
  if (f.picked && (f.picked === "yes") !== !!pick) return false;
  return !f.parent || !!family?.has(card.key);
}

// tab: the Repo setup tab to open; none opens the default one. workspace: the slug
// the hash sits under, none when no workspace is shown (api.workspace() is null).
export const settingsHash = (repo, tab, workspace = null) =>
  inWorkspace(
    `#/repo/settings${tab ? `/${tab}` : ""}${repo ? `?repo=${encodeURIComponent(repo)}` : ""}`,
    workspace,
  );

function query({ repo, type = [], agent, picked, parent }) {
  const q = new URLSearchParams({ repo });
  if (type.length) q.set("type", type.join(","));
  if (agent) q.set("agent", agent);
  if (picked) q.set("picked", picked);
  if (parent) q.set("parent", parent);
  return q.toString().replaceAll("%2C", ",");
}

export const boardHash = (f, workspace = null) =>
  inWorkspace(`#/board?${query(f)}`, workspace);

// The create dialog's onCreated for a board showing filter `f`: a new card
// the board would not show opens its repository's board, without the type
// filter when that hides it, and without the agent, pick and parent filters
// (a new card has no pick, and may sit anywhere).
export const afterCreate =
  (f, go, workspace = null) =>
  (card) => {
    const hideType = f.type.length > 0 && !f.type.includes(card.type);
    const narrowed = !!(f.agent || f.picked || f.parent);
    if (card.repo !== f.repo || hideType || narrowed)
      go(
        boardHash({ repo: card.repo, type: hideType ? [] : f.type }, workspace),
      );
  };

// The filter's choices from the board's cards: every agent assigned or
// picking, and every epic and story that is not closed, in board order.
export function filterChoices(all, now = new Date()) {
  const agents = new Set();
  for (const c of all) {
    if (c.agent) agents.add(c.agent);
    const pick = activePick(c, now);
    if (pick) agents.add(pick.agent);
  }
  return {
    agents: [...agents].sort(),
    parents: all.filter(
      (c) => (c.type === "epic" || c.type === "story") && c.status !== "closed",
    ),
  };
}

// The redraw of each filterMenu and boardBar on screen, by its element.
const syncs = new WeakMap();

// The board's filter beyond the types: a funnel that opens a popover of three
// pickers (agent, pick state, parent); solid, with how many are on, while any
// is. onPick(next) runs with the whole next filter. syncFilterMenu redraws it
// in place for another filter, so an open popover and its focus stay.
export function filterMenu(f, choices, onPick) {
  let now = f;
  const select = (name) => {
    const el = h("select", {
      name,
      class: "filter-select",
      onChange: () => onPick({ ...now, [name]: el.value }),
    });
    return el;
  };
  const [agent, picked, parent] = ["agent", "picked", "parent"].map(select);
  const field = (el, label) =>
    h("label", { class: "filter-field" }, h("span", {}, label), el);
  const clear = iconAction("button", {
    name: "unfilter",
    label: t("board.filter.clear"),
    className: "filter-clear",
    onClick: () => onPick({ ...now, agent: "", picked: "", parent: "" }),
  });
  const m = menu({
    label: t("board.filter"),
    content: [],
    buttonClass: "icon-button filter-button",
    panelClass: "filter-menu",
    head: [
      field(agent, t("board.filter.agent")),
      field(picked, t("board.filter.picked")),
      field(parent, t("board.filter.parent")),
    ],
  });
  // A value from the URL the board offers no more (a closed parent, an
  // agent with no card) still shows as picked, so the picker matches the
  // count on the funnel.
  const fill = (el, name, offered) => {
    const lost = now[name] && !offered.some(([value]) => value === now[name]);
    const shown = name === "parent" ? shortKey(now[name]) : now[name];
    const options = lost ? [...offered, [now[name], shown]] : offered;
    el.replaceChildren(
      h("option", { value: "" }, t("board.filter.any")),
      ...options.map(([value, text]) =>
        h("option", { value, selected: value === now[name] }, text),
      ),
    );
    el.value = now[name];
  };
  syncs.set(m.el, (next, choices) => {
    now = next;
    const on = [now.agent, now.picked, now.parent].filter(Boolean).length;
    const label = on ? tn("board.filter.on", on) : t("board.filter");
    m.button.setAttribute("aria-label", label);
    m.panel.querySelector(".menu-list")?.setAttribute("aria-label", label);
    m.button.classList.toggle("filter-on", on > 0);
    // The funnel and its tip, solid with the count while a filter is on.
    m.button.replaceChildren(
      ...[
        icon("filter", { active: on > 0 }),
        tip(label, { "aria-hidden": "true" }),
        on > 0 &&
          h(
            "span",
            { class: "filter-count", "aria-hidden": "true" },
            String(on),
          ),
      ].filter(Boolean),
    );
    fill(
      agent,
      "agent",
      choices.agents.map((a) => [a, a]),
    );
    fill(picked, "picked", [
      ["yes", t("board.filter.pickedYes")],
      ["no", t("board.filter.pickedNo")],
    ]);
    fill(
      parent,
      "parent",
      choices.parents.map((c) => [c.key, `${shortKey(c)} · ${c.subject}`]),
    );
    if (on) {
      if (!clear.parentElement) m.panel.append(clear);
    } else if (clear.parentElement) {
      // Clear filter, gone with the last filter, hands its focus to the
      // first picker.
      const had = document.activeElement === clear;
      clear.remove();
      if (had) agent.focus();
    }
  });
  syncFilterMenu(m.el, f, choices);
  return m.el;
}

// Redraws a filterMenu for the filter f and its choices, keeping the element.
export function syncFilterMenu(el, f, choices) {
  syncs.get(el)?.(f, choices);
}

export const sideHash = (status, f, workspace = null) =>
  inWorkspace(`#/status/${status}?${query(f)}`, workspace);

export const depsHash = (f, workspace = null) =>
  inWorkspace(f.repo ? `#/deps?${query(f)}` : "#/deps", workspace);

// The card modal's hash, under `workspace` when one is shown.
export const cardHash = (key, workspace, action) =>
  inWorkspace(`#/card/${key}${action ? `?action=${action}` : ""}`, workspace);

// Blocked/Closed counts of the cards the current filter shows.
export function sideCounts(cards) {
  return Object.fromEntries(
    SIDE_STATUSES.map((s) => [s, cards.filter((c) => c.status === s).length]),
  );
}

// Each column's icon: its empty state's, and the phone's column picker's.
const EMPTY = {
  initial: "chevron",
  queued: "tray",
  planning: "plan",
  processing: "working",
  verifying: "check",
  merged: "merge",
};

// What an empty column says: its own line, or a filter miss. A filter miss
// offers no action here: the board's one notice clears the filter.
export function emptyCopy(status, filtered) {
  if (filtered) return { icon: "unfilter", text: t("board.empty.filtered") };
  return { icon: EMPTY[status], text: t(`board.empty.${status}`) };
}

// Which notice floats over the columns: "empty" when the repo has no card
// on the board, "miss" when a filter or search shows none, else null.
export function noticeKind({ total, shown, filtered }) {
  if (filtered) return shown === 0 ? "miss" : null;
  return total === 0 ? "empty" : null;
}

// The board's New card: a plain icon, no stamp, its name in its tip.
export const newCardAction = (onClick, className = "", label = null) =>
  iconAction("button", {
    name: "deal",
    label: label ?? t("create.title"),
    className,
    onClick,
  });

// What floats over the veiled columns: a title, one line and one next step.
// An empty board offers New card, unless it is closed, onCreate then being
// null; a filter miss offers Clear filter with the count. Its title names it;
// the slot it goes in reads it out.
export function boardNotice(kind, { total = 0, onCreate, onClear }) {
  const title = h(
    "h2",
    { class: "board-notice-title", id: "board-notice-title" },
    t(`board.notice.${kind}.title`),
  );
  const frame = (...body) =>
    h(
      "section",
      {
        class: `board-notice board-notice-${kind}`,
        "aria-labelledby": "board-notice-title",
      },
      ...body,
    );
  if (kind === "empty")
    return frame(
      icon("tray"),
      title,
      h(
        "p",
        { class: "empty" },
        t(onCreate ? "board.empty.board" : "board.empty.closed"),
      ),
      onCreate && newCardAction(onCreate),
    );
  return frame(
    illustration("no-match"),
    title,
    h("p", { class: "empty" }, t("board.empty.filtered")),
    h(
      "p",
      { class: "board-notice-count" },
      t("board.filter.hits", { shown: 0, total }),
    ),
    iconAction("button", {
      name: "unfilter",
      label: t("board.clearFilter"),
      className: "clear-filter icon-button-primary icon-button-labelled",
      onClick: onClear,
    }),
  );
}

// Columns under the notice stay in view, blurred and out of reach: inert
// takes them out of focus, drag and the accessibility tree.
export function veil(el, on) {
  el.classList.toggle("board-veiled", on);
  if (on) el.setAttribute("inert", "");
  else el.removeAttribute("inert");
}

export const menuLabel = (card) =>
  t("board.menu.label", { key: shortKey(card) });

// Merged's card list starts folded on the wide board; the choice lasts for this page session.
let mergedOpen = false;

export const foldable = (status, single) => status === "merged" && !single;

export function foldHint(count) {
  if (count === 0) return t("board.fold.none");
  return tn("board.fold.hidden", count);
}

// Narrow screens show one column; the pick lasts for this page session.
export const NARROW = "(max-width: 40rem)";
// A phone-width navbar: the action icons must stay on one line.
export const PHONE = "(max-width: 22.5rem)";
let column = BOARD_STATUSES[0];

// matchMedia where a window exists; a stub elsewhere so a view can render in tests.
export function mediaQuery(query) {
  const media = globalThis.window?.matchMedia?.(query);
  if (media) return media;
  return {
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  };
}

export function columnCounts(cards) {
  return BOARD_STATUSES.map((s) => ({
    status: s,
    count: cards.filter((c) => c.status === s).length,
  }));
}

// Flip one value of a filter; the last shown value cannot be turned off.
export function toggleFilter(selected, value, all) {
  const shown = selected.length ? selected : all;
  const next = shown.includes(value)
    ? shown.filter((v) => v !== value)
    : all.filter((v) => v === value || shown.includes(v));
  if (next.length === 0) return selected;
  return next.length === all.length ? [] : next;
}

export function pickLabel(pick, now = new Date()) {
  const at = new Date(pick.at);
  const time = clockTime(at);
  const sameDay = at.toDateString() === now.toDateString();
  const day = sameDay
    ? ""
    : t("board.pick.day", {
        day: formatDay(at, { month: "short", day: "numeric" }),
      });
  return t("board.pick.at", { day, time, agent: pick.agent });
}

// The card's type: its icon, which tells the four apart by shape, then its
// name unless `named` is false. Solid when active (a type chip pressed), else
// the outline.
export function typeMark(type, { active = false, named = true } = {}) {
  return h(
    "span",
    { class: `type type-${type}` },
    icon(type, { active }),
    named && LABELS[type],
  );
}

export const pickTip = (pick, now) => sentence(pickLabel(pick, now));

export { activePick };

// key → every card nested under it, at any depth, in `cards` order.
export function nestedUnder(cards) {
  const kids = Map.groupBy(cards, (c) => c.parent);
  const below = (key) =>
    (kids.get(key) ?? []).flatMap((c) => [c, ...below(c.key)]);
  return below;
}

// The toast after Queue or Unqueue moved `count` cards.
export function queuedText(run, count) {
  return tn(run === "queue" ? "board.queued" : "board.unqueued", count);
}

// setTimeout's longest delay; a longer one would fire at once.
const MAX_DELAY = 2 ** 31 - 1;

// Milliseconds until the first pick lease among `cards` runs out, or null.
export function nextExpiry(cards, now = new Date()) {
  const left = cards
    .map((c) => activePick(c, now)?.leaseUntil)
    .filter(Boolean)
    .map((until) => new Date(until) - now);
  return left.length ? Math.min(...left, MAX_DELAY) : null;
}

// One timer that redraws when the next pick on screen expires.
export function expiryTimer(redraw) {
  let id = null;
  const stop = () => {
    clearTimeout(id);
    id = null;
  };
  return {
    stop,
    set(cards) {
      stop();
      const ms = nextExpiry(cards);
      if (ms !== null) id = setTimeout(redraw, ms);
    },
  };
}

// Tile menu entries; actions open the card detail focused on that form, while
// Queue and Unqueue (`run`) act at once. `below` is every card nested under it;
// `closed`, a repository that is not approved, turns Queue off.
export function cardMenu(
  card,
  {
    movable = false,
    first,
    last,
    below,
    workspace = null,
    closed = false,
  } = {},
) {
  const href = (action) => cardHash(card.key, workspace, action);
  return [
    { label: t("menu.open"), href: href() },
    { label: t("menu.comment"), href: href("comment") },
    canQueue(card, below) && {
      label: closed ? closedLabel(t("menu.queue")) : t("menu.queue"),
      run: "queue",
      ...(closed ? { disabled: true } : {}),
    },
    canUnqueue(card, below) && { label: t("menu.unqueue"), run: "unqueue" },
    canClose(card) && { label: t("menu.close"), href: href("close") },
    card.status === "blocked" && {
      label: t("menu.unblock"),
      href: href("unblock"),
    },
    movable && { label: t("menu.up"), move: "up", disabled: first },
    movable && { label: t("menu.down"), move: "down", disabled: last },
  ].filter(Boolean);
}

// What dropping `card` on the `to` list does, or null when that list refuses
// it: Queued queues and Initial unqueues (by the menu's rules), Closed opens
// the close form, and a blocked card dropped on Initial or Queued opens the
// unblock form. Planning, Processing, Verifying, Merged and Blocked belong to
// agents and the lifecycle, so they take no drop.
export function dropAction(card, to, below = []) {
  if (!card) return null;
  if (to === "closed") return canClose(card) ? "close" : null;
  if (to !== "initial" && to !== "queued") return null;
  if (card.status === "blocked")
    return unblockTargets(card).includes(to) ? "unblock" : null;
  if (to === "queued") return canQueue(card, below) ? "queue" : null;
  return canUnqueue(card, below) ? "unqueue" : null;
}

// Where Alt+←/→ carries `card` from the `from` column: the column on that side
// (`dir` -1 or +1) and what dropping it there does, by the drop's own rules.
// `action` is null when that column refuses the card; null when there is no
// column on that side.
export function crossTarget(card, from, dir, below = []) {
  const at = BOARD_STATUSES.indexOf(from);
  const to = at === -1 ? undefined : BOARD_STATUSES[at + dir];
  if (!to) return null;
  return { to, action: dropAction(card, to, below) };
}

// Alt+←/→: the same action as a drop on that column (onCarry), at the card's
// own rank; a refused one only toasts why and calls no API.
export function keyCross({ toast, onCarry }, card, cross) {
  if (!cross?.action) return toast(crossRefused(cross), "warning");
  onCarry(card, cross.action, cross.to, null);
}

// The hint for an Alt+←/→ that crossTarget refused.
export function crossRefused(cross) {
  return cross
    ? t("board.cross.refused", { column: LABELS[cross.to] })
    : t("board.cross.edge");
}

// What a screen reader hears after a keyboard move: the card's column and place.
export function placeText(status, at, count) {
  return t("board.place", { column: LABELS[status], n: at + 1, count });
}

// One polite live region, kept across redraws so a new text is read out.
let liveRegion = null;
export function announce(text, doc = document) {
  if (!liveRegion?.isConnected) {
    liveRegion = h("div", {
      class: "visually-hidden",
      role: "status",
      "aria-live": "polite",
    });
    doc.body.append(liveRegion);
  }
  liveRegion.replaceChildren(doc.createTextNode(text));
  return liveRegion;
}

// The card modal on one action's form; `to` preselects the unblock target.
export function actionHash(key, action, to) {
  const q = new URLSearchParams({ action });
  if (to) q.set("to", to);
  return `#/card/${key}?${q}`;
}

// Where `key` sits in its column of `cards` (board order), as the move that
// puts it back there: before the card below it, else after the card above
// it; null when it is alone or not there.
export function placeTarget(cards, key) {
  const card = cards.find((c) => c.key === key);
  if (!card) return null;
  const column = cards
    .filter((c) => c.status === card.status)
    .map((c) => c.key);
  const at = column.indexOf(key);
  if (at < column.length - 1) return { before: column[at + 1] };
  if (at > 0) return { after: column[at - 1] };
  return null;
}

// Takes back a Queue or Unqueue (`action`) of `card` that moved the cards
// `moved` (their keys, as api.js returns them, or the cards): the opposite call on each
// of them alone, so an epic's cards that stayed put stay put, then, for a
// task, bug or empty goal, the move back to `place` (placeTarget). A refusal
// toasts why.
export function undoQueue({ api, toast }, card, action, place, moved) {
  return async () => {
    const back = action === "queue" ? api.unqueueCard : api.queueCard;
    try {
      for (const m of moved) await back(m.key ?? m);
      if (place && leaf(card)) await api.moveCard(card.key, place);
    } catch (err) {
      toast(sentence(err.message), "error");
    }
  };
}

// Takes back a move of `key` within its column: the move back to `place`.
export function undoMove({ api, toast }, key, place) {
  return async () => {
    try {
      await api.moveCard(key, place);
    } catch (err) {
      toast(sentence(err.message), "error");
    }
  };
}

// Carries out a drop of `card` that dropAction allowed. Close and unblock
// open their form, which asks for the reason; queue and unqueue act at once,
// then place a task, bug or empty goal at the drop `target` (rank is global)
// when there is one. An epic or story with cards only moves its descendants,
// so it keeps its place. A queue or unqueue offers Undo, back to `place`.
// → false when the server refused it and the card stayed.
export async function carry(
  { api, toast, go, place = null },
  card,
  action,
  to,
  target,
) {
  const { key } = card;
  if (action === "close" || action === "unblock")
    return go(actionHash(key, action, action === "unblock" ? to : null));
  const call = action === "queue" ? api.queueCard : api.unqueueCard;
  let moved;
  try {
    moved = await call(key);
  } catch (err) {
    toast(sentence(err.message), "error");
    return false;
  }
  const done = queuedText(action, moved.length);
  const undo = undoQueue({ api, toast }, card, action, place, moved);
  if (!target || !leaf(card)) return toast(done, "info", { undo });
  try {
    await api.moveCard(key, target);
    toast(done, "info", { undo });
  } catch (err) {
    toast(
      t("board.notPlaced", { done, reason: sentence(err.message) }),
      "error",
    );
  }
}

// Live redraws held while a drag carries a card (so its source stays in the
// document) and while a held action runs (so a queued card does not jump to
// its old rank before it is placed); one redraw follows once both end.
// A drag that ended without an accepted drop leaves its key for the next
// draw to skip, so that card is not animated when the held update lands.
export function heldRedraw(draw, drag = { carrying, afterCarry }) {
  let holding = 0;
  let missed = false;
  let stopped = false;
  let quiet = null;
  const flush = (ended) => {
    if (ended && ended.accepted === false) quiet = ended.key;
    if (stopped || holding || drag.carrying() || !missed) return;
    missed = false;
    draw();
  };
  return {
    onChange() {
      missed = true;
      drag.afterCarry(flush);
    },
    // → `work`; redraws it causes wait until it settles.
    hold(work) {
      holding++;
      return Promise.resolve(work).finally(() => {
        holding--;
        flush();
      });
    },
    stop() {
      stopped = true;
    },
    // The card a cancelled drag must not animate, once.
    quietKey() {
      const key = quiet;
      quiet = null;
      return key;
    },
  };
}

// Where a redraw glides from. A just-dropped card starts at its slot;
// a drag that ended without a drop contributes no landing and is marked
// still, so that card stays put while the rest of the update still moves.
export function glideFrom(before, landing, quietKey, now = Date.now()) {
  const seed = landing && landing.key !== quietKey ? landing : null;
  const seeded = landingSeed(before, seed, now);
  if (!seeded || !quietKey || !seeded.has(quietKey)) return seeded;
  const out = new Map(seeded);
  out.set(quietKey, { ...out.get(quietKey), still: true });
  return out;
}

// Makes the lists (.stack[data-status]) and side links under `root` drop
// zones for the cards in `all`; lists still reorder by onMove, and Alt+←/→
// on a card calls onCross(card, crossTarget(…)). `below` is every card nested
// under a key. → the detach functions.
export function enableDrops(root, { all, below, onMove, onCarry, onCross }) {
  const byKey = new Map(all.map((c) => [c.key, c]));
  const zone = (el) => {
    const to = el.dataset.status;
    const action = (key) => dropAction(byKey.get(key), to, below(key));
    return {
      accepts: (key) => action(key) !== null,
      onDrop: (key, target = null) =>
        onCarry(byKey.get(key), action(key), to, target),
    };
  };
  return [
    ...[...root.querySelectorAll(".stack[data-status]")].map((list) =>
      enableReorder(list, {
        onMove,
        onCross: (key, dir) =>
          onCross?.(
            byKey.get(key),
            crossTarget(byKey.get(key), list.dataset.status, dir, below(key)),
          ),
        zone: list.closest(".pile"),
        ...zone(list),
      }),
    ),
    ...[...root.querySelectorAll(".side-link[data-status]")].map((el) =>
      enableDropZone(el, zone(el)),
    ),
  ];
}

// Each menu item's icon, by what it does: its run, its move, or the form
// its link opens (none: the card itself).
const MENU_ICONS = {
  open: "chevron",
  comment: "comment",
  queue: "queue",
  unqueue: "unqueue",
  close: "archive",
  unblock: "unblock",
  up: "up",
  down: "down",
};

const menuIcon = (m) =>
  MENU_ICONS[m.run ?? m.move ?? m.href.split("action=")[1] ?? "open"];

function actionsMenu(card, opts) {
  const items = cardMenu(card, opts).map((m) =>
    iconAction(m.href ? "a" : "button", {
      name: menuIcon(m),
      label: m.label,
      ...(m.href
        ? { href: m.href, draggable: "false" }
        : {
            dataset: m.move && { move: m.move },
            disabled: m.disabled,
            onClick: m.run && (() => opts.onRun(card.key, m.run)),
          }),
    }),
  );
  const m = menu({
    label: menuLabel(card),
    tip: t("board.menu.tip"),
    listLabel: t("board.menu.list", { key: shortKey(card) }),
    buttonClass: "tile-menu-button",
    panelClass: "tile-menu",
    id: `menu-${card.key}`,
    items,
  });
  return [m.button, m.panel];
}

function pickBadge(card, pick) {
  const id = `pick-tip-${card.key}`;
  return h(
    "span",
    {
      class: "pick-badge",
      tabindex: "0",
      role: "img",
      "aria-label": t("board.pickedBy", { agent: pick.agent }),
      "aria-describedby": id,
    },
    // Who is on it, as its logo; its name is in the label and the tip.
    agentLogo(pick.agent),
    tip(h("time", { datetime: pick.at }, pickTip(pick)), { id }),
  );
}

// The card's agent and model, when set: who may pick it and what it runs on.
// One quiet glyph, the agent's logo (a chip for a model alone), with both
// named in full in its tip. While its step decides and nobody holds the card,
// they are the step's: who it waits for.
export function assignMark(card) {
  const waits = waitsFor(card);
  const { agent, model } = waits ? card.step : card;
  if (!agent && !model) return null;
  const tip =
    waits ??
    [
      agent && t("board.assign.agent", { agent }),
      model && t("board.assign.model", { model }),
    ]
      .filter(Boolean)
      .join(t("list.sep"));
  return withTip(
    h(
      "span",
      { class: "assign-mark", role: "img", "aria-label": tip },
      agent ? agentLogo(agent) : icon("model"),
    ),
    tip,
    { named: true, fixed: true },
  );
}

// A routine task's round in words: the round it is on (the rounds done so far
// plus one) and the rounds done.
export const routineText = (card) =>
  [
    t("board.routine", { round: (card.round ?? 0) + 1 }),
    tn("board.routineDone", card.round ?? 0),
  ].join(t("list.sep"));

// A routine task's mark: ↻ and the round it is on, routineText as its tip.
export function routineMark(card) {
  if (!card.routine) return null;
  const round = (card.round ?? 0) + 1;
  const tip = routineText(card);
  return withTip(
    h(
      "span",
      { class: "routine-mark", role: "img", "aria-label": tip },
      h("span", { class: "routine-icon", "aria-hidden": "true" }, "\u21bb"),
      h("span", { class: "routine-round" }, String(round)),
    ),
    tip,
    { named: true, fixed: true },
  );
}

// What an unstarted card still waits on before the server dispatches it: one
// line per dependency that has neither passed nor merged, a closed one marked
// as the reason it will not be dispatched.
export function waitMark(card) {
  const waiting = card.waitingOn ?? [];
  if (waiting.length === 0) return null;
  const closed = new Set(card.closedDeps ?? []);
  return h(
    "span",
    { class: "wait-mark" },
    waiting.map((key) =>
      closed.has(key)
        ? h(
            "span",
            { class: "wait-dep wait-closed" },
            t("board.depClosed", { key: shortKey(key) }),
          )
        : h(
            "span",
            { class: "wait-dep" },
            t("board.waitingOn", { key: shortKey(key) }),
          ),
    ),
  );
}

// What a card waits on, as one glyph on its tile: an hourglass, with the
// count when it waits on more than one card, in the alarm colour once a
// dependency was closed (the card will not be dispatched); waitMark's lines
// are its tip and its name.
export function waitBadge(card) {
  const lines = waitMark(card);
  if (!lines) return null;
  const waiting = card.waitingOn;
  const closed = new Set(card.closedDeps ?? []);
  const label = waiting
    .map((key) =>
      t(closed.has(key) ? "board.depClosed" : "board.waitingOn", {
        key: shortKey(key),
      }),
    )
    .join(t("list.sep"));
  const stuck = waiting.some((key) => closed.has(key));
  return withTip(
    h(
      "span",
      {
        class: stuck ? "wait-badge wait-badge-closed" : "wait-badge",
        role: "img",
        "aria-label": label,
      },
      icon("wait"),
      waiting.length > 1 &&
        h(
          "span",
          { class: "wait-count", "aria-hidden": "true" },
          String(waiting.length),
        ),
    ),
    lines,
    { named: true, fixed: true },
  );
}

// A card filed beneath a parent the hierarchy does not allow, before the server
// enforced it: always shown, with the server's reason as its tip.
export function hierarchyMark(card) {
  if (!card.hierarchyViolation) return null;
  return withTip(
    h(
      "span",
      {
        class: "hierarchy-mark",
        "aria-label": t("board.misplacedTip", {
          reason: card.hierarchyViolation,
        }),
      },
      t("board.misplaced"),
    ),
    card.hierarchyViolation,
    { named: true, fixed: true },
  );
}

// The card's parent, when it has one: a link to it showing the parent's type
// icon in its colour, with its type, short key and subject in the tip.
// parentOf(key) → the parent card when the board holds it; without it the
// mark is a plain up arrow named by the key alone.
export function parentMark(card, parentOf = () => null, workspace = null) {
  if (!card.parent) return null;
  const parent = parentOf(card.parent);
  const label = t("board.parent", {
    parent: parent
      ? `${LABELS[parent.type]} ${shortKey(parent)} · ${parent.subject}`
      : shortKey(card.parent),
  });
  return withTip(
    h(
      "a",
      {
        class: parent ? `type type-${parent.type} tile-parent` : "tile-parent",
        href: cardHash(card.parent, workspace),
        draggable: "false",
        "aria-label": label,
      },
      icon(parent?.type ?? "up"),
    ),
    label,
    { named: true, fixed: true },
  );
}

// A movable tile's handle: dots at its left edge that show on hover and
// focus, saying the card drags (and which keys move it). The whole tile drags;
// the grip only shows where to take it. Screen readers have the keys already.
export function gripMark() {
  return withTip(
    h("span", { class: "tile-grip", "aria-hidden": "true" }, icon("grip")),
    t("board.grip"),
    { named: true, fixed: true },
  );
}

// The tile's type as its icon alone, named for screen readers and on hover.
export function tileType(card) {
  const name = t("board.typeMark", { type: LABELS[card.type] });
  return withTip(
    h(
      "span",
      {
        class: `type type-${card.type} tile-type`,
        role: "img",
        "aria-label": name,
      },
      icon(card.type),
    ),
    name,
    { named: true, fixed: true },
  );
}

// The tile's detail (its full key and, on a card that moves, the keys that
// move it) in a tip that floats beside the tile, so the tile keeps its size on
// hover and focus. It opens on hover, on keyboard focus of the subject and on a
// long press.
export function tileTip(card, movable = false) {
  return h(
    "span",
    {
      id: `tile-tip-${card.key}`,
      class: "tip tile-tip tip-fixed",
      role: "tooltip",
    },
    h("span", { class: "tile-tip-key" }, card.key),
    movable && h("span", { class: "tile-tip-keys" }, t("board.keys")),
  );
}

// A tile shows its subject, type, short key, parent, agent and model, pick
// badge and menu, always the same; the rest is in its tip (tileTip).
// opts.parentOf(key) finds the parent card (see parentMark); an epic or story
// shows opts.blockedBelow(key), its blocked cards, linking to opts.blockedHref.
export function cardFace(card, opts = {}) {
  const {
    movable = false,
    workspace = null,
    parentOf,
    blockedBelow,
    blockedHref,
  } = opts;
  const pick = activePick(card);
  return h(
    "li",
    {
      class: `board-card status-${card.status}${pick ? " picked" : ""}`,
      dataset: { key: card.key, type: card.type, holdTip: "" },
      draggable: movable ? "true" : null,
    },
    h(
      "a",
      {
        class: "card-subject",
        href: cardHash(card.key, workspace),
        draggable: "false",
        "aria-describedby": `tile-tip-${card.key}`,
        "aria-keyshortcuts": movable
          ? "Alt+ArrowUp Alt+ArrowDown Alt+ArrowLeft Alt+ArrowRight"
          : null,
      },
      card.subject,
    ),
    hierarchyMark(card),
    h(
      "span",
      { class: "tile-foot" },
      tileType(card),
      h("span", { class: "tile-key" }, shortKey(card)),
      parentMark(card, parentOf, workspace),
      waitBadge(card),
      blockedBadge(blockedBelow?.(card.key), blockedHref),
      routineMark(card),
      assignMark(card),
      pick && pickBadge(card, pick),
      actionsMenu(card, opts),
    ),
    tileTip(card, movable),
    movable && gripMark(),
  );
}

// The off-board lists' icons, the same as their navbar views'.
const SIDE_ICONS = { blocked: "blocked", closed: "closed" };

// The most blocked cards the Blocked link's tip lists; the rest are counted.
export const SIDE_TIP_MAX = 8;

// The Blocked link's tip: a line per blocked card with its key, the cause's
// label and the one-line summary of why.
export function blockedTip(blocked, id) {
  const el = tip(blockedLines(blocked), { id, "aria-hidden": "true" });
  el.className = "tip side-tip";
  return el;
}

// A line per blocked card, its key, cause and why, up to SIDE_TIP_MAX; the
// rest are counted.
export function blockedLines(blocked) {
  const shown = blocked.slice(0, SIDE_TIP_MAX);
  const rest = blocked.length - shown.length;
  return [
    shown.map((c) =>
      h(
        "span",
        { class: "side-tip-line", dataset: { key: c.key } },
        h("span", { class: "side-tip-key" }, shortKey(c)),
        " ",
        blockTipBody(c),
      ),
    ),
    rest > 0 &&
      h("span", { class: "side-tip-more" }, t("status.more", { n: rest })),
  ];
}

// An epic's or story's blocked cards below it, which leave the columns: a red
// count on its tile, a link to the Blocked view, their reasons in its tip.
export function blockedBadge(blocked, href) {
  if (!blocked?.length) return null;
  return withTip(
    h(
      "a",
      {
        class: "blocked-badge",
        href,
        draggable: "false",
        "aria-label": tn("board.blockedBelow", blocked.length),
      },
      icon("blocked"),
      h(
        "span",
        { class: "blocked-count", "aria-hidden": "true" },
        String(blocked.length),
      ),
    ),
    blockedLines(blocked),
    { fixed: true, tipClass: "side-tip" },
  );
}

// blocked: the blocked cards, whose reasons the Blocked link shows on hover,
// keyboard focus and a long press.
export function sideLinks(
  counts,
  f,
  current = null,
  workspace = null,
  blocked = [],
) {
  return h(
    "nav",
    { class: "side-links", "aria-label": t("board.side") },
    SIDE_STATUSES.map((s) => {
      const tipped = s === "blocked" && blocked.length > 0;
      const tipId = tipped ? "side-tip-blocked" : null;
      return h(
        "a",
        {
          class: `side-link side-${s}${s === "blocked" && counts[s] > 0 ? " side-hot" : ""}`,
          href: sideHash(s, f, workspace),
          dataset: tipped ? { status: s, holdTip: "" } : { status: s },
          "aria-current": s === current ? "page" : null,
          "aria-describedby": tipId,
        },
        icon(SIDE_ICONS[s], { active: s === current }),
        LABELS[s],
        h("span", { class: "count" }, counts[s]),
        tipped && blockedTip(blocked, tipId),
      );
    }),
  );
}

export const blockedOf = (side) => side.filter((c) => c.status === "blocked");

// A row's overflow: its secondary actions, names written out, behind one
// More button; label names the button when the row needs its own.
export function moreActions(actions, label = t("board.more")) {
  return menu({
    label,
    className: "toolbar-more",
    items: actions,
  });
}

// The view's own controls, in a bar below the navbar.
export function subbar(...lead) {
  return h(
    "div",
    { class: "toolbar subbar" },
    h("div", { class: "toolbar-lead" }, lead),
  );
}

// The board's warning that this repo is not approved, or that its rules and
// merge checks are stuck.
// It links to the setup page, where the read error can be fixed.
export function attentionAction(repo, href) {
  const s = readState(repo);
  const label = isClosed(repo)
    ? t(`review.notice.${repo.review}`)
    : s.tone === "alarm"
      ? s.detail
        ? t("board.unreadable.detail", { detail: s.detail })
        : t("board.unreadable")
      : repo.readStatus === "no_url"
        ? t("board.noUrl")
        : t("board.relink");
  return iconAction("a", {
    name: "alert",
    label,
    className: "icon-button-alarm",
    href,
  });
}

// The keys of the cards a board search matches (see matchesSearch).
export function searchHits(cards, query) {
  return new Set(
    cards.filter((c) => matchesSearch(c, query)).map((c) => c.key),
  );
}

// The board's search: a magnifier that opens its box (it stays open while it
// has focus or text, see .board-search in toolbar.css). It finds a card by
// CO-86, 86 or its full key, or by words of its subject. onSearch(query) runs
// as it changes.
export function searchBox(query, onSearch) {
  const input = h("input", {
    type: "search",
    id: "board-search-input",
    class: "board-search-input",
    value: query,
    placeholder: t("board.search.placeholder"),
    "aria-label": t("board.search"),
    autocomplete: "off",
    spellcheck: "false",
  });
  input.addEventListener("input", () => onSearch(input.value));
  return h(
    "div",
    { class: "board-search", role: "search" },
    withTip(
      h(
        "label",
        { class: "board-search-icon", for: "board-search-input" },
        icon("search"),
      ),
      t("board.search"),
      { named: true },
    ),
    input,
    h("span", {
      class: "visually-hidden search-status",
      role: "status",
      "aria-live": "polite",
    }),
  );
}

// The location hash with `name=value`, or without `name` when value is blank.
export function withParam(hash, name, value) {
  const at = hash.indexOf("?");
  const path = at === -1 ? hash : hash.slice(0, at);
  const params = new URLSearchParams(at === -1 ? "" : hash.slice(at + 1));
  if (String(value ?? "").trim()) params.set(name, value);
  else params.delete(name);
  const rest = params.toString().replaceAll("%2C", ",");
  return rest ? `${path}?${rest}` : path;
}

// The location hash with the search as its `q=`, or without one when empty.
export const withSearch = (hash, query) => withParam(hash, "q", query);

// Hides the tiles of `root` a search does not match → how many still show.
// Each column then counts the tiles it shows, and one whose every tile is
// hidden says so.
export function applySearch(root, cards, query) {
  const hits = searchHits(cards, query);
  const on = String(query ?? "").trim() !== "";
  let shown = 0;
  for (const el of root.querySelectorAll(".board-card")) {
    const hit = !on || hits.has(el.dataset.key);
    el.hidden = !hit;
    if (hit) shown++;
  }
  for (const pile of root.querySelectorAll(".pile")) {
    const tiles = [...pile.querySelectorAll(".board-card")];
    const seen = tiles.filter((el) => !el.hidden).length;
    const count = pile.querySelector(".pile-title .count");
    if (count) count.textContent = String(on ? seen : tiles.length);
    const miss = pile.querySelector(".search-miss");
    if (miss) miss.hidden = !(on && seen === 0 && tiles.length > 0);
    // The phone's picker counts the same tiles.
    const status = pile.querySelector(".stack")?.dataset.status;
    const option = status
      ? root.querySelector(`.column-option[data-status="${status}"] .count`)
      : null;
    if (option) option.textContent = String(on ? seen : tiles.length);
  }
  const status = root.querySelector(".search-status");
  if (status) status.textContent = on ? tn("board.search.hits", shown) : "";
  return shown;
}

// The board's own controls: the type filter, the search box and the
// off-board lists, which are also drop targets. The repo and general actions
// live in the navbar. syncBoardBar redraws it in place for another filter.
export function boardBar({
  filter,
  side,
  go,
  search = null,
  workspace = null,
  choices = null,
}) {
  let now = filter;
  const types = chips(
    t("board.types"),
    TYPES,
    filter.type,
    (v) =>
      go(
        boardHash(
          { ...now, type: toggleFilter(now.type, v, TYPES) },
          workspace,
        ),
      ),
    typeMark,
    { iconOnly: true },
  );
  const funnel =
    choices &&
    filterMenu(filter, choices, (next) => go(boardHash(next, workspace)));
  const links = (side) =>
    sideLinks(sideCounts(side), now, null, workspace, blockedOf(side));
  const sideNav = links(side);
  const bar = subbar(types, funnel, search, sideNav);
  syncs.set(bar, (next) => {
    now = next.filter;
    syncs.get(types)(now.type);
    if (funnel) syncFilterMenu(funnel, now, next.choices);
    syncSideLinks(sideNav, links(next.side));
  });
  return bar;
}

// Brings the off-board links of `nav` to those of `fresh` in place, so a
// focused link keeps its focus: its href, count, hot mark and blocked tip.
function syncSideLinks(nav, fresh) {
  const was = nav.querySelectorAll(".side-link");
  [...fresh.querySelectorAll(".side-link")].forEach((link, i) => {
    const el = was[i];
    el.setAttribute("href", link.getAttribute("href"));
    el.classList.toggle("side-hot", link.classList.contains("side-hot"));
    el.querySelector(".count").textContent =
      link.querySelector(".count").textContent;
    const tipNow = link.querySelector(".side-tip");
    const tipWas = el.querySelector(".side-tip");
    if (tipWas && tipNow) tipWas.replaceWith(tipNow);
    else if (tipWas) {
      tipWas.remove();
      el.removeAttribute("aria-describedby");
      el.removeAttribute("data-hold-tip");
    } else if (tipNow) {
      el.append(tipNow);
      el.setAttribute("aria-describedby", tipNow.id);
      el.setAttribute("data-hold-tip", "");
    }
  });
}

// Redraws a boardBar for the filter, the side cards and the filter choices
// given, keeping the bar, its chips, its filter menu and its search box.
export function syncBoardBar(bar, { filter, side, choices }) {
  syncs.get(bar)?.({ filter, side, choices });
}

// A group of toggle chips, one per value of `all`, pressed for `selected`.
// An `iconOnly` chip draws its mark without the name, which becomes the
// chip's accessible name and the tip it shows on hover, focus and a long
// press.
export function chips(
  label,
  all,
  selected,
  onToggle,
  mark,
  { iconOnly = false } = {},
) {
  const buttons = all.map((v) =>
    h("button", { type: "button", class: "chip", onClick: () => onToggle(v) }),
  );
  const tips = iconOnly
    ? buttons.map((button, i) => {
        button.className = "chip chip-icon";
        button.setAttribute("aria-label", LABELS[all[i]]);
        withTip(button, LABELS[all[i]], { named: true });
        return button.children[0];
      })
    : [];
  const group = h(
    "div",
    { class: "chips", role: "group", "aria-label": label },
    buttons,
  );
  // Each chip's pressed state and mark, for the selected values.
  const press = (selected) => {
    const shown = selected.length ? selected : all;
    all.forEach((v, i) => {
      const on = shown.includes(v);
      buttons[i].setAttribute("aria-pressed", String(on));
      const face = mark ? mark(v, { active: on, named: !iconOnly }) : LABELS[v];
      buttons[i].replaceChildren(face, ...(iconOnly ? [tips[i]] : []));
    });
  };
  syncs.set(group, press);
  press(selected);
  return group;
}

function emptyState(status, filtered) {
  const copy = emptyCopy(status, filtered);
  return h(
    "div",
    { class: "empty-state" },
    icon(copy.icon),
    h("p", { class: "empty" }, copy.text),
  );
}

export const closeMergedLabel = () => t("board.closeMerged.label");

// The confirm dialog's question and its confirm button, for `count` cards.
export function closeMergedCopy(count) {
  return {
    title: tn("board.closeMerged.title", count),
    text: tn("board.closeMerged.text", count),
    confirm: tn("board.closeMerged.confirm", count),
    done: tn("board.closeMerged.done", count),
  };
}

// The Merged header's icon button; none when the column shows no card.
export function closeMergedButton(shown, onOpen) {
  if (shown === 0) return null;
  return iconAction("button", {
    name: "archive",
    label: closeMergedLabel(),
    className: "pile-action close-merged",
    onClick: onOpen,
  });
}

// Fills `dialog` with the confirm for closing every merged card of `repo`
// (`count` of them) and opens it. Cancel and Escape close it untouched;
// Confirm closes the cards, and the board empties the column on the change.
export function confirmCloseMerged(dialog, { api, toast }, { repo, count }) {
  const copy = closeMergedCopy(count);
  const error = errorLine();
  const close = () => dialog.close();
  const confirm = iconAction("button", {
    type: "submit",
    name: "archive",
    label: copy.confirm,
    className: "icon-button-primary",
  });
  const form = h(
    "form",
    {
      class: "close-merged-form",
      onSubmit: async (e) => {
        e.preventDefault();
        confirm.disabled = true;
        error.textContent = "";
        try {
          const closed = await api.closeMerged(repo);
          close();
          toast(closeMergedCopy(closed.length).done);
        } catch (err) {
          confirm.disabled = false;
          error.textContent = sentence(err.message);
        }
      },
    },
    h("h2", { class: "dialog-title", id: "close-merged-title" }, copy.title),
    h("p", { class: "close-merged-text" }, copy.text),
    error,
    h("div", { class: "dialog-actions" }, cancelAction(close), confirm),
  );
  clear(dialog);
  dialog.setAttribute("aria-labelledby", "close-merged-title");
  dialog.addEventListener(
    "close",
    () => dialog.removeAttribute("aria-labelledby"),
    { once: true },
  );
  dialog.append(form);
  modalFocus(dialog, { opener: document.activeElement });
  dialog.showModal();
  confirm.focus();
  return form;
}

// The phone's column picker: one row of the six columns, each its icon and
// count, named in its tip, so all six fit a 360px screen. `current` is the
// column on screen; onPick(status) shows another.
export function columnPicker(cards, onPick, current = column) {
  return h(
    "fieldset",
    { class: "column-picker" },
    h("legend", { class: "visually-hidden" }, t("board.column")),
    columnCounts(cards).map(({ status, count }) =>
      withTip(
        h(
          "label",
          { class: `column-option column-${status}`, dataset: { status } },
          h("input", {
            type: "radio",
            name: "column",
            value: status,
            checked: status === current,
            "aria-label": LABELS[status],
            onChange: () => onPick(status),
          }),
          icon(EMPTY[status]),
          h("span", { class: "count" }, count),
        ),
        LABELS[status],
        { named: true, fixed: true },
      ),
    ),
  );
}

export function pile(
  status,
  cards,
  {
    closed = false,
    filtered = false,
    onRun,
    onCloseMerged,
    below,
    single,
    workspace = null,
    parentOf,
    blockedBelow,
    blockedHref,
  },
) {
  const id = `pile-${status}`;
  const tipId = `stage-tip-${status}`;
  const stackId = `stack-${status}`;
  const collapsible = foldable(status, single);
  const stack = h(
    "ol",
    {
      class: "stack",
      id: stackId,
      "aria-labelledby": id,
      dataset: { status },
    },
    cards.map((c, i) =>
      cardFace(c, {
        movable: true,
        first: i === 0,
        last: i === cards.length - 1,
        below: below(c.key),
        closed,
        onRun,
        workspace,
        parentOf,
        blockedBelow,
        blockedHref,
      }),
    ),
  );
  const body = [
    stack,
    cards.length === 0 && emptyState(status, filtered),
  ].filter(Boolean);
  const hint =
    collapsible && h("p", { class: "fold-hint" }, foldHint(cards.length));
  // A search that hides every tile of the column says so (applySearch).
  const miss = h(
    "p",
    { class: "empty search-miss", hidden: true },
    t("board.empty.filtered"),
  );
  const count = h("span", { class: "count" }, cards.length);
  const panel = h(
    "section",
    {
      class: `pile pile-${status}${single && status === column ? " is-current" : ""}`,
      "aria-labelledby": id,
    },
    h(
      "h2",
      { class: "pile-title" },
      collapsible
        ? h(
            "button",
            {
              type: "button",
              class: "pile-toggle",
              id,
              "aria-controls": stackId,
              "aria-describedby": tipId,
              onClick: () => setOpen(!mergedOpen),
            },
            icon("chevron"),
            h("span", { class: "pile-name" }, LABELS[status]),
            count,
            stageTip(status, tipId),
          )
        : [stageName(status, { id, tipId }), count],
      onCloseMerged && closeMergedButton(cards.length, onCloseMerged),
    ),
    hint,
    miss,
    body,
  );
  function setOpen(open) {
    mergedOpen = open;
    panel
      .querySelector(".pile-toggle")
      .setAttribute("aria-expanded", String(open));
    hint.hidden = open;
    for (const el of body) el.hidden = !open;
  }
  if (collapsible) setOpen(mergedOpen);
  return panel;
}

// After a move, focus returns to the tile's menu button (menu moves) or link
// (Alt+arrows), and a move announces the card's column and place.
function restoreFocus(root, focus) {
  const item = root.querySelector(`[data-key="${focus.key}"]`);
  item
    ?.querySelector(focus.control ? ".tile-menu-button" : ".card-subject")
    .focus();
  const list = item?.parentElement;
  if (!focus.announce || !list?.dataset.status) return;
  const keys = [...list.children].filter((el) => el.dataset.key);
  announce(placeText(list.dataset.status, keys.indexOf(item), keys.length));
}

// The tile that holds focus, as a focus to restore: its menu (button or open
// list) gives the menu button back, anything else in it the subject link;
// null when focus is in no tile.
export function tileFocus(root, doc = globalThis.document) {
  const el = doc.activeElement;
  if (!el || !root.contains(el)) return null;
  const key = el.closest("[data-key]")?.dataset.key;
  if (!key) return null;
  return el.closest(".tile-menu-button, .tile-menu")
    ? { key, control: "menu" }
    : { key };
}

// A dialog's Cancel, as an icon: it closes the dialog untouched.
export const cancelAction = (onClick) =>
  iconAction("button", { name: "close", label: t("common.cancel"), onClick });

// Try again, as an icon.
export const retryAction = (onClick) =>
  iconAction("button", { name: "retry", label: t("common.retry"), onClick });

// What a view shows when its load fails: the reason and a retry.
export function loadError(err, onRetry) {
  return h(
    "main",
    { class: "page load-error", role: "alert" },
    h("h1", { class: "page-title" }, t("load.error")),
    h("p", { class: "load-error-text" }, sentence(err.message)),
    retryAction(onRetry),
  );
}

// Runs load(); on failure toasts the reason and paints loadError into root,
// unless root already shows the page (a background refetch), which stays.
// An empty root (a first load, not a redraw) shows the loader while it waits.
// → the loaded value, or null when it failed.
export async function loadOrShow(
  root,
  { toast, live, label = t("load.loading") },
  load,
  onRetry,
) {
  const stop = loadingIn(root, label);
  try {
    return await load();
  } catch (err) {
    if (live()) {
      toast(sentence(err.message), "error");
      if (!root.firstChild || root.querySelector(".loader, .load-error")) {
        clear(root);
        root.append(loadError(err, onRetry));
      }
    }
    return null;
  } finally {
    stop();
  }
}

// An empty server: add the first repository, then open its board.
// With GitHub sign-in on, the picker's import redraws into the first board.
export function noRepos({ api, toast, go, session }) {
  return h(
    "main",
    { class: "page repo-empty", "aria-labelledby": "repo-empty-title" },
    h("span", { class: "repo-empty-slot", "aria-hidden": "true" }),
    h(
      "h1",
      { class: "repo-empty-title", id: "repo-empty-title" },
      t("repos.empty.title"),
    ),
    h(
      "p",
      { class: "repo-empty-text" },
      session?.authEnabled ? t("repos.empty.github") : t("repos.empty.local"),
    ),
    addRepoButton({
      api,
      toast,
      onCreated: (repo) => go(boardHash({ repo: repo.hash }, api.workspace())),
      github: session?.authEnabled === true,
      review: session?.repoReview === true,
    }),
    h(
      "p",
      { class: "repo-empty-note" },
      t("repos.empty.demo.before"),
      h("code", {}, "cardout serve --demo"),
      t("repos.empty.demo.after"),
    ),
  );
}

const NOTIFY_TITLES = labelTable("board.notify", ["off", "on", "denied"]);

// The board's opt-in for background Notifications; permission is asked only
// when it is clicked. None where the browser has no Notification.
export function notifyToggle(win = window) {
  if (notifyState(win) === "unsupported") return null;
  const label = tip("", { "aria-hidden": "true" });
  const button = h(
    "button",
    { type: "button", class: "icon-button notify-toggle" },
    icon("bell"),
    label,
  );
  let state = notifyState(win);
  const show = (next) => {
    state = next;
    button.setAttribute("aria-label", NOTIFY_TITLES[state]);
    label.textContent = NOTIFY_TITLES[state];
    button.setAttribute("aria-pressed", String(state === "on"));
    setIcon(button, "bell", state === "on");
    if (state === "denied") button.setAttribute("aria-disabled", "true");
    else button.removeAttribute("aria-disabled");
  };
  button.addEventListener("click", async () => {
    if (state === "denied") return;
    show(
      notifyState(win) === "on" ? disableNotify(win) : await enableNotify(win),
    );
  });
  show(state);
  return button;
}

// The board's cards `all` once the cards `keys` name were read again as
// `got` (GET /repos/:hash/cards?touched=): each card of got takes its place by
// key, a named card got lacks is gone, and the order is the server's.
export function patchCards(all, keys, got) {
  const fresh = new Set(got.map((c) => c.key));
  const gone = new Set(keys.filter((key) => !fresh.has(key)));
  return [
    ...all.filter((c) => !fresh.has(c.key) && !gone.has(c.key)),
    ...got,
  ].sort(byRank);
}

// Under reduced motion the cards that changed while the tab was hidden are
// marked for as long as the notice shows, instead of gliding.
function highlight(board, keys) {
  const els = keys
    .map((key) => board.querySelector(`.board-card[data-key="${key}"]`))
    .filter(Boolean);
  for (const el of els) el.classList.add("away-changed");
  setTimeout(() => {
    for (const el of els) el.classList.remove("away-changed");
  }, NOTICE_MS);
}

// The board's filtered view of the cards `all` under the filter f → { f,
// all, cards, side }: the cards f shows, by type and the filter menu's
// choices, and of those the ones off the board (Blocked, Closed).
export function filterStep(all, f) {
  const family = familyOf(f, nestedUnder(all));
  const cards = all.filter(
    (c) =>
      (!f.type.length || f.type.includes(c.type)) &&
      matchesFilter(c, f, family),
  );
  const side = cards.filter((c) => SIDE_STATUSES.includes(c.status));
  return { f, all, cards, side };
}

export function render(root, ctx) {
  const { api, session, go, toast } = ctx;
  let { route } = ctx;
  let turn = 0;
  // What the board on screen was drawn from: { repos, f, all }, null before
  // the first draw and with no repository.
  let shown = null;
  // The parts of the board kept from one draw to the next, as reconcile
  // keeps them: the bar, the stage and its notice slot, for the repo and
  // workspace they were built for; null before the first draw.
  let frame = null;
  // The cards live changes named that the board has yet to read again, as
  // joinTouched keeps them: `owed` no draw has asked for, `asked` the draw in
  // flight did, or one that failed. null is the whole board.
  let owed = [];
  let asked = null;
  let detach = [];
  let focus = null;
  let moved = null;
  const expiry = expiryTimer(() => draw());
  // Where the last drop's slot was, so the dropped card glides from there.
  let landing = null;
  // A column=… link picks the narrow board's column and, once, scrolls the
  // wide board to it.
  let front = frontColumn(route.query);
  if (front) column = front;

  const narrow = mediaQuery(NARROW);
  const reduced = mediaQuery(REDUCED_MOTION);
  // The search box lives as long as the view, so a redraw keeps what is
  // typed and its focus; `?q=` starts it.
  let query = route.query.get("q") ?? "";
  let searched = [];
  // Repaints the search hits and the notice; draw() sets it for its board.
  let refresh = () => {};
  // The search is kept in the URL as typed, without a new history entry.
  const keepSearch = () =>
    globalThis.history?.replaceState(
      history.state,
      "",
      withSearch(location.hash, query),
    );
  const search = searchBox(query, (q) => {
    query = q;
    keepSearch();
    refresh();
  });
  // A hidden tab keeps its last draw, so on return the cards glide from
  // where the user left them and a notice says what changed.
  const away = awayTracker(document);

  // Capture runs before the list's own drop handler removes the slot.
  // A release that is not on the slotted list (outside, a refusing column,
  // Escape) leaves no landing, so the card is not glided back from a slot.
  function onDropCapture(e) {
    const slot = root.querySelector(".drop-slot");
    const key = e.dataTransfer?.getData("text/plain");
    const list = slot?.parentElement;
    if (!slot || !key || !list?.contains(e.target)) return;
    const box = slot.getBoundingClientRect();
    landing = { key, left: box.left, top: box.top, at: Date.now() };
  }

  // The phone's column is kept in the URL's column=, as the search is.
  function pickColumn(status) {
    column = status;
    globalThis.history?.replaceState(
      history.state,
      "",
      withParam(location.hash, "column", status),
    );
    for (const el of root.querySelectorAll(".pile"))
      el.classList.toggle(
        "is-current",
        el.classList.contains(`pile-${status}`),
      );
  }

  const unhook = () => {
    for (const fn of detach) fn();
    detach = [];
  };

  // A write's focus and settled mark are set once it lands, so only the
  // redraw it causes uses them, not one for another change while in flight.
  function onRun(key, run) {
    const call = run === "queue" ? api.queueCard : api.unqueueCard;
    const all = shown?.all ?? [];
    const card = all.find((c) => c.key === key) ?? { key };
    const place = placeTarget(all, key);
    call(key).then(
      (moved) => {
        focus = { key, control: "menu" };
        toast(queuedText(run, moved.length), "info", {
          undo: undoQueue({ api, toast }, card, run, place, moved),
        });
      },
      (err) => toast(sentence(err.message), "error"),
    );
  }

  // A redraw that has read its cards waits while a pointer is pressed or a tile
  // menu is open: it would take the pressed control or the menu out of the page.
  let resume = null;
  const inHand = () =>
    press.pressed() ||
    !!root.querySelector(
      '.board-card:not(.flip-ghost) .tile-menu-button[aria-expanded="true"]',
    );
  const letGo = () => {
    if (!resume || inHand()) return;
    resume();
    resume = null;
  };
  const press = trackPress(letGo);
  // Heard before the menu itself hears that it closed.
  const onToggle = () => setTimeout(letGo);

  const held = heldRedraw(() => paint(true));
  const hidden = deferHidden(held.onChange, document);
  // A live change that names its cards asks only for them; any other change,
  // an own write included, asks for the whole board.
  function onChange(info) {
    owed = joinTouched(owed, info?.touched ?? null);
    hidden.onChange();
  }
  function onCarry(card, action, to, target, refused = () => {}) {
    if (action === "queue" || action === "unqueue") moved = card.key;
    const place = placeTarget(shown?.all ?? [], card.key);
    held.hold(
      carry({ api, toast, go, place }, card, action, to, target).then((ok) => {
        if (ok !== false) return;
        if (moved === card.key) moved = null;
        refused();
      }),
    );
  }

  function onMove(key, target, button) {
    const place = placeTarget(shown?.all ?? [], key);
    api.moveCard(key, target).then(
      () => {
        focus = { key, control: button?.dataset.move ?? null, announce: true };
        moved = key;
        if (place)
          toast(t("board.moved", { key: shortKey(key) }), "info", {
            undo: undoMove({ api, toast }, key, place),
          });
      },
      (err) => toast(sentence(err.message), "error"),
    );
  }

  // After an Alt+←/→ carry, focus and the narrow board follow the card; a refused one leaves
  // both where they were.
  function onCross(card, cross) {
    const was = { focus, column };
    const follow = { key: card.key, control: null, announce: true };
    if (cross?.action) {
      focus = follow;
      column = cross.to;
    }
    const refused = () => {
      if (focus === follow) focus = was.focus;
      if (column === cross.to) column = was.column;
    };
    keyCross(
      { toast, onCarry: (...args) => onCarry(...args, refused) },
      card,
      cross,
    );
  }

  // Reads the whole board again and redraws it.
  const draw = () => paint(false);

  // Redraws the board. With `patch`, the redraw live changes cause, it reads
  // again only the cards they named, when they named them and a board is
  // shown, and puts them into it; a failed read of those, like any other
  // redraw, reads everything. A newer redraw supersedes this one (turn), and
  // then asks for what this one asked. It filters with the route of the time
  // it lands, so a filter update() made while it read is kept.
  async function paint(patch) {
    const mine = ++turn;
    expiry.stop();
    const live = () => mine === turn;
    const want = patch ? joinTouched(owed, asked) : null;
    owed = [];
    asked = want;
    const loaded = await loadOrShow(
      root,
      { toast, live, label: t("board.loading") },
      async () => {
        let repos, all;
        if (want?.length && shown) {
          ({ repos } = shown);
          all = await api.listCards({ repo: shown.f.repo, touched: want }).then(
            (got) => patchCards(shown.all, want, got),
            () => null,
          );
        }
        if (!all) {
          repos = await api.listRepos();
          if (repos.length === 0) return { repos };
          const { repo } = parseBoardQuery(route.query, repos);
          // Every card, so an epic's menu sees descendants the filter hides.
          all = await api.listCards({ repo });
        }
        return { repos, all };
      },
      draw,
    );
    if (inHand()) await new Promise((done) => (resume = done));
    if (!live()) return;
    // The press became a drag: read again once it ends.
    if (carrying()) return held.onChange();
    if (!loaded) {
      // A board kept on screen keeps its drop zones.
      if (!root.querySelector(".board")) unhook();
      return;
    }
    asked = [];
    const { repos, all } = loaded;
    if (repos.length === 0) {
      shown = null;
      frame = null;
      unhook();
      clear(root);
      root.append(noRepos(ctx));
      return;
    }
    const f = parseBoardQuery(route.query, repos);
    shown = { repos, f, all };
    reconcile(filterStep(all, f));
  }

  // A filter-only change → true when handled in place; false asks app.js to
  // remount.
  function update(next) {
    if (!shown || !keepsRepo(next.query, shown.repos, shown.f.repo))
      return false;
    const f = parseBoardQuery(next.query, shown.repos);
    route = next;
    front = frontColumn(next.query);
    if (front) column = front;
    // The search box follows ?q= (back and forward).
    const q = next.query.get("q") ?? "";
    if (q !== query) {
      query = q;
      search.querySelector(".board-search-input").value = q;
    }
    shown = { ...shown, f };
    reconcile(filterStep(shown.all, f), true);
    return true;
  }

  // Puts the filtered board `next` (see filterStep) on screen in place of
  // the one drawn before. The bar, the stage and its notice slot
  // stay mounted and are brought up to date: chips, filter menu, off-board
  // counts and the notice. The columns are drawn again, for a filter update
  // as for a live one: every card still shown glides from where it was, a
  // card new to the board fades in and one gone from it fades out (play).
  // `refilter` marks a filter change, which is no
  // change of the cards to tell of on return to the tab.
  function reconcile(next, refilter = false) {
    const { f, all, cards, side } = next;
    const current = shown.repos.find((r) => r.hash === f.repo);
    const closed = isClosed(current);
    const workspace = api.workspace();

    // Both read the filter shown when used, so a notice drawn for an older
    // filter still acts on the current one.
    const create = () =>
      openCreate(
        { ...ctx, onCreated: afterCreate(shown.f, go, workspace) },
        { repo: shown.f.repo },
      );
    // Clears both the type filter and the search.
    const clearFilter = () => {
      const input = search.querySelector(".board-search-input");
      query = "";
      input.value = "";
      if (isFiltered(shown.f)) go(boardHash({ repo: shown.f.repo }, workspace));
      else {
        keepSearch();
        refresh();
      }
      input.focus();
    };
    const closeMerged = () =>
      confirmCloseMerged(
        document.getElementById("dialog"),
        { api, toast },
        { repo: f.repo, count: mergedCount(all) },
      );
    const single = narrow.matches;
    const below = nestedUnder(all);
    const byKey = new Map(all.map((c) => [c.key, c]));
    const parentOf = (key) => byKey.get(key);
    const blockedBelow = (key) =>
      below(key).filter((c) => c.status === "blocked");
    const blockedHref = sideHash("blocked", f, workspace);
    const total = all.filter((c) => BOARD_STATUSES.includes(c.status)).length;
    const board = h(
      "main",
      { class: `board${single ? " board-single" : ""}` },
      BOARD_STATUSES.map((s) =>
        pile(
          s,
          cards.filter((c) => c.status === s),
          {
            closed,
            filtered: isFiltered(f),
            onRun,
            onCloseMerged: s === "merged" ? closeMerged : null,
            below,
            single,
            workspace,
            parentOf,
            blockedBelow,
            blockedHref,
          },
        ),
      ),
    );
    const prev = root.querySelector(".board");
    const quiet = held.quietKey();
    const first = prev && glideFrom(measure(prev), landing, quiet);
    landing = null;
    const scroll = prev && {
      left: prev.scrollLeft,
      page: document.scrollingElement.scrollTop,
      tops: [...prev.querySelectorAll(".stack")].map((s) => s.scrollTop),
    };
    // A redraw keeps focus on its tile: the menu button, else the subject.
    focus ??= tileFocus(root);
    unhook();
    const picker = single ? columnPicker(cards, pickColumn) : null;
    const auth = authNotice(current, {
      next: boardHash(f, workspace),
      setupHref: settingsHash(f.repo, null, workspace),
      signIn: session?.authEnabled === true,
      onLink: () => linkSignIn({ api, toast, repo: current }),
    });
    const choices = filterChoices(all);
    const kept =
      frame &&
      frame.repo === f.repo &&
      frame.workspace === workspace &&
      !frame.auth === !auth &&
      !frame.picker === !picker &&
      root.contains(frame.stage);
    if (kept) {
      syncBoardBar(frame.bar, { filter: f, side, choices });
      frame.auth?.replaceWith(auth);
      frame.picker?.replaceWith(picker);
      frame.board.replaceWith(board);
    } else {
      clear(root);
      // Stays in the stage, so screen readers hear the notice it is given.
      const slot = h("div", {
        class: "board-notice-slot",
        "aria-live": "polite",
      });
      frame = {
        repo: f.repo,
        workspace,
        slot,
        showing: null,
        bar: boardBar({ filter: f, side, go, search, workspace, choices }),
        stage: h(
          "div",
          { class: "board-stage" },
          slot,
          ...(picker ? [picker] : []),
          board,
        ),
      };
      root.append(frame.bar, ...[auth].filter(Boolean), frame.stage);
    }
    Object.assign(frame, { auth, picker, board });
    const { slot } = frame;
    refresh = () => {
      const hits = applySearch(root, searched, query);
      const filtered = isFiltered(shown.f) || query.trim() !== "";
      const kind = noticeKind({ total, shown: hits, filtered });
      // Each keystroke of a missing search, and each redraw that leaves the
      // same notice, keeps the notice it shows: no replayed entrance, no
      // repeated announcement.
      const showing = kind && `${kind} ${total} ${closed}`;
      if (showing !== frame.showing) {
        frame.showing = showing;
        slot.replaceChildren(
          ...(kind
            ? [
                boardNotice(kind, {
                  total,
                  onCreate: closed ? null : create,
                  onClear: clearFilter,
                }),
              ]
            : []),
        );
      }
      veil(board, kind !== null);
      if (picker) veil(picker, kind !== null);
    };
    searched = cards;
    refresh();
    const stacks = board.querySelectorAll(".stack");
    detach.push(...enableDrops(root, { all, below, onMove, onCarry, onCross }));
    // Every card: a hidden descendant's lapse changes an epic's queue actions.
    expiry.set(all);
    // A store change (say, a comment from the card modal) keeps the scroll.
    if (scroll) {
      board.scrollLeft = scroll.left;
      document.scrollingElement.scrollTop = scroll.page;
      stacks.forEach((s, i) => (s.scrollTop = scroll.tops[i] ?? 0));
    }

    if (front) {
      if (!single)
        board
          .querySelector(`.pile-${front}`)
          ?.scrollIntoView?.({ block: "nearest", inline: "start" });
      front = null;
    }
    if (moved) {
      board.querySelector(`[data-key="${moved}"]`)?.classList.add("settled");
      moved = null;
    }
    if (focus) {
      restoreFocus(board, focus);
      focus = null;
    }
    // Cards that moved glide from their old place, and cards that came or
    // went fade (after scroll is restored, so both measures share one
    // viewport).
    play(board, first, { reduced: reduced.matches, gone: prev });
    const back = away.seen(f.repo, cards);
    if (back && !refilter) {
      if (reduced.matches) highlight(board, [...back.moved, ...back.added]);
      notice(awayText(back));
    }
    // A menu open on the board replaced is gone, and tells no one it closed.
    letGo();
  }

  draw();
  root.addEventListener("drop", onDropCapture, true);
  root.addEventListener("toggle", onToggle, true);
  const unsubscribe = api.subscribe(onChange);
  narrow.addEventListener("change", draw);
  const stop = () => {
    turn++;
    unsubscribe();
    narrow.removeEventListener("change", draw);
    root.removeEventListener("drop", onDropCapture, true);
    root.removeEventListener("toggle", onToggle, true);
    press.stop();
    held.stop();
    hidden.stop();
    away.stop();
    unhook();
    expiry.stop();
  };
  stop.update = update;
  return stop;
}
