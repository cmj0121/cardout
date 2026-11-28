// Client for the server's card API (README "Card API"). Every method returns a
// Promise; failures reject with an ApiError carrying the server's error code.

export class ApiError extends Error {
  constructor(code, message, status) {
    super(message);
    this.name = "ApiError";
    this.code = code;
    this.status = status;
  }
}

const NETWORK_MESSAGE = "cannot reach the CardOut server";

const asList = (value) => (value == null ? [] : [value].flat());

export function createApi({
  fetchFn = globalThis.fetch,
  base = "/api/v1",
} = {}) {
  const listeners = new Set();

  async function request(method, path, body) {
    let res;
    try {
      res = await fetchFn.call(globalThis, base + path, {
        method,
        headers: {
          Accept: "application/json",
          "Content-Type": "application/json",
        },
        body: body === undefined ? undefined : JSON.stringify(body),
      });
    } catch {
      throw new ApiError("network", NETWORK_MESSAGE, 0);
    }
    const data = await res.json().catch(() => null);
    if (!res.ok) {
      const err = data?.error;
      throw new ApiError(
        err?.code ?? "http",
        err?.message ?? `request failed with HTTP ${res.status}`,
        res.status,
      );
    }
    return data;
  }

  const read = (path) => request("GET", path);

  async function write(method, path, body) {
    const out = await request(method, path, body);
    for (const fn of listeners) fn();
    return out;
  }

  const repoPath = (hash) => `/repos/${encodeURIComponent(hash)}`;
  const cardPath = (key) => `/cards/${encodeURIComponent(key)}`;

  const orNull = (pred) => (err) => {
    if (pred(err)) return null;
    throw err;
  };

  return {
    listRepos: () => read("/repos"),

    createRepo: ({ name, hash } = {}) =>
      write("POST", "/repos", hash ? { name, hash } : { name }),

    listCards({ repo, status, type } = {}) {
      const q = new URLSearchParams();
      for (const s of asList(status)) q.append("status", s);
      for (const t of asList(type)) q.append("type", t);
      const qs = String(q);
      return read(`${repoPath(repo)}/cards${qs ? `?${qs}` : ""}`);
    },

    counts: ({ repo } = {}) => read(`${repoPath(repo)}/counts`),

    rules: ({ repo } = {}) =>
      read(`${repoPath(repo)}/rules`).catch(orNull((e) => e.status === 404)),

    getCard: (key) =>
      read(cardPath(key)).catch(orNull((e) => e.code === "not_found")),

    getAncestors: (key) => read(`${cardPath(key)}/ancestors`),

    getTree: (key) => read(`${cardPath(key)}/tree`),

    createCard: ({ repo, ...card } = {}) =>
      write("POST", `${repoPath(repo)}/cards`, card),

    updateCard: (key, patch) => write("PATCH", cardPath(key), patch),

    moveCard: (key, target) => write("POST", `${cardPath(key)}/move`, target),

    comment: (key, text) =>
      write("POST", `${cardPath(key)}/comments`, { text }),

    close: (key, text) => write("POST", `${cardPath(key)}/close`, { text }),

    unblock: (key, to, text) =>
      write("POST", `${cardPath(key)}/unblock`, { to, text }),

    subscribe(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },

    watch: () => () => {},
  };
}
