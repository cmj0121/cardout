// Tests for views/deps.js: the flow's nodes and arrows, what it says when
// there is nothing to draw, the marked chain, the folds and the parent filter,
// and how a live change and the card modal leave its scroll and focus, on the
// fake DOM and API.
import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { settle, tipOf } from "../support/helpers.js";
import { readCss } from "../support/sources.js";
import { parse } from "../../static/js/lib/router.js";
import { flowNode, render } from "../../static/js/views/deps.js";
import { show } from "../../static/js/views/card.js";

const REPO = "3F9A1B2C";
const k = (id) => `CO-${REPO}-${id}`;
const card = (id, extra = {}) => ({
  id,
  key: k(id),
  repo: REPO,
  type: "task",
  subject: `card ${id}`,
  status: "queued",
  rank: id * 65536,
  ...extra,
  dependsOn: (extra.dependsOn ?? []).map(k),
});

// The flow of `cards` on a fake DOM. `since()` are the calls made after it was
// last called, as method names with listCards's touched keys.
async function flow(cards, { query = `repo=${REPO}`, workspace, repos } = {}) {
  const { doc, uninstall } = installDom();
  const api = createFakeApi({
    repos: repos ?? [{ hash: REPO, name: "cmj/cardout" }],
    cards,
  });
  if (workspace) api.workspace = () => workspace;
  const went = [];
  const toasts = [];
  const root = doc.createElement("div");
  root.className = "view";
  doc.body.append(root);
  const ctx = {
    api,
    session: null,
    route: { query: new URLSearchParams(query) },
    // As app.js does: a new filter goes to the flow on screen.
    go: (hash) => {
      went.push(hash);
      stop.update(parse(hash));
    },
    toast: (...a) => toasts.push(a),
  };
  const stop = render(root, ctx);
  await settle();
  let from = api.calls.length;
  return {
    doc,
    api,
    root,
    ctx,
    went,
    toasts,
    stop,
    node: (id) => root.querySelector(`[data-key="${k(id)}"]`),
    nodes: () =>
      [...root.querySelectorAll(".flow-map .flow-node")].map(
        (el) => el.dataset.key,
      ),
    // The marked chain: its cards by number, and its arrows as "from>to";
    // null when no chain is marked and nothing is dimmed.
    chain: () => {
      if (!root.querySelector(".flow-lit")) return null;
      const id = (key) => key.split("-").at(-1);
      const on = (el) => el.classList.contains("on-chain");
      return [
        ...[...root.querySelectorAll(".flow-node")]
          .filter(on)
          .map((el) => id(el.dataset.key)),
        ...[...root.querySelectorAll("[data-from]")]
          .filter(on)
          .map((el) => `${id(el.dataset.from)}>${id(el.dataset.to)}`),
      ].sort();
    },
    picker: () => root.querySelector("select"),
    pick(key) {
      const el = root.querySelector("select");
      el.value = key;
      el.dispatchEvent({ type: "change" });
    },
    toggle: () => root.querySelector(".flow-finished"),
    fold: () => root.querySelector(".flow-loose"),
    // Each arrow as "from>to state", by number and in no set order.
    arrows: () =>
      [...root.querySelectorAll("[data-from]")]
        .map((el) => {
          const id = (key) => key.split("-").at(-1);
          const state = el.attrs.class.replace("flow-arrow flow-", "");
          return `${id(el.dataset.from)}>${id(el.dataset.to)} ${state}`;
        })
        .sort(),
    since() {
      const calls = api.calls.slice(from);
      from = api.calls.length;
      return calls.map((c) =>
        c.args[0]?.touched ? [c.method, ...c.args[0].touched] : c.method,
      );
    },
    async live(touched) {
      api.remote.live(touched ? { repos: false, touched } : { repos: false });
      await settle();
    },
    done() {
      stop();
      uninstall();
    },
  };
}

// 1 merged ← 2 processing ← 3 queued, which also waits on 4, closed; 5 is
// loose, 6 an epic.
const CHAIN = () => [
  card(1, { status: "merged" }),
  card(2, { status: "processing", dependsOn: [1] }),
  card(3, { dependsOn: [2, 4] }),
  card(4, { status: "closed" }),
  card(5),
  card(6, { type: "epic" }),
];

