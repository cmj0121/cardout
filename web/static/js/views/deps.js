// The dependency flow view: a repository's cards as a layered graph, each
// card drawn once, right of every card it depends on, with an arrow per
// dependency. It is read-only: a card opens in the card modal.
import {
  clear,
  h,
  icon,
  iconAction,
  relabel,
  setIcon,
  svgElement,
  tip,
  withTip,
} from "../lib/dom.js";
import { shortKey } from "../lib/cardkey.js";
import {
  GRID,
  arrowPath,
  buildFlow,
  chainOf,
  flowSize,
  tileAt,
} from "../lib/depgraph.js";
import { joinTouched } from "../lib/live.js";
import { t, tn } from "../lib/i18n.js";
import {
  LABELS,
  cardHash,
  depsHash,
  familyOf,
  filterChoices,
  loadOrShow,
  nestedUnder,
  parseBoardQuery,
  patchCards,
  subbar,
  tileFocus,
  tileType,
} from "./board.js";

// What one dependency of a node means to it, in words.
function depText({ key, state, closed, missing }) {
  const name = { key: shortKey(key) };
  if (missing) return t("deps.missing", name);
  if (state === "satisfied") return t("deps.done", name);
  if (closed) return t("board.depClosed", name);
  return t(state === "waiting" ? "board.waitingOn" : "deps.idle", name);
}

// A node's detail, in a tip beside it as a board tile's is: the subject in
// full, the full key and a line per dependency. The lines alone describe the
// node's link.
function nodeTip({ card, deps }, id) {
  return tip(
    [
      h("span", { class: "flow-tip-subject" }, card.subject),
      h("span", { class: "tile-tip-key" }, card.key),
      deps.length > 0 &&
        h(
          "span",
          { class: "flow-tip-deps", id },
          deps.map((dep) => h("span", {}, depText(dep), " ")),
        ),
    ],
    { class: "tile-tip tip-fixed" },
  );
}

// How many cards linked to a node the flow does not draw.
function hiddenMark(count) {
  if (!count) return null;
  const label = tn("deps.hidden", count);
  return withTip(
    h(
      "span",
      { class: "flow-hidden", role: "img", "aria-label": label },
      `+${count}`,
    ),
    label,
    { named: true, fixed: true },
  );
}

// Hands sizes in rem to CSS, as custom properties of `el`.
function setRem(el, sizes) {
  for (const [name, size] of Object.entries(sizes))
    el.style.setProperty(name, `${size}rem`);
}

const TILE = { "--flow-tile-w": GRID.tileW, "--flow-tile-h": GRID.tileH };

// One card of the flow, a node of buildFlow's: its subject, type, short key
// and status, and no menu. Its link is its one tab stop. A node with no column
// (a loose card's) has no place on the map.
export function flowNode(node, { workspace = null } = {}) {
  const { card, outside, hidden, deps } = node;
  const id = `flow-deps-${card.key}`;
  const el = h(
    "li",
    {
      class: `flow-node status-${card.status}${outside ? " flow-outside" : ""}`,
      dataset: { key: card.key, holdTip: "" },
    },
    h(
      "a",
      {
        class: "card-subject",
        href: cardHash(card.key, workspace),
        draggable: "false",
        "aria-describedby": deps.length > 0 ? id : null,
      },
      card.subject,
    ),
    h(
      "span",
      { class: "flow-foot" },
      tileType(card),
      h("span", { class: "tile-key" }, shortKey(card)),
      h(
        "span",
        { class: `status-tag status-${card.status}` },
        LABELS[card.status],
      ),
      outside && h("span", { class: "flow-scope" }, t("deps.outside")),
      hiddenMark(hidden),
    ),
    nodeTip(node, id),
  );
  if (node.col !== undefined) {
    const { x, y } = tileAt(node);
    setRem(el, { "--x": x, "--y": y });
  }
  return el;
}

// An arrowhead's length and half its width, in rem.
const HEAD = { length: 0.5, half: 0.28 };

// An edge's line and its head, whose tip touches the waiting card. The line
// stops at the head's base, so it never shows past the tip.
function arrow({ from, to, state, points }) {
  const end = points.at(-1);
  const way = Math.sign(end.x - points.at(-2).x) || 1;
  const base = { x: end.x - way * HEAD.length, y: end.y };
  const el = svgElement("g", {
    class: `flow-arrow flow-${state}`,
    "data-from": from,
    "data-to": to,
  });
  el.append(
    svgElement("path", {
      class: "flow-line",
      d: arrowPath([...points.slice(0, -1), base]),
    }),
    svgElement("path", {
      class: "flow-head",
      d: `M${end.x} ${end.y}L${base.x} ${end.y - HEAD.half}V${end.y + HEAD.half}Z`,
    }),
  );
  return el;
}

