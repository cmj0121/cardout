import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../../../testdata/fake-api.js";
import {
  activity,
  activityHeading,
  actorName,
  baseHash,
  canEdit,
  checkEdit,
  editPatch,
  editValues,
  errorField,
  fields,
  focusSelector,
  link,
  moveLabel,
  onBackdrop,
  returnFocus,
  placeForms,
  queueActions,
  queueNote,
  safeHref,
  statusTargets,
  unblockChoice,
} from "./card.js";

const claude = { kind: "agent", name: "claude-code" };

test("activityHeading describes status moves with both ends", () => {
  assert.equal(
    activityHeading({
      kind: "status",
      actor: claude,
      from: "initial",
      to: "planning",
    }),
    "claude-code moved it from initial to planning",
  );
});

test("activityHeading names the other kinds", () => {
  const head = (kind) => activityHeading({ kind, actor: claude });
  assert.equal(head("created"), "claude-code created the card");
  assert.equal(head("comment"), "claude-code commented");
  assert.equal(head("pick"), "claude-code picked the card");
  assert.equal(head("reorder"), "claude-code reordered the card");
  assert.equal(head("close"), "claude-code closed the card");
});

test("safeHref allows only http(s) links", () => {
  assert.equal(
    safeHref("https://github.com/cmj/cardout/pull/17"),
    "https://github.com/cmj/cardout/pull/17",
  );
  assert.equal(safeHref("javascript:alert(1)"), null);
  assert.equal(safeHref("not a url"), null);
  assert.equal(safeHref(null), null);
});

test("safeHref needs // and a host after the scheme, as Go's url.Parse does", () => {
  for (const bad of ["http:foo", "https:/x.test", "https:///x", "http://"])
    assert.equal(safeHref(bad), null, bad);
  assert.equal(safeHref("HTTP://X.test/1"), "http://x.test/1");
  assert.equal(
    checkEdit({ pr: "http:foo" }).pr,
    "Pull request must be an http or https URL",
  );
});

test("moveLabel names the target in sentence case", () => {
  assert.equal(moveLabel("planning"), "Move to planning");
  assert.equal(moveLabel("closed"), "Move to closed");
});

test("focusSelector targets the action form named by ?action=", () => {
  assert.equal(focusSelector("comment"), '[data-action="comment"] textarea');
  assert.equal(focusSelector("close"), '[data-action="close"] textarea');
  assert.equal(focusSelector("unblock"), '[data-action="unblock"] textarea');
});

test("focusSelector targets the Queue and Unqueue buttons", () => {
  assert.equal(focusSelector("queue"), '[data-action="queue"] button');
  assert.equal(focusSelector("unqueue"), '[data-action="unqueue"] button');
});

test("activityHeading names queue and unqueue events", () => {
  const head = (kind) =>
    activityHeading({ kind, actor: { kind: "human", name: "cmj" } });
  assert.equal(head("queue"), "cmj queued the card");
  assert.equal(head("unqueue"), "cmj unqueued the card");
});

const node = (type, status, pick = null) => ({ type, status, pick });

test("queueActions offers an initial task/bug Queue and a queued one Unqueue", () => {
  for (const type of ["task", "bug"]) {
    assert.deepEqual(queueActions(node(type, "initial")), [
      { name: "queue", count: 1 },
    ]);
    assert.deepEqual(queueActions(node(type, "queued")), [
      { name: "unqueue", count: 1 },
    ]);
    const held = { agent: "codex", at: "2026-11-30T11:00:00Z" };
    assert.deepEqual(queueActions(node(type, "queued", held)), []);
    assert.deepEqual(queueActions(node(type, "processing")), []);
  }
});

test("queueActions offers an epic or story both by its descendants, never its derived status", () => {
  const below = [
    node("story", "initial"),
    node("task", "initial"),
    node("bug", "initial"),
    node("task", "queued"),
    node("task", "verifying"),
  ];
  for (const type of ["epic", "story"])
    for (const status of ["initial", "queued"]) {
      assert.deepEqual(queueActions(node(type, status), below), [
        { name: "queue", count: 2 },
        { name: "unqueue", count: 1 },
      ]);
      assert.deepEqual(queueActions(node(type, status), []), []);
    }
});

