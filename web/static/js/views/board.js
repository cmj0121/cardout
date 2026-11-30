import { clear, h, icon, illustration, loadingIn } from "../dom.js";
import { afterCarry, carrying, enableDropZone, enableReorder } from "../dnd.js";
import { agentLogo } from "../agents.js";
import {
  awayText,
  awayTracker,
  deferHidden,
  disableNotify,
  enableNotify,
  notifyState,
} from "../away.js";
import { REDUCED_MOTION, landingSeed, measure, play } from "../flip.js";
import { BOARD_STATUSES, SIDE_STATUSES, TYPES } from "../model.js";
import {
  activePick,
  canClose,
  canQueue,
  canUnqueue,
  mergedCount,
  nests,
  unblockTargets,
} from "../rules.js";
import { addRepoButton } from "./add-repo.js";
import { openCreate, sentence } from "./create.js";
import { NOTICE_MS, notice } from "../toast.js";
import { mergeCheckBadge } from "./merge-check.js";
import { authNotice, needsAttention, readState } from "./repo-form.js";

export const LABELS = {
  initial: "Initial",
  queued: "Queued",
  planning: "Planning",
  processing: "Processing",
  verifying: "Verifying",
  merged: "Merged",
  closed: "Closed",
  blocked: "Blocked",
  epic: "Epic",
  story: "Story",
  task: "Task",
  bug: "Bug",
};

export function pickRepo(query, repos) {
  const want = query.get("repo");
  return (repos.find((r) => r.hash === want) ?? repos[0]).hash;
}

// Comma list from the query, kept to `allowed` and in its order; [] means all.
function listParam(query, name, allowed) {
  const want = (query.get(name) ?? "").split(",");
  const out = allowed.filter((v) => want.includes(v));
  return out.length === allowed.length ? [] : out;
}

// Every board column always shows; an old `status` param is ignored.
export function parseBoardQuery(query, repos) {
  return {
    repo: pickRepo(query, repos),
    type: listParam(query, "type", TYPES),
  };
}

export const settingsHash = (repo) =>
  `#/repo/settings${repo ? `?repo=${encodeURIComponent(repo)}` : ""}`;

function query({ repo, type = [] }) {
  const q = new URLSearchParams({ repo });
  if (type.length) q.set("type", type.join(","));
  return q.toString().replaceAll("%2C", ",");
}

export const boardHash = (f) => `#/board?${query(f)}`;

export const sideHash = (status, f) => `#/status/${status}?${query(f)}`;

// Blocked/Closed counts of the cards the current filter shows.
export function sideCounts(cards) {
  return Object.fromEntries(
    SIDE_STATUSES.map((s) => [s, cards.filter((c) => c.status === s).length]),
  );
}

const EMPTY = {
  initial: ["chevron", "Queue a card to hand it to agents"],
  queued: ["tray", "Agents take the top card"],
  planning: ["plan", "Nothing being planned"],
  processing: ["working", "No work in progress"],
  verifying: ["check", "Nothing waiting for checks"],
  merged: ["merge", "Landed work shows here"],
};

// What an empty column says: its own line, or a filter miss.
export function emptyCopy(status, filtered) {
  if (filtered) return { art: "no-match", text: "No cards match this filter" };
  const [mark, text] = EMPTY[status];
  return { icon: mark, text };
}

export const menuLabel = (card) => `Card actions for ${card.key}`;

// Merged's card list starts folded on the wide board; the choice lasts for this page session.
let mergedOpen = false;

export const foldable = (status, single) => status === "merged" && !single;

export function foldHint(count) {
  if (count === 0) return "No cards";
  return `${count} ${count === 1 ? "card" : "cards"} hidden`;
}

// Narrow screens show one column; the pick lasts for this page session.
export const NARROW = "(max-width: 40rem)";
// A phone-width toolbar: the action icons must stay on one line.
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
  const time = at.toLocaleTimeString("en", {
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });
  const sameDay = at.toDateString() === now.toDateString();
  const day = sameDay
    ? ""
    : `${at.toLocaleDateString("en", { month: "short", day: "numeric" })}, `;
  return `picked at ${day}${time} by ${pick.agent}`;
}

