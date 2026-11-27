import defaultSeed from "./seed.js";

export const STATUSES = [
  "initial",
  "planning",
  "processing",
  "verifying",
  "merged",
  "closed",
  "blocked",
];
export const BOARD_STATUSES = [
  "initial",
  "planning",
  "processing",
  "verifying",
  "merged",
];
export const SIDE_STATUSES = ["blocked", "closed"];
export const TYPES = ["epic", "story", "task", "bug"];
export const SCHEMA_VERSION = 1;

const KEY_VERSION = "cardout.mock.version";
const KEY_DATA = "cardout.mock.data";
const KEY_SESSION = "cardout.mock.session";
const PLACES = ["top", "bottom"];

export class StoreError extends Error {
  constructor(code, message) {
    super(message);
    this.name = "StoreError";
    this.code = code;
  }
}

const fail = (code, message) => {
  throw new StoreError(code, message);
};

const clone = (value) => structuredClone(value);

const asList = (value) =>
  value === undefined ? null : Array.isArray(value) ? value : [value];

const isText = (v) => typeof v === "string";
const isObject = (v) => typeof v === "object" && v !== null;
const isTextOrNull = (v) => v === null || isText(v);

const validEvent = (a) =>
  isObject(a) &&
  isText(a.at) &&
  isText(a.kind) &&
  isText(a.text) &&
  isObject(a.actor) &&
  isText(a.actor.kind) &&
  isText(a.actor.name) &&
  (a.from === undefined || STATUSES.includes(a.from)) &&
  (a.to === undefined || STATUSES.includes(a.to));

const validCard = (c) =>
  isObject(c) &&
  isText(c.key) &&
  isText(c.repo) &&
  Number.isInteger(c.id) &&
  TYPES.includes(c.type) &&
  STATUSES.includes(c.status) &&
  isText(c.subject) &&
  isText(c.summary) &&
  Array.isArray(c.ac) &&
  c.ac.every(isText) &&
  isTextOrNull(c.parent) &&
  Number.isFinite(c.rank) &&
  (c.pick === null ||
    (isObject(c.pick) && isText(c.pick.at) && isText(c.pick.agent))) &&
  isTextOrNull(c.branch) &&
  isTextOrNull(c.pr) &&
  isText(c.createdAt) &&
  isText(c.updatedAt) &&
  Array.isArray(c.activity) &&
  c.activity.every(validEvent);

const validRepo = (r) =>
  isObject(r) && isText(r.hash) && isText(r.name) && Number.isInteger(r.nextId);

const validData = (d) =>
  Array.isArray(d?.repos) &&
  Array.isArray(d?.cards) &&
  d.repos.every(validRepo) &&
  d.cards.every(validCard);

const validSession = (s) =>
  isObject(s) &&
  isObject(s.user) &&
  isText(s.user.login) &&
  s.user.login !== "" &&
  isText(s.user.name) &&
  isText(s.user.initials) &&
  Number.isFinite(s.user.hue);

const requireText = (text, what) => {
  if (typeof text !== "string" || text.trim() === "")
    fail("invalid", `${what} is required`);
  return text.trim();
};