test("queueNote says what the action moves", () => {
  const task = node("task", "initial");
  const epic = node("epic", "initial");
  assert.equal(
    queueNote("queue", task, 1),
    "Agents can pick it once it is queued.",
  );
  assert.equal(
    queueNote("unqueue", task, 1),
    "Takes it back to initial, where agents cannot pick it.",
  );
  assert.equal(
    queueNote("queue", epic, 1),
    "Queues the one initial task or bug under it.",
  );
  assert.equal(
    queueNote("queue", epic, 3),
    "Queues the 3 initial tasks and bugs under it.",
  );
  assert.equal(
    queueNote("unqueue", epic, 2),
    "Takes the 2 queued tasks and bugs under it back to initial.",
  );
});

test("focusSelector falls back to the card title", () => {
  for (const a of [null, "", "title", "delete", '"] *'])
    assert.equal(focusSelector(a), ".card-title", String(a));
});

test("baseHash keeps the remembered list view", () => {
  const remembered = "#/board?repo=A7C04E91&type=bug";
  assert.equal(baseHash(remembered, { repo: "3F9A1B2C" }), remembered);
  assert.equal(
    baseHash("#/status/blocked?repo=3F9A1B2C", null),
    "#/status/blocked?repo=3F9A1B2C",
  );
});

test("baseHash defaults to the card's own board", () => {
  assert.equal(baseHash(null, { repo: "A7C04E91" }), "#/board?repo=A7C04E91");
  assert.equal(baseHash(null, null), "#/board");
});

test("activityHeading names edits and links", () => {
  const head = (kind) => activityHeading({ kind, actor: claude });
  assert.equal(head("edit"), "claude-code edited the card");
  assert.equal(head("link"), "claude-code linked the card");
});

test("the merge check's system actor reads as CardOut", () => {
  const system = { kind: "system", name: "merge-check" };
  assert.equal(actorName(system), "CardOut");
  assert.equal(actorName(claude), "claude-code");
  assert.equal(
    activityHeading({ kind: "merge", actor: system }),
    "CardOut ran the merge check",
  );
  assert.equal(
    activityHeading({ kind: "block", actor: system }),
    "CardOut blocked the card",
  );
  assert.equal(
    activityHeading({
      kind: "status",
      actor: system,
      from: "verifying",
      to: "merged",
    }),
    "CardOut moved it from verifying to merged",
  );
});

test("activity gives only system events the gear avatar", () => {
  const node = (tag) => ({
    tag,
    attrs: {},
    children: [],
    setAttribute(k, v) {
      this.attrs[k] = v;
    },
    append(...c) {
      this.children.push(...c);
    },
  });
  globalThis.document = {
    createElement: (tag) => node(tag),
    createElementNS: (_, tag) => node(tag),
    createTextNode: (text) => ({ text }),
  };
  const find = (n, pred) =>
    pred(n) ? n : (n.children ?? []).map((c) => find(c, pred)).find(Boolean);
  try {
    const at = "2026-11-28T01:00:00Z";
    const list = activity({
      activity: [
        { at, actor: claude, kind: "comment", text: "hi" },
        {
          at,
          actor: { kind: "system", name: "merge-check" },
          kind: "merge",
          text: "Not landed (check 1 of 5)",
        },
      ],
    });
    const [sys, agent] = list.children;
    assert.equal(sys.className, "event event-merge actor-system");
    const mark = find(sys, (n) => n.className === "event-avatar");
    assert.ok(mark);
    assert.equal(mark.attrs["aria-hidden"], "true");
    assert.ok(find(mark, (n) => n.tag === "svg"));
    assert.equal(
      find(agent, (n) => n.className === "event-avatar"),
      undefined,
    );
  } finally {
    delete globalThis.document;
  }
});

