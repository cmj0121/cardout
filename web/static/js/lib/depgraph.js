// The dependency flow as data: which cards it draws, the column and row of
// each, and the arrows between them. Every walk is a loop, not recursion: a
// chain can be thousands of cards long.
import { byRank } from "./model.js";

// The flow's grid in rem, the only place it is written: the view hands it to
// CSS.
export const GRID = Object.freeze({ tileW: 14, tileH: 5.5, gapX: 4, gapY: 1 });

const finishedCard = (card) =>
  card.status === "merged" || card.status === "closed";

// What the dependency `dep` means to `card`: the first rule that fits wins.
// The server fills waitingOn and closedDeps for initial and queued cards only;
// a started card is not held back, so its unmet dependency is idle.
function depState(card, dep) {
  if (!dep) return "idle";
  if (dep.status === "merged" || (dep.status === "verifying" && dep.passedAt))
    return "satisfied";
  if (card.status === "initial" || card.status === "queued") {
    if (card.closedDeps?.includes(dep.key)) return "closed";
    return card.waitingOn?.includes(dep.key) ? "waiting" : "satisfied";
  }
  if (card.status === "blocked" && dep.status !== "closed") return "waiting";
  return "idle";
}

// The tasks and bugs by key, in rank order, and each one's dependencies and
// dependents as keys.
function linksOf(cards) {
  const work = new Map(
    cards
      .filter((c) => c.type === "task" || c.type === "bug")
      .sort(byRank)
      .map((c) => [c.key, c]),
  );
  const deps = new Map();
  const dependents = new Map([...work.keys()].map((key) => [key, []]));
  for (const [key, card] of work) {
    deps.set(key, [...new Set(card.dependsOn ?? [])]);
    for (const dep of deps.get(key)) dependents.get(dep)?.push(key);
  }
  const around = (key) => [...deps.get(key), ...dependents.get(key)];
  return { work, deps, around };
}

// The linked cards in scope and their direct neighbours outside it.
function candidatesOf({ work, around }, inScope) {
  const keys = new Set();
  for (const key of work.keys()) {
    if (!inScope(key)) continue;
    const near = around(key);
    if (near.length) keys.add(key);
    for (const other of near) if (work.has(other)) keys.add(other);
  }
  return keys;
}

// Each key's column: 0 with no dependency, else one past its furthest. A
// dependency still open when its dependent is done closes a cycle and does not
// count, so a cycle ends.
function columnsOf(keys, deps) {
  const cols = new Map();
  const seen = new Set();
  for (const root of keys) {
    if (seen.has(root)) continue;
    seen.add(root);
    const stack = [{ key: root, next: 0 }];
    while (stack.length) {
      const top = stack.at(-1);
      const own = deps.get(top.key);
      if (top.next < own.length) {
        const key = own[top.next++];
        if (seen.has(key)) continue;
        seen.add(key);
        stack.push({ key, next: 0 });
        continue;
      }
      let col = 0;
      for (const dep of own) col = Math.max(col, (cols.get(dep) ?? -1) + 1);
      cols.set(top.key, col);
      stack.pop();
    }
  }
  return cols;
}

// The connected groups of keys, each in the order of its first key.
function groupsOf(keys, deps) {
  const near = new Map(keys.map((key) => [key, []]));
  for (const key of keys)
    for (const dep of deps.get(key)) {
      near.get(key).push(dep);
      near.get(dep).push(key);
    }
  const seen = new Set();
  const groups = [];
  for (const root of keys) {
    if (seen.has(root)) continue;
    seen.add(root);
    const group = [root];
    // the loop also visits what it pushes
    for (const key of group)
      for (const other of near.get(key)) {
        if (seen.has(other)) continue;
        seen.add(other);
        group.push(other);
      }
    groups.push(group);
  }
  return groups;
}

// Places every key, given in rank order with its drawn dependencies: its
// column, its row, and for a dependency whose arrows skip columns the row of
// its lane in each, by column.
function layout(keys, deps) {
  const cols = columnsOf(keys, deps);
  const place = new Map(keys.map((key, i) => [key, i]));
  const rows = new Map();
  const lanes = new Map();
  let top = 0;
  for (const group of groupsOf(keys, deps)) {
    const reach = new Map(); // dependency → the last column its arrows enter
    const slots = []; // by column: the cards and lanes to stack in it
    for (const key of group) {
      const col = cols.get(key);
      (slots[col] ??= []).push({ key, lane: false });
      for (const dep of deps.get(key))
        reach.set(dep, Math.max(reach.get(dep) ?? 0, col));
    }
    for (const [key, last] of reach)
      for (let col = cols.get(key) + 1; col < last; col++)
        slots[col].push({ key, lane: true });
    let height = 0;
    slots.forEach((column, col) => {
      for (const slot of column) {
        const from = slot.lane
          ? [rows.get(slot.key)]
          : deps
              .get(slot.key)
              .map((dep) => rows.get(dep))
              .filter((row) => row !== undefined);
        slot.mean =
          from.reduce((sum, row) => sum + row, 0) / (from.length || 1);
      }
      // on a tie a card goes above a lane, which keeps a chain in one line
      column.sort(
        (a, b) =>
          a.mean - b.mean ||
          a.lane - b.lane ||
          place.get(a.key) - place.get(b.key),
      );
      column.forEach(({ key, lane }, i) => {
        if (!lane) rows.set(key, top + i);
        else if (lanes.has(key)) lanes.get(key).set(col, top + i);
        else lanes.set(key, new Map([[col, top + i]]));
      });
      height = Math.max(height, column.length);
    });
    top += height;
  }
  return { cols, rows, lanes, height: top };
}