// The words that describe a node's link to a screen reader.
const described = (el) => {
  const id = el.querySelector(".card-subject").getAttribute("aria-describedby");
  return id && el.querySelector(`#${id}`).textContent.trim();
};

test("the flow draws each linked card once, in its layer, with its arrows", async () => {
  const f = await flow(CHAIN());
  try {
    assert.deepEqual(f.nodes().sort(), [1, 2, 3, 4].map(k));
    const column = (id) => parseFloat(f.node(id).style["--x"]);
    assert.equal(column(1), 0);
    assert.equal(column(4), 0);
    assert.ok(column(2) > column(1));
    assert.ok(column(3) > column(2));
    assert.deepEqual(f.arrows(), [
      "1>2 satisfied",
      "2>3 waiting",
      "4>3 closed",
    ]);
    assert.equal(
      f.root.querySelector("svg").getAttribute("aria-hidden"),
      "true",
    );
  } finally {
    f.done();
  }
});

test("a node has its type, short key and status, one tab stop and no menu", async () => {
  const f = await flow(CHAIN());
  try {
    for (const id of [1, 2, 3, 4]) {
      const el = f.node(id);
      assert.equal(el.querySelector(".tile-key").textContent, `CO-${id}`);
      assert.equal(
        el.querySelector(".tile-type").getAttribute("aria-label"),
        "Type: Task",
      );
      assert.equal(el.querySelectorAll("a, button, [tabindex]").length, 1);
      assert.equal(
        el.querySelector("a").getAttribute("href"),
        `#/card/${k(id)}`,
      );
    }
    const tag = f.node(2).querySelector(".status-tag");
    assert.equal(tag.textContent, "Processing");
    assert.ok(tag.classList.contains("status-processing"));
    assert.equal(f.root.querySelector(".tile-menu-button"), null);
  } finally {
    f.done();
  }
});

test("the grid reaches CSS in rem and no node has a style attribute", async () => {
  const f = await flow(CHAIN());
  try {
    const map = f.root.querySelector(".flow-map");
    assert.equal(map.style["--flow-tile-w"], "14rem");
    assert.equal(map.style["--flow-tile-h"], "5.5rem");
    assert.equal(map.style["--flow-w"], "50rem");
    assert.match(map.style["--flow-h"], /rem$/);
    const styled = f.root.descendants().filter((el) => "style" in el.attrs);
    assert.deepEqual(styled, []);
  } finally {
    f.done();
  }
});

test("a node's description says what each dependency means, for every status", () => {
  const { uninstall } = installDom();
  try {
    const dep = (id, state, more = {}) => ({
      key: k(id),
      state,
      closed: false,
      missing: false,
      ...more,
    });
    const say = (status, ...deps) =>
      described(
        flowNode({
          card: card(9, { status }),
          col: 0,
          row: 0,
          outside: false,
          hidden: 0,
          deps,
        }),
      );
    assert.equal(
      say("queued", dep(5, "waiting"), dep(7, "closed", { closed: true })),
      "Waiting on CO-5 CO-7 was closed",
    );
    assert.equal(say("blocked", dep(5, "waiting")), "Waiting on CO-5");
    assert.equal(
      say("blocked", dep(7, "idle", { closed: true })),
      "CO-7 was closed",
    );
    assert.equal(
      say("processing", dep(5, "idle")),
      "CO-5 is not done, but does not hold this card back",
    );
    assert.equal(say("merged", dep(5, "satisfied")), "CO-5 is done");
    assert.equal(
      say("queued", dep(5, "satisfied", { closed: true })),
      "CO-5 is done",
      "closed after it passed",
    );
    assert.equal(
      say("queued", dep(8, "idle", { missing: true })),
      "CO-8 cannot be found",
    );
    assert.equal(say("queued"), null, "nothing to describe");
  } finally {
    uninstall();
  }
});

