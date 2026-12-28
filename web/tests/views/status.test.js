// Tests for views/status.js: the Blocked and Closed pages, their rows, replies,
// retries, batch actions and run reports.
import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { TYPES } from "../../static/js/lib/model.js";
import { setLocale } from "../../static/js/lib/i18n.js";
import {
  BLOCK_GROUPS,
  batchClose,
  batchRetry,
  blockedRow,
  blockedSections,
  blockReasonView,
  defaultTarget,
  isLongReason,
  limitCount,
  limitMeta,
  relativeTime,
  render,
  runReport,
  runsSection,
  statusBar,
  unblockHash,
} from "../../static/js/views/status.js";
import { createBatch } from "../../static/js/views/batch.js";
import { readModules } from "../support/sources.js";
import { ownText, settle as tick, tipOf, walker } from "../support/helpers.js";

const ev = (at, kind, extra = {}) => ({
  at,
  kind,
  actor: { kind: "agent", name: "claude-code" },
  text: "",
  ...extra,
});

test("relativeTime picks the largest whole unit", () => {
  const now = new Date("2026-11-27T12:00:00Z");
  assert.equal(relativeTime("2026-11-27T11:59:30Z", now), "just now");
  assert.equal(relativeTime("2026-11-27T11:55:00Z", now), "5 minutes ago");
  assert.equal(relativeTime("2026-11-27T09:00:00Z", now), "3 hours ago");
  assert.equal(relativeTime("2026-11-26T10:00:00Z", now), "yesterday");
  assert.equal(relativeTime("2026-11-23T09:01:00Z", now), "4 days ago");
  assert.equal(relativeTime("2026-11-10T09:00:00Z", now), "2 weeks ago");
});

test("render sends an empty server to the board", async () => {
  const api = createFakeApi();
  const went = [];
  const stop = render(null, {
    api,
    route: { params: { status: "blocked" }, query: new URLSearchParams() },
    go: (hash) => went.push(hash),
    toast() {},
  });
  await new Promise((resolve) => setTimeout(resolve, 0));
  assert.deepEqual(went, ["#/board"]);
  assert.deepEqual(
    api.calls.map((c) => c.method),
    ["listRepos"],
  );
  stop();
});

test("status bar keeps the off-board links and drop rail; the navbar has the rest", () => {
  class Node {
    constructor(tag) {
      Object.assign(this, { tag, attrs: {}, children: [], dataset: {} });
      this.className = "";
    }
    setAttribute(k, v) {
      this.attrs[k] = v;
    }
    addEventListener() {}
    append(...nodes) {
      this.children.push(...nodes);
    }
  }
  const walk = walker(Node);
  globalThis.document = {
    createElement: (tag) => new Node(tag),
    createElementNS: (_ns, tag) => new Node(tag),
    createTextNode: (text) => ({ text }),
  };
  const filter = { repo: "AB12CD34", type: [] };
  const bar = statusBar({
    filter,
    status: "blocked",
    side: [{ status: "blocked" }, { status: "closed" }, { status: "closed" }],
  });
  assert.equal(bar.className, "toolbar subbar");
  const [lead] = bar.children;
  assert.equal(bar.children.length, 1);
  assert.equal(lead.className, "toolbar-lead");
  assert.ok(walk(lead).some((n) => n.className === "side-links"));
  assert.ok(walk(lead).some((n) => n.className === "drop-rail"));
  const current = walk(lead).find((n) => n.attrs["aria-current"] === "page");
  assert.equal(current.dataset.status, "blocked");
  assert.equal(
    walk(bar).some((n) => /repo-picker|icon-button/.test(n.className)),
    false,
  );
  const closed = statusBar({ filter, status: "closed", side: [] });
  assert.equal(
    walk(closed).some((n) => n.className === "drop-rail"),
    false,
  );
});

test("unblockHash opens the card modal on the unblock form", () => {
  assert.equal(
    unblockHash({ key: "CO-3F9A1B2C-5" }),
    "#/card/CO-3F9A1B2C-5?action=unblock",
  );
});

test("a blocked row carries its type and leads with the type's icon", () => {
  class Node {
    constructor(tag) {
      Object.assign(this, { tag, attrs: {}, children: [], dataset: {} });
      this.className = "";
    }
    setAttribute(k, v) {
      this.attrs[k] = v;
    }
    addEventListener() {}
    append(...nodes) {
      this.children.push(...nodes);
    }
  }
  globalThis.document = {
    createElement: (tag) => new Node(tag),
    createElementNS: (_ns, tag) => new Node(tag),
    createTextNode: (text) => ({ text }),
  };
  for (const type of TYPES) {
    const row = blockedRow({
      key: "CO-AB12CD34-5",
      type,
      status: "blocked",
      subject: "s",
      updatedAt: "2026-11-20T09:00:00Z",
      activity: [],
    });
    assert.equal(row.dataset.type, type);
    const [head] = row.children;
    const [mark] = head.children;
    assert.equal(mark.className, `type type-${type}`);
    assert.equal(mark.children[0].attrs.class, `icon icon-${type}`);
  }
});

// A minimal DOM for the view's h() calls; text() reads a node's text back.
function stubDocument() {
  class Node {
    constructor(tag) {
      Object.assign(this, { tag, attrs: {}, children: [], dataset: {} });
      this.className = "";
    }
    setAttribute(k, v) {
      this.attrs[k] = v;
    }
    addEventListener() {}
    append(...nodes) {
      this.children.push(...nodes);
    }
  }
  globalThis.document = {
    createElement: (tag) => new Node(tag),
    createElementNS: (_ns, tag) => new Node(tag),
    createTextNode: (text) => ({ text }),
  };
  const all = walker(Node);
  const text = (node) =>
    node instanceof Node ? node.children.map(text).join("") : node.text;
  const find = (root, cls) =>
    all(root).filter((n) => n.className.split(" ").includes(cls));
  return { find, text };
}

const RUN = {
  id: 7,
  repo: "AB12CD34",
  agent: "claude-m3x9",
  run: "nightly",
  reason: "backlog empty",
  text: "## Summary\n\nTwo cards worked.",
  cards: [
    { key: "CO-AB12CD34-5", outcome: "landed" },
    { key: "CO-AB12CD34-6", outcome: "blocked", reason: "needs a human" },
  ],
  at: "2026-11-30T09:00:00Z",
};

test("a run report shows its name, time, reason, text and each card", () => {
  const { find, text } = stubDocument();
  const el = runReport(RUN);
  assert.equal(el.dataset.id, "7");
  assert.equal(text(find(el, "run-name")[0]), "nightly");
  const [when] = find(el, "run-when");
  assert.equal(when.attrs.datetime, RUN.at);
  assert.equal(when.attrs.title, undefined, "no native title");
  assert.ok(text(find(when, "tip")[0]));
  assert.equal(text(find(el, "run-reason")[0]), "Ended: backlog empty");
  assert.match(text(find(el, "run-text")[0]), /Two cards worked/);
  const cards = find(el, "run-card");
  assert.deepEqual(
    cards.map((c) => [
      c.dataset.outcome,
      ownText(find(c, "tile-key")[0]),
      find(c, "tile-key")[0].attrs.href,
      text(find(c, "run-outcome")[0]),
      find(c, "run-card-reason").map(text).join(""),
    ]),
    [
      ["landed", "CO-5", "#/card/CO-AB12CD34-5", "landed", ""],
      ["blocked", "CO-6", "#/card/CO-AB12CD34-6", "blocked", "needs a human"],
    ],
  );
});

test("a run report without text or cards shows only its head and reason", () => {
  const { find } = stubDocument();
  const el = runReport({ ...RUN, text: "", cards: [] });
  assert.equal(find(el, "run-text").length, 0);
  assert.equal(find(el, "run-cards").length, 0);
  assert.equal(find(el, "run-reason").length, 1);
});

test("the runs section lists reports or says there are none", () => {
  const { find, text } = stubDocument();
  const listed = runsSection([RUN, { ...RUN, id: 8 }]);
  assert.equal(text(find(listed, "runs-title")[0]), "Recent runs");
  assert.equal(find(listed, "run-report").length, 2);
  const empty = runsSection([]);
  assert.equal(find(empty, "run-report").length, 0);
  assert.equal(text(find(empty, "empty")[0]), "No run reports yet.");
});

test("render shows the repo's runs below the closed list", async () => {
  const { find, text } = stubDocument();
  const api = createFakeApi({
    repos: [{ hash: "AB12CD34", name: "a" }],
    runs: { AB12CD34: [RUN] },
  });
  const root = document.createElement("div");
  root.replaceChildren = function () {
    this.children = [];
  };
  root.querySelector = () => null;
  const stop = render(root, {
    api,
    route: {
      params: { status: "closed" },
      query: new URLSearchParams("repo=AB12CD34"),
    },
    go() {},
    toast() {},
  });
  await new Promise((resolve) => setTimeout(resolve, 0));
  stop();
  assert.ok(api.calls.some((c) => c.method === "listRuns"));
  const [report] = find(root, "run-report");
  assert.equal(text(find(report, "run-name")[0]), "nightly");
  await assert.rejects(api.listRuns({ repo: "FFFFFFFF" }), {
    code: "not_found",
  });
});

test("the Blocked and Closed pages' title explains its status on hover and focus", async () => {
  for (const status of ["blocked", "closed"]) {
    const { find, text } = stubDocument();
    const api = createFakeApi({ repos: [{ hash: "AB12CD34", name: "a" }] });
    const root = document.createElement("div");
    root.replaceChildren = function () {
      this.children = [];
    };
    root.querySelector = () => null;
    root.querySelectorAll = () => [];
    const stop = render(root, {
      api,
      route: {
        params: { status },
        query: new URLSearchParams("repo=AB12CD34"),
      },
      go() {},
      toast() {},
    });
    await new Promise((resolve) => setTimeout(resolve, 0));
    stop();
    const [title] = find(root, "page-title");
    const [host] = title.children;
    assert.equal(host.className, "stage");
    assert.equal(host.attrs.tabindex, "0");
    const id = `stage-tip-page-${status}`;
    assert.equal(host.attrs["aria-describedby"], id);
    const tip = host.children.find((c) => c.className === "tip");
    assert.equal(tip.attrs.id, id);
    assert.equal(tip.attrs["aria-hidden"], "true");
    assert.equal(
      host.children[0].text,
      status === "blocked" ? "Blocked" : "Closed",
    );
    assert.match(
      text(tip),
      status === "blocked" ? /without a human/ : /it is final/,
    );
  }
});

// A blocked card as a list sends it: no activity, and as lastBlock the latest
// of its events that moved it into blocked, as the server keeps it.
const blockedCard = (activity, extra = {}) => {
  const move = activity.findLast((a) => a.to === "blocked");
  return {
    key: "CO-AB12CD34-5",
    type: "task",
    status: "blocked",
    subject: "s",
    updatedAt: "2026-11-24T09:00:00Z",
    ...(move && { lastBlock: { at: move.at, text: move.text } }),
    ...extra,
  };
};

test("a blocked row shows the text of a block or a failed verification", () => {
  const { uninstall } = installDom();
  try {
    for (const kind of ["block", "fail"]) {
      const row = blockedRow(
        blockedCard([
          ev("2026-11-23T09:00:00Z", kind, {
            from: "verifying",
            to: "blocked",
            text: `Needs a ${kind} example`,
          }),
        ]),
      );
      const reason = row.querySelector(".block-reason");
      assert.equal(reason.className, "markdown block-reason");
      assert.equal(reason.textContent, `Needs a ${kind} example`);
      assert.equal(row.querySelector(".block-reason-none"), null);
      assert.equal(
        row.querySelector(".blocked-when").attrs.datetime,
        "2026-11-23T09:00:00Z",
      );
    }
  } finally {
    uninstall();
  }
});

