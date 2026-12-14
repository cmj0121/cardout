// The language picker the account menu and Repo setup share. Each locale is
// named in its own language; picking one switches the UI at once.
import { h } from "../lib/dom.js";
import { LOCALES, chooseLocale, getLocale, t } from "../lib/i18n.js";

export function languageSelect(attrs = {}, choose = chooseLocale) {
  return h(
    "select",
    {
      ...attrs,
      name: "locale",
      onChange: (e) => choose(e.target.value),
    },
    Object.entries(LOCALES).map(([locale, { name }]) =>
      h(
        "option",
        { value: locale, lang: locale, selected: locale === getLocale() },
        name,
      ),
    ),
  );
}

// The picker under a visible "Language" label.
export function languageField(id, choose) {
  return h(
    "label",
    { class: "field language-field", for: id },
    h("span", { class: "field-label" }, t("lang.label")),
    languageSelect({ id }, choose),
  );
}
