// The navbar every signed-in view shares. It is built once and kept while
// the views below it change, so the bell, the merge checker's countdown and
// the live badge carry on; a view switch only updates links and marks.
import { h, iconAction, setIcon } from "../lib/dom.js";
import {
  afterCreate,
  attentionAction,
  boardHash,
  depsHash,
  mediaQuery,
  moreActions,
  notifyToggle,
  parseBoardQuery,
  settingsHash,
  sideHash,
} from "./board.js";
import { openCreate, sentence } from "./create.js";
import { mergeCheckBadge } from "./merge-check.js";
import { needsAttention } from "./repo-form.js";
import { OVERVIEW, home, many } from "./overview.js";
import { t, tn } from "../lib/i18n.js";
import { closedLabel, isClosed, reviewOption } from "../lib/review.js";

// The views the navbar links to, in its order: [view, icon, label key].
// The overview shows only while the server has many repos.
export const NAV_VIEWS = [
  ["overview", "overview", "nav.overview"],
  ["board", "board", "nav.board"],
  ["deps", "deps", "nav.deps"],
  ["blocked", "blocked", "label.blocked"],
  ["closed", "closed", "label.closed"],
  ["settings", "gear", "nav.settings"],
];

// Up to this width the earlier actions fold into More actions; the last two
// (PHONE_KEEP) stay. It is wider than the board's NARROW: every action on the row
// would leave the repo picker no room beside a word such as "Reconnecting…".
export const FOLD = "(max-width: 45rem)";
export const PHONE_KEEP = 2;

const NAV_LABELS = Object.fromEntries(
  NAV_VIEWS.map(([view, , label]) => [view, label]),
);

const NAV_ICONS = Object.fromEntries(
  NAV_VIEWS.map(([view, name]) => [view, name]),
);

// The views that read one repository's cards: with no repository yet they
// are off, and the board, which adds the first one, is the way in.
export const REPO_VIEWS = ["deps", "blocked", "closed", "settings"];

// Turns a navbar control on or off: off, it is dimmed and its tip and label say
// why, by default that it needs a repository; it keeps its focus (so the tip
// shows on the keyboard too) and its place in More actions, and does nothing when
// picked (see refuseOff). label: its name when on.
export function setNeedsRepo(
  control,
  label,
  off,
  why = t("nav.needsRepo", { label }),
) {
  const name = off ? why : label;
  control.setAttribute("aria-label", name);
  const tipEl = [...control.children].findLast((c) =>
    c.className?.split?.(" ").includes("tip"),
  );
  if (tipEl) tipEl.textContent = name;
  if (off) control.setAttribute("aria-disabled", "true");
  else control.removeAttribute("aria-disabled");
}

// A link that is off (aria-disabled) goes nowhere when picked.
const refuseOff = (e) => {
  if (e.currentTarget.getAttribute("aria-disabled") === "true")
    e.preventDefault();
};

// Which navbar view a route shows.
export const currentView = (route) =>
  route.name === "status" ? route.params.status : route.name;

// The hash of `view` for filter f; without a repo, the view's bare path.
export function viewHash(view, f) {
  if (view === "overview") return OVERVIEW;
  if (view === "deps") return depsHash(f);
  if (!f.repo)
    return view === "board"
      ? "#/board"
      : view === "settings"
        ? "#/repo/settings"
        : `#/status/${view}`;
  if (view === "board") return boardHash(f);
  if (view === "settings") return settingsHash(f.repo);
  return sideHash(view, f);
}

// Actions in navbar order split for the row: [folded into More, on the row].
// The merge checker and the bell always sit in More, ahead of what folds.
export function foldActions(items, phone) {
  if (!phone || items.length <= PHONE_KEEP + 1) return [[], items];
  return [items.slice(0, -PHONE_KEEP), items.slice(-PHONE_KEEP)];
}

const sameNodes = (a, b) =>
  a.length === b.length && a.every((n, i) => n === b[i]);

