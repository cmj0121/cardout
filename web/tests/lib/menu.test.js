// Tests for menu.js: the overflow menu's roles, roving focus, open and close,
// on the fake DOM.
import { afterEach, beforeEach, test } from "node:test";
import assert from "node:assert/strict";

import { installDom } from "../support/fake-dom.js";
import { h } from "../../static/js/lib/dom.js";
import { menu, placeMenu } from "../../static/js/lib/menu.js";

let dom;
beforeEach(() => (dom = installDom()));
afterEach(() => dom.uninstall());

const key = (el, k) => {
  const e = { type: "keydown", key: k };
  el.dispatchEvent(e);
  return e;
};
const active = () => dom.doc.activeElement;

// A menu on the page with three items (the middle one disabled when asked),
// and a field after it that Tab reaches.
function setup({ disabled = false, ...opts } = {}) {
  const picked = [];
  const items = ["one", "two", "three"].map((name, i) =>
    h("button", { type: "button", onClick: () => picked.push(name) }, name),
  );
  items[1].disabled = disabled;
  const m = menu({ label: "More actions", items, ...opts });
  const after = h("input", {});
  dom.doc.body.append(m.el, after);
  return { m, items, picked, after };
}

test("the trigger, list and items carry the menu button roles", () => {
  const { m, items } = setup({ id: "more" });
  assert.equal(m.button.tag, "button");
  assert.equal(m.button.attrs["aria-label"], "More actions");
  assert.equal(m.button.attrs["aria-haspopup"], "menu");
  assert.equal(m.button.attrs["aria-expanded"], "false");
  assert.equal(m.button.attrs["aria-controls"], "more");
  assert.equal(m.panel.id, "more");
  assert.equal(m.panel.attrs.popover, "auto");
  const list = m.panel.querySelector("[role=menu]");
  assert.equal(list.attrs["aria-label"], "More actions");
  for (const item of items) {
    assert.equal(item.attrs.role, "menuitem");
    assert.equal(item.attrs.tabindex, "-1");
    assert.equal(item.parent, list);
  }
  assert.match(m.button.className, /\bicon-button\b/);
  assert.equal(m.button.children.at(-1).className, "tip");
});

test("ArrowDown opens on the first item, ArrowUp on the last", () => {
  const { m, items } = setup();
  const e = key(m.button, "ArrowDown");
  assert.equal(e.defaultPrevented, true);
  assert.equal(m.isOpen(), true);
  assert.equal(m.button.attrs["aria-expanded"], "true");
  assert.equal(active(), items[0]);
  key(active(), "Escape");
  key(m.button, "ArrowUp");
  assert.equal(active(), items[2]);
  assert.equal(key(m.button, "a").defaultPrevented, undefined);
});

test("Enter or Space on the trigger (its click) opens and closes the menu", () => {
  const { m, items } = setup();
  m.button.focus();
  m.button.click();
  assert.equal(m.isOpen(), true);
  assert.equal(active(), items[0]);
  m.button.click();
  assert.equal(m.isOpen(), false);
  assert.equal(active(), m.button);
});

test("arrows wrap over the enabled items; Home and End go to the ends", () => {
  const { m, items } = setup({ disabled: true });
  m.open();
  assert.equal(key(active(), "ArrowDown").defaultPrevented, true);
  assert.equal(active(), items[2], "the disabled item is skipped");
  key(active(), "ArrowDown");
  assert.equal(active(), items[0], "past the last comes the first");
  key(active(), "ArrowUp");
  assert.equal(active(), items[2]);
  key(active(), "Home");
  assert.equal(active(), items[0]);
  key(active(), "End");
  assert.equal(active(), items[2]);
});

test("Escape closes the menu and puts focus back on the trigger", () => {
  const { m } = setup();
  const hidden = [];
  m.panel.showPopover = () => hidden.push("show");
  m.panel.hidePopover = () => hidden.push("hide");
  key(m.button, "ArrowDown");
  const e = key(active(), "Escape");
  assert.equal(e.defaultPrevented, true);
  assert.equal(m.isOpen(), false);
  assert.equal(m.button.attrs["aria-expanded"], "false");
  assert.equal(active(), m.button);
  assert.deepEqual(hidden, ["show", "hide"]);
});

test("picking an item runs it, closes the menu and refocuses the trigger", () => {
  const { m, items, picked } = setup();
  key(m.button, "ArrowDown");
  key(active(), "ArrowDown");
  active().click();
  assert.deepEqual(picked, ["two"]);
  assert.equal(m.isOpen(), false);
  assert.equal(active(), m.button);
  assert.equal(items[1].attrs.role, "menuitem");
});

test("an item that moves focus away (a dialog) keeps it there", () => {
  const { m, items, after } = setup();
  items[0].addEventListener("click", () => after.focus());
  m.open();
  items[0].click();
  assert.equal(m.isOpen(), false);
  assert.equal(active(), after);
});

