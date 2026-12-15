// Tests for views/file-proposal.js: the File proposed cards dialog, from the
// proposal's editors to the cards it files.
import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { setLocale } from "../../static/js/lib/i18n.js";
import {
  acList,
  acText,
  countCards,
  openFileProposal,
  proposalButton,
} from "../../static/js/views/file-proposal.js";
import { settleAll as settle } from "../support/helpers.js";

const R = "3F9A1B2C";
const key = (id) => `CO-${R}-${id}`;

const roots = () => [
  {
    type: "task",
    subject: "First",
    summary: "One",
    ac: ["a?", "b?"],
    depends_on: [],
    children: [],
  },
  {
    type: "task",
    subject: "Second",
    summary: "",
    ac: [],
    depends_on: [key(9)],
    children: [],
  },
];

// A blocked story (1) beneath an epic (2), and a task (9) one may wait on.
function setup(proposed = roots()) {
  const { doc, uninstall } = installDom();
  const dialog = doc.createElement("dialog");
  dialog.id = "dialog";
  doc.body.append(dialog);
  const api = createFakeApi({
    repos: [{ hash: R, name: "cmj/cardout" }],
    cards: [
      { id: 2, type: "epic", subject: "Epic" },
      {
        id: 1,
        type: "story",
        subject: "Story",
        parent: key(2),
        status: "blocked",
      },
      { id: 9, type: "task", subject: "Dep", parent: key(1) },
    ].map((c) => ({ key: key(c.id), repo: R, ...c })),
  });
  const toasts = [];
  let refreshed = 0;
  const card = { key: key(1), repo: R, type: "story", status: "blocked" };
  const form = openFileProposal(dialog, {
    card,
    roots: proposed,
    api,
    toast: (...a) => toasts.push(a),
    opener: doc.body,
    fallback: () => doc.body,
    refresh: () => refreshed++,
  });
  return {
    doc,
    dialog,
    api,
    toasts,
    form,
    refreshed: () => refreshed,
    uninstall,
  };
}

const picks = (form) => form.querySelectorAll(".proposal-pick");
const submitOf = (form) => form.querySelector("button[type=submit]");
const toggle = (box, on) => {
  box.checked = on;
  box.dispatchEvent({ type: "change" });
};
const sent = (api) => api.calls.filter((c) => c.method === "fileTrees");

test("acText and acList turn AC into lines and back, blanks dropped", () => {
  assert.equal(acText(["a", "b"]), "a\nb");
  assert.deepEqual(acList(" a \n\n b\n"), ["a", "b"]);
  assert.equal(
    countCards([{ children: [{}, { children: [{}] }] }, { children: [] }]),
    5,
  );
});

test("the dialog lists every proposal picked and queue unchecked", () => {
  const s = setup();
  try {
    assert.equal(s.dialog.open, true);
    assert.match(s.form.textContent, /File the cards CO-1 proposes/);
    assert.deepEqual(
      picks(s.form).map((b) => b.checked),
      [true, true],
    );
    assert.equal(s.form.querySelector(".proposal-queue").checked, false);
    assert.equal(s.form.querySelector("[name=proposal-0-ac]").value, "a?\nb?");
    assert.equal(submitOf(s.form).getAttribute("aria-label"), "File 2 cards");
    assert.equal(s.doc.activeElement, picks(s.form)[0]);
  } finally {
    s.uninstall();
  }
});

test("filing sends the picked, edited cards at once, unqueued", async () => {
  const s = setup();
  try {
    s.form.querySelector("[name=proposal-0-subject]").value = " Edited ";
    s.form.querySelector("[name=proposal-0-ac]").value = "only?\n";
    toggle(picks(s.form)[1], false);
    assert.equal(submitOf(s.form).getAttribute("aria-label"), "File 1 card");
    assert.equal(
      s.form.querySelector('[data-path="1"]').classList.contains("is-off"),
      true,
    );
    s.form.dispatchEvent({ type: "submit" });
    await settle();
    const calls = sent(s.api);
    assert.equal(calls.length, 1);
    assert.deepEqual(calls[0].args, [
      key(1),
      {
        roots: [
          { type: "task", subject: "Edited", summary: "One", ac: ["only?"] },
        ],
        queue: false,
      },
    ]);
    assert.equal(s.dialog.open, false);
    assert.deepEqual(s.toasts, [["Filed 1 card beneath CO-1"]]);
    const filed = (await s.api.getTree(key(1))).children.at(-1).card;
    assert.equal(filed.subject, "Edited");
    assert.equal(filed.status, "initial");
  } finally {
    s.uninstall();
  }
});

