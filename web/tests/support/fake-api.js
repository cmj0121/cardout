// In-memory stand-in for web/static/js/lib/api.js: same methods, same Promise
// contract and ApiError codes. `fake.calls` logs every call as { method, args }.
// A write tells the subscribers at once, as the client does for its own; what
// another client did is played with `fake.remote`.
// Kept outside web/static so it is never embedded in the binary.
import { ApiError } from "../../static/js/lib/api.js";
import { STATUSES, STEPS, TYPES } from "../../static/js/lib/model.js";
import { parseRepoURL } from "../../static/js/lib/repourl.js";

const LOCAL = { kind: "human", name: "local" };

// The server's sparse ranks: a new card goes RANK_GAP past an end of its
// repository (0 in an empty one) and writes no other card.
const RANK_GAP = 65536;
const endRank = (list, top) =>
  list.length === 0
    ? 0
    : top
      ? list[0].rank - RANK_GAP
      : list.at(-1).rank + RANK_GAP;

// place ranks card, already at its new index of list (its repository in the
// new order): halfway between its neighbours, RANK_GAP past an end, or, with
// no whole number left between them, every card again RANK_GAP apart.
function place(list, card) {
  const i = list.indexOf(card);
  const lo = list[i - 1]?.rank;
  const hi = list[i + 1]?.rank;
  if (lo === undefined) card.rank = hi - RANK_GAP;
  else if (hi === undefined) card.rank = lo + RANK_GAP;
  else if (hi - lo >= 2) card.rank = lo + Math.floor((hi - lo) / 2);
  else list.forEach((c, at) => (c.rank = at * RANK_GAP));
}
const PATCHABLE = [
  "subject",
  "summary",
  "type",
  "ac",
  "parent",
  "branch",
  "pr",
  "routine",
  "steps",
];

const fail = (code, message) => {
  throw new ApiError(code, message, code === "not_found" ? 404 : 400);
};

const clone = (v) => structuredClone(v);

const forbidden = (message) => {
  throw new ApiError("forbidden", message, 409);
};

// The server's derive(): an epic/story status from its children's statuses.
export function derive(children) {
  if (children.length === 0) return "initial";
  const done = children.every((s) => s === "merged" || s === "closed");
  if (done) return children.includes("merged") ? "merged" : "closed";
  return children.some((s) => s !== "initial") ? "queued" : "initial";
}
const asList = (v) => (v == null ? null : [v].flat());

const requireText = (text, what) => {
  if (typeof text !== "string" || text.trim() === "")
    fail("invalid", `${what} is required`);
  return text.trim();
};

// store.DefaultRules(), as GET /repos/:hash/rules returns it before any sync.
export const DEFAULT_RULES = {
  defaultBranch: "main",
  trailer: "Cardout",
  verify: [],
  maxRetries: 3,
  maxReviewRounds: 3,
  onMissingAc: true,
  handleTimeMinutes: 30,
  parallel: 3,
  mergeMethod: "merge",
  language: "",
  skills: [],
  mergeIntervalMinutes: 15,
  mergeLimit: 5,
  visibility: "private",
  issueSync: "linked",
};

// The server's edit limits and checks (internal/store), with its messages.
const MAX = { subject: 200, summary: 20000, acItems: 100, acItem: 1000 };
const maxRunes = (text, what, max) => {
  const n = [...String(text).trim()].length;
  if (n > max)
    fail("invalid", `${what} is ${n} characters, the limit is ${max}`);
};
const limitText = (text, what, max) => {
  const t = requireText(text, what);
  maxRunes(t, what, max);
  return t;
};
const checkAC = (ac) => {
  if (ac.length > MAX.acItems)
    fail("invalid", `ac has ${ac.length} items, the limit is ${MAX.acItems}`);
  ac.forEach((item, i) => maxRunes(item, `ac item ${i + 1}`, MAX.acItem));
  return ac;
};
const BRANCH = /^[A-Za-z0-9._/-]+$/;
const checkBranch = (branch) => {
  const b = limitText(branch, "branch", 200);
  if (!BRANCH.test(b) || b.startsWith("-") || b.includes(".."))
    fail("invalid", `bad branch ${b}`);
  return b;
};
// Go's url.Parse finds a host only after "//", so "http:foo" has none.
const checkPR = (pr) => {
  const u = limitText(pr, "pr", 2000);
  let url = null;
  try {
    url = new URL(u);
  } catch {
    url = null;
  }
  if (!url || !/^https?:\/\/[^/]/i.test(u) || !url.host)
    fail("invalid", "pr must be an http or https URL");
  return u;
};

// The JSON kind Go's decoder names in "cannot unmarshal <kind> into ...".
const jsonKind = (v) =>
  Array.isArray(v)
    ? "array"
    : typeof v === "boolean"
      ? "bool"
      : typeof v === "object"
        ? "object"
        : typeof v;
const badJSON = (name, v, goType) =>
  fail(
    "invalid",
    `invalid ${name}: json: cannot unmarshal ${jsonKind(v)} into Go value of type ${goType}`,
  );

// The server's CheckSteps, with its messages: values are trimmed and an agent lower-cased, a step
// that sets nothing goes, and steps with none are null.
const checkSteps = (steps) => {
  const out = {};
  for (const name of Object.keys(steps ?? {}))
    if (!STEPS.includes(name))
      fail("invalid", `invalid steps: json: unknown field "${name}"`);
  for (const name of STEPS) {
    const { agent, model, skills } = steps?.[name] ?? {};
    const where = `steps.${name}`;
    const set = {};
    const a = (agent ?? "").trim().toLowerCase();
    if (a) {
      maxRunes(a, `${where}.agent`, 40);
      if (!/^[a-z][a-z0-9-]*$/.test(a))
        fail(
          "invalid",
          `${where}.agent must start with a letter and hold only letters, digits and -`,
        );
      set.agent = a;
    }
    const m = (model ?? "").trim();
    if (m) {
      maxRunes(m, `${where}.model`, 100);
      if (!/^[A-Za-z0-9][A-Za-z0-9._:/@[\]-]*$/.test(m))
        fail(
          "invalid",
          `${where}.model must start with a letter or digit and hold only letters, digits and . _ : / @ [ ] -`,
        );
      set.model = m;
    }
    if (skills != null) {
      if (skills.length > 20)
        fail(
          "invalid",
          `${where}.skills has ${skills.length} items, the limit is 20`,
        );
      skills.forEach((skill, i) => {
        if (!/^[A-Za-z0-9_:/-]{1,100}$/.test(skill))
          fail(
            "invalid",
            `${where}.skills must list skill names of 1..100 [A-Za-z0-9_:/-], such as wisdom:code`,
          );
        if (skills.indexOf(skill) !== i)
          fail("invalid", `${where}.skills lists ${skill} twice`);
      });
      set.skills = [...skills];
    }
    if (Object.keys(set).length > 0) out[name] = set;
  }
  return Object.keys(out).length > 0 ? out : null;
};

// The server's ResolveStep: the step a card is in with who may pick it and what it runs.
const resolveStep = (card, rules) => {
  const name = card.passedAt
    ? null
    : {
        queued: card.derived ? null : "plan",
        planning: card.derived ? null : "plan",
        processing: "process",
        verifying: "verify",
      }[card.status];
  if (!name) return null;
  const own = card.steps?.[name] ?? {};
  const repo = rules?.steps?.[name] ?? {};
  const [source, pair] = [
    ["step", own],
    ["card", card],
    ["rules", repo],
  ].find(([, s]) => s.agent || s.model) ?? ["", {}];
  const agent = pair.agent ?? null;
  const goal = card.type === "epic" || card.type === "story";
  const fits =
    !goal &&
    (!["step", "card"].includes(source) || agent === (repo.agent ?? null));
  const listed = own.skills ?? (fits ? repo.skills : null);
  return {
    name,
    agent,
    model: pair.model ?? null,
    source,
    skills: [...(listed ?? rules?.skills ?? [])],
    enforced: (listed ?? []).length > 0,
  };
};