test("a review-limit row shows the reviewer's comment, not the notice", () => {
  const { uninstall } = installDom();
  try {
    const row = blockedRow(
      blockedCard(
        [
          ev("2026-11-23T09:00:00Z", "block", {
            from: "verifying",
            to: "blocked",
            text: "Rename the `--x` flag.",
          }),
          ev("2026-11-23T09:00:00Z", "block", {
            text: "Review round limit reached",
          }),
        ],
        { blockCause: "review_limit" },
      ),
    );
    const reason = row.querySelector(".block-reason");
    assert.equal(reason.textContent, "Rename the --x flag.");
    assert.ok(reason.querySelector("code"));
    const chip = row.querySelector(".cause-chip");
    assert.equal(chip.textContent, "Review round limit reached");
    assert.doesNotMatch(
      row.textContent.replace(chip.textContent, ""),
      /Review round limit reached/,
    );
  } finally {
    uninstall();
  }
});

test("a blocked row without a reason says none was recorded", () => {
  const { uninstall } = installDom();
  try {
    const blank = ev("2026-11-23T09:00:00Z", "block", { to: "blocked" });
    for (const activity of [[], [blank]]) {
      const view = blockReasonView(blockedCard(activity));
      assert.equal(view.className, "block-reason block-reason-none");
      assert.equal(view.textContent, "No block reason recorded");
    }
  } finally {
    uninstall();
  }
});

test("isLongReason folds many lines, many characters or fenced code", () => {
  assert.equal(isLongReason("short"), false);
  assert.equal(isLongReason("a\nb\nc"), false);
  assert.equal(isLongReason("1\n2\n3\n4\n5\n6\n7"), true);
  assert.equal(isLongReason("x".repeat(401)), true);
  assert.equal(isLongReason("Tasks:\n\n```json\n[]\n```"), true);
});

test("a long reason folds behind its gist and renders fenced code", () => {
  const { uninstall } = installDom();
  try {
    const text =
      'Proposed tasks <b>now</b>.\n\n```json\n[{"type": "task"}]\n```';
    const view = blockReasonView(
      blockedCard(
        [
          ev("2026-11-23T09:00:00Z", "block", {
            from: "planning",
            to: "blocked",
            text,
          }),
        ],
        { blockCause: "proposal" },
      ),
    );
    assert.equal(view.tag, "details");
    assert.equal(view.className, "block-reason-fold");
    assert.equal(view.open ?? false, false);
    const summary = view.querySelector("summary");
    assert.equal(summary.className, "block-reason-summary");
    assert.equal(
      summary.querySelector(".block-reason-gist").textContent,
      "Proposed tasks <b>now</b>.",
    );
    assert.equal(
      summary.querySelector(".block-reason-expand").textContent,
      "Show the full reason",
    );
    const body = view.querySelector(".block-reason");
    assert.equal(
      body.querySelector("pre code").textContent.trim(),
      '[{"type": "task"}]',
    );
    assert.equal(body.querySelector("b"), null);
  } finally {
    uninstall();
  }
});

test("a blocked row has no hover tip of its own", () => {
  const { uninstall } = installDom();
  try {
    const row = blockedRow(
      blockedCard([
        ev("2026-11-23T09:00:00Z", "block", { to: "blocked", text: "why" }),
      ]),
    );
    assert.equal(row.dataset.holdTip, undefined);
    assert.equal(
      row.children.some((c) => c.className === "tip"),
      false,
    );
    assert.equal(row.querySelector("#block-tip-CO-AB12CD34-5"), null);
    assert.equal(
      row.querySelector(".card-subject").attrs["aria-describedby"],
      undefined,
    );
  } finally {
    uninstall();
  }
});

test("the status bar's Blocked link shows the blocked cards' reasons", () => {
  const { uninstall } = installDom();
  try {
    const bar = statusBar({
      filter: { repo: "AB12CD34", type: [] },
      status: "closed",
      side: [
        { key: "CO-AB12CD34-1", status: "blocked", activity: [] },
        { key: "CO-AB12CD34-2", status: "closed", activity: [] },
      ],
    });
    const link = bar.querySelector(".side-blocked");
    assert.equal(link.attrs["aria-describedby"], "side-tip-blocked");
    assert.equal(link.querySelectorAll(".side-tip-line").length, 1);
  } finally {
    uninstall();
  }
});

const causeCard = (id, blockCause) =>
  blockedCard([], { key: `CO-AB12CD34-${id}`, blockCause });

test("blockedSections puts decisions first, then limits, each with its count", () => {
  const { uninstall } = installDom();
  try {
    assert.deepEqual(BLOCK_GROUPS, ["decision", "limit"]);
    const sections = blockedSections([
      causeCard(1, "retry_limit"),
      causeCard(2, "question"),
      causeCard(3, null),
      causeCard(4, "merge_limit"),
      causeCard(5, "nonsense"),
    ]);
    assert.deepEqual(
      sections.map((s) => s.dataset.group),
      ["decision", "limit"],
    );
    const [decision, limit] = sections;
    const title = decision.querySelector(".blocked-group-title");
    assert.equal(title.textContent, "Needs a decision 3");
    assert.equal(title.querySelector(".count").textContent, "3");
    assert.equal(
      decision.getAttribute("aria-labelledby"),
      title.getAttribute("id"),
    );
    assert.equal(
      limit.querySelector(".blocked-group-title").textContent,
      "Hit a limit 2",
    );
    const keys = (s) =>
      [...s.querySelectorAll(".status-list > .blocked-row")].map(
        (r) => r.dataset.key,
      );
    assert.deepEqual(keys(decision), [
      "CO-AB12CD34-2",
      "CO-AB12CD34-3",
      "CO-AB12CD34-5",
    ]);
    assert.deepEqual(keys(limit), ["CO-AB12CD34-1", "CO-AB12CD34-4"]);
    for (const s of sections)
      assert.equal(
        s.querySelectorAll(".unblock-button").length,
        keys(s).length,
      );
  } finally {
    uninstall();
  }
});

test("an empty group still shows, saying it has no cards", () => {
  const { uninstall } = installDom();
  try {
    const [decision, limit] = blockedSections([causeCard(1, "question")]);
    assert.equal(decision.querySelector(".empty"), null);
    assert.equal(limit.querySelector(".status-list"), null);
    assert.equal(limit.querySelector(".empty").textContent, "No cards here.");
    assert.equal(limit.querySelector(".count").textContent, "0");
    setLocale("zh-TW");
    try {
      const [none, hit] = blockedSections([]);
      assert.equal(none.querySelector(".empty").textContent, "沒有項目。");
      assert.match(
        none.querySelector(".blocked-group-title").textContent,
        /需要人決定/,
      );
      assert.match(
        hit.querySelector(".blocked-group-title").textContent,
        /撞到上限/,
      );
    } finally {
      setLocale("en");
    }
  } finally {
    uninstall();
  }
});

test("render shows both groups on the Blocked page and lets each list's rows be dragged", async () => {
  const { uninstall } = installDom();
  try {
    const R = "AB12CD34";
    const card = (id, blockCause) => ({
      key: `CO-${R}-${id}`,
      repo: R,
      id,
      type: "task",
      subject: `s${id}`,
      status: "blocked",
      blockCause,
    });
    const api = createFakeApi({
      repos: [{ hash: R, name: "a" }],
      cards: [card(1, "retry_limit"), card(2, "question"), card(3, null)],
    });
    const root = document.createElement("div");
    document.body.append(root);
    const stop = render(root, {
      api,
      route: {
        params: { status: "blocked" },
        query: new URLSearchParams(`repo=${R}`),
      },
      go() {},
      toast() {},
    });
    await new Promise((resolve) => setTimeout(resolve, 0));
    const groups = [...root.querySelectorAll(".blocked-group")];
    assert.deepEqual(
      groups.map((g) => g.dataset.group),
      ["decision", "limit"],
    );
    const lists = [...root.querySelectorAll(".status-list")];
    assert.equal(lists.length, 2);
    for (const list of lists)
      assert.ok(list.listeners.dragstart?.length > 0, "drag is enabled");
    assert.equal(
      root.querySelector(".side-blocked .count").textContent,
      "3",
      "the Blocked count stays the whole list",
    );
    stop();
  } finally {
    uninstall();
  }
});

test("each blocked row names its cause in a chip coloured by its group", () => {
  const { uninstall } = installDom();
  try {
    const chip = (blockCause) =>
      blockedRow(causeCard(1, blockCause)).querySelector(
        ".blocked-head > .cause-chip",
      );
    for (const [cause, label, group] of [
      ["retry_limit", "Retry limit reached", "limit"],
      ["merge_limit", "Merge check limit reached", "limit"],
      ["review_limit", "Review round limit reached", "decision"],
      ["question", "Question for a human", "decision"],
      [null, "Blocked", "decision"],
      [undefined, "Blocked", "decision"],
      ["nonsense", "Blocked", "decision"],
    ]) {
      const el = chip(cause);
      assert.equal(el.textContent, label, String(cause));
      assert.equal(el.dataset.group, group, String(cause));
    }
  } finally {
    uninstall();
  }
});

test("the cause chip is translated, the reason text is not", () => {
  const { uninstall } = installDom();
  setLocale("zh-TW");
  try {
    const row = blockedRow(
      blockedCard(
        [
          ev("2026-11-23T09:00:00Z", "block", {
            from: "processing",
            to: "blocked",
            text: "Retry limit reached after 3 tries",
          }),
        ],
        { blockCause: "retry_limit" },
      ),
    );
    assert.equal(row.querySelector(".cause-chip").textContent, "重試次數用盡");
    assert.equal(
      row.querySelector(".block-reason").textContent,
      "Retry limit reached after 3 tries",
    );
    assert.equal(
      blockedRow(causeCard(2, null)).querySelector(".cause-chip").textContent,
      "已阻擋",
    );
  } finally {
    setLocale("en");
    uninstall();
  }
});

// The Blocked page's sections with a batch: two repos' limit cards and one
// decision card.
function batchPage(actions = []) {
  const batch = createBatch();
  const cards = [
    { ...causeCard(1, "retry_limit"), repo: "AB12CD34" },
    { ...causeCard(2, "merge_limit"), repo: "AB12CD34" },
    { ...causeCard(3, "retry_limit"), key: "CO-FF00FF00-3", repo: "FF00FF00" },
    { ...causeCard(4, "question"), repo: "AB12CD34" },
  ];
  const sections = blockedSections(cards, { batch, actions });
  const [decision, limit] = sections;
  const box = (section, key) =>
    section.querySelector(`.blocked-row[data-key="${key}"] .blocked-select`);
  const pick = (section, key, on = true) => {
    const el = box(section, key);
    el.checked = on;
    el.dispatchEvent({ type: "change" });
  };
  const checked = () =>
    sections
      .flatMap((s) => [...s.querySelectorAll(".blocked-select")])
      .filter((b) => b.checked)
      .map((b) => b.closest(".blocked-row").dataset.key);
  return { batch, decision, limit, box, pick, checked };
}

test("without a batch the rows have no checkbox and the groups no bar", () => {
  const { uninstall } = installDom();
  try {
    const sections = blockedSections([causeCard(1, "retry_limit")]);
    for (const s of sections) {
      assert.equal(s.querySelector(".blocked-select"), null);
      assert.equal(s.querySelector(".batch-bar"), null);
    }
  } finally {
    uninstall();
  }
});

