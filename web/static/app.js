import {
  LOCAL_USER,
  avatarFace,
  fetchSession,
  lockOut,
  needsSignIn,
  safeNext,
  signOut,
  signinHash,
} from "./js/auth.js";
import { createApi } from "./js/api.js";
import { avatar, clear, h, icon, loadingIn } from "./js/dom.js";
import { LIVE_TEXT, createFollower, editing, trackDrag } from "./js/live.js";
import { go, onChange, parse } from "./js/router.js";
import { toast } from "./js/toast.js";
import * as boardView from "./js/views/board.js";
import * as cardView from "./js/views/card.js";
import { sentence } from "./js/views/create.js";
import * as settingsView from "./js/views/settings.js";
import * as signinView from "./js/views/signin.js";
import * as statusView from "./js/views/status.js";

const VIEWS = {
  signin: signinView,
  board: boardView,
  status: statusView,
  settings: settingsView,
};

// { authEnabled, user, locked? } from the server; null until the first answer.
let session = null;

// A 401 means the session ended (expired, or signed out in another tab), or a
// service-mode server wants credentials the board does not have.
function unauthorized() {
  if (!session) return;
  session = lockOut(session);
  if (parse(location.hash).name !== "signin") go(signinHash(location.hash));
}

const api = createApi({ onUnauthorized: unauthorized });
// The old mock kept cards and its fake sign-in in this browser; both live on the server now.
localStorage.removeItem("cardout.mock.data");
localStorage.removeItem("cardout.mock.version");
localStorage.removeItem("cardout.mock.session");
const root = document.getElementById("app");
let cleanup = null;
let renders = 0;
// The list view on screen (board or status) and the last one the user chose.
let mounted = null;
let listHash = null;
let versionText = "cardout version loading…";
// One node for the stream's state, moved into each new header.
const badge = h("span", {
  class: "live",
  id: "live",
  role: "status",
  "aria-live": "polite",
  hidden: true,
});

function setLive(state) {
  badge.className = state ? `live live-${state}` : "live";
  badge.hidden = !state;
  badge.textContent = LIVE_TEXT[state] ?? "";
}

// A live redraw waits while a card is being dragged or input is being typed.
const dragging = trackDrag(document);
const live = createFollower({
  api,
  pickRepo: boardView.pickRepo,
  routes: ["board", "status", "settings"],
  busy: () => dragging() || editing(document),
  onStatus: setLive,
});

// The GitHub photo over initials; the initials stay when the photo cannot load.
function accountAvatar(user) {
  const el = avatar(avatarFace(user.login));
  if (user.avatarUrl) {
    const photo = h("img", {
      class: "avatar-photo",
      src: user.avatarUrl,
      alt: "",
      width: 32,
      height: 32,
      referrerpolicy: "no-referrer",
      onError: () => photo.remove(),
    });
    el.append(photo);
  }
  return el;
}

// user: the signed-in GitHub account, or null while sign-in is off.
function header(user, repo) {
  const close = () => (menu.open = false);
  const menu = h(
    "details",
    { class: "menu" },
    h(
      "summary",
      {
        class: "menu-toggle",
        "aria-label": user ? `Account menu for ${user.login}` : "Menu",
      },
      user
        ? [accountAvatar(user), h("span", { class: "login" }, user.login)]
        : icon("more"),
    ),
    h(
      "div",
      { class: "menu-items" },
      user &&
        h(
          "p",
          { class: "menu-account" },
          h("span", { class: "menu-name" }, user.name),
          h("span", { class: "menu-login" }, `Signed in as ${user.login}`),
        ),
      h(
        "a",
        { href: boardView.settingsHash(repo), onClick: close },
        "Repo setup",
      ),
      user &&
        h(
          "button",
          { type: "button", onClick: () => signOutNow(false) },
          "Sign out",
        ),
      user &&
        h(
          "button",
          {
            type: "button",
            class: "menu-forget",
            "aria-describedby": "menu-forget-hint",
            onClick: () => signOutNow(true),
          },
          "Sign out and forget my GitHub token",
        ),
      user &&
        h(
          "p",
          { class: "menu-hint", id: "menu-forget-hint" },
          "Also unlinks it from repositories imported from GitHub; private ones stop reading until they get a token again.",
        ),
      h("p", { class: "menu-version", id: "version" }, versionText),
    ),
  );
  return h(
    "header",
    { class: "shell-header" },
    h(
      "a",
      { class: "brand", href: "#/board" },
      h("img", { src: "logo.svg", alt: "", width: 28, height: 28 }),
      "CardOut",
    ),
    h("span", { class: "spacer" }),
    badge,
    menu,
  );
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
  toast(forgetToken ? "Signed out and forgot your GitHub token" : "Signed out");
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
  if (route.name === "unknown") return go("#/board");
  // Views name the human actor; with sign-in off that is "local" (PLAN D5).
  const ctx = { ...session, user: session.user ?? LOCAL_USER };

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
  if (route.name === "board" || route.name === "status")
    listHash = location.hash;
  mount(ctx, location.hash);
}

// Mounts the view for `hash`; the one already on screen is kept, so opening
// and closing a card modal leaves the board (and its scroll) as it was.
function mount(ctx, hash) {
  if (mounted === hash) return;
  const route = parse(hash);
  const shell = route.name !== "signin";
  if (shell) live.follow(route);
  else live.unwatch();
  cleanup?.();
  clear(root);
  if (shell) root.append(header(session.user, route.query.get("repo")));
  const view = h("div", { class: "view" });
  root.append(view);
  cleanup =
    VIEWS[route.name].render(view, { api, session: ctx, route, go, toast }) ??
    null;
  mounted = route.name === "board" || route.name === "status" ? hash : null;
}

async function start() {
  const stop = loadingIn(root, "Loading CardOut…");
  try {
    session = await fetchSession(api);
  } catch (err) {
    clear(root);
    root.append(boardView.loadError(err, start));
    return;
  } finally {
    stop();
  }
  render();
}

async function showVersion() {
  try {
    const res = await fetch("/api/version");
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const { version, commit } = await res.json();
    if (!version || !commit) throw new Error("incomplete version info");
    setVersion(`cardout ${version} (${commit})`);
  } catch {
    setVersion("cardout version unavailable");
  }
}

function setVersion(text) {
  versionText = text;
  const el = document.getElementById("version");
  if (el) el.textContent = text;
}

onChange(() => session && render());
start();
showVersion();
