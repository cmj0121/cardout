// Tests for depgraph.js: which cards the dependency flow draws, where it puts
// them, what each arrow says, and the chain up and down from a card.
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  GRID,
  arrowPath,
  buildFlow,
  chainOf,
  flowSize,
  tileAt,
} from "../../static/js/lib/depgraph.js";

let id = 0;
// A card as the list sends it, ranked in the order the cards are made.
const card = (key, dependsOn = [], more = {}) => ({
  key,
  id: ++id,
  rank: id,
  type: "task",
  status: "queued",
  passedAt: null,
  dependsOn,
  waitingOn: [],
  closedDeps: [],
  ...more,
});
const merged = { status: "merged" };
const closed = { status: "closed" };

const keys = (flow) => flow.nodes.map((n) => n.card.key).sort();
const node = (flow, key) => flow.nodes.find((n) => n.card.key === key);
const at = (flow, key) => [node(flow, key).col, node(flow, key).row];
const arrows = (flow) => flow.edges.map((e) => `${e.from}>${e.to}`).sort();

// The state card C gives its one dependency D, on the node and on the arrow.
function stateOf(c, d) {
  const flow = buildFlow([card("D", [], d), card("C", ["D"], c)], {
    finished: true,
  });
  const [dep] = node(flow, "C").deps;
  assert.equal(flow.edges[0].state, dep.state);
  return dep.state;
}

// Fails when an arrow crosses the row of a tile in a column it runs through.
function assertClear(flow) {
  for (const edge of flow.edges) {
    const first = node(flow, edge.from).col + 1;
    const last = node(flow, edge.to).col;
    for (let col = first; col < last; col++) {
      const { x } = tileAt({ col, row: 0 });
      const i = edge.points.findIndex((p) => p.x >= x + GRID.tileW);
      const [a, b] = [edge.points[i - 1], edge.points[i]];
      assert.ok(a.x <= x && a.y === b.y, "level across the whole column");
      for (const n of flow.nodes.filter((other) => other.col === col)) {
        const top = tileAt(n).y;
        assert.ok(
          a.y < top || a.y > top + GRID.tileH,
          `${edge.from}>${edge.to} runs behind ${n.card.key}`,
        );
      }
    }
  }
}

test("a merged or passed dependency is satisfied whatever the card's status", () => {
  const passed = { status: "verifying", passedAt: "2026-12-01T00:00:00Z" };
  for (const status of ["initial", "queued", "processing", "blocked"]) {
    const c = { status, waitingOn: ["D"] };
    assert.equal(stateOf(c, merged), "satisfied", status);
    assert.equal(stateOf(c, passed), "satisfied", status);
  }
});

test("a card not yet started takes the server's word on its dependencies", () => {
  for (const status of ["initial", "queued"]) {
    const both = { status, waitingOn: ["D"], closedDeps: ["D"] };
    assert.equal(stateOf(both, closed), "closed", status);
    assert.equal(stateOf({ status, waitingOn: ["D"] }, {}), "waiting", status);
    // closed after it had passed or merged
    assert.equal(stateOf({ status }, closed), "satisfied", status);
  }
});

test("a blocked card waits on what is not done, unless that was closed", () => {
  const c = { status: "blocked" };
  assert.equal(stateOf(c, { status: "processing" }), "waiting");
  assert.equal(stateOf(c, { status: "verifying" }), "waiting");
  assert.equal(stateOf(c, closed), "idle");
});

test("a started or finished card is not held back: its dependency is idle", () => {
  for (const status of [
    "planning",
    "processing",
    "verifying",
    "merged",
    "closed",
  ]) {
    assert.equal(stateOf({ status }, { status: "queued" }), "idle", status);
    assert.equal(stateOf({ status }, closed), "idle", status);
  }
});

test("a card sits one column past its furthest dependency", () => {
  const flow = buildFlow([
    card("A"),
    card("B", ["A"]),
    card("C", ["B", "A", "A"]),
    card("D", ["A"]),
  ]);
  assert.deepEqual(arrows(flow), ["A>B", "A>C", "A>D", "B>C"]);
  assert.deepEqual(
    ["A", "B", "C", "D"].map((key) => node(flow, key).col),
    [0, 1, 2, 1],
  );
  assert.deepEqual(
    node(flow, "C").deps.map((d) => d.key),
    ["B", "A"],
  );
  assert.equal(flow.cols, 3);
  assert.equal(flow.state, "flow");
  const order = flow.nodes.map((n) => [n.col, n.row]);
  assert.deepEqual(
    order,
    [...order].sort((a, b) => a[0] - b[0] || a[1] - b[1]),
  );
  assertClear(flow);
});

