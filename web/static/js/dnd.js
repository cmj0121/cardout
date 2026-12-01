// Reorder the [data-key] items of one list: native drag-and-drop, Alt+↑/↓ on a
// focused item, and [data-move="up"|"down"] buttons inside an item.
// onMove(key, {before}|{after}, button) — button is the [data-move] clicked, else null.
// Alt+←/→ on a focused item asks to carry it to the list on that side:
// onCross(key, -1|+1), when given; the caller decides whether that list takes it.
//
// A drag may also carry an item out of its list onto another drop zone: a list
// (enableReorder with `accepts`) or a plain element (enableDropZone). A zone
// takes the drop only when accepts(key) is true; while a drag runs every other
// zone is marked .drop-ok or .drop-no, and a refusing zone never cancels
// dragover, so the browser shows no drop. A list that accepts shows the same
// slot as a reorder and calls onDrop(key, {before}|{after}|null), null when it
// has no items. Without `accepts` a list refuses every carried item, and a drag
// inside one list reorders exactly as before.
//
// A drag that ends without a drop (released outside every list, on a refusing
// zone, back on its own position, or with Escape) leaves the card where it
// was: the release is a handled drop when the browser allows it, and a
// cancelled one parks the source on the pointer so the fly-back has no
// distance. afterCarry hears { key, accepted: false } and nothing is moved.
//
// While a carry runs the body has .is-dragging, and every part of the page
// but the carried item, its own list when that list reorders, the zones that
// take it and [data-drag-keep] elements is marked .drag-dim. The marks go on
// once, when the drag lifts, and come off as the carry ends.

// Target for moving `key` one place up (-1) or down (+1); null at either end.
export function stepTarget(keys, key, dir) {
  const at = keys.indexOf(key);
  if (at === -1) return null;
  if (dir < 0) return at > 0 ? { before: keys[at - 1] } : null;
  return at < keys.length - 1 ? { after: keys[at + 1] } : null;
}

// Target for dropping `key` on `over` (before or after it), or on the list's
// empty space when `over` is null; null when the order would not change.
export function dropTarget(keys, key, over, side) {
  if (!keys.includes(key)) return null;
  if (over == null) {
    const last = keys[keys.length - 1];
    return last === key ? null : { after: last };
  }
  const at = keys.indexOf(over);
  if (at === -1 || over === key) return null;
  if (side === "before") return keys[at - 1] === key ? null : { before: over };
  return keys[at + 1] === key ? null : { after: over };
}

// Target for dropping a carried item on `over` in a list of `keys`, or on its
// empty space (`over` null): after the last item, null when there is none.
export function slotTarget(keys, over, side) {
  if (over == null)
    return keys.length ? { after: keys[keys.length - 1] } : null;
  return { [side]: over };
}

// Every drop zone on the page, and the item a drag is carrying.
// `accepted` is set only when a reorder or a zone actually takes the drop.
const zones = new Set();
let carried = null;
// Last pointer seen during the carry, so a cancelled drag can park there.
let pointer = null;

function mark(z) {
  if (z.el !== carried.from)
    z.el.classList.add(z.accepts(carried.key) ? "drop-ok" : "drop-no");
}

// The parts of the page marked .drag-dim, and whether the marks are on.
const dimmed = [];
let focused = false;

function dimOutside(el, keep, path) {
  for (const child of el.children) {
    if (keep.has(child)) continue;
    if (path.has(child)) dimOutside(child, keep, path);
    else {
      child.classList.add("drag-dim");
      dimmed.push(child);
    }
  }
}

// Marks the largest parts of the page that hold nothing kept: a blur on an
// element blurs all inside it, so only those parts can recede.
function focus() {
  unfocus();
  const body = document.body;
  if (!body || !carried) return;
  focused = true;
  body.classList.add("is-dragging");
  const keep = new Set([
    carried.item,
    carried.keep,
    ...body.querySelectorAll("[data-drag-keep]"),
  ]);
  for (const z of zones) if (z.el.classList.contains("drop-ok")) keep.add(z.el);
  const path = new Set();
  for (const el of keep)
    for (let up = el?.parentElement; up && !path.has(up); up = up.parentElement)
      path.add(up);
  if (path.has(body)) dimOutside(body, keep, path);
}

