// Tests for views/batch.js: picking blocked cards for a batch, running it once
// and recording each card's result.
import { test } from "node:test";
import assert from "node:assert/strict";

import { installDom } from "../support/fake-dom.js";
import { ownText, tipOf } from "../support/helpers.js";
import { setLocale } from "../../static/js/lib/i18n.js";
import { batchResults, createBatch } from "../../static/js/views/batch.js";

const card = (repo, id) => ({ key: `CO-${repo}-${id}`, repo, id });
const A = "AAAA1111";
const B = "BBBB2222";
const picked = (batch) => [...batch.state.keys].sort();

test("picks stay within one repository and one group", () => {
  const batch = createBatch();
  batch.toggle(card(A, 1), "limit", true);
  batch.toggle(card(A, 2), "limit", true);
  assert.deepEqual(picked(batch), [`CO-${A}-1`, `CO-${A}-2`]);
  assert.equal(batch.count("limit"), 2);
  assert.equal(batch.count("decision"), 0);

  batch.toggle(card(A, 3), "decision", true);
  assert.deepEqual(picked(batch), [`CO-${A}-3`], "another group clears");
  assert.equal(batch.state.group, "decision");

  batch.toggle(card(B, 4), "decision", true);
  assert.deepEqual(picked(batch), [`CO-${B}-4`], "another repo clears");
  assert.equal(batch.state.repo, B);

  batch.toggle(card(B, 4), "decision", false);
  assert.deepEqual(picked(batch), []);
  assert.equal(batch.state.repo, null);
  assert.equal(batch.state.group, null);
});

test("select all takes the group's cards of one repository; clear drops all", () => {
  const batch = createBatch();
  const cards = [card(A, 1), card(B, 2), card(A, 3)];
  batch.selectAll(cards, "limit");
  assert.deepEqual(picked(batch), [`CO-${A}-1`, `CO-${A}-3`]);

  batch.toggle(card(B, 2), "limit", true);
  batch.selectAll(cards, "limit");
  assert.deepEqual(picked(batch), [`CO-${B}-2`], "keeps the picked repo");

  batch.selectAll([card(A, 9)], "decision");
  assert.deepEqual(picked(batch), [`CO-${A}-9`], "another group starts over");

  batch.selectAll([], "limit");
  assert.deepEqual(
    picked(batch),
    [`CO-${A}-9`],
    "nothing to pick changes nothing",
  );

  batch.clear();
  assert.deepEqual(picked(batch), []);
  assert.equal(batch.state.group, null);
});

test("prune drops picks no longer on the page", () => {
  const batch = createBatch();
  batch.selectAll([card(A, 1), card(A, 2)], "limit");
  batch.prune([card(A, 2), card(B, 1)]);
  assert.deepEqual(picked(batch), [`CO-${A}-2`]);
  batch.prune([]);
  assert.equal(batch.state.group, null);
});

test("run calls the action on each pick in turn; failures keep their pick", async () => {
  const batch = createBatch();
  const cards = [card(A, 1), card(A, 2), card(A, 3), card(A, 4)];
  batch.selectAll(cards.slice(0, 3), "limit");
  const order = [];
  let active = 0;
  const list = await batch.run(cards, async (c) => {
    assert.equal(active++, 0, "one card at a time");
    await new Promise((resolve) => setTimeout(resolve, 0));
    active--;
    order.push(c.id);
    if (c.id === 2) throw new Error("card is not blocked");
  });
  assert.deepEqual(
    order,
    [1, 2, 3],
    "only the picks, a failure does not stop it",
  );
  assert.deepEqual(
    list.map((r) => [r.card.id, r.ok, r.error]),
    [
      [1, true, null],
      [2, false, "card is not blocked"],
      [3, true, null],
    ],
  );
  assert.deepEqual(picked(batch), [`CO-${A}-2`]);
  assert.equal(batch.state.group, "limit");
  assert.deepEqual(batch.state.results, {
    group: "limit",
    action: null,
    list,
  });
  batch.dismiss();
  assert.equal(batch.state.results, null);
});