test("activity renders comment text as Markdown", () => {
  const node = (tag) => ({
    tag,
    attrs: {},
    children: [],
    setAttribute(k, v) {
      this.attrs[k] = v;
    },
    append(...c) {
      this.children.push(...c);
    },
  });
  globalThis.document = {
    createElement: (tag) => node(tag),
    createElementNS: (_, tag) => node(tag),
    createTextNode: (text) => ({ text }),
  };
  const find = (n, pred) =>
    pred(n) ? n : (n.children ?? []).map((c) => find(c, pred)).find(Boolean);
  try {
    const at = "2026-11-28T01:00:00Z";
    const list = activity({
      activity: [
        { at, actor: claude, kind: "comment", text: "- run `make test`" },
      ],
    });
    const text = find(list, (n) => n.className === "markdown event-text");
    assert.ok(text);
    const code = find(text, (n) => n.tag === "code");
    assert.deepEqual(code.children, [{ text: "make test" }]);
    assert.ok(find(text, (n) => n.tag === "ul"));
  } finally {
    delete globalThis.document;
  }
});

test("link opens http(s) pull requests in a new tab, else plain text", () => {
  const made = [];
  globalThis.document = {
    createElement: (tag) => {
      const el = {
        tag,
        attrs: {},
        dataset: {},
        children: [],
        setAttribute: (k, v) => (el.attrs[k] = v),
        append: (c) => el.children.push(c),
      };
      made.push(el);
      return el;
    },
    createTextNode: (text) => ({ text }),
  };
  try {
    const a = link("https://github.com/cmj/cardout/pull/17");
    assert.equal(a.tag, "a");
    assert.deepEqual(a.attrs, {
      href: "https://github.com/cmj/cardout/pull/17",
      rel: "noopener noreferrer",
      target: "_blank",
    });
    assert.equal(link("javascript:alert(1)"), "javascript:alert(1)");
    assert.equal(link("not a url"), "not a url");
    assert.equal(made.length, 1);
  } finally {
    delete globalThis.document;
  }
});

const base = {
  key: "CO-A-2",
  repo: "A",
  type: "task",
  status: "processing",
  subject: "Ship the board",
  summary: "Wire it up",
  ac: ["first", "second"],
  parent: "CO-A-1",
  branch: "feat/board",
  pr: null,
};

test("editPatch sends nothing when the form is untouched", () => {
  assert.deepEqual(editPatch(base, editValues(base)), {});
});

test("editPatch sends only the changed fields", () => {
  const values = {
    ...editValues(base),
    subject: "  Ship the live board ",
    ac: "first\n\n  third \nsecond",
    type: "bug",
  };
  assert.deepEqual(editPatch(base, values), {
    subject: "Ship the live board",
    type: "bug",
    ac: ["first", "third", "second"],
  });
});

test("editPatch clears parent, branch and pull request with null", () => {
  const values = { ...editValues(base), parent: "", branch: "  ", pr: "" };
  assert.deepEqual(editPatch(base, values), { parent: null, branch: null });
  assert.deepEqual(
    editPatch(base, { ...editValues(base), pr: " https://x.test/pull/1 " }),
    { pr: "https://x.test/pull/1" },
  );
});

test("editPatch sets, normalises and clears agent and model", () => {
  const assigned = { ...base, agent: "codex", model: "gpt-5" };
  assert.deepEqual(editValues(base).agent, "");
  assert.deepEqual(editValues(assigned).model, "gpt-5");
  assert.deepEqual(
    editPatch(base, {
      ...editValues(base),
      agent: " Claude ",
      model: " haiku ",
    }),
    { agent: "claude", model: "haiku" },
  );
  assert.deepEqual(
    editPatch(assigned, { ...editValues(assigned), agent: "CODEX" }),
    {},
  );
  assert.deepEqual(
    editPatch(assigned, { ...editValues(assigned), agent: " ", model: "" }),
    { agent: null, model: null },
  );
});

test("checkEdit rejects a bad agent or model beside its field", () => {
  assert.deepEqual(checkEdit({ agent: null, model: null }), {});
  assert.deepEqual(checkEdit({ agent: "codex", model: "sonnet" }), {});
  assert.deepEqual(Object.keys(checkEdit({ agent: "co dex", model: "a b" })), [
    "agent",
    "model",
  ]);
  assert.equal(
    errorField(
      "agent must start with a letter and hold only letters, digits and -",
    ),
    "agent",
  );
  assert.equal(
    errorField("model is 101 characters, the limit is 100"),
    "model",
  );
});

