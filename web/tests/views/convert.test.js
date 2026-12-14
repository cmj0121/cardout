// Tests for views/convert.js: the Convert dialog's modes, its dry run and the
// change it sends.
import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { setLocale } from "../../static/js/lib/i18n.js";
import {
  changeLines,
  convertModes,
  convertTargets,
  modeChoices,
  openConvert,
  relatedKeys,
} from "../../static/js/views/convert.js";

const R = "3F9A1B2C";
const key = (id) => `CO-${R}-${id}`;
const settle = async () => {
  for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0));
};

test("convertModes lists the modes the server allows for each change", () => {
  assert.deepEqual(convertModes("epic", "story"), ["demote", "detach"]);
  assert.deepEqual(convertModes("story", "task"), ["demote", "detach"]);
  assert.deepEqual(convertModes("story", "epic"), [
    "wrap",
    "promote",
    "detach",
  ]);
  assert.deepEqual(convertModes("bug", "story"), ["wrap", "promote", "detach"]);
  assert.deepEqual(convertModes("task", "bug"), []);
  assert.deepEqual(convertModes("bug", "task"), []);
});

test("a card with nothing beneath it is offered no mode", () => {
  const story = { type: "story" };
  assert.deepEqual(modeChoices(story, false, "epic"), []);
  assert.deepEqual(modeChoices(story, true, "task"), ["demote", "detach"]);
  assert.deepEqual(convertTargets(story), ["epic", "task", "bug"]);
});

test("changeLines shows only what differs, and a new card with no from", () => {
  assert.deepEqual(
    changeLines({
      key: key(2),
      fromType: "story",
      toType: "task",
      fromParent: key(1),
      toParent: key(1),
      fromStatus: "queued",
      toStatus: "initial",
    }),
    [
      ["type", "Story", "Task"],
      ["status", "Queued", "Initial"],
    ],
  );
  assert.deepEqual(
    changeLines({
      key: key(3),
      fromType: "task",
      toType: "task",
      fromParent: key(2),
      toParent: null,
      fromStatus: "initial",
      toStatus: "initial",
    }),
    [["parent", "CO-2", "top level"]],
  );
  assert.deepEqual(
    changeLines({
      key: key(9),
      created: true,
      fromType: "",
      toType: "story",
      fromParent: null,
      toParent: key(1),
      fromStatus: "",
      toStatus: "initial",
    }),
    [
      ["type", "—", "Story"],
      ["parent", "—", "CO-1"],
      ["status", "—", "Initial"],
    ],
  );
});

test("relatedKeys finds each full key a refusal names, once", () => {
  assert.deepEqual(
    relatedKeys(
      `cannot convert ${key(1)} while these cards are picked, processing, verifying or merged: ${key(1)}, ${key(3)}`,
    ),
    [key(1), key(3)],
  );
  assert.deepEqual(relatedKeys("bad type nope"), []);
});

// An epic (1) holding a story (2) holding a task (3), and a lone task (4).
function setup(overrides = {}) {
  const { doc, uninstall } = installDom();
  const dialog = doc.createElement("dialog");
  dialog.id = "dialog";
  doc.body.append(dialog);
  const cards = [
    { id: 1, type: "epic", subject: "Epic" },
    { id: 2, type: "story", subject: "Story", parent: key(1) },
    { id: 3, type: "task", subject: "Task", parent: key(2) },
    { id: 4, type: "task", subject: "Lone", status: "queued" },
  ].map((c) => ({ key: key(c.id), repo: R, ...c, ...overrides[c.id] }));
  const api = createFakeApi({
    repos: [{ hash: R, name: "cmj/cardout" }],
    cards,
  });
  const toasts = [];
  const open = async (id, nested, onDone) => {
    const card = await api.getCard(key(id));
    const form = openConvert(dialog, {
      card,
      nested,
      api,
      toast: (...a) => toasts.push(a),
      opener: doc.body,
      fallback: () => doc.body,
      onDone,
    });
    await settle();
    return form;
  };
  return { doc, dialog, api, toasts, open, uninstall };
}

const select = (form, name) => form.querySelector(`select[name=${name}]`);
const options = (el) =>
  el.querySelectorAll("option").map((o) => o.getAttribute("value"));
const submitOf = (form) => form.querySelector("button[type=submit]");
const change = async (el, value) => {
  el.value = value;
  el.dispatchEvent({ type: "change" });
  await settle();
};

test("a lone card offers every other type, no mode, and previews itself", async () => {
  const s = setup();
  try {
    const form = await s.open(4, false);
    assert.equal(s.dialog.open, true);
    assert.deepEqual(options(select(form, "type")), ["epic", "story", "bug"]);
    assert.equal(select(form, "mode").closest(".field").hidden, true);
    const rows = form.querySelectorAll(".convert-change");
    assert.deepEqual(
      rows.map((r) => r.dataset.key),
      [key(4)],
    );
    assert.match(rows[0].textContent, /Type: Task → Epic/);
    assert.match(rows[0].textContent, /Status: Queued → Initial/);
    assert.equal(submitOf(form).disabled, false);
    await change(select(form, "type"), "bug");
    assert.equal(select(form, "mode").closest(".field").hidden, true);
    assert.match(form.textContent, /Type: Task → Bug/);
    assert.doesNotMatch(form.textContent, /Status:/);
    // Dry runs change nothing.
    assert.equal((await s.api.getCard(key(4))).type, "task");
  } finally {
    s.uninstall();
  }
});

