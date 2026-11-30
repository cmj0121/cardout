// Which agent holds a card, read from its name, and the small mark drawn for
// it beside the picked icon. Marks are monochrome (currentColor) inline SVG,
// built node by node like dom.js icons: no markup, no external requests.

const SVG_NS = "http://www.w3.org/2000/svg";

// Name prefixes, matched case-insensitively; the first match wins.
const KINDS = [
  ["claude", /^claude(-|$)/],
  ["grok", /^grok/],
  ["codex", /^codex/],
];

// → "claude" | "grok" | "codex" | "generic"
export function agentKind(name) {
  const n = String(name ?? "")
    .trim()
    .toLowerCase();
  return KINDS.find(([, re]) => re.test(n))?.[0] ?? "generic";
}

// The name's first letter or digit, upper-cased; "?" when it has none.
export function agentInitial(name) {
  const ch = Array.from(String(name ?? "")).find((c) =>
    /[\p{L}\p{N}]/u.test(c),
  );
  return ch ? ch.toLocaleUpperCase("en") : "?";
}

// Claude: a simplified spark, rays of alternating length around a centre.
const spark = Array.from({ length: 10 }, (_, i) => {
  const a = (i * Math.PI) / 5 - Math.PI / 2;
  const r = i % 2 === 0 ? 6.5 : 4.75;
  const p = (d) => [
    (8 + d * Math.cos(a)).toFixed(2),
    (8 + d * Math.sin(a)).toFixed(2),
  ];
  const [x1, y1] = p(1.25);
  const [x2, y2] = p(r);
  return ["line", { x1, y1, x2, y2, "stroke-width": 1.6 }];
});

// A letter glyph centred in the 16x16 box.
const letter = (text, y, size = 8) => [
  "text",
  {
    x: 8,
    y,
    "text-anchor": "middle",
    "dominant-baseline": "central",
    "font-family": "system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif",
    "font-size": size,
    "font-weight": 700,
    fill: "currentColor",
    stroke: "none",
  },
  text,
];

// Grok and Codex: a neutral monogram tile, not the vendors' official artwork.
const tile = (text) => [
  ["rect", { x: 1.75, y: 1.75, width: 12.5, height: 12.5, rx: 3 }],
  letter(text, 8.2),
];

// Any other agent: a round head with an antenna, carrying the initial.
const generic = (text) => [
  ["circle", { cx: 8, cy: 9.25, r: 5.5 }],
  ["path", { d: "M8 3.75V1.75" }],
  letter(text, 9.6, 6.75),
];

function shapes(kind, name) {
  if (kind === "claude") return spark;
  if (kind === "grok") return tile("G");
  if (kind === "codex") return tile("C");
  return generic(agentInitial(name));
}

const make = ([tag, attrs, text]) => {
  const el = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v));
  if (text != null) el.textContent = text;
  return el;
};

// → <svg class="agent-logo agent-<kind>">, decorative: the badge names the agent.
export function agentLogo(name) {
  const kind = agentKind(name);
  const root = make([
    "svg",
    {
      class: `agent-logo agent-${kind}`,
      viewBox: "0 0 16 16",
      width: 16,
      height: 16,
      fill: "none",
      stroke: "currentColor",
      "stroke-width": 1.5,
      "stroke-linecap": "round",
      "aria-hidden": "true",
      focusable: "false",
    },
  ]);
  root.append(...shapes(kind, name).map(make));
  return root;
}
