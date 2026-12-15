// The File proposed cards dialog: a blocked epic or story's latest block
// proposes cards (proposal.js); a person picks and edits them here and files
// them beneath it at once, through POST /cards/:key/tree, all or none.
import { errorLine, h, iconAction, modalFocus, setBusy } from "../lib/dom.js";
import { shortKey } from "../lib/cardkey.js";
import { t, tn } from "../lib/i18n.js";
import { unresolvedDeps } from "../lib/proposal.js";
import { cancelAction, typeMark } from "./board.js";
import { field, sentence } from "./create.js";

// The icon the action shows, on the Blocked page's row and in the card's foot.
export const PROPOSAL_ICON = "add";

export const proposalLabel = () => t("proposal.action");
export const proposalTip = () => t("proposal.tip");

// The Blocked page row's button for `card`; onOpen(button) opens the dialog.
export function proposalButton(onOpen) {
  const button = iconAction("button", {
    name: PROPOSAL_ICON,
    label: proposalLabel(),
    tip: proposalTip(),
    className: "proposal-button",
    draggable: "false",
    onClick: () => onOpen(button),
  });
  return button;
}

// AC as the textarea shows them, one per line, and back: blank lines dropped.
export const acText = (ac) => ac.join("\n");
export const acList = (text) =>
  text
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

// What a proposed card asks for besides its text, as the read-only rows the
// editor shows: agent, model, ref, routine and the cards it waits on. Each is
// shown when set, so a person sees all an agent asked for before filing it.
function asked(card) {
  const rows = [
    card.for_agent && [t("field.agent"), card.for_agent],
    card.model && [t("field.model"), card.model],
    card.ref && [t("proposal.ref"), card.ref],
    card.routine && [t("field.routine"), t("create.routine")],
    card.depends_on.length > 0 && [
      t("field.dependsOn"),
      card.depends_on.join(", "),
    ],
  ].filter(Boolean);
  return (
    rows.length > 0 &&
    h(
      "dl",
      { class: "fields proposal-fields" },
      rows.map(([term, value]) =>
        h("div", {}, h("dt", {}, term), h("dd", {}, value)),
      ),
    )
  );
}

// One proposed card's editor, its children nested beneath it. → { el, read }:
// read() is the card as filed with its edits and picked children, or null
// when it is not picked. It sends only what the editor shows: the edited
// text and the rows asked() lists, never another field the card carries.
function editor(card, path) {
  const id = `proposal-${path}`;
  const pick = h("input", {
    type: "checkbox",
    class: "proposal-pick",
    "aria-label": t("proposal.pick", { subject: card.subject }),
  });
  pick.checked = true;
  const subject = h("input", {
    type: "text",
    name: `${id}-subject`,
    class: "proposal-subject",
    value: card.subject,
    required: true,
  });
  subject.value = card.subject;
  const summary = h("textarea", { name: `${id}-summary`, rows: "3" });
  summary.value = card.summary;
  const ac = h("textarea", { name: `${id}-ac`, rows: "3" });
  ac.value = acText(card.ac);
  const kids = card.children.map((c, i) => editor(c, `${path}-${i}`));
  const body = h(
    "div",
    { class: "proposal-body" },
    field(t("proposal.subject"), subject),
    field(t("proposal.summary"), summary),
    field(t("proposal.ac"), ac),
    asked(card),
    kids.length > 0 &&
      h(
        "ol",
        { class: "proposal-list proposal-children" },
        kids.map((k) => k.el),
      ),
  );
  const el = h(
    "li",
    { class: "proposal-card", dataset: { path } },
    h("p", { class: "proposal-head" }, pick, typeMark(card.type)),
    body,
  );
  const sync = () => {
    el.classList.toggle("is-off", !pick.checked);
    body.hidden = !pick.checked;
  };
  pick.addEventListener("change", sync);
  const read = () => {
    if (!pick.checked) return null;
    const out = {
      type: card.type,
      subject: subject.value.trim(),
      summary: summary.value.trim(),
      ac: acList(ac.value),
    };
    if (card.depends_on.length > 0) out.depends_on = [...card.depends_on];
    if (card.for_agent) out.for_agent = card.for_agent;
    if (card.model) out.model = card.model;
    if (card.ref) out.ref = card.ref;
    if (card.routine) out.routine = true;
    const children = kids.map((k) => k.read()).filter(Boolean);
    if (children.length > 0) out.children = children;
    return out;
  };
  return { el, read, pick };
}

