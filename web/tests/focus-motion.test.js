// Keyboard focus is always seen and motion stops when the user asks: read from
// style.css and the view sources, so a new rule or view is checked as well,
// plus the dialog focus helpers on fake nodes.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";

import { modalFocus, tabbables, tabWrap } from "../static/js/lib/dom.js";
import { play } from "../static/js/lib/flip.js";

const STATIC = new URL("../static/", import.meta.url);
const CSS = readFileSync(new URL("style.css", STATIC), "utf8");

const read = (dir) =>
  readdirSync(new URL(dir, STATIC))
    .filter((f) => f.endsWith(".js") && !f.endsWith(".test.js"))
    .map((f) => [`${dir}${f}`, readFileSync(new URL(dir + f, STATIC), "utf8")]);
const SOURCES = [
  ...read("js/lib/"),
  ...read("js/views/"),
  ["app.js", readFileSync(new URL("app.js", STATIC), "utf8")],
];

// Every rule as { scope, selector, decls }: the at-rules it sits in, its
// selector with whitespace collapsed, and its declarations as prop → value.
function rules(src) {
  const text = src.replace(/\/\*[\s\S]*?\*\//g, "");
  const out = [];
  const stack = [];
  let buf = "";
  for (const ch of text) {
    if (ch === "{") {
      stack.push({ head: buf.trim().replace(/\s+/g, " "), body: "" });
      buf = "";
    } else if (ch === "}") {
      const top = stack.pop();
      const body = top.body + buf;
      buf = "";
      if (top.head.startsWith("@")) continue;
      const decls = {};
      for (const d of body.split(";")) {
        const at = d.indexOf(":");
        if (at < 0) continue;
        decls[d.slice(0, at).trim()] = d
          .slice(at + 1)
          .trim()
          .replace(/\s+/g, " ");
      }
      out.push({
        scope: stack.map((s) => s.head),
        selector: top.head,
        decls,
      });
    } else if (ch === ";" && stack.length) {
      stack.at(-1).body += buf + ";";
      buf = "";
    } else buf += ch;
  }
  return out;
}

const RULES = rules(CSS);
const RING = "var(--card-back)";
const REDUCED = /^@media \(prefers-reduced-motion: reduce\)$/;

// An outline: none (or 0) whose rule shows focus another way: an accent
// border or shadow on the same element.
const removesRing = (r) =>
  /^(none|0)$/.test(r.decls.outline ?? "") ||
  r.decls["outline-style"] === "none" ||
  r.decls["outline-width"] === "0";
const ownRing = (r) =>
  Object.entries(r.decls).some(
    ([prop, value]) =>
      /^(box-shadow|border(-(top|right|bottom|left))?(-color)?)$/.test(prop) &&
      value.includes(RING),
  );

// Rules that drop the ring on their element because another one draws it:
// selector → the rule that does.
const RING_ELSEWHERE = {
  ".card-subject:focus-visible": [
    ".board-card:has(.card-subject:focus-visible)",
    ".blocked-row:has(.card-subject:focus-visible)",
    ".mini-card:has(.card-subject:focus-visible)",
  ],
};

// Rules that drop the ring on an element that is no control: a heading that
// takes focus only from script (tabindex -1), the class it carries.
const NOT_CONTROLS = { ".modal-title:focus-visible": "modal-title" };

// The ring rules each rule without one leans on, missing ones named.
function unrung(list) {
  const selectors = new Set(
    list
      .filter((r) => (r.decls.outline ?? "").includes(RING))
      .map((r) => r.selector),
  );
  return list
    .filter((r) => removesRing(r) && !ownRing(r))
    .filter((r) => {
      const elsewhere = RING_ELSEWHERE[r.selector];
      if (elsewhere) return !elsewhere.every((s) => selectors.has(s));
      return !(r.selector in NOT_CONTROLS);
    })
    .map((r) => r.selector);
}

// The hex colour tokens of :root, and of :root under the dark scheme.
function palette(dark) {
  const out = {};
  for (const r of RULES) {
    if (r.selector !== ":root") continue;
    const inDark = r.scope.some((s) => /prefers-color-scheme: dark/.test(s));
    if (inDark && !dark) continue;
    for (const [k, v] of Object.entries(r.decls))
      if (/^#[0-9a-f]{6}$/i.test(v)) out[k] = v;
  }
  return out;
}

function luminance(hex) {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

const contrast = (a, b) => {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
};

// The surfaces a focused control sits on.
const SURFACES = [
  "--bg",
  "--card",
  "--raised",
  "--panel",
  "--panel-hot",
  "--picked-face",
];

test("every focused control shows the accent ring by default", () => {
  const base = RULES.find((r) => r.selector === ":focus-visible");
  assert.equal(base?.decls.outline, `2px solid ${RING}`);
});

test("a focus rule that recolours its ring uses the ring colour", () => {
  const off = RULES.filter(
    (r) =>
      r.selector.includes(":focus") &&
      /var\(--/.test(r.decls.outline ?? "") &&
      !r.decls.outline.includes(RING),
  ).map((r) => r.selector);
  assert.deepEqual(off, []);
});

test("no outline: none is left without a ring in its place", () => {
  assert.deepEqual(unrung(RULES), []);
  for (const cls of Object.values(NOT_CONTROLS))
    for (const [file, src] of SOURCES)
      for (const m of src.matchAll(
        new RegExp(`class: "[^"]*\\b${cls}\\b`, "g"),
      ))
        assert.match(
          src.slice(m.index, src.indexOf("}", m.index)),
          /tabindex: "-1"/,
          `${file}: a .${cls} takes focus only from script`,
        );
});

test("the outline check catches what it is for", () => {
  const css = `
    .a:focus-visible { outline: none; }
    .b:focus-visible { outline: 0; border-bottom-color: ${RING}; }
    .card-subject:focus-visible { outline: none; }
    .c:focus-visible { outline-style: none; box-shadow: 0 0 0 2px ${RING}; }`;
  assert.deepEqual(unrung(rules(css)), [
    ".a:focus-visible",
    ".card-subject:focus-visible",
  ]);
});

test("the ring has at least 3:1 contrast on every surface, light and dark", () => {
  for (const dark of [false, true]) {
    const p = palette(dark);
    for (const s of SURFACES) {
      assert.ok(p[s] && p["--card-back"], `${s} is a hex token`);
      const ratio = contrast(p["--card-back"], p[s]);
      assert.ok(
        ratio >= 3,
        `${dark ? "dark" : "light"} ${s}: ${ratio.toFixed(2)}`,
      );
    }
  }
  assert.equal(contrast("#000000", "#ffffff").toFixed(0), "21");
});

test("Tab reaches every control: no positive tabindex reorders a view", () => {
  for (const [file, src] of SOURCES)
    assert.doesNotMatch(src, /tabindex["']?\s*[:,]\s*["']?[1-9]/i, file);
});

test("every modal dialog opens with its focus kept inside", () => {
  for (const [file, src] of SOURCES) {
    const opens = src.match(/\.showModal\(\)/g)?.length ?? 0;
    const kept = src.match(/\bmodalFocus\(/g)?.length ?? 0;
    assert.ok(kept >= opens, `${file}: ${opens} showModal, ${kept} modalFocus`);
    assert.doesNotMatch(
      src,
      /dialog\w*\.show\(\)/i,
      `${file}: a non-modal dialog`,
    );
  }
});

test("tabWrap keeps Tab and Shift+Tab inside the controls", () => {
  const [a, b, c] = ["a", "b", "c"];
  const items = [a, b, c];
  assert.equal(tabWrap(items, c), a);
  assert.equal(tabWrap(items, a, true), c);
  assert.equal(tabWrap(items, a), null);
  assert.equal(tabWrap(items, b, true), null);
  assert.equal(tabWrap(items, "title"), a);
  assert.equal(tabWrap(items, "title", true), c);
  assert.equal(tabWrap([], a), null);
});

function fakeEl(name, attrs = {}) {
  return {
    name,
    focused: 0,
    isConnected: true,
    disabled: false,
    shown: true,
    ...attrs,
    getAttribute(k) {
      return this[k] ?? null;
    },
    getClientRects() {
      return this.shown ? [{}] : [];
    },
    focus() {
      this.focused++;
      doc.activeElement = this;
    },
  };
}

const doc = { activeElement: null };

function fakeDialog(controls) {
  const listeners = {};
  return {
    ownerDocument: doc,
    querySelectorAll: () => controls,
    addEventListener(type, fn) {
      (listeners[type] ??= []).push(fn);
    },
    fire(type, e = {}) {
      const fns = listeners[type] ?? [];
      if (type === "close") listeners.close = [];
      for (const fn of fns) fn(e);
    },
    listeners,
  };
}

test("tabbables leaves out disabled, hidden and roving-out controls", () => {
  const on = fakeEl("on");
  const list = [
    on,
    fakeEl("off", { disabled: true }),
    fakeEl("gone", { shown: false }),
    fakeEl("roving", { tabindex: "-1" }),
    fakeEl("hidden", { type: "hidden" }),
  ];
  assert.deepEqual(tabbables({ querySelectorAll: () => list }), [on]);
});

test("modalFocus wraps Tab inside the dialog and returns focus on close", () => {
  const opener = fakeEl("opener");
  const [first, last] = [fakeEl("first"), fakeEl("last")];
  const dialog = fakeDialog([first, last]);
  doc.activeElement = opener;
  modalFocus(dialog);
  modalFocus(dialog);
  assert.equal(dialog.listeners.keydown.length, 1, "one trap per dialog");

  let prevented = 0;
  const key = (k, shiftKey = false) =>
    dialog.fire("keydown", {
      key: k,
      shiftKey,
      preventDefault: () => prevented++,
    });
  doc.activeElement = last;
  key("Tab");
  assert.equal(doc.activeElement, first);
  key("Tab", true);
  assert.equal(doc.activeElement, last);
  key("Enter");
  assert.equal(prevented, 2);

  dialog.fire("close");
  assert.equal(opener.focused, 2, "both opens return to the opener");
});

test("modalFocus falls back when the opener left the page", () => {
  const opener = fakeEl("opener", { isConnected: false });
  const title = fakeEl("title");
  const dialog = fakeDialog([]);
  modalFocus(dialog, { opener, fallback: () => title });
  dialog.fire("close");
  assert.equal(opener.focused, 0);
  assert.equal(title.focused, 1);

  const kept = fakeEl("kept");
  doc.activeElement = kept;
  modalFocus(dialog, { opener: null });
  dialog.fire("close");
  assert.equal(kept.focused, 0, "opener null leaves focus to the caller");
});

test("reduced motion stops every CSS animation and transition", () => {
  const reduced = RULES.filter((r) => r.scope.some((s) => REDUCED.test(s)));
  const all = reduced.find(
    (r) => r.selector === "*, *::before, *::after, ::backdrop",
  );
  assert.equal(all?.decls.animation, "none !important");
  assert.equal(all?.decls.transition, "none !important");
  const moving = reduced.flatMap((r) =>
    Object.entries(r.decls)
      .filter(([p]) => /^(animation|transition)/.test(p))
      .filter(([, v]) => !/^(none|0s)( !important)?$/.test(v))
      .map(([p, v]) => `${r.selector} { ${p}: ${v} }`),
  );
  assert.deepEqual(moving, []);
});

test("reduced motion stops the JS motion too", () => {
  for (const [file, src] of SOURCES) {
    if (file !== "js/lib/flip.js")
      assert.doesNotMatch(
        src,
        /\.animate\(/,
        `${file}: animates outside flip.js`,
      );
    assert.doesNotMatch(
      src,
      /behavior:\s*["']smooth/,
      `${file}: smooth scroll`,
    );
    for (const m of src.matchAll(/\bplay\([^)]*\)/g))
      assert.match(m[0], /reduced/, `${file}: ${m[0]} ignores reduced motion`);
  }
  let animated = 0;
  const tile = {
    dataset: { key: "CO-1" },
    getBoundingClientRect: () => ({ left: 10, top: 10, width: 5, height: 5 }),
    animate: () => animated++,
  };
  const root = {
    querySelectorAll: (s) => (s.includes("flip-ghost[") ? [] : [tile]),
  };
  const before = new Map([["CO-1", { left: 200, top: 10 }]]);
  assert.deepEqual(play(root, before, { reduced: true }), []);
  assert.equal(animated, 0);
});
