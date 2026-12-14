// Tests for flip.js: measuring tiles, the offsets back to their old places and
// the glide, which reduced motion skips.
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  FLIP_EASING,
  FLIP_MS,
  LANDING_MS,
  flipDeltas,
  landingSeed,
  measure,
  play,
} from "../../static/js/lib/flip.js";

const at = (entries) =>
  new Map(entries.map(([key, left, top]) => [key, { left, top }]));

// A laid-out tile: its box, a clone, and the animations played on it.
function tile(
  key,
  left,
  top,
  { width = 200, height = 80, ghost = false } = {},
) {
  const el = {
    dataset: { key },
    classes: new Set(ghost ? ["flip-ghost"] : []),
    attrs: {},
    style: { props: {}, setProperty: (k, v) => (el.style.props[k] = v) },
    animations: [],
    removed: false,
    getBoundingClientRect: () => ({ left, top, width, height }),
    querySelectorAll: () => [],
    setAttribute: (k, v) => (el.attrs[k] = v),
    removeAttribute: (k) => delete el.attrs[k],
    remove: () => (el.removed = true),
    animate(frames, timing) {
      const listeners = {};
      const run = {
        frames,
        timing,
        addEventListener: (name, fn) => (listeners[name] = fn),
        fire: (name) => listeners[name]?.(),
      };
      el.animations.push(run);
      return run;
    },
    cloneNode() {
      const copy = tile(key, left, top, { width, height });
      copy.classes = new Set(el.classes);
      el.clones.push(copy);
      return copy;
    },
    clones: [],
  };
  el.classList = {
    add: (c) => el.classes.add(c),
    contains: (c) => el.classes.has(c),
  };
  return el;
}

// A root whose querySelectorAll tells tiles from ghosts by the selector.
function rootOf(els) {
  const appended = [];
  return {
    appended,
    append: (n) => appended.push(n),
    querySelectorAll: (sel) => {
      const all = [...els, ...appended];
      return sel.startsWith(".flip-ghost")
        ? all.filter((e) => e.classes.has("flip-ghost") && !e.removed)
        : all.filter((e) => !e.classes.has("flip-ghost"));
    },
  };
}

test("measure keys laid-out tiles by card key, skipping hidden ones", () => {
  const root = rootOf([
    tile("CO-1-1", 10, 20),
    tile("CO-1-2", 10, 120),
    tile("CO-1-3", 0, 0, { width: 0, height: 0 }),
  ]);
  assert.deepEqual(
    measure(root),
    at([
      ["CO-1-1", 10, 20],
      ["CO-1-2", 10, 120],
    ]),
  );
});

test("measure takes a gliding tile's place from its ghost", () => {
  const root = rootOf([
    tile("CO-1-1", 300, 20),
    tile("CO-1-1", 150, 60, { ghost: true }),
  ]);
  assert.deepEqual(measure(root), at([["CO-1-1", 150, 60]]));
});

test("flipDeltas gives the offset back to the old place for moved cards", () => {
  const before = at([
    ["CO-1-1", 10, 20], // moves column
    ["CO-1-2", 10, 120], // moves up a rank
    ["CO-1-3", 300, 20], // stays
    ["CO-1-4", 300, 120], // leaves the board
  ]);
  const after = at([
    ["CO-1-1", 300, 120],
    ["CO-1-2", 10, 20],
    ["CO-1-3", 300.4, 20],
    ["CO-1-5", 10, 220], // new card
  ]);
  assert.deepEqual(flipDeltas(before, after), [
    { key: "CO-1-1", dx: -290, dy: -100 },
    { key: "CO-1-2", dx: 0, dy: 100 },
  ]);
});

test("landingSeed starts a dropped card from its slot while fresh", () => {
  const before = at([
    ["CO-1-1", 10, 20],
    ["CO-1-2", 10, 120],
  ]);
  const landing = { key: "CO-1-1", left: 300, top: 60, at: 1000 };
  const seeded = landingSeed(before, landing, 1200);
  assert.deepEqual(seeded.get("CO-1-1"), { left: 300, top: 60 });
  assert.deepEqual(seeded.get("CO-1-2"), { left: 10, top: 120 });
  assert.deepEqual(before.get("CO-1-1"), { left: 10, top: 20 });
  assert.equal(landingSeed(before, landing, 1000 + LANDING_MS + 1), before);
  assert.equal(landingSeed(before, null, 1200), before);
  assert.equal(landingSeed(null, landing, 1200), null);
});

test("play glides a ghost of each moved tile from its old place", () => {
  const moved = tile("CO-1-1", 300, 120);
  const still = tile("CO-1-2", 10, 20);
  const root = rootOf([moved, still]);
  const played = play(
    root,
    at([
      ["CO-1-1", 10, 20],
      ["CO-1-2", 10, 20],
    ]),
  );
  assert.deepEqual(played, [{ key: "CO-1-1", dx: -290, dy: -100 }]);
  assert.equal(still.animations.length, 0);

  const [ghost] = root.appended;
  assert.equal(ghost, moved.clones[0]);
  assert.ok(ghost.classes.has("flip-ghost"));
  assert.equal(ghost.attrs["aria-hidden"], "true");
  assert.equal(ghost.attrs.inert, "");
  assert.deepEqual(ghost.style.props, {
    left: "300px",
    top: "120px",
    width: "200px",
    height: "80px",
  });
  const [run] = ghost.animations;
  assert.deepEqual(run.frames, [
    { transform: "translate(-290px, -100px)" },
    { transform: "none" },
  ]);
  assert.deepEqual(run.timing, { duration: FLIP_MS, easing: FLIP_EASING });
  assert.ok(FLIP_MS >= 200 && FLIP_MS <= 300);

  // The real tile only turns see-through, for the same time; no listeners,
  // classes or attributes are touched, so clicks and focus still work.
  assert.deepEqual(moved.animations[0].frames, [
    { opacity: 0 },
    { opacity: 0 },
  ]);
  assert.equal(moved.animations[0].timing.duration, FLIP_MS);
  assert.deepEqual(moved.attrs, {});

  run.fire("finish");
  assert.ok(ghost.removed);
});

test("a cancelled glide removes its ghost too", () => {
  const root = rootOf([tile("CO-1-1", 10, 120)]);
  play(root, at([["CO-1-1", 10, 20]]));
  root.appended[0].animations[0].fire("cancel");
  assert.ok(root.appended[0].removed);
});

test("play does nothing under reduced motion or on a first draw", () => {
  const moved = tile("CO-1-1", 300, 120);
  const root = rootOf([moved]);
  const before = at([["CO-1-1", 10, 20]]);
  assert.deepEqual(play(root, before, { reduced: true }), []);
  assert.deepEqual(play(root, null), []);
  assert.deepEqual(play(root, new Map()), []);
  assert.equal(moved.animations.length, 0);
  assert.equal(root.appended.length, 0);
});

test("play skips tiles where the browser has no Element.animate", () => {
  const moved = tile("CO-1-1", 300, 120);
  moved.animate = undefined;
  const root = rootOf([moved]);
  assert.deepEqual(play(root, at([["CO-1-1", 10, 20]])), []);
  assert.equal(root.appended.length, 0);
});