test("groups are stacked by their best-ranked card and share no row", () => {
  // Y's group is listed last but holds the best rank, on its waiting card
  const flow = buildFlow([
    card("A", [], { rank: 5 }),
    card("B", ["A"], { rank: 6 }),
    card("C", ["A"], { rank: 7 }),
    card("X", [], { rank: 9 }),
    card("Y", ["X"], { rank: 1 }),
  ]);
  assert.deepEqual(at(flow, "X"), [0, 0]);
  assert.deepEqual(at(flow, "Y"), [1, 0]);
  assert.deepEqual(at(flow, "A"), [0, 1]);
  assert.deepEqual(at(flow, "B"), [1, 1]);
  assert.deepEqual(at(flow, "C"), [1, 2]);
  assert.equal(flow.rows, 3);
});

test("a column goes by the mean row of the dependencies, then by rank", () => {
  const flow = buildFlow([
    card("low", ["C"]),
    card("mid", ["A", "C"]),
    card("top2", ["A"], { rank: 1001 }),
    card("top1", ["A"], { rank: 1000 }),
    card("A"),
    card("B"),
    card("C"),
    card("join", ["A", "B"], { rank: 1002 }),
  ]);
  const column = flow.nodes.filter((n) => n.col === 1).map((n) => n.card.key);
  assert.deepEqual(column, ["top1", "top2", "join", "mid", "low"]);
});

test("an arrow that skips columns runs behind no tile", () => {
  const flow = buildFlow([
    card("A"),
    card("Z"),
    card("B", ["A", "Z"]),
    card("C", ["B"]),
    card("D", ["C", "A", "Z"]),
    card("E", ["D", "A"]),
    card("F", ["B"]),
  ]);
  assert.equal(node(flow, "E").col, 4);
  assertClear(flow);
  // A's two long arrows share one lane, so column 1 holds B and two lanes
  const lane = (to) =>
    flow.edges
      .find((e) => e.from === "A" && e.to === to)
      .points.find((p) => p.x >= tileAt({ col: 1, row: 0 }).x).y;
  assert.equal(lane("D"), lane("E"));
  assert.equal(flow.rows, 4);
});

test("arrows leave a tile's right side and enter the next one's left", () => {
  const flow = buildFlow([card("A"), card("B", ["A"]), card("C", ["A"])]);
  const [, toC] = flow.edges;
  const y = GRID.tileH / 2;
  assert.deepEqual(toC.points, [
    { x: GRID.tileW, y },
    { x: GRID.tileW + GRID.gapX, y: y + GRID.tileH + GRID.gapY },
  ]);
});

test("one open card shows the end of a long merged chain, not all of it", () => {
  const cards = [card("M0", [], merged)];
  for (let i = 1; i < 20; i++) cards.push(card(`M${i}`, [`M${i - 1}`], merged));
  cards.push(card("open", ["M19"]));
  const flow = buildFlow(cards);
  assert.deepEqual(keys(flow), ["M19", "open"]);
  assert.deepEqual(at(flow, "M19"), [0, 0]);
  assert.equal(node(flow, "M19").hidden, 1);
  assert.equal(node(flow, "open").hidden, 0);
  assert.equal(flow.finished, 19);

  const all = buildFlow(cards, { finished: true });
  assert.equal(all.nodes.length, 21);
  assert.equal(all.cols, 21);
  assert.equal(all.finished, 19);
  assert.equal(node(all, "M19").hidden, 0);
});

test("a flow with only finished cards says so until they are shown", () => {
  const cards = [card("A", [], merged), card("B", ["A"], closed)];
  const flow = buildFlow(cards);
  assert.deepEqual(
    [flow.state, flow.finished, flow.cols, flow.rows],
    ["finished", 2, 0, 0],
  );
  const shown = buildFlow(cards, { finished: true });
  assert.deepEqual([shown.state, shown.finished], ["flow", 2]);
});

test("a dependency missing from the list has no arrow but is named", () => {
  const flow = buildFlow([card("A", ["gone"], { waitingOn: ["gone"] })]);
  assert.deepEqual(flow.edges, []);
  assert.deepEqual(node(flow, "A").deps, [
    { key: "gone", state: "idle", closed: false, missing: true },
  ]);
  assert.equal(node(flow, "A").hidden, 0);
  assert.deepEqual(flow.loose, []);
});

test("a dependency's closed flag holds whatever its state", () => {
  const flow = buildFlow([
    card("D", [], closed),
    card("C", ["D"], { status: "processing" }),
  ]);
  assert.deepEqual(node(flow, "C").deps, [
    { key: "D", state: "idle", closed: true, missing: false },
  ]);
});

test("epics and stories are neither drawn nor loose", () => {
  const flow = buildFlow([
    card("E", [], { type: "epic" }),
    card("S", ["A"], { type: "story" }),
    card("A"),
    card("B", [], { type: "bug" }),
  ]);
  assert.deepEqual(flow.nodes, []);
  assert.equal(flow.state, "none");
  assert.deepEqual(
    flow.loose.map((c) => c.key),
    ["A", "B"],
  );
});