test("each blocked row has a checkbox; picks stay in one repo and one group", () => {
  const { uninstall } = installDom();
  try {
    const { decision, limit, box, pick, checked } = batchPage();
    assert.equal(
      box(limit, "CO-AB12CD34-1").getAttribute("aria-label"),
      "Pick CO-1",
    );
    assert.equal(decision.querySelectorAll(".batch-bar").length, 1);
    // Until a card is picked the bar says so, and offers only Select all.
    assert.equal(limit.querySelector(".batch-bar").dataset.count, "0");
    pick(limit, "CO-AB12CD34-1");
    pick(limit, "CO-AB12CD34-2");
    assert.deepEqual(checked(), ["CO-AB12CD34-1", "CO-AB12CD34-2"]);
    assert.equal(limit.querySelector(".batch-count").textContent, "2 picked");
    assert.equal(limit.querySelector(".batch-bar").dataset.count, "2");
    assert.ok(
      limit
        .querySelector('.blocked-row[data-key="CO-AB12CD34-1"]')
        .classList.contains("picked"),
    );
    pick(limit, "CO-FF00FF00-3");
    assert.deepEqual(checked(), ["CO-FF00FF00-3"], "another repo clears");
    pick(decision, "CO-AB12CD34-4");
    assert.deepEqual(checked(), ["CO-AB12CD34-4"], "another group clears");
    assert.equal(limit.querySelector(".batch-count").textContent, "0 picked");
    assert.equal(
      decision.querySelector(".batch-count").textContent,
      "1 picked",
    );
    pick(decision, "CO-AB12CD34-4", false);
    assert.deepEqual(checked(), []);
  } finally {
    uninstall();
  }
});

test("each group's bar selects all of one repo and clears the picks", () => {
  const { uninstall } = installDom();
  try {
    const { limit, decision, pick, checked } = batchPage();
    const clear = limit.querySelector(".batch-clear");
    assert.equal(clear.getAttribute("disabled"), "", "nothing to clear yet");
    limit.querySelector(".batch-all").click();
    assert.deepEqual(checked(), ["CO-AB12CD34-1", "CO-AB12CD34-2"]);
    assert.equal(clear.disabled, false);
    pick(limit, "CO-FF00FF00-3");
    limit.querySelector(".batch-all").click();
    assert.deepEqual(checked(), ["CO-FF00FF00-3"], "keeps the picked repo");
    decision.querySelector(".batch-all").click();
    assert.deepEqual(checked(), ["CO-AB12CD34-4"]);
    decision.querySelector(".batch-clear").click();
    assert.deepEqual(checked(), []);
    assert.equal(decision.querySelector(".batch-clear").disabled, true);
  } finally {
    uninstall();
  }
});

test("a batch action runs card by card, lists the results, drops the done rows and keeps failures picked", async () => {
  const { uninstall } = installDom();
  try {
    const calls = [];
    let release;
    const gate = new Promise((r) => (release = r));
    const action = {
      name: "retry",
      icon: "retry",
      label: "Retry picked",
      async run(card) {
        calls.push(card.key);
        await gate;
        if (card.key === "CO-AB12CD34-2")
          throw new Error("card is not blocked");
      },
    };
    const { limit, box, checked } = batchPage([action]);
    const go = limit.querySelector('.batch-action[data-action="retry"]');
    assert.equal(go.getAttribute("aria-label"), "Retry picked");
    assert.equal(go.getAttribute("disabled"), "", "nothing picked yet");
    limit.querySelector(".batch-all").click();
    assert.equal(go.disabled, false);
    go.click();
    assert.equal(go.disabled, true, "no second run while one goes");
    assert.equal(limit.querySelector(".batch-all").disabled, true);
    assert.equal(box(limit, "CO-AB12CD34-1").disabled, true);
    assert.equal(limit.getAttribute("aria-busy"), "true");
    go.disabled = false;
    go.click();
    release();
    await tick();
    await tick();
    assert.deepEqual(calls, ["CO-AB12CD34-1", "CO-AB12CD34-2"]);
    assert.equal(limit.getAttribute("aria-busy"), null);
    assert.equal(
      limit.querySelector('.blocked-row[data-key="CO-AB12CD34-1"]'),
      null,
      "the done card leaves the page",
    );
    assert.deepEqual(checked(), ["CO-AB12CD34-2"], "the failure stays picked");
    assert.equal(limit.querySelector(".count").textContent, "2");
    const results = limit.querySelector(".batch-results-slot .batch-results");
    assert.equal(
      results
        .querySelector(".batch-summary")
        .textContent.startsWith("1 done, 1 failed"),
      true,
    );
    assert.equal(
      results.querySelector('[data-ok="false"] .batch-reason').textContent,
      "Card is not blocked",
    );
    results.querySelector(".batch-dismiss").click();
    assert.equal(limit.querySelector(".batch-results"), null);
  } finally {
    uninstall();
  }
});

test("the picks and results outlive a redraw and the bar speaks zh-TW", () => {
  const { uninstall } = installDom();
  setLocale("zh-TW");
  try {
    const batch = createBatch();
    const cards = [causeCard(1, "retry_limit"), causeCard(2, "retry_limit")];
    batch.toggle(cards[1], "limit", true);
    batch.state.results = {
      group: "limit",
      list: [{ card: cards[0], ok: true, error: null }],
    };
    const [, limit] = blockedSections(cards, { batch });
    assert.equal(
      limit.querySelector(
        '.blocked-row[data-key="CO-AB12CD34-2"] .blocked-select',
      ).checked,
      true,
    );
    assert.equal(limit.querySelector(".batch-count").textContent, "已選 1 張");
    assert.equal(
      limit.querySelector(".batch-all").getAttribute("aria-label"),
      "全選",
    );
    assert.equal(
      limit.querySelector(".batch-clear").getAttribute("aria-label"),
      "清除選取",
    );
    assert.equal(
      limit.querySelector(".batch-bar").getAttribute("aria-label"),
      "選取「撞到上限」的卡片",
    );
    assert.ok(limit.querySelector(".batch-results"));
  } finally {
    setLocale("en");
    uninstall();
  }
});

test("render keeps a pick across a live redraw and drops one that left", async () => {
  const { uninstall } = installDom();
  try {
    const R = "AB12CD34";
    const card = (id) => ({
      key: `CO-${R}-${id}`,
      repo: R,
      id,
      type: "task",
      subject: `s${id}`,
      status: "blocked",
      blockCause: "retry_limit",
    });
    const api = createFakeApi({
      repos: [{ hash: R, name: "a" }],
      cards: [card(1), card(2)],
    });
    const root = document.createElement("div");
    document.body.append(root);
    const stop = render(root, {
      api,
      route: {
        params: { status: "blocked" },
        query: new URLSearchParams(`repo=${R}`),
      },
      go() {},
      toast() {},
    });
    await tick();
    root.querySelector('[data-group="limit"] .batch-all').click();
    await api.close(`CO-${R}-1`, "done elsewhere");
    await tick();
    await tick();
    const picked = [...root.querySelectorAll(".blocked-select")]
      .filter((b) => b.checked)
      .map((b) => b.closest(".blocked-row").dataset.key);
    assert.deepEqual(picked, [`CO-${R}-2`]);
    stop();
  } finally {
    uninstall();
  }
});

// The Blocked page's sections with the retry action over a fake unblock.
function retryPage(cards) {
  const calls = [];
  const api = {
    async unblock(key, to, text) {
      calls.push({ key, to, text });
      if (key === "CO-AB12CD34-2") throw new Error("card is not blocked");
    },
  };
  const batch = createBatch();
  cards = cards.map((c) => ({ repo: "AB12CD34", ...c }));
  const [decision, limit] = blockedSections(cards, {
    batch,
    actions: [batchRetry(api)],
  });
  const pick = (key) => {
    const box = limit.querySelector(
      `.blocked-row[data-key="${key}"] .blocked-select`,
    );
    box.checked = true;
    box.dispatchEvent({ type: "change" });
  };
  const retry = () => limit.querySelector('.batch-action[data-action="retry"]');
  const type = (text) => {
    const area = limit.querySelector(".batch-form .batch-text");
    area.value = text;
    area.dispatchEvent({ type: "input" });
  };
  const send = () => limit.querySelector(".batch-form .batch-send");
  return { calls, decision, limit, pick, retry, type, send };
}

test("retry is offered only in the limit group", () => {
  const { uninstall } = installDom();
  try {
    const { decision, retry } = retryPage([
      causeCard(1, "retry_limit"),
      causeCard(4, "question"),
    ]);
    assert.ok(retry());
    assert.equal(retry().getAttribute("aria-label"), "Retry picked");
    assert.ok(decision.querySelector(".batch-bar"));
    assert.equal(decision.querySelector(".batch-action"), null);
  } finally {
    uninstall();
  }
});

test("retry asks for one shared comment and cannot send it empty", async () => {
  const { uninstall } = installDom();
  try {
    const { calls, limit, pick, retry, type, send } = retryPage([
      causeCard(1, "retry_limit"),
      causeCard(3, "retry_limit"),
    ]);
    assert.equal(retry().getAttribute("disabled"), "", "nothing picked");
    pick("CO-AB12CD34-1");
    retry().click();
    const form = limit.querySelector(".batch-form");
    assert.ok(form, "the comment form opens");
    assert.equal(document.activeElement, form.querySelector(".batch-text"));
    assert.equal(send().disabled, true, "an empty comment cannot be sent");
    send().click();
    type("   ");
    assert.equal(send().disabled, true, "only spaces is empty");
    assert.deepEqual(calls, []);
    form
      .querySelector('.batch-form-actions button[aria-label="Cancel"]')
      .click();
    assert.equal(limit.querySelector(".batch-form"), null, "cancel closes it");
    retry().click();
    pick("CO-AB12CD34-3");
    type("  limit raised  ");
    assert.equal(send().disabled, false);
    assert.equal(
      limit.querySelector(".batch-warn").textContent,
      "",
      "no merge-limit card, no warning",
    );
    send().click();
    await tick();
    await tick();
    assert.deepEqual(calls, [
      { key: "CO-AB12CD34-1", to: "queued", text: "limit raised" },
      { key: "CO-AB12CD34-3", to: "queued", text: "limit raised" },
    ]);
    assert.equal(limit.querySelector(".batch-form"), null, "sending closes it");
    assert.equal(limit.querySelectorAll(".blocked-row").length, 0);
  } finally {
    uninstall();
  }
});

test("retry cannot run while an epic or story is picked", () => {
  const { uninstall } = installDom();
  try {
    const { limit, pick, retry } = retryPage([
      causeCard(1, "retry_limit"),
      { ...causeCard(6, "retry_limit"), type: "story" },
    ]);
    pick("CO-AB12CD34-1");
    assert.equal(retry().disabled, false);
    assert.equal(limit.querySelector(".batch-note").textContent, "");
    pick("CO-AB12CD34-6");
    assert.equal(retry().disabled, true);
    assert.match(
      limit.querySelector(".batch-note").textContent,
      /epic or story cannot be retried/,
    );
  } finally {
    uninstall();
  }
});

test("retry warns before sending that a merge-limit card loses its pass", () => {
  const { uninstall } = installDom();
  try {
    const { limit, pick, retry } = retryPage([
      causeCard(1, "retry_limit"),
      causeCard(2, "merge_limit"),
    ]);
    pick("CO-AB12CD34-1");
    retry().click();
    const warn = () => limit.querySelector(".batch-warn").textContent;
    assert.equal(warn(), "");
    pick("CO-AB12CD34-2");
    assert.match(warn(), /clears its pass result, so it is verified again/);
  } finally {
    uninstall();
  }
});

test("a card handled elsewhere fails with its reason; the others still retry", async () => {
  const { uninstall } = installDom();
  try {
    const { calls, limit, pick, retry, type, send } = retryPage([
      causeCard(1, "retry_limit"),
      causeCard(2, "merge_limit"),
      causeCard(3, "retry_limit"),
    ]);
    limit.querySelector(".batch-all").click();
    retry().click();
    type("go again");
    send().click();
    await tick();
    await tick();
    assert.equal(calls.length, 3);
    const results = limit.querySelector(".batch-results");
    assert.ok(
      results
        .querySelector(".batch-summary")
        .textContent.startsWith("2 done, 1 failed"),
    );
    assert.equal(
      results.querySelector('[data-ok="false"] .batch-reason').textContent,
      "Card is not blocked",
    );
    assert.deepEqual(
      [...limit.querySelectorAll(".blocked-row")].map((r) => r.dataset.key),
      ["CO-AB12CD34-2"],
    );
  } finally {
    uninstall();
  }
});

