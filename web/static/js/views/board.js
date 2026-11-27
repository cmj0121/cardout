import { csvFilename, downloadCSV, toCSV } from "../csv.js";
import { clear, h, icon } from "../dom.js";
import { enableReorder } from "../dnd.js";
import { BOARD_STATUSES, SIDE_STATUSES, TYPES } from "../store.js";
import { canClose } from "../rules.js";
import { openCreate, sentence } from "./create.js";

export const LABELS = {
  initial: "Initial",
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

export function boardHash({ repo, type = [] }) {
  const q = new URLSearchParams({ repo });
  if (type.length) q.set("type", type.join(","));
  return `#/board?${q.toString().replaceAll("%2C", ",")}`;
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

// Tile menu entries; actions open the card detail focused on that form.
export function cardMenu(card, { movable = false, first, last } = {}) {
  const href = (action) =>
    `#/card/${card.key}${action ? `?action=${action}` : ""}`;
  return [
    { label: "Open", href: href() },
    { label: "Comment", href: href("comment") },
    canClose(card) && { label: "Close", href: href("close") },
    card.status === "blocked" && { label: "Move to…", href: href("unblock") },
    movable && { label: "Move up", move: "up", disabled: first },
    movable && { label: "Move down", move: "down", disabled: last },
  ].filter(Boolean);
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
            dataset: { move: m.move },
            disabled: m.disabled,
          },
          m.label,
        ),
  );
  const button = h(
    "button",
    {
      type: "button",
      class: "tile-menu-button",
      "aria-label": "Card actions",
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

function pickBadge(card) {
  const id = `pick-tip-${card.key}`;
  return h(
    "span",
    {
      class: "pick-badge",
      tabindex: "0",
      role: "img",
      "aria-label": "Working",
      "aria-describedby": id,
    },
    icon("working"),
    h(
      "span",
      { class: "pick-tip", role: "tooltip", id },
      h("time", { datetime: card.pick.at }, pickTip(card.pick)),
    ),
  );
}

export function cardFace(card, { movable = false, first, last } = {}) {
  return h(
    "li",
    {
      class: `board-card status-${card.status}${card.pick ? " picked" : ""}`,
      dataset: { key: card.key },
      draggable: movable ? "true" : null,
    },
    h(
      "span",
      { class: "tile-head" },
      typeMark(card.type),
      card.pick && pickBadge(card),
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
    h(
      "span",
      { class: "tile-foot" },
      actionsMenu(card, { movable, first, last }),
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

export function sideLinks(counts, repo, current = null) {
  return h(
    "nav",
    { class: "side-links", "aria-label": "Cards off the board" },
    SIDE_STATUSES.map((s) =>
      h(
        "a",
        {
          class: `side-link side-${s}`,
          href: `#/status/${s}?repo=${repo}`,
          "aria-current": s === current ? "page" : null,
        },
        LABELS[s],
        h("span", { class: "count" }, counts[s]),
      ),
    ),
  );
}

function chips(label, all, selected, onToggle, mark) {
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

function pile(status, cards, onAdd) {
  const id = `pile-${status}`;
  return h(
    "section",
    { class: `pile pile-${status}`, "aria-labelledby": id },
    h(
      "h2",
      { class: "pile-title", id },
      LABELS[status],
      h("span", { class: "count" }, cards.length),
    ),
    h(
      "ol",
      { class: "stack", "aria-labelledby": id },
      cards.map((c, i) =>
        cardFace(c, {
          movable: true,
          first: i === 0,
          last: i === cards.length - 1,
        }),
      ),
    ),
    cards.length === 0 && h("p", { class: "empty" }, "No cards here yet"),
    onAdd &&
      h(
        "button",
        { type: "button", class: "add-card", onClick: onAdd },
        h("span", { class: "add-plus", "aria-hidden": "true" }, "+"),
        "Add card",
      ),
  );
}

// After a move, focus returns to the tile's menu button (menu moves) or link (Alt+arrows).
function restoreFocus(root, focus) {
  const item = root.querySelector(`[data-key="${focus.key}"]`);
  item
    ?.querySelector(focus.control ? ".tile-menu-button" : ".card-subject")
    .focus();
}

export function render(root, ctx) {
  const { store, session, route, go, toast } = ctx;
  const actor = { kind: "human", name: session.user.login };
  let turn = 0;
  let detach = [];
  let focus = null;
  let moved = null;

  const unhook = () => {
    for (const fn of detach) fn();
    detach = [];
  };

  function onMove(key, target, button) {
    focus = { key, control: button?.dataset.move ?? null };
    moved = key;
    store.moveCard(key, target, actor).then(
      () => toast("Card moved"),
      (err) => {
        focus = null;
        moved = null;
        toast(err.message, "error");
      },
    );
  }

  async function draw() {
    const t = ++turn;
    const repos = await store.listRepos();
    const f = parseBoardQuery(route.query, repos);
    const [cards, counts] = await Promise.all([
      store.listCards({
        repo: f.repo,
        type: f.type.length ? f.type : undefined,
      }),
      store.counts({ repo: f.repo }),
    ]);
    if (t !== turn) return;

    const visible = cards.filter((c) => BOARD_STATUSES.includes(c.status));
    const repoName = repos.find((r) => r.hash === f.repo).name;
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
    const board = h(
      "main",
      { class: "board" },
      BOARD_STATUSES.map((s) =>
        pile(
          s,
          cards.filter((c) => c.status === s),
          s === "initial" ? create : null,
        ),
      ),
    );
    const prev = root.querySelector(".board");
    const scroll = prev && {
      left: prev.scrollLeft,
      tops: [...prev.querySelectorAll(".stack")].map((s) => s.scrollTop),
    };
    unhook();
    clear(root);
    root.append(
      h(
        "div",
        { class: "toolbar" },
        repoPicker(repos, f.repo, (repo) => go(boardHash({ ...f, repo }))),
        chips(
          "Types",
          TYPES,
          f.type,
          (v) => go(boardHash({ ...f, type: toggleFilter(f.type, v, TYPES) })),
          typeMark,
        ),
        h("span", { class: "spacer" }),
        sideLinks(counts, f.repo),
        h(
          "button",
          {
            type: "button",
            class: "button",
            onClick: () => {
              downloadCSV(csvFilename(repoName), toCSV(visible));
              toast(
                `Exported ${visible.length} card${visible.length === 1 ? "" : "s"}`,
              );
            },
          },
          "Export CSV",
        ),
        h(
          "button",
          { type: "button", class: "button button-primary", onClick: create },
          "New card",
        ),
      ),
      board,
    );
    const stacks = board.querySelectorAll(".stack");
    for (const list of stacks) detach.push(enableReorder(list, { onMove }));
    // A store change (say, a comment from the card modal) keeps the scroll.
    if (scroll) {
      board.scrollLeft = scroll.left;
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
  }

  draw();
  const unsubscribe = store.subscribe(draw);
  return () => {
    turn++;
    unsubscribe();
    unhook();
  };
}
