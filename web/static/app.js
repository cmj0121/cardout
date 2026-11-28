import {
  completeSignIn,
  loadSession,
  safeNext,
  saveSession,
  signOut,
  takeNext,
} from "./js/auth.js";
import { createApi } from "./js/api.js";
import { avatar, clear, h } from "./js/dom.js";
import { LIVE_TEXT, createFollower, editing, trackDrag } from "./js/live.js";
import { PUBLIC_ROUTES, go, onChange, parse } from "./js/router.js";
import { toast } from "./js/toast.js";
import * as authorizeView from "./js/views/authorize.js";
import * as boardView from "./js/views/board.js";
import * as cardView from "./js/views/card.js";
import * as settingsView from "./js/views/settings.js";
import * as signinView from "./js/views/signin.js";
import * as statusView from "./js/views/status.js";

const VIEWS = {
  signin: signinView,
  authorize: authorizeView,
  board: boardView,
  status: statusView,
  settings: settingsView,
};

const api = createApi();
// The old mock kept cards in this browser; cards now live on the server.
localStorage.removeItem("cardout.mock.data");
localStorage.removeItem("cardout.mock.version");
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

function header(session, repo) {
  const menu = h(
    "details",
    { class: "menu" },
    h(
      "summary",
      {
        class: "menu-toggle",
        "aria-label": `Account menu for ${session.user.login}`,
      },
      avatar(session.user),
      h("span", { class: "login" }, session.user.login),
    ),
    h(
      "div",
      { class: "menu-items" },
      h(
        "a",
        {
          href: boardView.settingsHash(repo),
          onClick: () => (menu.open = false),
        },
        "Repo setup",
      ),
      h("button", { type: "button", onClick: () => signOutNow() }, "Sign out"),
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

function signOutNow() {
  signOut();
  saveSession(localStorage, null);
  toast("Signed out");
  goFresh("#/signin");
}

function finishSignIn(route) {
  try {
    const session = completeSignIn(route.query);
    saveSession(localStorage, session);
    toast(`Signed in as ${session.user.login}`);
    goFresh(takeNext());
  } catch (err) {
    toast(err.message, "error");
    go("#/signin");
  }
}

async function render() {
  const turn = ++renders;
  const route = parse(location.hash);
  const session = loadSession(localStorage);

  if (route.name === "callback") return finishSignIn(route);
  if (!session && !PUBLIC_ROUTES.includes(route.name)) {
    const next = location.hash
      ? `?next=${encodeURIComponent(location.hash)}`
      : "";
    return go(`#/signin${next}`);
  }
  if (session && route.name === "signin")
    return go(safeNext(route.query.get("next")));
  if (route.name === "unknown") return go("#/board");

  if (route.name === "card") {
    const base =
      listHash ??
      cardView.baseHash(
        null,
        await api.getCard(route.params.key).catch(() => null),
      );
    if (turn !== renders) return;
    mount(session, base);
    return cardView.show({ api, session, route, go, toast }, { base });
  }

  cardView.hide();
  if (route.name === "board" || route.name === "status")
    listHash = location.hash;
  mount(session, location.hash);
}

// Mounts the view for `hash`; the one already on screen is kept, so opening
// and closing a card modal leaves the board (and its scroll) as it was.
function mount(session, hash) {
  if (mounted === hash) return;
  const route = parse(hash);
  if (session) live.follow(route);
  else live.unwatch();
  cleanup?.();
  clear(root);
  if (session) root.append(header(session, route.query.get("repo")));
  const view = h("div", { class: "view" });
  root.append(view);
  cleanup =
    VIEWS[route.name].render(view, { api, session, route, go, toast }) ?? null;
  mounted = route.name === "board" || route.name === "status" ? hash : null;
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

onChange(render);
render();
showVersion();
