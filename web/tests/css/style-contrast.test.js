// The theme tokens in style.css meet WCAG AA in the light and dark theme: text
// at 4.5:1 against the surface it sits on, and the parts of controls, rings
// and icons a reader must see at 3:1. Each pair below names where it is used,
// so a colour change that drops a pair below the line fails here first.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const CSS = readFileSync(
  new URL("../../static/style.css", import.meta.url),
  "utf8",
).replace(/\/\*[\s\S]*?\*\//g, "");

const TEXT = 4.5;
const NON_TEXT = 3;

// The custom properties declared in the first block whose head matches `head`.
function block(src, head) {
  const found = src.match(head);
  assert.ok(found, `style.css has ${head}`);
  const open = found.index + found[0].length - 1;
  const close = src.indexOf("}", open);
  const tokens = {};
  for (const [, name, value] of src
    .slice(open + 1, close)
    .matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) {
    tokens[name] = value.trim().replace(/\s+/g, " ");
  }
  return tokens;
}

const LIGHT = block(CSS, /^:root\s*\{/m);
const THEMES = {
  light: LIGHT,
  dark: {
    ...LIGHT,
    ...block(
      CSS,
      /@media\s*\(prefers-color-scheme:\s*dark\)\s*\{\s*:root\s*\{/,
    ),
  },
};

// An sRGB colour as [r, g, b] in 0..1: hex, hsl(), var() and
// color-mix(in srgb, …), the forms the tokens use.
function colour(value, tokens) {
  const v = value.trim();
  const ref = v.match(/^var\((--[\w-]+)\)$/);
  if (ref) {
    assert.ok(ref[1] in tokens, `${ref[1]} is a token`);
    return colour(tokens[ref[1]], tokens);
  }
  const hex = v.match(/^#([0-9a-f]{3}|[0-9a-f]{6})$/i);
  if (hex) {
    const h =
      hex[1].length === 3 ? [...hex[1]].map((c) => c + c).join("") : hex[1];
    return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16) / 255);
  }
  const hsl = v.match(/^hsl\(([\d.]+) ([\d.]+)% ([\d.]+)%\)$/);
  if (hsl) return fromHsl(Number(hsl[1]), hsl[2] / 100, hsl[3] / 100);
  const mix = v.match(/^color-mix\(in srgb, (.+) ([\d.]+)%, (.+)\)$/);
  if (mix) {
    const p = mix[2] / 100;
    const a = colour(mix[1], tokens);
    const b = colour(mix[3], tokens);
    return a.map((c, i) => c * p + b[i] * (1 - p));
  }
  assert.fail(`cannot read the colour ${v}`);
}

function fromHsl(h, s, l) {
  const k = (n) => (n + h / 30) % 12;
  const a = s * Math.min(l, 1 - l);
  return [0, 8, 4].map(
    (n) => l - a * Math.max(-1, Math.min(k(n) - 3, 9 - k(n), 1)),
  );
}

// WCAG 2.x relative luminance and contrast ratio.
const luminance = (rgb) => {
  const [r, g, b] = rgb.map((c) =>
    c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4,
  );
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};

function contrast(a, b) {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

const v = (name) => `var(--${name})`;
const over = (tone, pct, surface) =>
  `color-mix(in srgb, ${v(tone)} ${pct}%, ${v(surface)})`;
const each = (fgs, bgs, where) =>
  fgs.flatMap((fg) => bgs.map((bg) => [v(fg), v(bg), where]));

const SURFACES = ["bg", "card", "raised", "panel", "panel-hot", "picked-face"];
const STATUSES = [
  "faint",
  "queued",
  "story",
  "card-back",
  "epic",
  "landed",
  "alarm",
];

// [text colour, background, where] that must reach 4.5:1.
const TEXT_PAIRS = [
  ...each(["ink", "muted"], SURFACES, "body and muted text on every surface"),
  ...each(
    ["quiet"],
    ["bg", "card", "picked-face", "panel"],
    ".tile-key, .tile-menu-button, .assign-mark code",
  ),
  ...each(
    ["card-back"],
    ["bg", "card", "raised", "panel", "picked-face"],
    "links, .pick-badge, .pick-label, .edit-mark",
  ),
  ...each(
    ["alarm"],
    ["bg", "card", "raised", "panel"],
    ".form-error, .menu-forget, .side-blocked .count, .setup-danger .setup-title, .setup-tab-marked",
  ),
  ...each(
    ["landed", "epic", "queued"],
    ["bg", "card"],
    ".status-tag, .read-ok, .read-warn, .gh-note-ok",
  ),
  ...each(
    ["on-accent"],
    ["card-back", "alarm"],
    ".button-primary, .button-danger, .side-link.side-hot",
  ),
  [
    v("on-accent"),
    "color-mix(in srgb, var(--card-back) 85%, var(--ink))",
    ".icon-button-primary:hover",
  ],
  ...each(
    ["ink"],
    ["card", "panel"],
    ".button-secondary, .icon-button-secondary and their hover",
  ),
  [v("bg"), v("ink"), ".tip"],
  ...["ink", "muted", "card-back"].map((fg) => [
    v(fg),
    "color-mix(in srgb, var(--panel) 50%, var(--card))",
    ".markdown striped table row",
  ]),
  ...STATUSES.map((s) => [
    v("ink"),
    over(s, 16, "card"),
    `.pile-title .count in a ${s} column`,
  ]),
  [v("landed"), over("landed", 16, "card"), ".column-merged .count"],
  ...["alarm", "queued"].map((t) => [
    v(t),
    over(t, 14, "card"),
    `.cause-chip in ${t}`,
  ]),
];

// [colour, what it sits on, where] that must reach 3:1.
const NON_TEXT_PAIRS = [
  ...each(["card-back"], SURFACES, "focus ring"),
  ...each(["edge"], ["bg", "card", "raised", "panel"], "control borders"),
  ...each(["panel-ring"], ["panel", "panel-hot"], "drop-target ring"),
  ...each(
    ["muted", "epic", "story", "alarm"],
    ["card", "picked-face"],
    ".type .icon (--mark)",
  ),
  ...each(
    [...STATUSES, "edge"],
    ["panel", "card"],
    "status swatch, strip and notch (--status, --swatch), .setup-tab-mark",
  ),
  ...["card-back", "landed", "queued", "alarm"].map((t) => [
    v(t),
    over(t, 14, "raised"),
    `.toast-icon in a ${t} toast`,
  ]),
  ...each(
    ["edge"],
    ["card", "panel"],
    ".button-secondary, .icon-button-secondary border",
  ),
  [v("alarm"), v("bg"), "--hot-ring"],
  [v("faint"), v("bg"), ".breadcrumb separator"],
];

// Text colours with no text pair above, and why.
const NOT_TEXT = {
  "--faint": "disabled items and the breadcrumb separator only",
  "--mark": "icons, checked as non-text",
  "--tone": "icons, checked as non-text",
  "--on-avatar": "checked against every avatar hue below",
};

function failures(pairs, min) {
  const out = [];
  for (const [theme, tokens] of Object.entries(THEMES)) {
    for (const [fg, bg, where] of pairs) {
      const ratio = contrast(colour(fg, tokens), colour(bg, tokens));
      if (ratio < min)
        out.push(`${theme}: ${fg} on ${bg} (${where}) ${ratio.toFixed(2)}:1`);
    }
  }
  return out;
}

test("contrast follows WCAG 2.x", () => {
  const white = colour("#fff", {});
  const black = colour("#000000", {});
  assert.equal(contrast(white, black).toFixed(2), "21.00");
  assert.equal(contrast(white, white), 1);
  assert.equal(contrast(colour("#767676", {}), white).toFixed(2), "4.54");
  assert.deepEqual(
    colour("hsl(120 100% 25%)", {}).map((c) => c.toFixed(3)),
    ["0.000", "0.500", "0.000"],
  );
  assert.deepEqual(
    colour("color-mix(in srgb, var(--a) 25%, #000)", { "--a": "#fff" }),
    [0.25, 0.25, 0.25],
  );
});

test("a pair below the line is reported in each theme", () => {
  assert.equal(
    failures([["#777777", "#ffffff", "grey on white"]], TEXT).length,
    2,
  );
  assert.deepEqual(
    failures([["#777777", "#ffffff", "grey on white"]], NON_TEXT),
    [],
  );
});

test("both themes declare their colours", () => {
  assert.notEqual(THEMES.dark["--bg"], THEMES.light["--bg"]);
  for (const name of ["--ink", "--muted", "--card-back", "--edge", "--panel"]) {
    assert.ok(name in LIGHT, `${name} in :root`);
  }
});

test("text reaches 4.5:1 in both themes", () => {
  assert.deepEqual(failures(TEXT_PAIRS, TEXT), []);
});

test("rings, control borders and icons reach 3:1 in both themes", () => {
  assert.deepEqual(failures(NON_TEXT_PAIRS, NON_TEXT), []);
});

test("avatar initials reach 4.5:1 on every hue", () => {
  for (const [theme, tokens] of Object.entries(THEMES)) {
    const [, s, l] = tokens["--avatar-tint"].match(
      /^hsl\([\d.]+ ([\d.]+)% ([\d.]+)%\)$/,
    );
    const text = colour(v("on-avatar"), tokens);
    let worst = { hue: 0, ratio: Infinity };
    for (let hue = 0; hue < 360; hue++) {
      const ratio = contrast(text, fromHsl(hue, s / 100, l / 100));
      if (ratio < worst.ratio) worst = { hue, ratio };
    }
    assert.ok(
      worst.ratio >= TEXT,
      `${theme}: hue ${worst.hue} ${worst.ratio.toFixed(2)}:1`,
    );
  }
});

test("every text colour in style.css is checked", () => {
  const checked = new Set(
    TEXT_PAIRS.map(([fg]) => fg.match(/^var\((--[\w-]+)\)$/)?.[1]),
  );
  const used = new Set(
    [...CSS.matchAll(/(?:^|[;{\s])color:\s*var\((--[\w-]+)\)/g)].map(
      (m) => m[1],
    ),
  );
  assert.ok(used.size > 5, `found ${used.size} text colours`);
  const unchecked = [...used].filter(
    (t) => !checked.has(t) && !(t in NOT_TEXT),
  );
  assert.deepEqual(unchecked, []);
});

test("buttons come in three tiers: primary, secondary and danger", () => {
  for (const tier of ["primary", "secondary", "danger"]) {
    assert.match(CSS, new RegExp(`\\.button-${tier}\\b[^{]*\\{`));
    assert.match(CSS, new RegExp(`\\.icon-button-${tier}\\b[^{]*\\{`));
  }
  const rule = (sel) =>
    CSS.match(new RegExp(`\\n${sel.replace(".", "\\.")} \\{([^}]*)\\}`))[1];
  for (const sel of [".button-secondary", ".icon-button-secondary"]) {
    assert.match(rule(sel), /background: var\(--card\)/, sel);
    assert.match(rule(sel), /color: var\(--ink\)/, sel);
    assert.match(rule(sel), /var\(--edge\)/, sel);
  }
});

test("the Blocked page's two cause groups wear different colours", () => {
  const rule = (sel) =>
    CSS.match(
      new RegExp(`\\n${sel.replace(/[.[\]"=]/g, "\\$&")} \\{([^}]*)\\}`),
    )[1];
  const colourOf = (sel) => rule(sel).match(/(?:^|\s)color: ([^;]+);/)[1];
  const decision = colourOf(".cause-chip");
  const limit = colourOf('.cause-chip[data-group="limit"]');
  assert.equal(decision, "var(--alarm)");
  assert.equal(limit, "var(--queued)");
  for (const tokens of Object.values(THEMES))
    assert.notDeepEqual(colour(decision, tokens), colour(limit, tokens));
});
