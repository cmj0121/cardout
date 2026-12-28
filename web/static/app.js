// The board's entry point: it asks the server who is signed in, routes each
// hash to its view, draws the navbar around it, follows the live stream and
// wires the hotkeys.
import {
  LOCAL_USER,
  avatarFace,
  fetchSession,
  lockOut,
  needsSignIn,
  safeNext,
  signOut,
  signinHash,
} from "./js/lib/auth.js";
import { createApi } from "./js/lib/api.js";
import { backgroundNotifier, notifyState } from "./js/lib/away.js";
import {
  avatar,
  clear,
  h,
  holdTips,
  iconAction,
  loadingIn,
  watchTips,
} from "./js/lib/dom.js";
import { menu } from "./js/lib/menu.js";
import { createHotkeys, openGuide } from "./js/lib/hotkeys.js";
import {
  LIVE_TEXT,
  createFollower,
  editing,
  trackDrag,
} from "./js/lib/live.js";
import {
  browserStorage,
  initLocale,
  onLocaleChange,
  t,
} from "./js/lib/i18n.js";
import {
  go,
  onChange,
  parse,
  sameView,
  scoped,
  unscoped,
} from "./js/lib/router.js";
import { isShortKey } from "./js/lib/cardkey.js";
import { toast } from "./js/lib/toast.js";
import * as adminView from "./js/views/admin.js";
import * as boardView from "./js/views/board.js";
import * as cardView from "./js/views/card.js";
import { sentence } from "./js/views/create.js";
import * as depsView from "./js/views/deps.js";
import { languageSelect } from "./js/views/language.js";
import { createNavbar } from "./js/views/navbar.js";
import { planBanner } from "./js/views/plan.js";
import * as overviewView from "./js/views/overview.js";
import * as settingsView from "./js/views/settings.js";
import * as signinView from "./js/views/signin.js";
import * as statusView from "./js/views/status.js";
import { switches, workspaceSwitcher } from "./js/views/workspace.js";

const VIEWS = {
  signin: signinView,
  overview: overviewView,
  board: boardView,
  deps: depsView,
  status: statusView,
  settings: settingsView,
  admin: adminView,
};

// A stored pick wins; else the browser's languages (zh-* → zh-TW, else en).
initLocale({
  doc: document,
  storage: browserStorage(),
  languages: navigator.languages?.length
    ? navigator.languages
    : [navigator.language],
});

// { authEnabled, user, locked? } from the server; null until the first answer.
let session = null;
// The caller's workspaces; with more than one, every view sits under #/w/<slug>.
let workspaces = [];

// A 401 means the session ended (expired, or signed out in another tab), or a
// service-mode server wants credentials the board does not have.
function unauthorized() {
  if (!session) return;
  session = lockOut(session);
  if (parse(location.hash).name !== "signin") go(signinHash(location.hash));
}

const api = createApi({ onUnauthorized: unauthorized });
// The old mock kept cards and its fake sign-in in this browser; both live on the server now.
// Blocked storage throws, and there is then nothing to clear.
try {
  for (const k of ["data", "version", "session"])
    localStorage.removeItem(`cardout.mock.${k}`);
} catch {
  // nothing to clear
}
const root = document.getElementById("app");
watchTips(document);
holdTips(document);
let cleanup = null;
let renders = 0;
// The list view on screen (overview, board, deps or status) and the last one the user chose.
const LISTS = ["overview", "board", "deps", "status"];
let mounted = null;
// The parsed route of `mounted`.
let mountedRoute = null;
let listHash = null;
// The version line: null while loading, false when unavailable.
let version = null;
let liveState = null;
// One node for the stream's state, kept in the navbar.
const badge = h("span", {
  class: "live",
  id: "live",
  role: "status",
  "aria-live": "polite",
  hidden: true,
});

function setLive(state) {
  liveState = state;
  badge.className = state ? `live live-${state}` : "live";
  badge.hidden = !state;
  badge.textContent = LIVE_TEXT[state] ?? "";
}

// A live redraw waits while a card is being dragged or input is being typed.
const dragging = trackDrag(document);
const live = createFollower({
  api,
  pickRepo: boardView.pickRepo,
  routes: ["board", "deps", "status", "settings"],
  wide: ["overview"],
  busy: () => dragging() || editing(document),
  onStatus: setLive,
  keepHidden: () => notifyState(window) === "on",
});
backgroundNotifier({ subscribe: api.subscribe, doc: document, win: window });

// The guide lists the hotkeys of the route on screen; a card modal is "card".
const guide = () =>
  openGuide(document.getElementById("guide"), {
    route: parse(location.hash).name,
  });

