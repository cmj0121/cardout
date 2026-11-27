import { test } from "node:test";
import assert from "node:assert/strict";

import seed from "./seed.js";
import { STATUSES, SCHEMA_VERSION, StoreError, createStore } from "./store.js";

const A = "3F9A1B2C";
const B = "A7C04E91";
const human = { kind: "human", name: "cmj" };

function memoryStorage(initial = {}) {
  const map = new Map(Object.entries(initial));
  return {
    getItem: (k) => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => map.set(k, String(v)),
    removeItem: (k) => map.delete(k),
    map,
  };
}

function setup() {
  const storage = memoryStorage();
  let tick = 0;
  const now = () => `2026-12-01T00:00:${String(tick++).padStart(2, "0")}Z`;
  return { storage, store: createStore({ storage, now }) };
}

const keys = (cards) => cards.map((c) => c.key);
const rejectsWith = (promise, code) =>
  assert.rejects(
    promise,
    (err) => err instanceof StoreError && err.code === code,
  );

test("seed covers every status, both repos, picks and history", () => {
  assert.deepEqual(
    seed.repos.map((r) => r.name),
    ["cmj/cardout", "cmj/wisdom"],
  );
  for (const s of STATUSES)
    assert.ok(
      seed.cards.some((c) => c.status === s),
      `status ${s} missing`,
    );
  for (const t of ["epic", "story", "task", "bug"])
    assert.ok(
      seed.cards.some((c) => c.type === t),
      `type ${t} missing`,
    );
  assert.ok(
    seed.cards.some((c) => c.pick && c.activity.some((a) => a.kind === "pick")),
  );
  for (const repo of seed.repos) {
    const ids = seed.cards.filter((c) => c.repo === repo.hash).map((c) => c.id);
    assert.equal(repo.nextId, Math.max(...ids) + 1);
  }
  for (const c of seed.cards) {
    assert.match(c.key, /^CO-[0-9A-F]{8}-\d+$/);
    if (c.parent)
      assert.equal(seed.cards.find((p) => p.key === c.parent).repo, c.repo);
  }
});

test("store methods return promises and never mutate the seed", async () => {
  const { store } = setup();
  const p = store.listRepos();
  assert.ok(p instanceof Promise);
  await store.createCard({ repo: A, type: "task", subject: "x" }, human);
  assert.equal(seed.repos[0].nextId, 12);
  assert.equal(seed.cards.length, 17);
});

test("createCard numbers keys per repo and places top or bottom", async () => {
  const { store } = setup();
  const bottom = await store.createCard(
    { repo: A, type: "task", subject: "  Add CSV button  " },
    human,
  );
  assert.equal(bottom.key, `CO-${A}-12`);
  assert.equal(bottom.subject, "Add CSV button");
  assert.equal(bottom.status, "initial");
  assert.equal(bottom.activity[0].kind, "created");
  const top = await store.createCard(
    { repo: A, type: "bug", subject: "Top bug", place: "top" },
    human,
  );
  assert.equal(top.key, `CO-${A}-13`);
  const other = await store.createCard(
    { repo: B, type: "task", subject: "B" },
    human,
  );
  assert.equal(other.key, `CO-${B}-7`);

  const list = await store.listCards({ repo: A });
  assert.equal(list[0].key, top.key);
  assert.equal(list.at(-1).key, bottom.key);
  assert.deepEqual(
    list.map((c) => c.rank),
    list.map((_, i) => i),
  );
});

test("createCard validates input", async () => {
  const { store } = setup();
  await rejectsWith(
    store.createCard({ repo: A, type: "task", subject: "  " }, human),
    "invalid",
  );
  await rejectsWith(
    store.createCard({ repo: A, type: "chore", subject: "x" }, human),
    "invalid",
  );
  await rejectsWith(
    store.createCard(
      { repo: A, type: "task", subject: "x", place: "middle" },
      human,
    ),
    "invalid",
  );
  await rejectsWith(
    store.createCard({ repo: "00000000", type: "task", subject: "x" }, human),
    "invalid",
  );
  await rejectsWith(
    store.createCard(
      { repo: A, type: "task", subject: "x", parent: `CO-${A}-99` },
      human,
    ),
    "not_found",
  );
  await rejectsWith(
    store.createCard(
      { repo: A, type: "task", subject: "x", parent: `CO-${B}-1` },
      human,
    ),
    "cross_repo",
  );
  assert.equal((await store.listRepos())[0].nextId, 12);
});

