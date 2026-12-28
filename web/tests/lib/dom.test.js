// Tests for dom.js: the h() builder, icons, the tooltip and its placement, icon
// buttons, avatars and the loaders.
import { before, test } from "node:test";
import assert from "node:assert/strict";

import {
  avatar,
  clear,
  h,
  holdTips,
  icon,
  iconAction,
  ICON_NAMES,
  illustration,
  loader,
  loadingIn,
  placeTip,
  watchTips,
  relabel,
  setBusy,
  setIcon,
  svgElement,
  tabbed,
  tip,
  tipFor,
  withTip,
} from "../../static/js/lib/dom.js";

class FakeNode {
  constructor(tag) {
    Object.assign(this, {
      tag,
      attrs: {},
      children: [],
      listeners: {},
      dataset: {},
      className: "",
    });
    this.style = {
      props: {},
      setProperty: (k, v) => (this.style.props[k] = v),
    };
  }
  getAttribute(k) {
    return this.attrs[k] ?? null;
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
  removeAttribute(k) {
    delete this.attrs[k];
  }
  replaceChildren() {
    this.children = [];
  }
  replaceChild(next, old) {
    this.children[this.children.indexOf(old)] = next;
    return old;
  }
  get firstChild() {
    return this.children[0] ?? null;
  }
  remove() {
    this.removed = true;
  }
  focus() {
    this.focused = true;
  }
}

before(() => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
    createElementNS: (ns, tag) => Object.assign(new FakeNode(tag), { ns }),
  };
});

test("h sets class, dataset, listeners and attributes", () => {
  const onClick = () => {};
  const el = h("button", {
    class: "button",
    dataset: { key: "CO-1" },
    onClick,
    "aria-label": "Go",
    disabled: true,
    hidden: false,
    title: null,
  });
  assert.equal(el.className, "button");
  assert.deepEqual(el.dataset, { key: "CO-1" });
  assert.equal(el.listeners.click, onClick);
  assert.deepEqual(el.attrs, { "aria-label": "Go", disabled: "" });
});

test("h drops a string-valued on* attribute, keeping function listeners", () => {
  const el = h("a", { onclick: "alert(1)", onMouseOver: "x()", title: "t" });
  assert.deepEqual(el.attrs, { title: "t" });
  assert.deepEqual(el.listeners, {});
});

test("h keeps only safe href, src and action values", () => {
  const ok = [
    "#/card/CO-1",
    "/auth/github/login?next=%2F",
    "logo.svg",
    "./x/y",
    "../up",
    "https://avatars.githubusercontent.com/u/1",
    "http://localhost:8080/robots.txt",
    "mailto:a@b.test",
  ];
  for (const value of ok) {
    const el = h("a", { href: value, src: value, action: value });
    assert.deepEqual(
      el.attrs,
      { href: value, src: value, action: value },
      value,
    );
  }
  const bad = [
    "javascript:alert(1)",
    "JaVaScRiPt:alert(1)",
    " javascript:alert(1)",
    "\tjavascript:alert(1)",
    "java\tscript:alert(1)",
    "data:text/html,<b>x</b>",
    "vbscript:x",
    "//evil.test/x",
    "/\\evil.test/x",
    "\\\\evil.test",
    "http:evil",
    "",
  ];
  for (const value of bad) {
    const el = h("a", { href: value, src: value, action: value, id: "x" });
    assert.deepEqual(el.attrs, { id: "x" }, JSON.stringify(value));
  }
});

test("h turns strings into text nodes, flattens arrays and skips empty children", () => {
  const child = h("span");
  const el = h("p", null, "<b>hi</b>", 3, null, false, [child, ["x"]]);
  assert.deepEqual(el.children, [
    { text: "<b>hi</b>" },
    { text: "3" },
    child,
    { text: "x" },
  ]);
});

test("clear empties an element", () => {
  const el = h("div", {}, "a");
  clear(el);
  assert.deepEqual(el.children, []);
});

test("avatar shows initials on the user's hue", () => {
  const el = avatar({ login: "cmj", initials: "CM", hue: 222 });
  assert.deepEqual(el.children, [{ text: "CM" }]);
  assert.equal(el.style.props["--hue"], "222");
  assert.equal(el.className, "avatar");
});

