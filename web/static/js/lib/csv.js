// Write-only RFC 4180 CSV with a spreadsheet formula-injection guard. The
// column titles are the file's format, like its status and type values, so
// they stay in English whatever the UI language. A column's `get` takes the
// card and `pos`, each key's 0-based place in its repository's rank order.
import { byRank } from "./model.js";

export const CSV_COLUMNS = [
  { title: "Key", get: (c) => c.key },
  { title: "Type", get: (c) => c.type },
  { title: "Status", get: (c) => c.status },
  { title: "Subject", get: (c) => c.subject },
  { title: "Summary", get: (c) => c.summary },
  { title: "Acceptance criteria", get: (c) => c.ac.join("\n") },
  { title: "Parent", get: (c) => c.parent },
  { title: "Rank", get: (c, pos) => pos.get(c.key) },
  { title: "Picked by", get: (c) => c.pick?.agent },
  { title: "Picked at", get: (c) => c.pick?.at },
  { title: "Branch", get: (c) => c.branch },
  { title: "Pull request", get: (c) => c.pr },
  { title: "Created", get: (c) => c.createdAt },
  { title: "Updated", get: (c) => c.updatedAt },
];

// A cell a spreadsheet may run as a formula: one opening with a tab or CR, or
// with = + - @ (or their full-width forms, which some spreadsheets fold to
// ASCII) after any whitespace.
const FORMULA = /^(?:[\t\r]|\s*[=+\-@\uff1d\uff0b\uff0d\uff20])/;

export function csvCell(value) {
  let s = value == null ? "" : String(value);
  if (FORMULA.test(s)) s = `'${s}`;
  return /[",\r\n]/.test(s) ? `"${s.replaceAll('"', '""')}"` : s;
}

// `cards` are the rows to write and `all` every card of their repository, so
// "Rank" is a card's place on the whole board (0, 1, 2…) whichever rows a
// filter left: the stored rank is only a sort key.
export function toCSV(cards, all = cards) {
  const pos = new Map([...all].sort(byRank).map((c, i) => [c.key, i]));
  const rows = [
    CSV_COLUMNS.map((c) => c.title),
    ...cards.map((card) => CSV_COLUMNS.map((c) => c.get(card, pos))),
  ];
  return rows.map((r) => r.map(csvCell).join(",") + "\r\n").join("");
}

export function csvFilename(repoName, date = new Date()) {
  const slug = repoName.replace(/[^A-Za-z0-9._-]+/g, "-");
  return `cardout-${slug}-${date.toISOString().slice(0, 10)}.csv`;
}

export function downloadCSV(filename, text) {
  downloadBlob(
    filename,
    new Blob(["\ufeff", text], { type: "text/csv;charset=utf-8" }),
  );
}

// Saves blob as a file named filename, through a link the browser clicks.
export function downloadBlob(filename, blob) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