test("a node counts the linked cards the flow leaves out", async () => {
  const f = await flow([
    card(1, { status: "merged" }),
    card(2, { status: "merged", dependsOn: [1] }),
    card(3, { dependsOn: [2] }),
  ]);
  try {
    assert.deepEqual(f.nodes(), [2, 3].map(k));
    const mark = f.node(2).querySelector(".flow-hidden");
    assert.equal(mark.getAttribute("aria-label"), "1 linked card not shown");
    assert.equal(tipOf(mark), "1 linked card not shown");
    assert.match(mark.textContent, /^\+1/);
    assert.equal(f.node(3).querySelector(".flow-hidden"), null);
  } finally {
    f.done();
  }
});

test("parent= narrows the flow and marks the neighbours outside it", async () => {
  const cards = [
    card(1),
    card(2, { dependsOn: [1], parent: k(6) }),
    card(3, { dependsOn: [4] }),
    card(4),
    card(6, { type: "epic" }),
    card(7, { type: "epic" }),
  ];
  const under = (key) => ({ query: `repo=${REPO}&parent=${key}` });
  let f = await flow(cards, under(k(6)));
  try {
    assert.deepEqual(f.nodes(), [1, 2].map(k));
    assert.ok(f.node(1).classList.contains("flow-outside"));
    assert.match(f.node(1).textContent, /Outside/);
    assert.ok(!f.node(2).classList.contains("flow-outside"));
  } finally {
    f.done();
  }
  f = await flow(cards, under(k(7)));
  try {
    assert.match(f.root.textContent, /No card under CO-7 depends on another\./);
  } finally {
    f.done();
  }
  f = await flow(cards, under("CO-A7C04E91-1"));
  try {
    assert.equal(f.nodes().length, 4, "another repository's parent is ignored");
  } finally {
    f.done();
  }
});

test("with nothing to draw the view says which of the two it is", async () => {
  let f = await flow([card(1), card(2)]);
  try {
    assert.equal(
      f.root.querySelector(".empty").textContent,
      "No card in this repository depends on another.",
    );
    assert.equal(f.root.querySelector(".flow-map"), null);
  } finally {
    f.done();
  }
  f = await flow([
    card(1, { status: "merged" }),
    card(2, { status: "merged", dependsOn: [1] }),
  ]);
  try {
    assert.equal(
      f.root.querySelector(".empty").textContent,
      "Every dependency here is finished.",
    );
    assert.equal(f.root.querySelector(".flow-map"), null);
  } finally {
    f.done();
  }
});

test("with no repository the board takes over", async () => {
  const f = await flow([], { repos: [] });
  try {
    assert.deepEqual(f.went, ["#/board"]);
  } finally {
    f.done();
  }
});

test("a node's link stays in the workspace shown", async () => {
  const f = await flow(CHAIN(), { workspace: "acme" });
  try {
    assert.equal(
      f.node(1).querySelector("a").getAttribute("href"),
      `#/w/acme/card/${k(1)}`,
    );
  } finally {
    f.done();
  }
});

test("a live change reads the touched cards alone and keeps scroll and focus", async () => {
  const f = await flow(CHAIN());
  try {
    const box = f.root.querySelector(".flow-scroll");
    box.scrollLeft = 120;
    box.scrollTop = 40;
    f.doc.scrollingElement.scrollTop = 15;
    f.node(3).querySelector(".card-subject").focus();
    f.since();
    await f.api.remote.quiet(() => f.api.remote.land(k(2)));
    await f.live([k(2)]);
    assert.deepEqual(f.since(), [["listCards", k(2)]]);
    assert.deepEqual(f.arrows(), ["2>3 satisfied", "4>3 closed"]);
    const now = f.root.querySelector(".flow-scroll");
    assert.ok(now !== box, "it was redrawn");
    assert.equal(now.scrollLeft, 120);
    assert.equal(now.scrollTop, 40);
    assert.equal(f.doc.scrollingElement.scrollTop, 15);
    assert.ok(f.doc.activeElement === f.node(3).querySelector(".card-subject"));
  } finally {
    f.done();
  }
});

