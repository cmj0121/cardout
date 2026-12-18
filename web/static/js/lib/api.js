// Client for the server's card API (docs/api.md). Every method returns a
// Promise; failures reject with an ApiError carrying the server's error code.
import { t } from "./i18n.js";
import { connect, joinTouched, touchedBy } from "./live.js";

// retryAfter is a 429's Retry-After in seconds, null without one.
export class ApiError extends Error {
  constructor(code, message, status, retryAfter = null) {
    super(message);
    this.name = "ApiError";
    this.code = code;
    this.status = status;
    this.retryAfter = retryAfter;
  }
}

// A 429's Retry-After as whole seconds, null when it names none.
const retryAfter = (res) => {
  const secs = Number.parseInt(res.headers?.get?.("Retry-After") ?? "", 10);
  return res.status === 429 && secs >= 0 ? secs : null;
};

// How often a live change held back by busy() checks again.
const HOLD_MS = 500;
// How long an own write waits for the one live change it causes (its echo).
const ECHO_MS = 2000;
const REPOS = Symbol("repos");
// The most pages a list is followed through: far beyond any board's cards.
const MAX_PAGES = 1000;

const movedKeys = (out) => (Array.isArray(out) ? out.map((c) => c.key) : []);

const asList = (value) => (value == null ? [] : [value].flat());

