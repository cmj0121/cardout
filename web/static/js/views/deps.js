// The dependency flow view: a repository's cards as a layered graph, each
// card drawn once, right of every card it depends on, with an arrow per
// dependency. It is read-only: a card opens in the card modal.
import { clear, h, icon, svgElement, tip, withTip } from "../lib/dom.js";
import { shortKey } from "../lib/cardkey.js";
import {
  GRID,
  arrowPath,
  buildFlow,
  flowSize,
  tileAt,
} from "../lib/depgraph.js";
import { joinTouched } from "../lib/live.js";
import { t, tn } from "../lib/i18n.js";
import {
  LABELS,
  cardHash,
  familyOf,
  loadOrShow,
  nestedUnder,
  parseBoardQuery,
  patchCards,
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

// One card of the flow, a node of buildFlow's: its subject, type, short key
// and status, and no menu. Its link is its one tab stop.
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
  const { x, y } = tileAt(node);
  el.style.setProperty("--x", `${x}rem`);
  el.style.setProperty("--y", `${y}rem`);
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
  for (const [name, size] of [
    ["--flow-tile-w", GRID.tileW],
    ["--flow-tile-h", GRID.tileH],
    ["--flow-w", w],
    ["--flow-h", height],
  ])
    map.style.setProperty(name, `${size}rem`);
  return h("div", { class: "flow-scroll" }, map);
}

// What the view says when there is nothing to draw. parent: the scope's key.
function flowEmpty(state, parent) {
  const text =
    state === "finished"
      ? t("deps.finished")
      : parent
        ? t("deps.none.under", { key: shortKey(parent) })
        : t("deps.none");
  return h(
    "div",
    { class: "flow-empty" },
    icon(state === "finished" ? "check" : "tray"),
    h("p", { class: "empty" }, text),
  );
}

export function render(root, { api, route, go, toast }) {
  let turn = 0;
  // What the flow on screen was drawn from, { repo, all }; null before the
  // first draw.
  let shown = null;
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
          const { repo } = shown;
          const got = await api
            .listCards({ repo, touched: want })
            .catch(() => null);
          if (got) return { repo, all: patchCards(shown.all, want, got) };
        }
        const repos = await api.listRepos();
        if (repos.length === 0) return {};
        const { repo } = parseBoardQuery(route.query, repos);
        // Every card, so a finished or closed dependency is drawn too.
        return { repo, all: await api.listCards({ repo }) };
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

  // Puts the flow of the cards held on screen in place of the one before,
  // which leaves its scroll and focus to it.
  function place() {
    const { all } = shown;
    // A parent of another repository's (the repo picker carries it) is no scope.
    const want = route.query.get("parent");
    const parent = all.some((c) => c.key === want) ? want : null;
    const flow = buildFlow(all, {
      scope: familyOf({ parent }, nestedUnder(all)),
    });
    const prev = root.querySelector(".flow-scroll");
    const scroll = prev && { left: prev.scrollLeft, top: prev.scrollTop };
    const page = document.scrollingElement.scrollTop;
    const focus = tileFocus(root);
    clear(root);
    root.append(
      h(
        "main",
        { class: "flow-page", "aria-label": t("nav.deps") },
        flow.state === "flow"
          ? flowMap(flow, { workspace: api.workspace() })
          : flowEmpty(flow.state, parent),
      ),
    );
    if (focus)
      root
        .querySelector(`[data-key="${focus.key}"] .card-subject`)
        ?.focus({ preventScroll: true });
    const next = root.querySelector(".flow-scroll");
    if (scroll && next) {
      next.scrollLeft = scroll.left;
      next.scrollTop = scroll.top;
    }
    document.scrollingElement.scrollTop = page;
  }

  draw();
  const unsubscribe = api.subscribe(onChange);
  return () => {
    turn++;
    unsubscribe();
  };
}
