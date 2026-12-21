// Tests for flip.js: measuring tiles, the offsets back to their old places,
// the glide and the fades in and out, which reduced motion skips.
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
  { width = 200, height = 80, ghost = false, stack = null } = {},
) {
  const el = {
    dataset: { key },
    classes: new Set(ghost ? ["flip-ghost"] : []),
    attrs: {},
    style: { props: {}, setProperty: (k, v) => (el.style.props[k] = v) },
    animations: [],
    removed: false,
    getBoundingClientRect: () => ({ left, top, width, height }),
    closest: (sel) => (sel === ".stack" ? stack : null),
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

// A root whose querySelectorAll tells tiles from ghosts by the selector; any
// other selector gets both, ghosts last as in the DOM.
function rootOf(els, { box = null, animations = [] } = {}) {
  const appended = [];
  return {
    appended,
    append: (n) => appended.push(n),
    getBoundingClientRect: box ? () => box : undefined,
    getAnimations: () => animations,
    querySelectorAll: (sel) => {
      const all = [...els, ...appended].filter((e) => !e.removed);
      const ghost = (e) => e.classes.has("flip-ghost");
      if (sel.startsWith(".flip-ghost")) return all.filter(ghost);
      if (sel.includes(":not(.flip-ghost)"))
        return all.filter((e) => !ghost(e));
      return [...all.filter((e) => !ghost(e)), ...all.filter(ghost)];
    },
  };
}

const sized = (left, top, extra = {}) => ({
  left,
  top,
  width: 200,
  height: 80,
  ...extra,
});

test("measure keys laid-out tiles by card key, skipping hidden ones", () => {
  const root = rootOf([
    tile("CO-1-1", 10, 20),
    tile("CO-1-2", 10, 120),
    tile("CO-1-3", 0, 0, { width: 0, height: 0 }),
  ]);
  assert.deepEqual(
    measure(root),
    new Map([
      ["CO-1-1", sized(10, 20)],
      ["CO-1-2", sized(10, 120)],
    ]),
  );
});

test("measure keeps a fade's opacity and the list's part on show", () => {
  const stack = {
    getBoundingClientRect: () => ({ left: 0, top: 0, right: 220, bottom: 400 }),
  };
  const fading = tile("CO-1-1", 10, 20, { stack });
  const root = rootOf([fading], {
    box: { left: 5, top: 10, right: 600, bottom: 300 },
  });
  const was = globalThis.getComputedStyle;
  globalThis.getComputedStyle = (el) => ({
    opacity: el === fading ? "0.4" : "1",
  });
  try {
    assert.deepEqual(
      measure(root).get("CO-1-1"),
      sized(10, 20, {
        opacity: 0.4,
        clip: { left: 5, top: 10, right: 220, bottom: 300 },
      }),
    );
  } finally {
    globalThis.getComputedStyle = was;
  }
});

test("measure takes a gliding tile's place from its ghost", () => {
  const root = rootOf([
    tile("CO-1-1", 300, 20),
    tile("CO-1-1", 150, 60, { ghost: true }),
  ]);
  assert.deepEqual(measure(root), new Map([["CO-1-1", sized(150, 60)]]));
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

test("play fades in a tile new to the board", () => {
  const fresh = tile("CO-1-2", 10, 120);
  const root = rootOf([tile("CO-1-1", 10, 20), fresh]);
  assert.deepEqual(play(root, at([["CO-1-1", 10, 20]])), []);
  assert.deepEqual(
    fresh.animations.map((a) => a.frames),
    [[{ opacity: 0 }, { opacity: 1 }]],
  );
  assert.deepEqual(fresh.animations[0].timing, {
    duration: FLIP_MS,
    easing: FLIP_EASING,
  });
  assert.equal(root.appended.length, 0);
});

test("a tile caught mid-fade fades on from where it was", () => {
  const still = tile("CO-1-1", 10, 20);
  const moved = tile("CO-1-2", 10, 220);
  const root = rootOf([still, moved]);
  play(
    root,
    new Map([
      ["CO-1-1", sized(10, 20, { opacity: 0.3 })],
      ["CO-1-2", sized(10, 120, { opacity: 0.6 })],
    ]),
  );
  assert.deepEqual(still.animations[0].frames, [
    { opacity: 0.3 },
    { opacity: 1 },
  ]);
  assert.deepEqual(root.appended[0].animations[0].frames, [
    { transform: "translate(0px, -100px)", opacity: 0.6 },
    { transform: "none", opacity: 1 },
  ]);
});

test("play fades out a tile gone from the board as an inert copy", () => {
  const leaving = tile("CO-1-2", 10, 120);
  const cancelled = [];
  const gone = rootOf([tile("CO-1-1", 10, 20), leaving], {
    animations: [{ cancel: () => cancelled.push("old glide") }],
  });
  const root = rootOf([tile("CO-1-1", 10, 20)]);
  const before = new Map([
    ["CO-1-1", sized(10, 20)],
    [
      "CO-1-2",
      sized(10, 120, { clip: { left: 0, top: 0, right: 900, bottom: 150 } }),
    ],
  ]);
  assert.deepEqual(play(root, before, { gone }), []);
  assert.deepEqual(cancelled, ["old glide"], "the old board's motion ends");

  const [copy] = root.appended;
  assert.equal(copy, leaving.clones[0]);
  assert.ok(copy.classes.has("flip-ghost") && copy.classes.has("flip-leaving"));
  assert.equal(copy.attrs["aria-hidden"], "true");
  assert.equal(copy.attrs.inert, "");
  assert.deepEqual(copy.style.props, {
    left: "10px",
    top: "120px",
    width: "200px",
    height: "80px",
    "clip-path": "inset(0px 0px 50px 0px)",
  });
  const [run] = copy.animations;
  assert.deepEqual(run.frames, [
    { opacity: 1, transform: "none" },
    { opacity: 0, transform: "scale(0.96)" },
  ]);
  assert.deepEqual(run.timing, {
    duration: FLIP_MS,
    easing: FLIP_EASING,
    fill: "forwards",
  });
  run.fire("finish");
  assert.ok(copy.removed);
});

test("a leaving copy fades on from its opacity; one out of sight is skipped", () => {
  const ghost = tile("CO-1-2", 10, 120, { ghost: true });
  const hidden = tile("CO-1-3", 10, 500);
  const gone = rootOf([hidden, ghost]);
  const root = rootOf([]);
  play(
    root,
    new Map([
      ["CO-1-2", sized(10, 120, { opacity: 0.5 })],
      [
        "CO-1-3",
        sized(10, 500, { clip: { left: 0, top: 0, right: 900, bottom: 400 } }),
      ],
    ]),
    { gone },
  );
  assert.equal(root.appended.length, 1);
  assert.equal(root.appended[0], ghost.clones[0]);
  assert.deepEqual(root.appended[0].animations[0].frames[0], {
    opacity: 0.5,
    transform: "none",
  });
});

test("a tile marked still neither glides, fades in nor fades out", () => {
  const kept = tile("CO-1-1", 300, 120);
  const root = rootOf([kept]);
  const gone = rootOf([tile("CO-1-2", 10, 20)]);
  const before = new Map([
    ["CO-1-1", { ...sized(10, 20), still: true }],
    ["CO-1-2", { ...sized(10, 20), still: true }],
  ]);
  assert.deepEqual(play(root, before, { gone }), []);
  assert.equal(kept.animations.length, 0);
  assert.equal(root.appended.length, 0);
});

test("reduced motion skips the fades too", () => {
  const fresh = tile("CO-1-2", 10, 120);
  const root = rootOf([fresh]);
  const gone = rootOf([tile("CO-1-1", 10, 20)]);
  play(root, new Map([["CO-1-1", sized(10, 20)]]), { reduced: true, gone });
  assert.equal(fresh.animations.length, 0);
  assert.equal(root.appended.length, 0);
});