test("a live change that names no cards, or a failed read, reads everything", async () => {
  const f = await flow(CHAIN());
  try {
    f.since();
    await f.live();
    assert.deepEqual(f.since(), ["listRepos", "listCards"]);
    const list = f.api.listCards;
    f.api.listCards = (q) =>
      q.touched ? Promise.reject(new Error("no such filter")) : list(q);
    await f.live([k(2)]);
    assert.deepEqual(f.since(), ["listRepos", "listCards"]);
    assert.equal(f.nodes().length, 4);
    assert.deepEqual(f.toasts, []);
  } finally {
    f.done();
  }
});

test("a change during a read asks again for what that read asked", async () => {
  const f = await flow(CHAIN());
  try {
    f.since();
    f.api.remote.live({ repos: false, touched: [k(2)] });
    f.api.remote.live({ repos: false, touched: [k(5)] });
    await settle();
    assert.deepEqual(f.since(), [
      ["listCards", k(2)],
      ["listCards", k(5), k(2)],
    ]);
  } finally {
    f.done();
  }
});

test("a failed refetch keeps the flow on screen and toasts why", async () => {
  const f = await flow(CHAIN());
  try {
    f.api.listCards = () => Promise.reject(new Error("the server is away"));
    await f.live();
    assert.equal(f.nodes().length, 4);
    assert.deepEqual(f.toasts, [["The server is away", "error"]]);
  } finally {
    f.done();
  }
});

test("after a failed full read the next live change reads everything", async () => {
  const f = await flow(CHAIN());
  try {
    const list = f.api.listCards;
    f.api.listCards = () => Promise.reject(new Error("the server is away"));
    await f.live();
    f.api.listCards = list;
    f.since();
    await f.live([k(2)]);
    assert.deepEqual(f.since(), ["listRepos", "listCards"]);
  } finally {
    f.done();
  }
});

// Holds each listCards from now on: `reads` are the pending ones, in order,
// and calling one lets it answer with what it read when it was asked.
function holdReads(api) {
  const reads = [];
  const list = api.listCards;
  api.listCards = async (q) => {
    const got = await list(q);
    await new Promise((resolve) => reads.push(resolve));
    return got;
  };
  return reads;
}

test("a superseded read that answers late does not draw over the newer one", async () => {
  const f = await flow(CHAIN());
  try {
    const reads = holdReads(f.api);
    await f.live([k(2)]);
    await f.api.remote.quiet(() => f.api.remote.land(k(2)));
    await f.live([k(2)]);
    assert.equal(reads.length, 2);
    reads[1]();
    await settle();
    const newer = f.arrows();
    assert.ok(newer.includes("2>3 satisfied"));
    reads[0]();
    await settle();
    assert.deepEqual(f.arrows(), newer);
  } finally {
    f.done();
  }
});

test("a flow left while it reads neither draws nor navigates", async () => {
  const f = await flow(CHAIN());
  try {
    const reads = holdReads(f.api);
    const before = f.root.querySelector(".flow-page");
    await f.live([k(2)]);
    assert.equal(reads.length, 1);
    f.stop();
    reads[0]();
    await settle();
    assert.ok(f.root.querySelector(".flow-page") === before, "not redrawn");
    assert.deepEqual(f.went, []);
  } finally {
    f.done();
  }
  // Nor when the read finds no repository, which on screen opens the board.
  const g = await flow(CHAIN());
  try {
    let answer;
    g.api.listRepos = () => new Promise((resolve) => (answer = resolve));
    await g.live();
    g.stop();
    answer([]);
    await settle();
    assert.deepEqual(g.went, []);
  } finally {
    g.done();
  }
});

test("a flow that was left no longer redraws", async () => {
  const f = await flow(CHAIN());
  try {
    f.stop();
    f.since();
    await f.live([k(2)]);
    assert.deepEqual(f.since(), []);
  } finally {
    f.done();
  }
});

test("closing a card opened from the flow returns focus to its node", async () => {
  const f = await flow(CHAIN());
  try {
    f.node(3).querySelector(".card-subject").focus();
    const base = `#/deps?repo=${REPO}`;
    show(
      {
        ...f.ctx,
        route: { params: { key: k(3) }, query: new URLSearchParams() },
      },
      { base },
    );
    await settle();
    // The flow is redrawn under the modal, so the opener is gone.
    await f.live([k(2)]);
    f.doc.querySelector("dialog.card-modal").close();
    assert.deepEqual(f.went, [base]);
    assert.ok(f.doc.activeElement === f.node(3).querySelector(".card-subject"));
  } finally {
    f.done();
  }
});