test("queue after filing sends queue and keeps depends_on", async () => {
  const s = setup();
  try {
    const queue = s.form.querySelector(".proposal-queue");
    queue.checked = true;
    s.form.dispatchEvent({ type: "submit" });
    await settle();
    const [call] = sent(s.api);
    assert.equal(call.args[1].queue, true);
    assert.deepEqual(call.args[1].roots[1].depends_on, [key(9)]);
    assert.deepEqual(s.toasts, [["Filed and queued 2 cards beneath CO-1"]]);
    const kids = (await s.api.getTree(key(1))).children.slice(-2);
    assert.deepEqual(
      kids.map((k) => k.card.status),
      ["queued", "queued"],
    );
  } finally {
    s.uninstall();
  }
});

test("an unpicked goal leaves its children out; nested ones are edited too", async () => {
  const s = setup([
    {
      type: "story",
      subject: "S1",
      summary: "",
      ac: [],
      depends_on: [],
      children: [
        {
          type: "task",
          subject: "T1",
          summary: "",
          ac: [],
          depends_on: [],
          children: [],
        },
      ],
    },
    {
      type: "story",
      subject: "S2",
      summary: "",
      ac: [],
      depends_on: [],
      children: [
        {
          type: "task",
          subject: "T2",
          summary: "",
          ac: [],
          depends_on: [],
          children: [],
        },
      ],
    },
  ]);
  try {
    assert.equal(submitOf(s.form).getAttribute("aria-label"), "File 4 cards");
    toggle(picks(s.form)[0], false);
    assert.equal(submitOf(s.form).getAttribute("aria-label"), "File 2 cards");
    s.form.querySelector("[name=proposal-1-0-subject]").value = "T2 edited";
    toggle(picks(s.form).at(-1), false);
    assert.equal(submitOf(s.form).getAttribute("aria-label"), "File 1 card");
    toggle(picks(s.form).at(-1), true);
    s.form.dispatchEvent({ type: "submit" });
    await settle();
    assert.deepEqual(sent(s.api)[0].args[1].roots, [
      {
        type: "story",
        subject: "S2",
        summary: "",
        ac: [],
        children: [{ type: "task", subject: "T2 edited", summary: "", ac: [] }],
      },
    ]);
  } finally {
    s.uninstall();
  }
});

test("nothing picked or a blank subject sends nothing", async () => {
  const s = setup();
  try {
    for (const b of picks(s.form)) toggle(b, false);
    assert.equal(submitOf(s.form).disabled, true);
    s.form.dispatchEvent({ type: "submit" });
    await settle();
    toggle(picks(s.form)[0], true);
    s.form.querySelector("[name=proposal-0-subject]").value = "  ";
    s.form.dispatchEvent({ type: "submit" });
    await settle();
    assert.equal(sent(s.api).length, 0);
    assert.match(
      s.form.querySelector(".form-error").textContent,
      /needs a subject/,
    );
    submitOf(s.form).disabled = false;
    toggle(picks(s.form)[0], false);
    submitOf(s.form).disabled = false;
    s.form.dispatchEvent({ type: "submit" });
    await settle();
    assert.match(
      s.form.querySelector(".form-error").textContent,
      /at least one/,
    );
    assert.equal(sent(s.api).length, 0);
  } finally {
    s.uninstall();
  }
});

test("a refusal shows why, keeps the dialog and refreshes the card", async () => {
  const s = setup([
    {
      type: "epic",
      subject: "Wrong level",
      summary: "",
      ac: [],
      depends_on: [],
      children: [],
    },
  ]);
  try {
    const { ApiError } = await import("../../static/js/lib/api.js");
    s.api.fileTrees = async () => {
      throw new ApiError("invalid", "an epic cannot sit beneath a story", 400);
    };
    s.form.dispatchEvent({ type: "submit" });
    await settle();
    assert.equal(s.dialog.open, true);
    assert.equal(
      s.form.querySelector(".form-error").textContent,
      "An epic cannot sit beneath a story",
    );
    assert.deepEqual(s.toasts, [
      ["An epic cannot sit beneath a story", "error"],
    ]);
    assert.equal(s.refreshed(), 1);
    assert.equal(submitOf(s.form).disabled, false, "it may be sent again");
  } finally {
    s.uninstall();
  }
});