function unfocus() {
  focused = false;
  document.body?.classList.remove("is-dragging");
  for (const el of dimmed.splice(0)) el.classList.remove("drag-dim");
}

function lift() {
  for (const z of zones) mark(z);
  focus();
}

// Waiting for the carry to end: each runs once, after the drop's own handler.
const idle = new Set();

function land() {
  // Only the call that ends the carry reports it. A second land (dragend
  // after the drop, or the document's late drop) must not run the waiters
  // again with an empty result.
  const ended = carried
    ? { key: carried.key, accepted: carried.accepted === true }
    : null;
  const ending = carried !== null;
  carried = null;
  unfocus();
  for (const z of zones) {
    z.el.classList.remove("drop-ok", "drop-no", "drag-over");
    z.clear();
  }
  if (!ending || idle.size === 0) return;
  queueMicrotask(() => {
    if (carried) return;
    const fns = [...idle];
    idle.clear();
    for (const fn of fns) fn(ended);
  });
}

export const carrying = () => carried !== null;

// Runs fn once no item is carried: now (with null), or when the carry ends
// with { key, accepted }. accepted is false when the drag ended without a
// drop this page took.
export function afterCarry(fn) {
  if (carried) idle.add(fn);
  else fn(null);
}

function notePointer(e) {
  const x = e?.clientX;
  const y = e?.clientY;
  if (typeof x !== "number" || typeof y !== "number") return;
  // Firefox reports 0,0 on drag events that are not over the window.
  if (x === 0 && y === 0) return;
  pointer = { x, y };
}

// True when `node` is inside a zone that refuses this card (.drop-no).
function inRefusal(node) {
  for (let el = node; el && el !== document; el = el.parentElement ?? el.parent)
    if (el.classList?.contains?.("drop-no")) return true;
  return false;
}

// A release the browser would treat as a failure flies the drag image back
// to the source. Park the source on the pointer so that flight has no
// distance, then put it back before the next paint.
function park(el) {
  if (!pointer || !el || typeof el.getBoundingClientRect !== "function") return;
  if (typeof el.style?.setProperty !== "function") return;
  const box = el.getBoundingClientRect();
  if (!box.width || !box.height) return;
  const dx = pointer.x - (box.left + box.width / 2);
  const dy = pointer.y - (box.top + box.height / 2);
  if (Math.abs(dx) < 1 && Math.abs(dy) < 1) return;
  el.style.setProperty("transition", "none");
  el.style.setProperty("transform", `translate(${dx}px, ${dy}px)`);
  el.getBoundingClientRect();
  const raf = globalThis.requestAnimationFrame ?? ((fn) => fn());
  raf(() => {
    el.style.setProperty("transform", "");
    el.style.setProperty("transition", "");
  });
}

function quietRelease(effect, el) {
  if (effect !== "none") return;
  park(el);
}

// Outside every zone, treat the release as a handled drop so the browser
// does not play the cancelled-drag fly-back. A refusing zone is left alone
// here: it keeps dropEffect none (no drop cursor) and quietRelease covers
// the flight when the browser still counts that release as none.
function acceptRelease(e) {
  if (!carried) return;
  notePointer(e);
  if (e.defaultPrevented || inRefusal(e.target)) return;
  e.preventDefault();
  if (e.dataTransfer) e.dataTransfer.dropEffect = "move";
}

function onDocDrop(e) {
  if (carried && !e.defaultPrevented) {
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "move";
  }
  // After the zones' own drop handlers, which still need the carry.
  setTimeout(land);
}

// A safety net for a carry whose source missed its own dragend. A drop ends
// it only after the zones' drop handlers have run.
let hooked = false;
function hookDocument() {
  if (hooked) return;
  hooked = true;
  document.addEventListener("dragend", land, true);
  document.addEventListener("drop", onDocDrop, true);
  document.addEventListener("dragenter", acceptRelease);
  document.addEventListener("dragover", acceptRelease);
}

// A zone built mid-drag (a redraw) is marked like the rest, and the blur
// is laid again once the redraw's zones are all in.
let refocus = false;
function addZone(zone) {
  zones.add(zone);
  if (carried) mark(zone);
  if (focused && !refocus) {
    refocus = true;
    queueMicrotask(() => {
      refocus = false;
      if (focused) focus();
    });
  }
  return () => zones.delete(zone);
}

