// Tests for the fake API's ranks and its touched list: it places cards as the
// server's sparse scheme does, so a view tested on it sees ranks that are not a
// dense index, and it lists the cards a write touched as the server does.
import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "./fake-api.js";

const GAP = 65536;
const repo = { hash: "AB12CD34", name: "me/demo" };
const key = (id) => `CO-AB12CD34-${id}`;
const ranks = async (api) =>
  (await api.listCards({ repo: repo.hash })).map((c) => [c.id, c.rank]);

test("the fake API files a card a gap past an end and writes no other rank", async () => {
  const api = createFakeApi({ repos: [repo], cards: [] });
  const file = (place) =>
    api.createCard({ repo: repo.hash, type: "task", subject: "s", place });
  await file("top");
  await file("bottom");
  await file("top");
  await file();
  assert.deepEqual(await ranks(api), [
    [3, -GAP],
    [1, 0],
    [2, GAP],
    [4, 2 * GAP],
  ]);
});

test("the fake API moves one card to the midpoint and respaces an exhausted gap", async () => {
  const api = createFakeApi({ repos: [repo], cards: [] });
  for (let i = 0; i < 4; i++)
    await api.createCard({ repo: repo.hash, type: "task", subject: "s" });
  await api.moveCard(key(4), { before: key(2) });
  await api.moveCard(key(1), { after: key(3) });
  await api.moveCard(key(2), { before: key(4) });
  assert.deepEqual(await ranks(api), [
    [2, GAP / 2 - GAP],
    [4, GAP / 2],
    [3, 2 * GAP],
    [1, 3 * GAP],
  ]);

  // Each move before card 3 halves the gap there and writes one rank alone.
  const gap = (list) => list[2][1] - list[1][1];
  let before = await ranks(api);
  for (let i = 0; gap(before) > 1; i++) {
    assert.ok(i < 40, "the gap never ran out");
    const id = before[1][0] === 4 ? 2 : 4;
    await api.moveCard(key(id), { before: key(3) });
    const after = await ranks(api);
    const kept = (list) => list.filter(([other]) => other !== id);
    assert.deepEqual(kept(after), kept(before));
    assert.equal(after[1][0], id);
    before = after;
  }
  // No whole number is left before card 3: the next move ranks every card again.
  const moved = await api.moveCard(key(1), { before: key(3) });
  assert.deepEqual(
    moved.map((c) => [c.id, c.rank]),
    [before[0][0], before[1][0], 1, 3].map((id, i) => [id, i * GAP]),
  );
});

// A board with every relation the touched list follows: 1 epic > 2 story >
// 3 task, 4 task; 5 story beneath the epic > 6 task; 7 depends on 3; 8 is
// stacked on 3; 9 depends on 7; 10 loose.
function related() {
  const card = (id, type, extra = {}) => ({
    key: key(id),
    repo: repo.hash,
    id,
    type,
    subject: `card ${id}`,
    ...extra,
  });
  return createFakeApi({
    repos: [repo, { hash: "CD34AB12", name: "me/other" }],
    cards: [
      card(1, "epic"),
      card(2, "story", { parent: key(1) }),
      card(3, "task", { parent: key(2) }),
      card(4, "task", { parent: key(2) }),
      card(5, "story", { parent: key(1) }),
      card(6, "task", { parent: key(5) }),
      card(7, "task", { dependsOn: [key(3)] }),
      card(8, "bug", { stackedOn: key(3) }),
      card(9, "task", { dependsOn: [key(7)] }),
      card(10, "task"),
      { ...card(1, "task"), key: "CO-CD34AB12-1", repo: "CD34AB12" },
    ],
  });
}
const ids = async (api, q) =>
  (await api.listCards({ repo: repo.hash, ...q })).map((c) => c.id);

test("the fake API lists the touched cards with what derives from them, as the server", async () => {
  const api = related();
  assert.deepEqual(await ids(api, { touched: key(3) }), [1, 2, 3, 7, 8]);
  assert.deepEqual(await ids(api, { touched: [key(2)] }), [1, 2, 3, 4]);
  assert.deepEqual(await ids(api, { touched: key(1) }), [1, 2, 3, 4, 5, 6]);
  assert.deepEqual(await ids(api, { touched: key(7) }), [7, 9]);
  assert.deepEqual(
    await ids(api, { touched: [key(10), key(6)] }),
    [1, 5, 6, 10],
  );
  assert.deepEqual(
    await ids(api, { touched: [key(99), "CO-CD34AB12-1", "nope"] }),
    [],
  );
  assert.deepEqual(await ids(api, { touched: key(3), type: "bug" }), [8]);
  assert.deepEqual(
    await ids(api, { touched: key(3), status: "queued" }),
    [],
    "ANDed with the other filters",
  );
  assert.equal((await ids(api, { touched: [] })).length, 10, "none: no filter");
  const many = Array.from({ length: 101 }, (_, i) => key(i + 1));
  assert.equal((await ids(api, { touched: many.slice(1) })).length, 10);
  await assert.rejects(api.listCards({ repo: repo.hash, touched: many }), {
    code: "invalid",
  });
});

test("the fake API derives waitingOn from the dependencies that are not done", async () => {
  const api = related();
  const waiting = async (id) =>
    (await api.listCards({ repo: repo.hash })).find((c) => c.id === id)
      .waitingOn;
  assert.deepEqual(await waiting(7), [key(3)]);
  assert.deepEqual(await waiting(10), []);
  api.remote.land(key(3));
  assert.deepEqual(await waiting(7), [], "a merged dependency is done");
  assert.deepEqual(await waiting(9), [key(7)]);
});

test("the fake API derives closedDeps from the dependencies closed before they were done", async () => {
  const api = related();
  const card7 = async () =>
    (await api.listCards({ repo: repo.hash })).find((c) => c.id === 7);
  assert.deepEqual((await card7()).closedDeps, []);
  await api.close(key(3), "not needed");
  assert.deepEqual((await card7()).closedDeps, [key(3)]);
  assert.deepEqual((await card7()).waitingOn, [key(3)], "it still waits on it");

  const landed = related();
  landed.remote.land(key(3));
  await landed.closeMerged(repo.hash);
  const after = (await landed.listCards({ repo: repo.hash })).find(
    (c) => c.id === 7,
  );
  assert.deepEqual(after.closedDeps, [], "closed after it merged is done");
  assert.deepEqual(after.waitingOn, []);
});

test("the fake API's remote writes tell no subscriber until the stream does", async () => {
  const api = related();
  const told = [];
  api.subscribe((info) => told.push(info));
  await api.remote.quiet(() => api.comment(key(3), "from elsewhere"));
  assert.deepEqual(told, []);
  await assert.rejects(
    api.remote.quiet(() => api.comment(key(99), "no such card")),
  );
  await api.comment(key(3), "own");
  assert.deepEqual(told, [undefined], "an own write tells at once");
  api.remote.live({ repos: false, touched: [key(3)] });
  api.remote.live();
  assert.deepEqual(told.slice(1), [
    { repos: false, touched: [key(3)] },
    { repos: false },
  ]);
});
