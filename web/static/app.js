import { completeSignIn, safeNext, signOut, takeNext } from "./js/auth.js";
import { avatar, clear, h } from "./js/dom.js";
import { PUBLIC_ROUTES, go, onChange, parse } from "./js/router.js";
import { createStore } from "./js/store.js";
import { toast } from "./js/toast.js";
import * as authorizeView from "./js/views/authorize.js";
import * as boardView from "./js/views/board.js";
import * as signinView from "./js/views/signin.js";
import * as statusView from "./js/views/status.js";

const placeholder = {
  render(root) {
    root.append(
      h(
        "main",
        { class: "page" },
        h("p", { class: "placeholder" }, "The board is being dealt."),
      ),
    );
  },
};

const VIEWS = {
  signin: signinView,
  authorize: authorizeView,
  board: boardView,
  status: statusView,
  card: placeholder,
};

const store = createStore({ storage: localStorage });
const root = document.getElementById("app");
let cleanup = null;
let renders = 0;

function header(session) {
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
        "button",
        { type: "button", onClick: () => resetData(menu) },
        "Reset demo data",
      ),
      h("button", { type: "button", onClick: () => signOutNow() }, "Sign out"),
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
    menu,
  );
}

async function resetData(menu) {
  menu.open = false;
  await store.reset();
  toast("Demo data reset");
  render();
}

async function signOutNow() {
  signOut();
  await store.setSession(null);
  toast("Signed out");
  go("#/signin");
}

async function finishSignIn(route) {
  try {
    const session = completeSignIn(route.query);
    await store.setSession(session);
    toast(`Signed in as ${session.user.login}`);
    go(takeNext());
  } catch (err) {
    toast(err.message, "error");
    go("#/signin");
  }
}

async function render() {
  const turn = ++renders;
  const route = parse(location.hash);
  const session = await store.getSession();
  if (turn !== renders) return;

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

  cleanup?.();
  clear(root);
  if (session) root.append(header(session));
  const view = h("div", { class: "view" });
  root.append(view);
  cleanup =
    VIEWS[route.name].render(view, { store, session, route, go, toast }) ??
    null;
}

async function showVersion() {
  const el = document.getElementById("version");
  try {
    const res = await fetch("/api/version");
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const { version, commit } = await res.json();
    if (!version || !commit) throw new Error("incomplete version info");
    el.textContent = `cardout ${version} (${commit})`;
  } catch {
    el.textContent = "cardout version unavailable";
  }
}

onChange(render);
render();
showVersion();