function listen(el, on) {
  for (const [name, fn] of Object.entries(on)) el.addEventListener(name, fn);
  return () => {
    for (const [name, fn] of Object.entries(on))
      el.removeEventListener(name, fn);
  };
}

// A drop of the carried item itself, not of text or files dragged in later.
const ours = (e) => e.dataTransfer.getData("text/plain") === carried.key;

// Over a zone: a refused item shows no drop, an accepted one may land.
function refuse(e, accepts) {
  if (!accepts(carried.key)) {
    e.dataTransfer.dropEffect = "none";
    return true;
  }
  e.preventDefault();
  e.dataTransfer.dropEffect = "move";
  return false;
}

// A plain element that takes carried items: onDrop(key).
export function enableDropZone(el, { accepts, onDrop }) {
  const clear = () => {};
  const unzone = addZone({ el, accepts, clear });
  const unlisten = listen(el, {
    dragover(e) {
      if (!carried) return;
      notePointer(e);
      if (refuse(e, accepts)) return;
      el.classList.add("drag-over");
    },
    dragleave(e) {
      if (!el.contains(e.relatedTarget)) el.classList.remove("drag-over");
    },
    drop(e) {
      if (!carried || !accepts(carried.key) || !ours(e)) return;
      e.preventDefault();
      const { key } = carried;
      carried.accepted = true;
      land();
      onDrop(key);
    },
  });
  return () => {
    unzone();
    unlisten();
  };
}

// Alt+arrow keys: a step within the list, or a carry to the list beside it.
const STEPS = { ArrowUp: -1, ArrowDown: 1 };
const CROSSES = { ArrowLeft: -1, ArrowRight: 1 };

function sideOf(item, clientY) {
  const box = item.getBoundingClientRect();
  return clientY < box.top + box.height / 2 ? "before" : "after";
}

function makeSlot(height) {
  const slot = document.createElement("li");
  slot.className = "drop-slot";
  slot.setAttribute("aria-hidden", "true");
  slot.style.setProperty("--slot-height", `${height}px`);
  return slot;
}

