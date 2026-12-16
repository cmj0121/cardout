// Every repository at a glance: one row each with its task and bug counts and
// its blocked cards, shown only while the server has two or more repos.
import { clear, h, iconAction, relabel, withTip } from "../lib/dom.js";
import { t } from "../lib/i18n.js";
import { LABELS, boardHash, loadOrShow, sideHash } from "./board.js";
import { noReason } from "./status.js";

// The counted statuses, in board order; the last is the off-board one.
// Initial (to triage) and merged (to close) are the human's ends of the flow.
export const COUNTED = [
  "initial",
  "queued",
  "planning",
  "processing",
  "verifying",
  "merged",
  "blocked",
];

// The overview shows from this many repos on; with fewer it is the board.
export const MANY = 2;

export const OVERVIEW = "#/overview";

export const many = (repos) => (repos?.length ?? 0) >= MANY;

// Home: the overview for many repos, else `board`. The landing route and the
// navbar's logo both lead here.
export const home = (repos, board = "#/board") =>
  many(repos) ? OVERVIEW : board;

// Where the board opens.
export async function landing(api) {
  return home(await api.listRepos().catch(() => null));
}

// The board of `repo` with `status`'s column in front; blocked is its own page.
export function countHash(repo, status) {
  if (status === "blocked") return sideHash("blocked", { repo });
  return `${boardHash({ repo })}&column=${status}`;
}

const listId = (repo) => `overview-blocked-${repo.hash}`;

function countLink(repo, status) {
  const n = repo.counts[status] ?? 0;
  const hot = status === "blocked" && n > 0;
  return h(
    "a",
    {
      class: `overview-count${n === 0 ? " is-zero" : ""}${hot ? " is-hot" : ""}`,
      href: countHash(repo.hash, status),
      dataset: { focus: `${repo.hash}:${status}` },
      "aria-label": t("overview.count", {
        repo: repo.name,
        status: LABELS[status],
        n,
      }),
    },
    String(n),
  );
}

// Opens or closes a repo's blocked list in place: the disclosure's state and
// name, and the list row it controls.
export function showBlocked(toggle, detail, name, open) {
  toggle.setAttribute("aria-expanded", String(open));
  relabel(toggle, t(open ? "overview.hide" : "overview.show", { repo: name }));
  if (open) detail.removeAttribute("hidden");
  else detail.setAttribute("hidden", "");
}

function blockedItem(card) {
  const reason = card.reason?.trim();
  return h(
    "li",
    { class: "overview-blocked-item" },
    h(
      "a",
      {
        class: "overview-blocked-link",
        href: `#/card/${card.key}`,
        dataset: { focus: card.key },
      },
      h("span", { class: "tile-key" }, card.key),
      h("span", { class: "overview-subject" }, card.subject),
    ),
    reason
      ? h("blockquote", { class: "block-reason" }, reason)
      : h("p", { class: "block-reason block-reason-none" }, noReason()),
  );
}

// One repo: its row, and below it the blocked list while it is open.
// onToggle(hash) → whether the list is now open.
export function repoRows(repo, { open = false, onToggle = () => !open } = {}) {
  const detail =
    repo.blocked.length > 0 &&
    h(
      "tr",
      { class: "overview-detail", id: listId(repo), hidden: !open },
      h(
        "td",
        { colspan: String(COUNTED.length + 1) },
        h(
          "ul",
          {
            class: "overview-blocked-list",
            "aria-label": t("overview.list", { repo: repo.name }),
          },
          repo.blocked.map(blockedItem),
        ),
      ),
    );
  const toggle =
    detail &&
    iconAction("button", {
      name: "chevron",
      label: t(open ? "overview.hide" : "overview.show", { repo: repo.name }),
      className: "overview-toggle",
      "aria-expanded": String(open),
      "aria-controls": listId(repo),
      dataset: { focus: `${repo.hash}:toggle` },
      onClick: () =>
        showBlocked(toggle, detail, repo.name, onToggle(repo.hash)),
    });
  const cells = COUNTED.map((s) =>
    h(
      "td",
      { class: `overview-cell overview-${s}`, dataset: { label: LABELS[s] } },
      s === "blocked"
        ? h(
            "span",
            { class: "overview-blocked-count" },
            countLink(repo, s),
            toggle,
          )
        : countLink(repo, s),
    ),
  );
  return h(
    "tbody",
    { class: "overview-repo", dataset: { repo: repo.hash } },
    h(
      "tr",
      { class: "overview-row" },
      h(
        "th",
        { class: "overview-name", scope: "row" },
        withTip(
          h(
            "a",
            {
              href: boardHash({ repo: repo.hash }),
              dataset: { focus: `${repo.hash}:name` },
            },
            repo.name,
          ),
          t("overview.open", { repo: repo.name }),
        ),
      ),
      cells,
    ),
    detail,
  );
}

export function overviewTable(repos, { open = new Set(), onToggle } = {}) {
  return h(
    "table",
    { class: "overview" },
    h(
      "thead",
      {},
      h(
        "tr",
        {},
        h("th", { scope: "col" }, t("overview.repo")),
        COUNTED.map((s) =>
          h("th", { scope: "col", class: `overview-head-${s}` }, LABELS[s]),
        ),
      ),
    ),
    repos.map((r) => repoRows(r, { open: open.has(r.hash), onToggle })),
  );
}

export function render(root, { api, go, toast }) {
  let turn = 0;
  // Which repos' blocked lists are open; kept across live redraws.
  const open = new Set();

  function onToggle(hash) {
    if (open.has(hash)) open.delete(hash);
    else open.add(hash);
    return open.has(hash);
  }

  async function draw() {
    const mine = ++turn;
    const live = () => mine === turn;
    const repos = await loadOrShow(
      root,
      { toast, live, label: t("overview.loading") },
      () => api.overview(),
      draw,
    );
    if (!live() || !repos) return;
    if (!many(repos)) return go("#/board");
    for (const hash of open)
      if (!repos.some((r) => r.hash === hash && r.blocked.length))
        open.delete(hash);
    const focused = globalThis.document?.activeElement?.dataset?.focus;
    clear(root);
    root.append(
      h(
        "main",
        { class: "page overview-page" },
        h("h1", { class: "page-title" }, t("overview.title")),
        overviewTable(repos, { open, onToggle }),
      ),
    );
    if (focused) root.querySelector(`[data-focus="${focused}"]`)?.focus();
  }

  draw();
  const unsubscribe = api.subscribe(() => draw());
  return () => {
    turn++;
    unsubscribe();
  };
}