// Two chains: 1 ← 2 ← 3 and 2 ← 4, with 1 ← 3 passing 2 by; and 5 ← 6.
const TWO = () => [
  card(1),
  card(2, { dependsOn: [1] }),
  card(3, { dependsOn: [2, 1] }),
  card(4, { dependsOn: [2] }),
  card(5),
  card(6, { dependsOn: [5] }),
];

// The card under the pointer changes; with no move() it did so by itself, as
// when a redraw or a scroll puts another card there.
const over = (el) => el.dispatchEvent({ type: "pointerover" });
let steps = 0;
// Moves the pointer onto a node, or `still` reports the place it was at.
const move = (f, target, { still = false } = {}) => {
  over(target);
  const e = { target, clientX: still ? steps : ++steps, clientY: 0 };
  for (const fn of f.doc.listeners.pointermove) fn(e);
};
// Focuses a node's link as the keyboard does (shown), or the mouse.
const focusLink = (el, shown = true) => {
  const link = el.querySelector(".card-subject");
  link.matches = (s) => s === ":focus-visible" && shown;
  link.focus();
  link.dispatchEvent({ type: "focusin" });
  return link;
};

test("pointing at a card marks its whole chain, and leaving it marks none", async () => {
  const f = await flow(TWO());
  try {
    assert.equal(f.chain(), null);
    over(f.node(2).querySelector(".tile-key"));
    assert.deepEqual(
      f.chain(),
      ["1", "1>2", "2", "2>3", "2>4", "3", "4"],
      "not 1>3, which passes card 2 by",
    );
    over(f.node(3));
    assert.deepEqual(f.chain(), ["1", "1>2", "1>3", "2", "2>3", "3"]);
    over(f.root.querySelector(".flow-map"));
    assert.equal(f.chain(), null, "between the cards");
    over(f.node(5));
    f.root.dispatchEvent({ type: "pointerleave" });
    assert.equal(f.chain(), null, "off the view");
  } finally {
    f.done();
  }
});

test("keyboard focus marks the chain, a mouse click's focus does not", async () => {
  const f = await flow(TWO());
  try {
    const link = focusLink(f.node(6));
    assert.deepEqual(f.chain(), ["5", "5>6", "6"]);
    move(f, f.node(4));
    assert.deepEqual(
      f.chain(),
      ["1", "1>2", "2", "2>4", "4"],
      "the pointer moved last",
    );
    f.root.dispatchEvent({ type: "pointerleave" });
    assert.deepEqual(f.chain(), ["5", "5>6", "6"]);
    link.dispatchEvent({ type: "focusout" });
    assert.equal(f.chain(), null);
    focusLink(f.node(6), false);
    assert.equal(f.chain(), null);
  } finally {
    f.done();
  }
});

test("a live redraw marks the chain again from the new arrows", async () => {
  for (const hold of [over, focusLink]) {
    const f = await flow(TWO());
    try {
      hold(f.node(6));
      const list = f.api.listCards;
      f.api.listCards = async () => [card(5, { dependsOn: [4] })];
      await f.live([k(5)]);
      assert.deepEqual(f.chain(), [
        "1",
        "1>2",
        "2",
        "2>4",
        "4",
        "4>5",
        "5",
        "5>6",
        "6",
      ]);
      // The card gone, nothing is dimmed for it.
      f.api.listCards = async () => [];
      await f.live([k(6)]);
      assert.equal(f.chain(), null);
      f.api.listCards = list;
      await f.live();
      assert.ok(f.node(6), "it is back");
      assert.equal(f.chain(), null, "and no longer pointed at");
    } finally {
      f.done();
    }
  }
});

