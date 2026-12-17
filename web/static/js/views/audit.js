// The workspace's audit log, for its owners and admins: who changed its members, roles, grants,
// agent tokens, installation, plan, data key, rules or repositories, what and when, newest
// first, a page at a time. The server keeps every row until the workspace is deleted.
import { h, iconAction, loadingIn, setBusy } from "../lib/dom.js";
import { formatDate, t } from "../lib/i18n.js";
import { sentence } from "./create.js";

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

// A list read a page at a time, newest first or as the server orders it: the loader while
// the first page is read, its error with a retry, a line when it is empty, how many of the
// total are shown, and Load more while there is a next page. read(cursor) → { items, next,
// total? }, cursor null for the first page; row(item) → its <li>; empty is the empty line's
// text, or a function giving it. → { nodes, load, drop }: nodes go in the section, load() reads
// the first page again, drop(el) takes one row out.
export function pagedList({
  read,
  row,
  empty,
  listClass = "audit-list",
  toast,
}) {
  let next = null;
  let shown = 0;
  let total = null;
  let turn = 0;
  const list = h("ol", { class: listClass, "aria-live": "polite" });
  const wait = h("div", { class: "list-wait" });
  const none = h("p", { class: "audit-empty", hidden: true });
  const why = h("p", { class: "list-error-text" });
  const failed = h(
    "div",
    { class: "list-error", role: "alert", hidden: true },
    why,
    iconAction("button", {
      name: "retry",
      label: t("common.retry"),
      onClick: () => page(null),
    }),
  );
  const count = h("p", { class: "list-count", hidden: true });
  const more = iconAction("button", {
    name: "down",
    label: t("audit.more"),
    hidden: true,
    onClick: () => page(next),
  });

  // Says how many rows are shown, or that there are none.
  function tally() {
    if (shown === 0)
      none.textContent = typeof empty === "function" ? empty() : empty;
    reveal(none, shown === 0);
    if (total == null) return;
    count.textContent = t("list.shown", { shown, total });
    reveal(count, shown > 0);
  }

  async function page(cursor) {
    const first = cursor == null;
    const mine = first ? ++turn : turn;
    let stop = () => {};
    if (first) {
      list.replaceChildren();
      shown = 0;
      [none, failed, count, more].forEach((el) => reveal(el, false));
      wait.replaceChildren();
      stop = loadingIn(wait, t("load.loading"));
    }
    setBusy(more, true);
    try {
      const out = await read(cursor);
      if (mine !== turn) return;
      list.append(...out.items.map(row));
      shown += out.items.length;
      next = out.next ?? null;
      total = out.total ?? null;
      tally();
      reveal(more, next != null);
    } catch (err) {
      if (mine !== turn) return;
      if (!first) return toast(sentence(err.message), "error");
      why.textContent = sentence(err.message);
      reveal(failed, true);
    } finally {
      stop();
      // A newer first page owns the loader and the button now.
      if (mine === turn) {
        wait.replaceChildren();
        setBusy(more, false);
      }
    }
  }

  return {
    nodes: [
      list,
      wait,
      none,
      failed,
      h("div", { class: "setup-actions list-foot" }, count, more),
    ],
    load: () => page(null),
    drop(el) {
      el.remove();
      shown--;
      if (total != null) total--;
      if (shown === 0 && next != null) return page(null);
      tally();
    },
  };
}

// auditSection({ api, toast }): load() reads the newest page; "Load more" appends the next.
// read(before) reads a page, the shown workspace's log unless it says otherwise (the CardOut
// admin's server-wide one); id, title and text head the section.
export function auditSection({
  api,
  toast,
  read = (before) => api.audit(before),
  id = "setup-audit",
  title = t("audit.title"),
  text = t("audit.text"),
}) {
  const paged = pagedList({
    read: async (before) => {
      const out = await read(before);
      return { items: out.entries, next: out.next };
    },
    row,
    empty: t("audit.empty"),
    toast,
  });
  const node = h(
    "section",
    { class: "setup-section", "aria-labelledby": id },
    h("h2", { class: "setup-title", id }, title),
    h("p", { class: "setup-text" }, text),
    ...paged.nodes,
  );
  return { node, load: paged.load };
}
