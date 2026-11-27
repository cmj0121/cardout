// Reorder the [data-key] items of one list: native drag-and-drop, Alt+↑/↓ on a
// focused item, and [data-move="up"|"down"] buttons inside an item.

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

export function enableReorder(listEl, { onMove }) {
  let dragKey = null;
  let marked = null;

  const keys = () =>
    [...listEl.querySelectorAll(":scope > [data-key]")].map(
      (el) => el.dataset.key,
    );
  const itemOf = (node) => {
    const item = node instanceof Element ? node.closest("[data-key]") : null;
    return item && item.parentElement === listEl ? item : null;
  };
  const unmark = () => {
    marked?.classList.remove("drop-before", "drop-after");
    listEl.classList.remove("drop-end");
    marked = null;
  };
  const move = (key, target) => {
    if (target) onMove(key, target);
  };

  const on = {
    dragstart(e) {
      const item = itemOf(e.target);
      if (!item) return;
      dragKey = item.dataset.key;
      e.dataTransfer.effectAllowed = "move";
      e.dataTransfer.setData("text/plain", dragKey);
      item.classList.add("dragging");
    },
    dragover(e) {
      if (!dragKey) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = "move";
      const item = itemOf(e.target);
      unmark();
      if (!item) listEl.classList.add("drop-end");
      else if (item.dataset.key !== dragKey) {
        marked = item;
        item.classList.add(`drop-${sideOf(item, e.clientY)}`);
      }
    },
    dragleave(e) {
      if (!listEl.contains(e.relatedTarget)) unmark();
    },
    drop(e) {
      if (!dragKey) return;
      e.preventDefault();
      const item = itemOf(e.target);
      const target = dropTarget(
        keys(),
        dragKey,
        item?.dataset.key ?? null,
        item ? sideOf(item, e.clientY) : null,
      );
      unmark();
      move(dragKey, target);
    },
    dragend() {
      unmark();
      listEl.querySelector(".dragging")?.classList.remove("dragging");
      dragKey = null;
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
      if (!item) return;
      const key = item.dataset.key;
      move(key, stepTarget(keys(), key, button.dataset.move === "up" ? -1 : 1));
    },
  };

  for (const [name, fn] of Object.entries(on))
    listEl.addEventListener(name, fn);
  return () => {
    for (const [name, fn] of Object.entries(on))
      listEl.removeEventListener(name, fn);
  };
}