test("the retry form speaks zh-TW", () => {
  const { uninstall } = installDom();
  setLocale("zh-TW");
  try {
    const { limit, pick, retry } = retryPage([causeCard(2, "merge_limit")]);
    assert.equal(retry().getAttribute("aria-label"), "重試選取的卡片");
    pick("CO-AB12CD34-2");
    retry().click();
    assert.match(
      limit.querySelector(".batch-form .field-label").textContent,
      /共用的 comment/,
    );
    assert.match(
      limit.querySelector(".batch-warn").textContent,
      /清除它的 pass 結果並重新驗證/,
    );
  } finally {
    setLocale("en");
    uninstall();
  }
});

test("render retries picked limit cards through the API to queued", async () => {
  const { uninstall } = installDom();
  try {
    const R = "AB12CD34";
    const card = (id) => ({
      key: `CO-${R}-${id}`,
      repo: R,
      id,
      type: "task",
      subject: `s${id}`,
      status: "blocked",
      blockCause: "retry_limit",
    });
    const api = createFakeApi({
      repos: [{ hash: R, name: "a" }],
      cards: [card(1), card(2)],
    });
    const root = document.createElement("div");
    document.body.append(root);
    const stop = render(root, {
      api,
      route: {
        params: { status: "blocked" },
        query: new URLSearchParams(`repo=${R}`),
      },
      go() {},
      toast() {},
    });
    await tick();
    const limit = () => root.querySelector('[data-group="limit"]');
    limit().querySelector(".batch-all").click();
    limit().querySelector('.batch-action[data-action="retry"]').click();
    await api.close(`CO-${R}-2`, "done elsewhere");
    await tick();
    const area = limit().querySelector(".batch-text");
    assert.ok(area, "a live change waits for the open form");
    area.value = "raised";
    area.dispatchEvent({ type: "input" });
    limit().querySelector(".batch-send").click();
    for (let i = 0; i < 6; i++) await tick();
    const got = await api.getCard(`CO-${R}-1`);
    assert.equal(got.status, "queued");
    const failed = root.querySelector('.batch-result[data-ok="false"]');
    assert.equal(failed?.dataset.key, `CO-${R}-2`);
    stop();
  } finally {
    uninstall();
  }
});

// The Blocked page's sections with the close action over a fake close: card 2
// was handled elsewhere, card 1 is the base of open card 7 (not on the page).
function closePage(cards, open = []) {
  const calls = [];
  const api = {
    async close(key, text) {
      calls.push({ key, text });
      if (key === "CO-AB12CD34-2")
        throw new Error("cannot close a closed card");
      return {
        key,
        stackedBlocked: open
          .filter((c) => c.stackedOn === key)
          .map((c) => c.key),
      };
    },
  };
  const batch = createBatch();
  cards = cards.map((c) => ({ repo: "AB12CD34", ...c }));
  const [decision, limit] = blockedSections(cards, {
    batch,
    actions: [batchRetry(api), batchClose(api, { open })],
  });
  const section = { decision, limit };
  const pick = (group, key) => {
    const box = section[group].querySelector(
      `.blocked-row[data-key="${key}"] .blocked-select`,
    );
    box.checked = true;
    box.dispatchEvent({ type: "change" });
  };
  const close = (group) =>
    section[group].querySelector('.batch-action[data-action="close"]');
  const type = (group, text) => {
    const area = section[group].querySelector(".batch-form .batch-text");
    area.value = text;
    area.dispatchEvent({ type: "input" });
  };
  const send = (group) =>
    section[group].querySelector(".batch-form .batch-send");
  return { calls, decision, limit, pick, close, type, send };
}

const openCard = (id, stackedOn, status = "processing") => ({
  key: `CO-AB12CD34-${id}`,
  repo: "AB12CD34",
  id,
  type: "task",
  status,
  stackedOn,
});

test("close is offered in both groups and cannot send an empty comment", async () => {
  const { uninstall } = installDom();
  try {
    const { calls, decision, limit, pick, close, type, send } = closePage([
      causeCard(1, "question"),
      causeCard(3, "retry_limit"),
    ]);
    assert.equal(close("decision").getAttribute("aria-label"), "Close picked");
    assert.ok(close("limit"));
    assert.ok(limit.querySelector('.batch-action[data-action="retry"]'));
    for (const [group, key, el] of [
      ["decision", "CO-AB12CD34-1", decision],
      ["limit", "CO-AB12CD34-3", limit],
    ]) {
      const before = calls.length;
      pick(group, key);
      close(group).click();
      assert.ok(el.querySelector(".batch-form"), `${group} form opens`);
      assert.equal(send(group).disabled, true, "empty");
      send(group).click();
      type(group, "  ");
      assert.equal(send(group).disabled, true, "blank");
      assert.equal(calls.length, before, "nothing sent");
      type(group, "  not needed ");
      assert.equal(send(group).disabled, false);
      send(group).click();
      await tick();
      await tick();
      assert.deepEqual(calls.at(-1), { key, text: "not needed" });
      assert.equal(el.querySelectorAll(".blocked-row").length, 0);
    }
  } finally {
    uninstall();
  }
});

test("close warns that open cards stacked on a pick get blocked too", () => {
  const { uninstall } = installDom();
  try {
    const { decision, pick, close } = closePage(
      [causeCard(1, "question"), causeCard(4, "question")],
      [
        openCard(7, "CO-AB12CD34-1"),
        openCard(8, "CO-AB12CD34-1", "merged"),
        openCard(9, "CO-AB12CD34-5"),
      ],
    );
    pick("decision", "CO-AB12CD34-4");
    close("decision").click();
    const warn = () => decision.querySelector(".batch-warn").textContent;
    assert.equal(warn(), "", "no open card is stacked on CO-4");
    pick("decision", "CO-AB12CD34-1");
    assert.equal(
      warn(),
      "Open cards stacked on a picked card get blocked too: CO-7 on CO-1.",
    );
  } finally {
    uninstall();
  }
});

test("close lists the stacked cards it blocked with their base, and the failures", async () => {
  const { uninstall } = installDom();
  try {
    const { calls, decision, close, type, send } = closePage(
      [causeCard(1, "question"), causeCard(2, "question"), causeCard(4, "ci")],
      [openCard(7, "CO-AB12CD34-1"), openCard(8, "CO-AB12CD34-1")],
    );
    decision.querySelector(".batch-all").click();
    close("decision").click();
    type("decision", "superseded");
    send("decision").click();
    await tick();
    await tick();
    assert.equal(calls.length, 3, "a failure does not stop the others");
    const results = decision.querySelector(".batch-results");
    assert.ok(
      results
        .querySelector(".batch-summary")
        .textContent.startsWith("2 done, 1 failed"),
    );
    const failed = results.querySelector('.batch-result[data-ok="false"]');
    assert.equal(failed.dataset.key, "CO-AB12CD34-2");
    assert.equal(
      failed.querySelector(".batch-reason").textContent,
      "Cannot close a closed card",
    );
    assert.equal(
      results.querySelector(".batch-stacked-head").textContent,
      "Blocked because their base was closed",
    );
    assert.deepEqual(
      [...results.querySelectorAll(".batch-stacked-row")].map((r) => [
        r.dataset.key,
        r.dataset.base,
        r.querySelector(".batch-stacked-base").textContent,
      ]),
      [
        ["CO-AB12CD34-7", "CO-AB12CD34-1", "base CO-1 closed"],
        ["CO-AB12CD34-8", "CO-AB12CD34-1", "base CO-1 closed"],
      ],
    );
  } finally {
    uninstall();
  }
});

test("a close that blocked nothing stacked adds no stacked list", async () => {
  const { uninstall } = installDom();
  try {
    const { decision, pick, close, type, send } = closePage([
      causeCard(1, "question"),
    ]);
    pick("decision", "CO-AB12CD34-1");
    close("decision").click();
    type("decision", "gone");
    send("decision").click();
    await tick();
    await tick();
    assert.ok(decision.querySelector(".batch-results"));
    assert.equal(decision.querySelector(".batch-stacked"), null);
  } finally {
    uninstall();
  }
});

test("the close form and its results speak zh-TW", async () => {
  const { uninstall } = installDom();
  setLocale("zh-TW");
  try {
    const { decision, pick, close, type, send } = closePage(
      [causeCard(1, "question")],
      [openCard(7, "CO-AB12CD34-1")],
    );
    assert.equal(
      close("decision").getAttribute("aria-label"),
      "關閉選取的卡片",
    );
    pick("decision", "CO-AB12CD34-1");
    close("decision").click();
    assert.match(
      decision.querySelector(".batch-form .field-label").textContent,
      /關閉每張卡片的原因/,
    );
    assert.match(
      decision.querySelector(".batch-warn").textContent,
      /也會被 block：CO-7（疊在 CO-1）/,
    );
    type("decision", "不需要了");
    send("decision").click();
    await tick();
    await tick();
    assert.equal(
      decision.querySelector(".batch-stacked-base").textContent,
      "base CO-1 已關閉",
    );
  } finally {
    setLocale("en");
    uninstall();
  }
});

test("render closes picks through the API; the stacked cards it blocked show up as decisions", async () => {
  const { uninstall } = installDom();
  try {
    const R = "AB12CD34";
    const api = createFakeApi({
      repos: [{ hash: R, name: "a" }],
      cards: [
        {
          key: `CO-${R}-1`,
          repo: R,
          id: 1,
          type: "task",
          subject: "base",
          status: "blocked",
          blockCause: "question",
        },
        {
          key: `CO-${R}-2`,
          repo: R,
          id: 2,
          type: "task",
          subject: "stacked",
          status: "processing",
          stackedOn: `CO-${R}-1`,
        },
      ],
    });
    const root = document.createElement("div");
    document.body.append(root);
    const stop = render(root, {
      api,
      route: {
        params: { status: "blocked" },
        query: new URLSearchParams(`repo=${R}`),
      },
      go() {},
      toast() {},
    });
    await tick();
    const decision = () => root.querySelector('[data-group="decision"]');
    decision().querySelector(".batch-all").click();
    decision().querySelector('.batch-action[data-action="close"]').click();
    assert.match(
      decision().querySelector(".batch-warn").textContent,
      /CO-2 on CO-1/,
    );
    const area = decision().querySelector(".batch-text");
    area.value = "dropped";
    area.dispatchEvent({ type: "input" });
    decision().querySelector(".batch-send").click();
    for (let i = 0; i < 6; i++) await tick();
    assert.equal((await api.getCard(`CO-${R}-1`)).status, "closed");
    assert.deepEqual(
      [...decision().querySelectorAll(".blocked-row")].map(
        (r) => r.dataset.key,
      ),
      [`CO-${R}-2`],
      "the stacked card is a decision now, without a reload",
    );
    const row = decision().querySelector(".batch-stacked-row");
    assert.equal(row?.dataset.key, `CO-${R}-2`);
    assert.equal(row?.dataset.base, `CO-${R}-1`);
    stop();
  } finally {
    uninstall();
  }
});

