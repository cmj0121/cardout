// DOM helpers every view shares: the h() builder, icons and icon buttons, the
// one tooltip, avatars, dialog focus and the loaders.

// The href to use for an untrusted link, or null when it must not be
// clickable. Only http(s) links with a host qualify, and mailto ones as well
// when `mailto` is set. Like Go's url.Parse (the server's check), a host needs
// "//" after the scheme: "http:foo" has none. With `trim`, the URL is parsed
// without the whitespace trim() removes; else only URL's own trim applies.
export function safeHref(url, { mailto = false, trim = false } = {}) {
  if (typeof url !== "string") return null;
  const raw = url.trim();
  const allowed = mailto ? /^(https?:\/\/[^/]|mailto:)/i : /^https?:\/\/[^/]/i;
  if (!allowed.test(raw)) return null;
  try {
    const u = new URL(trim ? raw : url);
    return u.protocol === "mailto:" || u.host ? u.href : null;
  } catch {
    return null;
  }
}

// The attributes that load or navigate to a URL.
const URL_ATTRS = new Set(["href", "src", "action", "formaction"]);

// A same-site URL: a fragment, a root-relative path (not "//" or "/\\",
// which name another host) or a relative path whose first segment has no ":"
// (so no scheme). Exact characters only: no leading space or control.
const LOCAL_URL = /^(?:#|\/(?![/\\])|[\w.-]+(?:[/?#]|$))/;

// Whether `value` may go in a URL attribute: a same-site URL, or an http(s)
// or mailto one safeHref accepts.
const safeURL = (value) =>
  LOCAL_URL.test(value) || safeHref(value, { mailto: true }) !== null;

// Tiny DOM builder: text goes through text nodes only, never innerHTML. An
// on* attribute takes only a function, as a listener, and href, src and
// action only a safeURL; any other value of theirs is dropped.
export function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [name, value] of Object.entries(attrs ?? {})) {
    if (value == null || value === false) continue;
    const lower = name.toLowerCase();
    if (name === "class") el.className = value;
    else if (name === "dataset") Object.assign(el.dataset, value);
    else if (lower.startsWith("on")) {
      if (typeof value === "function")
        el.addEventListener(name.slice(2).toLowerCase(), value);
    } else if (URL_ATTRS.has(lower) && !safeURL(String(value))) continue;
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
  // A head and shoulders: the one using this browser, when no one signs in.
  person: [
    ["circle", { cx: 8, cy: 5.5, r: 2.75 }],
    [
      "path",
      { d: "M2.75 14a5.25 5.25 0 0 1 10.5 0z", "stroke-linejoin": "round" },
    ],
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
  // A box with a plus: adding one more of something.
  add: [
    ["rect", { x: 2.75, y: 1.75, width: 10.5, height: 12.5, rx: 1.4 }],
    ["path", { d: "M8 5.25v5.5M5.25 8h5.5" }],
  ],
  // New card only: a card with a plus dealt onto the deck behind it.
  deal: [
    ["path", { d: "M4.25 2.25h8.5a1.25 1.25 0 0 1 1.25 1.25v8.25" }],
    ["rect", { x: 1.75, y: 4.75, width: 9.75, height: 9.5, rx: 1.25 }],
    ["path", { d: "M6.625 7.25v4.5M4.375 9.5h4.5" }],
  ],
  // Every repo at a glance: a table of rows, a name leading each.
  overview: [
    ["rect", { x: 1.25, y: 2.25, width: 13.5, height: 11.5, rx: 1.5 }],
    ["path", { d: "M1.25 6.1h13.5M1.25 9.9h13.5" }],
    ["path", { d: "M3.75 4.2h4M3.75 8h4M3.75 11.8h4" }],
  ],
  // A kanban board: a frame split into three columns, cards stacked in each.
  board: [
    ["rect", { x: 1.25, y: 2.25, width: 13.5, height: 11.5, rx: 1.5 }],
    ["path", { d: "M5.75 2.25v11.5M10.25 2.25v11.5" }],
    ...[
      [2.5, 4],
      [2.5, 6.75],
      [7, 4],
      [11.5, 4],
      [11.5, 6.75],
    ].map(([x, y]) => [
      "rect",
      {
        x,
        y,
        width: 2,
        height: 1.75,
        rx: 0.5,
        fill: "currentColor",
        stroke: "none",
      },
    ]),
  ],
  // The dependency flow: a card on the left, joined to the two that wait on it.
  deps: [
    ["rect", { x: 1.25, y: 5.75, width: 4.5, height: 4.5, rx: 1 }],
    ["rect", { x: 10.25, y: 1.75, width: 4.5, height: 4.5, rx: 1 }],
    ["rect", { x: 10.25, y: 9.75, width: 4.5, height: 4.5, rx: 1 }],
    ["path", { d: "M5.75 8H8M10.25 4H9a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h1.25" }],
  ],
  // A no-entry sign: stuck until someone clears the way.
  blocked: [
    ["circle", { cx: 8, cy: 8, r: 6.25 }],
    ["path", { d: "M4.75 8h6.5" }],
  ],
  // A finish flag on its pole: the card's run is over.
  closed: [
    ["path", { d: "M3.25 14.25V1.75" }],
    [
      "path",
      {
        d: "M3.25 2.5h9.5l-2.25 3.25 2.25 3.25h-9.5",
        "stroke-linejoin": "round",
      },
    ],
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
  // Two opposed arrows: one card type swapped for another.
  convert: [
    ["path", { d: "M2.75 5.25h10M10.25 2.75l2.5 2.5-2.5 2.5" }],
    ["path", { d: "M13.25 10.75h-10M5.75 8.25l-2.5 2.5 2.5 2.5" }],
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
  help: [
    ["circle", { cx: 8, cy: 8, r: 6.25 }],
    ["path", { d: "M6.2 6.3a1.85 1.85 0 1 1 2.6 1.7c-.5.25-.8.6-.8 1.15v.45" }],
    [
      "circle",
      { cx: 8, cy: 11.4, r: 0.7, fill: "currentColor", stroke: "none" },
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
  // A circling arrow: do it again.
  retry: [
    ["path", { d: "M13.25 8A5.25 5.25 0 1 1 11.7 4.3" }],
    ["path", { d: "M12 1.75v2.75H9.25", "stroke-linejoin": "round" }],
  ],
  // A sheet laid over another.
  copy: [
    ["rect", { x: 5.25, y: 5.25, width: 8.5, height: 8.5, rx: 1.25 }],
    [
      "path",
      {
        d: "M10.75 5.25V3.5a1.25 1.25 0 0 0-1.25-1.25H3.5A1.25 1.25 0 0 0 2.25 3.5v6a1.25 1.25 0 0 0 1.25 1.25h1.75",
      },
    ],
  ],
  // An arrow landing on a line: save to this device, or bring in.
  download: [
    ["path", { d: "M8 2.25v7.5M4.75 6.5L8 9.75l3.25-3.25" }],
    ["path", { d: "M2.75 13.25h10.5" }],
  ],
  up: [["path", { d: "M8 13V3.5M4 7.5l4-4 4 4" }]],
  down: [["path", { d: "M8 3v9.5M4 8.5l4 4 4-4" }]],
  // A funnel struck through: the filter taken off.
  unfilter: [
    [
      "path",
      { d: "M2 2.75h12L9.5 8.25v4.5l-3 1.5v-6z", "stroke-linejoin": "round" },
    ],
    ["path", { d: "M1.75 1.75l12.5 12.5" }],
  ],
  // A bin with its lid and two ribs.
  trash: [
    ["path", { d: "M2.5 4.25h11" }],
    ["path", { d: "M6 4.25v-1.5h4v1.5" }],
    ["path", { d: "M3.75 4.25l.75 9a1 1 0 0 0 1 .9h5a1 1 0 0 0 1-.9l.75-9" }],
    ["path", { d: "M6.75 7v4.5M9.25 7v4.5" }],
  ],
  // An arrow entering through a door.
  signin: [
    ["path", { d: "M9.5 2.75h2.75a1 1 0 0 1 1 1v8.5a1 1 0 0 1-1 1H9.5" }],
    ["path", { d: "M2.25 8h7M6.5 5.25L9.25 8 6.5 10.75" }],
  ],
  // An arrow leaving through a door.
  signout: [
    ["path", { d: "M6.5 2.75H3.75a1 1 0 0 0-1 1v8.5a1 1 0 0 0 1 1H6.5" }],
    ["path", { d: "M6.75 8h7M11 5.25L13.75 8 11 10.75" }],
  ],
  // Card types, told apart by shape alone. Epic: a stack of layers.
  epic: [
    [
      "path",
      { d: "M8 1.75l6.25 3.25L8 8.25 1.75 5z", "stroke-linejoin": "round" },
    ],
    ["path", { d: "M1.75 8.25L8 11.5l6.25-3.25", "stroke-linejoin": "round" }],
    ["path", { d: "M1.75 11.25L8 14.5l6.25-3.25", "stroke-linejoin": "round" }],
  ],
  // Story: an open book.
  story: [
    [
      "path",
      {
        d: "M8 4.25C6.5 3 4.5 2.6 1.75 2.75v9.5c2.75-.15 4.75.25 6.25 1.5 1.5-1.25 3.5-1.65 6.25-1.5v-9.5C11.5 2.6 9.5 3 8 4.25z",
        "stroke-linejoin": "round",
      },
    ],
    ["path", { d: "M8 4.25v9.5" }],
  ],
  // Task: a ticked box.
  task: [
    ["rect", { x: 2.25, y: 2.25, width: 11.5, height: 11.5, rx: 2 }],
    ["path", { d: "M5.25 8.25l1.9 1.9 3.6-4", "stroke-linejoin": "round" }],
  ],
  // Grip: two columns of three dots, a handle to drag by.
  grip: [
    ["circle", { cx: 6, cy: 4, r: 1, fill: "currentColor", stroke: "none" }],
    ["circle", { cx: 10, cy: 4, r: 1, fill: "currentColor", stroke: "none" }],
    ["circle", { cx: 6, cy: 8, r: 1, fill: "currentColor", stroke: "none" }],
    ["circle", { cx: 10, cy: 8, r: 1, fill: "currentColor", stroke: "none" }],
    ["circle", { cx: 6, cy: 12, r: 1, fill: "currentColor", stroke: "none" }],
    ["circle", { cx: 10, cy: 12, r: 1, fill: "currentColor", stroke: "none" }],
  ],
  // Undo: an arrow turning back on itself.
  undo: [
    ["path", { d: "M5.5 3.25L2.75 6l2.75 2.75", "stroke-linejoin": "round" }],
    ["path", { d: "M2.75 6h6.75a3.75 3.75 0 0 1 0 7.5H6.5" }],
  ],
  // Filter: a funnel.
  filter: [
    [
      "path",
      { d: "M2 2.75h12L9.5 8.25v4.5l-3 1.5v-6z", "stroke-linejoin": "round" },
    ],
  ],
  // Search: a magnifying glass.
  search: [
    ["circle", { cx: 7, cy: 7, r: 4.25 }],
    ["path", { d: "M10.25 10.25l3.5 3.5" }],
  ],
  // Wait: an hourglass, its two bulbs between a top and a bottom bar.
  wait: [
    ["path", { d: "M4 2h8M4 14h8" }],
    [
      "path",
      {
        d: "M5 2v1.75a3 3 0 0 0 1.2 2.4L8 7.5l1.8-1.35A3 3 0 0 0 11 3.75V2",
        "stroke-linejoin": "round",
      },
    ],
    [
      "path",
      {
        d: "M5 14v-1.75a3 3 0 0 1 1.2-2.4L8 8.5l1.8 1.35a3 3 0 0 1 1.2 2.4V14",
        "stroke-linejoin": "round",
      },
    ],
  ],
  // Model: a chip with pins on its four sides.
  model: [
    ["rect", { x: 4.25, y: 4.25, width: 7.5, height: 7.5, rx: 1.25 }],
    [
      "path",
      {
        d: "M6.5 4.25V2M9.5 4.25V2M6.5 14v-2.25M9.5 14v-2.25M4.25 6.5H2M4.25 9.5H2M14 6.5h-2.25M14 9.5h-2.25",
      },
    ],
  ],
  // Bug: a beetle, its head, six legs and the split of its wings.
  bug: [
    ["rect", { x: 4.5, y: 5.5, width: 7, height: 8.75, rx: 3.5 }],
    ["path", { d: "M6 5.5a2 2 0 0 1 4 0" }],
    [
      "path",
      {
        d: "M4.5 8.5H2M4.5 11.5H2.5M11.5 8.5H14M11.5 11.5h2M5.25 5.75L3.5 4M10.75 5.75L12.5 4",
      },
    ],
    ["path", { d: "M8 7.5v6.75" }],
  ],
};

export const ICON_NAMES = Object.freeze(Object.keys(ICONS));

const DISC = ["circle", { cx: 8, cy: 8, r: 6.25 }];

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
  person: { fill: [0, 1] },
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
  // The front card filled, its plus cut out; the deck stays a line.
  deal: { fill: [1], cut: [2] },
  // The frame filled, its column rules and cards cut out.
  board: { fill: [0], cut: [1, 2, 3, 4, 5, 6] },
  overview: { fill: [0], cut: [1, 2] },
  deps: { fill: [0, 1, 2] },
  // The bar cut wider, as on a road sign.
  blocked: {
    fill: [0],
    cut: [["path", { d: "M4.75 8h6.5", "stroke-width": 2.5 }]],
    skip: [1],
  },
  closed: { fill: [1] },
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
  help: { fill: [0], cut: [1, 2] },
  warning: { fill: [0], cut: [1, 2] },
  // Bare strokes have no face to fill: like close, the solid form is a
  // filled disc with a smaller glyph cut out.
  retry: {
    fill: [DISC],
    cut: [
      ["path", { d: "M10.75 8A2.75 2.75 0 1 1 9.95 6.05" }],
      ["path", { d: "M10.25 4.5v1.75H8.5" }],
    ],
    skip: [0, 1],
  },
  copy: { fill: [0] },
  download: {
    fill: [["rect", { x: 2.5, y: 1.5, width: 11, height: 9.5, rx: 2 }]],
    cut: [["path", { d: "M8 3.5v5M6 6.75l2 2 2-2" }]],
    skip: [0],
  },
  up: {
    fill: [DISC],
    cut: [["path", { d: "M8 11V5.25M5.5 7.75L8 5.25l2.5 2.5" }]],
    skip: [0],
  },
  down: {
    fill: [DISC],
    cut: [["path", { d: "M8 5v5.75M5.5 8.25L8 10.75l2.5-2.5" }]],
    skip: [0],
  },
  convert: {
    fill: [DISC],
    cut: [
      ["path", { d: "M4.75 6.25h6M9.25 4.75l1.5 1.5-1.5 1.5" }],
      ["path", { d: "M11.25 9.75h-6M6.75 8.25l-1.5 1.5 1.5 1.5" }],
    ],
    skip: [0, 1],
  },
  // The strike keeps a gap from the filled funnel it crosses.
  unfilter: {
    fill: [0],
    cut: [["path", { d: "M1.75 1.75l12.5 12.5", "stroke-width": 3.5 }]],
  },
  trash: { fill: [2], cut: [3] },
  // The door filled, the arrow entering it through a gap.
  signin: {
    fill: [["rect", { x: 7.5, y: 2, width: 6.5, height: 12, rx: 1.25 }]],
    cut: [
      [
        "path",
        { d: "M2.25 8h7M6.5 5.25L9.25 8 6.5 10.75", "stroke-width": 3.5 },
      ],
    ],
    skip: [0],
  },
  // The door filled, the arrow leaving it through a gap.
  signout: {
    fill: [["rect", { x: 2, y: 2, width: 6.5, height: 12, rx: 1.25 }]],
    cut: [["path", { d: "M6.75 8h3", "stroke-width": 3.5 }]],
    skip: [0],
  },
  epic: { fill: [0] },
  story: { fill: [0], cut: [1] },
  task: { fill: [0], cut: [1] },
  grip: { fill: [0, 1, 2, 3, 4, 5] },
  undo: {
    fill: [DISC],
    cut: [
      ["path", { d: "M6.75 5.25L5 7l1.75 1.75" }],
      ["path", { d: "M5 7h3.5a1.75 1.75 0 0 1 0 3.5H7.5" }],
    ],
    skip: [0, 1],
  },
  filter: { fill: [0] },
  search: { fill: [0] },
  wait: { fill: [1, 2] },
  model: { fill: [0] },
  bug: { fill: [0, 1], cut: [3] },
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

// → an SVG element with `attrs` set and, when given, its text.
export const svgElement = (tag, attrs, text) => {
  const el = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v));
  if (text != null) el.textContent = text;
  return el;
};

let maskSeq = 0;

// → the 16x16 icon: outline by default, its solid form when active.
export function icon(name, { active = false } = {}) {
  const root = svgElement("svg", {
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
    root.append(...shapes.map(([tag, attrs]) => svgElement(tag, attrs)));
    return root;
  }
  const { fill = [], cut = [], line = [], skip = [] } = SOLID[name];
  const shape = (s) => (typeof s === "number" ? shapes[s] : s);
  const body = svgElement("g", { fill: "currentColor" });
  body.append(...fill.map(shape).map(([tag, attrs]) => svgElement(tag, attrs)));
  if (cut.length) {
    const id = `icon-cut-${++maskSeq}`;
    const mask = svgElement("mask", {
      id,
      maskUnits: "userSpaceOnUse",
      x: 0,
      y: 0,
      width: 16,
      height: 16,
    });
    mask.append(
      svgElement("rect", {
        width: 16,
        height: 16,
        fill: "white",
        stroke: "none",
      }),
      ...cut.map(shape).map(([tag, attrs]) =>
        svgElement(tag, {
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
      .map(([tag, attrs]) => svgElement(tag, attrs)),
  );
  return root;
}

// Redraws host's leading icon: its solid form when active, else the outline.
// The icon it already shows stays, so a press on it keeps its click.
export function setIcon(host, name, active) {
  const next = icon(name, { active });
  const was = host.children[0];
  if (was.getAttribute("class") !== next.getAttribute("class"))
    host.replaceChild(next, was);
}

// The one tooltip. Its host shows it on hover and keyboard focus, as long as
// the tip is the host's direct child (see .tip in css/toolbar.css).
export function tip(text, attrs = {}) {
  const { class: extra, ...rest } = attrs;
  return h(
    "span",
    { ...rest, class: extra ? `tip ${extra}` : "tip", role: "tooltip" },
    text,
  );
}

let tipCount = 0;

// A fresh id for a tip that describes its host.
const nextTipId = () => `tip-${++tipCount}`;

// Hangs the one tooltip on `host` where a native title would go: a title shows
// late, never on keyboard focus and in the browser's own style, while the tip
// shows at once on hover, on focus and on a long press, like every other. The
// tip is hidden from assistive tech: a host whose name already says the text
// (`named`) needs nothing more, any other is described by it. A `fixed` tip
// escapes a scrolling column (a board tile); `tipClass` styles the tip (a
// list of lines, say). No text, no tip. → host
export function withTip(
  host,
  text,
  { named = false, fixed = false, tipClass = "" } = {},
) {
  if (text == null || text === "") return host;
  const id = named ? null : nextTipId();
  host.className = host.className ? `${host.className} tip-host` : "tip-host";
  if (host.dataset) host.dataset.holdTip = "";
  if (id) {
    const was = host.getAttribute?.("aria-describedby");
    host.setAttribute("aria-describedby", was ? `${was} ${id}` : id);
  }
  host.append(
    tip(text, {
      id,
      class: [fixed && "tip-fixed", tipClass].filter(Boolean).join(" ") || null,
      "aria-hidden": "true",
    }),
  );
  return host;
}

// A labelled icon control. The tip repeats the accessible name (or says
// more, with `tip`) for sighted hover and focus; it is hidden from assistive
// tech so the name is read once. It is always the control's last child.
// A control that writes its name out (.icon-button-labelled) can still say
// more on hover with `hint`, a tip before it that also describes the control.
export function iconAction(
  tag,
  {
    name,
    label,
    tip: text = label,
    hint,
    className = "",
    type,
    active,
    ...rest
  },
) {
  const hintId = hint ? nextTipId() : null;
  const described = [rest["aria-describedby"], hintId].filter(Boolean);
  return h(
    tag,
    {
      ...rest,
      ...(tag === "button" ? { type: type ?? "button" } : {}),
      class: className ? `icon-button ${className}` : "icon-button",
      "aria-label": label,
      "aria-describedby": described.length ? described.join(" ") : null,
    },
    icon(name, { active }),
    hint && tip(hint, { id: hintId, class: "tip-hint", "aria-hidden": "true" }),
    tip(text, { "aria-hidden": "true" }),
  );
}

// false when the clipboard is missing (insecure origin) or refuses.
export async function copyText(
  text,
  clipboard = globalThis.navigator?.clipboard,
) {
  try {
    await clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

const TAB_STEP = { ArrowLeft: -1, ArrowRight: 1 };

// The WAI-ARIA tabs pattern: a tablist whose arrow keys, Home and End move
// the selection and focus together over the enabled tabs, and one panel per
// tab. Ids and classes come from `name`: <name>-tabs, <name>-tab-<id> and
// <name>-panel-<id>. tabs: [{ id, label, disabled, tab, panel, body }], where
// tab and panel are extra attributes. onSelect(id) runs on each change.
export function tabbed({ name, label, tabs, onSelect = () => {} }) {
  const ids = tabs.map((tab) => tab.id);
  const enabled = tabs.filter((tab) => !tab.disabled).map((tab) => tab.id);
  const buttons = tabs.map((tab) =>
    h(
      "button",
      {
        type: "button",
        role: "tab",
        id: `${name}-tab-${tab.id}`,
        class: `${name}-tab`,
        "aria-controls": `${name}-panel-${tab.id}`,
        "aria-selected": "false",
        "aria-disabled": tab.disabled ? "true" : null,
        tabindex: "-1",
        onClick: () => select(tab.id),
        ...tab.tab,
      },
      tab.label,
    ),
  );
  const panels = tabs.map((tab) =>
    h(
      "div",
      {
        role: "tabpanel",
        id: `${name}-panel-${tab.id}`,
        class: `${name}-panel`,
        "aria-labelledby": `${name}-tab-${tab.id}`,
        hidden: true,
        ...tab.panel,
      },
      tab.body,
    ),
  );
  const tablist = h(
    "div",
    {
      role: "tablist",
      class: `${name}-tabs`,
      "aria-label": label,
      onKeydown: (e) => {
        if (!buttons.includes(e.target)) return;
        const at = enabled.indexOf(current);
        const count = enabled.length;
        const next =
          e.key in TAB_STEP
            ? enabled[(at + TAB_STEP[e.key] + count) % count]
            : { Home: enabled[0], End: enabled.at(-1) }[e.key];
        if (!next) return;
        e.preventDefault();
        select(next);
        buttons[ids.indexOf(next)].focus();
      },
    },
    buttons,
  );
  let current = null;
  function select(id) {
    if (!enabled.includes(id) || id === current) return;
    current = id;
    buttons.forEach((button, i) => {
      const on = ids[i] === id;
      button.setAttribute("aria-selected", String(on));
      button.setAttribute("tabindex", on ? "0" : "-1");
      if (on) panels[i].removeAttribute("hidden");
      else panels[i].setAttribute("hidden", "");
    });
    // A narrow tab row scrolls: keep the open tab in view.
    buttons[ids.indexOf(id)].scrollIntoView?.({
      block: "nearest",
      inline: "nearest",
    });
    onSelect(id);
  }
  return { tablist, buttons, panels, select, selected: () => current };
}

// Renames an iconAction control: its accessible name and its tip.
export function relabel(control, label, text = label) {
  control.setAttribute("aria-label", label);
  control.children[control.children.length - 1].textContent = text;
}

// The gap a tip keeps from the viewport's edges.
const TIP_EDGE = 8;

// Keeps `el` (a .tip) inside the viewport: shifted sideways, and moved to the
// other side of its host when it would run off the top or bottom. It stays
// beside its host, so it never covers the control it names.
export function placeTip(el, view = globalThis.window) {
  if (el.classList.contains("tip-fixed")) return placeFixedTip(el, view);
  el.style.removeProperty("--tip-dx");
  el.classList.remove("tip-above", "tip-below");
  const box = el.getBoundingClientRect();
  const right = view.innerWidth - TIP_EDGE;
  const dx =
    box.left < TIP_EDGE
      ? TIP_EDGE - box.left
      : box.right > right
        ? right - box.right
        : 0;
  if (dx) el.style.setProperty("--tip-dx", `${Math.round(dx)}px`);
  if (box.bottom > view.innerHeight - TIP_EDGE) el.classList.add("tip-above");
  else if (box.top < TIP_EDGE) el.classList.add("tip-below");
}

// The gap between a fixed tip and its host.
const TIP_GAP = 6;

// A .tip-fixed tip escapes its scrolling column: it is placed in viewport
// coordinates (--tip-x, --tip-y) below its host, above it when the host is too
// near the bottom, and kept inside the viewport's edges.
function placeFixedTip(el, view) {
  const host = el.parentElement.getBoundingClientRect();
  const box = el.getBoundingClientRect();
  const x = Math.max(
    TIP_EDGE,
    Math.min(host.left, view.innerWidth - TIP_EDGE - box.width),
  );
  const below = host.bottom + TIP_GAP;
  const y =
    below + box.height > view.innerHeight - TIP_EDGE
      ? Math.max(TIP_EDGE, host.top - TIP_GAP - box.height)
      : below;
  el.style.setProperty("--tip-x", `${Math.round(x)}px`);
  el.style.setProperty("--tip-y", `${Math.round(y)}px`);
}

// → the tip a pointer over, or focus on, `node` shows: the direct .tip child
// of node or of its nearest ancestor that has one.
export function tipFor(node) {
  for (let n = node; n?.children; n = n.parentElement) {
    const found = Array.from(n.children).find((c) =>
      c.classList?.contains("tip"),
    );
    if (found) return found;
  }
  return null;
}

// Places each tip just before it shows, on hover and on focus, and the last
// fixed tip again when anything scrolls under it.
export function watchTips(doc = globalThis.document) {
  let fixed = null;
  const place = (e) => {
    const el = tipFor(e.target);
    if (!el) return;
    placeTip(el, doc.defaultView);
    if (el.classList.contains("tip-fixed")) fixed = el;
  };
  doc.addEventListener("pointerover", place);
  doc.addEventListener("focusin", place);
  doc.addEventListener(
    "scroll",
    () => {
      if (fixed?.isConnected) placeTip(fixed, doc.defaultView);
    },
    { capture: true, passive: true },
  );
}

// How long a touch rests on a [data-hold-tip] host before its tip opens.
export const HOLD_MS = 500;
// How far a touch may move and still count as resting, in pixels.
const HOLD_SLOP = 10;

// Touch has no hover: a long press on a [data-hold-tip] host opens its tip
// (.tip-open on the host) and swallows the click and context menu the press
// would cause. The next touch elsewhere, or Escape, closes it. → stop().
export function holdTips(
  doc = globalThis.document,
  { delay = HOLD_MS, setTimer = setTimeout, clearTimer = clearTimeout } = {},
) {
  let timer = null;
  let start = null;
  let open = null;
  let swallow = false;
  const cancel = () => {
    if (timer != null) clearTimer(timer);
    timer = null;
  };
  const close = () => {
    open?.classList.remove("tip-open");
    open = null;
  };
  const on = {
    pointerdown(e) {
      cancel();
      swallow = false;
      const host = e.target?.closest?.("[data-hold-tip]");
      if (open && open !== host) close();
      if (e.pointerType !== "touch" || !host) return;
      start = { x: e.clientX, y: e.clientY };
      timer = setTimer(() => {
        timer = null;
        close();
        open = host;
        swallow = true;
        host.classList.add("tip-open");
        const el = tipFor(host);
        if (el) placeTip(el, doc.defaultView);
      }, delay);
    },
    pointermove(e) {
      if (timer == null || !start) return;
      const far =
        Math.abs(e.clientX - start.x) > HOLD_SLOP ||
        Math.abs(e.clientY - start.y) > HOLD_SLOP;
      if (far) cancel();
    },
    pointerup: cancel,
    pointercancel: cancel,
    contextmenu(e) {
      if (swallow || timer != null) e.preventDefault();
    },
    click(e) {
      if (!swallow) return;
      swallow = false;
      e.preventDefault();
      e.stopPropagation();
    },
    keydown(e) {
      if (e.key === "Escape") close();
    },
  };
  for (const [type, fn] of Object.entries(on))
    doc.addEventListener(type, fn, true);
  return () => {
    cancel();
    close();
    for (const [type, fn] of Object.entries(on))
      doc.removeEventListener(type, fn, true);
  };
}

export function illustration(name) {
  const root = svgElement("svg", {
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
  root.append(...ART[name].map(([tag, attrs]) => svgElement(tag, attrs)));
  return root;
}

const TABBABLE =
  "a[href], button, input, select, textarea, summary, [tabindex]";

// The controls under `root` that Tab reaches, in order: shown, enabled and
// not taken out of the order by tabindex="-1" (a roving tab set's others).
export function tabbables(root) {
  return [...root.querySelectorAll(TABBABLE)].filter(
    (el) =>
      !el.disabled &&
      el.type !== "hidden" &&
      el.getAttribute("tabindex") !== "-1" &&
      el.getClientRects().length > 0,
  );
}

// Where Tab (Shift+Tab when `back`) from `active` goes so focus stays among
// `items`: past the last to the first, before the first to the last, and in
// from anywhere else (the dialog, its title). → null when Tab may go on.
export function tabWrap(items, active, back = false) {
  if (items.length === 0) return null;
  const edge = back ? items[0] : items.at(-1);
  if (items.includes(active) && active !== edge) return null;
  return back ? items.at(-1) : items[0];
}

// The dialogs that already keep Tab inside; the shared #dialog opens often.
const trapped = new WeakSet();

// Keeps Tab inside the modal `dialog` and, once it closes, puts focus back on
// `opener` while it is still on the page, else on `fallback()`. Call it
// before showModal(), while the opener has focus; opener null with no
// fallback leaves the return to the caller.
export function modalFocus(
  dialog,
  { opener = dialog.ownerDocument?.activeElement, fallback } = {},
) {
  if (!trapped.has(dialog)) {
    trapped.add(dialog);
    dialog.addEventListener("keydown", (e) => {
      if (e.key !== "Tab" || e.altKey || e.ctrlKey || e.metaKey) return;
      const active = dialog.ownerDocument?.activeElement;
      const to = tabWrap(tabbables(dialog), active, e.shiftKey);
      if (!to) return;
      e.preventDefault();
      to.focus();
    });
  }
  dialog.addEventListener(
    "close",
    () => (opener?.isConnected ? opener : fallback?.())?.focus(),
    { once: true },
  );
}

// The loading mark: three cards dealt into a fan, in turn, while label is
// read out as a status. Motion only; CSS stills it under reduced motion.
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

// The line a form writes its error on: empty until there is one, and read
// out when it is filled. id lets a field point at it with aria-describedby.
export const errorLine = (id) =>
  h("p", { class: "form-error", id, role: "alert" });

// A form field whose label names its control by id: the label, then the control.
export const fieldFor = (id, text, control) =>
  h(
    "label",
    { class: "field", for: id },
    h("span", { class: "field-label" }, text),
    control,
  );

// A button whose request is in flight: disabled, and aria-busy, which CSS
// marks with a spinner, held still under reduced motion. Its label stays, so
// the busy button keeps its width and name.
export function setBusy(button, on) {
  button.disabled = on;
  if (on) button.setAttribute("aria-busy", "true");
  else button.removeAttribute("aria-busy");
}
