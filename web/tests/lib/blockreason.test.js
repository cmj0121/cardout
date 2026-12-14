// Tests for blockreason.js: the event that blocked a card, its cause's label
// and the one-line summary of its reason.
import { after, before, test } from "node:test";
import assert from "node:assert/strict";

import { installDom } from "../support/fake-dom.js";
import {
  BLOCK_CAUSES,
  SUMMARY_MAX,
  blockEvent,
  blockSummary,
  blockTipBody,
  causeGroup,
  causeLabel,
  clip,
} from "../../static/js/lib/blockreason.js";
import { setLocale } from "../../static/js/lib/i18n.js";
import en from "../../static/js/locales/en.js";
import zhTW from "../../static/js/locales/zh-TW.js";

let dom;
before(() => (dom = installDom()));
after(() => dom.uninstall());

// A card's lastBlock as the server sends it.
const ref = (at, text) => ({
  at,
  actor: { kind: "agent", name: "claude-code" },
  ...(text ? { text } : {}),
});

test("blockEvent is the card's lastBlock, never read from its activity", () => {
  const lastBlock = ref("2026-11-23T09:00:00Z", "second");
  assert.equal(blockEvent({ lastBlock }), lastBlock);
  const move = { at: "2026-11-21T09:00:00Z", kind: "fail", to: "blocked" };
  assert.equal(blockEvent({ activity: [move] }), null);
  assert.equal(blockEvent({}), null);
});

test("a review-round limit summarises the reviewer's comment, not the notice", () => {
  const card = {
    blockCause: "review_limit",
    lastBlock: ref("2026-11-23T09:00:00Z", "Please **rename** the flag."),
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
    lastBlock: ref(
      "2026-11-23T09:00:00Z",
      "```text\nFAIL\n```\n\n`make test` failed in *store*.\n\nDetails below.",
    ),
  };
  const s = blockSummary(card);
  assert.equal(s.label, "Retry limit reached");
  assert.equal(s.text, "make test failed in store.");
});

test("blockSummary cuts a long reason to SUMMARY_MAX ending in …", () => {
  const long = "word ".repeat(60);
  const card = {
    blockCause: "question",
    lastBlock: ref("2026-11-23T09:00:00Z", long),
  };
  const { text } = blockSummary(card);
  assert.ok(Array.from(text).length <= SUMMARY_MAX);
  assert.ok(text.endsWith("…"));
  assert.ok(!text.endsWith(" …"));
});

test("blockSummary has no text without a reason and falls back on unknown", () => {
  const s = blockSummary({ updatedAt: "2026-11-20T09:00:00Z" });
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
    lastBlock: ref("2026-11-23T09:00:00Z", "Split it."),
  };
  const [label, , text] = blockTipBody(card);
  assert.equal(label.className, "block-tip-cause");
  assert.equal(label.textContent, "Proposal to settle");
  assert.equal(text.className, "block-tip-text");
  assert.equal(text.textContent, "Split it.");
  const [, , none] = blockTipBody({});
  assert.equal(none.className, "block-tip-text block-tip-none");
  assert.equal(none.textContent, "No block reason recorded");
});
