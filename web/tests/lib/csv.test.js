// Tests for csv.js: the card export's rows, quoting, formula guard and file
// name.
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  CSV_COLUMNS,
  csvCell,
  csvFilename,
  toCSV,
} from "../../static/js/lib/csv.js";

const card = {
  key: "CO-3F9A1B2C-42",
  repo: "3F9A1B2C",
  id: 42,
  type: "task",
  subject: "Plain subject",
  summary: "",
  ac: ["first", "second"],
  status: "processing",
  parent: "CO-3F9A1B2C-7",
  rank: 3,
  pick: { agent: "claude-agent", at: "2026-11-27T10:42:00.000Z" },
  branch: "feat/x",
  pr: null,
  createdAt: "2026-11-20T08:00:00.000Z",
  updatedAt: "2026-11-27T10:42:00.000Z",
  activity: [],
};

test("toCSV writes a header and one CRLF-terminated row per card", () => {
  const out = toCSV([card]);
  assert.ok(out.endsWith("\r\n"));
  const lines = out.split("\r\n");
  assert.equal(lines.length, 3);
  assert.equal(lines[2], "");
  assert.equal(lines[0], CSV_COLUMNS.map((c) => c.title).join(","));
  assert.equal(
    lines[1],
    [
      "CO-3F9A1B2C-42",
      "task",
      "processing",
      "Plain subject",
      "",
      '"first\nsecond"',
      "CO-3F9A1B2C-7",
      "3",
      "claude-agent",
      "2026-11-27T10:42:00.000Z",
      "feat/x",
      "",
      "2026-11-20T08:00:00.000Z",
      "2026-11-27T10:42:00.000Z",
    ].join(","),
  );
});

test("toCSV of no cards is the header alone", () => {
  assert.equal(toCSV([]), CSV_COLUMNS.map((c) => c.title).join(",") + "\r\n");
});

test("csvCell quotes fields with quote, comma, CR or LF and doubles quotes", () => {
  assert.equal(csvCell("plain"), "plain");
  assert.equal(csvCell('say "hi"'), '"say ""hi"""');
  assert.equal(csvCell("a,b"), '"a,b"');
  assert.equal(csvCell("a\nb"), '"a\nb"');
  assert.equal(csvCell("a\rb"), '"a\rb"');
  assert.equal(csvCell(null), "");
  assert.equal(csvCell(undefined), "");
  assert.equal(csvCell(0), "0");
});

test("csvCell guards cells that a spreadsheet would run as a formula", () => {
  assert.equal(csvCell("=1+1"), "'=1+1");
  assert.equal(csvCell("+1"), "'+1");
  assert.equal(csvCell("-1"), "'-1");
  assert.equal(csvCell("@SUM(A1)"), "'@SUM(A1)");
  assert.equal(csvCell("\tx"), "'\tx");
  assert.equal(csvCell("\rx"), '"\'\rx"');
  assert.equal(csvCell('=HYPERLINK("x","y")'), '"\'=HYPERLINK(""x"",""y"")"');
  assert.equal(csvCell("a=b"), "a=b");
});

test("csvFilename names the repo and date and keeps only safe characters", () => {
  assert.equal(
    csvFilename("cmj/cardout", new Date("2026-11-27T12:00:00Z")),
    "cardout-cmj-cardout-2026-11-27.csv",
  );
});
