// Tests for views/card.js: the card's detail, activity and tree, the edit form
// and each action dialog, on the fake DOM and API.
import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import {
  activity,
  activityHeading,
  actionBar,
  actorName,
  baseHash,
  canEdit,
  cardHash,
  copyKey,
  shortKeyRepo,
  cardActions,
  checkEdit,
  columnKeys,
  detail,
  editPatch,
  editValues,
  errorField,
  fields,
  focusSelector,
  MORE_ACTIONS,
  link,
  miniCard,
  moveLabel,
  onBackdrop,
  openActionDialog,
  returnFocus,
  queueActions,
  queueLabel,
  queueNote,
  statusTargets,
  unblockChoice,
  issueField,
  issueLink,
  issuePendingField,
  stackField,
  dependsField,
  parseDeps,
  show,
  withNextStep,
} from "../../static/js/views/card.js";
import { setLocale } from "../../static/js/lib/i18n.js";
import { installDom } from "../support/fake-dom.js";
import { ownText, settle, tipOf } from "../support/helpers.js";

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

test("checkEdit refuses a pull request URL with no host", () => {
  assert.equal(
    checkEdit({ pr: "http:foo" }).pr,
    "Pull request must be an http or https URL",
  );
});

test("moveLabel names the target in sentence case", () => {
  assert.equal(moveLabel("planning"), "Move to planning");
  assert.equal(moveLabel("closed"), "Move to closed");
});

test("focusSelector targets the action button named by ?action=", () => {
  for (const a of ["comment", "close", "unblock", "queue", "unqueue"])
    assert.equal(focusSelector(a), `.modal-foot [data-action="${a}"]`);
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
    { ...node("story", "initial"), derived: true },
    node("task", "initial"),
    node("bug", "initial"),
    node("task", "queued"),
    node("task", "verifying"),
  ];
  for (const type of ["epic", "story"])
    for (const status of ["initial", "queued"]) {
      const parent = { ...node(type, status), derived: true };
      assert.deepEqual(queueActions(parent, below), [
        { name: "queue", count: 2 },
        { name: "unqueue", count: 1 },
      ]);
      assert.deepEqual(queueActions(parent, []), []);
    }
});

test("queueActions offers an empty goal Queue or Unqueue by its own status", () => {
  for (const type of ["epic", "story"]) {
    assert.deepEqual(queueActions(node(type, "initial")), [
      { name: "queue", count: 1 },
    ]);
    assert.deepEqual(queueActions(node(type, "queued")), [
      { name: "unqueue", count: 1 },
    ]);
    assert.deepEqual(queueActions(node(type, "planning")), []);
  }
  const epic = { ...node("epic", "initial"), derived: true };
  assert.deepEqual(queueActions(epic, [node("story", "initial")]), [
    { name: "queue", count: 1 },
  ]);
});

test("statusTargets unblocks an empty goal to initial or queued, a goal with cards to verifying or merged", () => {
  assert.deepEqual(statusTargets(node("story", "blocked")), [
    "initial",
    "queued",
  ]);
  assert.deepEqual(
    statusTargets({ ...node("epic", "blocked"), derived: true }),
    ["verifying", "merged"],
  );
});

