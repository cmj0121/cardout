// Hash routes, see PLAN D3. parse() is pure; go/onChange touch location only when called.
const ROUTES = [
  [/^\/signin$/, "signin"],
  [/^\/oauth\/github\/authorize$/, "authorize"],
  [/^\/oauth\/github\/callback$/, "callback"],
  [/^\/board$/, "board"],
  [/^\/status\/(blocked|closed)$/, "status", ["status"]],
  [/^\/repo\/settings$/, "settings"],
  [/^\/card\/(CO-[0-9A-F]{8}-\d+)$/, "card", ["key"]],
];

export const PUBLIC_ROUTES = ["signin", "authorize", "callback"];

export function parse(hash) {
  const raw = String(hash ?? "").replace(/^#/, "");
  const at = raw.indexOf("?");
  const path = at === -1 ? raw : raw.slice(0, at);
  const query = new URLSearchParams(at === -1 ? "" : raw.slice(at + 1));
  for (const [pattern, name, keys = []] of ROUTES) {
    const m = pattern.exec(path);
    if (!m) continue;
    const params = Object.fromEntries(
      keys.map((k, i) => [k, decodeURIComponent(m[i + 1])]),
    );
    return { name, params, query };
  }
  return { name: "unknown", params: {}, query };
}

export function go(hash) {
  location.hash = hash;
}

export function onChange(fn) {
  window.addEventListener("hashchange", fn);
  return () => window.removeEventListener("hashchange", fn);
}