test("the finished toggle shows its count and keeps its choice and focus", async () => {
  const f = await flow([
    card(1, { status: "merged" }),
    card(2, { status: "merged", dependsOn: [1] }),
    card(3, { dependsOn: [2], parent: k(7) }),
    card(7, { type: "epic" }),
  ]);
  try {
    const toggle = f.toggle();
    assert.equal(toggle.tag, "button");
    assert.equal(toggle.getAttribute("aria-label"), "Show finished (1)");
    assert.equal(tipOf(toggle), "Show finished (1)");
    assert.equal(toggle.querySelector(".count").textContent, "1");
    assert.equal(toggle.getAttribute("aria-pressed"), "false");
    toggle.focus();
    toggle.click();
    assert.deepEqual(f.nodes(), [1, 2, 3].map(k));
    await f.live([k(3)]);
    assert.ok(f.toggle() === toggle, "the bar stays");
    assert.ok(f.doc.activeElement === toggle);
    assert.equal(toggle.getAttribute("aria-pressed"), "true");
    assert.equal(toggle.getAttribute("aria-label"), "Show finished (1)");
    f.pick(k(7));
    assert.equal(toggle.getAttribute("aria-pressed"), "true");
    assert.deepEqual(f.nodes(), [2, 3].map(k));
    f.pick("");
    toggle.click();
    assert.deepEqual(f.nodes(), [2, 3].map(k));
  } finally {
    f.done();
  }
});

test("with no finished card left out the toggle is off", async () => {
  const f = await flow(TWO());
  try {
    assert.equal(f.toggle().getAttribute("aria-disabled"), "true");
    f.toggle().click();
    assert.equal(f.toggle().getAttribute("aria-pressed"), "false");
  } finally {
    f.done();
  }
});

test("cards with no dependencies sit in a fold that stays as it was left", async () => {
  const f = await flow(
    [...TWO(), card(7), card(8, { parent: k(9) })].concat(
      card(9, { type: "epic" }),
    ),
  );
  try {
    const fold = f.fold();
    const summary = fold.querySelector("summary");
    assert.equal(summary.textContent, "2 cards with no dependencies");
    assert.equal(fold.getAttribute("open"), null, "folded at first");
    const loose = [...fold.querySelectorAll(".flow-node")];
    assert.deepEqual(
      loose.map((el) => el.dataset.key),
      [7, 8].map(k),
    );
    assert.equal(loose[0].style["--x"], undefined);
    over(loose[0]);
    assert.equal(f.chain(), null, "it has no chain");
    fold.open = true;
    fold.querySelector(".flow-loose-nodes").scrollTop = 30;
    summary.focus();
    await f.live([k(7)]);
    assert.ok(f.fold() !== fold, "it was redrawn");
    assert.equal(f.fold().getAttribute("open"), "");
    assert.equal(f.fold().querySelector(".flow-loose-nodes").scrollTop, 30);
    assert.ok(f.doc.activeElement === f.fold().querySelector("summary"));
    f.fold().open = true;
    f.pick(k(9));
    assert.equal(
      f.fold().querySelector("summary").textContent,
      "1 card with no dependencies",
    );
    assert.equal(f.fold().getAttribute("open"), "");
  } finally {
    f.done();
  }
});

test("picking an epic or story narrows the flow in place", async () => {
  const f = await flow(
    [
      ...TWO().map((c) => (c.id === 2 ? { ...c, parent: k(8) } : c)),
      card(7, { type: "epic" }),
      card(8, { type: "story", parent: k(7) }),
      card(9, { type: "epic", status: "closed" }),
    ],
    { query: `repo=${REPO}&type=bug`, workspace: "acme" },
  );
  try {
    const picker = f.picker();
    assert.deepEqual(
      [...picker.querySelectorAll("option")].map((o) => o.textContent),
      ["All cards", "CO-7 · card 7", "CO-8 · card 8"],
    );
    f.root.querySelector(".flow-scroll").scrollLeft = 90;
    picker.focus();
    f.since();
    f.pick(k(7));
    assert.deepEqual(f.went, [
      `#/w/acme/deps?repo=${REPO}&type=bug&parent=${k(7)}`,
    ]);
    assert.deepEqual(f.since(), [], "drawn from the cards held");
    assert.deepEqual(f.nodes(), [1, 2, 3, 4].map(k));
    const outside = [1, 2, 3, 4].filter((id) =>
      f.node(id).classList.contains("flow-outside"),
    );
    assert.deepEqual(outside, [1, 3, 4]);
    assert.equal(f.root.querySelector(".flow-scroll").scrollLeft, 90);
    const options = [...picker.children];
    await f.live([k(2)]);
    assert.ok(f.picker() === picker && f.doc.activeElement === picker);
    assert.equal(picker.value, k(7));
    assert.ok(
      options.every((o, i) => o === picker.children[i]),
      "an open list is left alone",
    );
    f.pick("");
    assert.equal(f.went.at(-1), `#/w/acme/deps?repo=${REPO}&type=bug`);
    assert.equal(f.nodes().length, 6);
  } finally {
    f.done();
  }
});

