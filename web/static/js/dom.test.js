import { before, test } from "node:test";
import assert from "node:assert/strict";

import {
  avatar,
  clear,
  h,
  icon,
  ICON_NAMES,
  illustration,
  loader,
  loadingIn,
  setBusy,
  setIcon,
} from "./dom.js";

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
  const host = h("a", {}, icon("columns"), tip);
  setIcon(host, "columns", true);
  assert.equal(host.children[0].attrs.class, "icon icon-columns icon-solid");
  assert.equal(host.children[1], tip);
  setIcon(host, "columns", false);
  assert.equal(host.children[0].attrs.class, "icon icon-columns");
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
