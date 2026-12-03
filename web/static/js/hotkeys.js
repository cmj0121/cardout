// The board's keyboard shortcuts. Each one is defined once, here or by the
// view that owns it through register(): the keydown handler and the `?`
// guide both read this registry, so the guide lists exactly what works.
import { clear, h, iconAction, modalFocus } from "./dom.js";
import { t } from "./i18n.js";

// How long, in ms, the second key of a chord such as `g b` may wait.
export const CHORD_MS = 1000;

// keys: one key, or a chord as space-separated keys ("g b").
// scope: "global", or the route names it works on.
// label: the i18n key the guide shows. run(env) does it; env is what
// createHotkeys was given.
export const HOTKEYS = [
  { keys: "?", scope: "global", label: "keys.help", run: (env) => env.help() },
  {
    keys: "/",
    scope: ["board"],
    label: "keys.search",
    run: (env) => env.doc.querySelector(".board-search-input")?.focus(),
  },
  {
    keys: "n",
    scope: ["board", "status", "settings"],
    label: "keys.create",
    run: (env) => env.create(),
  },
  ...[
    ["b", "board", "keys.goBoard"],
    ["o", "overview", "keys.goOverview"],
    ["s", "settings", "keys.goSettings"],
    ["x", "blocked", "keys.goBlocked"],
    ["l", "closed", "keys.goClosed"],
  ].map(([key, view, label]) => ({
    keys: `g ${key}`,
    scope: "global",
    label,
    run: (env) => env.go(env.href(view)),
  })),
];

const registry = [...HOTKEYS];

// Adds `def` to the registry → a function that takes it out again.
export function register(def) {
  registry.push(def);
  return () => {
    const at = registry.indexOf(def);
    if (at !== -1) registry.splice(at, 1);
  };
}

// The hotkeys that work on route `name`, in registry order.
export const available = (name) =>
  registry.filter((d) => d.scope === "global" || d.scope.includes(name));

const EDITABLE =
  'input, textarea, select, [contenteditable]:not([contenteditable="false"])';
const OPEN_MENU = '[aria-haspopup="menu"][aria-expanded="true"]';
const MODIFIERS = new Set(["Shift", "Control", "Alt", "Meta", "CapsLock"]);

// Whether a keydown belongs to something else: a handler that already took
// it, an IME composing, a shortcut with a modifier, typing in a field, an
// open menu, or an open dialog other than the card modal (#dialog, #guide).
export function blocked(e, doc) {
  if (e.defaultPrevented || e.isComposing || e.keyCode === 229) return true;
  if (e.altKey || e.ctrlKey || e.metaKey) return true;
  const target = e.target;
  if (target?.isContentEditable || target?.closest?.(EDITABLE)) return true;
  if (doc.querySelector(OPEN_MENU)) return true;
  return [...doc.querySelectorAll("dialog[open]")].some(
    (d) => !d.classList.contains("card-modal"),
  );
}

// Listens for hotkeys on `doc` (bubble phase, so a focused control's own
// keydown comes first). route() → the route name on screen, or null while
// no hotkey applies (signed out). Escape is left to the dialogs and menus,
// which close only the topmost.
// → { onKeydown, stop() }.
export function createHotkeys({
  doc = globalThis.document,
  route,
  env,
  now = Date.now,
  chordMs = CHORD_MS,
}) {
  let lead = null;
  let at = 0;

  function onKeydown(e) {
    if (MODIFIERS.has(e.key)) return;
    const chord = lead !== null && now() - at <= chordMs ? lead : null;
    lead = null;
    const name = route();
    if (name == null || blocked(e, doc)) return;
    const live = available(name);
    const hit =
      (chord && live.find((d) => d.keys === `${chord} ${e.key}`)) ||
      live.find((d) => d.keys === e.key);
    if (hit) {
      e.preventDefault();
      hit.run({ ...env, doc });
      return;
    }
    if (!chord && live.some((d) => d.keys.startsWith(`${e.key} `))) {
      e.preventDefault();
      lead = e.key;
      at = now();
    }
  }

  doc.addEventListener("keydown", onKeydown);
  return {
    onKeydown,
    stop: () => doc.removeEventListener("keydown", onKeydown),
  };
}

const escaping = new WeakSet();

// Fills `dialog` (<dialog id="guide">) with the hotkeys of route `name` and
// opens it; focus goes back to `opener` once it closes. Escape closes only
// the guide, never a card modal under it.
export function openGuide(
  dialog,
  { route: name, opener = dialog.ownerDocument?.activeElement } = {},
) {
  if (dialog.open) return;
  clear(dialog);
  dialog.setAttribute("aria-labelledby", "guide-title");
  dialog.append(
    h("h2", { class: "dialog-title", id: "guide-title" }, t("keys.title")),
    h(
      "dl",
      { class: "guide-keys" },
      available(name).map((d) =>
        h(
          "div",
          { class: "guide-row" },
          h(
            "dt",
            {},
            d.keys.split(" ").map((k) => h("kbd", {}, k)),
          ),
          h("dd", {}, t(d.label)),
        ),
      ),
    ),
    h(
      "div",
      { class: "dialog-actions" },
      iconAction("button", {
        name: "close",
        label: t("common.close"),
        className: "guide-close",
        onClick: () => dialog.close(),
      }),
    ),
  );
  if (!escaping.has(dialog)) {
    escaping.add(dialog);
    dialog.addEventListener("keydown", (e) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopPropagation();
      dialog.close();
    });
  }
  modalFocus(dialog, { opener });
  dialog.showModal();
}
