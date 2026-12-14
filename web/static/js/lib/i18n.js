// The UI's languages: every string a person reads comes from a dictionary in
// ./locales, looked up by key with t(). Card content (subject, summary, AC,
// comments) is the user's own and never goes through here.
import en from "../locales/en.js";
import zhTW from "../locales/zh-TW.js";

// Each locale: its dictionary and the name it shows in the language picker,
// written in that language so a reader finds their own.
export const LOCALES = Object.freeze({
  en: { name: "English", messages: en },
  "zh-TW": { name: "繁體中文", messages: zhTW },
});

export const DEFAULT_LOCALE = "en";
export const LOCALE_KEY = "cardout.locale";

let current = DEFAULT_LOCALE;
const listeners = new Set();

// → the locale a first visit shows: a choice stored earlier wins, then the
// browser's languages in order (zh-* → zh-TW, en-* → en); otherwise en.
export function detectLocale(languages = [], stored = null) {
  if (stored && Object.hasOwn(LOCALES, stored)) return stored;
  for (const lang of languages ?? []) {
    const tag = String(lang).toLowerCase();
    if (tag === "zh" || tag.startsWith("zh-")) return "zh-TW";
    if (tag === "en" || tag.startsWith("en-")) return "en";
  }
  return DEFAULT_LOCALE;
}

export function getLocale() {
  return current;
}

// key → its text in the current locale, each {name} replaced from params.
// A key missing there falls back to en, then to the key itself, so a gap
// shows as a readable key rather than a blank.
export function t(key, params) {
  const text =
    LOCALES[current].messages[key] ?? LOCALES[DEFAULT_LOCALE].messages[key];
  if (text == null) return key;
  if (!params) return text;
  return text.replace(/\{(\w+)\}/g, (all, name) =>
    Object.hasOwn(params, name) ? String(params[name]) : all,
  );
}

// The plural form of key for count n: key.one or key.other, picked by the
// locale's plural rules; {n} in it is the count.
export function tn(key, n, params = {}) {
  const form = new Intl.PluralRules(current).select(n);
  const pick = form === "one" ? `${key}.one` : `${key}.other`;
  return t(pick, { n, ...params });
}

// Joins parts as a sentence list: "a, b and c" / "a、b 和 c".
export function listText(parts) {
  if (parts.length <= 1) return parts[0] ?? "";
  return t("list.last", {
    head: parts.slice(0, -1).join(t("list.sep")),
    last: parts.at(-1),
  });
}

// Formats a date or timestamp in the current locale.
export function formatDate(at, options) {
  return new Date(at).toLocaleString(current, options);
}

export function formatDay(at, options) {
  return new Date(at).toLocaleDateString(current, options);
}

export function formatTime(at, options) {
  return new Date(at).toLocaleTimeString(current, options);
}

// The 24-hour clock time of a date, as "09:05".
export const clockTime = (at) =>
  formatTime(at, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });

// A translated text with its {name} placeholder replaced by node, for a label
// that shows a name as code: the text before, the node, the text after.
export function withName(text, node) {
  const [before, after = ""] = text.split("{name}");
  return [before, node, after];
}

// Switches the UI to locale: sets <html lang>, remembers the choice in
// storage and tells each listener, which redraws what it shows. An unknown
// locale is ignored. → whether the locale changed.
export function setLocale(locale, { doc, storage, persist = true } = {}) {
  if (!Object.hasOwn(LOCALES, locale)) return false;
  if (persist) {
    try {
      storage?.setItem(LOCALE_KEY, locale);
    } catch {
      // Storage off (private mode): the choice lasts for this page only.
    }
  }
  if (doc?.documentElement) doc.documentElement.lang = locale;
  if (locale === current) return false;
  current = locale;
  for (const fn of listeners) fn(locale);
  return true;
}

// The user's pick in the browser: stored, and applied to this page.
export function chooseLocale(locale) {
  return setLocale(locale, {
    doc: globalThis.document,
    storage: browserStorage(),
  });
}

// localStorage, or null where reading it throws (blocked site data).
export function browserStorage() {
  try {
    return globalThis.localStorage ?? null;
  } catch {
    return null;
  }
}

// Picks the starting locale from storage and the browser, without storing
// it, so a later browser-language change still applies until the user picks.
export function initLocale({ doc, storage, languages } = {}) {
  let stored = null;
  try {
    stored = storage?.getItem(LOCALE_KEY) ?? null;
  } catch {
    stored = null;
  }
  const locale = detectLocale(languages, stored);
  setLocale(locale, { doc, persist: false });
  return locale;
}

// An object whose property k reads t(`${prefix}.${k}`) at each access, so a
// module-level table of labels follows the locale without being rebuilt.
export function labelTable(prefix, keys) {
  const table = {};
  for (const k of keys)
    Object.defineProperty(table, k, {
      enumerable: true,
      get: () => t(`${prefix}.${k}`),
    });
  return Object.freeze(table);
}

// Calls fn(locale) after each switch. → unsubscribe().
export function onLocaleChange(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}