test("moveCard reorders across parents and leaves the other repo untouched", async () => {
  const { store } = setup();
  const beforeB = keys(await store.listCards({ repo: B }));
  // CO-…-7 (parent 6) dragged before CO-…-3 (parent 2)
  const list = await store.moveCard(
    `CO-${A}-7`,
    { before: `CO-${A}-3` },
    human,
  );
  const order = keys(list);
  assert.equal(order.indexOf(`CO-${A}-7`) + 1, order.indexOf(`CO-${A}-3`));
  assert.deepEqual(
    list.map((c) => c.rank),
    list.map((_, i) => i),
  );
  assert.deepEqual(keys(await store.listCards({ repo: A })), order);
  assert.equal(
    (await store.getCard(`CO-${A}-7`)).activity.at(-1).kind,
    "reorder",
  );

  const after = keys(
    await store.moveCard(`CO-${A}-1`, { after: `CO-${A}-11` }, human),
  );
  assert.equal(after.at(-1), `CO-${A}-1`);
  assert.deepEqual(keys(await store.listCards({ repo: B })), beforeB);
});

test("moveCard rejects bad targets", async () => {
  const { store } = setup();
  await rejectsWith(
    store.moveCard(`CO-${A}-1`, { before: `CO-${B}-1` }, human),
    "cross_repo",
  );
  await rejectsWith(store.moveCard(`CO-${A}-1`, {}, human), "invalid");
  await rejectsWith(
    store.moveCard(
      `CO-${A}-1`,
      { before: `CO-${A}-2`, after: `CO-${A}-3` },
      human,
    ),
    "invalid",
  );
  await rejectsWith(
    store.moveCard(`CO-${A}-1`, { before: `CO-${A}-1` }, human),
    "invalid",
  );
  await rejectsWith(
    store.moveCard(`CO-${A}-1`, { before: `CO-${A}-99` }, human),
    "not_found",
  );
});

test("listCards filters by status and type in rank order; counts per status", async () => {
  const { store } = setup();
  const merged = await store.listCards({ repo: A, status: "merged" });
  assert.deepEqual(keys(merged), [`CO-${A}-6`, `CO-${A}-7`]);
  const mixed = await store.listCards({
    repo: A,
    status: ["blocked", "initial"],
    type: ["bug"],
  });
  assert.deepEqual(keys(mixed), [`CO-${A}-5`, `CO-${A}-10`]);
  assert.deepEqual(keys(await store.listCards({ repo: A, type: "epic" })), [
    `CO-${A}-1`,
  ]);
  await rejectsWith(store.listCards({}), "invalid");

  const counts = await store.counts({ repo: A });
  assert.deepEqual(Object.keys(counts), STATUSES);
  assert.equal(counts.merged, 2);
  assert.equal(counts.blocked, 1);
  assert.equal(
    Object.values(counts).reduce((a, b) => a + b),
    seed.cards.filter((c) => c.repo === A).length,
  );
});

test("getTree nests descendants by rank; getAncestors is root first", async () => {
  const { store } = setup();
  const tree = await store.getTree(`CO-${A}-1`);
  assert.deepEqual(
    tree.children.map((n) => n.card.key),
    [`CO-${A}-2`, `CO-${A}-6`, `CO-${A}-9`],
  );
  assert.deepEqual(
    tree.children[0].children.map((n) => n.card.key),
    [`CO-${A}-3`, `CO-${A}-4`, `CO-${A}-5`],
  );
  await store.moveCard(`CO-${A}-5`, { before: `CO-${A}-3` }, human);
  const story = await store.getTree(`CO-${A}-2`);
  assert.deepEqual(
    story.children.map((n) => n.card.key),
    [`CO-${A}-5`, `CO-${A}-3`, `CO-${A}-4`],
  );

  assert.deepEqual(keys(await store.getAncestors(`CO-${A}-3`)), [
    `CO-${A}-1`,
    `CO-${A}-2`,
  ]);
  assert.deepEqual(await store.getAncestors(`CO-${A}-1`), []);
  assert.equal(await store.getCard(`CO-${A}-99`), null);
  await rejectsWith(store.getTree(`CO-${A}-99`), "not_found");
});