export function typeMark(type) {
  return h("span", { class: `type type-${type}` }, LABELS[type]);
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
  const done = run === "queue" ? "queued" : "unqueued";
  return count === 1 ? `Card ${done}` : `${count} cards ${done}`;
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
// Queue and Unqueue (`run`) act at once. `below` is every card nested under it.
export function cardMenu(card, { movable = false, first, last, below } = {}) {
  const href = (action) =>
    `#/card/${card.key}${action ? `?action=${action}` : ""}`;
  return [
    { label: "Open", href: href() },
    { label: "Comment", href: href("comment") },
    canQueue(card, below) && { label: "Queue", run: "queue" },
    canUnqueue(card, below) && { label: "Unqueue", run: "unqueue" },
    canClose(card) && { label: "Close", href: href("close") },
    card.status === "blocked" && { label: "Unblock…", href: href("unblock") },
    movable && { label: "Move up", move: "up", disabled: first },
    movable && { label: "Move down", move: "down", disabled: last },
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
    return !card.derived && unblockTargets(card).includes(to)
      ? "unblock"
      : null;
  if (to === "queued") return canQueue(card, below) ? "queue" : null;
  return canUnqueue(card, below) ? "unqueue" : null;
}

// The card modal on one action's form; `to` preselects the unblock target.
export function actionHash(key, action, to) {
  const q = new URLSearchParams({ action });
  if (to) q.set("to", to);
  return `#/card/${key}?${q}`;
}

// Carries out a drop of `card` that dropAction allowed. Close and unblock
// open their form, which asks for the reason; queue and unqueue act at once,
// then place a task or bug at the drop `target` (rank is global) when there is
// one. An epic or story only moves its descendants, so it keeps its place.
export async function carry(
  { api, actor, toast, go },
  card,
  action,
  to,
  target,
) {
  const { key } = card;
  if (action === "close" || action === "unblock")
    return go(actionHash(key, action, action === "unblock" ? to : null));
  const call = action === "queue" ? api.queueCard : api.unqueueCard;
  let done;
  try {
    done = queuedText(action, (await call(key, actor)).length);
  } catch (err) {
    return toast(sentence(err.message), "error");
  }
  if (!target || nests(card)) return toast(done);
  try {
    await api.moveCard(key, target, actor);
    toast(done);
  } catch (err) {
    toast(`${done}, but not placed there. ${sentence(err.message)}`, "error");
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
// a drag that ended without a drop contributes no landing and is left
// out, so that card stays put while the rest of the update still moves.
export function glideFrom(before, landing, quietKey, now = Date.now()) {
  const seed = landing && landing.key !== quietKey ? landing : null;
  const seeded = landingSeed(before, seed, now);
  if (!seeded || !quietKey || !seeded.has(quietKey)) return seeded;
  const out = new Map(seeded);
  out.delete(quietKey);
  return out;
}

// Makes the lists (.stack[data-status]) and side links under `root` drop
// zones for the cards in `all`; lists still reorder by onMove. `below` is
// every card nested under a key. → the detach functions.
export function enableDrops(root, { all, below, onMove, onCarry }) {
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
        zone: list.closest(".pile"),
        ...zone(list),
      }),
    ),
    ...[...root.querySelectorAll(".side-link[data-status]")].map((el) =>
      enableDropZone(el, zone(el)),
    ),
  ];
}

function placeMenu(button, menu) {
  const box = button.getBoundingClientRect();
  const height = menu.offsetHeight;
  const below = box.bottom + 4 + height <= window.innerHeight;
  const top = below ? box.bottom + 4 : Math.max(8, box.top - 4 - height);
  const left = Math.max(8, box.right - menu.offsetWidth);
  menu.style.setProperty("top", `${top}px`);
  menu.style.setProperty("left", `${left}px`);
}

