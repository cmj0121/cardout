// Tests for views/deps.js: the flow's nodes and arrows, what it says when
// there is nothing to draw, and how a live change and the card modal leave its
// scroll and focus, on the fake DOM and API.
import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { settle, tipOf } from "../support/helpers.js";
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
    go: (hash) => went.push(hash),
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
      [...root.querySelectorAll(".flow-node")].map((el) => el.dataset.key),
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