test("close is allowed for any non-merged, non-closed card and clears the pick", async () => {
  const { store } = setup();
  const card = await store.close(`CO-${A}-3`, "Superseded by PR #20", human);
  assert.equal(card.status, "closed");
  assert.equal(card.pick, null);
  assert.deepEqual(
    {
      kind: card.activity.at(-1).kind,
      from: card.activity.at(-1).from,
      to: card.activity.at(-1).to,
    },
    { kind: "close", from: "verifying", to: "closed" },
  );
  await rejectsWith(store.close(`CO-${A}-6`, "no", human), "forbidden");
  await rejectsWith(store.close(`CO-${A}-8`, "no", human), "forbidden");
  await rejectsWith(store.close(`CO-${A}-4`, " ", human), "invalid");
});

test("unblock moves a blocked card to any status except merged or blocked", async () => {
  const { store } = setup();
  await rejectsWith(
    store.unblock(`CO-${A}-5`, "merged", "x", human),
    "invalid",
  );
  await rejectsWith(
    store.unblock(`CO-${A}-5`, "blocked", "x", human),
    "invalid",
  );
  await rejectsWith(
    store.unblock(`CO-${A}-5`, "planning", "", human),
    "invalid",
  );
  await rejectsWith(
    store.unblock(`CO-${A}-4`, "planning", "x", human),
    "forbidden",
  );
  const card = await store.unblock(
    `CO-${A}-5`,
    "planning",
    "Only #/ paths are allowed",
    human,
  );
  assert.equal(card.status, "planning");
  assert.equal(card.activity.at(-1).from, "blocked");
  assert.equal(card.activity.at(-1).actor.kind, "human");
});

test("comment requires text and appends activity", async () => {
  const { store } = setup();
  const card = await store.comment(`CO-${A}-9`, "Use RFC 4180 quoting", human);
  assert.equal(card.activity.at(-1).kind, "comment");
  assert.equal(card.updatedAt, card.activity.at(-1).at);
  await rejectsWith(store.comment(`CO-${A}-9`, "", human), "invalid");
});

test("data persists across stores; version mismatch and bad JSON reseed", async () => {
  const { storage, store } = setup();
  await store.close(`CO-${A}-9`, "Not needed", human);
  const again = createStore({ storage });
  assert.equal((await again.getCard(`CO-${A}-9`)).status, "closed");

  storage.setItem("cardout.mock.version", String(SCHEMA_VERSION + 1));
  const bumped = createStore({ storage });
  assert.equal((await bumped.getCard(`CO-${A}-9`)).status, "initial");
  assert.equal(storage.getItem("cardout.mock.version"), String(SCHEMA_VERSION));

  storage.setItem("cardout.mock.data", "{not json");
  const broken = createStore({ storage });
  assert.equal((await broken.listCards({ repo: A })).length, 11);
});

test("reset restores seed but keeps the session; subscribe fires on mutations", async () => {
  const { store } = setup();
  let calls = 0;
  const off = store.subscribe(() => calls++);
  const session = {
    provider: "github",
    user: { login: "octo", name: "Octo", initials: "OC", hue: 200 },
    signedInAt: "2026-12-01T00:00:00Z",
  };
  await store.setSession(session);
  await store.createCard({ repo: A, type: "task", subject: "temp" }, human);
  await store.reset();
  assert.equal(calls, 3);
  assert.equal(await store.getCard(`CO-${A}-12`), null);
  assert.equal((await store.listRepos())[0].nextId, 12);
  assert.deepEqual(await store.getSession(), session);

  off();
  await store.setSession(null);
  assert.equal(calls, 3);
  assert.equal(await store.getSession(), null);
});

