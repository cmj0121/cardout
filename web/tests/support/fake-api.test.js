// Tests for the fake API's ranks: it places cards as the server's sparse scheme
// does, so a view tested on it sees ranks that are not a dense index.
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