test("a dep the server cannot resolve is listed and blocks filing", async () => {
  const proposed = roots();
  proposed[1].depends_on = ["<T1>"];
  const s = setup(proposed);
  try {
    const deps = s.form.querySelector(".proposal-deps");
    assert.match(deps.textContent, /Second waits on <T1>/);
    assert.match(deps.textContent, /Unblock or re-queue the goal/);
    assert.equal(submitOf(s.form).disabled, true);
    toggle(picks(s.form)[1], false);
    assert.equal(submitOf(s.form).disabled, true, "still blocked");
    s.form.dispatchEvent({ type: "submit" });
    await settle();
    assert.equal(sent(s.api).length, 0);
  } finally {
    s.uninstall();
  }
});

test("refs and routine go through when every dep resolves", async () => {
  const proposed = roots();
  proposed[0].ref = "t1";
  proposed[0].routine = true;
  proposed[1].depends_on = ["t1", key(9)];
  const s = setup(proposed);
  try {
    assert.equal(s.form.querySelector(".proposal-deps"), null);
    assert.equal(submitOf(s.form).disabled, false);
    s.form.dispatchEvent({ type: "submit" });
    await settle();
    const [first, second] = sent(s.api)[0].args[1].roots;
    assert.equal(first.ref, "t1");
    assert.equal(first.routine, true);
    assert.deepEqual(second.depends_on, ["t1", key(9)]);
  } finally {
    s.uninstall();
  }
});

test("agent, model, ref, routine and deps show before they are filed", async () => {
  const proposed = roots();
  proposed[0].for_agent = "secret-agent";
  proposed[0].model = "opus";
  proposed[0].ref = "t1";
  proposed[0].routine = true;
  proposed[1].depends_on = ["t1", key(9)];
  const s = setup(proposed);
  try {
    const [first, second] = s.form.querySelectorAll(".proposal-fields");
    const rows = (dl) =>
      dl
        .querySelectorAll("div")
        .map((d) => [
          d.querySelector("dt").textContent,
          d.querySelector("dd").textContent,
        ]);
    assert.deepEqual(rows(first), [
      ["Agent", "secret-agent"],
      ["Model", "opus"],
      ["Ref", "t1"],
      ["Routine", "Routine task: starts over from initial after each round"],
    ]);
    assert.deepEqual(rows(second), [["Depends on", `t1, ${key(9)}`]]);
    s.form.dispatchEvent({ type: "submit" });
    await settle();
    const [a, b] = sent(s.api)[0].args[1].roots;
    assert.equal(a.for_agent, "secret-agent");
    assert.equal(a.model, "opus");
    assert.deepEqual(b.depends_on, ["t1", key(9)]);
  } finally {
    s.uninstall();
  }
});

test("a card with none of them shows no field list", () => {
  const s = setup();
  try {
    assert.equal(
      s.form.querySelector('[data-path="0"] .proposal-fields'),
      null,
    );
  } finally {
    s.uninstall();
  }
});

test("a field the dialog does not show is never sent", async () => {
  const proposed = roots();
  proposed[0].parent = key(2);
  proposed[0].status = "closed";
  proposed[0].holder = "someone";
  const s = setup(proposed);
  try {
    s.form.dispatchEvent({ type: "submit" });
    await settle();
    assert.deepEqual(sent(s.api)[0].args[1].roots[0], {
      type: "task",
      subject: "First",
      summary: "One",
      ac: ["a?", "b?"],
    });
  } finally {
    s.uninstall();
  }
});

test("proposalButton is an icon button with a label and tip in both languages", () => {
  const { uninstall } = installDom();
  try {
    let opened = null;
    const b = proposalButton((el) => (opened = el));
    assert.equal(b.getAttribute("aria-label"), "File proposed cards");
    assert.equal(
      b.querySelector(".tip").textContent,
      "File the cards this goal proposes",
    );
    b.click();
    assert.equal(opened, b);
    setLocale("zh-TW");
    const zh = proposalButton(() => {});
    assert.equal(zh.getAttribute("aria-label"), "建立提議的卡片");
    assert.equal(
      zh.querySelector(".tip").textContent,
      "建立這個目標提議的卡片",
    );
  } finally {
    setLocale("en");
    uninstall();
  }
});

test("the dialog speaks zh-TW", () => {
  setLocale("zh-TW");
  const s = setup();
  try {
    assert.match(s.form.textContent, /建立 CO-1 提議的卡片/);
    assert.match(s.form.textContent, /開完就 queue/);
    assert.equal(s.form.querySelector(".proposal-deps"), null);
    assert.equal(submitOf(s.form).getAttribute("aria-label"), "建立 2 張卡片");
  } finally {
    s.uninstall();
    setLocale("en");
  }
});