test("a blocked goal's row offers File proposed cards only when its block proposes some", () => {
  const { uninstall } = installDom();
  try {
    const roots = JSON.stringify([{ type: "task", subject: "Do it" }]);
    const goal = (text, over = {}) => ({
      key: "CO-AB12CD34-7",
      type: "story",
      status: "blocked",
      blockCause: "proposal",
      subject: "s",
      updatedAt: "2026-11-20T09:00:00Z",
      lastBlock: { at: "2026-11-20T09:00:00Z", text },
      ...over,
    });
    const opened = [];
    const onPropose = (card, list, button) =>
      opened.push([card.key, list.length, button]);
    const row = blockedRow(goal("```json\n" + roots + "\n```"), { onPropose });
    const button = row.querySelector(".blocked-actions .proposal-button");
    assert.equal(button.getAttribute("aria-label"), "File proposed cards");
    assert.equal(
      button.querySelector(".tip").textContent,
      "File the cards this goal proposes",
    );
    button.click();
    assert.deepEqual(opened, [["CO-AB12CD34-7", 1, button]]);
    for (const card of [
      goal("```json\n[oops\n```"),
      goal("no proposal"),
      goal("```json\n" + roots + "\n```", { blockCause: "agent_failed" }),
    ])
      assert.equal(
        blockedRow(card, { onPropose }).querySelector(".proposal-button"),
        null,
      );
    assert.equal(
      blockedRow(goal("```json\n" + roots + "\n```")).querySelector(
        ".proposal-button",
      ),
      null,
      "no button without a way to open the dialog",
    );
  } finally {
    uninstall();
  }
});

// The Blocked page's sections answering in place over a fake API: each call
// is logged; a key in `fails` refuses, and getCard answers from `fresh`.
function replyPage(
  cards,
  { fails = {}, fresh = {}, saveFails = {}, review } = {},
) {
  const calls = [];
  const holds = [];
  const api = {
    listRepos: async () => [{ hash: "AB12CD34", review }],
    async updateCard(key, patch) {
      calls.push({ op: "update", key, patch });
      if (saveFails[key]) throw new Error(saveFails[key]);
    },
    async unblock(key, to, text) {
      calls.push({ op: "unblock", key, to, text });
      if (fails[key]) throw new Error(fails[key]);
    },
    async close(key, text) {
      calls.push({ op: "close", key, text });
      if (fails[key]) throw new Error(fails[key]);
    },
    async getCard(key) {
      calls.push({ op: "get", key });
      return fresh[key];
    },
  };
  cards = cards.map((c) => ({ repo: "AB12CD34", ...c }));
  const [decision, limit] = blockedSections(cards, {
    api,
    hold: (work) => {
      holds.push(work);
      return work;
    },
  });
  const row = (key) =>
    decision.querySelector(`.blocked-row[data-key="${key}"]`);
  const open = (key) => {
    row(key).querySelector(".unblock-button").click();
    return row(key).querySelector(".reply-form");
  };
  const type = (form, text) => {
    const area = form.querySelector(".reply-text");
    area.value = text;
    area.dispatchEvent({ type: "input" });
  };
  return { api, calls, holds, decision, limit, row, open, type };
}

const goalCard = (id, cause, extra = {}) => ({
  ...causeCard(id, cause),
  type: "story",
  ...extra,
});

test("defaultTarget follows the block cause", () => {
  assert.equal(defaultTarget(causeCard(1, "review_limit")), "processing");
  for (const cause of ["question", "agent_failed", "unknown", null])
    assert.equal(defaultTarget(causeCard(1, cause)), "queued", cause);
  assert.equal(
    defaultTarget(goalCard(1, "gaps", { derived: true })),
    "verifying",
  );
  assert.equal(defaultTarget(goalCard(1, "proposal")), "queued");
  assert.equal(
    defaultTarget(goalCard(1, "question", { derived: true })),
    "verifying",
    "not offered: the first target",
  );
});

test("a decision row answers in place; without an api a row keeps its link", () => {
  const { uninstall } = installDom();
  try {
    const { decision, limit, open, row } = replyPage([
      causeCard(1, "question"),
      causeCard(2, "retry_limit"),
    ]);
    const toggle = row("CO-AB12CD34-1").querySelector(".unblock-button");
    assert.equal(toggle.tag, "button");
    assert.equal(toggle.getAttribute("href"), null, "no #/card link");
    assert.equal(toggle.getAttribute("aria-expanded"), "false");
    assert.equal(decision.querySelector("a.unblock-button"), null);
    assert.equal(limit.querySelector("a.unblock-button"), null);
    const [, linked] = blockedSections([
      { ...causeCard(2, "retry_limit"), repo: "AB12CD34" },
    ]);
    assert.equal(
      linked.querySelector(".unblock-button").getAttribute("href"),
      unblockHash({ key: "CO-AB12CD34-2" }),
    );
    const form = open("CO-AB12CD34-1");
    assert.ok(form);
    assert.equal(toggle.getAttribute("aria-expanded"), "true");
    assert.equal(document.activeElement, form.querySelector(".reply-text"));
    toggle.click();
    assert.equal(decision.querySelector(".reply-form"), null, "toggles shut");
  } finally {
    uninstall();
  }
});

test("each cause's reply form starts on its default target", () => {
  const { uninstall } = installDom();
  try {
    const { open } = replyPage([
      causeCard(1, "question"),
      causeCard(2, "agent_failed"),
      causeCard(3, null),
      causeCard(4, "review_limit"),
      goalCard(5, "gaps", { derived: true }),
    ]);
    const want = {
      1: ["queued", 6],
      2: ["queued", 6],
      3: ["queued", 6],
      4: ["processing", 6],
      5: ["verifying", 2],
    };
    for (const [id, [to, n]] of Object.entries(want)) {
      const form = open(`CO-AB12CD34-${id}`);
      const select = form.querySelector(".reply-to");
      const options = [...select.querySelectorAll("option")];
      assert.equal(options.length, n, `card ${id}`);
      assert.equal(select.value, to, `card ${id}`);
      assert.equal(
        options
          .find((o) => o.getAttribute("selected") === "")
          ?.getAttribute("value"),
        to,
        `card ${id}`,
      );
    }
  } finally {
    uninstall();
  }
});

test("a reply unblocks or closes the card and its row leaves the page", async () => {
  const { uninstall } = installDom();
  try {
    const { calls, decision, open, type } = replyPage([
      causeCard(1, "question"),
      causeCard(2, "agent_failed"),
      goalCard(3, "gaps", { derived: true }),
    ]);
    let form = open("CO-AB12CD34-1");
    const send = form.querySelector(".reply-send");
    assert.equal(send.disabled, true, "no reply, no send");
    assert.equal(form.querySelector(".reply-close").disabled, true);
    type(form, "   ");
    assert.equal(send.disabled, true, "only spaces is empty");
    type(form, "  use the v2 API  ");
    form.querySelector(".reply-to").value = "processing";
    send.click();
    await tick();

    form = open("CO-AB12CD34-2");
    type(form, "not needed");
    form.querySelector(".reply-close").click();
    await tick();

    form = open("CO-AB12CD34-3");
    type(form, "good enough");
    form.querySelector(".reply-to").value = "merged";
    form.querySelector(".reply-send").click();
    await tick();

    assert.deepEqual(calls, [
      {
        op: "unblock",
        key: "CO-AB12CD34-1",
        to: "processing",
        text: "use the v2 API",
      },
      { op: "close", key: "CO-AB12CD34-2", text: "not needed" },
      {
        op: "unblock",
        key: "CO-AB12CD34-3",
        to: "merged",
        text: "good enough",
      },
    ]);
    assert.equal(decision.querySelectorAll(".blocked-row").length, 0);
    assert.equal(decision.querySelector(".count").textContent, "0");
  } finally {
    uninstall();
  }
});

test("an empty goal's proposal is approved to queued or rejected to initial", async () => {
  const { uninstall } = installDom();
  try {
    const { calls, open, row, type } = replyPage([
      goalCard(1, "proposal"),
      goalCard(2, "proposal"),
    ]);
    let form = open("CO-AB12CD34-1");
    assert.equal(form.querySelector(".reply-to"), null, "no target to pick");
    const labels = [...form.querySelectorAll(".reply-send")].map((b) =>
      b.getAttribute("aria-label"),
    );
    assert.deepEqual(labels, ["Approve: to Queued", "Reject: to Initial"]);
    type(form, "go with it");
    form.querySelector('.reply-send[data-to="queued"]').click();
    await tick();
    form = open("CO-AB12CD34-2");
    type(form, "split it smaller");
    form.querySelector('.reply-send[data-to="initial"]').click();
    await tick();
    assert.deepEqual(calls, [
      { op: "unblock", key: "CO-AB12CD34-1", to: "queued", text: "go with it" },
      {
        op: "unblock",
        key: "CO-AB12CD34-2",
        to: "initial",
        text: "split it smaller",
      },
    ]);
    assert.equal(row("CO-AB12CD34-1"), null);
    assert.equal(row("CO-AB12CD34-2"), null);
  } finally {
    uninstall();
  }
});

test("a failed reply shows why on the row and reads the card again", async () => {
  const { uninstall } = installDom();
  try {
    const still = {
      ...causeCard(1, "question"),
      repo: "AB12CD34",
      subject: "read again",
    };
    const { calls, open, row, type } = replyPage(
      [causeCard(1, "question"), causeCard(2, "question")],
      {
        fails: {
          "CO-AB12CD34-1": "text is required",
          "CO-AB12CD34-2": "Card is not blocked",
        },
        fresh: {
          "CO-AB12CD34-1": still,
          "CO-AB12CD34-2": { ...causeCard(2, null), status: "queued" },
        },
      },
    );
    let form = open("CO-AB12CD34-1");
    type(form, "try this");
    form.querySelector(".reply-send").click();
    await tick();
    await tick();
    const kept = row("CO-AB12CD34-1");
    assert.equal(kept.querySelector(".card-subject").textContent, "read again");
    form = kept.querySelector(".reply-form");
    assert.ok(form, "still blocked: the form stays open");
    assert.equal(
      form.querySelector(".reply-error").textContent,
      "text is required",
    );
    assert.equal(form.querySelector(".reply-text").value, "try this");
    assert.equal(form.querySelector(".reply-send").disabled, false);

    form = open("CO-AB12CD34-2");
    type(form, "close it");
    form.querySelector(".reply-close").click();
    await tick();
    await tick();
    const gone = row("CO-AB12CD34-2");
    assert.ok(gone, "the row stays to show the error");
    assert.equal(gone.querySelector(".reply-form"), null);
    assert.equal(
      gone.querySelector(".reply-error").textContent,
      "Card is not blocked",
    );
    assert.equal(gone.querySelector(".unblock-button").disabled, true);
    assert.deepEqual(
      calls.filter((c) => c.op === "get").map((c) => c.key),
      ["CO-AB12CD34-1", "CO-AB12CD34-2"],
    );
  } finally {
    uninstall();
  }
});

test("an open reply holds live redraws until it closes", async () => {
  const { uninstall } = installDom();
  try {
    const { holds, open } = replyPage([causeCard(1, "question")]);
    const form = open("CO-AB12CD34-1");
    assert.equal(holds.length, 1);
    let settled = false;
    holds[0].then(() => (settled = true));
    await tick();
    assert.equal(settled, false);
    form.querySelector('.reply-actions button[aria-label="Cancel"]').click();
    await tick();
    assert.equal(settled, true);
  } finally {
    uninstall();
  }
});

test("the reply form speaks zh-TW", () => {
  const { uninstall } = installDom();
  setLocale("zh-TW");
  try {
    const { open } = replyPage([
      goalCard(1, "proposal"),
      causeCard(2, "question"),
    ]);
    const labels = (form) =>
      [...form.querySelectorAll(".reply-actions button")].map((b) =>
        b.getAttribute("aria-label"),
      );
    assert.deepEqual(labels(open("CO-AB12CD34-1")), [
      "取消",
      "批准：移到「排隊中」",
      "退回：移到「初始」",
      "附上回覆關閉",
    ]);
    assert.deepEqual(labels(open("CO-AB12CD34-2")), [
      "取消",
      "附上回覆解除阻擋",
      "附上回覆關閉",
    ]);
  } finally {
    setLocale("en");
    uninstall();
  }
});