test("a run refuses a second run and every pick change while it goes", async () => {
  const batch = createBatch();
  batch.selectAll([card(A, 1)], "limit");
  let finish;
  const first = batch.run([card(A, 1)], () => new Promise((r) => (finish = r)));
  assert.equal(batch.state.running, true);
  assert.equal(await batch.run([card(A, 1)], () => {}), null);
  batch.toggle(card(A, 2), "limit", true);
  batch.selectAll([card(B, 1)], "decision");
  batch.clear();
  batch.prune([]);
  assert.deepEqual(picked(batch), [`CO-${A}-1`]);
  finish();
  const list = await first;
  assert.equal(list.length, 1);
  assert.equal(batch.state.running, false);
  assert.deepEqual(picked(batch), []);
});

test("a run keeps each card's returned value and names its action", async () => {
  const batch = createBatch();
  batch.selectAll([card(A, 1), card(A, 2)], "decision");
  const list = await batch.run(
    [card(A, 1), card(A, 2)],
    (c) => {
      if (c.id === 2) throw new Error("gone");
      return { key: c.key, stackedBlocked: [`CO-${A}-9`] };
    },
    "close",
  );
  assert.deepEqual(
    list.map((r) => r.value),
    [{ key: `CO-${A}-1`, stackedBlocked: [`CO-${A}-9`] }, null],
  );
  assert.equal(batch.state.results.action, "close");
});

test("a thrown non-Error still reads as its reason", async () => {
  const batch = createBatch();
  batch.toggle(card(A, 1), "limit", true);
  const [r] = await batch.run([card(A, 1)], () => {
    throw "nope";
  });
  assert.equal(r.error, "nope");
});

test("the results list names each card, its outcome and why it failed", () => {
  const { uninstall } = installDom();
  try {
    let dismissed = 0;
    const el = batchResults(
      [
        { card: card(A, 1), ok: true, error: null },
        { card: card(A, 2), ok: false, error: "card is not blocked" },
      ],
      { onDismiss: () => dismissed++ },
    );
    assert.equal(el.getAttribute("role"), "status");
    assert.equal(
      el
        .querySelector(".batch-summary")
        .textContent.startsWith("1 done, 1 failed"),
      true,
    );
    const rows = [...el.querySelectorAll(".batch-result")];
    assert.deepEqual(
      rows.map((r) => [r.dataset.key, r.dataset.ok]),
      [
        [`CO-${A}-1`, "true"],
        [`CO-${A}-2`, "false"],
      ],
    );
    assert.equal(ownText(rows[0].querySelector(".tile-key")), "CO-1");
    assert.equal(tipOf(rows[0].querySelector(".tile-key")), `CO-${A}-1`);
    assert.equal(rows[0].querySelector(".batch-outcome").textContent, "Done");
    assert.equal(rows[0].querySelector(".batch-reason"), null);
    assert.equal(rows[1].querySelector(".batch-outcome").textContent, "Failed");
    assert.equal(
      rows[1].querySelector(".batch-reason").textContent,
      "Card is not blocked",
    );
    el.querySelector(".batch-dismiss").click();
    assert.equal(dismissed, 1);

    const more = batchResults([{ card: card(A, 1), ok: true, error: null }], {
      extra: [document.createElement("aside")],
    });
    assert.ok(more.querySelector("aside"));

    setLocale("zh-TW");
    try {
      const zh = batchResults([{ card: card(A, 3), ok: false, error: "boom" }]);
      assert.equal(
        zh.querySelector(".batch-summary").textContent,
        "0 張完成，1 張失敗",
      );
      assert.equal(zh.querySelector(".batch-outcome").textContent, "失敗");
      assert.equal(zh.querySelector(".batch-dismiss"), null);
    } finally {
      setLocale("en");
    }
  } finally {
    uninstall();
  }
});

test("record shows one card's outcome as a run's results, never during a run", async () => {
  const batch = createBatch();
  const one = [{ card: card(A, 1), ok: true, error: null, value: {} }];
  batch.record("limit", "close", one);
  assert.deepEqual(batch.state.results, {
    group: "limit",
    action: "close",
    list: one,
  });
  assert.equal(batch.state.running, false);
  batch.toggle(card(A, 2), "limit", true);
  let finish;
  const run = batch.run([card(A, 2)], () => new Promise((r) => (finish = r)));
  batch.record("decision", "close", one);
  finish();
  await run;
  assert.equal(batch.state.results.group, "limit", "the run's results win");
  assert.equal(batch.state.results.list[0].card.key, `CO-${A}-2`);
});