test("a closed epic in the URL still shows as picked", async () => {
  const f = await flow(
    [...TWO(), card(9, { type: "epic", status: "closed" })],
    { query: `repo=${REPO}&parent=${k(9)}` },
  );
  try {
    assert.equal(f.picker().value, k(9));
    assert.equal(f.picker().children.at(-1).textContent, "CO-9");
  } finally {
    f.done();
  }
});

test("another repository asks for a remount, and its flow ignores the old parent", async () => {
  const OTHER = "A7C04E91";
  const repos = [
    { hash: REPO, name: "cmj/cardout" },
    { hash: OTHER, name: "cmj/other" },
  ];
  const f = await flow([...TWO(), card(7, { type: "epic" })], { repos });
  try {
    const { update } = f.stop;
    assert.equal(update(parse(`#/deps?repo=${OTHER}&parent=${k(7)}`)), false);
    assert.equal(update(parse(`#/deps?repo=${REPO}&parent=${k(7)}`)), true);
  } finally {
    f.done();
  }
  const g = await flow(TWO(), {
    repos,
    query: `repo=${REPO}&parent=CO-${OTHER}-7`,
  });
  try {
    assert.equal(g.picker().value, "");
    assert.equal(g.nodes().length, 6);
  } finally {
    g.done();
  }
});

test("before the first draw a new filter asks for a remount", async () => {
  const { doc, uninstall } = installDom();
  try {
    const api = createFakeApi({
      repos: [{ hash: REPO, name: "cmj/cardout" }],
      cards: [],
    });
    const stop = render(doc.createElement("div"), {
      api,
      route: parse(`#/deps?repo=${REPO}`),
      go() {},
      toast() {},
    });
    assert.equal(stop.update(parse(`#/deps?repo=${REPO}`)), false);
    stop();
    await settle();
  } finally {
    uninstall();
  }
});

test("an empty scope offers Clear filter, which hands focus to the picker", async () => {
  const f = await flow([...TWO(), card(7, { type: "epic" })], {
    query: `repo=${REPO}&parent=${k(7)}`,
  });
  const action = () => f.root.querySelector(".flow-empty button");
  try {
    assert.equal(action().getAttribute("aria-label"), "Clear filter");
    action().focus();
    await f.live([k(2)]);
    assert.ok(f.doc.activeElement === action(), "a live redraw keeps it");
    action().click();
    assert.deepEqual(f.went, [`#/deps?repo=${REPO}`]);
    assert.equal(f.nodes().length, 6);
    assert.ok(f.doc.activeElement === f.picker());
  } finally {
    f.done();
  }
});

test("all finished offers Show finished, for a repository and a scope", async () => {
  const cards = [
    card(1, { status: "merged", parent: k(7) }),
    card(2, { status: "closed", dependsOn: [1], parent: k(7) }),
    card(7, { type: "epic" }),
  ];
  for (const parent of ["", k(7)]) {
    const f = await flow(cards, { query: `repo=${REPO}&parent=${parent}` });
    try {
      const action = f.root.querySelector(".flow-empty button");
      assert.equal(action.getAttribute("aria-label"), "Show finished (2)");
      action.click();
      assert.deepEqual(f.nodes(), [1, 2].map(k));
      assert.equal(f.toggle().getAttribute("aria-pressed"), "true");
      assert.ok(f.doc.activeElement === f.toggle());
      f.toggle().click();
      assert.ok(f.root.querySelector(".flow-empty"));
    } finally {
      f.done();
    }
  }
  const f = await flow([card(1)]);
  try {
    assert.equal(f.root.querySelector(".flow-empty button"), null);
  } finally {
    f.done();
  }
});