// The navbar stays mounted across views; its account menu is rebuilt only
// when the signed-in account changes (or whether it is a CardOut admin).
let switcher = workspaceSwitcher({ go });
let navbar = createNavbar({
  api,
  go,
  badge,
  switcher: switcher.el,
  onHelp: guide,
});
let menuFor;
// No shortcut applies until the session is known and signed in.
createHotkeys({
  doc: document,
  route: () => {
    const name = parse(location.hash).name;
    return !session || needsSignIn(session) || name === "signin" ? null : name;
  },
  env: {
    go,
    help: guide,
    href: (view) => navbar.href(view),
    create: () => navbar.create(),
  },
});

// user: the signed-in GitHub account, or null while sign-in is off.
function accountMenu(user) {
  const label = user
    ? t("menu.account", { login: user.login })
    : t("menu.menu");
  const items = [
    user?.admin &&
      iconAction("a", {
        name: "lock",
        label: t("menu.admin"),
        href: "#/admin",
      }),
    user &&
      iconAction("button", {
        name: "signout",
        label: t("menu.signOut"),
        onClick: () => signOutNow(false),
      }),
    user &&
      iconAction("button", {
        name: "trash",
        label: t("menu.forget"),
        className: "menu-forget",
        "aria-describedby": "menu-forget-hint",
        onClick: () => signOutNow(true),
      }),
  ].filter(Boolean);
  return menu({
    label,
    className: "account-menu",
    // Signed out, the trigger is a person, not a second More button.
    icon: "person",
    buttonClass: "menu-toggle",
    panelClass: "menu-items",
    id: "account-menu",
    content: user && [
      avatar(avatarFace(user.login), user.avatarUrl),
      h("span", { class: "login" }, user.login),
    ],
    items,
    head:
      user &&
      h(
        "p",
        { class: "menu-account" },
        h("span", { class: "menu-name" }, user.name),
        h(
          "span",
          { class: "menu-login" },
          t("menu.signedInAs", { login: user.login }),
        ),
      ),
    foot: [
      user &&
        h(
          "p",
          { class: "menu-hint", id: "menu-forget-hint" },
          t("menu.forgetHint"),
        ),
      h(
        "label",
        { class: "menu-language" },
        h("span", {}, t("lang.label")),
        languageSelect(),
      ),
      h("p", { class: "menu-version", id: "version" }, versionText()),
    ],
  }).el;
}

// After a session change: navigate, or re-render when already there.
function goFresh(hash) {
  if (location.hash === hash) render();
  else go(hash);
}

async function signOutNow(forgetToken) {
  try {
    await signOut(api, { forgetToken });
  } catch (err) {
    toast(sentence(err.message), "error");
    return;
  }
  session = { ...session, user: null };
  toast(forgetToken ? t("menu.forgotten") : t("menu.signedOut"));
  goFresh("#/signin");
}

async function render() {
  const turn = ++renders;
  const route = parse(location.hash);

  if (route.name === "signin") {
    if (!needsSignIn(session)) return go(safeNext(route.query.get("next")));
    const dialog = document.getElementById("dialog");
    if (dialog.open) dialog.close();
  } else if (needsSignIn(session)) {
    return go(signinHash(location.hash));
  }
  // The CardOut admin's panel is the server's, under no workspace; anyone else goes to the board.
  if (route.name === "admin") {
    if (!session.user?.admin) return go("#/board");
    if (route.workspace) return location.replace(unscoped(location.hash));
    switcher.paint(workspaces, api.workspace());
  }
  // With many workspaces the URL names the one shown: a hash without one stays in
  // the workspace on screen, and one the caller is not in falls back to the default.
  if (route.name !== "signin" && route.name !== "admin") {
    if (switches(workspaces)) {
      const want = route.workspace ?? api.workspace() ?? "default";
      const slug = workspaces.some((w) => w.slug === want) ? want : "default";
      if (route.workspace !== slug)
        return location.replace(scoped(location.hash, slug));
      api.setWorkspace(slug);
    } else api.setWorkspace(null);
    switcher.paint(workspaces, api.workspace());
  }
  // The landing page: the overview with many repos, else the board.
  if (route.name === "unknown") {
    const hash = await overviewView.landing(api);
    if (turn === renders) go(hash);
    return;
  }
  // Views name the human actor; with sign-in off that is "local".
  const ctx = { ...session, user: session.user ?? LOCAL_USER };

  // A short key CO-<ID> opens under its full key's URL, in the repo shown.
  if (route.name === "card" && isShortKey(route.params.key)) {
    const repo = cardView.shortKeyRepo(route.query, listHash);
    const card = await api
      .getCard(route.params.key, { repo })
      .catch(() => null);
    if (turn !== renders) return;
    if (card) return location.replace(cardView.cardHash(card.key, route.query));
  }

  if (route.name === "card") {
    const base =
      listHash ??
      cardView.baseHash(
        null,
        await api.getCard(route.params.key).catch(() => null),
      );
    if (turn !== renders) return;
    mount(ctx, base);
    return cardView.show({ api, session: ctx, route, go, toast }, { base });
  }

  cardView.hide();
  if (LISTS.includes(route.name)) listHash = location.hash;
  mount(ctx, location.hash);
}