// The server's bindPatch: known fields only; only parent, branch, pr and steps take null.
const NULLABLE = ["parent", "branch", "pr"];
const bindPatch = (patch) => {
  for (const [name, v] of Object.entries(patch)) {
    if (!PATCHABLE.includes(name)) fail("invalid", `unknown field ${name}`);
    if (NULLABLE.includes(name)) {
      if (v !== null && typeof v !== "string") badJSON(name, v, "string");
      continue;
    }
    if (name === "steps") continue;
    if (v === null) fail("invalid", `${name} cannot be null`);
    if (name === "ac") {
      if (!Array.isArray(v)) badJSON(name, v, "[]string");
      const item = v.find((x) => typeof x !== "string");
      if (item !== undefined) badJSON(name, item, "string");
    } else if (name === "routine") {
      if (typeof v !== "boolean") badJSON(name, v, "bool");
    } else if (typeof v !== "string") badJSON(name, v, "string");
  }
};
const LINKS = { branch: "Branch", pr: "Pull request" };
// The server's checkRoutine: only a task can be routine.
const checkRoutine = (type, routine) => {
  if (routine && type !== "task")
    fail("invalid", `only a task can be routine, not a ${type}`);
};

const editText = (name, value) =>
  name === "routine"
    ? value
      ? "Marked routine"
      : "Unmarked routine"
    : LINKS[name]
      ? `${LINKS[name]} ${value === null ? "cleared" : `set to ${value}`}`
      : name === "steps" && value === null
        ? "Steps cleared"
        : `Changed ${name}`;

// The Repo JSON fields a repo given without them takes: no URL means legacy.
const repoDefaults = (r) => ({
  nextId: 1,
  url: null,
  hasToken: false,
  defaultBranch: null,
  readStatus: r.url ? "unknown" : "no_url",
  lastReadError: null,
  lastReadAt: null,
  rulesHash: null,
  review: "approved",
  ...r,
});

const REPO_FIELDS = ["url", "name", "token"];