// The arrows' drawing order, the one that matters most last and so on top.
const ORDER = ["satisfied", "idle", "waiting", "closed"];

// The flow drawn: a box that scrolls both ways, holding the arrows under the
// nodes. The grid goes to CSS from here, in rem, and the drawing's units are
// rem too, so both follow the browser's text size.
export function flowMap(flow, { workspace = null } = {}) {
  const { w, h: height } = flowSize(flow);
  const arrows = svgElement("svg", {
    class: "flow-arrows",
    viewBox: `0 0 ${w} ${height}`,
    "aria-hidden": "true",
    focusable: "false",
  });
  arrows.append(
    ...flow.edges
      .toSorted((a, b) => ORDER.indexOf(a.state) - ORDER.indexOf(b.state))
      .map(arrow),
  );
  const map = h(
    "div",
    { class: "flow-map" },
    arrows,
    h(
      "ol",
      { class: "flow-nodes" },
      flow.nodes.map((node) => flowNode(node, { workspace })),
    ),
  );
  setRem(map, { ...TILE, "--flow-w": w, "--flow-h": height });
  return h("div", { class: "flow-scroll" }, map);
}

// Marks the chain of the card `key` on a flowMap drawn with `edges`: every
// card up and down its arrows and the arrows between, which has CSS dim the
// rest. No key, or one not on the map, marks nothing.
function markChain(map, edges, key) {
  const nodes = [...map.querySelectorAll(".flow-node")];
  const on = nodes.some((el) => el.dataset.key === key);
  const { up, down } = chainOf(on ? edges : [], key);
  const mark = (el, hit) => el.classList.toggle("on-chain", on && hit);
  map.classList.toggle("flow-lit", on);
  for (const el of nodes) {
    const own = el.dataset.key;
    mark(el, own === key || up.has(own) || down.has(own));
  }
  for (const el of map.querySelectorAll("[data-from]")) {
    const { from, to } = el.dataset;
    mark(el, to === key || up.has(to) || from === key || down.has(from));
  }
}

// The fold of the cards no arrow could reach, under the map.
function flowLoose(cards, { workspace, open }) {
  const list = h(
    "ol",
    { class: "flow-loose-nodes" },
    cards.map((card) =>
      flowNode({ card, outside: false, hidden: 0, deps: [] }, { workspace }),
    ),
  );
  setRem(list, TILE);
  return h(
    "details",
    { class: "flow-loose", open },
    h("summary", {}, icon("chevron"), tn("deps.loose", cards.length)),
    list,
  );
}

// What the view says when there is nothing to draw, and its way out: the
// finished cards, or the whole repository. parent: the scope's key.
function flowEmpty({ state, finished }, { parent, onClear, onFinished }) {
  const action = (name, label, onClick) =>
    iconAction("button", {
      name,
      label,
      className: "icon-button-primary icon-button-labelled",
      onClick,
    });
  const [mark, text, next] =
    state === "finished"
      ? [
          "check",
          t("deps.finished"),
          action("check", t("deps.showFinished", { n: finished }), onFinished),
        ]
      : parent
        ? [
            "tray",
            t("deps.none.under", { key: shortKey(parent) }),
            action("unfilter", t("board.clearFilter"), onClear),
          ]
        : ["tray", t("deps.none"), null];
  return h(
    "div",
    { class: "flow-empty" },
    icon(mark),
    h("p", { class: "empty" }, text),
    next,
  );
}

// The redraw of each flowBar on screen, by its element.
const syncs = new WeakMap();

// The view's own controls: the epic or story to look under, and whether every
// finished card is drawn, with how many are left out otherwise. parents: the
// epics and stories to pick from. onParent(key) runs with "" for all of them,
// onFinished(on) with the new choice. syncFlowBar redraws it in place.
export function flowBar({ onParent, onFinished, ...state }) {
  let now = state;
  let offered = null;
  const select = h("select", {
    name: "parent",
    onChange: () => onParent(select.value),
  });
  const parent = withTip(
    h(
      "label",
      { class: "repo-picker flow-parent" },
      icon("filter"),
      h("span", { class: "visually-hidden" }, t("deps.parent")),
      select,
    ),
    t("deps.parent"),
    { named: true },
  );
  const count = h("span", { class: "count", "aria-hidden": "true" });
  const label = ({ flow }) => t("deps.showFinished", { n: flow.finished });
  const toggle = iconAction("button", {
    name: "check",
    label: label(state),
    className: "flow-finished",
    onClick: () => now.flow.finished > 0 && onFinished(!now.finished),
  });
  // Its count goes before its tip, which stays the last child.
  toggle.append(count, toggle.children[1]);
  const bar = subbar(parent, toggle);
  syncs.set(bar, (next) => {
    now = next;
    const { filter, parents, flow, finished } = now;
    const options = parents.map((c) => [
      c.key,
      `${shortKey(c)} · ${c.subject}`,
    ]);
    // A closed epic or story the URL names is offered no more, but is picked.
    if (filter.parent && !parents.some((c) => c.key === filter.parent))
      options.push([filter.parent, shortKey(filter.parent)]);
    // The same options stay, so a live change does not close an open list.
    const sig = JSON.stringify(options);
    if (sig !== offered) {
      offered = sig;
      select.replaceChildren(
        h("option", { value: "" }, t("deps.parent.all")),
        ...options.map(([value, text]) => h("option", { value }, text)),
      );
    }
    select.value = filter.parent;
    setIcon(parent, "filter", !!filter.parent);
    relabel(toggle, label(now));
    count.textContent = String(flow.finished);
    setIcon(toggle, "check", finished);
    toggle.setAttribute("aria-pressed", String(finished));
    toggle.setAttribute("aria-disabled", String(flow.finished === 0));
  });
  syncFlowBar(bar, state);
  return bar;
}

