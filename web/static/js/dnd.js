// Reorder the [data-key] items of one list: native drag-and-drop, Alt+↑/↓ on a
// focused item, and [data-move="up"|"down"] buttons inside an item.
// onMove(key, {before}|{after}, button) — button is the [data-move] clicked, else null.
//
// A drag may also carry an item out of its list onto another drop zone: a list
// (enableReorder with `accepts`) or a plain element (enableDropZone). A zone
// takes the drop only when accepts(key) is true; while a drag runs every other
// zone is marked .drop-ok or .drop-no, and a refusing zone never cancels
// dragover, so the browser shows no drop. A list that accepts shows the same
// slot as a reorder and calls onDrop(key, {before}|{after}|null), null when it
// has no items. Without `accepts` a list refuses every carried item, and a drag
// inside one list reorders exactly as before.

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
const zones = new Set();
let carried = null;

function mark(z) {
  if (z.el !== carried.from)
    z.el.classList.add(z.accepts(carried.key) ? "drop-ok" : "drop-no");
}

function lift() {
  for (const z of zones) mark(z);
}

// Waiting for the carry to end: each runs once, after the drop's own handler.
const idle = new Set();

function land() {
  carried = null;
  for (const z of zones) {
    z.el.classList.remove("drop-ok", "drop-no", "drag-over");
    z.clear();
  }
  if (idle.size === 0) return;
  queueMicrotask(() => {
    if (carried) return;
    const fns = [...idle];
    idle.clear();
    for (const fn of fns) fn();
  });
}

export const carrying = () => carried !== null;

// Runs fn once no item is carried: now, or when the carry ends.
export function afterCarry(fn) {
  if (carried) idle.add(fn);
  else fn();
}

// A safety net for a carry whose source missed its own dragend. A drop ends
// it only after the zones' drop handlers have run.
let hooked = false;
function hookDocument() {
  if (hooked) return;
  hooked = true;
  document.addEventListener("dragend", land, true);
  document.addEventListener("drop", () => setTimeout(land), true);
}

// A zone built mid-drag (a redraw) is marked like the rest.
function addZone(zone) {
  zones.add(zone);
  if (carried) mark(zone);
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
      land();
      onDrop(key);
    },
  });
  return () => {
    unzone();
    unlisten();
  };
}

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
  { onMove, accepts = () => false, onDrop, zone = listEl },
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
      slot = makeSlot(height);
      carried = { key, height, from: zone };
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
      reset();
      move(key, target);
    },
    dragend() {
      reset();
    },
    keydown(e) {
      if (!onMove) return;
      if (!e.altKey || (e.key !== "ArrowUp" && e.key !== "ArrowDown")) return;
      const item = itemOf(e.target);
      if (!item) return;
      e.preventDefault();
      const key = item.dataset.key;
      move(key, stepTarget(keys(), key, e.key === "ArrowUp" ? -1 : 1));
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