test("Tab out of the menu closes it and leaves focus where Tab put it", () => {
  const foot = h("select", {});
  const { m, items, after } = setup({ foot: [foot] });
  m.open();
  after.focus();
  items[0].dispatchEvent({ type: "focusout", relatedTarget: foot });
  assert.equal(m.isOpen(), true, "Tab to a control in the menu keeps it open");
  foot.dispatchEvent({ type: "focusout", relatedTarget: m.button });
  assert.equal(m.isOpen(), true, "Shift+Tab back to the trigger keeps it");
  foot.dispatchEvent({ type: "focusout", relatedTarget: null });
  assert.equal(m.isOpen(), true, "focus leaving the window keeps it");
  foot.dispatchEvent({ type: "focusout", relatedTarget: after });
  assert.equal(m.isOpen(), false);
  assert.equal(active(), after);
});

test("a redraw of the items while one has focus gives focus to the trigger", () => {
  const { m, items } = setup();
  m.open(-1);
  assert.equal(active(), items[2]);
  const fresh = h("button", { type: "button" }, "fresh");
  m.setItems([items[0], fresh]);
  assert.equal(active(), m.button);
  assert.equal(fresh.attrs.role, "menuitem");
  m.setItems([]);
  assert.equal(m.isOpen(), false);
});

test("items moved out of the menu get their own role and tabindex back", () => {
  const badge = h("span", { role: "img", tabindex: "0" });
  const link = h("a", { href: "#/board" });
  const m = menu({ label: "More", items: [badge, link] });
  assert.equal(badge.attrs.role, "menuitem");
  m.setItems([link]);
  assert.equal(badge.attrs.role, "img");
  assert.equal(badge.attrs.tabindex, "0");
  m.setItems([]);
  assert.equal(link.attrs.role, undefined);
  assert.equal(link.attrs.tabindex, undefined);
});

test("a light dismiss closes the menu and returns focus held inside it", () => {
  const { m, items } = setup();
  m.open();
  m.panel.dispatchEvent({ type: "toggle", newState: "closed" });
  assert.equal(m.button.attrs["aria-expanded"], "false");
  assert.equal(active(), m.button);
  m.panel.dispatchEvent({ type: "toggle", newState: "open" });
  assert.equal(m.isOpen(), true);
  m.panel.dispatchEvent({ type: "toggle", newState: "open" });
  items[0].focus();
  m.close(false);
  assert.equal(active(), m.button, "focus never stays in a closed menu");
});

test("a press on the open trigger closes it without opening it again", () => {
  const { m } = setup();
  m.open();
  m.button.dispatchEvent({ type: "pointerdown" });
  m.panel.dispatchEvent({ type: "toggle", newState: "closed" });
  m.button.click();
  assert.equal(m.isOpen(), false);
  m.button.dispatchEvent({ type: "pointerdown" });
  m.button.click();
  assert.equal(m.isOpen(), true);
});

test("a menu with no items opens on the first control in head or foot", () => {
  const select = h("select", {});
  const m = menu({
    label: "Menu",
    head: h("p", {}, "who"),
    foot: [h("label", {}, select)],
    content: [h("span", {}, "me")],
    className: "account-menu",
    buttonClass: "menu-toggle",
    panelClass: "menu-items",
  });
  dom.doc.body.append(m.el);
  assert.equal(m.el.className, "menu account-menu");
  assert.equal(m.button.className, "menu-button menu-toggle");
  assert.equal(m.panel.className, "menu-panel menu-items");
  m.button.click();
  assert.equal(active(), select);
  const empty = menu({ label: "None" });
  empty.open();
  assert.equal(empty.isOpen(), false, "nothing to show stays closed");
});

test("a scroll outside the open menu closes it", () => {
  const { m } = setup();
  m.open();
  const scroll = (target) =>
    dom.doc.listeners.scroll?.forEach((fn) => fn({ target }));
  scroll(m.panel);
  assert.equal(m.isOpen(), true);
  scroll(dom.doc.body);
  assert.equal(m.isOpen(), false);
  assert.equal(dom.doc.listeners.scroll.length, 0);
  m.open();
  m.el.remove();
  scroll(dom.doc.body);
  assert.equal(dom.doc.listeners.scroll.length, 0);
});

test("placeMenu hangs the panel below its trigger, or above without room", () => {
  const button = h("button", {});
  const panel = h("div", {});
  panel.offsetHeight = 100;
  panel.offsetWidth = 150;
  button.getBoundingClientRect = () => ({ top: 50, bottom: 80, right: 400 });
  placeMenu(button, panel, { innerHeight: 800 });
  assert.equal(panel.style.top, "84px");
  assert.equal(panel.style.left, "250px");
  button.getBoundingClientRect = () => ({ top: 750, bottom: 780, right: 60 });
  placeMenu(button, panel, { innerHeight: 800 });
  assert.equal(panel.style.top, "646px");
  assert.equal(panel.style.left, "8px", "kept on screen");
});