const acCard = (id, ac = []) => ({
  ...causeCard(id, "missing_ac"),
  repo: "AB12CD34",
  ac,
});

const typeAc = (form, text) => {
  const area = form.querySelector(".reply-ac");
  area.value = text;
  area.dispatchEvent({ type: "input" });
};

test("only a missing_ac row's reply form edits its criteria", () => {
  const { uninstall } = installDom();
  try {
    const { open } = replyPage([acCard(1), causeCard(2, "question")]);
    assert.ok(open("CO-AB12CD34-1").querySelector(".reply-ac"));
    const other = open("CO-AB12CD34-2");
    assert.equal(other.querySelector(".reply-ac"), null);
    assert.equal(other.querySelector(".reply-save-ac"), null);
    assert.equal(other.querySelector(".reply-note"), null);
  } finally {
    uninstall();
  }
});

test("a card without saved criteria cannot be unblocked, only closed", () => {
  const { uninstall } = installDom();
  try {
    const { open, type } = replyPage([acCard(1)]);
    const form = open("CO-AB12CD34-1");
    const save = form.querySelector(".reply-save-ac");
    type(form, "added the criteria");
    assert.equal(form.querySelector(".reply-send").disabled, true);
    assert.equal(form.querySelector(".reply-close").disabled, false);
    assert.equal(
      form.querySelector(".reply-note").textContent,
      "Save at least one criterion before you unblock.",
    );
    assert.equal(save.disabled, true, "nothing to save");
    typeAc(form, "  \n  ");
    assert.equal(save.disabled, true, "blank lines are no criteria");
    typeAc(form, "works offline\n\n syncs on reconnect ");
    assert.equal(save.disabled, false);
    assert.equal(
      form.querySelector(".reply-send").disabled,
      true,
      "typed is not saved",
    );
    assert.equal(
      form.querySelector(".reply-note").textContent,
      "Save the criteria before you unblock.",
    );
  } finally {
    uninstall();
  }
});

test("saving criteria leaves the card blocked; unblock then sends it", async () => {
  const { uninstall } = installDom();
  try {
    const saved = acCard(1, ["works offline", "syncs on reconnect"]);
    const { calls, decision, open, row, type } = replyPage([acCard(1)], {
      fresh: { "CO-AB12CD34-1": saved },
    });
    let form = open("CO-AB12CD34-1");
    type(form, "criteria added");
    typeAc(form, "works offline\n\n syncs on reconnect ");
    form.querySelector(".reply-save-ac").click();
    await tick();
    await tick();
    assert.deepEqual(calls, [
      {
        op: "update",
        key: "CO-AB12CD34-1",
        patch: { ac: ["works offline", "syncs on reconnect"] },
      },
      { op: "get", key: "CO-AB12CD34-1" },
    ]);
    form = row("CO-AB12CD34-1").querySelector(".reply-form");
    assert.ok(form, "still blocked: the form stays open");
    assert.equal(form.querySelector(".reply-text").value, "criteria added");
    assert.equal(
      form.querySelector(".reply-ac").value,
      "works offline\nsyncs on reconnect",
    );
    assert.match(
      form.querySelector(".reply-note").textContent,
      /^Criteria saved/,
    );
    assert.equal(form.querySelector(".reply-save-ac").disabled, true);
    const send = form.querySelector(".reply-send");
    assert.equal(send.disabled, false);
    send.click();
    await tick();
    assert.deepEqual(calls.at(-1), {
      op: "unblock",
      key: "CO-AB12CD34-1",
      to: "queued",
      text: "criteria added",
    });
    assert.equal(row("CO-AB12CD34-1"), null);
    assert.equal(decision.querySelector(".count").textContent, "0");
  } finally {
    uninstall();
  }
});

test("an edit to saved criteria must be saved before unblocking", () => {
  const { uninstall } = installDom();
  try {
    const { open, type } = replyPage([acCard(1, ["works offline"])]);
    const form = open("CO-AB12CD34-1");
    type(form, "ok");
    assert.equal(form.querySelector(".reply-ac").value, "works offline");
    assert.equal(form.querySelector(".reply-send").disabled, false);
    typeAc(form, "works offline\nsyncs");
    assert.equal(form.querySelector(".reply-send").disabled, true);
    typeAc(form, " works offline ");
    assert.equal(form.querySelector(".reply-send").disabled, false);
  } finally {
    uninstall();
  }
});

test("a failed save shows why, reads the card again and keeps the drafts", async () => {
  const { uninstall } = installDom();
  try {
    const { calls, open, row, type } = replyPage([acCard(1)], {
      saveFails: { "CO-AB12CD34-1": "cannot edit a closed card" },
      fresh: { "CO-AB12CD34-1": acCard(1) },
    });
    const form = open("CO-AB12CD34-1");
    type(form, "here you go");
    typeAc(form, "works offline");
    form.querySelector(".reply-save-ac").click();
    await tick();
    await tick();
    assert.deepEqual(
      calls.map((c) => c.op),
      ["update", "get"],
    );
    const again = row("CO-AB12CD34-1").querySelector(".reply-form");
    assert.equal(
      again.querySelector(".reply-error").textContent,
      "cannot edit a closed card",
    );
    assert.equal(again.querySelector(".reply-text").value, "here you go");
    assert.equal(again.querySelector(".reply-ac").value, "works offline");
    assert.equal(again.querySelector(".reply-send").disabled, true);
    assert.equal(again.querySelector(".reply-save-ac").disabled, false);
  } finally {
    uninstall();
  }
});

test("criteria saved on a card no longer blocked say so on the row", async () => {
  const { uninstall } = installDom();
  try {
    const { open, row, type } = replyPage([acCard(1)], {
      fresh: { "CO-AB12CD34-1": { ...acCard(1, ["x"]), status: "queued" } },
    });
    const form = open("CO-AB12CD34-1");
    type(form, "r");
    typeAc(form, "x");
    form.querySelector(".reply-save-ac").click();
    await tick();
    await tick();
    const kept = row("CO-AB12CD34-1");
    assert.equal(kept.querySelector(".reply-form"), null);
    assert.equal(kept.querySelector(".unblock-button").disabled, true);
    assert.match(kept.querySelector(".reply-note").textContent, /no longer/);
  } finally {
    uninstall();
  }
});

test("criteria over the server's limits are refused before sending", () => {
  const { uninstall } = installDom();
  try {
    const { calls, open } = replyPage([acCard(1)]);
    const form = open("CO-AB12CD34-1");
    typeAc(form, Array.from({ length: 101 }, (_, i) => `c${i}`).join("\n"));
    form.querySelector(".reply-save-ac").click();
    assert.deepEqual(calls, []);
    assert.match(form.querySelector(".reply-error").textContent, /101/);
  } finally {
    uninstall();
  }
});

test("the criteria editor speaks zh-TW", () => {
  const { uninstall } = installDom();
  setLocale("zh-TW");
  try {
    const { open, type } = replyPage([acCard(1)]);
    const form = open("CO-AB12CD34-1");
    type(form, "補上");
    assert.equal(
      form.querySelector(".reply-save-ac").getAttribute("aria-label"),
      "儲存驗收條件（仍維持阻擋）",
    );
    assert.equal(
      form.querySelector(".reply-note").textContent,
      "請先儲存至少一條驗收條件，才能解除阻擋。",
    );
  } finally {
    setLocale("en");
    uninstall();
  }
});

const stackCard = (id, base = "CO-AB12CD34-9") => ({
  ...causeCard(id, "base_closed"),
  repo: "AB12CD34",
  stackedOn: base,
});

test("only a base_closed row still stacked clears its stack on unblock", () => {
  const { uninstall } = installDom();
  try {
    const { open } = replyPage([
      stackCard(1),
      stackCard(2, null),
      causeCard(3, "question"),
    ]);
    const form = open("CO-AB12CD34-1");
    assert.equal(
      form.querySelector(".reply-send").getAttribute("aria-label"),
      "Clear the stack and unblock with this reply",
    );
    assert.match(
      form.querySelector(".reply-stack-note").textContent,
      /^CO-9, the card this one is stacked on, was closed/,
    );
    for (const key of ["CO-AB12CD34-2", "CO-AB12CD34-3"]) {
      const other = open(key);
      assert.equal(
        other.querySelector(".reply-send").getAttribute("aria-label"),
        "Unblock with this reply",
        key,
      );
      assert.equal(other.querySelector(".reply-stack-note"), null, key);
    }
  } finally {
    uninstall();
  }
});

test("a base_closed row clears its stack then unblocks, or just closes, and leaves", async () => {
  const { uninstall } = installDom();
  try {
    const { calls, decision, open, row, type } = replyPage([
      stackCard(1),
      stackCard(2),
    ]);
    let form = open("CO-AB12CD34-1");
    assert.equal(form.querySelector(".reply-send").disabled, true);
    type(form, "restack onto main");
    form.querySelector(".reply-send").click();
    await tick();
    await tick();
    form = open("CO-AB12CD34-2");
    type(form, "dropped with its base");
    form.querySelector(".reply-close").click();
    await tick();
    assert.deepEqual(calls, [
      { op: "update", key: "CO-AB12CD34-1", patch: { stackedOn: null } },
      {
        op: "unblock",
        key: "CO-AB12CD34-1",
        to: "queued",
        text: "restack onto main",
      },
      { op: "close", key: "CO-AB12CD34-2", text: "dropped with its base" },
    ]);
    assert.equal(row("CO-AB12CD34-1"), null);
    assert.equal(row("CO-AB12CD34-2"), null);
    assert.equal(decision.querySelector(".count").textContent, "0");
  } finally {
    uninstall();
  }
});

test("a base_closed card of a repository that is not approved keeps its stack when it cannot be queued", async () => {
  const { uninstall } = installDom();
  try {
    const { calls, open, row, type } = replyPage([stackCard(1)], {
      review: "pending",
      fresh: { "CO-AB12CD34-1": stackCard(1) },
    });
    const form = open("CO-AB12CD34-1");
    type(form, "restack");
    form.querySelector(".reply-send").click();
    await tick();
    await tick();
    assert.deepEqual(
      calls.map((c) => c.op),
      ["get"],
    );
    const again = row("CO-AB12CD34-1").querySelector(".reply-form");
    assert.match(
      again.querySelector(".reply-error").textContent,
      /has not approved this repository/,
    );
    assert.equal(again.querySelector(".reply-text").value, "restack");
  } finally {
    uninstall();
  }
});

test("a reply keeps its form and text when the repository and the card cannot be read", async () => {
  const { uninstall } = installDom();
  try {
    const { api, calls, open, row, type } = replyPage([stackCard(1)]);
    api.listRepos = async () => {
      throw new Error("the server is away");
    };
    api.getCard = async (key) => {
      calls.push({ op: "get", key });
      throw new Error("still away");
    };
    const form = open("CO-AB12CD34-1");
    type(form, "a long answer");
    form.querySelector(".reply-send").click();
    await tick();
    await tick();
    assert.deepEqual(
      calls.map((c) => c.op),
      ["get"],
    );
    const again = row("CO-AB12CD34-1").querySelector(".reply-form");
    assert.equal(again.querySelector(".reply-text").value, "a long answer");
    assert.equal(
      again.querySelector(".reply-error").textContent,
      "the server is away",
    );
    assert.equal(again.querySelector(".reply-send").disabled, false);
  } finally {
    uninstall();
  }
});

