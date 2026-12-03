// The one overflow menu: the WAI-ARIA menu button pattern on a popover.
// The trigger carries aria-haspopup/aria-expanded; its items take
// role=menuitem and roving focus (arrows, Home, End). Esc and picking an item
// close it with focus back on the trigger; Tab out of it closes it too. Text
// that is not an item (an account's name, a language picker) goes in head or
// foot, outside role=menu.
import { h, icon, tip } from "./dom.js";

const ITEM = "[role=menuitem]";
const CONTROL = "a[href], button, input, select, textarea";
const STEP = { ArrowDown: 1, ArrowUp: -1 };

let serial = 0;

// The panel hangs below its trigger, or above when there is no room below,
// right-aligned to it and kept on screen.
export function placeMenu(button, panel, view = globalThis.window) {
  const box = button.getBoundingClientRect();
  const height = panel.offsetHeight;
  const below = box.bottom + 4 + height <= view.innerHeight;
  const top = below ? box.bottom + 4 : Math.max(8, box.top - 4 - height);
  const left = Math.max(8, box.right - panel.offsetWidth);
  panel.style.setProperty("top", `${top}px`);
  panel.style.setProperty("left", `${left}px`);
}

// → { el, button, panel, setItems(items), open(at), close(restore), isOpen() }.
// label names the trigger (and the item list, unless listLabel does); with no
// content the trigger is the icon `icon` with label as its tip. className
// goes on the wrapper, buttonClass on the trigger, panelClass on the panel.
export function menu({
  label,
  listLabel = label,
  tip: text = label,
  icon: name = "more",
  content = null,
  className = "",
  buttonClass = "",
  panelClass = "",
  id = `menu-${++serial}`,
  items = [],
  head = [],
  foot = [],
}) {
  let shown = false;
  let armed = false;
  let current = [];
  const saved = new Map();
  const button = h(
    "button",
    {
      type: "button",
      class: ["menu-button", content ? "" : "icon-button", buttonClass]
        .filter(Boolean)
        .join(" "),
      "aria-label": label,
      "aria-haspopup": "menu",
      "aria-expanded": "false",
      "aria-controls": id,
      // A press on the trigger light-dismisses an open panel before its
      // click: that click must not open it again.
      onPointerdown: () => (armed = shown),
      onClick: () => {
        if (shown || armed) close(true);
        else open(0);
        armed = false;
      },
      onKeydown: (e) => {
        const at = { ArrowDown: 0, ArrowUp: -1 }[e.key];
        if (at === undefined) return;
        e.preventDefault();
        open(at);
      },
    },
    content ?? [icon(name), tip(text, { "aria-hidden": "true" })],
  );
  const list = h("div", {
    class: "menu-list",
    role: "menu",
    "aria-label": listLabel,
  });
  const panel = h(
    "div",
    {
      class: panelClass ? `menu-panel ${panelClass}` : "menu-panel",
      id,
      popover: "auto",
      onKeydown,
      onClick: (e) => {
        if (e.target?.closest?.(ITEM) && list.contains(e.target)) close(true);
      },
      onFocusout: (e) => {
        const to = e.relatedTarget;
        if (shown && to && !panel.contains(to) && to !== button) close(false);
      },
      onToggle: (e) => sync(e.newState === "open"),
    },
    head,
    list,
    foot,
  );
  const el = h(
    "span",
    { class: className ? `menu ${className}` : "menu" },
    button,
    panel,
  );

  const enabled = () => current.filter((n) => !n.disabled);
  const focused = () => panel.contains(document.activeElement);

  function onKeydown(e) {
    if (e.key === "Escape") {
      e.preventDefault();
      close(true);
      return;
    }
    if (!list.contains(e.target)) return;
    const live = enabled();
    const at = live.indexOf(document.activeElement);
    if (STEP[e.key]) {
      e.preventDefault();
      live[(at + STEP[e.key] + live.length) % live.length]?.focus();
    } else if (e.key === "Home" || e.key === "End") {
      e.preventDefault();
      live[e.key === "Home" ? 0 : live.length - 1]?.focus();
    }
  }

  // The whole document scrolls under a placed panel, so a scroll closes it.
  function onScroll(e) {
    if (!panel.isConnected)
      document.removeEventListener("scroll", onScroll, true);
    else if (!panel.contains(e.target)) close(false);
  }

  function sync(open) {
    if (open === shown) return;
    shown = open;
    button.setAttribute("aria-expanded", String(open));
    if (open) {
      placeMenu(button, panel);
      document.addEventListener("scroll", onScroll, true);
    } else {
      document.removeEventListener("scroll", onScroll, true);
      if (focused()) button.focus();
    }
  }

  // at: the index of the item to focus, -1 for the last.
  // With no items (an account menu signed out) focus goes to the first
  // control in head or foot.
  function open(at = 0) {
    const first = enabled().at(at) ?? panel.querySelector(CONTROL);
    if (!first) return;
    if (!shown) panel.showPopover?.();
    sync(true);
    first.focus();
  }

  // restore: focus goes back to the trigger when it was in the menu, or
  // nowhere (a picked item that took itself out of the page).
  function close(restore) {
    if (!shown) return;
    const body = document.activeElement === document.body;
    if (restore && (focused() || body)) button.focus();
    panel.hidePopover?.();
    sync(false);
  }

  // Items moved out of the menu (back to a toolbar) get their own role and
  // tabindex back.
  function setItems(next) {
    const had = current.length > 0 && focused();
    for (const n of current)
      if (!next.includes(n)) {
        const own = saved.get(n);
        saved.delete(n);
        for (const [k, v] of Object.entries(own))
          if (v == null) n.removeAttribute(k);
          else n.setAttribute(k, v);
      }
    for (const n of next) {
      if (!saved.has(n))
        saved.set(n, {
          role: n.getAttribute("role"),
          tabindex: n.getAttribute("tabindex"),
        });
      n.setAttribute("role", "menuitem");
      n.setAttribute("tabindex", "-1");
    }
    current = [...next];
    list.replaceChildren(...current);
    if (had && !focused()) button.focus();
    if (!current.length) close(false);
  }

  setItems(items);
  return {
    el,
    button,
    panel,
    setItems,
    open,
    close,
    isOpen: () => shown,
  };
}
