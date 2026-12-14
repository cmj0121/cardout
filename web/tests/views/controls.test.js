// Every view's controls are icons: no button is made of text alone, and
// every icon control is built by iconAction, which gives it an accessible
// name and a tip. Read from the sources, so a new view is checked as well.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";

const VIEWS = new URL("../../static/js/views/", import.meta.url);
const STATIC = new URL("../../static/", import.meta.url);

const SOURCES = [
  ...readdirSync(VIEWS)
    .filter((f) => f.endsWith(".js") && !f.endsWith(".test.js"))
    .map((f) => [`views/${f}`, readFileSync(new URL(f, VIEWS), "utf8")]),
  ["app.js", readFileSync(new URL("app.js", STATIC), "utf8")],
  ["toast.js", readFileSync(new URL("js/lib/toast.js", STATIC), "utf8")],
];

// The text of the balanced (...) or {...} that opens at src[start].
function balanced(src, start) {
  const open = src[start];
  const close = open === "(" ? ")" : "}";
  let depth = 0;
  for (let i = start; i < src.length; i++) {
    if (src[i] === open) depth++;
    else if (src[i] === close && --depth === 0) return src.slice(start, i + 1);
  }
  throw new Error(`unbalanced ${open} at ${start}`);
}

// → the attrs text of every h(tag, {...}) call in src.
function calls(src, tag) {
  const out = [];
  const re = new RegExp(`\\bh\\(\\s*"${tag}",\\s*\\{`, "g");
  for (const m of src.matchAll(re))
    out.push(balanced(src, m.index + m[0].length - 1));
  return out;
}

// Buttons that are not actions: tabs, filter chips and a column's fold
// toggle name what they show; the bell builds iconAction's shape itself to
// swap its icon and name in place.
const NOT_ACTIONS = [
  /role: "tab"/,
  /class: "chip"/,
  /class: "pile-toggle"/,
  /class: "icon-button notify-toggle"/,
];

test("no view builds a text button: each one is an iconAction", () => {
  const found = [];
  for (const [file, src] of SOURCES)
    for (const attrs of calls(src, "button"))
      if (!NOT_ACTIONS.some((re) => re.test(attrs)))
        found.push(`${file}: h("button", ${attrs.split("\n")[0]}…`);
  assert.deepEqual(found, []);
});

test("no view styles a link or button as a text button", () => {
  const found = SOURCES.filter(([, src]) => /class: "button[ "]/.test(src)).map(
    ([file]) => file,
  );
  assert.deepEqual(found, []);
});

test("every iconAction call names its control", () => {
  let seen = 0;
  for (const [file, src] of SOURCES)
    for (const m of src.matchAll(/\biconAction\(/g)) {
      const call = balanced(src, m.index + m[0].length - 1);
      if (/^\(\s*tag,/.test(call)) continue;
      seen++;
      assert.match(call, /\blabel\b/, `${file}: ${call.split("\n")[0]}`);
    }
  assert.ok(seen > 30, `found ${seen} iconAction calls`);
});

test("the old tooltip classes are gone, in the views and the stylesheet", () => {
  const css = readFileSync(new URL("style.css", STATIC), "utf8");
  for (const [file, src] of [...SOURCES, ["style.css", css]])
    assert.doesNotMatch(src, /\.?(icon|pick|check)-tip\b(?!-)/, file);
});
