// What the form needs from a typed git URL: its host (to offer a GitHub token)
// and the owner/repo default name. The server alone validates the URL.
export function parseRepoURL(raw) {
  const s = String(raw ?? "").trim();
  const scp = /^[^@/:]+@([^/:]+):(.*)$/.exec(s);
  let host;
  let path;
  if (scp && !s.includes("://")) [, host, path] = scp;
  else {
    try {
      ({ hostname: host, pathname: path } = new URL(s));
    } catch {
      return null;
    }
  }
  host = host.toLowerCase();
  const parts = path
    .replace(/\/+$/, "")
    .replace(/\.git$/i, "")
    .split("/")
    .filter(Boolean);
  if (!host || parts.length < 2) return null;
  return {
    host,
    github: host === "github.com",
    displayName: parts.slice(-2).join("/"),
  };
}