// Redraws a flowBar for the filter, parents, flow and finished choice given,
// keeping its controls and their focus.
export function syncFlowBar(bar, state) {
  syncs.get(bar)?.(state);
}

// What a redraw keeps besides a card: the scroll of each box, and the focus of
// each control it draws again, or of a box, which some browsers make a tab stop
// so that the arrow keys scroll it.
const BOXES = [".flow-scroll", ".flow-loose-nodes"];
const CONTROLS = [".flow-loose > summary", ".flow-empty button"];

export function render(root, { api, route: first, go, toast }) {
  let route = first;
  let turn = 0;
  // What the flow on screen was drawn from, { repos, repo, all }; null before
  // the first draw.
  let shown = null;
  // The flowBar, which stays from one draw to the next.
  let bar = null;
  // Whether every finished card is drawn, and whether the loose cards' fold
  // is open; both last as long as the view.
  let finished = false;
  let looseOpen = false;
  // The arrows on screen, and the card under the pointer and the one with the
  // keyboard's focus. The latest input picks whose chain is marked: `byFocus`
  // from a card's focus to the next real move of the pointer on a card.
  let edges = [];
  let hovered = null;
  let focused = null;
  let byFocus = false;
  // Where the pointer last was, to tell a move from a card that a redraw or a
  // scroll brought under it.
  let pointer = "";
  // The cards live changes named that the flow has yet to read again, as the
  // board keeps them: `owed` no draw has asked for, `asked` the draw in
  // flight did, or one that failed. null is every card.
  let owed = [];
  let asked = null;

  // Reads every card again and redraws the flow.
  const draw = () => paint(false);

  function onChange(info) {
    owed = joinTouched(owed, info?.touched ?? null);
    paint(true);
  }

  // Redraws the flow. With `patch` it reads again only the cards live changes
  // named, when they named them and a flow is shown; a failed read of those
  // reads everything. A newer redraw supersedes this one (turn), and then
  // asks for what this one asked.
  async function paint(patch) {
    const mine = ++turn;
    const live = () => mine === turn;
    const want = patch ? joinTouched(owed, asked) : null;
    owed = [];
    asked = want;
    const loaded = await loadOrShow(
      root,
      { toast, live, label: t("deps.loading") },
      async () => {
        if (want?.length && shown) {
          const { repos, repo } = shown;
          const got = await api
            .listCards({ repo, touched: want })
            .catch(() => null);
          if (got)
            return { repos, repo, all: patchCards(shown.all, want, got) };
        }
        const repos = await api.listRepos();
        if (repos.length === 0) return {};
        const { repo } = parseBoardQuery(route.query, repos);
        // Every card, so a finished or closed dependency is drawn too.
        return { repos, repo, all: await api.listCards({ repo }) };
      },
      draw,
    );
    if (!live() || !loaded) return;
    asked = [];
    // With no repository yet, the board is where the first one is added.
    if (!loaded.repo) return go("#/board");
    shown = loaded;
    place();
  }

  // A filter-only change → true when handled in place; false asks app.js to
  // remount.
  function update(next) {
    if (!shown) return false;
    // A repository added since the list was read is not the first of the list.
    const want = next.query.get("repo");
    if (want && !shown.repos.some((r) => r.hash === want)) return false;
    if (parseBoardQuery(next.query, shown.repos).repo !== shown.repo)
      return false;
    route = next;
    place();
    return true;
  }

  // The filter in the URL. A parent of another repository's (the repo picker
  // carries it) is no scope.
  function filterNow() {
    const f = parseBoardQuery(route.query, shown.repos);
    return shown.all.some((c) => c.key === f.parent) ? f : { ...f, parent: "" };
  }

  const pickParent = (parent) =>
    go(depsHash({ ...filterNow(), parent }, api.workspace()));

  function showFinished(on) {
    finished = on;
    place();
  }

  // Marks the chain of the card the latest input is on, else of the other one.
  function mark() {
    const map = root.querySelector(".flow-map");
    const key = byFocus ? (focused ?? hovered) : (hovered ?? focused);
    if (map) markChain(map, edges, key);
  }

  // Puts the flow of the cards held on screen in place of the one before,
  // which leaves its scroll, focus and marked chain to it. The bar stays.
  function place() {
    const { all } = shown;
    const filter = filterNow();
    const flow = buildFlow(all, {
      scope: familyOf(filter, nestedUnder(all)),
      finished,
    });
    const workspace = api.workspace();
    const prev = root.querySelector(".flow-page");
    looseOpen = root.querySelector(".flow-loose")?.open ?? looseOpen;
    const scrolls = BOXES.map((box) => {
      const el = root.querySelector(box);
      return el && { left: el.scrollLeft, top: el.scrollTop };
    });
    const page = document.scrollingElement.scrollTop;
    const held = prev?.contains(document.activeElement);
    const at = tileFocus(root);
    // A card now in the closed fold cannot take focus: its summary does.
    const folded = !looseOpen && flow.loose.some((c) => c.key === at?.key);
    const focus = folded
      ? ".flow-loose > summary"
      : at
        ? `[data-key="${at.key}"] .card-subject`
        : [...CONTROLS, ...BOXES].find(
            (s) => root.querySelector(s) === document.activeElement,
          );
    const drawn = (key) =>
      flow.nodes.some((node) => node.card.key === key) ? key : null;
    hovered = drawn(hovered);
    const keep = drawn(focused);
    // An action that leaves with its message hands its focus to the control
    // in the bar that does the same.
    const hand = (selector, act) => () => {
      bar.querySelector(selector).focus();
      act();
    };
    const next = h(
      "main",
      { class: "flow-page", "aria-label": t("nav.deps") },
      flow.state === "flow"
        ? flowMap(flow, { workspace })
        : flowEmpty(flow, {
            parent: filter.parent,
            onClear: hand("select", () => pickParent("")),
            onFinished: hand(".flow-finished", () => showFinished(true)),
          }),
      flow.loose.length > 0 &&
        flowLoose(flow.loose, { workspace, open: looseOpen }),
    );
    const state = {
      filter,
      parents: filterChoices(all).parents,
      flow,
      finished,
    };
    if (prev) {
      syncFlowBar(bar, state);
      prev.replaceWith(next);
    } else {
      bar = flowBar({
        ...state,
        onParent: pickParent,
        onFinished: showFinished,
      });
      clear(root);
      root.append(bar, next);
    }
    // Before the new flow is first painted, so the marks do not ease in again.
    edges = flow.edges;
    focused = keep;
    mark();
    // What held the focus may be gone: the picker, which stays, takes it.
    if (held)
      (
        (focus && root.querySelector(focus)) ??
        bar.querySelector("select")
      ).focus({ preventScroll: true });
    BOXES.forEach((box, i) => {
      const el = root.querySelector(box);
      if (!el || !scrolls[i]) return;
      el.scrollLeft = scrolls[i].left;
      el.scrollTop = scrolls[i].top;
    });
    document.scrollingElement.scrollTop = page;
  }

  // The card of the map an event is on, or null.
  const cardOf = (e) =>
    e.target.closest(".flow-map .flow-node")?.dataset.key ?? null;
  function point(key) {
    if (key === hovered) return;
    hovered = key;
    mark();
  }
  // Only a focus that shows counts: a card clicked with the mouse gets its
  // focus back from the modal, and would leave the rest dimmed.
  function focusOn(key) {
    if (key === focused) return;
    focused = key;
    if (key) byFocus = true;
    mark();
  }
  // On the document, so a move over an open modal is known too.
  function onMove(e) {
    const at = `${e.clientX} ${e.clientY}`;
    if (at === pointer) return;
    pointer = at;
    if (!byFocus || !cardOf(e)) return;
    byFocus = false;
    mark();
  }
  root.addEventListener("pointerover", (e) => point(cardOf(e)));
  root.addEventListener("pointerleave", () => point(null));
  root.addEventListener("focusin", (e) =>
    focusOn(e.target.matches(":focus-visible") ? cardOf(e) : null),
  );
  root.addEventListener("focusout", () => focusOn(null));
  document.addEventListener("pointermove", onMove);

  draw();
  const unsubscribe = api.subscribe(onChange);
  const stop = () => {
    turn++;
    unsubscribe();
    document.removeEventListener("pointermove", onMove);
  };
  stop.update = update;
  return stop;
}
