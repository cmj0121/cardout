// FLIP for board tiles: measure each tile before a redraw (First), measure the
// new tiles (Last), shift each moved tile back to where it was (Invert), then
// let it glide home (Play). The motion is transform-only through the Web
// Animations API, so clicks still land on the tile and focus is untouched.

export const FLIP_MS = 260;
export const FLIP_EASING = "cubic-bezier(0.2, 0.8, 0.2, 1)";
export const REDUCED_MOTION = "(prefers-reduced-motion: reduce)";

// A drop slot's place stands in for its card's First only this long after the
// drop; a drop whose action failed does not skew a later redraw.
export const LANDING_MS = 5000;

const TILES = ".board-card[data-key]:not(.flip-ghost)";
const GHOSTS = ".flip-ghost[data-key]";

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

// key → { left, top } of every laid-out tile under `root`, in viewport pixels.
// A tile still gliding is measured where its ghost shows, so a new move
// starts from there.
export function measure(root) {
  const out = new Map();
  for (const sel of [TILES, GHOSTS])
    for (const [key, { box }] of tiles(root, sel))
      out.set(key, { left: box.left, top: box.top });
  return out;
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

// A tile's stand-in for the glide: a fixed, inert copy over its new place, so
// a column's scroll box does not clip a move to another column. The tile
// itself stays put, clickable and focusable, only see-through while the copy
// glides; both effects end on their own, so nothing is left to clean up.
function glide(el, box, { dx, dy }, host) {
  const ghost = el.cloneNode(true);
  for (const n of ghost.querySelectorAll("[popover]")) n.remove();
  for (const n of ghost.querySelectorAll("[id]")) n.removeAttribute("id");
  ghost.classList.add("flip-ghost");
  ghost.setAttribute("aria-hidden", "true");
  ghost.setAttribute("inert", "");
  ghost.removeAttribute("draggable");
  for (const [k, v] of Object.entries({
    left: box.left,
    top: box.top,
    width: box.width,
    height: box.height,
  }))
    ghost.style.setProperty(k, `${v}px`);
  host.append(ghost);
  const timing = { duration: FLIP_MS, easing: FLIP_EASING };
  el.animate([{ opacity: 0 }, { opacity: 0 }], { duration: FLIP_MS });
  const run = ghost.animate(
    [{ transform: `translate(${dx}px, ${dy}px)` }, { transform: "none" }],
    timing,
  );
  const done = () => ghost.remove();
  run.addEventListener("finish", done);
  run.addEventListener("cancel", done);
}

// Glides every tile under `root` that moved since `before`. Nothing plays
// under reduced motion, on a first draw, or where the browser lacks
// Element.animate. → the deltas played.
export function play(root, before, { reduced = false } = {}) {
  if (reduced || !before || before.size === 0) return [];
  const now = tiles(root);
  const after = new Map(
    [...now].map(([key, { box }]) => [key, { left: box.left, top: box.top }]),
  );
  const played = [];
  for (const d of flipDeltas(before, after)) {
    const { el, box } = now.get(d.key);
    if (typeof el.animate !== "function") continue;
    glide(el, box, d, root);
    played.push(d);
  }
  return played;
}