test("avatar with a photo shows only the photo, without the hue behind it", () => {
  const el = avatar(
    { login: "cmj", initials: "CM", hue: 222 },
    "https://avatars.example/cmj.png",
  );
  assert.equal(el.className, "avatar has-photo");
  const photo = el.children[1];
  assert.equal(photo.tag, "img");
  assert.equal(photo.className, "avatar-photo");
  assert.equal(photo.attrs.src, "https://avatars.example/cmj.png");
  assert.equal(photo.attrs.alt, "");
});

test("avatar falls back to initials on the hue when the photo cannot load", () => {
  const el = avatar(
    { login: "cmj", initials: "CM", hue: 222 },
    "https://avatars.example/cmj.png",
  );
  const photo = el.children[1];
  photo.listeners.error();
  assert.equal(photo.removed, true);
  assert.equal(el.className, "avatar");
  assert.deepEqual(el.children[0], { text: "CM" });
});

test("icon builds an aria-hidden SVG node by node", () => {
  const el = icon("more");
  assert.equal(el.ns, "http://www.w3.org/2000/svg");
  assert.equal(el.tag, "svg");
  assert.equal(el.attrs["aria-hidden"], "true");
  assert.equal(el.attrs.viewBox, "0 0 16 16");
  assert.equal(el.children.length, 3);
  assert.ok(el.children.every((c) => c.tag === "circle" && c.ns === el.ns));
  assert.ok(icon("working").children.length > 1);
  assert.ok(icon("gear").children.length > 2);
});

