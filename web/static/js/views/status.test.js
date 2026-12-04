import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../../../testdata/fake-api.js";
import { installDom } from "../../../testdata/fake-dom.js";
import { TYPES } from "../model.js";
import {
  blockedRow,
  blockReason,
  relativeTime,
  render,
  runReport,
  runsSection,
  statusBar,
  unblockHash,
} from "./status.js";

const ev = (at, kind, extra = {}) => ({
  at,
  kind,
  actor: { kind: "agent", name: "claude-code" },
  text: "",
  ...extra,
});

test("blockReason takes the latest move into blocked", () => {
  const card = {
    activity: [
      ev("2026-11-20T09:00:00Z", "created"),
      ev("2026-11-21T09:00:00Z", "status", {
        from: "initial",
        to: "blocked",
        text: "first",
      }),
      ev("2026-11-22T09:00:00Z", "status", {
        from: "blocked",
        to: "planning",
        text: "fixed",
      }),
      ev("2026-11-23T09:00:00Z", "status", {
        from: "planning",
        to: "blocked",
        text: "  needs an example  ",
      }),
      ev("2026-11-24T09:00:00Z", "comment", { text: "later" }),
    ],
  };
  assert.deepEqual(blockReason(card), {
    text: "needs an example",
    at: "2026-11-23T09:00:00Z",
  });
});

test("blockReason has no text for a blank move and null without one", () => {
  const blank = ev("2026-11-23T09:00:00Z", "status", { to: "blocked" });
  assert.deepEqual(blockReason({ activity: [blank] }), {
    text: null,
    at: "2026-11-23T09:00:00Z",
  });
  assert.equal(
    blockReason({ activity: [ev("2026-11-20T09:00:00Z", "created")] }),
    null,
  );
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
  const walk = (node, out = []) => {
    if (node instanceof Node) {
      out.push(node);
      node.children.forEach((c) => walk(c, out));
    }
    return out;
  };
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
  const all = (node, out = []) => {
    if (node instanceof Node) {
      out.push(node);
      node.children.forEach((c) => all(c, out));
    }
    return out;
  };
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
  assert.ok(when.attrs.title);
  assert.equal(text(find(el, "run-reason")[0]), "Ended: backlog empty");
  assert.match(text(find(el, "run-text")[0]), /Two cards worked/);
  const cards = find(el, "run-card");
  assert.deepEqual(
    cards.map((c) => [
      c.dataset.outcome,
      text(find(c, "tile-key")[0]),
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

test("a blocked row's tip names the cause and the reviewer's summary", () => {
  const { uninstall } = installDom();
  try {
    const card = {
      key: "CO-AB12CD34-5",
      type: "task",
      status: "blocked",
      subject: "s",
      blockCause: "review_limit",
      updatedAt: "2026-11-24T09:00:00Z",
      activity: [
        ev("2026-11-23T09:00:00Z", "block", {
          from: "verifying",
          to: "blocked",
          text: "Rename the `--x` flag.\n\nMore detail.",
        }),
        ev("2026-11-23T09:00:00Z", "block", {
          text: "Review round limit reached",
        }),
      ],
    };
    const row = blockedRow(card);
    assert.equal(row.dataset.holdTip, "");
    const tip = row.children.at(-1);
    assert.equal(tip.className, "tip");
    assert.equal(tip.id, "block-tip-CO-AB12CD34-5");
    assert.equal(tip.attrs["aria-hidden"], "true");
    assert.equal(
      tip.textContent,
      "Review round limit reached Rename the --x flag.",
    );
    const subject = row.querySelector(".card-subject");
    assert.equal(subject.attrs["aria-describedby"], tip.id);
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