function actionsMenu(card, opts) {
  const id = `menu-${card.key}`;
  const items = cardMenu(card, opts).map((m) =>
    m.href
      ? h("a", { role: "menuitem", href: m.href, draggable: "false" }, m.label)
      : h(
          "button",
          {
            type: "button",
            role: "menuitem",
            dataset: m.move && { move: m.move },
            disabled: m.disabled,
            onClick: m.run && (() => opts.onRun(card.key, m.run)),
          },
          m.label,
        ),
  );
  const button = h(
    "button",
    {
      type: "button",
      class: "tile-menu-button",
      "aria-label": menuLabel(card),
      "aria-haspopup": "menu",
      "aria-expanded": "false",
      "aria-controls": id,
      title: "Card actions",
    },
    icon("more"),
  );
  const menu = h(
    "div",
    {
      class: "tile-menu",
      id,
      role: "menu",
      "aria-label": `Actions for ${card.key}`,
      popover: "auto",
      onKeydown: (e) => {
        const live = items.filter((el) => !el.disabled);
        const at = live.indexOf(document.activeElement);
        const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
        if (step) {
          e.preventDefault();
          live[(at + step + live.length) % live.length]?.focus();
        } else if (e.key === "Home" || e.key === "End") {
          e.preventDefault();
          live[e.key === "Home" ? 0 : live.length - 1]?.focus();
        } else if (e.key === "Tab") menu.hidePopover();
      },
      onClick: (e) => {
        if (e.target instanceof Element && e.target.closest("[role=menuitem]"))
          menu.hidePopover();
      },
      onToggle: (e) => {
        const open = e.newState === "open";
        button.setAttribute("aria-expanded", String(open));
        if (open) {
          placeMenu(button, menu);
          document.addEventListener("scroll", onScroll, true);
          items[0].focus();
        } else {
          document.removeEventListener("scroll", onScroll, true);
          if (menu.contains(document.activeElement)) button.focus();
        }
      },
    },
    items,
  );
  // The menu is placed once, so any scroll under it (board, column) closes it.
  function onScroll(e) {
    if (!menu.isConnected)
      document.removeEventListener("scroll", onScroll, true);
    else if (!menu.contains(e.target)) menu.hidePopover();
  }
  button.addEventListener("click", () => menu.togglePopover());
  return [button, menu];
}

function pickBadge(card, pick) {
  const id = `pick-tip-${card.key}`;
  return h(
    "span",
    {
      class: "pick-badge",
      tabindex: "0",
      role: "img",
      "aria-label": `Picked by ${pick.agent}`,
      "aria-describedby": id,
    },
    icon("picked"),
    agentLogo(pick.agent),
    h(
      "span",
      { class: "pick-tip", role: "tooltip", id },
      h("time", { datetime: pick.at }, pickTip(pick)),
    ),
  );
}

// The card's agent and model, when set: who may pick it and what it runs on.
export function assignMark(card) {
  if (!card.agent && !card.model) return null;
  const tip = [
    card.agent && `For ${card.agent} agents`,
    card.model && `model ${card.model}`,
  ]
    .filter(Boolean)
    .join(", ");
  return h(
    "span",
    { class: "assign-mark", title: tip, "aria-label": tip },
    card.agent && h("code", { class: "assign-agent" }, card.agent),
    card.model && h("code", { class: "assign-model" }, card.model),
  );
}

export function cardFace(card, opts = {}) {
  const { movable = false } = opts;
  const pick = activePick(card);
  return h(
    "li",
    {
      class: `board-card status-${card.status}${pick ? " picked" : ""}`,
      dataset: { key: card.key },
      draggable: movable ? "true" : null,
    },
    h(
      "span",
      { class: "tile-head" },
      typeMark(card.type),
      pick && pickBadge(card, pick),
    ),
    h(
      "a",
      {
        class: "card-subject",
        href: `#/card/${card.key}`,
        draggable: "false",
        "aria-keyshortcuts": movable ? "Alt+ArrowUp Alt+ArrowDown" : null,
      },
      card.subject,
    ),
    assignMark(card),
    h(
      "span",
      { class: "tile-foot" },
      h("span", { class: "tile-key" }, card.key),
      actionsMenu(card, opts),
    ),
  );
}

export function repoPicker(repos, current, onPick) {
  return h(
    "label",
    { class: "repo-picker" },
    h("span", { class: "visually-hidden" }, "Repository"),
    h(
      "select",
      { onChange: (e) => onPick(e.target.value) },
      repos.map((r) =>
        h("option", { value: r.hash, selected: r.hash === current }, r.name),
      ),
    ),
  );
}

export function sideLinks(counts, f, current = null) {
  return h(
    "nav",
    { class: "side-links", "aria-label": "Cards off the board" },
    SIDE_STATUSES.map((s) =>
      h(
        "a",
        {
          class: `side-link side-${s}${s === "blocked" && counts[s] > 0 ? " side-hot" : ""}`,
          href: sideHash(s, f),
          dataset: { status: s },
          "aria-current": s === current ? "page" : null,
        },
        LABELS[s],
        h("span", { class: "count" }, counts[s]),
      ),
    ),
  );
}

