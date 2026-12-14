// Tests for i18n.js: the locales hold the same keys, and lookups, plurals,
// lists and switching language work in each.
import { afterEach, test } from "node:test";
import assert from "node:assert/strict";

import {
  DEFAULT_LOCALE,
  LOCALES,
  LOCALE_KEY,
  detectLocale,
  formatDate,
  getLocale,
  initLocale,
  labelTable,
  listText,
  onLocaleChange,
  setLocale,
  t,
  tn,
} from "../../static/js/lib/i18n.js";
import en from "../../static/js/locales/en.js";
import zhTW from "../../static/js/locales/zh-TW.js";

// A Storage stand-in; `broken` throws as a blocked localStorage does.
function storage(initial = {}, { broken = false } = {}) {
  const data = { ...initial };
  return {
    data,
    getItem(k) {
      if (broken) throw new Error("blocked");
      return Object.hasOwn(data, k) ? data[k] : null;
    },
    setItem(k, v) {
      if (broken) throw new Error("blocked");
      data[k] = String(v);
    },
  };
}

const doc = () => ({ documentElement: { lang: "en" } });

afterEach(() => setLocale(DEFAULT_LOCALE));

const placeholders = (text) =>
  [...text.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort();

test("en and zh-TW hold exactly the same keys", () => {
  assert.deepEqual(Object.keys(zhTW).sort(), Object.keys(en).sort());
});

test("every locale holds exactly en's keys", () => {
  for (const [locale, { messages }] of Object.entries(LOCALES))
    assert.deepEqual(
      Object.keys(messages).sort(),
      Object.keys(en).sort(),
      locale,
    );
});

test("every locale string is non-empty text with the same placeholders as en", () => {
  for (const [locale, { messages }] of Object.entries(LOCALES)) {
    for (const [key, text] of Object.entries(messages)) {
      assert.equal(typeof text, "string", `${locale} ${key}`);
      assert.ok(text.trim() !== "" || key === "list.sep", `${locale} ${key}`);
      assert.deepEqual(
        placeholders(text),
        placeholders(en[key]),
        `${locale} ${key}`,
      );
    }
  }
});

test("plural keys come in .one/.other pairs", () => {
  for (const key of Object.keys(en)) {
    const m = /^(.*)\.(one|other)$/.exec(key);
    if (!m) continue;
    assert.ok(Object.hasOwn(en, `${m[1]}.one`), key);
    assert.ok(Object.hasOwn(en, `${m[1]}.other`), key);
  }
});

test("each locale names itself in its own language", () => {
  assert.equal(LOCALES.en.name, "English");
  assert.equal(LOCALES["zh-TW"].name, "繁體中文");
});

test("detectLocale picks zh-TW for any zh-* browser language, else en", () => {
  for (const lang of ["zh-TW", "zh-tw", "zh-Hant", "zh-CN", "zh-HK", "zh"])
    assert.equal(detectLocale([lang]), "zh-TW", lang);
  for (const lang of ["en-US", "en", "fr-FR", "ja", "de"])
    assert.equal(detectLocale([lang]), "en", lang);
  assert.equal(detectLocale([]), "en");
  assert.equal(detectLocale(undefined), "en");
});

test("detectLocale follows the browser's languages in order", () => {
  assert.equal(detectLocale(["fr-FR", "zh-TW", "en"]), "zh-TW");
  assert.equal(detectLocale(["fr-FR", "en-GB", "zh-TW"]), "en");
});

test("detectLocale prefers a stored choice and ignores an unknown one", () => {
  assert.equal(detectLocale(["zh-TW"], "en"), "en");
  assert.equal(detectLocale(["en-US"], "zh-TW"), "zh-TW");
  assert.equal(detectLocale(["zh-TW"], "klingon"), "zh-TW");
});

test("the UI starts in en until a locale is chosen", () => {
  assert.equal(getLocale(), "en");
  assert.equal(t("nav.board"), "Board");
});

test("initLocale takes the browser language on a first visit and stores nothing", () => {
  const store = storage();
  const d = doc();
  assert.equal(
    initLocale({ doc: d, storage: store, languages: ["zh-TW"] }),
    "zh-TW",
  );
  assert.equal(getLocale(), "zh-TW");
  assert.equal(d.documentElement.lang, "zh-TW");
  assert.deepEqual(store.data, {});
});

test("initLocale keeps the stored choice across a reload", () => {
  const store = storage();
  setLocale("zh-TW", { storage: store });
  setLocale("en", { persist: false });
  const d = doc();
  assert.equal(
    initLocale({ doc: d, storage: store, languages: ["en-US"] }),
    "zh-TW",
  );
  assert.equal(d.documentElement.lang, "zh-TW");
});

test("initLocale falls back to the browser when storage throws", () => {
  const store = storage({}, { broken: true });
  assert.equal(
    initLocale({ doc: doc(), storage: store, languages: ["zh-HK"] }),
    "zh-TW",
  );
});

test("setLocale switches at once: stores it, sets <html lang> and tells listeners", () => {
  const store = storage();
  const d = doc();
  const heard = [];
  const off = onLocaleChange((l) => heard.push([l, t("nav.board")]));
  assert.equal(setLocale("zh-TW", { doc: d, storage: store }), true);
  assert.deepEqual(heard, [["zh-TW", "看板"]]);
  assert.equal(store.data[LOCALE_KEY], "zh-TW");
  assert.equal(d.documentElement.lang, "zh-TW");
  assert.equal(setLocale("zh-TW", { doc: d, storage: store }), false);
  assert.equal(heard.length, 1);
  off();
  setLocale("en", { doc: d, storage: store });
  assert.equal(heard.length, 1);
  assert.equal(store.data[LOCALE_KEY], "en");
  assert.equal(d.documentElement.lang, "en");
});

test("setLocale ignores an unknown locale", () => {
  const store = storage();
  assert.equal(setLocale("xx", { storage: store }), false);
  assert.equal(getLocale(), "en");
  assert.deepEqual(store.data, {});
});

test("setLocale still switches when storage throws", () => {
  assert.equal(
    setLocale("zh-TW", { storage: storage({}, { broken: true }) }),
    true,
  );
  assert.equal(getLocale(), "zh-TW");
});

test("t fills placeholders and falls back to en, then to the key", () => {
  assert.equal(t("card.commentTitle", { key: "CO-1-2" }), "Comment on CO-1-2");
  assert.equal(t("card.commentTitle"), "Comment on {key}");
  assert.equal(t("no.such.key"), "no.such.key");
  setLocale("zh-TW");
  assert.equal(t("card.commentTitle", { key: "CO-1-2" }), "在 CO-1-2 留言");
});

test("tn picks the plural form by count", () => {
  assert.equal(tn("board.queued", 1), "Card queued");
  assert.equal(tn("board.queued", 3), "3 cards queued");
  setLocale("zh-TW");
  assert.equal(tn("board.queued", 3), "3 張卡片已排入佇列");
});

test("listText joins with the locale's separators", () => {
  assert.equal(listText([]), "");
  assert.equal(listText(["a"]), "a");
  assert.equal(listText(["a", "b", "c"]), "a, b and c");
  setLocale("zh-TW");
  assert.equal(listText(["a", "b", "c"]), "a、b和c");
});

test("labelTable reads each label in the current locale", () => {
  const labels = labelTable("label", ["queued", "blocked"]);
  assert.deepEqual(Object.keys(labels), ["queued", "blocked"]);
  assert.equal(labels.queued, "Queued");
  setLocale("zh-TW");
  assert.equal(labels.queued, "排隊中");
});

test("dates are formatted in the current locale", () => {
  const at = "2026-03-05T14:07:00Z";
  const opts = { month: "short", day: "numeric", timeZone: "UTC" };
  assert.equal(formatDate(at, opts), new Date(at).toLocaleString("en", opts));
  setLocale("zh-TW");
  assert.equal(
    formatDate(at, opts),
    new Date(at).toLocaleString("zh-TW", opts),
  );
  assert.notEqual(
    formatDate(at, opts),
    new Date(at).toLocaleString("en", opts),
  );
});