test("checkEdit mirrors the server's field rules", () => {
  assert.deepEqual(checkEdit({}), {});
  assert.deepEqual(
    checkEdit({ subject: "ok", branch: "feat/x", pr: "https://x.test/1" }),
    {},
  );
  assert.deepEqual(checkEdit({ subject: "", pr: "javascript:alert(1)" }), {
    subject: "Subject is required",
    pr: "Pull request must be an http or https URL",
  });
  assert.equal(
    checkEdit({ subject: "x".repeat(201) }).subject,
    "Subject is 201 characters, the limit is 200",
  );
  for (const bad of ["-x", "a..b", "has space", "x".repeat(201)])
    assert.ok(checkEdit({ branch: bad }).branch, bad);
  assert.ok(checkEdit({ ac: Array(101).fill("x") }).ac);
  assert.equal(
    checkEdit({ ac: ["ok", "y".repeat(1001)] }).ac,
    "Criterion 2 is 1001 characters, the limit is 1000",
  );
  assert.ok(checkEdit({ summary: "z".repeat(20001) }).summary);
  assert.deepEqual(checkEdit({ branch: null, pr: null }), {});
});

test("errorField maps server messages to the edit field", () => {
  assert.equal(errorField("subject is required"), "subject");
  assert.equal(
    errorField("summary is 20001 characters, the limit is 20000"),
    "summary",
  );
  assert.equal(
    errorField("ac item 2 is 1001 characters, the limit is 1000"),
    "ac",
  );
  assert.equal(errorField("bad type saga"), "type");
  assert.equal(errorField("parent CO-A-1 is closed"), "parent");
  assert.equal(errorField("a card cannot be its own parent"), "parent");
  assert.equal(errorField("bad branch -x"), "branch");
  assert.equal(errorField("pr must be an http or https URL"), "pr");
  assert.equal(errorField("cannot edit a merged card"), null);
});

test("canEdit follows the server: merged and closed cards are read-only", () => {
  for (const s of ["initial", "planning", "processing", "verifying", "blocked"])
    assert.equal(canEdit({ status: s }), true, s);
  assert.equal(canEdit({ status: "merged" }), false);
  assert.equal(canEdit({ status: "closed" }), false);
});

test("statusTargets offers no status moves on a derived status", () => {
  assert.deepEqual(statusTargets({ status: "blocked", derived: true }), []);
  assert.ok(statusTargets({ status: "blocked", derived: false }).length > 0);
  assert.deepEqual(statusTargets({ status: "processing" }), []);
});

test("an edit PATCH lands on the card with one event per field", async () => {
  const api = createFakeApi({
    repos: [{ hash: "A", name: "a" }],
    cards: [
      { key: "CO-A-1", repo: "A", id: 1, type: "story", subject: "Story" },
      { ...base, activity: [] },
    ],
  });
  const patch = editPatch(base, {
    ...editValues(base),
    subject: "Ship it",
    branch: "",
    pr: "https://x.test/pull/2",
  });
  await api.updateCard(base.key, patch);
  const card = await api.getCard(base.key);
  assert.equal(card.subject, "Ship it");
  assert.equal(card.branch, null);
  assert.equal(card.pr, "https://x.test/pull/2");
  assert.deepEqual(
    card.activity.map((a) => [a.kind, a.text]),
    [
      ["edit", "Changed subject"],
      ["edit", "Branch cleared"],
      ["edit", "Pull request set to https://x.test/pull/2"],
    ],
  );
  assert.deepEqual(api.calls.at(-2), {
    method: "updateCard",
    args: [base.key, patch],
  });
});

test("the fake refuses the edits the server refuses", async () => {
  const api = createFakeApi({
    repos: [{ hash: "A", name: "a" }],
    cards: [
      { key: "CO-A-1", repo: "A", id: 1, type: "story", subject: "Root" },
      {
        key: "CO-A-2",
        repo: "A",
        id: 2,
        type: "task",
        subject: "Kid",
        parent: "CO-A-1",
      },
      {
        key: "CO-A-3",
        repo: "A",
        id: 3,
        type: "task",
        subject: "Done",
        status: "merged",
      },
    ],
  });
  const outcome = (p) =>
    p.then(
      () => "ok",
      (e) => `${e.code}: ${e.message}`,
    );
  assert.equal(
    await outcome(api.updateCard("CO-A-1", { parent: "CO-A-2" })),
    "invalid: parent CO-A-2 would create a cycle",
  );
  assert.equal(
    await outcome(api.updateCard("CO-A-2", { parent: "CO-A-2" })),
    "invalid: a card cannot be its own parent",
  );
  assert.equal(
    await outcome(api.updateCard("CO-A-3", { subject: "Again" })),
    "forbidden: cannot edit a merged card",
  );
  assert.equal(
    await outcome(api.updateCard("CO-A-2", { branch: "a..b" })),
    "invalid: bad branch a..b",
  );
  assert.equal(
    await outcome(api.updateCard("CO-A-2", { pr: "ftp://x.test" })),
    "invalid: pr must be an http or https URL",
  );
  assert.equal(
    await outcome(api.updateCard("CO-A-2", { subject: "  " })),
    "invalid: subject is required",
  );
  for (const pr of ["http:foo", "https:/x.test"])
    assert.equal(
      await outcome(api.updateCard("CO-A-2", { pr })),
      "invalid: pr must be an http or https URL",
      pr,
    );
});

