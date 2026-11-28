// Reorder the [data-key] items of one list: native drag-and-drop, Alt+↑/↓ on a
// focused item, and [data-move="up"|"down"] buttons inside an item.
// onMove(key, {before}|{after}, button) — button is the [data-move] clicked, else null.
// Drags never leave their list, so a card cannot change status this way.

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

function sideOf(item, clientY) {
  const box = item.getBoundingClientRect();
  return clientY < box.top + box.height / 2 ? "before" : "after";
}

// While dragging: the source fades, a slot the source's height marks where it
// would land (only when that changes the order), and the list is highlighted.
export function enableReorder(listEl, { onMove }) {
  let dragKey = null;
  let pending = null;
  let slot = null;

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
  };
  const move = (key, target, button = null) => {
    if (target) onMove(key, target, button);
  };

  const on = {
    dragstart(e) {
      const item = itemOf(e.target);
      if (!item) return;
      dragKey = item.dataset.key;
      e.dataTransfer.effectAllowed = "move";
      e.dataTransfer.setData("text/plain", dragKey);
      slot = document.createElement("li");
      slot.className = "drop-slot";
      slot.setAttribute("aria-hidden", "true");
      slot.style.setProperty(
        "--slot-height",
        `${item.getBoundingClientRect().height}px`,
      );
      // The browser snapshots the drag image after this handler: lifted look
      // for the image, faded look for the source left behind.
      item.classList.add("lifting");
      requestAnimationFrame(() => {
        item.classList.remove("lifting");
        if (dragKey) item.classList.add("dragging");
      });
    },
    dragover(e) {
      if (!dragKey) return;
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
      if (!listEl.contains(e.relatedTarget)) {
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
      if (!item || button.disabled) return;
      const key = item.dataset.key;
      const dir = button.dataset.move === "up" ? -1 : 1;
      move(key, stepTarget(keys(), key, dir), button);
    },
  };

  for (const [name, fn] of Object.entries(on))
    listEl.addEventListener(name, fn);
  return () => {
    for (const [name, fn] of Object.entries(on))
      listEl.removeEventListener(name, fn);
  };
}