// How many cards `roots` file, children included.
export const countCards = (roots) =>
  roots.reduce((n, r) => n + 1 + countCards(r.children ?? []), 0);

// Whether every card in `roots` has a subject.
const named = (roots) =>
  roots.every((r) => r.subject && named(r.children ?? []));

// Opens the dialog for `card` and the `roots` it proposes in `dialog` (the
// shared #dialog). Filing closes it and toasts; a refusal keeps it open with
// the server's reason and runs refresh(), so the card behind shows its state.
export function openFileProposal(
  dialog,
  { card, roots, api, toast, opener, fallback, refresh = () => {} },
) {
  const editors = roots.map((r, i) => editor(r, String(i)));
  const queue = h("input", {
    type: "checkbox",
    name: "queue",
    class: "proposal-queue",
  });
  queue.checked = false;
  const error = errorLine();
  const unresolved = unresolvedDeps(roots);
  const deps =
    unresolved.length > 0 &&
    h(
      "div",
      { class: "proposal-deps", role: "alert" },
      h("p", {}, t("proposal.deps")),
      h(
        "ul",
        {},
        unresolved.map(({ subject, dep }) =>
          h("li", {}, t("proposal.dep", { subject, dep })),
        ),
      ),
      h("p", {}, t("proposal.depsHow")),
    );
  const submit = iconAction("button", {
    type: "submit",
    name: PROPOSAL_ICON,
    label: tn("proposal.submit", countCards(roots)),
    className: "icon-button-primary",
  });
  const close = () => dialog.close();
  const picked = () => editors.map((e) => e.read()).filter(Boolean);
  const update = () => {
    const n = countCards(picked());
    const label = tn("proposal.submit", n);
    submit.setAttribute("aria-label", label);
    submit.querySelector(".tip").textContent = label;
    submit.disabled = n === 0 || unresolved.length > 0;
  };

  const form = h(
    "form",
    {
      class: "card-action proposal-form",
      dataset: { action: "file-proposal" },
      novalidate: true,
      "aria-labelledby": "card-action-title",
      onChange: (e) => {
        if (e.target?.classList?.contains("proposal-pick")) update();
      },
      onSubmit: async (e) => {
        e.preventDefault();
        if (submit.disabled) return;
        const list = picked();
        if (list.length === 0) {
          error.textContent = t("proposal.none");
          return;
        }
        if (!named(list)) {
          error.textContent = t("proposal.blank");
          return;
        }
        error.textContent = "";
        setBusy(submit, true);
        try {
          await api.fileTrees(card.key, {
            roots: list,
            queue: queue.checked === true,
          });
        } catch (err) {
          error.textContent = sentence(err.message);
          toast(sentence(err.message), "error");
          setBusy(submit, false);
          refresh();
          return;
        }
        const n = countCards(list);
        toast(
          tn(queue.checked ? "proposal.doneQueued" : "proposal.done", n, {
            key: shortKey(card),
          }),
        );
        close();
      },
    },
    h(
      "h2",
      { class: "dialog-title", id: "card-action-title" },
      t("proposal.title", { key: shortKey(card) }),
    ),
    h("p", { class: "proposal-intro" }, t("proposal.intro")),
    deps,
    h(
      "ol",
      { class: "proposal-list" },
      editors.map((e) => e.el),
    ),
    h(
      "label",
      { class: "proposal-queue-field" },
      queue,
      h("span", {}, t("proposal.queue")),
    ),
    error,
    h("div", { class: "dialog-actions" }, cancelAction(close), submit),
  );
  update();
  dialog.replaceChildren(form);
  modalFocus(dialog, { opener, fallback });
  dialog.showModal();
  editors[0]?.pick.focus();
  return form;
}
