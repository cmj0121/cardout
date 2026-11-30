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

// Initials on the user's hue. With a photo only the photo shows (no hue
// behind it); the initials and hue come back when the photo cannot load.
export function avatar(user, photoUrl = "") {
  const el = h(
    "span",
    { class: photoUrl ? "avatar has-photo" : "avatar", "aria-hidden": "true" },
    user.initials,
  );
  el.style.setProperty("--hue", String(user.hue));
  if (photoUrl) {
    const photo = h("img", {
      class: "avatar-photo",
      src: photoUrl,
      alt: "",
      width: 32,
      height: 32,
      referrerpolicy: "no-referrer",
      onError: () => {
        photo.remove();
        el.className = "avatar";
      },
    });
    el.append(photo);
  }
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
  // The logo in miniature: a card drawn off the deck, tilted, its live dot pulsing.
  picked: [
    [
      "path",
      {
        class: "pick-deck",
        d: "M2.5 6H5.4L3.9 10.65L9 12.3V13.5A1.5 1.5 0 0 1 7.5 15H2.5A1.5 1.5 0 0 1 1 13.5V7.5A1.5 1.5 0 0 1 2.5 6Z",
        fill: "currentColor",
        stroke: "none",
      },
    ],
    [
      "rect",
      {
        x: 7,
        y: 2,
        width: 7,
        height: 9,
        rx: 1.25,
        transform: "rotate(18 10.5 6.5)",
      },
    ],
    ...["pick-pulse", "pick-dot"].map((cls) => [
      "circle",
      {
        class: cls,
        cx: 10.5,
        cy: 6.5,
        r: 1.6,
        fill: "currentColor",
        stroke: "none",
      },
    ]),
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
  bell: [
    ["path", { d: "M4 11.5V7.5a4 4 0 0 1 8 0v4l1 1H3z" }],
    ["path", { d: "M6.75 14a1.4 1.4 0 0 0 2.5 0" }],
  ],
  more: [3, 8, 13].map((cx) => [
    "circle",
    { cx, cy: 8, r: 1.35, fill: "currentColor", stroke: "none" },
  ]),
  chevron: [["path", { d: "M6 4l4 4-4 4" }]],
  tray: [
    ["path", { d: "M2.5 9.5l2-6h7l2 6v3h-11z" }],
    ["path", { d: "M2.5 9.5h3l1 1.5h3l1-1.5h3" }],
  ],
  plan: [
    ["rect", { x: 3.5, y: 3, width: 9, height: 11, rx: 1.5 }],
    ["path", { d: "M6 2.5h4M6 7h4M6 10h2.5" }],
  ],
  check: [
    ["circle", { cx: 8, cy: 8, r: 5.75 }],
    ["path", { d: "M5.5 8.2l1.8 1.8 3.3-3.6" }],
  ],
  // An archive box: the lid, the box and its handle.
  archive: [
    ["rect", { x: 2, y: 3, width: 12, height: 3, rx: 0.75 }],
    ["path", { d: "M3 6v6.5a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1V6" }],
    ["path", { d: "M6.5 9h3" }],
  ],
  merge: [
    ["circle", { cx: 5, cy: 3.5, r: 1.5 }],
    ["circle", { cx: 5, cy: 12.5, r: 1.5 }],
    ["circle", { cx: 11, cy: 8, r: 1.5 }],
    ["path", { d: "M5 5v6M5 5c0 3 2.5 3 4.5 3" }],
  ],
  // A card with a plus: dealing one more card onto the board.
  add: [
    ["rect", { x: 2.75, y: 1.75, width: 10.5, height: 12.5, rx: 1.4 }],
    ["path", { d: "M8 5.25v5.5M5.25 8h5.5" }],
  ],
  // A header and three columns of different heights: the board, not three dots.
  columns: [
    ["path", { d: "M1.75 2.75h12.5" }],
    ["path", { d: "M4 5.25v7.5M8 5.25v5M12 5.25v6.25" }],
  ],
  // A speech balloon with its tail at the lower left.
  comment: [
    [
      "path",
      {
        d: "M3.5 2.75h9a1.75 1.75 0 0 1 1.75 1.75v5a1.75 1.75 0 0 1-1.75 1.75H7.25L4.25 13.5v-2.25H3.5A1.75 1.75 0 0 1 1.75 9.5v-5A1.75 1.75 0 0 1 3.5 2.75z",
        "stroke-linejoin": "round",
      },
    ],
  ],
  // A pencil writing on a line.
  edit: [
    [
      "path",
      {
        d: "M10.25 2.75l3 3-7.5 7.5H2.75v-3z",
        "stroke-linejoin": "round",
      },
    ],
    ["path", { d: "M8.75 4.25l3 3" }],
  ],
  // An arrow dropping into the tray: into the queue.
  queue: [
    ["path", { d: "M2.25 9.25v3.5a1 1 0 0 0 1 1h9.5a1 1 0 0 0 1-1v-3.5" }],
    ["path", { d: "M8 1.75v7.5M5 6.5l3 3 3-3" }],
  ],
  // An arrow lifting out of the tray: back to initial.
  unqueue: [
    ["path", { d: "M2.25 9.25v3.5a1 1 0 0 0 1 1h9.5a1 1 0 0 0 1-1v-3.5" }],
    ["path", { d: "M8 10.25V2.75M5 5.5l3-3 3 3" }],
  ],
  // A shut padlock.
  lock: [
    ["rect", { x: 2.75, y: 7.25, width: 10.5, height: 7, rx: 1.25 }],
    ["path", { d: "M5.25 7.25V5a2.75 2.75 0 0 1 5.5 0v2.25" }],
    ["path", { d: "M8 10v1.5" }],
  ],
  // An open padlock.
  unblock: [
    ["rect", { x: 2.75, y: 7.25, width: 10.5, height: 7, rx: 1.25 }],
    ["path", { d: "M5.25 7.25V5a2.75 2.75 0 0 1 5.35-.9" }],
    ["path", { d: "M8 10v1.5" }],
  ],
  alert: [
    ["circle", { cx: 8, cy: 8, r: 6.25 }],
    ["path", { d: "M8 4.6v4.2" }],
    [
      "circle",
      { cx: 8, cy: 11.35, r: 0.7, fill: "currentColor", stroke: "none" },
    ],
  ],
  info: [
    ["circle", { cx: 8, cy: 8, r: 6.25 }],
    ["path", { d: "M8 7.2v4.2" }],
    [
      "circle",
      { cx: 8, cy: 4.65, r: 0.7, fill: "currentColor", stroke: "none" },
    ],
  ],
  warning: [
    ["path", { d: "M8 2.25l6.25 11H1.75z", "stroke-linejoin": "round" }],
    ["path", { d: "M8 6.4v3.2" }],
    [
      "circle",
      { cx: 8, cy: 11.4, r: 0.7, fill: "currentColor", stroke: "none" },
    ],
  ],
};

export const ICON_NAMES = Object.freeze(Object.keys(ICONS));

// Solid recipes over the outline shapes above: the same glyph, only filled.
// Each list holds an ICONS index or an extra [tag, attrs] shape.
//   fill: drawn filled with currentColor.
//   cut:  knocked out of the fill through a mask, so the cut-out stays
//         transparent on any background and theme.
//   line: drawn as plain strokes on top.
//   skip: outline indices left out.
// Outline indices not named in fill, cut or skip are drawn as they are.
const SOLID = {
  working: { fill: [0] },
  picked: { fill: [1], cut: [2, 3] },
  gear: { fill: [0], cut: [1] },
  // A bare cross has no face to fill: paired with check's ring, the solid
  // close is a filled disc with the cross cut out.
  close: {
    fill: [["circle", { cx: 8, cy: 8, r: 5.75 }]],
    cut: [["path", { d: "M5.75 5.75l4.5 4.5M10.25 5.75l-4.5 4.5" }]],
    skip: [0, 1],
  },
  bell: { fill: [0] },
  // The dots are already solid: paired with close's disc, the solid more is
  // a filled pill with the three dots cut out.
  more: {
    fill: [["rect", { x: 1.5, y: 5, width: 13, height: 6, rx: 3 }]],
    cut: [0, 1, 2],
  },
  chevron: { fill: [0] },
  tray: {
    fill: [0],
    cut: [["path", { d: "M4.5 9.5h1l1 1.5h3l1-1.5h1" }]],
    skip: [1],
  },
  plan: {
    fill: [0],
    cut: [["path", { d: "M6 7h4M6 10h2.5" }]],
    line: [["path", { d: "M6 2.5h4" }]],
    skip: [1],
  },
  check: { fill: [0], cut: [1] },
  archive: { fill: [0, 1], cut: [2] },
  merge: { fill: [0, 1, 2] },
  add: { fill: [0], cut: [1] },
  // Bare lines have no face to fill: the solid columns are filled bars of
  // the same heights under the same header.
  columns: {
    fill: [
      ["rect", { x: 3.5, y: 5.25, width: 1, height: 7.5, rx: 0.5 }],
      ["rect", { x: 7.5, y: 5.25, width: 1, height: 5, rx: 0.5 }],
      ["rect", { x: 11.5, y: 5.25, width: 1, height: 6.25, rx: 0.5 }],
    ],
    skip: [1],
  },
  comment: { fill: [0] },
  edit: {
    fill: [0],
    cut: [["path", { d: "M9.3 4.8l1.9 1.9" }]],
    skip: [1],
  },
  // The arrow keeps a gap from the filled tray it drops into or lifts from.
  queue: {
    fill: [0],
    cut: [["path", { d: "M8 1.75v7.5M5 6.5l3 3 3-3", "stroke-width": 3.5 }]],
  },
  unqueue: {
    fill: [0],
    cut: [["path", { d: "M8 10.25V2.75M5 5.5l3-3 3 3", "stroke-width": 3.5 }]],
  },
  lock: { fill: [0], cut: [2] },
  unblock: { fill: [0], cut: [2] },
  alert: { fill: [0], cut: [1, 2] },
  info: { fill: [0], cut: [1, 2] },
  warning: { fill: [0], cut: [1, 2] },
};

// Larger spot illustrations (64x48); parts carry classes so CSS colours them.
const ART = {
  "no-match": [
    ["rect", { class: "art-back", x: 6, y: 12, width: 34, height: 24, rx: 3 }],
    ["rect", { class: "art-card", x: 13, y: 18, width: 34, height: 24, rx: 3 }],
    ["path", { class: "art-line", d: "M19 26h17M19 32h11" }],
    ["path", { class: "art-funnel", d: "M40 5h19l-7.5 9v9l-4 2.5v-11.5z" }],
  ],
};

const make = (tag, attrs) => {
  const el = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v));
  return el;
};