// On a phone, more than three action icons crowd the row. The earlier ones
// move into More actions; the last two stay out, so New card and the
// warning beside it (or Repo setup, when there is no warning) remain.
const PHONE_KEEP = 2;

// A labelled icon control. The tip repeats the accessible name (or says
// more, with `tip`) for sighted hover and focus; it is hidden from assistive
// tech so the name is read once.
export function iconAction(
  tag,
  { name, label, tip = label, className = "", type, ...rest },
) {
  return h(
    tag,
    {
      ...rest,
      ...(tag === "button" ? { type: type ?? "button" } : {}),
      class: className ? `icon-button ${className}` : "icon-button",
      "aria-label": label,
    },
    icon(name),
    h(
      "span",
      { class: "icon-tip", role: "tooltip", "aria-hidden": "true" },
      tip,
    ),
  );
}

export function moreActions(actions) {
  return h(
    "details",
    { class: "toolbar-more" },
    h(
      "summary",
      { class: "icon-button", "aria-label": "More actions" },
      icon("more"),
      h(
        "span",
        { class: "icon-tip", role: "tooltip", "aria-hidden": "true" },
        "More actions",
      ),
    ),
    h("div", { class: "toolbar-more-items" }, actions),
  );
}

// lead: repo picker and filters. actions: general operations, left to right,
// nulls skipped. phone folds the earlier actions into More actions.
export function toolbar(lead, actions, { phone = false } = {}) {
  const items = actions.filter(Boolean);
  const collapse = phone && items.length > PHONE_KEEP + 1;
  const head = collapse ? items.slice(0, -PHONE_KEEP) : [];
  const tail = collapse ? items.slice(-PHONE_KEEP) : items;
  return h(
    "div",
    { class: "toolbar" },
    h("div", { class: "toolbar-lead" }, lead),
    h(
      "div",
      { class: "toolbar-actions", role: "toolbar", "aria-label": "Actions" },
      head.length ? moreActions(head) : null,
      tail,
    ),
  );
}

// The board's warning that this repo's rules and merge checks are stuck.
// It links to the setup page, where the read error can be fixed.
export function attentionAction(repo, href) {
  const s = readState(repo);
  const label =
    s.tone === "alarm"
      ? s.detail
        ? `Repository unreadable. ${s.detail}`
        : "Repository unreadable"
      : "Repository has no URL";
  return iconAction("a", {
    name: "alert",
    label,
    className: "icon-button-alarm",
    href,
  });
}

// Board toolbar: what to look at on the left, general actions on the right.
export function boardToolbar({
  repos,
  filter,
  side,
  go,
  checker,
  attention = null,
  notify = null,
  onCreate,
  phone = false,
}) {
  return toolbar(
    [
      repoPicker(repos, filter.repo, (repo) =>
        go(boardHash({ ...filter, repo })),
      ),
      chips(
        "Types",
        TYPES,
        filter.type,
        (v) =>
          go(
            boardHash({
              ...filter,
              type: toggleFilter(filter.type, v, TYPES),
            }),
          ),
        typeMark,
      ),
      sideLinks(sideCounts(side), filter),
    ],
    [
      checker,
      notify,
      iconAction("a", {
        name: "gear",
        label: "Repo setup",
        href: settingsHash(filter.repo),
      }),
      attention,
      iconAction("button", {
        name: "add",
        label: "New card",
        onClick: onCreate,
      }),
    ],
    { phone },
  );
}

export function chips(label, all, selected, onToggle, mark) {
  const shown = selected.length ? selected : all;
  return h(
    "div",
    { class: "chips", role: "group", "aria-label": label },
    all.map((v) =>
      h(
        "button",
        {
          type: "button",
          class: "chip",
          "aria-pressed": String(shown.includes(v)),
          onClick: () => onToggle(v),
        },
        mark ? mark(v) : LABELS[v],
      ),
    ),
  );
}