export function createStore({
  storage,
  now = () => new Date().toISOString(),
  seed = defaultSeed,
}) {
  const listeners = new Set();
  let data = load();
  let saved = JSON.stringify(data);

  function load() {
    if (storage.getItem(KEY_VERSION) === String(SCHEMA_VERSION)) {
      try {
        const parsed = JSON.parse(storage.getItem(KEY_DATA));
        if (validData(parsed)) return parsed;
      } catch {
        // unparsable data falls through to reseed
      }
    }
    return writeSeed();
  }

  function writeSeed() {
    const fresh = clone(seed);
    storage.setItem(KEY_VERSION, String(SCHEMA_VERSION));
    storage.setItem(KEY_DATA, JSON.stringify(fresh));
    return fresh;
  }

  function notify() {
    for (const fn of listeners) fn();
  }

  // On a failed write, roll memory back to the last persisted state.
  function commit() {
    const next = JSON.stringify(data);
    try {
      storage.setItem(KEY_DATA, next);
    } catch (err) {
      data = JSON.parse(saved);
      throw err;
    }
    saved = next;
    notify();
  }

  function repoOf(hash) {
    return data.repos.find((r) => r.hash === hash);
  }

  function find(key) {
    return data.cards.find((c) => c.key === key);
  }

  function mustFind(key) {
    return find(key) ?? fail("not_found", `card ${key} not found`);
  }

  function ranked(repo) {
    return data.cards
      .filter((c) => c.repo === repo)
      .sort((a, b) => a.rank - b.rank);
  }

  function renumber(list) {
    list.forEach((c, i) => {
      c.rank = i;
    });
  }

  function log(card, actor, kind, text, extra = {}) {
    const at = now();
    card.activity.push({ at, actor: clone(actor), kind, text, ...extra });
    card.updatedAt = at;
  }

  function setStatus(card, to, kind, text, actor) {
    const from = card.status;
    card.status = to;
    card.pick = null;
    log(card, actor, kind, text, { from, to });
  }

  // Each method runs synchronously inside a Promise so thrown StoreErrors reject.
  const wrap =
    (fn) =>
    (...args) =>
      new Promise((resolve) => resolve(fn(...args)));

  const api = {
    listRepos() {
      return clone(data.repos);
    },

    listCards({ repo, status, type } = {}) {
      if (!repoOf(repo)) fail("invalid", `unknown repository ${repo}`);
      const statuses = asList(status);
      const types = asList(type);
      return clone(
        ranked(repo).filter(
          (c) =>
            (!statuses || statuses.includes(c.status)) &&
            (!types || types.includes(c.type)),
        ),
      );
    },

    counts({ repo } = {}) {
      if (!repoOf(repo)) fail("invalid", `unknown repository ${repo}`);
      const out = Object.fromEntries(STATUSES.map((s) => [s, 0]));
      for (const c of data.cards) if (c.repo === repo) out[c.status] += 1;
      return out;
    },

    getCard(key) {
      const card = find(key);
      return card ? clone(card) : null;
    },

    getAncestors(key) {
      const out = [];
      for (let c = mustFind(key); c.parent;) {
        c = mustFind(c.parent);
        out.unshift(clone(c));
      }
      return out;
    },

    getTree(key) {
      const build = (card) => ({
        card: clone(card),
        children: ranked(card.repo)
          .filter((c) => c.parent === card.key)
          .map(build),
      });
      return build(mustFind(key));
    },

    createCard(input, actor) {
      const {
        repo: hash,
        type,
        subject,
        summary = "",
        ac = [],
        parent = null,
        place = "bottom",
      } = input ?? {};
      const repo =
        repoOf(hash) ?? fail("invalid", `unknown repository ${hash}`);
      if (!TYPES.includes(type)) fail("invalid", `bad type ${type}`);
      if (!PLACES.includes(place)) fail("invalid", `bad place ${place}`);
      const title = requireText(subject, "subject");
      if (typeof summary !== "string") fail("invalid", "summary must be text");
      if (!Array.isArray(ac) || !ac.every((x) => typeof x === "string"))
        fail("invalid", "ac must be a list of text");
      if (parent !== null && mustFind(parent).repo !== repo.hash)
        fail("cross_repo", "parent must be in the same repository");

      const at = now();
      const id = repo.nextId++;
      const card = {
        key: `CO-${repo.hash}-${id}`,
        repo: repo.hash,
        id,
        type,
        subject: title,
        summary,
        ac: [...ac],
        status: "initial",
        parent,
        rank: 0,
        pick: null,
        branch: null,
        pr: null,
        createdAt: at,
        updatedAt: at,
        activity: [],
      };
      log(card, actor, "created", `Created ${type}`);
      const list = ranked(repo.hash);
      if (place === "top") list.unshift(card);
      else list.push(card);
      renumber(list);
      data.cards.push(card);
      commit();
      return clone(card);
    },

    moveCard(key, target, actor) {
      const card = mustFind(key);
      const { before, after } = target ?? {};
      if ((before === undefined) === (after === undefined))
        fail("invalid", "give exactly one of before or after");
      const anchorKey = before ?? after;
      if (anchorKey === key) fail("invalid", "cannot move a card onto itself");
      const anchor = mustFind(anchorKey);
      if (anchor.repo !== card.repo)
        fail("cross_repo", "cards are in different repositories");

      const list = ranked(card.repo).filter((c) => c !== card);
      const at = list.indexOf(anchor) + (after !== undefined ? 1 : 0);
      list.splice(at, 0, card);
      renumber(list);
      log(
        card,
        actor,
        "reorder",
        `Moved ${before !== undefined ? "before" : "after"} ${anchorKey}`,
      );
      commit();
      return clone(list);
    },

    comment(key, text, actor) {
      const card = mustFind(key);
      log(card, actor, "comment", requireText(text, "comment"));
      commit();
      return clone(card);
    },

    close(key, text, actor) {
      const card = mustFind(key);
      if (card.status === "merged" || card.status === "closed")
        fail("forbidden", `cannot close a ${card.status} card`);
      setStatus(card, "closed", "close", requireText(text, "reason"), actor);
      commit();
      return clone(card);
    },

    unblock(key, to, text, actor) {
      const card = mustFind(key);
      if (card.status !== "blocked")
        fail("forbidden", "only a blocked card can be unblocked");
      if (!STATUSES.includes(to) || to === "merged" || to === "blocked")
        fail("invalid", `cannot unblock to ${to}`);
      setStatus(card, to, "status", requireText(text, "reason"), actor);
      commit();
      return clone(card);
    },

    getSession() {
      const raw = storage.getItem(KEY_SESSION);
      if (raw === null) return null;
      try {
        const session = JSON.parse(raw);
        if (validSession(session)) return session;
      } catch {
        // unparsable session falls through to sign-out
      }
      storage.removeItem(KEY_SESSION);
      return null;
    },

    setSession(session) {
      if (session == null) storage.removeItem(KEY_SESSION);
      else storage.setItem(KEY_SESSION, JSON.stringify(session));
      notify();
    },

    reset() {
      data = writeSeed();
      saved = JSON.stringify(data);
      notify();
    },
  };

  const store = Object.fromEntries(
    Object.entries(api).map(([name, fn]) => [name, wrap(fn)]),
  );
  store.subscribe = (fn) => {
    listeners.add(fn);
    return () => listeners.delete(fn);
  };
  return store;
}
