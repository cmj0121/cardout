import { test } from "node:test";
import assert from "node:assert/strict";

import { parseProposal, proposalOf } from "./proposal.js";

const fence = (body, lang = "json") => `\`\`\`${lang}\n${body}\n\`\`\``;
const roots = [
  {
    type: "story",
    subject: "Story",
    summary: "Why",
    ac: ["yes?"],
    depends_on: [],
    children: [{ type: "task", subject: "Task", ac: ["done?"] }],
  },
];

const blocked = (text, over = {}) => ({
  key: "CO-3F9A1B2C-1",
  type: "epic",
  status: "blocked",
  blockCause: "gaps",
  activity: [
    { kind: "block", to: "blocked", text: "older ```json\n[]\n```" },
    { kind: "comment", text: fence(JSON.stringify(roots)) },
    { kind: "block", to: "blocked", text },
  ],
  ...over,
});

test("parseProposal reads the first json fence that holds cards", () => {
  const text = [
    "Gaps:",
    fence("not json"),
    fence('{"type": "task"}'),
    fence(JSON.stringify(roots)),
    fence(JSON.stringify([{ type: "task", subject: "Later" }])),
  ].join("\n\n");
  assert.deepEqual(parseProposal(text), [
    {
      type: "story",
      subject: "Story",
      summary: "Why",
      ac: ["yes?"],
      depends_on: [],
      children: [
        {
          type: "task",
          subject: "Task",
          summary: "",
          ac: ["done?"],
          depends_on: [],
          children: [],
        },
      ],
    },
  ]);
});

test("parseProposal finds a fence inside a list and keeps agent and model", () => {
  const body = JSON.stringify([
    { type: "bug", subject: "B", for_agent: "claude", model: "opus" },
  ]);
  const text = `- proposal:\n\n  ${fence(body).replaceAll("\n", "\n  ")}`;
  const [r] = parseProposal(text);
  assert.equal(r.for_agent, "claude");
  assert.equal(r.model, "opus");
});

test("parseProposal answers null without a usable fence", () => {
  for (const text of [
    "",
    null,
    "no fence here",
    fence(JSON.stringify(roots), "js"),
    fence(JSON.stringify(roots), ""),
    fence("[1, 2"),
    fence("[]"),
    fence("{}"),
    fence('[{"type": "task"}]'),
    fence('[{"type": "task", "subject": "  "}]'),
    fence('[{"type": "chore", "subject": "x"}]'),
    fence('[{"type": "task", "subject": "x", "ac": "one"}]'),
    fence('[{"type": "task", "subject": "x", "ac": [1]}]'),
    fence('[{"type": "task", "subject": "x", "summary": 3}]'),
    fence('[{"type": "task", "subject": "x", "model": 3}]'),
    fence('[{"type": "task", "subject": "x", "depends_on": [2]}]'),
    fence('[{"type": "story", "subject": "x", "children": {}}]'),
    fence('[{"type": "story", "subject": "x", "children": [{}]}]'),
    fence("[null]"),
    fence("[[]]"),
  ])
    assert.equal(parseProposal(text), null, String(text));
});

test("proposalOf reads only a gaps or proposal block of a blocked goal", () => {
  const text = fence(JSON.stringify(roots));
  assert.equal(proposalOf(blocked(text))[0].subject, "Story");
  assert.equal(
    proposalOf(blocked(text, { type: "story", blockCause: "proposal" })).length,
    1,
  );
  assert.equal(proposalOf(blocked(text, { type: "task" })), null);
  assert.equal(proposalOf(blocked(text, { status: "verifying" })), null);
  assert.equal(proposalOf(blocked(text, { blockCause: "question" })), null);
  assert.equal(proposalOf(blocked(text, { blockCause: null })), null);
  assert.equal(proposalOf(blocked("no cards")), null, "only the latest block");
  assert.equal(proposalOf(blocked(text, { activity: [] })), null);
  assert.equal(proposalOf(null), null);
});
