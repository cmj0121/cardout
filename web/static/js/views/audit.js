// The workspace's audit log, for its owners and admins: who changed its members, roles, grants,
// agent tokens, installation, plan, data key, rules or repositories, what and when, newest
// first, a page at a time. The server keeps every row until the workspace is deleted.
import { h, iconAction, setBusy } from "../lib/dom.js";
import { formatDate, t } from "../lib/i18n.js";

// The label of an action, e.g. "Member role changed"; an action the board does not know shows
// as it is.
export function actionText(action) {
  const key = `audit.action.${action}`;
  const text = t(key);
  return text === key ? action : text;
}

// Who made a change: an agent token's name with its member, a person's login, or the server.
export function actorText(actor) {
  if (actor.kind === "system") return t("audit.system");
  return actor.member ? `${actor.name} (${actor.member})` : actor.name;
}

// One line of a row's detail: "key: value" pairs, nested values as JSON.
export function detailText(detail) {
  return Object.entries(detail ?? {})
    .map(
      ([k, v]) =>
        `${k}: ${v !== null && typeof v === "object" ? JSON.stringify(v) : v}`,
    )
    .join(", ");
}

const row = (e) =>
  h(
    "li",
    { class: "audit-row" },
    h(
      "div",
      { class: "audit-main" },
      h("strong", {}, actionText(e.action)),
      h(
        "span",
        { class: "audit-meta" },
        t("audit.by", { actor: actorText(e.actor), at: formatDate(e.at) }),
      ),
      detailText(e.detail) &&
        h("code", { class: "audit-detail" }, detailText(e.detail)),
    ),
  );

const reveal = (el, on) =>
  on ? el.removeAttribute("hidden") : el.setAttribute("hidden", "");

// auditSection({ api, toast }): load() reads the newest page; "Load more" appends the next.
export function auditSection({ api, toast }) {
  let next = null;
  let shown = 0;
  const list = h("ol", { class: "audit-list", "aria-live": "polite" });
  const empty = h(
    "p",
    { class: "audit-empty", hidden: true },
    t("audit.empty"),
  );
  const more = iconAction("button", {
    name: "down",
    label: t("audit.more"),
    className: "icon-button-labelled",
    hidden: true,
    onClick: () => page(next),
  });
  const node = h(
    "section",
    { class: "setup-section", "aria-labelledby": "setup-audit" },
    h("h2", { class: "setup-title", id: "setup-audit" }, t("audit.title")),
    h("p", { class: "setup-text" }, t("audit.text")),
    list,
    empty,
    h("div", { class: "setup-actions" }, more),
  );

  async function page(before) {
    setBusy(more, true);
    try {
      const out = await api.audit(before);
      if (!before) {
        list.replaceChildren();
        shown = 0;
      }
      list.append(...out.entries.map(row));
      shown += out.entries.length;
      next = out.next ?? null;
      reveal(empty, shown === 0);
      reveal(more, next != null);
    } catch (err) {
      toast(err.message);
    } finally {
      setBusy(more, false);
    }
  }

  return { node, load: () => page(null) };
}
