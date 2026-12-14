// style.css keeps its design values in tokens: colours live only in :root and
// the dark theme's :root, spacing, radii, shadows and type sizes outside
// them use var(--…) or a value from the exception lists below, and every
// .icon takes its size from the --icon-size tokens.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

const CSS = readFileSync(
  new URL("../../static/style.css", import.meta.url),
  "utf8",
);

// Lengths any token-only property may still write out: no size at all, and
// hairlines for borders, rings and insets.
const HAIRLINES = ["0", "1px", "-1px", "2px", "-2px"];

const EM = /^\d*\.?\d+em$/;

// The properties that take only tokens, each with the extra literal lengths
// it allows. A unitless number (a calc() factor) is never a length.
const TOKEN_ONLY = [
  // em spacing follows the text it pads, as inline code does.
  [
    /^(padding|margin)(-(top|right|bottom|left|block|inline)(-(start|end))?)?$/,
    [EM],
  ],
  [/^(gap|row-gap|column-gap)$/, []],
  [/^border(-(top|bottom|start|end)-(left|right|start|end))?-radius$/, ["50%"]],
  [/^box-shadow$/, []],
  // em sizes follow the parent's size, so they scale with the token it uses.
  [/^font-size$/, [EM]],
];

const COLOUR = /#[0-9a-f]{3,8}\b|\b(rgba?|hsla?)\(/i;
const LENGTH = /-?(\d*\.\d+|\d+)(px|rem|em|%|vw|vh|ch|ex)(?![\w%])/g;

// Each declaration with the at-rule and selector chain it sits in.
function declarations(src) {
  const text = src.replace(/\/\*[\s\S]*?\*\//g, "");
  const out = [];
  const stack = [];
  let buf = "";
  for (const ch of text) {
    if (ch === "{") {
      stack.push(buf.trim());
      buf = "";
    } else if (ch === "}") {
      if (buf.trim()) out.push({ scope: [...stack], decl: buf.trim() });
      stack.pop();
      buf = "";
    } else if (ch === ";") {
      out.push({ scope: [...stack], decl: buf.trim() });
      buf = "";
    } else buf += ch;
  }
  return out
    .filter(({ decl }) => decl.includes(":"))
    .map(({ scope, decl }) => {
      const at = decl.indexOf(":");
      return {
        scope,
        prop: decl.slice(0, at).trim(),
        value: decl
          .slice(at + 1)
          .trim()
          .replace(/\s+/g, " "),
      };
    });
}

// The token blocks: :root itself, and :root inside the dark colour scheme.
const inTokens = (scope) =>
  scope.at(-1) === ":root" &&
  scope
    .slice(0, -1)
    .every((s) => /^@media\s*\(prefers-color-scheme:\s*dark\)$/.test(s));

// The value with every var(…) taken out, nested parentheses included.
function withoutVars(value) {
  let out = "";
  for (let i = 0; i < value.length;) {
    if (value.startsWith("var(", i)) {
      let depth = 0;
      for (; i < value.length; i++) {
        if (value[i] === "(") depth++;
        else if (value[i] === ")" && --depth === 0) break;
      }
      i++;
    } else out += value[i++];
  }
  return out;
}

const allowed = (length, extra) =>
  HAIRLINES.includes(length) ||
  extra.some((e) => (e instanceof RegExp ? e.test(length) : e === length));

// "selector { prop: value }" for each colour written outside the token blocks.
const colours = (decls) =>
  decls
    .filter((d) => !inTokens(d.scope) && COLOUR.test(d.value))
    .map((d) => `${d.scope.at(-1)} { ${d.prop}: ${d.value} }`);

// The same for each token-only property holding a length not on its list.
const lengths = (decls) =>
  decls
    .filter((d) => {
      if (inTokens(d.scope)) return false;
      const rule = TOKEN_ONLY.find(([prop]) => prop.test(d.prop));
      return (
        rule &&
        [...withoutVars(d.value).matchAll(LENGTH)].some(
          ([length]) => !allowed(length, rule[1]),
        )
      );
    })
    .map((d) => `${d.scope.at(-1)} { ${d.prop}: ${d.value} }`);

// A selector that styles the .icon class itself, not .icon-button and kin.
const ICON = /\.icon(?![\w-])/;
const ICON_SIZE = /^(min-|max-)?(width|height|inline-size|block-size)$/;

// The same for each .icon size written as a length instead of a token.
const iconSizes = (decls) =>
  decls
    .filter(
      (d) =>
        !inTokens(d.scope) &&
        ICON.test(d.scope.at(-1) ?? "") &&
        ICON_SIZE.test(d.prop) &&
        [...withoutVars(d.value).matchAll(LENGTH)].length > 0,
    )
    .map((d) => `${d.scope.at(-1)} { ${d.prop}: ${d.value} }`);

const DECLS = declarations(CSS);

test("the stylesheet is read as declarations", () => {
  assert.ok(DECLS.length > 1000, `found ${DECLS.length} declarations`);
  assert.ok(DECLS.filter((d) => inTokens(d.scope)).length > 40);
});

test("colours are written only in :root and the dark theme", () => {
  assert.deepEqual(colours(DECLS), []);
});

test("spacing, radii, shadows and type sizes use tokens or a listed exception", () => {
  assert.deepEqual(lengths(DECLS), []);
});

test("icon sizes come from the --icon-size tokens", () => {
  const token = (name) =>
    DECLS.find((d) => inTokens(d.scope) && d.prop === name)?.value;
  assert.equal(token("--icon-size"), "1.25rem");
  assert.ok(token("--icon-size-sm"));
  assert.ok(token("--icon-size-xs"));
  assert.deepEqual(iconSizes(DECLS), []);
});

test("the checks catch what they are for", () => {
  const count = (css) => {
    const d = declarations(css);
    return {
      colours: colours(d).length,
      lengths: lengths(d).length,
      icons: iconSizes(d).length,
    };
  };
  assert.deepEqual(
    count(
      ":root { --a: #fff; --b: 3px; } @media (prefers-color-scheme: dark) { :root { --a: rgb(0 0 0); } }",
    ),
    { colours: 0, lengths: 0, icons: 0 },
  );
  assert.deepEqual(
    count(".a { color: #fff; background: hsl(1 2% 3%); padding: 0.5rem; }"),
    { colours: 2, lengths: 1, icons: 0 },
  );
  assert.deepEqual(
    count(
      ".a { padding: var(--space-2) 0; margin: calc(-1 * var(--space-1)); border-radius: 50%; border-top: 1px solid; font-size: 0.9em; box-shadow: inset 0 -2px 0 var(--edge); }",
    ),
    { colours: 0, lengths: 0, icons: 0 },
  );
  assert.deepEqual(
    count(
      "@media (max-width: 30rem) { :root { --c: #000; } .a { box-shadow: 0 4px 8px var(--edge); border-radius: 3px; gap: 5%; } }",
    ),
    { colours: 1, lengths: 3, icons: 0 },
  );
  assert.deepEqual(
    count(
      ".a .icon { width: 1.125rem; height: var(--icon-size); } .b .icon, .c { min-height: 18px; } .icon-button { width: 2.25rem; } .d .icon { block-size: calc(var(--icon-size) + 2px); }",
    ),
    { colours: 0, lengths: 0, icons: 3 },
  );
});
