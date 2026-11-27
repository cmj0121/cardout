// Tiny DOM builder: text goes through text nodes only, never innerHTML.
export function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [name, value] of Object.entries(attrs ?? {})) {
    if (value == null || value === false) continue;
    if (name === "class") el.className = value;
    else if (name === "dataset") Object.assign(el.dataset, value);
    else if (name.startsWith("on") && typeof value === "function")
      el.addEventListener(name.slice(2).toLowerCase(), value);
    else el.setAttribute(name, value === true ? "" : String(value));
  }
  append(el, children);
  return el;
}

function append(el, children) {
  for (const child of children) {
    if (child == null || child === false) continue;
    if (Array.isArray(child)) append(el, child);
    else if (typeof child === "object") el.append(child);
    else el.append(document.createTextNode(String(child)));
  }
}

export function clear(el) {
  el.replaceChildren();
}

// Initials on the user's hue; CSP blocks remote avatar images.
export function avatar(user) {
  const el = h(
    "span",
    { class: "avatar", "aria-hidden": "true" },
    user.initials,
  );
  el.style.setProperty("--hue", String(user.hue));
  return el;
}

const SVG_NS = "http://www.w3.org/2000/svg";

// 16x16 stroke icons as [tag, attrs] shapes, built node by node (no markup).
const ICONS = {
  working: [
    ["circle", { cx: 8, cy: 8, r: 2.25 }],
    ...Array.from({ length: 8 }, (_, i) => {
      const a = (i * Math.PI) / 4;
      const x = (d) => (8 + d * Math.cos(a)).toFixed(2);
      const y = (d) => (8 + d * Math.sin(a)).toFixed(2);
      return ["line", { x1: x(4.5), y1: y(4.5), x2: x(6.5), y2: y(6.5) }];
    }),
  ],
  gear: [
    ["circle", { cx: 8, cy: 8, r: 4.25 }],
    ["circle", { cx: 8, cy: 8, r: 1.6 }],
    ...Array.from({ length: 8 }, (_, i) => {
      const a = (i * Math.PI) / 4 + Math.PI / 8;
      const x = (d) => (8 + d * Math.cos(a)).toFixed(2);
      const y = (d) => (8 + d * Math.sin(a)).toFixed(2);
      return [
        "line",
        { x1: x(4.25), y1: y(4.25), x2: x(6.4), y2: y(6.4), "stroke-width": 2 },
      ];
    }),
  ],
  close: [
    ["line", { x1: 4, y1: 4, x2: 12, y2: 12 }],
    ["line", { x1: 12, y1: 4, x2: 4, y2: 12 }],
  ],
  more: [3, 8, 13].map((cx) => [
    "circle",
    { cx, cy: 8, r: 1.35, fill: "currentColor", stroke: "none" },
  ]),
};

export function icon(name) {
  const make = (tag, attrs) => {
    const el = document.createElementNS(SVG_NS, tag);
    for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v));
    return el;
  };
  const root = make("svg", {
    class: `icon icon-${name}`,
    viewBox: "0 0 16 16",
    width: 16,
    height: 16,
    fill: "none",
    stroke: "currentColor",
    "stroke-width": 1.5,
    "stroke-linecap": "round",
    "aria-hidden": "true",
    focusable: "false",
  });
  root.append(...ICONS[name].map(([tag, attrs]) => make(tag, attrs)));
  return root;
}