let maskSeq = 0;

// → the 16x16 icon: outline by default, its solid form when active.
export function icon(name, { active = false } = {}) {
  const root = make("svg", {
    class: active ? `icon icon-${name} icon-solid` : `icon icon-${name}`,
    viewBox: "0 0 16 16",
    width: 16,
    height: 16,
    fill: "none",
    stroke: "currentColor",
    "stroke-width": 1.5,
    "stroke-linecap": "round",
    ...(active && { "stroke-linejoin": "round" }),
    "aria-hidden": "true",
    focusable: "false",
  });
  const shapes = ICONS[name];
  if (!active) {
    root.append(...shapes.map(([tag, attrs]) => make(tag, attrs)));
    return root;
  }
  const { fill = [], cut = [], line = [], skip = [] } = SOLID[name];
  const shape = (s) => (typeof s === "number" ? shapes[s] : s);
  const body = make("g", { fill: "currentColor" });
  body.append(...fill.map(shape).map(([tag, attrs]) => make(tag, attrs)));
  if (cut.length) {
    const id = `icon-cut-${++maskSeq}`;
    const mask = make("mask", {
      id,
      maskUnits: "userSpaceOnUse",
      x: 0,
      y: 0,
      width: 16,
      height: 16,
    });
    mask.append(
      make("rect", { width: 16, height: 16, fill: "white", stroke: "none" }),
      ...cut.map(shape).map(([tag, attrs]) =>
        make(tag, {
          ...attrs,
          fill: attrs.fill && attrs.fill !== "none" ? "black" : "none",
          stroke: attrs.stroke === "none" ? "none" : "black",
        }),
      ),
    );
    body.setAttribute("mask", `url(#${id})`);
    root.append(mask);
  }
  const named = new Set([...fill, ...cut, ...skip]);
  root.append(
    body,
    ...shapes
      .filter((_, i) => !named.has(i))
      .concat(line)
      .map(([tag, attrs]) => make(tag, attrs)),
  );
  return root;
}