test("picked icon is a tilted card drawn off a filled deck with a live dot", () => {
  const el = icon("picked");
  assert.equal(el.attrs.class, "icon icon-picked");
  const [deck, face, pulse, dot] = el.children;
  assert.equal(deck.tag, "path");
  assert.equal(deck.attrs.fill, "currentColor");
  assert.equal(face.tag, "rect");
  assert.equal(face.attrs.fill, undefined);
  assert.match(face.attrs.transform, /^rotate\((1[5-9]|20) /);
  assert.deepEqual(
    [pulse.attrs.class, dot.attrs.class],
    ["pick-pulse", "pick-dot"],
  );
  assert.ok(el.children.every((c) => c.ns === el.ns));
});

test("empty-column icons exist for every board column", () => {
  for (const name of ["tray", "plan", "working", "check", "merge", "chevron"])
    assert.ok(icon(name).children.length > 0, name);
});

const tree = (node) =>
  node && typeof node === "object" && "tag" in node
    ? { tag: node.tag, attrs: node.attrs, children: node.children.map(tree) }
    : node;

const walk = (node, out = []) => {
  out.push(node);
  for (const child of node.children ?? []) walk(child, out);
  return out;
};

test("ICON_NAMES lists every icon once", () => {
  assert.ok(ICON_NAMES.length > 20);
  assert.equal(new Set(ICON_NAMES).size, ICON_NAMES.length);
  assert.ok(Object.isFrozen(ICON_NAMES));
});

test("the view icons are their own, apart from the action icons", () => {
  for (const name of ["board", "deps", "blocked", "closed"])
    assert.ok(ICON_NAMES.includes(name), name);
  assert.ok(!ICON_NAMES.includes("columns"));
  const pairs = [
    ["closed", "archive"],
    ["blocked", "unblock"],
    ["blocked", "lock"],
    ["board", "blocked"],
    ["board", "closed"],
    ["blocked", "closed"],
    ["deps", "board"],
    ["deps", "merge"],
    ["deal", "add"],
  ];
  for (const [a, b] of pairs)
    assert.notDeepEqual(
      tree(icon(a)).children,
      tree(icon(b)).children,
      `${a} vs ${b}`,
    );
});

for (const name of ICON_NAMES) {
  test(`icon ${name}: outline by default, unchanged by active: false`, () => {
    const outline = icon(name);
    assert.equal(outline.attrs.class, `icon icon-${name}`);
    assert.equal(outline.attrs.fill, "none");
    assert.ok(outline.children.length > 0);
    assert.deepEqual(tree(icon(name, { active: false })), tree(outline));
    assert.deepEqual(tree(icon(name, {})), tree(outline));
    assert.ok(walk(outline).every((n) => n.tag !== "mask" && n.tag !== "g"));
  });

  test(`icon ${name}: solid when active, same 16px box`, () => {
    const outline = icon(name);
    const solid = icon(name, { active: true });
    assert.equal(solid.attrs.class, `icon icon-${name} icon-solid`);
    for (const k of ["viewBox", "width", "height", "stroke", "stroke-width"])
      assert.equal(solid.attrs[k], outline.attrs[k], k);
    assert.equal(solid.attrs["aria-hidden"], "true");
    assert.notDeepEqual(tree(solid), tree(outline));

    const body = solid.children.find((c) => c.tag === "g");
    assert.ok(body, "a filled body group");
    assert.equal(body.attrs.fill, "currentColor");
    assert.ok(body.children.length > 0);

    const nodes = walk(solid);
    assert.ok(nodes.every((n) => n.ns === solid.ns));
    const mask = solid.children.find((c) => c.tag === "mask");
    if (mask) {
      assert.equal(body.attrs.mask, `url(#${mask.attrs.id})`);
      assert.equal(mask.attrs.maskUnits, "userSpaceOnUse");
      const [ground, ...cuts] = mask.children;
      assert.equal(ground.attrs.fill, "white");
      assert.ok(cuts.length > 0);
      assert.ok(
        cuts.every(
          (c) => c.attrs.fill === "black" || c.attrs.stroke === "black",
        ),
      );
      assert.ok(cuts.every((c) => ["black", "none"].includes(c.attrs.stroke)));
    } else assert.equal(body.attrs.mask, undefined);
    // Cut-outs are transparent: no background colour is painted anywhere.
    const inMask = new Set(mask ? walk(mask) : []);
    const paints = nodes
      .filter((n) => !inMask.has(n))
      .flatMap((n) => [n.attrs.fill, n.attrs.stroke])
      .filter((p) => p != null);
    assert.ok(
      paints.every((p) => p === "none" || p === "currentColor"),
      name,
    );
  });
}

test("solid icons get their own mask ids", () => {
  const id = (el) => el.children.find((c) => c.tag === "mask").attrs.id;
  assert.notEqual(
    id(icon("check", { active: true })),
    id(icon("check", { active: true })),
  );
});

test("setIcon redraws only the leading icon, solid when active", () => {
  const tip = h("span", { class: "icon-tip" }, "Board");
  const host = h("a", {}, icon("board"), tip);
  setIcon(host, "board", true);
  const solid = host.children[0];
  assert.equal(solid.attrs.class, "icon icon-board icon-solid");
  assert.equal(host.children[1], tip);
  setIcon(host, "board", true);
  assert.equal(host.children[0], solid, "the same icon stays");
  setIcon(host, "board", false);
  assert.equal(host.children[0].attrs.class, "icon icon-board");
  assert.equal(host.children.length, 2);
});

test("solid picked keeps its pulsing dot as a cut-out", () => {
  const mask = icon("picked", { active: true }).children.find(
    (c) => c.tag === "mask",
  );
  const cuts = mask.children.slice(1);
  assert.deepEqual(
    cuts.map((c) => c.attrs.class),
    ["pick-pulse", "pick-dot"],
  );
  assert.ok(cuts.every((c) => c.attrs.fill === "black"));
});

test("illustration builds an aria-hidden 64x48 SVG with classed parts", () => {
  const el = illustration("no-match");
  assert.equal(el.ns, "http://www.w3.org/2000/svg");
  assert.equal(el.attrs.viewBox, "0 0 64 48");
  assert.equal(el.attrs["aria-hidden"], "true");
  assert.ok(el.children.length > 2);
  assert.ok(el.children.every((c) => c.ns === el.ns && c.attrs.class));
});

const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

test("loader deals three hidden cards and reads its label as a status", () => {
  const el = loader("Loading the board…");
  assert.equal(el.className, "loader");
  assert.equal(el.attrs.role, "status");
  const [deck, label] = el.children;
  assert.equal(deck.attrs["aria-hidden"], "true");
  assert.deepEqual(
    deck.children.map((c) => c.className),
    ["loader-card", "loader-card", "loader-card"],
  );
  assert.deepEqual(label.children, [{ text: "Loading the board…" }]);
});

test("loadingIn paints the loader only into a root still empty after the delay", async () => {
  const empty = new FakeNode("div");
  loadingIn(empty, "Loading…", 5);
  assert.equal(empty.children.length, 0, "nothing before the delay");
  await wait(15);
  assert.equal(empty.children[0].className, "loader");

  const fast = new FakeNode("div");
  loadingIn(fast, "Loading…", 5)();
  await wait(15);
  assert.equal(fast.children.length, 0, "a stopped load never flashes it");

  const drawn = new FakeNode("div");
  drawn.append(new FakeNode("main"));
  loadingIn(drawn, "Loading…", 5);
  await wait(15);
  assert.equal(drawn.children.length, 1, "a redraw keeps what is shown");
});

test("setBusy disables the button and flags it aria-busy, then clears both", () => {
  const b = new FakeNode("button");
  setBusy(b, true);
  assert.equal(b.disabled, true);
  assert.equal(b.attrs["aria-busy"], "true");
  setBusy(b, false);
  assert.equal(b.disabled, false);
  assert.ok(!("aria-busy" in b.attrs));
});

test("tip is the one tooltip: a .tip with the tooltip role", () => {
  const plain = tip("Merge checker", { id: "t1" });
  assert.equal(plain.tag, "span");
  assert.equal(plain.className, "tip");
  assert.equal(plain.attrs.role, "tooltip");
  assert.equal(plain.attrs.id, "t1");
  assert.equal(plain.children[0].text, "Merge checker");
  assert.equal(tip("x", { class: "other" }).className, "tip other");
});

test("withTip hangs the one tooltip on a host in place of a native title", () => {
  const host = h("span", { class: "tile-key" }, "CO-1");
  assert.equal(withTip(host, "CO-AB12CD34-1"), host);
  assert.equal(host.className, "tile-key tip-host");
  assert.equal(host.dataset.holdTip, "", "a long press opens it on touch");
  assert.equal(host.attrs.title, undefined);
  const [, el] = host.children;
  assert.equal(el.className, "tip");
  assert.equal(el.attrs.role, "tooltip");
  assert.equal(el.attrs["aria-hidden"], "true");
  assert.equal(el.children[0].text, "CO-AB12CD34-1");
  assert.match(el.attrs.id, /^tip-\d+$/);
  assert.equal(
    host.attrs["aria-describedby"],
    el.attrs.id,
    "it describes the host",
  );

  const named = withTip(
    h("span", { "aria-label": "Type: Task" }),
    "Type: Task",
    { named: true, fixed: true },
  );
  const [fixedTip] = named.children;
  assert.equal(fixedTip.className, "tip tip-fixed");
  assert.equal(fixedTip.attrs.id, undefined);
  assert.equal(named.attrs["aria-describedby"], undefined, "its name says it");

  const described = h("a", { "aria-describedby": "other" });
  described.getAttribute = (k) => described.attrs[k];
  withTip(described, "more");
  assert.match(described.attrs["aria-describedby"], /^other tip-\d+$/);

  const lines = withTip(h("a"), ["one", "two"], {
    fixed: true,
    tipClass: "side-tip",
  });
  assert.equal(lines.children[0].className, "tip tip-fixed side-tip");

  for (const empty of [null, undefined, ""]) {
    const bare = h("span", {}, "x");
    assert.equal(withTip(bare, empty), bare);
    assert.equal(bare.children.length, 1, "no text, no tip");
    assert.equal(bare.className, "");
  }
});

test("iconAction's hint floats beside a labelled control and describes it", () => {
  const button = iconAction("button", {
    name: "queue",
    label: "Queue",
    hint: "Agents can pick it",
    className: "icon-button-labelled",
    "aria-describedby": "status",
  });
  const [, hint, label] = button.children;
  assert.equal(hint.className, "tip tip-hint");
  assert.equal(hint.children[0].text, "Agents can pick it");
  assert.equal(hint.attrs["aria-hidden"], "true");
  assert.equal(label.className, "tip", "the name stays the last child");
  assert.equal(button.attrs["aria-describedby"], `status ${hint.attrs.id}`);
  assert.equal(button.attrs.title, undefined);
  const plain = iconAction("button", { name: "queue", label: "Queue" });
  assert.equal(plain.attrs["aria-describedby"], undefined);
  assert.equal(plain.children.length, 2);
});

test("iconAction: an icon, an accessible name and a tip naming it", () => {
  let hit = 0;
  const button = iconAction("button", {
    name: "retry",
    label: "Try again",
    className: "icon-button-primary",
    onClick: () => hit++,
  });
  assert.equal(button.attrs.type, "button");
  assert.equal(button.className, "icon-button icon-button-primary");
  assert.equal(button.attrs["aria-label"], "Try again");
  const [glyph, label] = button.children;
  assert.equal(glyph.attrs.class, "icon icon-retry");
  assert.equal(label.className, "tip");
  assert.equal(label.attrs["aria-hidden"], "true");
  assert.equal(label.children[0].text, "Try again");
  button.listeners.click();
  assert.equal(hit, 1);

  const submit = iconAction("button", {
    type: "submit",
    name: "check",
    label: "Save changes",
  });
  assert.equal(submit.attrs.type, "submit");

  const link = iconAction("a", {
    name: "gear",
    label: "Open Repo setup",
    tip: "Open Repo setup to replace the token",
    href: "#/repo/settings",
  });
  assert.equal(link.attrs.type, undefined);
  assert.equal(link.attrs.href, "#/repo/settings");
  assert.equal(
    link.children[1].children[0].text,
    "Open Repo setup to replace the token",
  );
  const solid = iconAction("button", {
    name: "bell",
    label: "On",
    active: true,
  });
  assert.match(solid.children[0].attrs.class, /icon-solid/);
});

test("relabel renames an icon control and its tip together", () => {
  const button = iconAction("button", { name: "download", label: "Import 0" });
  relabel(button, "Import 2 repositories");
  assert.equal(button.attrs["aria-label"], "Import 2 repositories");
  assert.equal(button.children[1].textContent, "Import 2 repositories");
  assert.equal(button.children[0].attrs.class, "icon icon-download");
});

// A .tip whose box is `box` before any shift, in a `w` x `h` viewport.
function placed(box, w = 360, ht = 640) {
  const props = {};
  const classes = new Set(["tip", "tip-above"]);
  const el = {
    style: {
      setProperty: (k, v) => (props[k] = v),
      removeProperty: (k) => delete props[k],
    },
    classList: {
      add: (c) => classes.add(c),
      remove: (...cs) => cs.forEach((c) => classes.delete(c)),
      contains: (c) => classes.has(c),
    },
    getBoundingClientRect: () => box,
  };
  placeTip(el, { innerWidth: w, innerHeight: ht });
  return { dx: props["--tip-dx"], classes: [...classes].sort() };
}

// A .tip-fixed of `size` under a host at `host`, in a `w` x `ht` viewport.
function fixedAt(host, size, w = 360, ht = 640) {
  const props = {};
  const el = {
    style: { setProperty: (k, v) => (props[k] = v) },
    classList: { contains: (c) => c === "tip-fixed" },
    parentElement: { getBoundingClientRect: () => host },
    getBoundingClientRect: () => ({ ...size, left: 0, top: 0 }),
  };
  placeTip(el, { innerWidth: w, innerHeight: ht });
  return [props["--tip-x"], props["--tip-y"]];
}

test("placeTip puts a fixed tip below its host, inside a 360px viewport", () => {
  const tile = { left: 20, right: 300, top: 100, bottom: 180 };
  assert.deepEqual(fixedAt(tile, { width: 200, height: 90 }), [
    "20px",
    "186px",
  ]);
  // Too wide for the room right of the host: it shifts left to the edge.
  assert.deepEqual(
    fixedAt({ ...tile, left: 200 }, { width: 272, height: 90 }),
    ["80px", "186px"],
  );
  // And never past the left edge.
  assert.deepEqual(
    fixedAt({ ...tile, left: -40 }, { width: 100, height: 90 }),
    ["8px", "186px"],
  );
  // A host near the bottom gets its tip above it.
  const low = { left: 20, right: 300, top: 560, bottom: 620 };
  assert.deepEqual(fixedAt(low, { width: 200, height: 90 }), ["20px", "464px"]);
});

test("placeTip keeps a tip inside a 360px viewport, beside its control", () => {
  assert.deepEqual(placed({ left: 100, right: 220, top: 50, bottom: 80 }), {
    dx: undefined,
    classes: ["tip"],
  });
  // A tip hanging off the left edge shifts right by what it overhangs.
  assert.deepEqual(
    placed({ left: -150, right: 120, top: 50, bottom: 80 }).dx,
    "158px",
  );
  // And one off the right edge shifts left.
  assert.deepEqual(
    placed({ left: 200, right: 400, top: 50, bottom: 80 }).dx,
    "-48px",
  );
  // Off the bottom it moves above its control; off the top, below.
  assert.deepEqual(
    placed({ left: 100, right: 200, top: 620, bottom: 660 }).classes,
    ["tip", "tip-above"],
  );
  assert.deepEqual(
    placed({ left: 100, right: 200, top: -20, bottom: 10 }).classes,
    ["tip", "tip-below"],
  );
});

test("watchTips places a fixed tip on hover and again on scroll", () => {
  const on = {};
  const doc = {
    defaultView: { innerWidth: 360, innerHeight: 640 },
    addEventListener: (type, fn) => (on[type] = fn),
  };
  let top = 100;
  const props = {};
  const tipEl = {
    isConnected: true,
    style: { setProperty: (k, v) => (props[k] = v) },
    classList: { contains: (c) => c === "tip" || c === "tip-fixed" },
    getBoundingClientRect: () => ({ width: 200, height: 60 }),
  };
  const host = {
    children: [tipEl],
    getBoundingClientRect: () => ({ left: 20, top, bottom: top + 80 }),
  };
  tipEl.parentElement = host;
  watchTips(doc);
  on.scroll();
  assert.equal(props["--tip-y"], undefined, "nothing placed yet");
  on.pointerover({ target: host });
  assert.equal(props["--tip-y"], "186px");
  top = 40;
  on.scroll();
  assert.equal(props["--tip-y"], "126px");
  tipEl.isConnected = false;
  top = 0;
  on.scroll();
  assert.equal(props["--tip-y"], "126px", "a tip gone from the page stays put");
});

test("tipFor finds the tip of the control under the pointer or focus", () => {
  const button = iconAction("button", { name: "copy", label: "Copy" });
  const glyph = button.children[0];
  const fake = (n, parent) => {
    n.parentElement = parent;
    n.classList = {
      contains: (c) => (n.className ?? "").split(" ").includes(c),
    };
    for (const c of n.children ?? []) if (c.children) fake(c, n);
    return n;
  };
  fake(button, null);
  assert.equal(tipFor(glyph), button.children[1]);
  assert.equal(tipFor(button), button.children[1]);
  assert.equal(tipFor(fake(h("div"), null)), null);
});

test("svgElement builds an SVG node with its attributes and text", () => {
  const el = svgElement("text", { x: 8, "font-size": 9 }, "G");
  assert.equal(el.ns, "http://www.w3.org/2000/svg");
  assert.deepEqual(el.attrs, { x: "8", "font-size": "9" });
  assert.equal(el.textContent, "G");
  assert.equal(svgElement("rect", {}).textContent, undefined);
});

const tabSet = (onSelect) =>
  tabbed({
    name: "t",
    label: "Sections",
    tabs: [
      { id: "a", label: "A", body: "about a" },
      {
        id: "b",
        label: "B",
        disabled: true,
        tab: { "aria-describedby": "why" },
      },
      { id: "c", label: "C", panel: { tabindex: "0" } },
    ],
    onSelect,
  });

const press = (ui, target, key) => {
  let prevented = false;
  ui.tablist.listeners.keydown({
    key,
    target,
    preventDefault: () => (prevented = true),
  });
  return prevented;
};

test("tabbed names its tabs and panels from name, with extra attributes", () => {
  const ui = tabSet();
  assert.equal(ui.tablist.className, "t-tabs");
  assert.equal(ui.tablist.attrs["aria-label"], "Sections");
  assert.deepEqual(
    ui.buttons.map((b) => [b.attrs.id, b.attrs["aria-controls"], b.className]),
    [
      ["t-tab-a", "t-panel-a", "t-tab"],
      ["t-tab-b", "t-panel-b", "t-tab"],
      ["t-tab-c", "t-panel-c", "t-tab"],
    ],
  );
  assert.equal(ui.buttons[1].attrs["aria-disabled"], "true");
  assert.equal(ui.buttons[1].attrs["aria-describedby"], "why");
  assert.ok(!("aria-disabled" in ui.buttons[0].attrs));
  assert.equal(ui.panels[0].attrs["aria-labelledby"], "t-tab-a");
  assert.equal(ui.panels[2].attrs.tabindex, "0");
  assert.ok(
    ui.panels.every((p) => "hidden" in p.attrs),
    "none shown yet",
  );
  assert.equal(ui.selected(), null);
});

test("tabbed selects only an enabled tab, and reports each change once", () => {
  const picked = [];
  const ui = tabSet((id) => picked.push(id));
  ui.select("a");
  ui.buttons[2].listeners.click();
  ui.buttons[2].listeners.click();
  ui.buttons[1].listeners.click();
  ui.select("nope");
  assert.equal(ui.selected(), "c");
  assert.deepEqual(picked, ["a", "c"]);
  assert.deepEqual(
    ui.buttons.map((b) => [b.attrs["aria-selected"], b.attrs.tabindex]),
    [
      ["false", "-1"],
      ["false", "-1"],
      ["true", "0"],
    ],
  );
  assert.deepEqual(
    ui.panels.map((p) => "hidden" in p.attrs),
    [true, true, false],
  );
});

test("tabbed keys move over the enabled tabs only, wrapping, with focus", () => {
  const ui = tabSet();
  ui.select("a");
  assert.equal(press(ui, ui.buttons[0], "ArrowRight"), true);
  assert.equal(ui.selected(), "c", "the disabled tab is skipped");
  assert.equal(ui.buttons[2].focused, true);
  press(ui, ui.buttons[2], "ArrowRight");
  assert.equal(ui.selected(), "a");
  press(ui, ui.buttons[0], "ArrowLeft");
  assert.equal(ui.selected(), "c");
  press(ui, ui.buttons[2], "Home");
  assert.equal(ui.selected(), "a");
  press(ui, ui.buttons[0], "End");
  assert.equal(ui.selected(), "c");
  assert.equal(press(ui, ui.buttons[2], "Enter"), false);
  assert.equal(press(ui, ui.tablist, "ArrowLeft"), false, "only a tab moves");
  assert.equal(ui.selected(), "c");
});

test("holdTips opens a host's tip on a long touch and swallows its click", () => {
  const timers = [];
  const doc = {
    defaultView: { innerWidth: 360, innerHeight: 640 },
    on: {},
    addEventListener(type, fn, capture) {
      assert.equal(capture, true);
      this.on[type] = fn;
    },
    removeEventListener(type) {
      delete this.on[type];
    },
  };
  const classes = (el) => {
    const set = new Set();
    el.classList = {
      add: (c) => set.add(c),
      remove: (c) => set.delete(c),
      contains: (c) => set.has(c),
    };
    return el;
  };
  const tipEl = classes({
    style: { setProperty() {}, removeProperty() {} },
    getBoundingClientRect: () => ({
      left: 10,
      right: 100,
      top: 10,
      bottom: 40,
    }),
  });
  tipEl.classList.add("tip");
  const host = classes({ children: [tipEl] });
  const other = classes({ children: [] });
  const inHost = { closest: () => host };
  const outside = { closest: () => null };
  const stop = holdTips(doc, {
    delay: 500,
    setTimer: (fn, ms) => timers.push({ fn, ms }) - 1,
    clearTimer: (id) => (timers[id].cleared = true),
  });
  const ev = (type, extra = {}) => {
    const e = { type, prevented: false, stopped: false, ...extra };
    e.preventDefault = () => (e.prevented = true);
    e.stopPropagation = () => (e.stopped = true);
    doc.on[type](e);
    return e;
  };
  const touch = (target, x = 0, y = 0) =>
    ev("pointerdown", { target, pointerType: "touch", clientX: x, clientY: y });

  ev("pointerdown", { target: inHost, pointerType: "mouse" });
  assert.equal(timers.length, 0, "a mouse has hover; no hold");

  touch(inHost);
  assert.equal(timers[0].ms, 500);
  assert.equal(ev("contextmenu").prevented, true);
  timers[0].fn();
  assert.ok(host.classList.contains("tip-open"));
  ev("pointerup");
  const click = ev("click");
  assert.ok(
    click.prevented && click.stopped,
    "the press does not follow the link",
  );
  assert.equal(ev("click").prevented, false, "only the one click");

  ev("keydown", { key: "Escape" });
  assert.ok(!host.classList.contains("tip-open"));

  touch(inHost, 0, 0);
  ev("pointermove", { clientX: 30, clientY: 0 });
  assert.ok(timers[1].cleared, "a drag or scroll is no hold");

  touch(inHost);
  timers[2].fn();
  touch(outside);
  assert.ok(
    !host.classList.contains("tip-open"),
    "a touch elsewhere closes it",
  );

  touch(inHost);
  ev("pointercancel");
  assert.ok(timers[3].cleared);
  touch({ closest: () => other });
  timers[4].fn();
  assert.ok(other.classList.contains("tip-open"));
  stop();
  assert.ok(!other.classList.contains("tip-open"));
  assert.deepEqual(doc.on, {});
});
