import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../../../testdata/fake-api.js";
import { TYPES } from "../model.js";
import {
  blockedRow,
  blockReason,
  relativeTime,
  render,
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