// New card is the navbar's one primary action, its name written out on a wide
// screen; the view links write theirs out there too, and Blocked counts the
// repo's blocked cards.
// → { el, show({ route, ctx }), setMenu(node), href(view), create(), stop() }.
// ctx is what the create dialog needs: { api, session, toast, go }.
// switcher: the workspace switcher's element, placed after the brand.
// onHelp: opens the keyboard shortcut guide from its `?` button.
// href(view) and create() serve the hotkeys: a view's link, and New card.
export function createNavbar({
  api,
  go,
  badge,
  switcher = null,
  win = globalThis.window,
  media = mediaQuery(FOLD),
  open = openCreate,
  onHelp = null,
}) {
  let repos = null;
  let shownIn; // the workspace repos were loaded for
  let route = null;
  let ctx = null;
  let filter = { repo: null, type: [] };
  let loads = 0;
  let checker = null;
  let attention = null;
  let repoSig = null;
  let listSig = null;
  let menu = h("span", { class: "account-menu" });
  let blocked = 0;
  let counted = null; // the repo blocked was read for
  let counts = 0;
  let laid = { head: [], row: [] }; // what layout() put in More and on the row

  const brand = h(
    "a",
    { class: "brand", href: "#/board" },
    h("img", { src: "logo.svg", alt: "", width: 28, height: 28 }),
    h("span", { class: "brand-name" }, "CardOut"),
  );
  // On the overview, a repo picked opens its board.
  const select = h("select", {
    onChange: (e) => {
      const view = currentView(route);
      go(
        viewHash(view === "overview" ? "board" : view, {
          ...filter,
          repo: e.target.value,
        }),
      );
    },
  });
  const picker = h(
    "label",
    { class: "repo-picker", hidden: true },
    h("span", { class: "visually-hidden" }, t("field.repo")),
    select,
  );
  const links = NAV_VIEWS.map(([view, name, label]) =>
    iconAction("a", {
      name,
      label: t(label),
      className: "nav-view",
      dataset: { view },
      href: viewHash(view, filter),
      onClick: refuseOff,
    }),
  );
  // The repo's blocked cards, counted on the Blocked link: the work waiting on a human.
  const blockedCount = h("span", { class: "nav-count", hidden: true });
  links.find((l) => l.dataset.view === "blocked").append(blockedCount);
  const notify = win ? notifyToggle(win) : null;
  const newCard = iconAction("button", {
    name: "deal",
    label: t("create.title"),
    className: "nav-new",
    onClick: create,
  });
  const help =
    onHelp &&
    iconAction("button", {
      name: "help",
      label: t("keys.title"),
      className: "guide-button",
      "aria-keyshortcuts": "?",
      onClick: () => onHelp(),
    });
  const more = moreActions([]);
  const actions = h("div", {
    class: "toolbar-actions navbar-actions",
    role: "toolbar",
    "aria-label": t("nav.actions"),
  });
  const el = h(
    "header",
    { class: "shell-header navbar" },
    brand,
    switcher,
    picker,
    h("span", { class: "spacer" }),
    badge,
    actions,
    help,
    menu,
  );

  const current = () => repos?.find((r) => r.hash === filter.repo) ?? null;

  function create() {
    const repo = current();
    if (!repo || !ctx) return;
    // The hotkey has no tip to say why.
    if (isClosed(repo))
      return ctx.toast(sentence(t("api.notApproved")), "warning");
    const view = currentView(route);
    const after = afterCreate(filter, go);
    open(
      {
        ...ctx,
        onCreated: (card) => {
          if (view === "board") after(card);
        },
      },
      { repo: repo.hash },
    );
  }

  function layout() {
    const shown = links.filter(
      (l) => l.dataset.view !== "overview" || many(repos),
    );
    const items = [...shown, attention, newCard].filter(Boolean);
    const [folded, tail] = foldActions(items, media.matches);
    const head = [checker?.el, notify, ...folded].filter(Boolean);
    const view = route && currentView(route);
    setIcon(
      more.button,
      "more",
      folded.some((n) => n.dataset?.view === view),
    );
    const row = [...(head.length ? [more.el] : []), ...tail];
    const was = document.activeElement;
    const had = more.el.contains(was);
    // The same actions stay in place: one taken out while it is pressed gets no click.
    const sameHead = sameNodes(head, laid.head);
    const sameRow = sameNodes(row, laid.row);
    if (!sameHead) more.setItems(head);
    if (!sameRow) actions.replaceChildren(...row);
    laid = { head, row };
    // A redraw keeps focus in the More menu: on an action that moved back to
    // the row, else on the More button.
    if (!had || (sameHead && sameRow)) return;
    if (tail.includes(was)) was.focus();
    else if (head.length) more.button.focus();
  }

  // On the overview the picker names every repo, not one of them: its first
  // option says so, and picking a repo opens that repo's board.
  const allRepos = h(
    "option",
    { value: "", disabled: true },
    t("nav.allRepos"),
  );

  function paintPicker() {
    const list = repos ?? [];
    const wide = route && currentView(route) === "overview";
    const sig = JSON.stringify([
      wide,
      list.map((r) => [r.hash, r.name, r.review, r.needsRelink === true]),
    ]);
    if (sig !== listSig) {
      listSig = sig;
      select.replaceChildren(
        ...(wide ? [allRepos] : []),
        ...list.map((r) =>
          h(
            "option",
            { value: r.hash },
            r.needsRelink && !isClosed(r)
              ? t("board.relink.option", { name: r.name })
              : reviewOption(r),
          ),
        ),
      );
    }
    allRepos.selected = wide;
    const options = [...select.children].slice(wide ? 1 : 0);
    list.forEach(
      (r, i) => (options[i].selected = !wide && r.hash === filter.repo),
    );
    picker.hidden = list.length === 0;
  }

  function paintRepo() {
    const repo = current();
    const sig = JSON.stringify(repo);
    if (sig === repoSig) return;
    repoSig = sig;
    checker?.stop();
    checker = repo ? mergeCheckBadge(repo) : null;
    const mark =
      repo && needsAttention(repo)
        ? attentionAction(repo, settingsHash(repo.hash))
        : null;
    // The mark that already says so stays, so a press on it keeps its click.
    const same = (k) => attention?.getAttribute(k) === mark?.getAttribute(k);
    if (!same("aria-label") || !same("href")) attention = mark;
  }

  function paint() {
    if (!route) return;
    filter = repos?.length
      ? parseBoardQuery(route.query, repos)
      : { repo: null, type: [] };
    const view = currentView(route);
    // Read and empty: no repository yet, so what needs one is off.
    const none = repos !== null && repos.length === 0;
    brand.setAttribute("href", home(repos, viewHash("board", filter)));
    for (const link of links) {
      const mine = link.dataset.view;
      const off = none && REPO_VIEWS.includes(mine);
      if (mine !== "blocked") setNeedsRepo(link, t(NAV_LABELS[mine]), off);
      link.setAttribute("href", viewHash(mine, filter));
      if (mine === view) link.setAttribute("aria-current", "page");
      else link.removeAttribute("aria-current");
      setIcon(link, NAV_ICONS[mine], mine === view);
    }
    const closed = isClosed(current());
    setNeedsRepo(
      newCard,
      t("create.title"),
      none || closed,
      closed ? closedLabel(t("create.title")) : undefined,
    );
    if (!none && !current()) newCard.setAttribute("aria-disabled", "true");
    paintPicker();
    paintRepo();
    paintBlocked();
    layout();
  }

  function paintBlocked() {
    blockedCount.textContent = blocked > 0 ? String(blocked) : "";
    blockedCount.hidden = blocked === 0;
    const link = links.find((l) => l.dataset.view === "blocked");
    link.className = `icon-button nav-view${blocked > 0 ? " nav-hot" : ""}`;
    setNeedsRepo(
      link,
      blocked > 0 ? tn("nav.blockedCount", blocked) : t("label.blocked"),
      repos !== null && repos.length === 0,
    );
    const repo = current();
    if (repo && repo.hash !== counted) {
      counted = repo.hash;
      countBlocked();
    }
  }

  // Reads the current repo's blocked count; a failed or stale read keeps the last.
  async function countBlocked() {
    const repo = current();
    if (!repo || !api.counts) return;
    const turn = ++counts;
    let n;
    try {
      n = await api.counts({ repo: repo.hash });
    } catch {
      return;
    }
    if (turn !== counts || current()?.hash !== repo.hash) return;
    blocked = n?.blocked ?? 0;
    paintBlocked();
  }

  async function load() {
    const turn = ++loads;
    let next;
    try {
      next = await api.listRepos();
    } catch {
      return;
    }
    if (turn !== loads) return;
    repos = next;
    paint();
    countBlocked();
  }

  const unsubscribe = api.subscribe(load);
  media.addEventListener("change", layout);
  layout();

  return {
    el,
    show(next) {
      route = next.route;
      ctx = next.ctx ?? ctx;
      paint();
      const want = route.query.get("repo");
      const ws = api.workspace?.() ?? null;
      if (
        repos === null ||
        ws !== shownIn ||
        (want && !repos.some((r) => r.hash === want))
      ) {
        shownIn = ws;
        return load();
      }
    },
    href: (view) => viewHash(view, filter),
    create,
    setMenu(node) {
      if (node === menu) return;
      const had = menu.contains(document.activeElement);
      menu.replaceWith(node);
      menu = node;
      if (had) node.querySelector(".menu-button")?.focus();
    },
    stop() {
      loads++;
      unsubscribe();
      media.removeEventListener("change", layout);
      checker?.stop();
    },
  };
}