test("the fake decodes a PATCH like the server's bindPatch", async () => {
  const api = createFakeApi({
    repos: [{ hash: "A", name: "a" }],
    cards: [{ key: "CO-A-1", repo: "A", id: 1, type: "task", subject: "S" }],
  });
  const outcome = (patch, key = "CO-A-1") =>
    api.updateCard(key, patch).then(
      () => "ok",
      (e) => `${e.code}: ${e.message}`,
    );
  for (const name of ["subject", "summary", "type", "ac"])
    assert.equal(
      await outcome({ [name]: null }),
      `invalid: ${name} cannot be null`,
    );
  assert.equal(
    await outcome({ subject: null }, "CO-A-404"),
    "invalid: subject cannot be null",
  );
  assert.equal(
    await outcome({ subject: 5 }),
    "invalid: invalid subject: json: cannot unmarshal number into Go value of type string",
  );
  assert.equal(
    await outcome({ ac: "one" }),
    "invalid: invalid ac: json: cannot unmarshal string into Go value of type []string",
  );
  assert.equal(
    await outcome({ ac: ["ok", true] }),
    "invalid: invalid ac: json: cannot unmarshal bool into Go value of type string",
  );
  assert.equal(
    await outcome({ branch: 7 }),
    "invalid: invalid branch: json: cannot unmarshal number into Go value of type string",
  );
  assert.equal(await outcome({ parent: null, branch: null, pr: null }), "ok");
});

test("onBackdrop is true only outside the dialog box", () => {
  const rect = { left: 10, top: 20, right: 110, bottom: 220 };
  assert.equal(onBackdrop(rect, 50, 100), false);
  assert.equal(onBackdrop(rect, 10, 20), false);
  assert.equal(onBackdrop(rect, 5, 100), true);
  assert.equal(onBackdrop(rect, 50, 221), true);
  assert.equal(onBackdrop(rect, 111, 100), true);
  assert.equal(onBackdrop(rect, 50, 19), true);
});

class FakeForm {
  constructor(action, value = "", targets) {
    const dataset = targets ? { action, targets } : { action };
    Object.assign(this, { dataset, attrs: {}, value });
    this.parent = null;
  }
  hasAttribute(k) {
    return k in this.attrs;
  }
  remove() {
    this.parent.removed.push(this);
    this.parent.children.splice(this.parent.children.indexOf(this), 1);
    this.parent = null;
  }
}

class FakeFoot {
  constructor(...forms) {
    this.children = [];
    this.removed = [];
    forms.forEach((f) => this.insertBefore(f, null));
  }
  insertBefore(node, ref) {
    if (node.parent) node.remove();
    node.parent = this;
    const i = ref ? this.children.indexOf(ref) : this.children.length;
    this.children.splice(i, 0, node);
  }
}

const actionsOf = (foot) => foot.children.map((f) => f.dataset.action);

test("placeForms swaps in fresh action forms when none is dirty", () => {
  const foot = new FakeFoot(new FakeForm("comment"), new FakeForm("close"));
  const fresh = [new FakeForm("comment"), new FakeForm("close")];
  placeForms(foot, fresh);
  assert.deepEqual(foot.children, fresh);
});

