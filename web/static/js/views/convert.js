// The card detail's Convert type dialog (docs/api.md, "Converting a card's
// type"): pick the new type, then a mode the change allows, see the server's
// dry run, and only then convert.
import { h, iconAction, modalFocus, setBusy } from "../lib/dom.js";
import { keyParts, shortKey } from "../lib/cardkey.js";
import { TYPES } from "../lib/model.js";
import { t } from "../lib/i18n.js";
import { LABELS, cancelAction } from "./board.js";
import { field, sentence } from "./create.js";

const level = (type) => {
  const at = ["epic", "story"].indexOf(type);
  return at === -1 ? 2 : at;
};

// The modes that fit turning a card of type `from` into one of type `to`, as
// the server's convertModes: lower demotes or detaches, higher wraps, promotes
// or detaches, and a task to a bug (or back) takes none.
export function convertModes(from, to) {
  if (level(to) > level(from)) return ["demote", "detach"];
  if (level(to) < level(from)) return ["wrap", "promote", "detach"];
  return [];
}

// The modes the dialog offers: none for a card with nothing beneath it.
export const modeChoices = (card, nested, to) =>
  nested ? convertModes(card.type, to) : [];

// The types a card may become: every other one.
export const convertTargets = (card) => TYPES.filter((x) => x !== card.type);

// What one change does, as [what, from, to] rows: only what differs. A card
// the conversion creates has no from values.
export function changeLines(change) {
  const was = (v, show) => (change.created ? "—" : show(v));
  const label = (v) => LABELS[v] ?? v;
  const parent = (key) => (key ? shortKey(key) : t("convert.topLevel"));
  const rows = [];
  if (change.created || change.fromType !== change.toType)
    rows.push(["type", was(change.fromType, label), label(change.toType)]);
  if (change.created || change.fromParent !== change.toParent)
    rows.push([
      "parent",
      was(change.fromParent, parent),
      parent(change.toParent),
    ]);
  if (change.created || change.fromStatus !== change.toStatus)
    rows.push([
      "status",
      was(change.fromStatus, label),
      label(change.toStatus),
    ]);
  return rows;
}

// The full card keys a refusal names, once each, in order.
export const relatedKeys = (message) => [
  ...new Set(
    keyParts(message)
      .filter((p) => typeof p === "object")
      .map((p) => p.key),
  ),
];

function preview(changes) {
  if (changes.length === 0)
    return h("p", { class: "empty" }, t("convert.none"));
  return h(
    "ul",
    { class: "convert-changes" },
    changes.map((c) =>
      h(
        "li",
        { class: "convert-change", dataset: { key: c.key } },
        h(
          "p",
          { class: "convert-change-head" },
          h("span", { class: "card-key" }, shortKey(c.key)),
          h("span", { class: "convert-subject" }, c.subject),
          c.created && h("span", { class: "convert-new" }, t("convert.new")),
        ),
        h(
          "ul",
          { class: "convert-diff" },
          changeLines(c).map(([what, from, to]) =>
            h(
              "li",
              { dataset: { what } },
              t(`convert.${what}Change`, { from, to }),
            ),
          ),
        ),
      ),
    ),
  );
}

// The server's reason, with each card it names linked; a link closes the
// dialog, as the card modal swaps to that card.
function refusal(err, close) {
  const keys = relatedKeys(err.message);
  return h(
    "div",
    { class: "convert-refused", dataset: { code: err.code ?? "" } },
    h("p", { class: "form-error" }, sentence(err.message)),
    keys.length > 0 &&
      h(
        "div",
        { class: "convert-related" },
        h("p", { class: "field-label" }, t("convert.related")),
        h(
          "ul",
          {},
          keys.map((key) =>
            h(
              "li",
              {},
              h(
                "a",
                { class: "parent-link", href: `#/card/${key}`, onClick: close },
                shortKey(key),
              ),
            ),
          ),
        ),
      ),
  );
}

// Opens the Convert dialog for `card` in `dialog` (the shared #dialog).
// `nested` is true when cards sit beneath it. Each choice runs a dry run, and
// Convert stays off until one succeeds. onDone runs after a conversion.
export function openConvert(
  dialog,
  { card, nested, api, toast, opener, fallback, onDone = () => {} },
) {
  const targets = convertTargets(card);
  const typeSelect = h(
    "select",
    { name: "type" },
    targets.map((x) => h("option", { value: x }, LABELS[x])),
  );
  typeSelect.value = targets[0];
  const modeSelect = h("select", { name: "mode" });
  const modeField = field(t("convert.mode"), modeSelect);
  const result = h("div", { class: "convert-result", "aria-live": "polite" });
  const submit = iconAction("button", {
    type: "submit",
    name: "convert",
    label: t("convert.submit"),
    className: "icon-button-primary",
  });
  const close = () => dialog.close();
  let turn = 0;

  const choice = () => ({
    type: typeSelect.value,
    mode: modeChoices(card, nested, typeSelect.value).length
      ? modeSelect.value
      : undefined,
  });

  const fillModes = () => {
    const modes = modeChoices(card, nested, typeSelect.value);
    modeSelect.replaceChildren(
      ...modes.map((m) => h("option", { value: m }, t(`convert.mode.${m}`))),
    );
    modeSelect.value = modes[0] ?? "";
    modeField.hidden = modes.length === 0;
  };

  async function dryRun() {
    const mine = ++turn;
    setBusy(submit, true);
    result.replaceChildren(
      h("p", { class: "convert-loading" }, t("convert.previewing")),
    );
    try {
      const out = await api.convertCard(card.key, {
        ...choice(),
        dryRun: true,
      });
      if (mine !== turn) return;
      result.replaceChildren(
        h("h3", { class: "field-label" }, t("convert.preview")),
        preview(out.changes ?? []),
      );
      setBusy(submit, false);
    } catch (err) {
      if (mine !== turn) return;
      result.replaceChildren(refusal(err, close));
      submit.removeAttribute("aria-busy");
    }
  }

  const form = h(
    "form",
    {
      class: "card-action convert-form",
      dataset: { action: "convert" },
      novalidate: true,
      "aria-labelledby": "card-action-title",
      onSubmit: async (e) => {
        e.preventDefault();
        if (submit.disabled) return;
        const { type, mode } = choice();
        turn++;
        setBusy(submit, true);
        try {
          await api.convertCard(card.key, { type, mode });
        } catch (err) {
          result.replaceChildren(refusal(err, close));
          toast(sentence(err.message), "error");
          setBusy(submit, false);
          typeSelect.focus();
          return;
        }
        toast(t("convert.done", { key: shortKey(card), type: LABELS[type] }));
        onDone();
        close();
      },
    },
    h(
      "h2",
      { class: "dialog-title", id: "card-action-title" },
      t("convert.title", { key: shortKey(card) }),
    ),
    field(t("convert.type"), typeSelect),
    modeField,
    result,
    h("div", { class: "dialog-actions" }, cancelAction(close), submit),
  );
  typeSelect.addEventListener("change", () => {
    fillModes();
    dryRun();
  });
  modeSelect.addEventListener("change", dryRun);
  fillModes();
  dialog.replaceChildren(form);
  modalFocus(dialog, { opener, fallback });
  dialog.showModal();
  typeSelect.focus();
  dryRun();
  return form;
}
