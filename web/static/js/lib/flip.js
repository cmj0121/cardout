// FLIP for board tiles: measure each tile before a redraw (First), measure the
// new tiles (Last), shift each moved tile back to where it was (Invert), then
// let it glide home (Play). A tile new to the board fades in, and one gone
// from it fades out as a copy where it was. The motion is transform and
// opacity only through the Web Animations API, so clicks still land on the
// tile and focus is untouched.

export const FLIP_MS = 260;
export const FLIP_EASING = "cubic-bezier(0.2, 0.8, 0.2, 1)";
export const REDUCED_MOTION = "(prefers-reduced-motion: reduce)";

// A drop slot's place stands in for its card's First only this long after the
// drop; a drop whose action failed does not skew a later redraw.
export const LANDING_MS = 5000;

const TILES = ".board-card[data-key]:not(.flip-ghost)";
const GHOSTS = ".flip-ghost[data-key]";
const TIMING = { duration: FLIP_MS, easing: FLIP_EASING };

// The tiles under `root` that are laid out: key → { el, box }. A tile in a
// hidden column (folded Merged, a narrow board's other columns) has no box.
function tiles(root, selector = TILES) {
  const out = new Map();
  for (const el of root.querySelectorAll(selector)) {
    const box = el.getBoundingClientRect();
    if (box.width === 0 && box.height === 0) continue;
    out.set(el.dataset.key, { el, box });
  }
  return out;
}

// key → { left, top, width, height } of every laid-out tile under `root`, in
// viewport pixels. A tile still gliding or leaving is measured where its
// ghost shows, so a new move starts from there. A tile seen part way through
// a fade also carries its `opacity`, which the next fade starts from, and a
// tile in a list carries `clip`, the part of the list's scroll box on show.
export function measure(root) {
  const out = new Map();
  const shown = root.getBoundingClientRect?.();
  for (const sel of [TILES, GHOSTS])
    for (const [key, { el, box }] of tiles(root, sel)) {
      const at = {
        left: box.left,
        top: box.top,
        width: box.width,
        height: box.height,
      };
      const opacity = opacityOf(el);
      if (opacity < 1) at.opacity = opacity;
      const list = el.closest?.(".stack")?.getBoundingClientRect();
      if (list) at.clip = overlap(list, shown);
      out.set(key, at);
    }
  return out;
}

// How opaque `el` shows now, a running fade included; 1 where the browser
// cannot tell.
function opacityOf(el) {
  const o = Number(globalThis.getComputedStyle?.(el).opacity);
  return Number.isFinite(o) ? o : 1;
}

// The part of box `a` inside box `b` (when given): { left, top, right, bottom }.
function overlap(a, b) {
  return {
    left: Math.max(a.left, b?.left ?? -Infinity),
    top: Math.max(a.top, b?.top ?? -Infinity),
    right: Math.min(a.right, b?.right ?? Infinity),
    bottom: Math.min(a.bottom, b?.bottom ?? Infinity),
  };
}

// The tiles that moved from `before` to `after` by at least `min` pixels on
// either axis: [{ key, dx, dy }], the offset from the new place to the old.
// Tiles new to `after` or gone from it do not move.
export function flipDeltas(before, after, min = 1) {
  const out = [];
  for (const [key, to] of after) {
    const from = before.get(key);
    if (!from) continue;
    const dx = from.left - to.left;
    const dy = from.top - to.top;
    if (Math.abs(dx) < min && Math.abs(dy) < min) continue;
    out.push({ key, dx, dy });
  }
  return out;
}

// `before` with a just-dropped card starting from its drop slot rather than
// the faded source it was dragged from; `landing` is { key, left, top, at }.
// A stale or missing landing leaves `before` as it is.
export function landingSeed(before, landing, now = Date.now()) {
  if (!before || !landing || now - landing.at > LANDING_MS) return before;
  const out = new Map(before);
  out.set(landing.key, { left: landing.left, top: landing.top });
  return out;
}