export function createApi({
  fetchFn = globalThis.fetch,
  base = "/api/v1",
  connectFn = connect,
  onUnauthorized = () => {},
} = {}) {
  const listeners = new Set();
  // info.repos is true when the change was to the repositories themselves
  // (one registered, renamed or deleted), as the follower needs to know.
  // info.touched, set only for live changes, are the keys of the cards to read
  // again when that shows all that changed (live.js touchedBy); without it,
  // as after an own write, a subscriber reads everything again.
  const notify = (info = { repos: false }) => {
    for (const fn of listeners) fn(info);
  };
  let stopWatch = null;
  // The workspace slug the board shows, set only while the caller has more than one;
  // null is the default workspace, as before workspaces.
  let workspace = null;
  // The server serves the default workspace under base and any other under base/w/<slug>.
  const scope = () =>
    workspace == null || workspace === "default"
      ? base
      : `${base}/w/${encodeURIComponent(workspace)}`;
  // Echoes still expected: card key (or REPOS) → one expiry time per own write.
  const expected = new Map();

  // scoped: the path is the shown workspace's; else it is the server's own (session,
  // workspaces).
  const request = (method, path, body, scoped = true) =>
    send(method, (scoped ? scope() : base) + path, body);

  // → the response to a request that succeeded; rejects with an ApiError otherwise. A 401
  // means sign-in is on and the session is gone. A raw body (a File or Blob) is sent as it
  // is, any other as JSON.
  async function fetchOk(method, url, body, raw = false) {
    let res;
    try {
      res = await fetchFn.call(globalThis, url, {
        method,
        headers: {
          Accept: "application/json",
          "Content-Type": "application/json",
        },
        body: body === undefined || raw ? body : JSON.stringify(body),
      });
    } catch {
      throw new ApiError("network", t("api.network"), 0);
    }
    if (res.ok) return res;
    const data = await res.json().catch(() => null);
    if (res.status === 401) onUnauthorized();
    const err = data?.error;
    throw new ApiError(
      err?.code ?? "http",
      err?.code === "not_approved"
        ? t("api.notApproved")
        : (err?.message ?? t("api.http", { status: res.status })),
      res.status,
      retryAfter(res),
    );
  }

  async function send(method, url, body) {
    const res = await fetchOk(method, url, body);
    return res.json().catch(() => null);
  }

  const read = (path, scoped = true) => request("GET", path, undefined, scoped);

  // → { data, next }: a read of the shown workspace's path and the X-Next-Cursor of its
  // page, null on the last one.
  async function readPage(path) {
    const res = await fetchOk("GET", scope() + path);
    const data = await res.json().catch(() => null);
    return { data, next: res.headers?.get?.("X-Next-Cursor") || null };
  }

  // → the items of every page of the list at path with query q, read a page at a time while
  // the server names a next one; a cursor seen before, or MAX_PAGES pages, ends it.
  async function readAll(path, q) {
    const items = [];
    const seen = new Set();
    let cursor = null;
    for (let n = 0; n < MAX_PAGES; n++) {
      const page = new URLSearchParams(q);
      if (cursor) page.set("cursor", cursor);
      const qs = String(page);
      const { data, next } = await readPage(`${path}${qs ? `?${qs}` : ""}`);
      if (!Array.isArray(data)) return n === 0 ? data : items;
      items.push(...data);
      if (!next || seen.has(next)) break;
      seen.add(next);
      cursor = next;
    }
    return items;
  }

  // The shown workspace's board file, named as the server's Content-Disposition says.
  async function exportWorkspace() {
    const res = await fetchOk("GET", `${scope()}/export`);
    const named = /filename="([^"]+)"/.exec(
      res.headers?.get("Content-Disposition") ?? "",
    );
    const date = new Date().toISOString().slice(0, 10);
    return {
      blob: await res.blob(),
      filename: named?.[1] ?? `cardout-${workspace ?? "default"}-${date}.json`,
    };
  }

  // Imports file, a cardout-board file, into the shown workspace; dryRun answers the preview
  // only, replace replaces the repositories already there and needs confirm, the workspace's
  // slug. A written import publishes one repos change, its expected echo.
  async function importWorkspace(
    file,
    { dryRun = false, replace = false, confirm } = {},
  ) {
    const q = new URLSearchParams();
    if (dryRun) q.set("dry_run", "true");
    if (replace) {
      q.set("on_conflict", "replace");
      q.set("confirm", confirm ?? "");
    }
    const query = q.toString();
    const res = await fetchOk(
      "POST",
      `${scope()}/import${query ? `?${query}` : ""}`,
      file,
      true,
    );
    const out = await res.json().catch(() => null);
    if (!dryRun) {
      expected.set(REPOS, [...pending(REPOS), Date.now() + ECHO_MS]);
      notify();
    }
    return out;
  }

  // touched(out) → the card keys the write changed, or one REPOS per repos change.
  async function write(method, path, body, touched, scoped = true) {
    const out = await request(method, path, body, scoped);
    const until = Date.now() + ECHO_MS;
    for (const k of touched(out)) expected.set(k, [...pending(k), until]);
    notify();
    return out;
  }

  const pending = (k) => (expected.get(k) ?? []).filter((t) => t > Date.now());

  // The server publishes one change per write, so a change is an own write's
  // echo when each of its keys still expects one; it uses those up.
  function consume(keys) {
    if (keys.length === 0 || new Set(keys).size !== keys.length) return false;
    const left = keys.map(pending);
    if (left.some((l) => l.length === 0)) return false;
    keys.forEach((k, i) => {
      if (left[i].length > 1) expected.set(k, left[i].slice(1));
      else expected.delete(k);
    });
    return true;
  }

  // A burst is dropped only when every change in it is an echo: "cards" on own
  // card keys, or "repos" after an own createRepo. Others fire as usual.
  const isEcho = (changes) =>
    changes.length > 0 &&
    changes
      .map(({ kind, keys = [] }) =>
        kind === "cards" ? consume(keys) : kind === "repos" && consume([REPOS]),
      )
      .every(Boolean);

  const repoPath = (hash) => `/repos/${encodeURIComponent(hash)}`;
  const cardPath = (key) => `/cards/${encodeURIComponent(key)}`;
  const memberPath = (id) => `/members/${encodeURIComponent(id)}`;

  // The CardOut admin's routes are the server's own, whichever workspace is shown.
  const adminPath = (path) => `/admin/${path}`;
  const userPath = (id) => adminPath(`users/${encodeURIComponent(id)}`);
  // A page of an admin list: params { q, limit, offset, ...filters }, the empty ones left out.
  const adminList = (path, params = {}) => {
    const q = new URLSearchParams();
    for (const [k, v] of Object.entries(params))
      if (v != null && v !== "") q.set(k, String(v));
    const qs = String(q);
    return read(adminPath(path) + (qs ? `?${qs}` : ""), false);
  };
  // An admin write changes no card or repository the board shows, so none expects an echo.
  const adminWrite = (method, path, body) => request(method, path, body, false);

  const orNull = (pred) => (err) => {
    if (pred(err)) return null;
    throw err;
  };

  return {
    session: () => read("/session", false),

    // → 204; forgetToken also unlinks the GitHub token from picker imports.
    logout: ({ forgetToken = false } = {}) =>
      send("POST", "/auth/logout", { forgetToken }),

    // → { repos, nextPage }; 404 not_found while GitHub sign-in is off.
    githubRepos: ({ page = 1 } = {}) => read(`/github/repos?page=${page}`),

    // → { results } in the order of fullNames, one per repo; each created or
    // linked repo publishes its own repos change, so each is an expected echo.
    importRepos: (fullNames) =>
      write("POST", "/github/import", { repos: fullNames }, (out) =>
        (out?.results ?? [])
          .filter((r) => r.status === "created" || r.status === "linked")
          .map(() => REPOS),
      ),

    // The CardOut admin's reads of the whole server (docs/api.md "CardOut admins"). Lists take
    // { q, limit, offset } and their filters and answer { <items>: [...], total }.
    // → { users: { total, deactivated }, workspaces: { total, grace, readOnly },
    // repos: { total, unreadable }, pendingRepos, cards, sessions, agentTokens }.
    adminOverview: () => read(adminPath("overview"), false),

    // { q, state: "active" | "deactivated", limit, offset } → { users, total }.
    adminUsers: (params) => adminList("users", params),

    // → the user with protected, workspaces [{ slug, name, role, soleOwner }] and borrowing
    // [{ hash, name, workspace }].
    adminUser: (id) => read(userPath(id), false),

    // → the user; conflict for a CardOut admin or the server's owner.
    deactivateUser: (id) => adminWrite("POST", `${userPath(id)}/deactivate`),

    reactivateUser: (id) => adminWrite("POST", `${userPath(id)}/reactivate`),

    // Ends every session of the user; → { ended }.
    signOutUser: (id) => adminWrite("POST", `${userPath(id)}/signout`),

    // { q, workspace, status, review, limit, offset } → { repos: [{ hash, name, url, workspace,
    // readStatus, lastReadError, lastCheckAt, tokenSource, linkDeactivated,
    // review, reviewRequestedBy, reviewRequestedAt, reviewedBy, reviewedAt }], total }.
    adminRepos: (params) => adminList("repos", params),

    // Approves or rejects the repository at `url`, the one the admin was shown; → it as
    // adminRepos lists it. conflict when its URL is another by now.
    approveRepo: (hash, url) =>
      adminWrite(
        "POST",
        adminPath(`repos/${encodeURIComponent(hash)}/approve`),
        { url },
      ),
    rejectRepo: (hash, url) =>
      adminWrite(
        "POST",
        adminPath(`repos/${encodeURIComponent(hash)}/reject`),
        { url },
      ),

    // { q, limit, offset } → { workspaces: [{ workspace, name, createdAt, owners, plan, usage,
    // state, graceUntil }], total }.
    adminWorkspaces: (params) => adminList("workspaces", params),

    // → { plans: [{ name, maxRepos, maxMembers, maxCards, builtin, workspaces }] }.
    adminPlans: () => read(adminPath("plans"), false),

    // The server-wide audit log, in the shape of audit().
    adminAudit: (before) =>
      read(
        adminPath(
          before ? `audit?before=${encodeURIComponent(before)}` : "audit",
        ),
        false,
      ),

    // → { channels: ["slack", "telegram"] }: the alert channels that are on, never their settings.
    alertChannels: () => read(adminPath("alerts"), false),

    // Sends each channel a test message once; → { results: [{ channel, ok, reason }] }. A
    // repeat within 10 s answers rate_limited with retryAfter; no channel on, conflict.
    testAlerts: () => adminWrite("POST", adminPath("alerts/test")),

    // Defines plan `name` or changes its limits { maxRepos, maxMembers, maxCards }: a limit
    // left out is none, so send every one it keeps. → the plan.
    setPlan: (name, limits) =>
      adminWrite("PUT", adminPath(`plans/${encodeURIComponent(name)}`), limits),

    // Puts workspace `slug` on plan `plan`; → its plan, usage and state, as plan() answers.
    assignPlan: (slug, plan) =>
      adminWrite("PUT", adminPath(`w/${encodeURIComponent(slug)}/plan`), {
        plan,
      }),

    // → [{ slug, name, role, createdAt }]: the default workspace first, then
    // the caller's.
    listWorkspaces: () => read("/workspaces", false),

    // The board shows workspace `slug`: every later call goes to its routes; null is
    // the default workspace.
    setWorkspace(slug) {
      workspace = slug ?? null;
    },

    workspace: () => workspace,

    createWorkspace: ({ slug, name } = {}) =>
      write(
        "POST",
        "/workspaces",
        { slug, ...(name ? { name } : {}) },
        () => [REPOS],
        false,
      ),

    // Deletes the workspace with every repo and card in it; → null (204).
    deleteWorkspace: (slug, confirm) =>
      write(
        "DELETE",
        `/w/${encodeURIComponent(slug)}`,
        { confirm },
        () => [REPOS],
        false,
      ),

    listRepos: () => read("/repos"),

    // → { workspace, plan: { name, maxRepos, maxMembers, maxCards }, usage: { repos,
    // members, cards }, state, graceUntil } for the workspace shown; a null limit is none.
    plan: () => read("/plan"),

    // The shown workspace's members, [{ userId, login, role }], owners first; owners and
    // admins only. Member and grant writes publish no card or repos change, so none
    // expects an echo.
    listMembers: () => read("/members"),

    // Adds GitHub account `login` as `role` at once; → the member (201).
    addMember: ({ login, role }) =>
      write("POST", "/members", { login, role }, () => []),

    setMemberRole: (userId, role) =>
      write("PATCH", memberPath(userId), { role }, () => []),

    // Removes the member and takes their grants back; → null (204).
    removeMember: (userId) =>
      write("DELETE", memberPath(userId), undefined, () => []),

    // → [{ subjectKind, subject, repo, access }]; owners and admins only.
    listGrants: () => read("/grants"),

    // Gives member `subject` (a GitHub user id, as a string) `access` on `repo`.
    setGrant: ({ subject, repo, access }) =>
      write("PUT", "/grants", { subject, repo, access }, () => []),

    // Takes member `subject`'s grant of `repo` back; → null (204).
    removeGrant: ({ subject, repo }) =>
      write("DELETE", "/grants", { subject, repo }, () => []),

    // → { configured, installation }: whether the server has a GitHub App, and the
    // installation linked to the workspace shown ({ installationId, account, createdAt })
    // or null; owners and admins only.
    installation: () => read("/installation"),

    // Starts an install of the GitHub App; → { url } of its install page, whose one-time
    // state is bound to this session and the workspace shown.
    startInstallation: () =>
      write("POST", "/installation/start", undefined, () => []),

    // Links the installation GitHub sent back, with that install's state; → the installation.
    linkInstallation: ({ installationId, state }) =>
      write("POST", "/installation", { installationId, state }, () => []),

    // → { entries: [{ seq, at, actor: { kind, name, member? }, action, detail }], next } of
    // the shown workspace's audit log, newest first, from before `before` (a seq) when given;
    // next is the before of the next page, null on the last. Owners and admins only.
    audit: (before) =>
      read(before ? `/audit?before=${encodeURIComponent(before)}` : "/audit"),

    // → { blob, filename }: the shown workspace as a cardout-board file to save, named
    // cardout-<slug>-<date>.json. Owners and admins only.
    exportWorkspace,

    // (file, { dryRun, replace, confirm }) → { dryRun, added, replaced, refused, repos,
    // cards }: added and replaced list { hash, name, url, cards, currentCards, review }, refused why it
    // would be refused. Owners and admins only; a file over 50 MiB answers too_large.
    importWorkspace,

    // → the caller's own agent tokens in the workspace shown, without their values.
    listTokens: () => read("/tokens"),

    // body: { name, access, allRepos? , repos?, expiresInDays? } → the token with its
    // value in `token`, shown this once.
    createToken: (body) => write("POST", "/tokens", body, () => []),

    // Revokes the caller's token `id` at once; → null (204).
    revokeToken: (id) =>
      write("DELETE", `/tokens/${encodeURIComponent(id)}`, undefined, () => []),

    // The token goes out once and never comes back: a repo carries only hasToken.
    // A repo added goes to the workspace shown.
    createRepo: ({ url, name, token } = {}) =>
      write(
        "POST",
        "/repos",
        {
          url,
          ...(name ? { name } : {}),
          ...(token ? { token } : {}),
        },
        () => [REPOS],
      ),

    // patch: { url?, name?, token?: string | null }; token null removes it.
    updateRepo: (hash, patch) =>
      write("PATCH", repoPath(hash), patch, () => [REPOS]),

    // Deletes the repo and all its cards for good; → null (204). Only a person
    // on the board may: the server refuses agents and tokens.
    deleteRepo: (hash) =>
      write("DELETE", repoPath(hash), undefined, () => [REPOS]),

    // Links a repo without a token to the signed-in GitHub account's token
    // once that token reads it, then reads it again; → the repo.
    linkLogin: (hash) =>
      write("POST", `${repoPath(hash)}/link-login`, undefined, () => [REPOS]),

    // → { imported, skipped }: the open GitHub issues no card links to yet,
    // filed as initial cards; needs a signed-in session.
    importIssues: (hash) =>
      write("POST", `${repoPath(hash)}/issues/import`, undefined, (out) =>
        (out?.imported ?? []).map((c) => c.key),
      ),

    // Re-reads .cardout.yaml now; a read failure still answers with the repo.
    refreshRepo: (hash) =>
      write("POST", `${repoPath(hash)}/refresh`, undefined, () => [REPOS]),

    // → every card, following the server's pages (docs/api.md) to the last one.
    // touched: only the cards these keys name and the cards whose listed
    // values follow from them (docs/api.md); a key that names none is ignored.
    listCards({ repo, status, type, touched } = {}) {
      const q = new URLSearchParams();
      for (const s of asList(status)) q.append("status", s);
      for (const t of asList(type)) q.append("type", t);
      for (const k of asList(touched)) q.append("touched", k);
      return readAll(`${repoPath(repo)}/cards`, q);
    },

    counts: ({ repo } = {}) => read(`${repoPath(repo)}/counts`),

    // → every repo in listRepos order with its task and bug counts and blocked ones.
    overview: () => read("/overview").then((out) => out?.repos ?? []),

    rules: ({ repo } = {}) =>
      read(`${repoPath(repo)}/rules`).catch(orNull((e) => e.status === 404)),

    // → the repo's newest run reports first; the server returns 10 by default.
    listRuns: ({ repo, limit } = {}) =>
      read(`${repoPath(repo)}/runs${limit ? `?limit=${limit}` : ""}`).then(
        (out) => out?.runs ?? [],
      ),

    // `repo` names the repository a short key CO-<ID> is in.
    getCard: (key, { repo } = {}) =>
      read(
        cardPath(key) + (repo ? `?repo=${encodeURIComponent(repo)}` : ""),
      ).catch(orNull((e) => e.code === "not_found")),

    getAncestors: (key) => read(`${cardPath(key)}/ancestors`),

    getTree: (key) => read(`${cardPath(key)}/tree`),

    createCard: ({ repo, ...card } = {}) =>
      write("POST", `${repoPath(repo)}/cards`, card, (out) => [out?.key]),

    updateCard: (key, patch) =>
      write("PATCH", cardPath(key), patch, () => [key]),

    moveCard: (key, target) =>
      write("POST", `${cardPath(key)}/move`, target, () => [key]),

    // → { key, repo, type, mode, dryRun, changes }: each card whose type, parent or
    // status changes. A dry run changes nothing, so it is sent as a read: no
    // subscriber redraws and no echo is expected.
    convertCard(key, { type, mode, dryRun = false }) {
      const path = `${cardPath(key)}/convert`;
      const body = { type, ...(mode ? { mode } : {}), dryRun };
      if (dryRun) return request("POST", path, body);
      return write("POST", path, body, (out) =>
        (out?.changes ?? []).map((c) => c.key),
      );
    },

    // Files card trees beneath key, all or none; queue also queues them.
    // → { roots: [{ card, children }] }; each filed key expects one echo.
    fileTrees: (key, { roots, queue = false }) =>
      write("POST", `${cardPath(key)}/tree`, { roots, queue }, (out) => {
        const keys = [];
        const walk = (n) => {
          keys.push(n.card.key);
          n.children.forEach(walk);
        };
        (out?.roots ?? []).forEach(walk);
        return keys;
      }),

    comment: (key, text) =>
      write("POST", `${cardPath(key)}/comments`, { text }, () => [key]),

    // → the card plus stackedBlocked, the open cards stacked on it the close
    // blocked; the server's change names them too, so each expects an echo.
    close: (key, text) =>
      write("POST", `${cardPath(key)}/close`, { text }, (out) => [
        key,
        ...(out?.stackedBlocked ?? []),
      ]),

    // → every merged card of the repo, now closed; each key expects one echo.
    closeMerged: (repo, text) =>
      write(
        "POST",
        `${repoPath(repo)}/merged/close`,
        text ? { text } : {},
        movedKeys,
      ),

    unblock: (key, to, text) =>
      write("POST", `${cardPath(key)}/unblock`, { to, text }, () => [key]),

    // → the cards it moved: the task/bug itself, or an epic's or story's
    // matching tasks and bugs. Each moved key expects one echo.
    queueCard: (key) => write("POST", `${cardPath(key)}/queue`, {}, movedKeys),

    unqueueCard: (key) =>
      write("POST", `${cardPath(key)}/unqueue`, {}, movedKeys),

    subscribe(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },

    // Streams `repo`'s changes into the subscribers, or every repo's when it is
    // null; one stream at a time, so watching another closes the previous one. While busy() is true a
    // change waits, so a redraw does not wipe a drag or half-typed input; what
    // the changes held meanwhile ask for is told together.
    watch(repo, { busy = () => false, onStatus, keepHidden } = {}) {
      stopWatch?.();
      let held = null;
      let reposHeld = false;
      let touchedHeld = [];
      const fire = (repos = false, touched = []) => {
        reposHeld ||= repos;
        touchedHeld = joinTouched(touchedHeld, touched);
        if (!busy()) {
          const info = { repos: reposHeld };
          if (touchedHeld) info.touched = touchedHeld;
          reposHeld = false;
          touchedHeld = [];
          return notify(info);
        }
        held ??= setTimeout(() => {
          held = null;
          fire();
        }, HOLD_MS);
      };
      const onChange = ({ changes = [] } = {}) => {
        if (isEcho(changes)) return;
        fire(
          changes.some((c) => c.kind === "repos"),
          touchedBy(changes),
        );
      };
      // A closed stream asks a plain read whether the session is gone.
      const authorized = () =>
        read(repo == null ? "/repos" : `${repoPath(repo)}/counts`).then(
          () => true,
          (err) => err.status !== 401,
        );
      const close = connectFn({
        base: scope(),
        repo,
        onChange,
        onStatus,
        authorized,
        keepHidden,
      });
      const stop = () => {
        close();
        clearTimeout(held);
        held = null;
        if (stopWatch === stop) stopWatch = null;
      };
      stopWatch = stop;
      return stop;
    },
  };
}