function emptyState(status, onClear) {
  const copy = emptyCopy(status, Boolean(onClear));
  return h(
    "div",
    { class: `empty-state${onClear ? " empty-filtered" : ""}` },
    copy.art ? illustration(copy.art) : icon(copy.icon),
    h("p", { class: "empty" }, copy.text),
    onClear &&
      h(
        "button",
        { type: "button", class: "button clear-filter", onClick: onClear },
        "Clear filter",
      ),
  );
}

export const CLOSE_MERGED_LABEL = "Close all merged cards";

const cardCount = (n) => `${n} ${n === 1 ? "card" : "cards"}`;

// The confirm dialog's question and its confirm button, for `count` cards.
export function closeMergedCopy(count) {
  return {
    title: `Close ${count === 1 ? "the merged card" : `all ${count} merged cards`}?`,
    text: `This closes ${count === 1 ? "the merged card" : `the ${count} merged cards`} in this repository. Each keeps its merge record in its activity log.`,
    confirm: `Close ${cardCount(count)}`,
    done: count === 1 ? "Card closed" : `${count} cards closed`,
  };
}

// The Merged header's icon button; none when the column shows no card.
export function closeMergedButton(shown, onOpen) {
  if (shown === 0) return null;
  return h(
    "button",
    {
      type: "button",
      class: "icon-button pile-action close-merged",
      "aria-label": CLOSE_MERGED_LABEL,
      title: CLOSE_MERGED_LABEL,
      onClick: onOpen,
    },
    icon("archive"),
  );
}

// Fills `dialog` with the confirm for closing every merged card of `repo`
// (`count` of them) and opens it. Cancel and Escape close it untouched;
// Confirm closes the cards, and the board empties the column on the change.
export function confirmCloseMerged(dialog, { api, toast }, { repo, count }) {
  const copy = closeMergedCopy(count);
  const error = h("p", { class: "form-error", role: "alert" });
  const close = () => dialog.close();
  const confirm = h(
    "button",
    {
      type: "submit",
      class: "button button-primary",
    },
    copy.confirm,
  );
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
    h(
      "div",
      { class: "dialog-actions" },
      h(
        "button",
        { type: "button", class: "button", onClick: close },
        "Cancel",
      ),
      confirm,
    ),
  );
  clear(dialog);
  dialog.setAttribute("aria-labelledby", "close-merged-title");
  dialog.addEventListener(
    "close",
    () => dialog.removeAttribute("aria-labelledby"),
    { once: true },
  );
  dialog.append(form);
  dialog.showModal();
  confirm.focus();
  return form;
}

function columnPicker(cards, onPick) {
  return h(
    "fieldset",
    { class: "column-picker" },
    h("legend", { class: "visually-hidden" }, "Column"),
    columnCounts(cards).map(({ status, count }) =>
      h(
        "label",
        { class: `column-option column-${status}` },
        h("input", {
          type: "radio",
          name: "column",
          value: status,
          checked: status === column,
          onChange: () => onPick(status),
        }),
        h("span", { class: "column-name" }, LABELS[status]),
        h("span", { class: "count" }, count),
      ),
    ),
  );
}

function pile(
  status,
  cards,
  { onAdd, onClear, onRun, onCloseMerged, below, single },
) {
  const id = `pile-${status}`;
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
        onRun,
      }),
    ),
  );
  const body = [
    stack,
    cards.length === 0 && emptyState(status, onClear),
    onAdd &&
      h(
        "button",
        { type: "button", class: "add-card", onClick: onAdd },
        h("span", { class: "add-plus", "aria-hidden": "true" }, "+"),
        "Add card",
      ),
  ].filter(Boolean);
  const hint =
    collapsible && h("p", { class: "fold-hint" }, foldHint(cards.length));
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
              onClick: () => setOpen(!mergedOpen),
            },
            icon("chevron"),
            h("span", { class: "pile-name" }, LABELS[status]),
            count,
          )
        : [h("span", { id }, LABELS[status]), count],
      onCloseMerged && closeMergedButton(cards.length, onCloseMerged),
    ),
    hint,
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

// After a move, focus returns to the tile's menu button (menu moves) or link (Alt+arrows).
function restoreFocus(root, focus) {
  const item = root.querySelector(`[data-key="${focus.key}"]`);
  item
    ?.querySelector(focus.control ? ".tile-menu-button" : ".card-subject")
    .focus();
}