test("placeForms keeps a dirty form in place, never detaching it", () => {
  const typed = new FakeForm("unblock", "half a reason");
  typed.attrs["data-dirty"] = "";
  const foot = new FakeFoot(
    new FakeForm("comment"),
    typed,
    new FakeForm("close"),
  );
  const fresh = ["comment", "unblock", "close"].map((a) => new FakeForm(a));
  placeForms(foot, fresh);
  assert.deepEqual(actionsOf(foot), ["comment", "unblock", "close"]);
  assert.equal(foot.children[1], typed);
  assert.equal(typed.value, "half a reason");
  assert.equal(foot.children[0], fresh[0]);
  assert.equal(foot.children[2], fresh[2]);
  assert.ok(!foot.removed.includes(typed));
});

test("placeForms drops a dirty form whose action no longer applies", () => {
  const typed = new FakeForm("close", "done");
  typed.attrs["data-dirty"] = "";
  const foot = new FakeFoot(new FakeForm("comment"), typed);
  const fresh = [new FakeForm("comment")];
  placeForms(foot, fresh);
  assert.deepEqual(foot.children, fresh);
});

test("placeForms replaces a kept form once its own submit clears data-dirty", () => {
  const typed = new FakeForm("comment", "LGTM");
  typed.attrs["data-dirty"] = "";
  const foot = new FakeFoot(typed);
  placeForms(foot, [new FakeForm("comment")]);
  assert.equal(foot.children[0], typed);
  delete typed.attrs["data-dirty"];
  const fresh = [new FakeForm("comment")];
  placeForms(foot, fresh);
  assert.deepEqual(foot.children, fresh);
  assert.equal(foot.children[0].value, "");
});

test("placeForms rebuilds a dirty unblock form whose status targets changed", () => {
  const typed = new FakeForm("unblock", "unstuck", "backlog todo");
  typed.attrs["data-dirty"] = "";
  const foot = new FakeFoot(typed);
  placeForms(foot, [new FakeForm("unblock", "", "backlog todo")]);
  assert.equal(foot.children[0], typed);
  const fresh = [new FakeForm("unblock", "", "todo")];
  placeForms(foot, fresh);
  assert.deepEqual(foot.children, fresh);
});

test("returnFocus prefers a connected opener inside the tile, else the subject", () => {
  const subject = { name: "subject" };
  const tile = (...inside) => ({
    contains(node) {
      if (!(node && typeof node === "object"))
        throw new TypeError("parameter 1 is not of type 'Node'");
      return inside.includes(node);
    },
    querySelector: (sel) => (sel === ".card-subject" ? subject : null),
  });
  const menu = { isConnected: true };
  assert.equal(returnFocus(tile(menu), menu), menu);
  assert.equal(returnFocus(tile(), menu), subject, "opener outside the tile");
  // A live redraw replaced the tile: the old opener is detached.
  const stale = { isConnected: false };
  assert.equal(returnFocus(tile(stale), stale), subject);
  assert.equal(returnFocus(tile(), null), subject);
  assert.equal(returnFocus(tile(), undefined), subject);
  assert.equal(returnFocus(null, menu), null, "no tile on this view");
});

test("unblockChoice takes the asked-for target, else the first", () => {
  const targets = ["initial", "queued", "planning"];
  assert.equal(unblockChoice(targets, "queued"), "queued");
  assert.equal(unblockChoice(targets, null), "initial");
  assert.equal(unblockChoice(targets, "merged"), "initial");
});

test("the detail fields list agent and model only when they are set", () => {
  const node = (tag) => ({
    tag,
    className: "",
    attrs: {},
    children: [],
    setAttribute(k, v) {
      this.attrs[k] = v;
    },
    append(...c) {
      this.children.push(...c);
    },
  });
  globalThis.document = {
    createElement: (tag) => node(tag),
    createElementNS: (_, tag) => node(tag),
    createTextNode: (text) => ({ text }),
  };
  const terms = (n, out = []) => {
    if (n.tag === "dt") out.push(n.children[0].text);
    for (const c of n.children ?? []) terms(c, out);
    return out;
  };
  try {
    assert.deepEqual(terms(fields(base)), ["Status", "Type", "Branch"]);
    assert.deepEqual(
      terms(fields({ ...base, agent: "codex", model: "gpt-5" })),
      ["Status", "Type", "Agent", "Model", "Branch"],
    );
  } finally {
    delete globalThis.document;
  }
});
