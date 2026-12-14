// Tests for views/language.js: the language picker and its labelled field.
import { afterEach, before, test } from "node:test";
import assert from "node:assert/strict";

import { setLocale } from "../../static/js/lib/i18n.js";
import {
  languageField,
  languageSelect,
} from "../../static/js/views/language.js";

class FakeNode {
  constructor(tag) {
    Object.assign(this, { tag, attrs: {}, children: [], listeners: {} });
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text).join("");
  }
}

before(() => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
  };
});

afterEach(() => setLocale("en"));

test("the picker lists every locale in its own language, the current one selected", () => {
  setLocale("zh-TW");
  const select = languageSelect();
  assert.equal(select.attrs.name, "locale");
  const options = select.children.map((o) => [
    o.attrs.value,
    o.attrs.lang,
    o.textContent,
    "selected" in o.attrs,
  ]);
  assert.deepEqual(options, [
    ["en", "en", "English", false],
    ["zh-TW", "zh-TW", "繁體中文", true],
  ]);
});

test("picking a language hands it to choose", () => {
  const picked = [];
  const select = languageSelect({}, (l) => picked.push(l));
  select.listeners.change({ target: { value: "zh-TW" } });
  assert.deepEqual(picked, ["zh-TW"]);
});

test("the field labels the picker in the current language", () => {
  assert.equal(languageField("x").children[0].textContent, "Language");
  setLocale("zh-TW");
  const field = languageField("x");
  assert.equal(field.children[0].textContent, "語言");
  assert.equal(field.children[1].attrs.id, "x");
});