// An inert copy of `el` for the motion, fixed at `box` and appended to
// `host`. It is gone as soon as its run ends or is cancelled.
function ghostOf(el, box, host) {
  const ghost = el.cloneNode(true);
  for (const n of ghost.querySelectorAll("[popover]")) n.remove();
  for (const n of ghost.querySelectorAll("[id]")) n.removeAttribute("id");
  ghost.classList.add("flip-ghost");
  ghost.setAttribute("aria-hidden", "true");
  ghost.setAttribute("inert", "");
  ghost.removeAttribute("draggable");
  for (const k of ["left", "top", "width", "height"])
    ghost.style.setProperty(k, `${box[k]}px`);
  host.append(ghost);
  return ghost;
}

function removeWhenDone(run, el) {
  const done = () => el.remove();
  run.addEventListener("finish", done);
  run.addEventListener("cancel", done);
}

// A tile's stand-in for the glide: a fixed, inert copy over its new place, so
// a column's scroll box does not clip a move to another column. The tile
// itself stays put, clickable and focusable, only see-through while the copy
// glides; both effects end on their own, so nothing is left to clean up. A
// copy of a tile caught mid-fade carries on from that opacity.
function glide(el, box, { dx, dy }, host, opacity) {
  const ghost = ghostOf(el, box, host);
  el.animate([{ opacity: 0 }, { opacity: 0 }], { duration: FLIP_MS });
  const from = { transform: `translate(${dx}px, ${dy}px)` };
  const to = { transform: "none" };
  if (opacity !== undefined) {
    from.opacity = opacity;
    to.opacity = 1;
  }
  removeWhenDone(ghost.animate([from, to], TIMING), ghost);
}

// A tile gone from the board fades out as a copy where it was, cut to the
// part its list showed; it holds its last frame until removed, so it does
// not flash back.
function leave(el, at, host) {
  const box = {
    left: at.left,
    top: at.top,
    width: at.width,
    height: at.height,
  };
  const cut =
    at.clip &&
    [
      at.clip.top - at.top,
      at.left + at.width - at.clip.right,
      at.top + at.height - at.clip.bottom,
      at.clip.left - at.left,
    ].map((v) => Math.max(0, v));
  if (cut && (cut[0] + cut[2] >= at.height || cut[1] + cut[3] >= at.width))
    return;
  const ghost = ghostOf(el, box, host);
  ghost.classList.add("flip-leaving");
  if (cut)
    ghost.style.setProperty(
      "clip-path",
      `inset(${cut.map((v) => `${v}px`).join(" ")})`,
    );
  const run = ghost.animate(
    [
      { opacity: at.opacity ?? 1, transform: "none" },
      { opacity: 0, transform: "scale(0.96)" },
    ],
    { ...TIMING, fill: "forwards" },
  );
  removeWhenDone(run, ghost);
}

// Animates the tiles under `root` from how they stood in `before`: a moved
// tile glides from its old place, a new one fades in, one caught mid-fade
// fades on in from where it was, and each tile of the old board `gone` that
// is no longer laid out fades out. A `before` entry marked `still` does not
// move. The old board's own motion ends here, its ghosts with it. Nothing
// plays under reduced motion, on a first draw, or where the browser lacks
// Element.animate. → the glides played.
export function play(root, before, { reduced = false, gone = null } = {}) {
  for (const run of gone?.getAnimations?.({ subtree: true }) ?? [])
    run.cancel();
  if (reduced || !before || before.size === 0) return [];
  const now = tiles(root);
  const after = new Map(
    [...now].map(([key, { box }]) => [key, { left: box.left, top: box.top }]),
  );
  const moves = new Map(flipDeltas(before, after).map((d) => [d.key, d]));
  const played = [];
  for (const [key, { el, box }] of now) {
    const from = before.get(key);
    if (from?.still || typeof el.animate !== "function") continue;
    const d = moves.get(key);
    if (d) {
      glide(el, box, d, root, from.opacity);
      played.push(d);
    } else if (!from || from.opacity !== undefined)
      el.animate([{ opacity: from?.opacity ?? 0 }, { opacity: 1 }], TIMING);
  }
  if (gone) {
    const old = new Map();
    for (const el of gone.querySelectorAll(".board-card[data-key]"))
      old.set(el.dataset.key, el);
    for (const [key, at] of before) {
      const el = old.get(key);
      if (after.has(key) || at.still || at.width === undefined) continue;
      if (typeof el?.animate === "function") leave(el, at, root);
    }
  }
  return played;
}