test("loose cards are the unfinished ones without links, by rank", () => {
  const cards = [
    card("late", [], { rank: 9000 }),
    card("early", [], { rank: -5 }),
    card("done", [], merged),
    card("shut", [], closed),
    card("A"),
    card("B", ["A"]),
  ];
  for (const finished of [false, true]) {
    const flow = buildFlow(cards, { finished });
    assert.deepEqual(
      flow.loose.map((c) => c.key),
      ["early", "late"],
    );
    // a finished card without links is neither drawn nor counted
    assert.deepEqual(keys(flow), ["A", "B"]);
    assert.equal(flow.finished, 0);
  }
  const scoped = buildFlow(cards, { scope: new Set(["late"]) });
  assert.deepEqual(
    scoped.loose.map((c) => c.key),
    ["late"],
  );
  assert.equal(scoped.state, "none");
});

test("a scope keeps its cards' direct outside neighbours, marked", () => {
  const flow = buildFlow(
    [
      card("far"),
      card("up", ["far"]),
      card("in", ["up"]),
      card("down", ["in", "up"]),
      card("other", ["far"]),
    ],
    { scope: new Set(["EPIC", "in"]) },
  );
  assert.deepEqual(keys(flow), ["down", "in", "up"]);
  assert.deepEqual(
    flow.nodes.filter((n) => n.outside).map((n) => n.card.key),
    ["up", "down"],
  );
  // an arrow between two outside cards is drawn too
  assert.deepEqual(arrows(flow), ["in>down", "up>down", "up>in"]);
  assert.equal(node(flow, "up").hidden, 1);
  assertClear(flow);
});

test("a finished outside card next to no unfinished candidate is dropped", () => {
  const cards = [
    card("out", [], merged),
    card("in", ["out"], merged),
    card("next", ["in"]),
    card("stranger", ["out"]), // unfinished, but no neighbour of the scope
  ];
  const scope = new Set(["in"]);
  const flow = buildFlow(cards, { scope });
  assert.deepEqual(keys(flow), ["in", "next"]);
  assert.equal(flow.finished, 1);
  assert.equal(node(flow, "in").hidden, 1);

  const shown = buildFlow(cards, { scope, finished: true });
  assert.deepEqual(keys(shown), ["in", "next", "out"]);
  assert.equal(node(shown, "out").hidden, 1);
});

test("a cycle ends, with every card placed once", () => {
  const flow = buildFlow([
    card("A", ["C"]),
    card("B", ["A"]),
    card("C", ["B"]),
    card("D", ["C"]),
    card("self", ["self"]),
  ]);
  assert.deepEqual(keys(flow), ["A", "B", "C", "D", "self"]);
  assert.equal(flow.edges.length, 5);
  assert.equal(
    new Set(flow.nodes.map((n) => `${n.col},${n.row}`)).size,
    flow.nodes.length,
  );
  const { up, down } = chainOf(flow.edges, "A");
  assert.deepEqual([...up].sort(), ["B", "C"]);
  assert.deepEqual([...down].sort(), ["B", "C", "D"]);
});

test("chainOf follows the arrows all the way both ways", () => {
  const { edges } = buildFlow([
    card("A"),
    card("B", ["A"]),
    card("C", ["B"]),
    card("D", ["C", "A"]),
    card("side", ["A"]),
  ]);
  const { up, down } = chainOf(edges, "B");
  assert.deepEqual([...up], ["A"]);
  assert.deepEqual([...down].sort(), ["C", "D"]);
  assert.deepEqual(chainOf(edges, "nowhere"), {
    up: new Set(),
    down: new Set(),
  });
});

test("thousands of cards in one chain or around one card are laid out", () => {
  const n = 5000;
  const chain = Array.from({ length: n }, (_, i) =>
    card(`K${i}`, i ? [`K${i - 1}`] : []),
  );
  // listed last first, so the walk starts at the far end
  chain.forEach((c, i) => (c.rank = -i));
  const long = buildFlow(chain);
  assert.equal(long.cols, n);
  assert.equal(long.rows, 1);
  assert.equal(chainOf(long.edges, "K0").down.size, n - 1);

  const hub = [card("hub")];
  for (let i = 0; i < n; i++) hub.push(card(`H${i}`, ["hub"]));
  assert.equal(buildFlow(hub).rows, n);
});

test("flowSize ends at the last tile, and is nothing for no tiles", () => {
  const corner = tileAt({ col: 2, row: 1 });
  assert.deepEqual(flowSize({ cols: 3, rows: 2 }), {
    w: corner.x + GRID.tileW,
    h: corner.y + GRID.tileH,
  });
  assert.deepEqual(flowSize({ cols: 0, rows: 0 }), { w: 0, h: 0 });
});

test("arrowPath runs straight along a row and curves between rows", () => {
  assert.equal(
    arrowPath([
      { x: 14, y: 2.75 },
      { x: 18, y: 9.25 },
      { x: 32, y: 9.25 },
    ]),
    "M14 2.75C16 2.75 16 9.25 18 9.25L32 9.25",
  );
});