test("a failed clear shows why, reads the card again and does not unblock", async () => {
  const { uninstall } = installDom();
  try {
    const { calls, open, row, type } = replyPage([stackCard(1)], {
      saveFails: { "CO-AB12CD34-1": "cannot edit a closed card" },
      fresh: { "CO-AB12CD34-1": stackCard(1) },
    });
    const form = open("CO-AB12CD34-1");
    type(form, "restack");
    form.querySelector(".reply-send").click();
    await tick();
    await tick();
    assert.deepEqual(
      calls.map((c) => c.op),
      ["update", "get"],
    );
    const again = row("CO-AB12CD34-1").querySelector(".reply-form");
    assert.equal(
      again.querySelector(".reply-error").textContent,
      "cannot edit a closed card",
    );
    assert.equal(again.querySelector(".reply-text").value, "restack");
  } finally {
    uninstall();
  }
});

test("a cleared stack whose unblock fails is read again as a plain unblock", async () => {
  const { uninstall } = installDom();
  try {
    const { calls, open, row, type } = replyPage([stackCard(1)], {
      fails: { "CO-AB12CD34-1": "bad target" },
      fresh: { "CO-AB12CD34-1": stackCard(1, null) },
    });
    const form = open("CO-AB12CD34-1");
    type(form, "restack");
    form.querySelector(".reply-send").click();
    await tick();
    await tick();
    await tick();
    assert.deepEqual(
      calls.map((c) => c.op),
      ["update", "unblock", "get"],
    );
    const again = row("CO-AB12CD34-1").querySelector(".reply-form");
    assert.equal(again.querySelector(".reply-error").textContent, "bad target");
    assert.equal(
      again.querySelector(".reply-send").getAttribute("aria-label"),
      "Unblock with this reply",
    );
    assert.equal(again.querySelector(".reply-stack-note"), null);
  } finally {
    uninstall();
  }
});

test("clearing the stack speaks zh-TW", () => {
  const { uninstall } = installDom();
  setLocale("zh-TW");
  try {
    const { open } = replyPage([stackCard(1)]);
    const form = open("CO-AB12CD34-1");
    assert.equal(
      form.querySelector(".reply-send").getAttribute("aria-label"),
      "清除堆疊並附上回覆解除阻擋",
    );
    assert.match(
      form.querySelector(".reply-stack-note").textContent,
      /^這張卡堆疊的 CO-9 在看板看到它落地到預設分支之前就關閉了/,
    );
  } finally {
    setLocale("en");
    uninstall();
  }
});

const RULES = { maxRetries: 3, mergeLimit: 5 };

test("limitCount names the limit hit with its count, and the cap when rules are read", () => {
  const retry = {
    blockCause: "retry_limit",
    verifyFailures: 3,
    mergeChecks: 1,
  };
  const merge = {
    blockCause: "merge_limit",
    verifyFailures: 1,
    mergeChecks: 5,
  };
  assert.deepEqual(limitCount(retry, RULES), {
    cause: "retry_limit",
    count: 3,
    max: 3,
  });
  assert.deepEqual(limitCount(merge, RULES), {
    cause: "merge_limit",
    count: 5,
    max: 5,
  });
  assert.deepEqual(limitCount(retry, null), {
    cause: "retry_limit",
    count: 3,
    max: null,
  });
  assert.deepEqual(limitCount({ blockCause: "merge_limit" }, {}), {
    cause: "merge_limit",
    count: 0,
    max: null,
  });
  assert.equal(limitCount({ blockCause: "question" }, RULES), null);
  assert.equal(limitCount({ blockCause: "review_limit" }, RULES), null);
});

test("a limit row shows count / limit and which limit, or only the count without rules", () => {
  const { uninstall } = installDom();
  try {
    const retry = {
      ...causeCard(1, "retry_limit"),
      verifyFailures: 3,
      mergeChecks: 0,
    };
    const merge = {
      ...causeCard(2, "merge_limit"),
      verifyFailures: 0,
      mergeChecks: 5,
    };
    const count = (card, limits) =>
      blockedRow(card, { limits }).querySelector(".limit-count")?.textContent;
    assert.equal(count(retry, RULES), "Failed verifications 3 / 3");
    assert.equal(count(merge, RULES), "Merge checks 5 / 5");
    assert.equal(count(retry, null), "Failed verifications 3");
    assert.equal(count(merge, undefined), "Merge checks 5");
    assert.equal(
      blockedRow(retry, { limits: RULES }).querySelector(".limit-count").dataset
        .cause,
      "retry_limit",
    );
    setLocale("zh-TW");
    try {
      assert.equal(count(retry, RULES), "驗證失敗 3 / 3");
      assert.equal(count(merge, RULES), "合併檢查 5 / 5");
      assert.equal(count(merge, null), "合併檢查 5 次");
    } finally {
      setLocale("en");
    }
  } finally {
    uninstall();
  }
});

test("a limit row with a pr links to it; an unsafe or missing pr shows no link", () => {
  const { uninstall } = installDom();
  try {
    const card = (pr) => ({
      ...causeCard(1, "merge_limit"),
      mergeChecks: 5,
      pr,
    });
    const link = (pr) =>
      blockedRow(card(pr), { limits: RULES }).querySelector(".limit-pr");
    const pr = link("https://github.com/cmj0121/cardout/pull/42");
    assert.equal(
      pr.getAttribute("href"),
      "https://github.com/cmj0121/cardout/pull/42",
    );
    assert.equal(ownText(pr), "PR #42");
    assert.equal(tipOf(pr), "https://github.com/cmj0121/cardout/pull/42");
    assert.equal(pr.getAttribute("target"), "_blank");
    assert.equal(pr.getAttribute("rel"), "noopener noreferrer");
    assert.equal(
      ownText(link("https://git.example/merge-requests/7")),
      "Pull request",
    );
    assert.equal(link("javascript:alert(1)"), null);
    assert.equal(link(null), null);
    assert.equal(limitMeta({ blockCause: "question", pr: null }), null);
  } finally {
    uninstall();
  }
});

test("decision rows get no limit line, even with a pr and rules", () => {
  const { uninstall } = installDom();
  try {
    const pr = "https://github.com/cmj0121/cardout/pull/9";
    for (const cause of ["question", "review_limit", "missing_ac", null]) {
      const row = blockedRow(
        { ...causeCard(1, cause), pr, verifyFailures: 3 },
        { limits: RULES },
      );
      assert.equal(row.querySelector(".blocked-limit"), null, String(cause));
    }
    const asked = [];
    const [decision, limit] = blockedSections(
      [
        { ...causeCard(1, "question"), repo: "AB12CD34", pr },
        { ...causeCard(2, "retry_limit"), repo: "AB12CD34", verifyFailures: 3 },
        {
          ...causeCard(3, "merge_limit"),
          key: "CO-FF00FF00-3",
          repo: "FF00FF00",
          mergeChecks: 2,
        },
      ],
      {
        limitsOf: (repo) => {
          asked.push(repo);
          return repo === "AB12CD34" ? RULES : null;
        },
      },
    );
    assert.equal(decision.querySelector(".blocked-limit"), null);
    assert.deepEqual(
      [...limit.querySelectorAll(".limit-count")].map((e) => e.textContent),
      ["Failed verifications 3 / 3", "Merge checks 2"],
    );
    assert.deepEqual(asked, ["AB12CD34", "FF00FF00"]);
  } finally {
    uninstall();
  }
});

// The Blocked page over the fake API with two limit cards in one repo.
async function limitPage(api) {
  const root = document.createElement("div");
  document.body.append(root);
  const stop = render(root, {
    api,
    route: {
      params: { status: "blocked" },
      query: new URLSearchParams("repo=AB12CD34"),
    },
    go() {},
    toast() {},
  });
  await tick();
  return { root, stop };
}

const limitApi = (extra = {}) =>
  createFakeApi({
    repos: [{ hash: "AB12CD34", name: "a" }],
    rules: { AB12CD34: { maxRetries: 4, mergeLimit: 6 } },
    cards: [
      {
        key: "CO-AB12CD34-1",
        repo: "AB12CD34",
        id: 1,
        type: "task",
        subject: "s1",
        status: "blocked",
        blockCause: "retry_limit",
        verifyFailures: 4,
        pr: "https://github.com/cmj0121/cardout/pull/11",
      },
      {
        key: "CO-AB12CD34-2",
        repo: "AB12CD34",
        id: 2,
        type: "task",
        subject: "s2",
        status: "blocked",
        blockCause: "merge_limit",
        mergeChecks: 6,
      },
    ],
    ...extra,
  });

test("render reads each repo's rules once per page load, across live redraws", async () => {
  const { uninstall } = installDom();
  try {
    const api = limitApi();
    const { root, stop } = await limitPage(api);
    assert.deepEqual(
      [...root.querySelectorAll(".limit-count")].map((e) => e.textContent),
      ["Failed verifications 4 / 4", "Merge checks 6 / 6"],
    );
    assert.equal(
      root.querySelector(".limit-pr").getAttribute("href"),
      "https://github.com/cmj0121/cardout/pull/11",
    );
    await api.comment("CO-AB12CD34-2", "a live change");
    for (let i = 0; i < 4; i++) await tick();
    assert.equal(
      api.calls.filter((c) => c.method === "listRepos").length,
      2,
      "the live change redrew the page",
    );
    assert.equal(
      api.calls.filter((c) => c.method === "rules").length,
      1,
      "the redraw reuses the read rules",
    );
    assert.equal(root.querySelectorAll(".limit-count").length, 2);
    stop();
  } finally {
    uninstall();
  }
});

test("render shows only counts when the rules cannot be read", async () => {
  const { uninstall } = installDom();
  try {
    const api = limitApi();
    api.rules = async () => {
      throw new Error("boom");
    };
    const { root, stop } = await limitPage(api);
    assert.deepEqual(
      [...root.querySelectorAll(".limit-count")].map((e) => e.textContent),
      ["Failed verifications 4", "Merge checks 6"],
    );
    assert.equal(root.querySelectorAll(".blocked-group").length, 2);
    stop();
  } finally {
    uninstall();
  }
});

test("render reads no rules when no card hit a limit", async () => {
  const { uninstall } = installDom();
  try {
    const api = createFakeApi({
      repos: [{ hash: "AB12CD34", name: "a" }],
      cards: [
        {
          key: "CO-AB12CD34-1",
          repo: "AB12CD34",
          id: 1,
          type: "task",
          subject: "s1",
          status: "blocked",
          blockCause: "question",
        },
      ],
    });
    const { stop } = await limitPage(api);
    assert.equal(api.calls.filter((c) => c.method === "rules").length, 0);
    stop();
  } finally {
    uninstall();
  }
});

// The Blocked page's limit rows answering in place, with a batch and its
// actions as the page has them: each call is logged; a key in `fails`
// refuses, getCard answers from `fresh`, and a close returns the open cards
// stacked on the closed one as blocked.
function limitReplyPage(cards, { fails = {}, fresh = {}, open = [] } = {}) {
  const calls = [];
  const api = {
    async unblock(key, to, text) {
      calls.push({ op: "unblock", key, to, text });
      if (fails[key]) throw new Error(fails[key]);
      return { key, status: to };
    },
    async close(key, text) {
      calls.push({ op: "close", key, text });
      if (fails[key]) throw new Error(fails[key]);
      return {
        key,
        status: "closed",
        stackedBlocked: open
          .filter((c) => c.stackedOn === key)
          .map((c) => c.key),
      };
    },
    async getCard(key) {
      calls.push({ op: "get", key });
      return fresh[key];
    },
  };
  const batch = createBatch();
  cards = cards.map((c) => ({ repo: "AB12CD34", ...c }));
  const [decision, limit] = blockedSections(cards, {
    batch,
    actions: [batchRetry(api), batchClose(api, { open })],
    api,
    limitsOf: () => ({ maxRetries: 3, mergeLimit: 5 }),
  });
  const row = (key) => limit.querySelector(`.blocked-row[data-key="${key}"]`);
  const openForm = (key) => {
    row(key).querySelector(".unblock-button").click();
    return row(key).querySelector(".reply-form");
  };
  const type = (form, text) => {
    const area = form.querySelector(".reply-text");
    area.value = text;
    area.dispatchEvent({ type: "input" });
  };
  const pick = (key) => {
    const box = row(key).querySelector(".blocked-select");
    box.checked = true;
    box.dispatchEvent({ type: "change" });
  };
  return { api, batch, calls, decision, limit, row, openForm, type, pick };
}