// Redraws host's leading icon: its solid form when active, else the outline.
export function setIcon(host, name, active) {
  host.replaceChild(icon(name, { active }), host.children[0]);
}

export function illustration(name) {
  const root = make("svg", {
    class: `art art-${name}`,
    viewBox: "0 0 64 48",
    width: 64,
    height: 48,
    "stroke-width": 1.5,
    "stroke-linecap": "round",
    "stroke-linejoin": "round",
    "aria-hidden": "true",
    focusable: "false",
  });
  root.append(...ART[name].map(([tag, attrs]) => make(tag, attrs)));
  return root;
}

// The loading mark: three cards dealt into a fan, in turn, while label is
// read out as a status. Motion only; CSS calms it under reduced motion.
export function loader(label) {
  return h(
    "div",
    { class: "loader", role: "status" },
    h(
      "span",
      { class: "loader-deck", "aria-hidden": "true" },
      h("span", { class: "loader-card" }),
      h("span", { class: "loader-card" }),
      h("span", { class: "loader-card" }),
    ),
    h("span", { class: "loader-label" }, label),
  );
}

// Paints loader(label) into root if root is still empty after delay ms, so a
// fast load never flashes it. → stop(), which cancels a pending paint.
export function loadingIn(root, label, delay = 200) {
  const timer = setTimeout(() => {
    if (!root.firstChild) root.append(loader(label));
  }, delay);
  return () => clearTimeout(timer);
}

// A button whose request is in flight: disabled, and aria-busy, which CSS
// animates. Its label stays, so the busy button keeps its width and name.
export function setBusy(button, on) {
  button.disabled = on;
  if (on) button.setAttribute("aria-busy", "true");
  else button.removeAttribute("aria-busy");
}
