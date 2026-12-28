// Hash routes. parse() is pure; go/onChange touch location only when called.

// The Repo setup tabs, in the order they show; each is a /repo/settings/<tab> route.
export const SETUP_TABS = [
  "general",
  "rules",
  "agents",
  "tokens",
  "members",
  "access",
  "audit",
  "source",
  "issues",
  "data",
  "danger",
];

// The CardOut admin's tabs past the first, Overview, which is #/admin itself; each is a
// /admin/<tab> route, never under a workspace.
export const ADMIN_TABS = ["users", "repos", "workspaces", "audit", "alerts"];

const ROUTES = [
  [/^\/signin$/, "signin"],
  [/^\/overview$/, "overview"],
  [/^\/board$/, "board"],
  [/^\/deps$/, "deps"],
  [/^\/status\/(blocked|closed)$/, "status", ["status"]],
  [/^\/repo\/settings$/, "settings"],
  [
    new RegExp(`^/repo/settings/(${SETUP_TABS.join("|")})$`),
    "settings",
    ["tab"],
  ],
  [/^\/admin$/, "admin"],
  [new RegExp(`^/admin/(${ADMIN_TABS.join("|")})$`), "admin", ["tab"]],
  // A full key, or the short key CO-<ID> that app.js resolves to one.
  [/^\/card\/(CO-(?:[0-9A-F]{8}-)?\d+)$/, "card", ["key"]],
];

// A route may sit under /w/<slug>, the workspace it shows; workspace is null without one.
const WORKSPACE = /^\/w\/([a-z][a-z0-9-]{2,39})(?=[/?]|$)/;

export function parse(hash) {
  const raw = String(hash ?? "").replace(/^#/, "");
  const at = raw.indexOf("?");
  let path = at === -1 ? raw : raw.slice(0, at);
  const query = new URLSearchParams(at === -1 ? "" : raw.slice(at + 1));
  const ws = WORKSPACE.exec(path);
  const workspace = ws ? ws[1] : null;
  if (ws) path = path.slice(ws[0].length);
  for (const [pattern, name, keys = []] of ROUTES) {
    const m = pattern.exec(path);
    if (!m) continue;
    const params = Object.fromEntries(
      keys.map((k, i) => [k, decodeURIComponent(m[i + 1])]),
    );
    return { name, params, query, workspace };
  }
  return { name: "unknown", params: {}, query, workspace };
}

// `hash` under workspace `slug`, replacing any workspace it names.
export function scoped(hash, slug) {
  const raw = String(hash ?? "").replace(/^#/, "");
  const rest = raw.replace(WORKSPACE, "");
  return `#/w/${slug}${rest === "/" ? "" : rest}`;
}

// `hash` with no workspace in it.
export const unscoped = (hash) =>
  `#${String(hash ?? "")
    .replace(/^#/, "")
    .replace(WORKSPACE, "")}`;

// `hash` under workspace `slug`, or as it is when no workspace is shown (null).
export const inWorkspace = (hash, slug) => (slug ? scoped(hash, slug) : hash);

// The views that may handle a new filter themselves, without a remount.
const IN_PLACE = ["board", "deps"];

// Whether two routes show the same board or dependency flow of one workspace,
// so a change between them (a filter, a repo) can be handled by the view on
// screen.
export const sameView = (a, b) =>
  IN_PLACE.includes(a?.name) &&
  a.name === b?.name &&
  a.workspace === b.workspace;

export function go(hash) {
  location.hash = hash;
}

export function onChange(fn) {
  window.addEventListener("hashchange", fn);
  return () => window.removeEventListener("hashchange", fn);
}