const limitCard = (id, cause, extra = {}) => ({
  ...causeCard(id, cause),
  ...extra,
});

test("a limit row opens a retry form in place", () => {
  const { uninstall } = installDom();
  try {
    const { limit, openForm, row } = limitReplyPage([
      limitCard(1, "retry_limit"),
    ]);
    const toggle = row("CO-AB12CD34-1").querySelector(".unblock-button");
    assert.equal(toggle.tag, "button");
    assert.equal(toggle.getAttribute("aria-label"), "Retry or close CO-1");
    assert.equal(toggle.getAttribute("aria-expanded"), "false");
    const form = openForm("CO-AB12CD34-1");
    assert.ok(form.classList.contains("retry-form"));
    assert.equal(toggle.getAttribute("aria-expanded"), "true");
    assert.equal(document.activeElement, form.querySelector(".reply-text"));
    assert.equal(form.querySelector(".reply-to"), null, "no target to pick");
    assert.equal(
      form.querySelector(".reply-send").getAttribute("aria-label"),
      "Retry: back to Queued",
    );
    assert.equal(
      form.querySelector(".reply-close").getAttribute("aria-label"),
      "Close with this comment",
    );
    assert.equal(form.querySelector(".retry-note"), null, "not merge_limit");
    toggle.click();
    assert.equal(limit.querySelector(".reply-form"), null, "toggles shut");
  } finally {
    uninstall();
  }
});

test("a limit row retries to queued or closes with its comment and leaves the page", async () => {
  const { uninstall } = installDom();
  try {
    const { calls, limit, openForm, row, type } = limitReplyPage([
      limitCard(1, "retry_limit"),
      limitCard(2, "merge_limit"),
      limitCard(3, "retry_limit"),
    ]);
    let form = openForm("CO-AB12CD34-1");
    const send = form.querySelector(".reply-send");
    assert.equal(send.disabled, true, "no comment, no retry");
    assert.equal(form.querySelector(".reply-close").disabled, true);
    type(form, "   ");
    assert.equal(send.disabled, true, "only spaces is empty");
    type(form, "  flaky runner, try again ");
    send.click();
    await tick();
    form = openForm("CO-AB12CD34-3");
    type(form, "not needed");
    form.querySelector(".reply-close").click();
    await tick();
    assert.deepEqual(calls, [
      {
        op: "unblock",
        key: "CO-AB12CD34-1",
        to: "queued",
        text: "flaky runner, try again",
      },
      { op: "close", key: "CO-AB12CD34-3", text: "not needed" },
    ]);
    assert.equal(row("CO-AB12CD34-1"), null);
    assert.equal(row("CO-AB12CD34-3"), null);
    assert.ok(row("CO-AB12CD34-2"));
    assert.equal(limit.querySelector(".count").textContent, "1");
  } finally {
    uninstall();
  }
});

test("a merge-limit row says a retry clears its pass before it is sent", () => {
  const { uninstall } = installDom();
  try {
    const { openForm } = limitReplyPage([limitCard(1, "merge_limit")]);
    const form = openForm("CO-AB12CD34-1");
    const note = form.querySelector(".retry-note");
    assert.equal(
      note.textContent,
      "This card hit the merge check limit: retrying clears its pass result, so it is verified again.",
    );
    assert.equal(form.querySelector(".reply-send").disabled, true);
    setLocale("zh-TW");
    try {
      const { openForm: openZh } = limitReplyPage([
        limitCard(2, "merge_limit"),
      ]);
      const zh = openZh("CO-AB12CD34-2");
      assert.match(
        zh.querySelector(".retry-note").textContent,
        /清除它的 pass 結果並重新驗證/,
      );
      assert.equal(
        zh.querySelector(".reply-send").getAttribute("aria-label"),
        "重試：回到「排隊中」",
      );
    } finally {
      setLocale("en");
    }
  } finally {
    uninstall();
  }
});

test("a limit epic or story can only be closed in place", () => {
  const { uninstall } = installDom();
  try {
    const { openForm } = limitReplyPage([
      limitCard(1, "merge_limit", { type: "story", derived: true }),
    ]);
    const form = openForm("CO-AB12CD34-1");
    assert.equal(form.querySelector(".reply-send"), null);
    assert.equal(form.querySelector(".retry-note"), null);
    assert.ok(form.querySelector(".reply-close"));
  } finally {
    uninstall();
  }
});

test("a failed retry shows why on the limit row and reads the card again", async () => {
  const { uninstall } = installDom();
  try {
    const still = {
      ...limitCard(1, "retry_limit"),
      repo: "AB12CD34",
      subject: "read again",
      verifyFailures: 3,
    };
    const { calls, openForm, row, type } = limitReplyPage(
      [limitCard(1, "retry_limit"), limitCard(2, "merge_limit")],
      {
        fails: {
          "CO-AB12CD34-1": "lease conflict",
          "CO-AB12CD34-2": "Card is not blocked",
        },
        fresh: {
          "CO-AB12CD34-1": still,
          "CO-AB12CD34-2": { ...causeCard(2, null), status: "queued" },
        },
      },
    );
    let form = openForm("CO-AB12CD34-1");
    type(form, "try again");
    form.querySelector(".reply-send").click();
    await tick();
    await tick();
    const kept = row("CO-AB12CD34-1");
    assert.equal(kept.querySelector(".card-subject").textContent, "read again");
    assert.equal(
      kept.querySelector(".limit-count").textContent,
      "Failed verifications 3 / 3",
      "the redrawn row keeps its limit",
    );
    form = kept.querySelector(".retry-form");
    assert.ok(form, "still blocked: the form stays open");
    assert.equal(
      form.querySelector(".reply-error").textContent,
      "lease conflict",
    );
    assert.equal(form.querySelector(".reply-text").value, "try again");
    assert.equal(form.querySelector(".reply-send").disabled, false);

    form = openForm("CO-AB12CD34-2");
    type(form, "done elsewhere");
    form.querySelector(".reply-close").click();
    await tick();
    await tick();
    const gone = row("CO-AB12CD34-2");
    assert.ok(gone, "the row stays to show the error");
    assert.equal(gone.querySelector(".reply-form"), null);
    assert.equal(
      gone.querySelector(".reply-error").textContent,
      "Card is not blocked",
    );
    assert.equal(gone.querySelector(".unblock-button").disabled, true);
    assert.deepEqual(
      calls.filter((c) => c.op === "get").map((c) => c.key),
      ["CO-AB12CD34-1", "CO-AB12CD34-2"],
    );
  } finally {
    uninstall();
  }
});

test("closing a limit row that is a base lists the cards it blocked, as a batch close does", async () => {
  const { uninstall } = installDom();
  try {
    const { batch, limit, openForm, type } = limitReplyPage(
      [limitCard(1, "retry_limit"), limitCard(2, "retry_limit")],
      { open: [openCard(7, "CO-AB12CD34-1"), openCard(8, "CO-AB12CD34-9")] },
    );
    const form = openForm("CO-AB12CD34-1");
    type(form, "superseded");
    form.querySelector(".reply-close").click();
    await tick();
    const results = limit.querySelector(".batch-results");
    assert.ok(results, "the close reports in the group's results");
    assert.deepEqual(
      [...results.querySelectorAll(".batch-stacked-row")].map((r) => [
        r.dataset.key,
        r.dataset.base,
      ]),
      [["CO-AB12CD34-7", "CO-AB12CD34-1"]],
    );
    assert.equal(batch.state.results.action, "close");
    results.querySelector(".batch-dismiss").click();
    assert.equal(limit.querySelector(".batch-results"), null);

    const plain = openForm("CO-AB12CD34-2");
    type(plain, "not needed");
    plain.querySelector(".reply-close").click();
    await tick();
    assert.equal(
      limit.querySelector(".batch-results"),
      null,
      "nothing stacked: no results",
    );
  } finally {
    uninstall();
  }
});

test("a limit row answered in place leaves the batch picks and actions working", async () => {
  const { uninstall } = installDom();
  try {
    const { batch, calls, limit, openForm, pick, row, type } = limitReplyPage([
      limitCard(1, "retry_limit"),
      limitCard(2, "retry_limit"),
      limitCard(3, "merge_limit"),
    ]);
    pick("CO-AB12CD34-1");
    pick("CO-AB12CD34-2");
    assert.equal(limit.querySelector(".batch-count").textContent, "2 picked");
    const form = openForm("CO-AB12CD34-1");
    type(form, "one by one");
    form.querySelector(".reply-send").click();
    await tick();
    assert.equal(row("CO-AB12CD34-1"), null);
    assert.equal(batch.has("CO-AB12CD34-1"), false, "its pick is dropped");
    assert.equal(limit.querySelector(".batch-count").textContent, "1 picked");

    limit.querySelector('.batch-action[data-action="retry"]').click();
    const area = limit.querySelector(".batch-form .batch-text");
    area.value = "the rest";
    area.dispatchEvent({ type: "input" });
    limit.querySelector(".batch-form .batch-send").click();
    for (let i = 0; i < 3; i++) await tick();
    assert.deepEqual(
      calls.filter((c) => c.op === "unblock").map((c) => [c.key, c.text]),
      [
        ["CO-AB12CD34-1", "one by one"],
        ["CO-AB12CD34-2", "the rest"],
      ],
    );
    assert.equal(row("CO-AB12CD34-2"), null);
    assert.ok(row("CO-AB12CD34-3"));
    assert.equal(limit.querySelector(".count").textContent, "1");
  } finally {
    uninstall();
  }
});

test("only one in-place form is open on the page across both groups", () => {
  const { uninstall } = installDom();
  try {
    const { decision, limit, openForm } = limitReplyPage([
      causeCard(1, "question"),
      limitCard(2, "retry_limit"),
    ]);
    decision.querySelector(".unblock-button").click();
    assert.ok(decision.querySelector(".reply-form"));
    openForm("CO-AB12CD34-2");
    assert.equal(decision.querySelector(".reply-form"), null);
    assert.ok(limit.querySelector(".retry-form"));
  } finally {
    uninstall();
  }
});

// The buttons that still write their name out: a form's commit (create,
// invite, save, rename, delete, confirm) and the one call to action of a
// notice or an empty place (sign in, add a token, link the app, add a card,
// clear the filter), where the words say what pressing it does. Every other
// button is an icon named in its tip.
const LABELLED = {
  "js/views/admin-users.js": 2, // the confirmation's submit, danger or not
  "js/views/admin.js": 1, // Save plan
  "js/views/board.js": 1, // Clear filter
  "js/views/create.js": 1, // Deal the card
  "js/views/deps.js": 1, // Clear filter, Show finished
  "js/views/github-app.js": 1, // Install the app
  "js/views/members.js": 1, // Invite
  "js/views/repo-form.js": 4, // sign in, sign in again, add a token, link the app
  "js/views/settings.js": 2, // Rename, Delete
  "js/views/signin.js": 1, // Sign in with GitHub
  "js/views/tokens.js": 1, // Create token
  "js/views/workspace-import.js": 1, // Import
};

test("only a form's commit or a notice's call to action writes its name out", () => {
  for (const [path, text] of readModules("js/views/")) {
    const n = text.match(/icon-button-labelled/g)?.length ?? 0;
    assert.equal(n, LABELLED[path] ?? 0, `${path} writes a button's name out`);
  }
});