test("the latest input marks the chain, over a pointer that rests on a card", async () => {
  const f = await flow(TWO());
  const five = ["5", "5>6", "6"];
  try {
    move(f, f.node(4));
    focusLink(f.node(6));
    assert.deepEqual(f.chain(), five, "focus came last");
    await f.live([k(4)]);
    over(f.node(4));
    move(f, f.node(4), { still: true });
    assert.deepEqual(f.chain(), five, "a redraw under a still pointer");
    over(f.node(1));
    assert.deepEqual(f.chain(), five, "a scroll under a still pointer");
    move(f, f.root.querySelector(".flow-map"));
    over(f.node(1));
    assert.deepEqual(f.chain(), five, "a move between the cards");
    move(f, f.node(4));
    assert.deepEqual(f.chain(), ["1", "1>2", "2", "2>4", "4"]);
    await f.live([k(4)]);
    assert.deepEqual(
      f.chain(),
      ["1", "1>2", "2", "2>4", "4"],
      "focus put back by a redraw is no input",
    );
  } finally {
    f.done();
  }
  assert.deepEqual(f.doc.listeners.pointermove, [], "the listener goes too");
});

test("the card with the keyboard's focus is never dimmed", () => {
  const dimmed = readCss().match(/\.flow-node:not\((.*)\) \{\s*opacity/)[1];
  assert.equal(dimmed, ".on-chain, :has(.card-subject:focus-visible)");
});

test("a live change that takes the focused element away leaves focus in the view", async () => {
  // `cards` with focus on `on`, once a live change made them `next`.
  const after = async (cards, on, next, query) => {
    const f = await flow(cards, query && { query });
    on(f).focus();
    f.api.listCards = async () => next;
    await f.live();
    return f;
  };
  const link = (id) => (f) => f.node(id).querySelector(".card-subject");
  const cards = TWO();
  const summary = (f) => f.fold().querySelector("summary");
  const noLink = cards.map((c) => (c.id === 6 ? card(6) : c));

  let f = await after(cards, link(6), cards.slice(0, 5));
  assert.ok(f.doc.activeElement === f.picker(), "the card is gone");
  f.done();

  f = await after(cards, link(6), noLink);
  assert.ok(f.doc.activeElement === summary(f), "the card is in the fold");
  f.done();

  f = await flow([...cards, card(7)]);
  f.fold().open = true;
  link(6)(f).focus();
  f.api.listCards = async () => noLink;
  await f.live();
  assert.ok(f.doc.activeElement === link(6)(f), "in the open fold");
  f.done();

  f = await after([...cards, card(7)], summary, cards);
  assert.ok(f.doc.activeElement === f.picker(), "the fold is gone");
  f.done();

  const done = [
    card(1, { status: "merged" }),
    card(2, { status: "merged", dependsOn: [1] }),
  ];
  f = await after(
    done,
    (f) => f.root.querySelector(".flow-empty button"),
    cards,
  );
  assert.ok(f.doc.activeElement === f.picker(), "the message is gone");
  f.done();

  f = await after(cards, (f) => f.doc.body, noLink);
  assert.ok(f.doc.activeElement === f.doc.body, "focus elsewhere stays there");
  f.done();
});

test("a live redraw gives a focused scroll box its focus back", async () => {
  const f = await flow([...TWO(), card(7)]);
  try {
    for (const box of [".flow-scroll", ".flow-loose-nodes"]) {
      const was = f.root.querySelector(box);
      was.focus();
      await f.live([k(4)]);
      const now = f.root.querySelector(box);
      assert.ok(now !== was, "it was redrawn");
      assert.ok(f.doc.activeElement === now, box);
    }
  } finally {
    f.done();
  }
});

test("a repository added since the list was read asks for a remount", async () => {
  const f = await flow(TWO());
  try {
    assert.equal(f.stop.update(parse("#/deps?repo=A7C04E91")), false);
    assert.equal(f.stop.update(parse("#/deps")), true);
  } finally {
    f.done();
  }
});
