import { after, before, test } from "node:test";
import assert from "node:assert/strict";

import { installDom } from "../../testdata/fake-dom.js";
import {
  BLOCK_CAUSES,
  SUMMARY_MAX,
  blockEvent,
  blockSummary,
  blockTipBody,
  causeGroup,
  causeLabel,
  clip,
} from "./blockreason.js";
import { setLocale } from "./i18n.js";
import en from "./locales/en.js";
import zhTW from "./locales/zh-TW.js";

let dom;
before(() => (dom = installDom()));
after(() => dom.uninstall());

const ev = (at, kind, extra = {}) => ({
  at,
  kind,
  actor: { kind: "agent", name: "claude-code" },
  text: "",
  ...extra,
});

test("blockEvent takes the latest move into blocked, of any kind", () => {
  const block = ev("2026-11-23T09:00:00Z", "block", {
    from: "processing",
    to: "blocked",
    text: "second",
  });
  const card = {
    activity: [
      ev("2026-11-20T09:00:00Z", "created"),
      ev("2026-11-21T09:00:00Z", "fail", {
        from: "verifying",
        to: "blocked",
        text: "first",
      }),
      ev("2026-11-22T09:00:00Z", "unblock", { from: "blocked", to: "queued" }),
      block,
      ev("2026-11-24T09:00:00Z", "comment", { text: "later" }),
    ],
  };
  assert.equal(blockEvent(card), block);
  assert.equal(blockEvent({ activity: [] }), null);
  assert.equal(blockEvent({}), null);
});

test("a review-round limit summarises the reviewer's comment, not the notice", () => {
  const card = {
    blockCause: "review_limit",
    activity: [
      ev("2026-11-23T09:00:00Z", "block", {
        actor: { kind: "human", name: "cmj0121" },
        from: "verifying",
        to: "blocked",
        text: "Please **rename** the flag.",
      }),
      ev("2026-11-23T09:00:00Z", "block", {
        actor: { kind: "system", name: "cardout" },
        text: "Review round limit reached: changes requested 3 of 3 times.",
      }),
    ],
  };
  assert.deepEqual(blockSummary(card), {
    cause: "review_limit",
    label: "Review round limit reached",
    text: "Please rename the flag.",
    at: "2026-11-23T09:00:00Z",
  });
});

test("blockSummary drops fenced code and Markdown from the first paragraph", () => {
  const card = {
    blockCause: "retry_limit",
    activity: [
      ev("2026-11-23T09:00:00Z", "fail", {
        to: "blocked",
        text: "```text\nFAIL\n```\n\n`make test` failed in *store*.\n\nDetails below.",
      }),
    ],
  };
  const s = blockSummary(card);
  assert.equal(s.label, "Retry limit reached");
  assert.equal(s.text, "make test failed in store.");
});

test("blockSummary cuts a long reason to SUMMARY_MAX ending in …", () => {
  const long = "word ".repeat(60);
  const card = {
    blockCause: "question",
    activity: [
      ev("2026-11-23T09:00:00Z", "block", { to: "blocked", text: long }),
    ],
  };
  const { text } = blockSummary(card);
  assert.ok(Array.from(text).length <= SUMMARY_MAX);
  assert.ok(text.endsWith("…"));
  assert.ok(!text.endsWith(" …"));
});

test("blockSummary has no text without a reason and falls back on unknown", () => {
  const s = blockSummary({ activity: [], updatedAt: "2026-11-20T09:00:00Z" });
  assert.deepEqual(s, {
    cause: "unknown",
    label: "Blocked",
    text: null,
    at: "2026-11-20T09:00:00Z",
  });
});

test("clip keeps short text and counts code points", () => {
  assert.equal(clip("short"), "short");
  assert.equal(clip("a".repeat(SUMMARY_MAX)), "a".repeat(SUMMARY_MAX));
  assert.equal(clip("阻".repeat(150)), `${"阻".repeat(SUMMARY_MAX - 1)}…`);
  assert.equal(clip("😀😀😀", 2), "😀…");
});

test("every cause has a label in English and Traditional Chinese", () => {
  for (const cause of BLOCK_CAUSES) {
    assert.ok(en[`blockCause.${cause}`], cause);
    assert.ok(zhTW[`blockCause.${cause}`], cause);
  }
  assert.equal(causeLabel("nonsense"), "Blocked");
  setLocale("zh-TW");
  try {
    assert.equal(causeLabel("missing_ac"), "缺少驗收條件");
  } finally {
    setLocale("en");
  }
});

test("causeGroup puts the retry and merge limits apart; all else asks for a decision", () => {
  const limits = ["retry_limit", "merge_limit"];
  for (const cause of BLOCK_CAUSES)
    assert.equal(
      causeGroup(cause),
      limits.includes(cause) ? "limit" : "decision",
      cause,
    );
  for (const cause of [null, undefined, "", "nonsense"])
    assert.equal(causeGroup(cause), "decision", String(cause));
});

test("a rules change asks for a decision, labelled in both locales", () => {
  assert.ok(BLOCK_CAUSES.includes("rules_change"));
  assert.equal(causeGroup("rules_change"), "decision");
  assert.equal(causeLabel("rules_change"), "Rules change to review");
  setLocale("zh-TW");
  try {
    assert.equal(causeLabel("rules_change"), "規則變更待審");
  } finally {
    setLocale("en");
  }
});

test("blockTipBody shows the label, then the summary or no reason", () => {
  const card = {
    blockCause: "proposal",
    activity: [
      ev("2026-11-23T09:00:00Z", "block", { to: "blocked", text: "Split it." }),
    ],
  };
  const [label, , text] = blockTipBody(card);
  assert.equal(label.className, "block-tip-cause");
  assert.equal(label.textContent, "Proposal to settle");
  assert.equal(text.className, "block-tip-text");
  assert.equal(text.textContent, "Split it.");
  const [, , none] = blockTipBody({ activity: [] });
  assert.equal(none.className, "block-tip-text block-tip-none");
  assert.equal(none.textContent, "No block reason recorded");
});