test("createCard rejects non-text summary and ac", async () => {
  const { store } = setup();
  const base = { repo: A, type: "task", subject: "x" };
  await rejectsWith(
    store.createCard({ ...base, summary: 42 }, human),
    "invalid",
  );
  await rejectsWith(store.createCard({ ...base, ac: "one" }, human), "invalid");
  await rejectsWith(
    store.createCard({ ...base, ac: ["ok", 1] }, human),
    "invalid",
  );
  const card = await store.createCard(
    { ...base, summary: "s", ac: ["a"] },
    human,
  );
  assert.deepEqual([card.summary, card.ac], ["s", ["a"]]);
});

test("a failed write leaves memory at the last persisted state", async () => {
  const { storage, store } = setup();
  const setItem = storage.setItem;
  storage.setItem = () => {
    throw new Error("QuotaExceededError");
  };
  await assert.rejects(
    store.createCard({ repo: A, type: "task", subject: "x" }, human),
    /QuotaExceededError/,
  );
  await assert.rejects(
    store.close(`CO-${A}-9`, "x", human),
    /QuotaExceededError/,
  );
  storage.setItem = setItem;
  assert.equal((await store.listRepos())[0].nextId, 12);
  assert.equal((await store.listCards({ repo: A })).length, 11);
  assert.equal((await store.getCard(`CO-${A}-9`)).status, "initial");
  const card = await store.createCard(
    { repo: A, type: "task", subject: "y" },
    human,
  );
  assert.equal(card.key, `CO-${A}-12`);
});

test("setSession with undefined clears the session", async () => {
  const { storage, store } = setup();
  await store.setSession({
    provider: "github",
    user: { login: "o" },
    signedInAt: "t",
  });
  await store.setSession(undefined);
  assert.equal(storage.getItem("cardout.mock.session"), null);
  assert.equal(await store.getSession(), null);
});

test("structurally invalid cards are treated as drift and reseed", async () => {
  const cases = [
    (d) => {
      d.cards[0].activity.push({
        at: "t",
        actor: human,
        kind: "status",
        text: "x",
        from: "initial",
        to: "bogus",
      });
    },
    (d) => {
      d.cards[0].status = "nope";
    },
    (d) => {
      delete d.cards[0].subject;
    },
    (d) => {
      d.cards[0].activity = [{}];
    },
    (d) => {
      d.cards.push(null);
    },
  ];
  for (const corrupt of cases) {
    const { storage, store } = setup();
    await store.close(`CO-${A}-9`, "Not needed", human);
    const data = JSON.parse(storage.getItem("cardout.mock.data"));
    corrupt(data);
    storage.setItem("cardout.mock.data", JSON.stringify(data));
    const again = createStore({ storage });
    assert.equal((await again.getCard(`CO-${A}-9`)).status, "initial");
    assert.deepEqual(JSON.parse(storage.getItem("cardout.mock.data")), seed);
  }
});

test("getSession signs out on a malformed session", async () => {
  const good = {
    provider: "github",
    user: { login: "octo", name: "Octo", initials: "OC", hue: 200 },
    signedInAt: "2026-12-01T00:00:00Z",
  };
  const bad = [
    "{}",
    "null",
    "42",
    '"x"',
    "{not json",
    JSON.stringify({ ...good, user: null }),
    JSON.stringify({ ...good, user: { ...good.user, login: 7 } }),
    JSON.stringify({ ...good, user: { ...good.user, login: "" } }),
    JSON.stringify({ ...good, user: { ...good.user, initials: undefined } }),
    JSON.stringify({ ...good, user: { ...good.user, hue: "200" } }),
  ];
  for (const raw of bad) {
    const storage = memoryStorage({ "cardout.mock.session": raw });
    const store = createStore({ storage });
    assert.equal(await store.getSession(), null, raw);
    assert.equal(storage.getItem("cardout.mock.session"), null, raw);
  }
  const storage = memoryStorage({
    "cardout.mock.session": JSON.stringify(good),
  });
  assert.deepEqual(await createStore({ storage }).getSession(), good);
});