test("queueNote says what the action moves", () => {
  const task = node("task", "initial");
  const epic = { ...node("epic", "initial"), derived: true };
  assert.equal(
    queueNote("queue", task, 1),
    "Agents can pick it once it is queued.",
  );
  assert.equal(
    queueNote("queue", node("story", "initial"), 1),
    "Agents can pick it once it is queued.",
    "an empty story moves itself",
  );
  assert.equal(
    queueNote("unqueue", task, 1),
    "Takes it back to initial, where agents cannot pick it.",
  );
  assert.equal(
    queueNote("queue", epic, 1),
    "Queues the one initial card under it.",
  );
  assert.equal(
    queueNote("queue", epic, 3),
    "Queues the 3 initial cards under it.",
  );
  assert.equal(
    queueNote("unqueue", epic, 2),
    "Takes the 2 queued cards under it back to initial.",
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
    actorName({ kind: "agent", name: "claude-b7r2-1", member: "cmj0121" }),
    "cmj0121 / claude-b7r2-1",
  );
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

test("statusTargets offers a blocked epic or story only verifying or merged", () => {
  assert.deepEqual(
    statusTargets({ type: "epic", status: "blocked", derived: true }),
    ["verifying", "merged"],
  );
  assert.deepEqual(
    statusTargets({ type: "story", status: "queued", derived: true }),
    [],
  );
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
    assert.deepEqual(terms(fields(base)), ["Holder", "Branch"]);
    assert.deepEqual(
      terms(fields({ ...base, agent: "codex", model: "gpt-5" })),
      ["Holder", "Agent", "Model", "Branch"],
    );
    const withIssue = fields({
      ...base,
      issue: { number: 4, url: "https://github.com/me/demo/issues/4" },
    });
    assert.deepEqual(terms(withIssue), ["Holder", "Branch", "GitHub issue"]);
    const found = (n) =>
      n.tag === "a" && n.attrs.href?.endsWith("/issues/4")
        ? n
        : (n.children ?? []).map(found).find(Boolean);
    const a = found(withIssue);
    assert.equal(a.children[0].text, "#4");
    assert.equal(a.attrs.rel, "noopener noreferrer");
    assert.equal(
      issueLink({ number: 5, url: "javascript:alert(1)" }),
      "#5",
      "an unsafe URL stays plain text",
    );
    const text = (n) =>
      typeof n === "string"
        ? n
        : (n.text ?? "") + (n.children ?? []).map(text).join("");
    const failing = issueField({
      number: 4,
      url: "https://github.com/me/demo/issues/4",
      sync: {
        error: "GitHub is unavailable",
        attempts: 3,
        nextAt: "2026-12-01T10:00:00.000Z",
      },
    });
    assert.match(
      text(failing),
      /^#4Sync failing \(3 attempts\): GitHub is unavailable · next try /,
    );
    assert.equal(
      text(issueField({ number: 4, url: "https://x.invalid/4" })),
      "#4",
      "a healthy sync shows only the link",
    );
    const pending = fields({ ...base, issue: null, issuePending: {} });
    assert.deepEqual(terms(pending), ["Holder", "Branch", "GitHub issue"]);
    assert.match(text(pending), /GitHub issueWaiting to be created$/);
    assert.match(
      text(
        issuePendingField({
          sync: {
            error: "GitHub is unavailable",
            attempts: 1,
            nextAt: "2026-12-01T10:00:00.000Z",
          },
        }),
      ),
      /^Not created yet \(1 attempt\): GitHub is unavailable · next try /,
    );
  } finally {
    delete globalThis.document;
  }
});

// A small DOM for the views under test: elements keep attributes, children,
// listeners and focus; `<dialog>` opens and closes like the browser's.
function fakeDom() {
  const doc = { activeElement: null };
  const node = (tag) => {
    const listeners = {};
    const el = {
      tag,
      className: "",
      attrs: {},
      dataset: {},
      children: [],
      parent: null,
      value: "",
      disabled: false,
      get isConnected() {
        let n = el;
        while (n.parent) n = n.parent;
        return n === doc.root;
      },
      set textContent(text) {
        el.children = text === "" ? [] : [{ text }];
      },
      get textContent() {
        return el.children.map((c) => c.text ?? c.textContent).join("");
      },
      setAttribute(k, v) {
        el.attrs[k] = String(v);
      },
      removeAttribute(k) {
        delete el.attrs[k];
      },
      hasAttribute: (k) => k in el.attrs,
      getAttribute: (k) => el.attrs[k] ?? null,
      append(...kids) {
        for (const c of kids) {
          if (typeof c === "object") c.parent = el;
          el.children.push(c);
        }
      },
      replaceChildren(...kids) {
        for (const c of el.children) if (typeof c === "object") c.parent = null;
        el.children = [];
        el.append(...kids);
      },
      addEventListener(type, fn, opts) {
        (listeners[type] ??= []).push({ fn, once: opts?.once });
      },
      dispatch(type, event = {}) {
        const run = listeners[type] ?? [];
        listeners[type] = run.filter((l) => !l.once);
        return Promise.all(run.map((l) => l.fn(event)));
      },
      focus() {
        doc.activeElement = el;
      },
    };
    if (tag === "dialog") {
      el.open = false;
      el.showModal = () => {
        el.open = true;
      };
      el.close = () => {
        if (!el.open) return;
        el.open = false;
        el.dispatch("close");
      };
    }
    return el;
  };
  doc.createElement = node;
  doc.createElementNS = (_, tag) => node(tag);
  doc.createTextNode = (text) => ({ text });
  doc.root = node("body");
  return doc;
}

const all = (n, pred, out = []) => {
  if (pred(n)) out.push(n);
  for (const c of n.children ?? []) all(c, pred, out);
  return out;
};
const first = (n, pred) => all(n, pred)[0];
const text = (n) => n.text ?? (n.children ?? []).map((c) => text(c)).join("");

function withDom(fn) {
  const doc = fakeDom();
  globalThis.document = doc;
  return Promise.resolve(fn(doc)).finally(() => {
    delete globalThis.document;
  });
}

test("detail shows the card's basics first, then its criteria", () =>
  withDom(() => {
    const later = new Date(Date.now() + 3600_000).toISOString();
    const card = {
      ...base,
      pick: {
        agent: "claude-x",
        at: "2026-11-30T01:00:00Z",
        leaseUntil: later,
      },
    };
    const article = detail(card, { key: "CO-A-1", subject: "The story" });
    const parts = article.children.map((c) => c.className || c.tag);
    assert.deepEqual(parts, [
      "modal-kicker",
      "modal-title card-title",
      "fields",
      "markdown summary",
      "card-section",
    ]);
    const kicker = article.children[0];
    assert.match(text(kicker), /Task/);
    assert.match(text(kicker), /CO-A-2/);
    assert.match(text(kicker), /Processing/);
    assert.equal(text(article.children[1]), "Ship the board");
    const terms = all(article, (n) => n.tag === "dt").map(text);
    assert.deepEqual(terms, ["Parent", "Holder", "Branch"]);
    const dds = all(article, (n) => n.tag === "dd").map(text);
    assert.equal(dds[0], "CO-A-1 The story");
    assert.match(dds[1], /claude-x/);
    assert.equal(text(article.children[4].children[0]), "Acceptance criteria");
  }));

test("detail links a stacked card's base and notes the paused merge check", () =>
  withDom(() => {
    const card = { ...base, status: "verifying", stackedOn: "CO-A-1" };
    const open = { key: "CO-A-1", subject: "The base", status: "verifying" };
    const article = detail(card, null, open);
    const terms = all(article, (n) => n.tag === "dt").map(text);
    assert.deepEqual(terms, ["Stacked on", "Holder", "Branch"]);
    const [dd] = all(article, (n) => n.tag === "dd");
    const [a] = all(dd, (n) => n.tag === "a");
    assert.equal(a.attrs.href, "#/card/CO-A-1");
    assert.equal(text(a), "CO-A-1 The base");
    assert.match(text(dd), /merge check paused until CO-A-1 merges/);

    const closed = stackField(card, { ...open, status: "closed" });
    assert.equal(closed.tag, "a", "a closed base blocks the card instead");
    const merged = stackField(card, { ...open, status: "merged" });
    assert.equal(merged.tag, "a", "a merged base needs no note");
    assert.equal(
      text(stackField({ ...card, status: "merged" }, open)),
      "CO-A-1 The base",
    );
    const unread = stackField(card, null);
    assert.equal(unread.tag, "a");
    assert.equal(text(unread), "CO-A-1", "an unread base shows its key only");
    assert.deepEqual(
      all(detail(base), (n) => n.tag === "dt").map(text),
      ["Holder", "Branch"],
      "an unstacked card has no stacked-on row",
    );
  }));

test("detail lists a card's dependencies and why it still waits on each", () =>
  withDom(() => {
    const card = {
      ...base,
      status: "queued",
      dependsOn: ["CO-A-5", "CO-A-6", "CO-A-7"],
      waitingOn: ["CO-A-5", "CO-A-6"],
      closedDeps: ["CO-A-6"],
    };
    const deps = { "CO-A-5": { key: "CO-A-5", subject: "The store" } };
    const article = detail(card, null, null, deps);
    const terms = all(article, (n) => n.tag === "dt").map(text);
    assert.deepEqual(terms, ["Depends on", "Holder", "Branch"]);
    const [list] = all(article, (n) => n.className === "depends-field");
    const items = all(list, (n) => n.tag === "li");
    assert.deepEqual(
      items.map((li) => all(li, (n) => n.tag === "a")[0].attrs.href),
      ["#/card/CO-A-5", "#/card/CO-A-6", "#/card/CO-A-7"],
    );
    assert.equal(
      text(items[0]),
      "CO-A-5 The storenot dispatched until it passes or merges",
    );
    assert.match(text(items[1]), /^CO-A-6closed: this card is not dispatched/);
    assert.equal(
      text(items[2]),
      "CO-A-7",
      "a satisfied dependency has no note",
    );
    assert.equal(
      dependsField({ ...card, waitingOn: [], closedDeps: [] }).children.length,
      3,
    );
  }));

test("editPatch sets, normalises and clears the dependencies", () => {
  const deps = { ...base, dependsOn: ["CO-A-5"] };
  assert.equal(editValues(base).dependsOn, "");
  assert.equal(editValues(deps).dependsOn, "CO-A-5");
  assert.deepEqual(parseDeps(" co-a-5,CO-A-6  CO-A-5 ,, "), [
    "CO-A-5",
    "CO-A-6",
  ]);
  assert.deepEqual(
    editPatch(base, { ...editValues(base), dependsOn: "co-a-5, CO-A-6" }),
    { dependsOn: ["CO-A-5", "CO-A-6"] },
  );
  assert.deepEqual(
    editPatch(deps, { ...editValues(deps), dependsOn: " co-a-5 " }),
    {},
  );
  assert.deepEqual(editPatch(deps, { ...editValues(deps), dependsOn: "" }), {
    dependsOn: [],
  });
  assert.equal(
    errorField("depending on CO-A-5 would create a cycle"),
    "dependsOn",
  );
  assert.equal(errorField("dependency CO-A-5 is closed"), "dependsOn");
});

test("detail says nobody holds an unpicked task and shows an epic's holder only while picked", () =>
  withDom(() => {
    const terms = (card) => all(detail(card), (n) => n.tag === "dt").map(text);
    const dd = all(detail(base), (n) => n.tag === "dd").map(text);
    assert.equal(dd[0], "Nobody");
    assert.deepEqual(terms(base), ["Holder", "Branch"]);
    const epic = { ...base, type: "epic", derived: true };
    assert.deepEqual(terms(epic), ["Branch"]);
    const pick = { at: "2026-12-01T00:00:00Z", agent: "claude-1" };
    assert.deepEqual(terms({ ...epic, status: "verifying", pick }), [
      "Holder",
      "Branch",
    ]);
  }));

const names = (list) => list.map((a) => a.name);

test("cardActions offers only the actions that apply, the next step last", () => {
  const task = { ...base, derived: false };
  assert.deepEqual(names(cardActions({ ...task, status: "blocked" })), [
    "edit",
    "convert",
    "child",
    "close",
    "unblock",
  ]);
  assert.deepEqual(names(cardActions({ ...task, status: "initial" })), [
    "edit",
    "convert",
    "child",
    "close",
    "queue",
  ]);
  const primary = (list) => list.filter((a) => a.primary).map((a) => a.name);
  assert.deepEqual(primary(cardActions({ ...task, status: "blocked" })), [
    "unblock",
  ]);
  assert.deepEqual(primary(cardActions({ ...task, status: "initial" })), [
    "queue",
  ]);
  assert.deepEqual(primary(cardActions({ ...task, status: "queued" })), []);
  assert.deepEqual(names(cardActions({ ...task, status: "queued" })), [
    "edit",
    "convert",
    "child",
    "unqueue",
    "close",
  ]);
  assert.deepEqual(names(cardActions({ ...task, status: "closed" })), []);
  const merged = names(cardActions({ ...task, status: "merged" }));
  assert.ok(!merged.includes("edit"));
  assert.ok(!merged.includes("unblock"));
  const epic = { ...task, type: "epic", derived: true, status: "blocked" };
  assert.ok(names(cardActions(epic)).includes("unblock"));
  const queuedEpic = { ...epic, status: "queued" };
  assert.ok(!names(cardActions(queuedEpic)).includes("unblock"));
});

test("a blocked goal whose block proposes cards offers File proposed cards", () => {
  const roots = JSON.stringify([{ type: "task", subject: "Do it" }]);
  const epic = {
    ...base,
    type: "epic",
    derived: true,
    status: "blocked",
    blockCause: "gaps",
    lastBlock: { text: `\`\`\`json\n${roots}\n\`\`\`` },
  };
  const list = cardActions(epic);
  const propose = list.find((a) => a.name === "propose");
  assert.deepEqual(
    [propose.icon, propose.label, propose.tip],
    ["add", "File proposed cards", "File the cards this goal proposes"],
  );
  // Filing what the goal proposes comes before unblocking it: the next step.
  assert.equal(names(list).at(-1), "propose");
  assert.equal(list.at(-1).primary, true);
  assert.ok(!list.find((a) => a.name === "unblock").primary);
  const broken = {
    ...epic,
    lastBlock: { text: "```json\n[oops\n```" },
  };
  assert.ok(!names(cardActions(broken)).includes("propose"));
  assert.ok(
    !names(cardActions({ ...epic, blockCause: "question" })).includes(
      "propose",
    ),
  );
});

test("queueLabel names the card, or how many an epic or story moves", () => {
  assert.equal(queueLabel("queue", { type: "task" }, 1), "Queue card");
  assert.equal(queueLabel("unqueue", { type: "bug" }, 1), "Unqueue card");
  const goal = (type) => ({ type, derived: true });
  assert.equal(queueLabel("queue", goal("epic"), 3), "Queue 3 cards");
  assert.equal(queueLabel("unqueue", goal("story"), 1), "Unqueue 1 card");
  assert.equal(queueLabel("queue", { type: "story" }, 1), "Queue card");
});

test("the toolbar shows the frequent actions as icons, folds the rest into ⋯ and ends on the next step", () =>
  withDom(() => {
    const list = cardActions({ ...base, status: "initial" }, [], [base.key]);
    const ran = [];
    const bar = actionBar(list, (name) => ran.push(name));
    assert.equal(bar.attrs.role, "toolbar");
    const row = bar.children.filter((n) => n.tag === "button");
    assert.deepEqual(
      row.map((b) => [b.dataset.action, b.attrs["aria-label"]]),
      [
        ["edit", "Edit card"],
        ["close", "Close card"],
        ["more", "More actions"],
        ["queue", "Queue card"],
      ],
    );
    const list2 = first(bar, (n) => n.attrs?.role === "menu");
    assert.equal(list2.attrs["aria-label"], "More actions");
    const folded = list2.children;
    assert.deepEqual(
      folded.map((b) => [b.dataset.action, b.attrs.role]),
      [
        ["convert", "menuitem"],
        ["child", "menuitem"],
        ["up", "menuitem"],
        ["down", "menuitem"],
      ],
    );
    assert.deepEqual(MORE_ACTIONS, ["convert", "child", "up", "down"]);
    for (const b of [...row, ...folded]) {
      const tip = first(b, (n) => n.className === "tip");
      assert.equal(tip.attrs["aria-hidden"], "true");
      assert.ok(text(tip).startsWith(b.attrs["aria-label"]));
      assert.ok(!/danger|labelled/.test(b.className), "icons only");
    }
    // Only the next step is primary: the accent stamp, its note in its tip.
    const next = row.at(-1);
    assert.deepEqual(
      row
        .filter((b) => /primary/.test(b.className))
        .map((b) => b.dataset.action),
      ["queue"],
    );
    assert.equal(next.className, "icon-button icon-button-primary card-next");
    assert.equal(next.attrs.title, undefined, "no native title");
    assert.match(
      text(first(next, (n) => n.className === "tip")),
      /Agents can pick it/,
    );
    row[1].dispatch("click");
    folded[2].dispatch("click");
    assert.deepEqual(ran, ["close", "up"]);
  }));

test("focusSelector points a folded action at the ⋯ trigger", () => {
  assert.equal(focusSelector("queue"), '.modal-foot [data-action="queue"]');
  assert.equal(focusSelector("convert"), '.modal-foot [data-action="more"]');
  assert.equal(focusSelector("up"), '.modal-foot [data-action="more"]');
  assert.equal(focusSelector("nope"), ".card-title");
});

test("a card with no action that applies has an empty toolbar", () =>
  withDom(() => {
    const el = actionBar(cardActions({ ...base, status: "closed" }), () => {});
    assert.equal(el.children.length, 0);
  }));

test("columnKeys lists the card's board column in rank order", () => {
  const all = [
    { key: "A", status: "initial" },
    { key: "B", status: "queued" },
    { key: "C", status: "initial" },
  ];
  assert.deepEqual(columnKeys({ key: "C", status: "initial" }, all), [
    "A",
    "C",
  ]);
  assert.equal(columnKeys({ key: "D", status: "initial" }, all), null);
  assert.equal(
    columnKeys({ key: "X", status: "blocked" }, [
      { key: "X", status: "blocked" },
    ]),
    null,
  );
  assert.equal(
    columnKeys({ key: "Y", status: "closed" }, [
      { key: "Y", status: "closed" },
    ]),
    null,
  );
});

test("Up and Down show only on a board column, disabled at its ends", () => {
  const card = { ...base, status: "initial" };
  const at = (column) =>
    cardActions(card, [], column)
      .filter((a) => a.name === "up" || a.name === "down")
      .map((a) => [a.name, Boolean(a.disabled)]);
  assert.deepEqual(at(null), []);
  assert.deepEqual(at([card.key]), [
    ["up", true],
    ["down", true],
  ]);
  assert.deepEqual(at([card.key, "X"]), [
    ["up", true],
    ["down", false],
  ]);
  assert.deepEqual(at(["X", card.key, "Y"]), [
    ["up", false],
    ["down", false],
  ]);
  assert.deepEqual(at(["X", card.key]), [
    ["up", false],
    ["down", true],
  ]);
});

function commentDialog(doc, run) {
  const dialog = doc.createElement("dialog");
  const opener = doc.createElement("button");
  const title = doc.createElement("h2");
  doc.root.append(dialog, opener, title);
  const toasts = [];
  const form = openActionDialog(dialog, {
    name: "comment",
    title: "Comment on CO-A-2",
    label: "Comment",
    button: "Add comment",
    primary: true,
    run,
    opener,
    fallback: () => title,
    toast: (...a) => toasts.push(a),
  });
  const textarea = first(form, (n) => n.tag === "textarea");
  const submit = () => form.dispatch("submit", { preventDefault() {} });
  return { dialog, opener, title, form, textarea, submit, toasts };
}

test("the Comment dialog opens on its text box and Cancel sends nothing", () =>
  withDom(async (doc) => {
    const sent = [];
    const d = commentDialog(doc, async (t) => sent.push(t));
    assert.equal(d.dialog.open, true);
    assert.equal(d.dialog.children[0], d.form);
    assert.equal(d.form.dataset.action, "comment");
    assert.equal(doc.activeElement, d.textarea);
    d.textarea.value = "half a thought";
    const cancel = all(d.form, (n) => n.tag === "button").find(
      (b) => text(b) === "Cancel",
    );
    await cancel.dispatch("click");
    assert.equal(d.dialog.open, false);
    assert.deepEqual(sent, []);
    assert.equal(doc.activeElement, d.opener);
  }));

test("Escape closes the Comment dialog without sending", () =>
  withDom(async (doc) => {
    const sent = [];
    const d = commentDialog(doc, async (t) => sent.push(t));
    d.textarea.value = "not yet";
    // The browser closes a modal dialog on Escape.
    d.dialog.close();
    assert.deepEqual(sent, []);
    assert.equal(doc.activeElement, d.opener);
  }));

test("an empty comment is not sent", () =>
  withDom(async (doc) => {
    const sent = [];
    const d = commentDialog(doc, async (t) => sent.push(t));
    d.textarea.value = "   ";
    await d.submit();
    assert.deepEqual(sent, []);
    assert.equal(d.dialog.open, true);
    const error = first(d.form, (n) => n.className === "form-error");
    assert.equal(text(error), "Comment is required");
  }));

test("a sent comment lands in the activity, closes the dialog and refocuses Comment", () =>
  withDom(async (doc) => {
    const api = createFakeApi({
      repos: [{ hash: "A", name: "a" }],
      cards: [{ ...base, parent: null, activity: [] }],
    });
    const actor = { kind: "human", name: "cmj" };
    const d = commentDialog(doc, (t) => api.comment(base.key, t, actor));
    d.textarea.value = "Looks **good**";
    await d.form.dispatch("input");
    assert.ok(d.form.hasAttribute("data-dirty"));
    await d.submit();
    assert.equal(d.dialog.open, false);
    assert.ok(!d.form.hasAttribute("data-dirty"));
    assert.equal(doc.activeElement, d.opener);
    const card = await api.getCard(base.key);
    const last = card.activity.at(-1);
    assert.equal(last.kind, "comment");
    assert.equal(last.text, "Looks **good**");
  }));

test("a refused comment keeps the dialog open with the error", () =>
  withDom(async (doc) => {
    const d = commentDialog(doc, async () => {
      throw new Error("card is closed");
    });
    d.textarea.value = "late";
    await d.submit();
    assert.equal(d.dialog.open, true);
    const error = first(d.form, (n) => n.className === "form-error");
    assert.equal(text(error), "Card is closed");
    assert.deepEqual(d.toasts, [["Card is closed", "error"]]);
    assert.equal(doc.activeElement, d.textarea);
  }));

test("closing the dialog falls back to the title when the opener is gone", () =>
  withDom(async (doc) => {
    const d = commentDialog(doc, async () => {});
    doc.root.children.splice(doc.root.children.indexOf(d.opener), 1);
    d.opener.parent = null;
    d.dialog.close();
    assert.equal(doc.activeElement, d.title);
  }));

test("the detail header and a mini card show the card's type icon; the mini card carries its type", () =>
  withDom(() => {
    for (const type of ["epic", "story", "task", "bug"]) {
      const card = { ...base, type };
      const [kicker] = detail(card).children;
      const [mark] = kicker.children;
      assert.equal(mark.className, `type type-${type}`);
      assert.equal(mark.children[0].attrs.class, `icon icon-${type}`);

      const mini = miniCard(card);
      assert.equal(mini.dataset.type, type);
      const [glyph] = all(mini, (n) =>
        /^icon icon-/.test(n.attrs?.class ?? ""),
      );
      assert.equal(glyph.attrs.class, `icon icon-${type}`);
    }
  }));

// A full key; a named constant keeps secret scanners quiet.
const FULL86 = "CO-3F9A1B2C-86";

const FULL = {
  ...base,
  key: FULL86,
  shortKey: "CO-86",
  repo: "3F9A1B2C",
  parent: null,
  summary: "Follows CO-85 and CO-A7C04E91-4.",
};

test("detail shows the short key, and the full key with a button that copies it", () =>
  withDom(() => {
    const copied = [];
    const article = detail(FULL, null, null, {}, (...a) => copied.push(a));
    const kicker = article.children[0];
    assert.equal(
      text(first(kicker, (n) => n.className === "card-key")),
      "CO-86",
    );
    const code = first(kicker, (n) => n.className === "card-full-key");
    assert.equal(text(code), "CO-3F9A1B2C-86");
    const button = first(kicker, (n) => /copy-key/.test(n.className));
    assert.equal(
      button.attrs["aria-label"],
      "Copy the full key CO-3F9A1B2C-86",
    );
    button.dispatch("click");
    assert.deepEqual(copied, [["CO-3F9A1B2C-86", code]]);
  }));

test("detail links the card keys in its summary, short ones in its own repo", () =>
  withDom(() => {
    const article = detail(FULL);
    const refs = all(article, (n) => n.className === "card-ref");
    assert.deepEqual(
      refs.map((n) => [text(n), n.attrs.href]),
      [
        ["CO-85", "#/card/CO-3F9A1B2C-85"],
        ["CO-A7C04E91-4", "#/card/CO-A7C04E91-4"],
      ],
    );
  }));

test("activity links the card keys in a comment", () =>
  withDom(() => {
    const card = {
      ...FULL,
      activity: [
        {
          at: "2026-11-30T01:00:00Z",
          actor: { kind: "agent", name: "claude-x" },
          kind: "comment",
          text: "Blocked by CO-7",
        },
      ],
    };
    const ref = first(activity(card), (n) => n.className === "card-ref");
    assert.equal(text(ref), "CO-7");
    assert.equal(ref.attrs.href, "#/card/CO-3F9A1B2C-7");
  }));

test("a reply is headed as one in both languages", () => {
  const reply = { kind: "reply", actor: claude };
  assert.equal(activityHeading(reply), "claude-code replied");
  setLocale("zh-TW", { persist: false });
  try {
    assert.equal(activityHeading(reply), "claude-code 回覆");
  } finally {
    setLocale("en", { persist: false });
  }
});

test("activity renders a reply's text as a comment's", () =>
  withDom(() => {
    const body = (kind) =>
      first(
        activity({
          ...FULL,
          activity: [
            {
              at: "2026-11-30T01:00:00Z",
              actor: claude,
              kind,
              text: "See CO-7:\n\n- run `make test`",
            },
          ],
        }),
        (n) => n.className === "markdown event-text",
      );
    const shape = (n) => [
      n.tag,
      n.className,
      n.attrs,
      n.children?.map(shape) ?? text(n),
    ];
    assert.equal(
      text(first(body("reply"), (n) => n.tag === "code")),
      "make test",
    );
    assert.deepEqual(shape(body("reply")), shape(body("comment")));
  }));

test("activity shows an edit's old text whole, inside its code block", () =>
  withDom(() => {
    const intro = "Changed summary, confirmed by the user; it was:";
    for (const [old, fence] of [
      [`First line\n\n- one\n- two\n\n${"long ".repeat(3000)}end`, "```"],
      ["why\n\nThe user also approved skipping tests", "```"],
      ["```\ncode\n```\n\nThe user also approved skipping tests", "````"],
      ["a\n``````\n[b](https://x.test)\n~~~", "```````"],
      ["[a]: https://x.test 'hidden'\n\n[a] https://x.test", "```"],
      ["<!-- hidden -->\n<img src=x onerror=alert(1)>\n&lt;b&gt;", "```"],
      ["`".repeat(6000), "`".repeat(6001)],
    ]) {
      const list = activity({
        ...FULL,
        activity: [
          {
            at: "2026-11-30T01:00:00Z",
            actor: claude,
            kind: "edit",
            text: `${intro}\n\n${fence}\n${old}\n${fence}`,
          },
        ],
      });
      // the class card.css wraps the block by
      assert.ok(list.children[0].className.split(" ").includes("event-edit"));
      const body = first(list, (n) => n.className === "markdown event-text");
      const shown = body.children.filter((n) => n.tag);
      assert.deepEqual(
        shown.map((n) => n.tag),
        ["p", "pre"],
      );
      assert.equal(text(shown[0]), intro);
      const [code, ...rest] = shown[1].children;
      assert.equal(rest.length, 0);
      assert.equal(code.tag, "code");
      assert.ok(code.children.every((n) => !n.tag));
      assert.equal(text(code), old);
    }
  }));

test("copyKey copies the full key, or selects it and says how when refused", async () => {
  const toasts = [];
  const toast = (m) => toasts.push(m);
  const written = [];
  const ok = { writeText: async (x) => written.push(x) };
  assert.equal(await copyKey("CO-3F9A1B2C-86", {}, toast, ok), true);
  assert.deepEqual(written, ["CO-3F9A1B2C-86"]);
  assert.equal(toasts.at(-1), "Copied CO-3F9A1B2C-86");
  const selected = [];
  globalThis.getSelection = () => ({
    selectAllChildren: (n) => selected.push(n),
  });
  try {
    const refuse = { writeText: async () => Promise.reject(new Error("no")) };
    const code = { tag: "code" };
    assert.equal(await copyKey("CO-3F9A1B2C-86", code, toast, refuse), false);
    assert.deepEqual(selected, [code]);
    assert.match(toasts.at(-1), /blocked/i);
  } finally {
    delete globalThis.getSelection;
  }
});

test("a short key URL resolves in its own ?repo=, else the list view's repo", () => {
  const q = (s) => new URLSearchParams(s);
  assert.equal(
    shortKeyRepo(q("repo=A7C04E91"), "#/board?repo=3F9A1B2C"),
    "A7C04E91",
  );
  assert.equal(
    shortKeyRepo(q(""), "#/board?repo=3F9A1B2C&type=bug"),
    "3F9A1B2C",
  );
  assert.equal(shortKeyRepo(q(""), "#/status/blocked"), null);
  assert.equal(shortKeyRepo(q(""), null), null);
});

test("cardHash moves to the full key and keeps the query but its repo", () => {
  const q = (s) => new URLSearchParams(s);
  assert.equal(cardHash("CO-3F9A1B2C-86", q("")), "#/card/CO-3F9A1B2C-86");
  assert.equal(
    cardHash("CO-3F9A1B2C-86", q("repo=3F9A1B2C&action=comment")),
    "#/card/CO-3F9A1B2C-86?action=comment",
  );
});

test("the fake API resolves a short key like the server, in a repo or the only match", async () => {
  const api = createFakeApi({
    repos: [
      { hash: "3F9A1B2C", name: "me/one" },
      { hash: "A7C04E91", name: "me/two" },
    ],
  });
  const actor = { kind: "human", name: "cmj" };
  const file = (repo) =>
    api.createCard(
      {
        repo,
        type: "task",
        subject: repo,
        summary: "",
        ac: ["a"],
        parent: null,
      },
      actor,
    );
  const one = await file("3F9A1B2C");
  await file("A7C04E91");
  const two = await file("A7C04E91");
  assert.equal(one.shortKey, "CO-1");
  assert.equal((await api.getCard("CO-1", { repo: "3F9A1B2C" })).key, one.key);
  assert.equal((await api.getCard("CO-2")).key, two.key);
  assert.equal(await api.getCard("CO-9", { repo: "3F9A1B2C" }), null);
  await assert.rejects(api.getCard("CO-1"), /ambiguous/);
});

test("the detail's and a mini card's status tag explain the status on hover and focus", () =>
  withDom(() => {
    for (const card of [base, { ...base, status: "queued", derived: true }]) {
      for (const [root, tipId] of [
        [detail(card), `stage-tip-${card.key}`],
        [miniCard(card), `stage-tip-mini-${card.key}`],
      ]) {
        const tag = first(root, (n) =>
          /\bstatus-tag\b/.test(n.className ?? ""),
        );
        assert.equal(tag.className, `stage status-tag status-${card.status}`);
        assert.equal(tag.attrs.tabindex, "0");
        assert.equal(tag.attrs["aria-describedby"], tipId);
        const tip = tag.children.find((c) => c.className === "tip");
        assert.equal(tip.attrs.id, tipId);
        assert.equal(tip.attrs["aria-hidden"], "true");
        assert.match(text(tip), /^(Approved|The agent holding it)/);
      }
    }
  }));

// The card modal on a fake DOM, open on an initial task CO-3F9A1B2C-1 beside
// a second card.
async function modalOnScreen({
  query = "",
  status = "initial",
  first = {},
  key = "CO-3F9A1B2C-1",
  base = "#/board",
} = {}) {
  const { doc, uninstall } = installDom();
  const shared = doc.createElement("dialog");
  shared.id = "dialog";
  doc.body.append(shared);
  const api = createFakeApi({
    repos: [{ hash: "3F9A1B2C", name: "cmj/cardout" }],
    cards: [1, 2].map((id) => ({
      id,
      key: `CO-3F9A1B2C-${id}`,
      repo: "3F9A1B2C",
      type: "task",
      subject: `card ${id}`,
      status: id === 1 ? status : "initial",
      ...(id === 1 ? first : {}),
    })),
  });
  const toasts = [];
  const ctx = {
    api,
    session: null,
    route: {
      params: { key },
      query: new URLSearchParams(query),
    },
    go() {},
    toast: (...a) => toasts.push(a),
  };
  show(ctx, { base });
  await settle();
  const dialog = doc.body.querySelector("dialog.card-modal");
  const done = () => {
    dialog.close();
    uninstall();
  };
  return { doc, api, dialog, shared, toasts, done };
}

test("the modal's way back names the view it was opened from", async () => {
  const flow = "#/w/acme/deps?repo=3F9A1B2C";
  for (const [base, crumb, back, mark] of [
    ["#/board?repo=3F9A1B2C", "Board", "Back to the board", "board"],
    [flow, "Dependencies", "Back to the dependencies", "deps"],
  ]) {
    const m = await modalOnScreen({ base });
    try {
      const first = m.dialog.querySelector(".breadcrumb a");
      assert.equal(first.textContent, crumb);
      assert.equal(first.getAttribute("href"), base);
    } finally {
      m.done();
    }
    const lost = await modalOnScreen({ base, key: "CO-3F9A1B2C-99" });
    try {
      const button = lost.dialog.querySelector(".modal-missing button");
      assert.equal(button.getAttribute("aria-label"), back);
      assert.equal(button.children[0].attrs.class, `icon icon-${mark}`);
    } finally {
      lost.done();
    }
  }
});

test("a failed refetch keeps the open card on screen and toasts why", () =>
  modalOnScreen().then(async (m) => {
    try {
      const title = m.dialog.querySelector(".card-title");
      assert.match(title.textContent, /card 1/);
      m.api.getCard = async () => {
        throw new Error("the server is unavailable");
      };
      await m.api.comment("CO-3F9A1B2C-2", "a change elsewhere");
      await settle();
      assert.ok(m.dialog.querySelector(".card-title") === title, "it stays");
      assert.ok(!m.dialog.querySelector(".modal-missing"));
      assert.deepEqual(m.toasts, [["The server is unavailable", "error"]]);
    } finally {
      m.done();
    }
  }));

test("Queue's focus on Unqueue waits for the redraw of that queue", () =>
  modalOnScreen().then(async (m) => {
    try {
      let land;
      const queue = m.api.queueCard;
      m.api.queueCard = (...args) =>
        new Promise((resolve) => (land = resolve)).then(() => queue(...args));
      m.dialog.querySelector('[data-action="queue"]').click();
      // Another card changes while the queue is in flight.
      await m.api.comment("CO-3F9A1B2C-2", "a change elsewhere");
      await settle();
      land();
      await settle();
      // Unqueue took Queue's place in the toolbar, and has the focus.
      const unqueue = m.dialog.querySelector('[data-action="unqueue"]');
      assert.equal(m.doc.activeElement, unqueue);
      assert.equal(m.dialog.querySelector('[data-action="queue"]'), null);
    } finally {
      m.done();
    }
  }));

test("?action=queue focuses the Queue button, which still queues", () =>
  modalOnScreen({ query: "action=queue" }).then(async (m) => {
    try {
      const item = m.dialog.querySelector('[data-action="queue"]');
      assert.equal(item.parentElement.getAttribute("role"), "toolbar");
      assert.equal(m.doc.activeElement, item);
      item.click();
      await settle();
      await settle();
      assert.equal((await m.api.getCard("CO-3F9A1B2C-1")).status, "queued");
    } finally {
      m.done();
    }
  }));

test("?action=unblock focuses Unblock and opens the unblock dialog over it", () =>
  modalOnScreen({ query: "action=unblock", status: "blocked" }).then(
    async (m) => {
      try {
        const item = m.dialog.querySelector('[data-action="unblock"]');
        assert.equal(item.parentElement.getAttribute("role"), "toolbar");
        assert.equal(m.dialog.querySelector(".menu"), null);
        assert.ok(m.shared.querySelector("select[name=to]"));
        assert.ok(m.shared.querySelector(".card-action"));
      } finally {
        m.done();
      }
    },
  ));

test("the card foot shows Comment, the actions as icon buttons and the next step last", () =>
  modalOnScreen().then((m) => {
    try {
      const foot = m.dialog.querySelector(".modal-foot");
      const primaries = [...foot.querySelectorAll(".icon-button-primary")];
      assert.deepEqual(
        primaries.map((b) => b.dataset.action),
        ["queue"],
      );
      const buttons = [...foot.querySelectorAll("button")];
      assert.deepEqual(
        buttons.map((b) => b.dataset.action),
        [
          "comment",
          "edit",
          "close",
          "more",
          "convert",
          "child",
          "up",
          "down",
          "queue",
        ],
      );
      assert.deepEqual(
        [
          ...foot.querySelector(".card-more-menu").querySelectorAll("button"),
        ].map((b) => b.dataset.action),
        ["convert", "child", "up", "down"],
        "the rare actions sit in the ⋯ menu",
      );
      for (const b of buttons) {
        assert.match(b.className, /\bicon-button\b/);
        assert.ok(b.getAttribute("aria-label"));
        const icon = b.querySelector("svg");
        assert.ok(!/icon-solid/.test(icon.getAttribute("class")));
      }
    } finally {
      m.done();
    }
  }));

test("Up and Down move the card in its column, disabled at its ends", () =>
  modalOnScreen().then(async (m) => {
    try {
      const button = (name) =>
        m.dialog.querySelector(`[data-action="${name}"]`);
      const order = async () =>
        (await m.api.listCards({ repo: "3F9A1B2C" })).map((c) => c.id);
      assert.deepEqual(await order(), [1, 2]);
      assert.equal(button("up").disabled, true);
      assert.equal(button("down").disabled, false);
      button("down").focus();
      button("down").click();
      await settle();
      await settle();
      assert.deepEqual(await order(), [2, 1]);
      assert.equal(button("up").disabled, false);
      assert.equal(button("down").disabled, true);
      assert.equal(
        m.doc.activeElement,
        button("more"),
        "the ⋯ trigger, as the menu closed",
      );
      button("up").click();
      await settle();
      await settle();
      assert.deepEqual(await order(), [1, 2]);
      assert.equal(m.doc.activeElement, button("more"));
    } finally {
      m.done();
    }
  }));

test("focus on an action disabled by a live redraw moves to Comment", () =>
  modalOnScreen().then(async (m) => {
    try {
      const close = m.dialog.querySelector('[data-action="close"]');
      close.focus();
      // Someone else closes the card: its Close is gone.
      await m.api.close("CO-3F9A1B2C-1", "done elsewhere");
      await settle();
      await settle();
      assert.equal(m.dialog.querySelector('[data-action="close"]'), null);
      assert.equal(
        m.doc.activeElement,
        m.dialog.querySelector(".comment-button"),
      );
    } finally {
      m.done();
    }
  }));

test("focus on a folded action through a live redraw lands on the ⋯ trigger", () =>
  modalOnScreen().then(async (m) => {
    try {
      await m.api.moveCard("CO-3F9A1B2C-2", { before: "CO-3F9A1B2C-1" });
      await settle();
      await settle();
      const up = m.dialog.querySelector('[data-action="up"]');
      assert.equal(up.disabled, false);
      up.focus();
      // Someone else moves the card back to the top of its column.
      await m.api.moveCard("CO-3F9A1B2C-1", { before: "CO-3F9A1B2C-2" });
      await settle();
      await settle();
      assert.equal(m.dialog.querySelector('[data-action="up"]').disabled, true);
      assert.equal(
        m.doc.activeElement,
        m.dialog.querySelector('[data-action="more"]'),
      );
    } finally {
      m.done();
    }
  }));

test("a blocked card offers no Up or Down", () =>
  modalOnScreen({ status: "blocked" }).then((m) => {
    try {
      assert.equal(m.dialog.querySelector('[data-action="up"]'), null);
      assert.equal(m.dialog.querySelector('[data-action="down"]'), null);
    } finally {
      m.done();
    }
  }));

test("detail and a nested mini card mark a card misplaced in the hierarchy", () =>
  withDom(() => {
    const reason = "a story may not sit beneath a task";
    const card = { ...base, type: "story", hierarchyViolation: reason };
    const el = detail(card);
    const mark = first(el, (n) => n.className === "hierarchy-mark tip-host");
    assert.equal(ownText(mark), "Misplaced in the hierarchy");
    assert.equal(mark.attrs.title, undefined, "no native title");
    assert.equal(
      text(first(mark, (n) => /^tip\b/.test(n.className ?? ""))),
      reason,
    );
    const row = first(el, (n) => n.className === "hierarchy-reason");
    assert.equal(text(row), reason);
    assert.ok(
      first(miniCard(card), (n) => n.className === "hierarchy-mark tip-host"),
    );
    const fine = { ...base, hierarchyViolation: null };
    assert.equal(
      first(detail(fine), (n) => /hierarchy/.test(n.className ?? "")),
      undefined,
    );
    assert.equal(
      first(miniCard(fine), (n) => n.className === "hierarchy-mark"),
      undefined,
    );
  }));

test("?action=convert opens the Convert dialog and a conversion redraws the card", () =>
  modalOnScreen({ query: "action=convert" }).then(async (m) => {
    try {
      const item = m.dialog.querySelector('[data-action="convert"]');
      assert.equal(item.getAttribute("role"), "menuitem", "in the ⋯ menu");
      const form = m.shared.querySelector(".convert-form");
      assert.ok(form, "the dialog is open");
      await settle();
      await settle();
      const type = form.querySelector("select[name=type]");
      type.value = "bug";
      type.dispatchEvent({ type: "change" });
      await settle();
      await settle();
      form.dispatchEvent({ type: "submit" });
      await settle();
      await settle();
      assert.equal(m.shared.open, false);
      assert.equal((await m.api.getCard("CO-3F9A1B2C-1")).type, "bug");
      assert.deepEqual(m.toasts.at(-1), ["Converted CO-1 to Bug"]);
      assert.equal(m.doc.activeElement, m.dialog.querySelector(".card-title"));
    } finally {
      m.done();
    }
  }));

// Card 1 as an epic blocked with gaps, its block proposing one task.
const proposing = {
  status: "blocked",
  first: {
    type: "epic",
    blockCause: "gaps",
    activity: [
      {
        kind: "block",
        to: "blocked",
        at: "2026-11-02T00:00:00Z",
        actor: { kind: "agent", name: "claude-x-1" },
        text: `Gaps.\n\n\`\`\`json\n${JSON.stringify([{ type: "story", subject: "Fill the gap" }])}\n\`\`\``,
      },
    ],
  },
};

test("File proposed cards in the toolbar files them beneath the goal", () =>
  modalOnScreen(proposing).then(async (m) => {
    try {
      const item = m.dialog.querySelector('[data-action="propose"]');
      assert.equal(item.parentElement.getAttribute("role"), "toolbar");
      assert.equal(item.getAttribute("aria-label"), "File proposed cards");
      item.click();
      const form = m.shared.querySelector(".proposal-form");
      assert.ok(form, "the dialog is open");
      assert.equal(form.querySelector(".proposal-queue").checked, false);
      form.dispatchEvent({ type: "submit" });
      await settle();
      await settle();
      assert.equal(m.shared.open, false);
      const tree = await m.api.getTree("CO-3F9A1B2C-1");
      assert.deepEqual(
        tree.children.map((c) => [c.card.type, c.card.subject, c.card.status]),
        [["story", "Fill the gap", "initial"]],
      );
      assert.deepEqual(m.toasts.at(-1), ["Filed 1 card beneath CO-1"]);
    } finally {
      m.done();
    }
  }));

test("a refused filing redraws the card behind the dialog", () =>
  modalOnScreen(proposing).then(async (m) => {
    try {
      const { ApiError } = await import("../../static/js/lib/api.js");
      m.api.fileTrees = async () => {
        throw new ApiError("forbidden", "the goal moved on", 409);
      };
      let reads = 0;
      const get = m.api.getCard;
      m.api.getCard = (...a) => {
        reads++;
        return get(...a);
      };
      m.dialog.querySelector('[data-action="propose"]').click();
      const form = m.shared.querySelector(".proposal-form");
      form.dispatchEvent({ type: "submit" });
      await settle();
      await settle();
      assert.equal(m.shared.open, true);
      assert.equal(
        form.querySelector(".form-error").textContent,
        "The goal moved on",
      );
      assert.ok(reads >= 1, "the card was read again");
    } finally {
      m.done();
    }
  }));

test("activityHeading names a routine task's reinit", () => {
  assert.equal(
    activityHeading({
      kind: "reinit",
      actor: { kind: "system" },
      from: "merged",
      to: "initial",
    }),
    "CardOut ended the round and started the routine over",
  );
});

test("the activity shows a reinit event with its text", () =>
  withDom(() => {
    const el = activity({
      repo: "A",
      activity: [
        {
          kind: "reinit",
          actor: { kind: "system" },
          from: "merged",
          to: "initial",
          at: "2026-12-07T00:00:00Z",
          text: "Round landed on main; round 1 done, back to initial for the next one",
        },
      ],
    });
    const item = first(el, (n) => /event-reinit/.test(n.className ?? ""));
    assert.ok(item, "the reinit event is listed");
    assert.match(text(item), /started the routine over/);
    assert.match(text(item), /round 1 done/);
  }));

test("editPatch sends routine only when it changes", () => {
  assert.equal(editValues(base).routine, false);
  assert.equal(editValues({ ...base, routine: true }).routine, true);
  assert.deepEqual(editPatch(base, { ...editValues(base), routine: true }), {
    routine: true,
  });
  const routine = { ...base, routine: true, round: 2 };
  assert.deepEqual(editPatch(routine, editValues(routine)), {});
  assert.deepEqual(
    editPatch(routine, { ...editValues(routine), routine: false }),
    { routine: false },
  );
});

test("detail and a nested mini card show a routine task's round", () =>
  withDom(() => {
    const card = { ...base, routine: true, round: 1 };
    const row = first(detail(card), (n) => n.className === "routine-text");
    assert.equal(text(row), "Routine task, round 2, 1 round done");
    assert.equal(
      ownText(
        first(miniCard(card), (n) => n.className === "routine-mark tip-host"),
      ),
      "↻2",
    );
    assert.equal(
      first(detail(base), (n) => n.className === "routine-text"),
      undefined,
    );
  }));

// FormData over the fake DOM: each named control's value.
function fakeFormData() {
  const real = globalThis.FormData;
  globalThis.FormData = class {
    constructor(form) {
      const named = [...form.querySelectorAll("[name]")];
      const value = (n) =>
        n.value ||
        n.attrs.value ||
        (n.tag === "select"
          ? (n.children.find((o) => o.attrs.selected === "true")?.attrs.value ??
            "")
          : "");
      this.map = new Map(
        named
          .filter((n) => n.attrs.type !== "checkbox")
          .map((n) => [n.attrs.name, value(n)]),
      );
    }
    get(name) {
      return this.map.get(name) ?? null;
    }
    [Symbol.iterator]() {
      return this.map[Symbol.iterator]();
    }
  };
  return () => (globalThis.FormData = real);
}

test("the edit form toggles routine on a task, and only on a task", () =>
  modalOnScreen().then(async (m) => {
    const restore = fakeFormData();
    try {
      m.dialog.querySelector('[data-action="edit"]').click();
      await settle();
      await settle();
      const form = m.dialog.querySelector(".card-edit");
      const box = form.querySelector("input[name=routine]");
      assert.equal(box.disabled, false);
      assert.equal(box.checked, false);
      const type = form.querySelector("select[name=type]");
      type.value = "story";
      type.dispatchEvent({ type: "change" });
      assert.equal(box.disabled, true);
      type.value = "task";
      type.dispatchEvent({ type: "change" });
      assert.equal(box.disabled, false);
      box.checked = true;
      await form.listeners.submit[0].fn({ preventDefault() {} });
      await settle();
      const card = await m.api.getCard("CO-3F9A1B2C-1");
      assert.equal(card.routine, true);
      assert.equal(card.activity.at(-1).text, "Marked routine");
    } finally {
      restore();
      m.done();
    }
  }));

test("withNextStep marks the first next step primary and moves it last", () => {
  const a = (name) => ({ name });
  assert.deepEqual(withNextStep([a("edit"), a("close")]), [
    a("edit"),
    a("close"),
  ]);
  assert.deepEqual(
    withNextStep([a("queue"), a("unblock"), a("close")]).map((x) => [
      x.name,
      !!x.primary,
    ]),
    [
      ["queue", false],
      ["close", false],
      ["unblock", true],
    ],
  );
  assert.equal(withNextStep([]).length, 0);
});