// While dragging: the source fades, a slot the source's height marks where it
// would land (only when that changes the order), and the list is highlighted.
// `zone` (default the list) is the element that takes carried items, such as
// the column around a list that is hidden while empty.
export function enableReorder(
  listEl,
  { onMove, accepts = () => false, onDrop, onCross, zone = listEl },
) {
  let dragKey = null;
  let pending = null;
  let slot = null;
  // A carried item's slot and target in this list.
  let inSlot = null;
  let inPending = null;

  const keys = () =>
    [...listEl.querySelectorAll(":scope > [data-key]")].map(
      (el) => el.dataset.key,
    );
  const itemOf = (node) => {
    const item = node instanceof Element ? node.closest("[data-key]") : null;
    return item && item.parentElement === listEl ? item : null;
  };
  // The item under the pointer, else (gaps, empty space) the nearest by midpoint.
  const hit = (node, clientY) => {
    const item = itemOf(node);
    if (item) return [item, sideOf(item, clientY)];
    const items = [...listEl.querySelectorAll(":scope > [data-key]")];
    const next = items.find((el) => sideOf(el, clientY) === "before");
    return next ? [next, "before"] : [null, null];
  };
  const source = () =>
    dragKey && listEl.querySelector(`:scope > [data-key="${dragKey}"]`);
  const unslot = () => {
    slot?.remove();
    pending = null;
  };
  const reset = () => {
    unslot();
    listEl.classList.remove("drag-over");
    const item = source();
    item?.classList.remove("lifting", "dragging");
    slot = null;
    dragKey = null;
    land();
  };
  const unslotIn = () => {
    inSlot?.remove();
    inSlot = null;
    inPending = null;
    listEl.classList.remove("drag-over");
  };
  const unzone = addZone({ el: zone, accepts, clear: unslotIn });
  // Over this list, a carried item from another one: a slot where it accepts.
  const foreign = () => carried && !dragKey;
  const move = (key, target, button = null) => {
    if (target) onMove(key, target, button);
  };

  const on = {
    dragstart(e) {
      const item = itemOf(e.target);
      if (!item) return;
      const key = item.dataset.key;
      const height = item.getBoundingClientRect().height;
      dragKey = key;
      e.dataTransfer.effectAllowed = "move";
      e.dataTransfer.setData("text/plain", key);
      // Firefox animates a cancelled drag back unless told not to. Other
      // browsers are handled by acceptRelease and quietRelease.
      if ("mozShowFailAnimation" in e.dataTransfer)
        e.dataTransfer.mozShowFailAnimation = false;
      slot = makeSlot(height);
      pointer = null;
      notePointer(e);
      carried = {
        key,
        height,
        from: zone,
        accepted: false,
        item,
        keep: onMove ? zone : null,
      };
      hookDocument();
      // The browser snapshots the drag image after this handler: lifted look
      // for the image, faded look for the source left behind. Zones are marked
      // then too, so no layout shifts under the drag as it starts.
      item.classList.add("lifting");
      requestAnimationFrame(() => {
        item.classList.remove("lifting");
        if (dragKey !== key) return;
        item.classList.add("dragging");
        lift();
      });
    },
    dragover(e) {
      notePointer(e);
      if (!dragKey || !onMove) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = "move";
      listEl.classList.add("drag-over");
      if (e.target === slot) return;
      const [item, side] = hit(e.target, e.clientY);
      const target = dropTarget(
        keys(),
        dragKey,
        item?.dataset.key ?? null,
        side,
      );
      if (!target) return unslot();
      pending = target;
      if (!item) listEl.append(slot);
      else if (side === "before") item.before(slot);
      else item.after(slot);
    },
    dragleave(e) {
      if (dragKey && !listEl.contains(e.relatedTarget)) {
        unslot();
        listEl.classList.remove("drag-over");
      }
    },
    drop(e) {
      if (!dragKey) return;
      e.preventDefault();
      const key = dragKey;
      const target = pending;
      if (target && carried) carried.accepted = true;
      reset();
      move(key, target);
    },
    dragend(e) {
      const el = source();
      const effect = e.dataTransfer?.dropEffect;
      reset();
      quietRelease(effect, el);
    },
    keydown(e) {
      if (!onMove || !e.altKey) return;
      const step = STEPS[e.key];
      const cross = CROSSES[e.key];
      if (!step && !(cross && onCross)) return;
      const item = itemOf(e.target);
      if (!item) return;
      e.preventDefault();
      const key = item.dataset.key;
      if (step) move(key, stepTarget(keys(), key, step));
      else onCross(key, cross);
    },
    click(e) {
      const button =
        e.target instanceof Element ? e.target.closest("[data-move]") : null;
      const item = button && itemOf(button);
      if (!item || button.disabled || !onMove) return;
      const key = item.dataset.key;
      const dir = button.dataset.move === "up" ? -1 : 1;
      move(key, stepTarget(keys(), key, dir), button);
    },
  };

  const into = {
    dragover(e) {
      if (!foreign()) return;
      notePointer(e);
      if (refuse(e, accepts)) return;
      listEl.classList.add("drag-over");
      inSlot ??= makeSlot(carried.height);
      if (e.target === inSlot) return;
      const [item, side] = hit(e.target, e.clientY);
      inPending = slotTarget(keys(), item?.dataset.key ?? null, side);
      if (!item) listEl.append(inSlot);
      else if (side === "before") item.before(inSlot);
      else item.after(inSlot);
    },
    dragleave(e) {
      if (foreign() && !zone.contains(e.relatedTarget)) unslotIn();
    },
    drop(e) {
      if (!foreign() || !accepts(carried.key) || !ours(e)) return;
      e.preventDefault();
      const { key } = carried;
      const target = inPending;
      carried.accepted = true;
      land();
      onDrop(key, target);
    },
  };

  const unlisten = [listen(listEl, on), listen(zone, into)];
  // Detached mid-drag (a redraw): the source still gets dragend, which then
  // ends the carry, so no stale item lands on a later drag.
  return () => {
    const item = dragKey && source();
    item?.addEventListener("dragend", land, { once: true });
    unzone();
    for (const fn of unlisten) fn();
  };
}

// A list whose items can be carried to drop zones but not reordered.
export const enableDrag = (listEl) => enableReorder(listEl, { onMove: null });