// What a view shows when its load fails: the reason and a retry.
export function loadError(err, onRetry) {
  return h(
    "main",
    { class: "page load-error", role: "alert" },
    h("h1", { class: "page-title" }, "Cannot load this page"),
    h("p", { class: "load-error-text" }, sentence(err.message)),
    h(
      "button",
      { type: "button", class: "button", onClick: onRetry },
      "Try again",
    ),
  );
}

// Runs load(); on failure toasts the reason and paints loadError into root.
// An empty root (a first load, not a redraw) shows the loader while it waits.
// → the loaded value, or null when it failed.
export async function loadOrShow(
  root,
  { toast, live, label = "Loading…" },
  load,
  onRetry,
) {
  const stop = loadingIn(root, label);
  try {
    return await load();
  } catch (err) {
    if (live()) {
      toast(sentence(err.message), "error");
      clear(root);
      root.append(loadError(err, onRetry));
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
      "No repositories yet",
    ),
    h(
      "p",
      { class: "repo-empty-text" },
      session?.authEnabled
        ? "Pick yours from GitHub, or register a repository by its git URL, to open its board. Agents file cards into it over MCP."
        : "Register a repository by its git URL to open its board. Agents file cards into it over MCP.",
    ),
    addRepoButton({
      api,
      toast,
      onCreated: (repo) => go(boardHash({ repo: repo.hash })),
      github: session?.authEnabled === true,
    }),
    h(
      "p",
      { class: "repo-empty-note" },
      "For sample repositories, start the server with ",
      h("code", {}, "cardout serve --demo"),
      ".",
    ),
  );
}

const NOTIFY_TITLES = {
  off: "Notify me of changes while this tab is hidden",
  on: "Stop notifying me of changes while this tab is hidden",
  denied: "Notifications are blocked for this site in the browser",
};