// The points of the arrow from `dep` to `key`: out of the dependency's right
// side, along its lane in each column between, into the card's left side. An
// arrow that closes a cycle points back and runs straight.
function pointsOf(dep, key, { cols, rows, lanes }) {
  const points = [];
  const to = (col, row, right) => {
    const { x, y } = tileAt({ col, row });
    const point = { x: right ? x + GRID.tileW : x, y: y + GRID.tileH / 2 };
    // a third point on one line replaces the second
    if (points.at(-1)?.y === point.y && points.at(-2)?.y === point.y)
      points.pop();
    points.push(point);
  };
  to(cols.get(dep), rows.get(dep), true);
  for (let col = cols.get(dep) + 1; col < cols.get(key); col++) {
    const row = lanes.get(dep).get(col);
    to(col, row, false);
    to(col, row, true);
  }
  to(cols.get(key), rows.get(key), false);
  return points;
}

// The flow of a repository's `cards`, as listCards gives them.
// scope: a Set of keys (familyOf's), null for all. finished: draw every
// finished card too, not only those next to an unfinished one.
// → { nodes, edges, loose, finished, cols, rows, state }: `finished` counts
// the cards left out by default, whether shown or not; `state` is "flow",
// "finished" when that leaves nothing to draw, or "none" when no card here
// depends on another.
export function buildFlow(cards, { scope = null, finished = false } = {}) {
  const byKey = new Map(cards.map((c) => [c.key, c]));
  const links = linksOf(cards);
  const { work, deps, around } = links;
  const inScope = (key) => !scope || scope.has(key);

  const candidates = candidatesOf(links, inScope);
  const open = (key) => candidates.has(key) && !finishedCard(work.get(key));
  const kept = new Set(
    [...candidates].filter((key) => open(key) || around(key).some(open)),
  );
  const drawn = finished ? candidates : kept;
  const keys = [...work.keys()].filter((key) => drawn.has(key));
  const drawnDeps = new Map(
    keys.map((key) => [key, deps.get(key).filter((dep) => drawn.has(dep))]),
  );
  const placed = layout(keys, drawnDeps);

  const nodes = keys
    .map((key) => {
      const card = work.get(key);
      const hidden = around(key).filter((k) => byKey.has(k) && !drawn.has(k));
      return {
        card,
        col: placed.cols.get(key),
        row: placed.rows.get(key),
        outside: !inScope(key),
        hidden: new Set(hidden).size,
        deps: deps.get(key).map((dep) => ({
          key: dep,
          state: depState(card, byKey.get(dep)),
          closed: byKey.get(dep)?.status === "closed",
          missing: !byKey.has(dep),
        })),
      };
    })
    .sort((a, b) => a.col - b.col || a.row - b.row);

  return {
    nodes,
    edges: nodes.flatMap(({ card, deps: own }) =>
      own
        .filter((dep) => drawn.has(dep.key))
        .map((dep) => ({
          from: dep.key,
          to: card.key,
          state: dep.state,
          points: pointsOf(dep.key, card.key, placed),
        })),
    ),
    loose: [...work.values()].filter(
      (c) => inScope(c.key) && !finishedCard(c) && !around(c.key).length,
    ),
    finished: candidates.size - kept.size,
    cols: nodes.length ? nodes.at(-1).col + 1 : 0,
    rows: placed.height,
    state: nodes.length ? "flow" : candidates.size ? "finished" : "none",
  };
}

// The keys up and down the drawn arrows from `key`, itself in neither.
export function chainOf(edges, key) {
  const walk = (from, to) => {
    const next = new Map();
    for (const edge of edges) {
      if (!next.has(edge[from])) next.set(edge[from], []);
      next.get(edge[from]).push(edge[to]);
    }
    const seen = new Set([key]);
    // the loop also visits what it adds
    for (const at of seen) for (const k of next.get(at) ?? []) seen.add(k);
    seen.delete(key);
    return seen;
  };
  return { up: walk("to", "from"), down: walk("from", "to") };
}

// The tile's top left corner, in rem.
export const tileAt = ({ col, row }) => ({
  x: col * (GRID.tileW + GRID.gapX),
  y: row * (GRID.tileH + GRID.gapY),
});

// The size of a flow, in rem: no gap after its last column and row.
export const flowSize = ({ cols, rows }) => ({
  w: Math.max(0, cols * (GRID.tileW + GRID.gapX) - GRID.gapX),
  h: Math.max(0, rows * (GRID.tileH + GRID.gapY) - GRID.gapY),
});

// An arrow's SVG path data through its points, in rem units: straight along a
// row, an S-curve from one row to another.
export function arrowPath(points) {
  return points
    .map(({ x, y }, i) => {
      if (!i) return `M${x} ${y}`;
      const from = points[i - 1];
      if (from.y === y) return `L${x} ${y}`;
      const mid = (from.x + x) / 2;
      return `C${mid} ${from.y} ${mid} ${y} ${x} ${y}`;
    })
    .join("");
}