test("a card with cards beneath it lists only the modes its new type allows", async () => {
  const s = setup();
  try {
    const form = await s.open(2, true);
    const mode = select(form, "mode");
    assert.equal(select(form, "type").value, "epic");
    assert.equal(mode.closest(".field").hidden, false);
    assert.deepEqual(options(mode), ["wrap", "promote", "detach"]);
    assert.match(form.textContent, /New/, "wrap previews the card it creates");
    await change(select(form, "type"), "task");
    assert.deepEqual(options(mode), ["demote", "detach"]);
    assert.equal(mode.value, "demote");
    await change(mode, "detach");
    const moved = form.querySelector(`[data-key="${key(3)}"]`);
    assert.match(moved.textContent, /Parent: CO-2 → CO-1/);
    await change(select(form, "type"), "bug");
    assert.deepEqual(options(mode), ["demote", "detach"]);
  } finally {
    s.uninstall();
  }
});

test("Convert sends the chosen type and mode, toasts and closes", async () => {
  const s = setup();
  try {
    let done = 0;
    const form = await s.open(2, true, () => done++);
    await change(select(form, "type"), "task");
    await change(select(form, "mode"), "detach");
    form.dispatchEvent({ type: "submit" });
    await settle();
    assert.equal(s.dialog.open, false);
    assert.equal(done, 1);
    assert.deepEqual(s.toasts, [["Converted CO-2 to Task"]]);
    assert.equal((await s.api.getCard(key(2))).type, "task");
    assert.equal((await s.api.getCard(key(3))).parent, key(1));
    const sent = s.api.calls.filter((c) => c.method === "convertCard").at(-1);
    assert.deepEqual(sent.args, [key(2), { type: "task", mode: "detach" }]);
  } finally {
    s.uninstall();
  }
});

test("a refusal shows the server's reason and links the cards it names", async () => {
  const s = setup({ 3: { status: "processing" } });
  try {
    const form = await s.open(2, true);
    const refused = form.querySelector(".convert-refused");
    assert.equal(refused.dataset.code, "forbidden");
    assert.match(refused.textContent, /^Cannot convert CO-3F9A1B2C-2 while/);
    const links = refused.querySelectorAll("a");
    assert.deepEqual(
      links.map((a) => [a.getAttribute("href"), a.textContent]),
      [
        [`#/card/${key(2)}`, "CO-2"],
        [`#/card/${key(3)}`, "CO-3"],
      ],
    );
    assert.equal(submitOf(form).disabled, true, "nothing to convert yet");
    form.dispatchEvent({ type: "submit" });
    await settle();
    assert.equal(
      s.api.calls.filter((c) => c.method === "convertCard").length,
      1,
      "a disabled Convert sends nothing",
    );
    links[1].click();
    assert.equal(s.dialog.open, false);
  } finally {
    s.uninstall();
  }
});

test("a conversion refused on send shows why and keeps the dialog", async () => {
  const s = setup();
  try {
    const form = await s.open(4, false);
    s.api.convertCard = async (_key, { dryRun }) => {
      const { ApiError } = await import("../../static/js/lib/api.js");
      if (!dryRun) throw new ApiError("invalid", `${key(4)} is busy`, 400);
    };
    form.dispatchEvent({ type: "submit" });
    await settle();
    assert.equal(s.dialog.open, true);
    assert.match(form.querySelector(".convert-refused").textContent, /busy/);
    assert.deepEqual(s.toasts, [[`${key(4)} is busy`, "error"]]);
    assert.equal(submitOf(form).disabled, false, "it may be sent again");
  } finally {
    s.uninstall();
  }
});

test("a stale dry run never overwrites a newer one", async () => {
  const s = setup();
  try {
    const form = await s.open(4, false);
    const real = s.api.convertCard;
    let release;
    s.api.convertCard = (k, body) =>
      body.type === "epic"
        ? new Promise((r) => (release = r)).then(() => real(k, body))
        : real(k, body);
    await change(select(form, "type"), "epic");
    await change(select(form, "type"), "bug");
    release();
    await settle();
    assert.match(form.textContent, /Type: Task → Bug/);
  } finally {
    s.uninstall();
  }
});

test("the dialog speaks zh-TW", async () => {
  setLocale("zh-TW");
  const s = setup();
  try {
    const form = await s.open(2, true);
    assert.match(form.textContent, /轉換 CO-2 的類型/);
    assert.match(form.textContent, /包裝：/);
  } finally {
    s.uninstall();
    setLocale("en");
  }
});