// The board's opt-in for background Notifications; permission is asked only
// when it is clicked. None where the browser has no Notification.
export function notifyToggle(win = window) {
  if (notifyState(win) === "unsupported") return null;
  const tip = h("span", {
    class: "icon-tip",
    role: "tooltip",
    "aria-hidden": "true",
  });
  const button = h(
    "button",
    { type: "button", class: "icon-button notify-toggle" },
    icon("bell"),
    tip,
  );
  let state = notifyState(win);
  const show = (next) => {
    state = next;
    const label = NOTIFY_TITLES[state];
    button.setAttribute("aria-label", label);
    tip.textContent = label;
    button.setAttribute("aria-pressed", String(state === "on"));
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

export function render(root, ctx) {
  const { api, session, route, go, toast } = ctx;
  const actor = { kind: "human", name: session.user.login };
  let turn = 0;
  let detach = [];
  let focus = null;
  let moved = null;
  const expiry = expiryTimer(() => draw());
  // The merge-checker icon's countdown; each draw replaces it.
  let checker = null;
  // Where the last drop's slot was, so the dropped card glides from there.
  let landing = null;

  const narrow = mediaQuery(NARROW);
  const phone = mediaQuery(PHONE);
  const reduced = window.matchMedia(REDUCED_MOTION);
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

  function pickColumn(status) {
    column = status;
    for (const el of root.querySelectorAll(".pile"))
      el.classList.toggle(
        "is-current",
        el.classList.contains(`pile-${status}`),
      );
  }

  const unhook = () => {
    for (const fn of detach) fn();
    detach = [];
    checker?.stop();
    checker = null;
  };

  function onRun(key, run) {
    focus = { key, control: "menu" };
    const call = run === "queue" ? api.queueCard : api.unqueueCard;
    call(key, actor).then(
      (moved) => toast(queuedText(run, moved.length)),
      (err) => {
        focus = null;
        toast(sentence(err.message), "error");
      },
    );
  }

  const held = heldRedraw(() => draw());
  const hidden = deferHidden(held.onChange, document);
  function onCarry(card, action, to, target) {
    if (action === "queue" || action === "unqueue") moved = card.key;
    held.hold(carry({ api, actor, toast, go }, card, action, to, target));
  }

  function onMove(key, target, button) {
    focus = { key, control: button?.dataset.move ?? null };
    moved = key;
    api.moveCard(key, target, actor).then(null, (err) => {
      focus = null;
      moved = null;
      toast(sentence(err.message), "error");
    });
  }

  async function draw() {
    const t = ++turn;
    expiry.stop();
    const live = () => t === turn;
    const loaded = await loadOrShow(
      root,
      { toast, live, label: "Loading the board…" },
      async () => {
        const repos = await api.listRepos();
        if (repos.length === 0) return { repos };
        const f = parseBoardQuery(route.query, repos);
        // Every card, so an epic's menu sees descendants the filter hides.
        const all = await api.listCards({ repo: f.repo });
        const cards = f.type.length
          ? all.filter((c) => f.type.includes(c.type))
          : all;
        const side = cards.filter((c) => SIDE_STATUSES.includes(c.status));
        return { repos, f, all, cards, side };
      },
      draw,
    );
    if (!live()) return;
    if (!loaded) return unhook();
    const { repos, f, all, cards, side } = loaded;
    if (repos.length === 0) {
      unhook();
      clear(root);
      root.append(noRepos(ctx));
      return;
    }
    const current = repos.find((r) => r.hash === f.repo);

    const create = () =>
      openCreate(
        {
          ...ctx,
          onCreated: (card) => {
            const hideType = f.type.length > 0 && !f.type.includes(card.type);
            if (card.repo !== f.repo || hideType)
              go(boardHash({ repo: card.repo, type: hideType ? [] : f.type }));
          },
        },
        { repo: f.repo },
      );
    const clearFilter = () => go(boardHash({ repo: f.repo }));
    const closeMerged = () =>
      confirmCloseMerged(
        document.getElementById("dialog"),
        { api, toast },
        { repo: f.repo, count: mergedCount(all) },
      );
    const single = narrow.matches;
    const below = nestedUnder(all);
    const board = h(
      "main",
      { class: `board${single ? " board-single" : ""}` },
      BOARD_STATUSES.map((s) =>
        pile(
          s,
          cards.filter((c) => c.status === s),
          {
            onAdd: s === "initial" ? create : null,
            onClear: f.type.length ? clearFilter : null,
            onRun,
            onCloseMerged: s === "merged" ? closeMerged : null,
            below,
            single,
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
    unhook();
    clear(root);
    checker = mergeCheckBadge(current);
    root.append(
      boardToolbar({
        repos,
        filter: f,
        side,
        go,
        checker: checker.el,
        attention: needsAttention(current)
          ? attentionAction(current, settingsHash(f.repo))
          : null,
        notify: notifyToggle(),
        onCreate: create,
        phone: phone.matches,
      }),
      ...[
        authNotice(current, {
          next: boardHash(f),
          setupHref: settingsHash(f.repo),
          signIn: session?.authEnabled === true,
        }),
      ].filter(Boolean),
      ...(single ? [columnPicker(cards, pickColumn)] : []),
      board,
    );
    const stacks = board.querySelectorAll(".stack");
    detach.push(...enableDrops(root, { all, below, onMove, onCarry }));
    // Every card: a hidden descendant's lapse changes an epic's queue actions.
    expiry.set(all);
    // A store change (say, a comment from the card modal) keeps the scroll.
    if (scroll) {
      board.scrollLeft = scroll.left;
      document.scrollingElement.scrollTop = scroll.page;
      stacks.forEach((s, i) => (s.scrollTop = scroll.tops[i] ?? 0));
    }

    if (moved) {
      board.querySelector(`[data-key="${moved}"]`)?.classList.add("settled");
      moved = null;
    }
    if (focus) {
      restoreFocus(board, focus);
      focus = null;
    }
    // Cards that moved glide from their old place (after scroll is restored,
    // so both measures share one viewport).
    play(board, first, { reduced: reduced.matches });
    const back = away.seen(f.repo, cards);
    if (back) {
      if (reduced.matches) highlight(board, [...back.moved, ...back.added]);
      notice(awayText(back));
    }
  }

  draw();
  root.addEventListener("drop", onDropCapture, true);
  const unsubscribe = api.subscribe(hidden.onChange);
  narrow.addEventListener("change", draw);
  phone.addEventListener("change", draw);
  return () => {
    turn++;
    unsubscribe();
    narrow.removeEventListener("change", draw);
    phone.removeEventListener("change", draw);
    root.removeEventListener("drop", onDropCapture, true);
    held.stop();
    hidden.stop();
    away.stop();
    unhook();
    expiry.stop();
  };
}
