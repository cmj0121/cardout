// Hash routes. parse() is pure; go/onChange touch location only when called.
const ROUTES = [
  [/^\/signin$/, "signin"],
  [/^\/overview$/, "overview"],
  [/^\/board$/, "board"],
  [/^\/status\/(blocked|closed)$/, "status", ["status"]],
  [/^\/repo\/settings$/, "settings"],
  [
    /^\/repo\/settings\/(general|rules|agents|members|access|source|issues|data|danger)$/,
    "settings",
    ["tab"],
  ],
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

export function go(hash) {
  location.hash = hash;
}

export function onChange(fn) {
  window.addEventListener("hashchange", fn);
  return () => window.removeEventListener("hashchange", fn);
}