// A slot under the navbar for the workspace's plan banner, filled once /plan answers; a
// workspace within its plan, or a failed read, leaves it empty.
function bannerSlot() {
  const slot = h("div", { class: "plan-banner-slot" });
  api
    .plan()
    .then((plan) => {
      const banner = planBanner(plan);
      if (banner) slot.append(banner);
    })
    .catch(() => {});
  return slot;
}

// Mounts the view for `hash`; the one already on screen is kept, so opening
// and closing a card modal leaves the board (and its scroll) as it was. A new
// filter on the same workspace's board or flow goes to the one on screen,
// which redraws in place, or asks for a remount by not answering true.
function mount(ctx, hash) {
  if (mounted === hash) return;
  const route = parse(hash);
  if (sameView(mountedRoute, route) && cleanup?.update?.(route) === true) {
    mounted = hash;
    mountedRoute = route;
    live.follow(route);
    navbar.show({ route, ctx: { api, session: ctx, toast, go } });
    return;
  }
  const shell = route.name !== "signin";
  if (shell) live.follow(route);
  else live.unwatch();
  cleanup?.();
  for (const child of [...root.children])
    if (child !== navbar.el) child.remove();
  if (shell) {
    const user = session.user
      ? `${session.user.login}${session.user.admin ? " admin" : ""}`
      : null;
    if (menuFor !== user) {
      menuFor = user;
      navbar.setMenu(accountMenu(session.user));
    }
    navbar.show({ route, ctx: { api, session: ctx, toast, go } });
    if (navbar.el.parentNode !== root) root.prepend(navbar.el);
    // The panel is no workspace's, so no workspace's plan banner sits over it.
    if (route.name !== "admin") root.append(bannerSlot());
  } else navbar.el.remove();
  const view = h("div", { class: "view" });
  root.append(view);
  cleanup =
    VIEWS[route.name].render(view, { api, session: ctx, route, go, toast }) ??
    null;
  mounted = LISTS.includes(route.name) ? hash : null;
  mountedRoute = LISTS.includes(route.name) ? route : null;
}

async function start() {
  const stop = loadingIn(root, t("load.app"));
  try {
    session = await fetchSession(api);
    if (!needsSignIn(session)) await loadWorkspaces();
  } catch (err) {
    clear(root);
    root.append(boardView.loadError(err, start));
    return;
  } finally {
    stop();
  }
  render();
}

// A failed read keeps the board as before workspaces: no switcher, every repo.
async function loadWorkspaces() {
  workspaces = await api.listWorkspaces().catch(() => []);
}

// A workspace created or deleted elsewhere changes the switcher.
api.subscribe(async (info) => {
  if (!info?.repos || !session || needsSignIn(session)) return;
  const before = JSON.stringify(workspaces);
  await loadWorkspaces();
  if (JSON.stringify(workspaces) !== before) render();
});

async function showVersion() {
  try {
    const res = await fetch("/api/version");
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const { version, commit } = await res.json();
    if (!version || !commit) throw new Error("incomplete version info");
    setVersion(`cardout ${version} (${commit})`);
  } catch {
    setVersion(false);
  }
}

function versionText() {
  if (version === null) return t("menu.versionLoading");
  return version === false ? t("menu.versionUnavailable") : version;
}

function setVersion(next) {
  version = next;
  const el = document.getElementById("version");
  if (el) el.textContent = versionText();
}

// A new language redraws everything on screen in it, with no reload: the
// navbar and its menu are rebuilt, and the view (and card modal) remounted.
onLocaleChange(() => {
  setLive(liveState);
  const old = navbar;
  switcher = workspaceSwitcher({ go });
  navbar = createNavbar({
    api,
    go,
    badge,
    switcher: switcher.el,
    onHelp: guide,
  });
  old.stop();
  if (old.el.parentNode) old.el.replaceWith(navbar.el);
  menuFor = undefined;
  mounted = null;
  mountedRoute = null;
  // An open card modal closes first, so render() opens a fresh one.
  Promise.resolve(cardView.hide()).then(() => session && render());
});

onChange(() => session && render());
start();
showVersion();