// unreadable: canonical URL → the read error the server would record for it.
// github: the signed-in user's GitHub repos ({ fullName, private?, description? }),
// null while sign-in is off; githubErrors: fullName → that import's message.
// issues: repo hash → its open GitHub issues ({ number, title, body?, labels?,
// pullRequest? }); issueErrors: repo hash → the message its import fails with.
// runs: repo hash → its run reports, newest first, as GET /repos/:hash/runs lists them.
// members, grants: the shown workspace's, as GET /members and GET /grants list them;
// githubUsers: login → GitHub user id, the accounts an invite can find.
// plan: the shown workspace's plan, { name, maxRepos, maxMembers, maxCards }, with state and
// graceUntil; its usage is counted from the data.
// The CardOut admin's routes answer only a session user with admin: users are the server's
// (core.User with protected); plans its plans, the built-in free and unlimited among them;
// serverAudit its server-wide log, oldest first; alerts the channels that are on, with the reason
// each one's test fails for (none: it is delivered). A workspace may name its plan (unlimited by
// default), owners, members (a count) and a state; without one it is grace while over its plan.
export function createFakeApi({
  repos = [],
  cards = [],
  rules = {},
  unreadable = {},
  now = () => new Date().toISOString(),
  session = { authEnabled: false, user: null },
  github = null,
  githubPerPage = 100,
  githubErrors = {},
  issues = {},
  issueErrors = {},
  runs = {},
  members = [],
  grants = [],
  audit = [],
  githubUsers = {},
  plan = {
    name: "unlimited",
    maxRepos: null,
    maxMembers: null,
    maxCards: null,
    state: "ok",
    graceUntil: null,
  },
  // The GitHub App: null when the server has none, else { installs } — the installation ids
  // the signed-in account reaches, by id → account — with the workspace's linked one, and
  // the server's client ID check { clientId, appClientId, signInClientId } in client.
  app = null,
  workspaces = [
    {
      slug: "default",
      name: "Default",
      role: "owner",
      createdAt: "2026-11-01T00:00:00Z",
    },
  ],
  users = [],
  plans = [
    { name: "free", maxRepos: 3, maxMembers: 3, maxCards: 500 },
    { name: "unlimited", maxRepos: null, maxMembers: null, maxCards: null },
  ],
  serverAudit = [],
  alerts = { channels: [], reasons: {} },
} = {}) {
  // As the real client: null shows every repo, a slug only that workspace's.
  let workspace = null;
  const inWorkspace = (r) => (r.workspace || "default") === workspace;
  const scope = (repos) =>
    workspace == null ? repos : repos.filter(inWorkspace);
  const data = {
    users: clone(users),
    plans: clone(plans),
    serverAudit: clone(serverAudit),
    workspaces: clone(workspaces),
    tokens: [],
    audit: clone(audit),
    members: clone(members),
    grants: clone(grants),
    runs: clone(runs),
    rules: clone(rules),
    repos: clone(repos).map(repoDefaults),
    cards: clone(cards).map((c, i) => ({
      summary: "",
      ac: [],
      status: "initial",
      parent: null,
      rank: i,
      pick: null,
      branch: null,
      pr: null,
      issue: null,
      createdAt: "2026-11-01T00:00:00Z",
      updatedAt: "2026-11-01T00:00:00Z",
      activity: [],
      ...c,
      // As a board import: a blocked card without a cause gets unknown, any other none.
      blockCause:
        (c.status ?? "initial") === "blocked"
          ? (c.blockCause ?? "unknown")
          : null,
    })),
  };
  for (const r of data.repos)
    for (const c of data.cards)
      if (c.repo === r.hash && c.id >= r.nextId) r.nextId = c.id + 1;

  const listeners = new Set();
  const calls = [];
  // A rough stand-in for the server's canonical URL: enough for owner/repo
  // test URLs, which is all the fake is given.
  const parseURL = (raw) => {
    const u =
      parseRepoURL(raw) ??
      fail(
        "invalid",
        "bad repository URL: use https://, ssh:// or git@host:owner/repo",
      );
    const path = u.github ? u.displayName.toLowerCase() : u.displayName;
    return { ...u, canonical: `https://${u.host}/${path}` };
  };
  const claim = (canonical) => {
    const taken = data.repos.find((r) => r.url === canonical);
    if (taken)
      fail(
        "conflict",
        `repository ${canonical} already exists as ${taken.hash}`,
      );
  };
  const checkToken = (u, token) => {
    if (token == null) return;
    if (!u.github)
      fail("invalid", "a token is only accepted for github.com repositories");
    requireText(token, "token");
  };
  // The server's CheckRepo: read the repo and record how it went.
  const readRepo = (repo) => {
    if (repo.review !== "approved") return;
    const err = unreadable[repo.url];
    Object.assign(repo, {
      readStatus: err ? "unreadable" : "ok",
      lastReadError: err ?? null,
      lastReadAt: now(),
      defaultBranch: err ? repo.defaultBranch : "main",
    });
  };
  const nextHash = () => {
    for (let n = data.repos.length + 1; ; n++) {
      const h = n.toString(16).toUpperCase().padStart(8, "0");
      if (!data.repos.some((r) => r.hash === h)) return h;
    }
  };

  const repoOf = (hash) =>
    data.repos.find((r) => r.hash === hash) ??
    fail("not_found", `repository ${hash} not found`);
  // As the server's core.CheckReview: a repository that is not approved is read by nothing and
  // takes no new, queued or picked card.
  const approved = (repo) => {
    if (repo.review === "approved") return;
    throw new ApiError(
      "not_approved",
      repo.review === "rejected"
        ? `repository ${repo.hash} was rejected by a CardOut admin`
        : `repository ${repo.hash} waits for a CardOut admin's approval`,
      423,
    );
  };
  // Whether a repository the session user adds waits for review (GET /session's repoReview).
  const askReview = (repo) => {
    if (session.repoReview !== true) return;
    Object.assign(repo, {
      review: "pending",
      reviewRequestedBy: session.user.login,
      reviewRequestedAt: now(),
    });
  };
  const find = (key) => data.cards.find((c) => c.key === key);
  // A short key CO-<ID> to its full key, in `repo` or the only repo with it.
  const resolve = (key, repo) => {
    const m = /^CO-(\d+)$/.exec(key);
    if (!m) return key;
    const hits = data.cards.filter(
      (c) => c.id === Number(m[1]) && (!repo || c.repo === repo),
    );
    if (hits.length > 1)
      fail(
        "invalid",
        `${key} is ambiguous: ${hits.map((c) => c.key).join(", ")}`,
      );
    return hits[0]?.key ?? key;
  };
  const mustFind = (key) =>
    find(key) ?? fail("not_found", `card ${key} not found`);
  const ranked = (repo) =>
    data.cards
      .filter((c) => c.repo === repo)
      .sort((a, b) => a.rank - b.rank || a.id - b.id);
  const log = (card, kind, text, extra = {}) => {
    const at = now();
    card.activity.push({ at, actor: { ...LOCAL }, kind, text, ...extra });
    card.updatedAt = at;
  };
  // Epics and stories not stored as closed take their status from their
  // children; an empty one (no children at all) keeps its stored status.
  const nests = (c) => c.type === "epic" || c.type === "story";
  const kidsOf = (key) => data.cards.filter((c) => c.parent === key);
  const emptyGoal = (c) => nests(c) && kidsOf(c.key).length === 0;
  const effective = (card) => {
    const kids = kidsOf(card.key);
    if (!nests(card) || card.status === "closed" || kids.length === 0)
      return { status: card.status, derived: false };
    return {
      status: derive(kids.map((c) => effective(c).status)),
      derived: true,
    };
  };
  // As the server: every card carries its latest queue event and, while
  // blocked, the latest event that moved it into blocked.
  const present = (card) => {
    const out = { ...clone(card), ...effective(card) };
    const events = card.activity ?? [];
    const queue = events.findLast((a) => a.kind === "queue");
    const block = events.findLast((a) => a.to === "blocked");
    // As the server: an initial or queued card waits on its dependencies that
    // have neither merged nor passed; one closed before it did either is a
    // closed dependency too.
    const wasDone = (d) =>
      d.activity?.some((a) => a.kind === "pass" || a.to === "merged");
    const done = (d) =>
      d?.status === "merged" ||
      (d?.status === "verifying" && d.passedAt) ||
      (d?.status === "closed" && wasDone(d));
    out.dependsOn = card.dependsOn ?? [];
    out.waitingOn = ["initial", "queued"].includes(out.status)
      ? out.dependsOn.filter((key) => !done(find(key)))
      : [];
    out.closedDeps = out.waitingOn.filter(
      (key) => find(key)?.status === "closed",
    );
    if (!out.steps) delete out.steps;
    out.step = resolveStep(out, data.rules[card.repo]);
    if (queue) out.lastQueue = clone({ at: queue.at, actor: queue.actor });
    if (block && out.status === "blocked")
      out.lastBlock = clone({
        at: block.at,
        actor: block.actor,
        ...(block.text ? { text: block.text } : {}),
      });
    return out;
  };
  // A card of a list or tree: the server leaves its activity out.
  const listed = (card) => {
    const { activity: _, ...rest } = present(card);
    return rest;
  };
  // The server's core.Touched: the cards of `repo` that `keys` name, with
  // their ancestors at every level, their descendants, the cards that depend
  // on one of them and the cards stacked on one. Unknown keys name nothing.
  const touchedBy = (repo, keys) => {
    const cards = ranked(repo);
    const named = cards.filter((c) => keys.includes(c.key));
    const out = new Set(named.map((c) => c.key));
    const under = (key) => {
      for (const c of cards)
        if (c.parent === key && !out.has(c.key)) {
          out.add(c.key);
          under(c.key);
        }
    };
    for (const c of named) {
      const seen = new Set([c.key]);
      for (let p = c.parent; p && !seen.has(p); p = find(p)?.parent) {
        seen.add(p);
        out.add(p);
      }
      under(c.key);
    }
    for (const c of cards)
      if (
        keys.includes(c.stackedOn) ||
        (c.dependsOn ?? []).some((d) => keys.includes(d))
      )
        out.add(c.key);
    return out;
  };
  const checkParent = (parent, repo) => {
    const p = mustFind(parent);
    if (p.repo !== repo)
      fail("cross_repo", "parent must be in the same repository");
    if (p.status === "closed") forbidden(`parent ${p.key} is closed`);
  };
  const checkNewParent = (card, parent) => {
    if (parent === card.key) fail("invalid", "a card cannot be its own parent");
    checkParent(parent, card.repo);
    for (let p = mustFind(parent); p.parent; p = mustFind(p.parent))
      if (p.parent === card.key)
        fail("invalid", `parent ${parent} would create a cycle`);
  };
  const setStatus = (card, to, kind, text) => {
    const from = card.status;
    card.status = to;
    card.pick = null;
    if (to !== "blocked") card.blockCause = null;
    log(card, kind, text, { from, to });
  };
  const below = (key) =>
    ranked(find(key).repo)
      .filter((c) => c.parent === key)
      .flatMap((c) => [c, ...below(c.key)]);
  // The server's QueueCard/UnqueueCard: a task, bug or empty goal moves
  // itself; an epic or story with children moves every matching task, bug or
  // empty goal beneath it, in rank order.
  const requeue = (key, from, to, kind) => {
    const card = mustFind(key);
    const leaf = (c) => !nests(c) || emptyGoal(c);
    const fits = (c) => leaf(c) && c.status === from && !c.pick;
    if (leaf(card)) {
      if (card.pick) forbidden(`${key} is held by ${card.pick.agent}`);
      if (card.status !== from)
        forbidden(`cannot ${kind} a ${card.status} card`);
    }
    const moved = leaf(card) ? [card] : below(key).filter(fits);
    if (moved.length === 0) fail("invalid", `nothing to ${kind}`);
    if (to === "queued") approved(repoOf(card.repo));
    const text = kind === "queue" ? "Queued" : "Unqueued";
    for (const c of moved) setStatus(c, to, kind, text);
    return moved.map(listed);
  };

  const ghURL = (fullName) => `https://github.com/${fullName.toLowerCase()}`;
  const ghOff = () => fail("not_found", "GitHub sign-in is not configured");
  const ghImported = (fullName) =>
    data.repos.find((r) => r.url === ghURL(fullName)) ?? null;

  const reads = {
    session: () => clone(session),

    logout: () => null,

    githubRepos({ page = 1 } = {}) {
      if (!github) ghOff();
      const from = (page - 1) * githubPerPage;
      const repos = github.slice(from, from + githubPerPage).map((r) => ({
        url: `https://github.com/${r.fullName}`,
        private: false,
        description: "",
        pushedAt: "2026-11-01T00:00:00Z",
        ...r,
        imported: ghImported(r.fullName)?.hash ?? null,
      }));
      const more = from + githubPerPage < github.length;
      return { repos, nextPage: more ? page + 1 : null };
    },

    listRepos: () => clone(scope(data.repos)),

    plan() {
      const { state, graceUntil, ...limits } = plan;
      const repos = scope(data.repos);
      const hashes = new Set(repos.map((r) => r.hash));
      return {
        workspace: workspace ?? "default",
        plan: clone(limits),
        usage: {
          repos: repos.length,
          members: data.members.length,
          cards: data.cards.filter((c) => hashes.has(c.repo)).length,
        },
        state,
        graceUntil,
      };
    },

    listWorkspaces: () => clone(data.workspaces),

    listMembers() {
      manager();
      const rank = (m) =>
        ["owner", "admin", "member", "viewer"].indexOf(m.role);
      return clone([...data.members].sort((a, b) => rank(a) - rank(b)));
    },

    listGrants() {
      manager();
      return clone(data.grants);
    },

    installation() {
      manager();
      return clone({
        configured: app != null,
        installation: app?.linked ?? null,
        ...(app ? (app.client ?? { clientId: "match" }) : {}),
      });
    },

    startInstallation() {
      manager();
      if (!app) fail("not_found", "the GitHub App is not configured");
      app.state = "f".repeat(64);
      return {
        url: `https://github.com/apps/cardout/installations/new?state=${app.state}`,
      };
    },

    linkInstallation({ installationId, state } = {}) {
      manager();
      if (!app) fail("not_found", "the GitHub App is not configured");
      const live = state === app.state;
      app.state = null;
      if (!live) forbidden("this install link expired; start again");
      const account = app.installs?.[installationId];
      if (!account)
        forbidden(
          `your GitHub account cannot reach installation ${installationId}`,
        );
      app.linked = { installationId, account, createdAt: now() };
      return clone(app.linked);
    },

    // The shown workspace as a board file, to its owners and admins, named as the server does.
    exportWorkspace() {
      manager();
      const slug = workspace ?? "default";
      const repos = scope(data.repos);
      const hashes = new Set(repos.map((r) => r.hash));
      const text = JSON.stringify({
        format: "cardout-board",
        repos: clone(repos),
        cards: clone(data.cards.filter((c) => hashes.has(c.repo))),
      });
      return {
        blob: new Blob([text], { type: "application/json" }),
        filename: `cardout-${slug}-${now().slice(0, 10)}.json`,
      };
    },

    // The workspace's audit log, oldest first in `audit`, served newest first two at a time.
    audit(before) {
      const rows = [...data.audit]
        .reverse()
        .filter((e) => !before || e.seq < before);
      const entries = rows.slice(0, 2);
      return clone({
        entries,
        next: rows.length > 2 ? entries[entries.length - 1].seq : null,
      });
    },

    // The signed-in caller's agent tokens, newest first, never their values.
    listTokens() {
      if (!session.user)
        throw new ApiError("unauthorized", "sign in with GitHub", 401);
      return clone([...data.tokens].reverse());
    },

    listCards({ repo, status, type, touched } = {}) {
      repoOf(repo);
      const statuses = asList(status);
      const types = asList(type);
      const keys = asList(touched) ?? [];
      if (keys.length > 100)
        fail("invalid", `touched names ${keys.length} cards, the limit is 100`);
      const named = keys.length > 0 ? touchedBy(repo, keys) : null;
      return ranked(repo)
        .map(listed)
        .filter(
          (c) =>
            (!named || named.has(c.key)) &&
            (!statuses || statuses.includes(c.status)) &&
            (!types || types.includes(c.type)),
        );
    },

    counts({ repo } = {}) {
      repoOf(repo);
      const out = Object.fromEntries(STATUSES.map((s) => [s, 0]));
      for (const c of data.cards)
        if (c.repo === repo) out[effective(c).status] += 1;
      return out;
    },

    // The server's Overview: tasks and bugs only, blocked ones with their last block.
    overview() {
      const counted = [
        "queued",
        "planning",
        "processing",
        "verifying",
        "blocked",
      ];
      return scope(data.repos).map((r) => {
        const cards = ranked(r.hash).filter(
          (c) => c.type === "task" || c.type === "bug",
        );
        const counts = Object.fromEntries(
          counted.map((s) => [s, cards.filter((c) => c.status === s).length]),
        );
        const blocked = cards
          .filter((c) => c.status === "blocked")
          .map((c) => {
            const move = c.activity.findLast((a) => a.to === "blocked");
            return {
              key: c.key,
              subject: c.subject,
              reason: move?.text ?? "",
              at: move?.at ?? null,
            };
          });
        return { hash: r.hash, name: r.name, counts, blocked };
      });
    },

    rules({ repo } = {}) {
      return data.repos.some((r) => r.hash === repo)
        ? clone(data.rules[repo] ?? DEFAULT_RULES)
        : null;
    },

    listRuns({ repo, limit = 10 } = {}) {
      repoOf(repo);
      return clone((data.runs[repo] ?? []).slice(0, limit));
    },

    getCard: (key, { repo } = {}) => {
      const card = find(resolve(key, repo));
      return card ? present(card) : null;
    },

    getAncestors(key) {
      const out = [];
      for (let c = mustFind(key); c.parent;) {
        c = mustFind(c.parent);
        out.unshift(listed(c));
      }
      return out;
    },

    getTree(key) {
      const build = (card) => ({
        card: listed(card),
        children: ranked(card.repo)
          .filter((c) => c.parent === card.key)
          .map(build),
      });
      return build(mustFind(key));
    },

    // A rough stand-in for the server's ConvertCard: the same refusals and
    // `changes`; a dry run applies the conversion and rolls it back. It is a
    // read so a dry run does not notify; a real one notifies by itself.
    convertCard(key, { type, mode, dryRun = false } = {}) {
      const card = mustFind(key);
      if (card.status === "merged" || card.status === "closed")
        forbidden(`cannot convert a ${card.status} card`);
      if (!TYPES.includes(type)) fail("invalid", `bad type ${type}`);
      if (type === card.type) fail("invalid", `${key} is already ${type}`);
      const subtree = [card, ...below(key)];
      const busy = subtree.filter(
        (c) =>
          c.pick || ["processing", "verifying", "merged"].includes(c.status),
      );
      if (busy.length > 0)
        forbidden(
          `cannot convert ${key} while these cards are picked, processing, verifying or merged: ${busy.map((c) => c.key).join(", ")}`,
        );
      const LEVELS = ["epic", "story"];
      const level = (t) => (LEVELS.includes(t) ? LEVELS.indexOf(t) : 2);
      const at = (l, t) => LEVELS[l] ?? (t === "bug" ? "bug" : "task");
      const modes =
        level(type) === level(card.type)
          ? []
          : level(type) < level(card.type)
            ? ["wrap", "promote", "detach"]
            : ["demote", "detach"];
      const kids = kidsOf(key);
      if (!mode && kids.length > 0 && modes.length > 0)
        fail(
          "invalid",
          `${key} has cards beneath it: give a mode, one of ${modes.join(", ")}`,
        );
      if (mode && !modes.includes(mode))
        fail(
          "invalid",
          `mode ${mode} does not fit turning ${card.type} into ${type}`,
        );
      const saved = clone({ cards: data.cards, repos: data.repos });
      const before = new Map(ranked(card.repo).map((c) => [c.key, present(c)]));
      const retype = (c, to) => {
        if (nests(c) !== nests({ type: to }) && c.status !== "closed")
          c.status = "initial";
        c.type = to;
      };
      retype(card, type);
      if (mode === "detach") for (const k of kids) k.parent = card.parent;
      if (mode === "wrap" && kids.length > 0) {
        const made = writes.createCard({
          repo: card.repo,
          type: at(level(type) + 1),
          subject: card.subject,
          parent: key,
        });
        for (const k of kids) k.parent = made.key;
      }
      if (mode === "demote" || mode === "promote") {
        const shift = mode === "demote" ? 1 : -1;
        for (const c of subtree.slice(1))
          retype(c, at(Math.max(0, level(c.type) + shift), c.type));
      }
      const changes = ranked(card.repo).flatMap((c) => {
        const after = present(c);
        const was = before.get(c.key);
        if (
          was &&
          was.type === after.type &&
          was.parent === after.parent &&
          was.status === after.status
        )
          return [];
        return [
          {
            key: c.key,
            subject: c.subject,
            created: !was,
            fromType: was?.type ?? "",
            toType: after.type,
            fromParent: was?.parent ?? null,
            toParent: after.parent,
            fromStatus: was?.status ?? "",
            toStatus: after.status,
          },
        ];
      });
      if (dryRun) {
        data.cards = saved.cards;
        data.repos = saved.repos;
      } else {
        for (const ch of changes) log(find(ch.key), "edit", `Converted ${key}`);
        for (const l of listeners) l();
      }
      return { key, repo: card.repo, type, mode: mode ?? "", dryRun, changes };
    },
  };

  // The caller's role in the shown workspace; members and grants are its owners' and admins'.
  const callerRole = () =>
    data.workspaces.find((w) => w.slug === (workspace ?? "default"))?.role;
  const manager = () => {
    const role = callerRole();
    if (role !== "owner" && role !== "admin")
      forbidden("only an owner or admin of this workspace can manage it");
    return role;
  };
  const ROLES = ["owner", "admin", "member", "viewer"];
  const checkRole = (role) => {
    if (!ROLES.includes(role)) fail("invalid", `unknown role ${role}`);
  };
  const memberOf = (id) =>
    data.members.find((m) => m.userId === id) ??
    fail("not_found", `member ${id} not found`);
  const conflict = (message) => {
    throw new ApiError("conflict", message, 409);
  };
  // Demoting or removing `m` must leave an owner; an admin never touches an owner.
  const mayChange = (by, m, role) => {
    if (by !== "owner" && (m.role === "owner" || role === "owner"))
      forbidden("only an owner can change an owner");
    const owners = data.members.filter((x) => x.role === "owner").length;
    if (m.role === "owner" && role !== "owner" && owners === 1)
      conflict("a workspace keeps at least one owner");
  };

  const writes = {
    addMember({ login, role = "member" } = {}) {
      const by = manager();
      checkRole(role);
      const name = String(login ?? "").trim();
      const id = githubUsers[name.toLowerCase()];
      if (id == null) fail("invalid", `GitHub account ${name} not found`);
      if (by !== "owner" && role === "owner")
        forbidden("only an owner can add an owner");
      if (data.members.some((m) => m.userId === id))
        conflict(`${name} is already a member`);
      const m = { userId: id, login: name, role };
      data.members.push(m);
      return clone(m);
    },

    setMemberRole(userId, role) {
      const by = manager();
      checkRole(role);
      const m = memberOf(userId);
      mayChange(by, m, role);
      m.role = role;
      return clone(m);
    },

    removeMember(userId) {
      const by = manager();
      const m = memberOf(userId);
      mayChange(by, m, null);
      data.members = data.members.filter((x) => x !== m);
      data.grants = data.grants.filter((g) => g.subject !== String(userId));
      return null;
    },

    setGrant({ subject, repo, access } = {}) {
      manager();
      if (access !== "read" && access !== "write")
        fail("invalid", "access must be read or write");
      memberOf(Number(subject));
      repoOf(repo);
      data.grants = data.grants.filter(
        (g) => !(g.subject === subject && g.repo === repo),
      );
      const g = { subjectKind: "member", subject, repo, access };
      data.grants.push(g);
      return clone(g);
    },

    removeGrant({ subject, repo } = {}) {
      manager();
      memberOf(Number(subject));
      repoOf(repo);
      data.grants = data.grants.filter(
        (g) => !(g.subject === subject && g.repo === repo),
      );
      return null;
    },

    importRepos(fullNames) {
      if (!github) ghOff();
      if (
        !Array.isArray(fullNames) ||
        fullNames.length < 1 ||
        fullNames.length > 50
      )
        fail("invalid", "repos must list 1 to 50 repositories");
      const results = fullNames.map((fullName) => {
        const taken = ghImported(fullName);
        if (taken)
          return {
            fullName,
            status: "exists",
            repo: clone(taken),
            message: null,
          };
        const message =
          githubErrors[fullName] ??
          (github.some((r) => r.fullName === fullName)
            ? null
            : "not found or no access");
        if (message) return { fullName, status: "error", repo: null, message };
        const repo = writes.createRepo({
          url: `https://github.com/${fullName}`,
        });
        Object.assign(repoOf(repo.hash), { hasToken: true });
        return {
          fullName,
          status: "created",
          repo: { ...repo, hasToken: true },
          message: null,
        };
      });
      return { results };
    },

    importIssues(hash) {
      if (!session.authEnabled) ghOff();
      if (!session.user)
        throw new ApiError("unauthorized", "sign in with GitHub", 401);
      const repo = repoOf(hash);
      approved(repo);
      if (issueErrors[hash])
        throw new ApiError("unavailable", issueErrors[hash], 502);
      const out = { imported: [], skipped: 0 };
      for (const i of issues[hash] ?? []) {
        if (i.pullRequest) continue;
        if (
          data.cards.some(
            (c) => c.repo === hash && c.issue?.number === i.number,
          )
        ) {
          out.skipped++;
          continue;
        }
        const type = (i.labels ?? []).some((l) => l.toLowerCase() === "bug")
          ? "bug"
          : "task";
        const card = writes.createCard({
          repo: repo.hash,
          type,
          subject: i.title,
          summary: i.body ?? "",
        });
        const stored = find(card.key);
        stored.issue = {
          number: i.number,
          url: `${repo.url}/issues/${i.number}`,
        };
        out.imported.push(listed(stored));
      }
      return out;
    },

    createRepo({ hash, url, name, token } = {}) {
      if (hash !== undefined)
        fail("invalid", "hash is generated by the server");
      const u = parseURL(url);
      claim(u.canonical);
      checkToken(u, token);
      if (unreadable[u.canonical] && session.repoReview !== true)
        fail("invalid", `unreadable: ${unreadable[u.canonical]}`);
      const repo = repoDefaults({
        ...(workspace && workspace !== "default" ? { workspace } : {}),
        hash: nextHash(),
        name: name?.trim() || u.displayName,
        url: u.canonical,
        hasToken: token != null,
      });
      askReview(repo);
      readRepo(repo);
      data.repos.push(repo);
      return clone(repo);
    },

    updateRepo(hash, patch = {}) {
      const repo = repoOf(hash);
      for (const [name, v] of Object.entries(patch)) {
        if (!REPO_FIELDS.includes(name))
          fail("invalid", `unknown field ${name}`);
        if (v === null && name !== "token")
          fail("invalid", `${name} cannot be null`);
      }
      const { url, name, token } = patch;
      let u = repo.url && parseURL(repo.url);
      if (url !== undefined) {
        const next = parseURL(url);
        if (repo.url && next.canonical !== repo.url)
          fail(
            "invalid",
            `repository ${hash} already has a URL; it cannot be changed`,
          );
        if (!repo.url) {
          claim(next.canonical);
          askReview(repo);
          repo.readStatus = "unknown";
        }
        u = next;
      }
      if (token != null) {
        if (!u) fail("invalid", "add the repository URL before a token");
        checkToken(u, token);
      }
      // A blank name goes back to owner/repo, as the server does.
      if (name !== undefined)
        repo.name = requireText(
          String(name).trim() === "" && u ? u.displayName : name,
          "name",
        );
      if (u) repo.url = u.canonical;
      // The token itself is never kept: like the server's JSON, only hasToken.
      if (token !== undefined) repo.hasToken = token !== null;
      if (url !== undefined || token !== undefined) readRepo(repo);
      return clone(repo);
    },

    // Deletes the repo with its cards, as the server does; → null (204).
    deleteRepo(hash) {
      repoOf(hash);
      data.repos = data.repos.filter((r) => r.hash !== hash);
      data.cards = data.cards.filter((c) => c.repo !== hash);
      return null;
    },

    // The fake has no sign-in token to probe with: it links any GitHub repo
    // without a token.
    linkLogin(hash) {
      const repo = repoOf(hash);
      approved(repo);
      const u = repo.url && parseURL(repo.url);
      if (!u?.github)
        fail(
          "invalid",
          "only a github.com repository reads with a GitHub sign-in",
        );
      if (repo.hasToken)
        fail("conflict", `repository ${hash} already has a token`);
      Object.assign(repo, { hasToken: true, tokenSource: "login" });
      readRepo(repo);
      return clone(repo);
    },

    refreshRepo(hash) {
      const repo = repoOf(hash);
      if (!repo.url) fail("invalid", `repository ${hash} has no URL`);
      approved(repo);
      readRepo(repo);
      return clone(repo);
    },

    createCard({
      repo: hash,
      type,
      subject,
      summary = "",
      ac = [],
      parent = null,
      routine = false,
      steps = null,
      place = "bottom",
    } = {}) {
      const repo = repoOf(hash);
      approved(repo);
      if (!TYPES.includes(type)) fail("invalid", `bad type ${type}`);
      checkRoutine(type, routine);
      if (!["top", "bottom"].includes(place))
        fail("invalid", `bad place ${place}`);
      const title = requireText(subject, "subject");
      const set = checkSteps(steps);
      if (parent !== null) checkParent(parent, repo.hash);
      const at = now();
      const id = repo.nextId++;
      const card = {
        key: `CO-${repo.hash}-${id}`,
        shortKey: `CO-${id}`,
        repo: repo.hash,
        id,
        type,
        status: "initial",
        subject: title,
        summary,
        ac: [...ac],
        parent,
        rank: endRank(ranked(repo.hash), place === "top"),
        pick: null,
        branch: null,
        pr: null,
        issue: null,
        blockCause: null,
        routine,
        round: 0,
        steps: set,
        createdAt: at,
        updatedAt: at,
        activity: [],
      };
      log(card, "created", `Created ${routine ? "routine " : ""}${type}`);
      data.cards.push(card);
      return present(card);
    },

    updateCard(key, patch = {}) {
      bindPatch(patch);
      const card = mustFind(key);
      const { status } = effective(card);
      if (status === "merged" || status === "closed")
        forbidden(`cannot edit a ${status} card`);
      const next = {};
      if (patch.subject !== undefined)
        next.subject = limitText(patch.subject, "subject", MAX.subject);
      if (patch.summary !== undefined) {
        maxRunes(patch.summary, "summary", MAX.summary);
        next.summary = patch.summary;
      }
      if (patch.ac !== undefined) next.ac = checkAC(patch.ac);
      if (patch.type !== undefined) {
        if (!TYPES.includes(patch.type))
          fail("invalid", `bad type ${patch.type}`);
        next.type = patch.type;
      }
      if (patch.parent !== undefined) {
        if (patch.parent !== null) checkNewParent(card, patch.parent);
        next.parent = patch.parent;
      }
      if (patch.branch !== undefined)
        next.branch = patch.branch === null ? null : checkBranch(patch.branch);
      if (patch.pr !== undefined)
        next.pr = patch.pr === null ? null : checkPR(patch.pr);
      if (patch.routine !== undefined) next.routine = patch.routine;
      if (patch.steps !== undefined) next.steps = checkSteps(patch.steps);
      checkRoutine(next.type ?? card.type, next.routine ?? card.routine);
      for (const [name, value] of Object.entries(next)) {
        if (JSON.stringify(value) === JSON.stringify(card[name])) continue;
        card[name] = clone(value);
        log(card, "edit", editText(name, value));
      }
      return present(card);
    },

    moveCard(key, target = {}) {
      const card = mustFind(key);
      const { before, after } = target;
      if ((before === undefined) === (after === undefined))
        fail("invalid", "give exactly one of before or after");
      const anchorKey = before ?? after;
      if (anchorKey === key) fail("invalid", "cannot move a card onto itself");
      const anchor = mustFind(anchorKey);
      if (anchor.repo !== card.repo)
        fail("cross_repo", "cards are in different repositories");
      const list = ranked(card.repo).filter((c) => c !== card);
      list.splice(
        list.indexOf(anchor) + (after !== undefined ? 1 : 0),
        0,
        card,
      );
      place(list, card);
      log(
        card,
        "reorder",
        `Moved ${before !== undefined ? "before" : "after"} ${anchorKey}`,
      );
      return list.map(listed);
    },

    comment(key, text) {
      const card = mustFind(key);
      log(card, "comment", requireText(text, "text"));
      return present(card);
    },

    close(key, text) {
      const card = mustFind(key);
      const { status } = effective(card);
      if (status === "closed") forbidden(`cannot close a ${status} card`);
      setStatus(card, "closed", "close", requireText(text, "text"));
      // The server's blockStacked: the open cards stacked on it, in rank order.
      const open = ["initial", "queued", "planning", "processing", "verifying"];
      const stacked = ranked(card.repo).filter(
        (c) => c.stackedOn === key && open.includes(c.status),
      );
      for (const c of stacked) {
        setStatus(
          c,
          "blocked",
          "block",
          `Base ${key} was closed before the board saw it land on the default branch; restack this card onto the default branch or close it`,
        );
        c.blockCause = "base_closed";
      }
      return { ...present(card), stackedBlocked: stacked.map((c) => c.key) };
    },

    // The server's CloseMerged: every merged card of the repo, in rank order.
    closeMerged(repo, text) {
      if (!data.repos.some((r) => r.hash === repo))
        fail("invalid", `unknown repository ${repo}`);
      const reason = requireText(
        text || "Closed with every merged card from the board",
        "text",
      );
      const merged = ranked(repo).filter(
        (c) => effective(c).status === "merged",
      );
      for (const c of merged) {
        c.status = "closed";
        c.pick = null;
        log(c, "close", reason, { from: "merged", to: "closed" });
      }
      return merged.map(listed);
    },

    unblock(key, to, text) {
      const card = mustFind(key);
      if (effective(card).status !== "blocked")
        forbidden("only a blocked card can be unblocked");
      if (emptyGoal(card) && to !== "initial" && to !== "queued")
        fail("invalid", "an empty goal unblocks to initial or queued");
      if (!STATUSES.includes(to) || to === "merged" || to === "blocked")
        fail("invalid", `cannot unblock to ${to}`);
      if (to === "queued") approved(repoOf(card.repo));
      setStatus(card, to, "status", requireText(text, "text"));
      if (emptyGoal(card) && to === "queued") log(card, "queue", "Queued");
      return present(card);
    },

    createWorkspace({ slug, name } = {}) {
      if (!/^[a-z][a-z0-9-]{2,39}$/.test(slug ?? ""))
        fail(
          "invalid",
          "slug must be 3 to 40 characters of a-z, 0-9 and -, starting with a letter",
        );
      if (data.workspaces.some((w) => w.slug === slug))
        throw new ApiError("conflict", `workspace ${slug} already exists`, 409);
      const w = {
        slug,
        name: name?.trim() || slug,
        role: "owner",
        createdAt: now(),
      };
      data.workspaces.push(w);
      return clone(w);
    },

    deleteWorkspace(slug, confirm) {
      const w = data.workspaces.find((x) => x.slug === slug);
      if (!w) fail("not_found", `workspace ${slug} not found`);
      if (slug === "default")
        throw new ApiError(
          "conflict",
          "the default workspace cannot be deleted",
          409,
        );
      if (w.role !== "owner")
        forbidden(`only an owner of workspace ${slug} can delete it`);
      if (confirm !== slug)
        fail("invalid", `confirm the deletion with the workspace slug ${slug}`);
      const gone = new Set(
        data.repos.filter((r) => r.workspace === slug).map((r) => r.hash),
      );
      data.repos = data.repos.filter((r) => !gone.has(r.hash));
      data.cards = data.cards.filter((c) => !gone.has(c.repo));
      data.workspaces = data.workspaces.filter((x) => x !== w);
      return null;
    },

    createToken({
      name,
      access,
      allRepos = false,
      repos = [],
      expiresInDays = 90,
    }) {
      if (!session.user)
        throw new ApiError("unauthorized", "sign in with GitHub", 401);
      if (!String(name ?? "").trim()) fail("invalid", "name is required");
      if (access !== "read" && access !== "write")
        fail("invalid", "access must be read or write");
      if (allRepos === repos.length > 0)
        fail("invalid", "name the token's repos, or allRepos");
      for (const hash of repos) repoOf(hash);
      const at = now();
      const token = {
        id: (data.tokens.at(-1)?.id ?? 0) + 1,
        login: session.user.login,
        name: name.trim(),
        access,
        allRepos,
        repos: [...repos].sort(),
        createdAt: at,
        expiresAt: new Date(
          Date.parse(at) + expiresInDays * 86400000,
        ).toISOString(),
        lastUsedAt: null,
      };
      data.tokens.push(token);
      return { ...clone(token), token: `cot_fake${token.id}` };
    },

    revokeToken(id) {
      const at = data.tokens.findIndex((tok) => tok.id === id);
      if (at === -1) fail("not_found", `agent token ${id} not found`);
      data.tokens.splice(at, 1);
      return null;
    },

    queueCard: (key) => requeue(key, "initial", "queued", "queue"),

    unqueueCard: (key) => requeue(key, "queued", "initial", "unqueue"),

    // A rough stand-in for the server's FileTrees: every root beneath key,
    // all or none; queue queues each filed task and bug.
    fileTrees(key, { roots = [], queue = false } = {}) {
      const parent = mustFind(key);
      const saved = clone({ cards: data.cards, repos: data.repos });
      const file = (root, under) => {
        const card = writes.createCard({
          repo: parent.repo,
          type: root.type,
          subject: root.subject,
          summary: root.summary ?? "",
          ac: root.ac ?? [],
          parent: under,
        });
        if (queue && !nests(card)) writes.queueCard(card.key);
        return {
          card: listed(find(card.key)),
          children: (root.children ?? []).map((c) => file(c, card.key)),
        };
      };
      try {
        if (roots.length === 0) fail("invalid", "roots is required");
        return { roots: roots.map((r) => file(r, key)) };
      } catch (err) {
        data.cards = saved.cards;
        data.repos = saved.repos;
        throw err;
      }
    },
  };

  // The CardOut admin's routes (docs/api.md "CardOut admins"), for a session user with admin.
  const BUILTIN = ["free", "unlimited"];
  const mustAdmin = () => {
    if (session.user?.admin !== true)
      forbidden("only a CardOut admin (CARDOUT_ADMINS) can use the admin API");
  };
  // A page of rows whose fields hold q, ignoring case, as { items, total }.
  const adminPage = (rows, { q = "", limit = 50, offset = 0 } = {}, fields) => {
    if (limit < 1 || limit > 200) fail("invalid", "limit must be 1 to 200");
    const needle = String(q).trim().toLowerCase();
    const kept = needle
      ? rows.filter((r) =>
          fields(r).some((f) =>
            String(f ?? "")
              .toLowerCase()
              .includes(needle),
          ),
        )
      : rows;
    return { items: kept.slice(offset, offset + limit), total: kept.length };
  };
  const planOf = (name) =>
    data.plans.find((p) => p.name === name) ??
    fail("not_found", `plan ${name} not found`);
  const wsOf = (slug) =>
    data.workspaces.find((w) => w.slug === slug) ??
    fail("not_found", `workspace ${slug} not found`);
  const wsRepos = (slug) =>
    data.repos.filter((r) => (r.workspace || "default") === slug);
  // A workspace's GET /plan body: its plan, usage and state.
  const wsPlan = (w) => {
    const repos = wsRepos(w.slug);
    const hashes = new Set(repos.map((r) => r.hash));
    const usage = {
      repos: repos.length,
      members: w.members ?? 1,
      cards: data.cards.filter((c) => hashes.has(c.repo)).length,
    };
    const { name, maxRepos, maxMembers, maxCards } = planOf(
      w.plan ?? "unlimited",
    );
    const over = [
      [maxRepos, usage.repos],
      [maxMembers, usage.members],
      [maxCards, usage.cards],
    ].some(([max, used]) => max != null && used > max);
    const state = w.state ?? (over ? "grace" : "ok");
    return {
      workspace: w.slug,
      plan: { name, maxRepos, maxMembers, maxCards },
      usage,
      state,
      graceUntil: state === "grace" ? "2026-12-29T00:00:00Z" : null,
    };
  };
  const adminRepo = (r) => ({
    hash: r.hash,
    name: r.name,
    url: r.url,
    workspace: r.workspace || "default",
    readStatus: r.readStatus,
    lastReadError: r.lastReadError,
    lastCheckAt: r.lastCheckAt ?? r.lastReadAt ?? null,
    tokenSource: r.tokenSource ?? (r.hasToken ? "repo" : "none"),
    linkDeactivated: r.linkDeactivated === true,
    review: r.review,
    reviewRequestedBy: r.reviewRequestedBy ?? null,
    reviewRequestedAt: r.reviewRequestedAt ?? null,
    reviewedBy: r.reviewedBy ?? null,
    reviewedAt: r.reviewedAt ?? null,
  });
  // As the store's DecideRepo: the decision is about `url`, the one the admin was shown.
  const decideRepo = (hash, url, review) => {
    mustAdmin();
    const r = repoOf(hash);
    const conflict = (message) => {
      throw new ApiError("conflict", message, 409);
    };
    if (!url)
      fail("invalid", "url must be the repository URL the decision is about");
    if (!r.url) conflict(`repository ${hash} has no URL to review`);
    if (r.url !== url)
      conflict(
        `repository ${hash} now has the URL ${r.url}, not the one this decision is about`,
      );
    if (r.review === review) return clone(adminRepo(r));
    if (r.review === "approved")
      conflict(
        `repository ${hash} is already approved; it can no longer be rejected`,
      );
    Object.assign(r, {
      review,
      reviewedBy: session.user.login,
      reviewedAt: now(),
    });
    serverRow(review === "approved" ? "repo.approve" : "repo.reject", {
      workspace: r.workspace || "default",
      repo: hash,
      url,
    });
    return clone(adminRepo(r));
  };
  const userOf = (id) =>
    data.users.find((u) => u.userId === Number(id)) ??
    fail("not_found", `user ${id} not found`);
  const serverRow = (action, detail) =>
    data.serverAudit.push({
      seq: data.serverAudit.length + 1,
      at: now(),
      actor: { kind: "human", name: session.user.login },
      action,
      detail,
    });

  // When the last test alert went out, which holds the next one back ALERT_TEST_MS.
  const ALERT_TEST_MS = 10000;
  let lastAlertTest = null;

  const admin = {
    adminOverview() {
      mustAdmin();
      const plans = data.workspaces.map(wsPlan);
      return {
        users: {
          total: data.users.length,
          deactivated: data.users.filter((u) => u.deactivatedAt).length,
        },
        workspaces: {
          total: plans.length,
          grace: plans.filter((p) => p.state === "grace").length,
          readOnly: plans.filter((p) => p.state === "read_only").length,
        },
        repos: {
          total: data.repos.length,
          unreadable: data.repos.filter((r) => r.readStatus === "unreadable")
            .length,
        },
        pendingRepos: data.repos.filter((r) => r.review === "pending").length,
        cards: data.cards.length,
        sessions: data.users.reduce((n, u) => n + (u.sessions ?? 0), 0),
        agentTokens: data.users.reduce((n, u) => n + (u.agentTokens ?? 0), 0),
      };
    },

    adminUsers({ state, ...params } = {}) {
      mustAdmin();
      const rows = data.users.filter(
        (u) => !state || (state === "deactivated") === Boolean(u.deactivatedAt),
      );
      const { items, total } = adminPage(rows, params, (u) => [
        u.login,
        u.name,
      ]);
      // A user may carry the detail's workspaces and borrowing; the list leaves them out.
      return clone({
        users: items.map(({ workspaces, borrowing, ...u }) => u),
        total,
      });
    },

    adminUser(id) {
      mustAdmin();
      return clone({ workspaces: [], borrowing: [], ...userOf(id) });
    },

    deactivateUser(id) {
      mustAdmin();
      const u = userOf(id);
      if (u.protected)
        fail("conflict", "a CardOut admin cannot be deactivated");
      if (!u.deactivatedAt) {
        Object.assign(u, {
          deactivatedAt: now(),
          deactivatedBy: session.user.login,
          sessions: 0,
        });
        serverRow("user.deactivate", { userId: u.userId, login: u.login });
      }
      return clone(u);
    },

    reactivateUser(id) {
      mustAdmin();
      const u = userOf(id);
      if (u.deactivatedAt) {
        Object.assign(u, { deactivatedAt: null, deactivatedBy: null });
        serverRow("user.reactivate", { userId: u.userId, login: u.login });
      }
      return clone(u);
    },

    signOutUser(id) {
      mustAdmin();
      const u = userOf(id);
      const ended = u.sessions ?? 0;
      u.sessions = 0;
      serverRow("user.signout", {
        userId: u.userId,
        login: u.login,
        sessions: ended,
      });
      return { ended };
    },

    adminRepos({ workspace: slug, status, review, repo, ...params } = {}) {
      mustAdmin();
      const rows = data.repos
        .map(adminRepo)
        .filter(
          (r) =>
            (!slug || r.workspace === slug) &&
            (!status || r.readStatus === status) &&
            (!repo || r.hash === repo) &&
            (!review || r.review === review),
        );
      const { items, total } = adminPage(rows, params, (r) => [r.name, r.url]);
      return clone({ repos: items, total });
    },

    approveRepo: (hash, url) => decideRepo(hash, url, "approved"),

    rejectRepo: (hash, url) => decideRepo(hash, url, "rejected"),

    adminWorkspaces(params = {}) {
      mustAdmin();
      const rows = data.workspaces.map((w) => ({
        ...wsPlan(w),
        name: w.name,
        createdAt: w.createdAt,
        owners: w.owners ?? [],
      }));
      const { items, total } = adminPage(rows, params, (w) => [
        w.workspace,
        w.name,
      ]);
      return clone({ workspaces: items, total });
    },

    adminPlans() {
      mustAdmin();
      return clone({
        plans: data.plans.map((p) => ({
          ...p,
          builtin: BUILTIN.includes(p.name),
          workspaces: data.workspaces.filter(
            (w) => (w.plan ?? "unlimited") === p.name,
          ).length,
        })),
      });
    },

    // The server-wide log, served newest first two at a time, as audit().
    adminAudit(before) {
      mustAdmin();
      const rows = [...data.serverAudit]
        .reverse()
        .filter((e) => !before || e.seq < before);
      const entries = rows.slice(0, 2);
      return clone({
        entries,
        next: rows.length > 2 ? entries[entries.length - 1].seq : null,
      });
    },

    alertChannels() {
      mustAdmin();
      return { channels: [...alerts.channels] };
    },

    // As POST /admin/alerts/test: conflict with no channel, 429 within 10 s of the last test.
    testAlerts() {
      mustAdmin();
      if (alerts.channels.length === 0)
        throw new ApiError(
          "conflict",
          "no alert channel is set: set CARDOUT_ALERT_SLACK_WEBHOOK, or CARDOUT_ALERT_TELEGRAM_TOKEN with CARDOUT_ALERT_TELEGRAM_CHAT",
          409,
        );
      const at = Date.parse(now());
      if (lastAlertTest != null && at - lastAlertTest < ALERT_TEST_MS)
        throw new ApiError(
          "rate_limited",
          "too many requests for this alert test: retry later",
          429,
          Math.ceil((lastAlertTest + ALERT_TEST_MS - at) / 1000),
        );
      lastAlertTest = at;
      const results = alerts.channels.map((channel) => ({
        channel,
        ok: !alerts.reasons?.[channel],
        reason: alerts.reasons?.[channel] ?? "",
      }));
      serverRow("alerts.test", { results });
      return clone({ results });
    },

    // A limit left out is no limit, as PUT /admin/plans/:name.
    setPlan(name, limits = {}) {
      mustAdmin();
      if (BUILTIN.includes(name))
        fail("conflict", `plan ${name} is built in and cannot be changed`);
      const plan = {
        name,
        maxRepos: limits.maxRepos ?? null,
        maxMembers: limits.maxMembers ?? null,
        maxCards: limits.maxCards ?? null,
      };
      const at = data.plans.findIndex((p) => p.name === name);
      if (at === -1) data.plans.push(plan);
      else data.plans[at] = plan;
      serverRow("plan.set", { plan: name });
      return clone(plan);
    },

    assignPlan(slug, plan) {
      mustAdmin();
      const w = wsOf(slug);
      planOf(plan);
      w.plan = plan;
      delete w.state;
      serverRow("plan.assign", { workspace: slug, plan });
      return clone(wsPlan(w));
    },
  };

  let muted = 0;
  const record =
    (method, fn, notify) =>
    (...args) => {
      calls.push({ method, args: clone(args) });
      return new Promise((resolve) => resolve(fn(...args))).then((out) => {
        if (notify && !muted) for (const l of listeners) l();
        return out;
      });
    };

  const fake = { calls };
  for (const [name, fn] of Object.entries(reads))
    fake[name] = record(name, fn, false);
  for (const [name, fn] of Object.entries(writes))
    fake[name] = record(name, fn, true);
  // The client's admin writes change nothing the board shows, so they tell no subscriber.
  for (const [name, fn] of Object.entries(admin))
    fake[name] = record(name, fn, false);
  // A cardout-board file ({ format, repositories: [{ hash, name, url?, cards }] }) into the
  // shown workspace, as POST /import plans and writes it. Recorded with the file's name and
  // size; only a written import notifies.
  fake.importWorkspace = async (
    file,
    { dryRun = false, replace = false, confirm } = {},
  ) => {
    calls.push({
      method: "importWorkspace",
      args: [
        { name: file.name, size: file.size },
        { dryRun, replace, confirm },
      ],
    });
    manager();
    if (file.size > 50 << 20)
      throw new ApiError("too_large", "the import file is over 50 MiB", 413);
    let board;
    try {
      board = JSON.parse(await file.text());
    } catch {
      throw new ApiError("invalid", "the file is not JSON", 409);
    }
    if (board?.format !== "cardout-board")
      throw new ApiError(
        "invalid",
        "the file is not a cardout-board file",
        409,
      );
    const slug = workspace ?? "default";
    const p = {
      dryRun,
      added: [],
      replaced: [],
      refused: [],
      repos: 0,
      cards: 0,
    };
    if (replace && confirm !== slug)
      p.refused.push(
        `on_conflict=replace needs confirm set to this workspace's slug ${slug}`,
      );
    const count = (hash) => data.cards.filter((c) => c.repo === hash).length;
    let exists = false;
    // As the server: the file's own review is ignored; a new repository waits while the review is
    // on, a replaced one keeps its state with the same URL.
    const imported = (r, here) =>
      here && here.url === (r.url ?? null)
        ? here.review
        : r.url && session.repoReview === true
          ? "pending"
          : "approved";
    for (const r of board.repositories ?? []) {
      const here = data.repos.find((x) => x.hash === r.hash);
      const one = {
        hash: r.hash,
        name: r.name,
        url: r.url ?? null,
        review: imported(r, here),
        cards: (r.cards ?? []).length,
        currentCards: here ? count(r.hash) : 0,
      };
      if (!here) p.added.push(one);
      else if ((here.workspace || "default") !== slug)
        p.refused.push(`repository ${r.hash} cannot be imported here`);
      else {
        p.replaced.push(one);
        if (!replace) {
          exists = true;
          p.refused.push(`repository ${r.hash} already exists`);
        }
      }
    }
    if (exists)
      p.refused.push(
        `pass on_conflict=replace with confirm=${slug} to replace a repository that already exists`,
      );
    const mine = data.repos.filter((r) => (r.workspace || "default") === slug);
    p.repos = mine.length + p.added.length;
    p.cards =
      mine.reduce((n, r) => n + count(r.hash), 0) +
      p.added.reduce((n, r) => n + r.cards, 0) +
      (replace
        ? p.replaced.reduce((n, r) => n + r.cards - r.currentCards, 0)
        : 0);
    for (const [max, have, what] of [
      [plan.maxRepos, p.repos, "repositories"],
      [plan.maxCards, p.cards, "cards"],
    ])
      if (max != null && have > max)
        p.refused.push(
          `the ${plan.name} plan allows ${max} ${what}, and this import would make ${have}`,
        );
    if (dryRun) return clone(p);
    if (p.refused.length > 0)
      throw new ApiError(
        "conflict",
        `import refused: ${p.refused.join("; ")}`,
        409,
      );
    for (const r of board.repositories) {
      const review = imported(
        r,
        data.repos.find((x) => x.hash === r.hash),
      );
      data.repos = data.repos.filter((x) => x.hash !== r.hash);
      data.cards = data.cards.filter((c) => c.repo !== r.hash);
      const { cards: list = [], ...repo } = r;
      data.repos.push(
        repoDefaults({
          ...repo,
          review,
          workspace: slug,
          needsRelink: app?.linked == null,
        }),
      );
      data.cards.push(...clone(list).map((c) => ({ ...c, repo: r.hash })));
    }
    for (const l of listeners) l();
    return clone(p);
  };
  fake.setWorkspace = (slug) => {
    workspace = slug ?? null;
  };
  fake.workspace = () => workspace;
  fake.subscribe = (fn) => {
    listeners.add(fn);
    return () => listeners.delete(fn);
  };
  // What happens away from this client, which the real one has no method for.
  fake.remote = {
    // Another client's writes: those `work` makes tell no subscriber, as the
    // board hears of them only from the stream (live).
    async quiet(work) {
      muted++;
      try {
        return await work();
      } finally {
        muted--;
      }
    },
    // The merge check landing `key`: the card is merged, telling no subscriber.
    land: (key) => setStatus(mustFind(key), "merged", "merge", "Landed"),
    // What the stream tells the subscribers: info as api.watch gives it,
    // { repos, touched? }.
    live(info = { repos: false }) {
      for (const l of listeners) l(info);
    },
  };
  // No stream in tests: watch is logged and its stop is a no-op.
  fake.watch = (repo) => {
    calls.push({ method: "watch", args: [repo] });
    return () => {};
  };
  return fake;
}
