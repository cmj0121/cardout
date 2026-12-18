// Tests for api.js: each client method's request and error mapping, and that
// the shared fake API (support/fake-api.js) behaves like the server it stands
// in for.
import { test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi, derive } from "../support/fake-api.js";
import { ApiError, createApi } from "../../static/js/lib/api.js";

// A fetch that records each request and answers from `reply(url, init)`.
function fakeFetch(reply = () => [200, {}]) {
  const calls = [];
  const fn = async (url, init) => {
    calls.push({
      url,
      method: init.method,
      headers: init.headers,
      body: init.body === undefined ? undefined : JSON.parse(init.body),
    });
    const [status, body, headers = {}] = reply(url, init);
    return {
      ok: status >= 200 && status < 300,
      status,
      headers: { get: (name) => headers[name] ?? null },
      json: async () => {
        if (typeof body === "string") throw new SyntaxError("not json");
        return body;
      },
    };
  };
  return { fn, calls };
}

const fail = (status, code, message) => [status, { error: { code, message } }];

test("reads go to /api/v1 with JSON headers", async () => {
  const { fn, calls } = fakeFetch(() => [200, [{ hash: "AB12CD34" }]]);
  const api = createApi({ fetchFn: fn });
  assert.deepEqual(await api.listRepos(), [{ hash: "AB12CD34" }]);
  assert.equal(calls[0].url, "/api/v1/repos");
  assert.equal(calls[0].method, "GET");
  assert.equal(calls[0].headers["Content-Type"], "application/json");
  assert.equal(calls[0].body, undefined);
});

test("overview reads every repo's counts and blocked cards", async () => {
  const repo = { hash: "AB12CD34", name: "a", counts: {}, blocked: [] };
  const { fn, calls } = fakeFetch(() => [200, { repos: [repo] }]);
  const api = createApi({ fetchFn: fn });
  assert.deepEqual(await api.overview(), [repo]);
  assert.equal(calls[0].url, "/api/v1/overview");
});

test("plan reads the shown workspace's plan and usage", async () => {
  const plan = { workspace: "acme", plan: { name: "free" }, usage: {} };
  const { fn, calls } = fakeFetch(() => [200, plan]);
  const api = createApi({ fetchFn: fn });
  assert.deepEqual(await api.plan(), plan);
  api.setWorkspace("acme");
  await api.plan();
  assert.deepEqual(
    calls.map((c) => c.url),
    ["/api/v1/plan", "/api/v1/w/acme/plan"],
  );
});

test("listCards repeats status and type query params", async () => {
  const { fn, calls } = fakeFetch(() => [200, []]);
  const api = createApi({ fetchFn: fn, base: "/x" });
  await api.listCards({ repo: "AB12CD34" });
  await api.listCards({
    repo: "AB12CD34",
    status: ["blocked", "closed"],
    type: "bug",
  });
  assert.deepEqual(
    calls.map((c) => c.url),
    [
      "/x/repos/AB12CD34/cards",
      "/x/repos/AB12CD34/cards?status=blocked&status=closed&type=bug",
    ],
  );
});

test("listCards follows X-Next-Cursor to the last page, keeping the filters", async () => {
  const pages = {
    "": [[{ id: 1 }, { id: 2 }], "c1"],
    c1: [[{ id: 3 }, { id: 4 }], "c2"],
    c2: [[{ id: 5 }], null],
  };
  const { fn, calls } = fakeFetch((url) => {
    const [cards, next] =
      pages[new URL(url, "http://x").searchParams.get("cursor") ?? ""];
    return [200, cards, next ? { "X-Next-Cursor": next } : {}];
  });
  const api = createApi({ fetchFn: fn, base: "/x" });
  const cards = await api.listCards({ repo: "AB12CD34", type: "bug" });
  assert.deepEqual(
    cards.map((c) => c.id),
    [1, 2, 3, 4, 5],
  );
  assert.deepEqual(
    calls.map((c) => c.url),
    [
      "/x/repos/AB12CD34/cards?type=bug",
      "/x/repos/AB12CD34/cards?type=bug&cursor=c1",
      "/x/repos/AB12CD34/cards?type=bug&cursor=c2",
    ],
  );
});

test("listCards stops at a cursor it has seen, and after 1000 pages", async () => {
  const again = fakeFetch((url) => [
    200,
    [{ url }],
    { "X-Next-Cursor": "same" },
  ]);
  const looped = await createApi({ fetchFn: again.fn }).listCards({
    repo: "AB12CD34",
  });
  assert.equal(looped.length, 2);
  assert.equal(again.calls.length, 2);

  let n = 0;
  const endless = fakeFetch(() => [
    200,
    [{ n }],
    { "X-Next-Cursor": `c${++n}` },
  ]);
  const many = await createApi({ fetchFn: endless.fn }).listCards({
    repo: "AB12CD34",
  });
  assert.equal(endless.calls.length, 1000);
  assert.equal(many.length, 1000);
});

test("listCards rejects when a later page fails", async () => {
  const { fn } = fakeFetch((url) =>
    url.includes("cursor=")
      ? fail(400, "invalid", "bad cursor")
      : [200, [{ id: 1 }], { "X-Next-Cursor": "c1" }],
  );
  await assert.rejects(
    createApi({ fetchFn: fn }).listCards({ repo: "AB12CD34" }),
    {
      code: "invalid",
    },
  );
});

test("listCards repeats touched, beside the other filters", async () => {
  const { fn, calls } = fakeFetch(() => [200, []]);
  const api = createApi({ fetchFn: fn, base: "/x" });
  await api.listCards({ repo: "AB12CD34", touched: "CO-AB12CD34-1" });
  await api.listCards({
    repo: "AB12CD34",
    type: "bug",
    touched: ["CO-AB12CD34-1", "CO-AB12CD34-2"],
  });
  await api.listCards({ repo: "AB12CD34", touched: [] });
  assert.deepEqual(
    calls.map((c) => c.url),
    [
      "/x/repos/AB12CD34/cards?touched=CO-AB12CD34-1",
      "/x/repos/AB12CD34/cards?type=bug&touched=CO-AB12CD34-1&touched=CO-AB12CD34-2",
      "/x/repos/AB12CD34/cards",
    ],
  );
});

test("listRuns reads the repo's runs, with an optional limit", async () => {
  const run = { id: 1, run: "nightly", cards: [] };
  const { fn, calls } = fakeFetch(() => [200, { runs: [run] }]);
  const api = createApi({ fetchFn: fn });
  assert.deepEqual(await api.listRuns({ repo: "AB12CD34" }), [run]);
  await api.listRuns({ repo: "AB12CD34", limit: 3 });
  assert.deepEqual(
    calls.map((c) => c.url),
    ["/api/v1/repos/AB12CD34/runs", "/api/v1/repos/AB12CD34/runs?limit=3"],
  );
});

test("each method hits its endpoint with the documented body", async () => {
  const { fn, calls } = fakeFetch(() => [200, {}]);
  const api = createApi({ fetchFn: fn });
  const actor = { kind: "human", name: "cmj" };
  const K = "CO-AB12CD34-3";
  await api.createRepo({ url: "https://github.com/me/demo", name: "" });
  await api.createRepo({
    url: "https://github.com/me/two",
    name: "two",
    token: "ghp_x",
  });
  await api.updateRepo("AB12CD34", { url: "git@host.test:me/two" });
  await api.updateRepo("AB12CD34", { token: null });
  await api.refreshRepo("AB12CD34");
  await api.deleteRepo("AB12CD34");
  await api.linkLogin("AB12CD34");
  await api.importIssues("AB12CD34");
  await api.counts({ repo: "AB12CD34" });
  await api.rules({ repo: "AB12CD34" });
  await api.getCard(K);
  await api.getCard("CO-3", { repo: "AB12CD34" });
  await api.getAncestors(K);
  await api.getTree(K);
  await api.createCard(
    {
      repo: "AB12CD34",
      type: "task",
      subject: "S",
      summary: "",
      ac: ["a"],
      parent: null,
      place: "top",
    },
    actor,
  );
  await api.updateCard(K, { subject: "T", branch: "feat/x" }, actor);
  await api.moveCard(K, { after: "CO-AB12CD34-1" }, actor);
  await api.comment(K, "hi", actor);
  await api.close(K, "done", actor);
  await api.unblock(K, "planning", "fixed", actor);
  await api.closeMerged("AB12CD34");
  await api.closeMerged("AB12CD34", "tidy");
  await api.queueCard(K, actor);
  await api.unqueueCard(K, actor);
  assert.deepEqual(
    calls.map((c) => [c.method, c.url, c.body]),
    [
      ["POST", "/api/v1/repos", { url: "https://github.com/me/demo" }],
      [
        "POST",
        "/api/v1/repos",
        { url: "https://github.com/me/two", name: "two", token: "ghp_x" },
      ],
      ["PATCH", "/api/v1/repos/AB12CD34", { url: "git@host.test:me/two" }],
      ["PATCH", "/api/v1/repos/AB12CD34", { token: null }],
      ["POST", "/api/v1/repos/AB12CD34/refresh", undefined],
      ["DELETE", "/api/v1/repos/AB12CD34", undefined],
      ["POST", "/api/v1/repos/AB12CD34/link-login", undefined],
      ["POST", "/api/v1/repos/AB12CD34/issues/import", undefined],
      ["GET", "/api/v1/repos/AB12CD34/counts", undefined],
      ["GET", "/api/v1/repos/AB12CD34/rules", undefined],
      ["GET", `/api/v1/cards/${K}`, undefined],
      ["GET", "/api/v1/cards/CO-3?repo=AB12CD34", undefined],
      ["GET", `/api/v1/cards/${K}/ancestors`, undefined],
      ["GET", `/api/v1/cards/${K}/tree`, undefined],
      [
        "POST",
        "/api/v1/repos/AB12CD34/cards",
        {
          type: "task",
          subject: "S",
          summary: "",
          ac: ["a"],
          parent: null,
          place: "top",
        },
      ],
      ["PATCH", `/api/v1/cards/${K}`, { subject: "T", branch: "feat/x" }],
      ["POST", `/api/v1/cards/${K}/move`, { after: "CO-AB12CD34-1" }],
      ["POST", `/api/v1/cards/${K}/comments`, { text: "hi" }],
      ["POST", `/api/v1/cards/${K}/close`, { text: "done" }],
      ["POST", `/api/v1/cards/${K}/unblock`, { to: "planning", text: "fixed" }],
      ["POST", "/api/v1/repos/AB12CD34/merged/close", {}],
      ["POST", "/api/v1/repos/AB12CD34/merged/close", { text: "tidy" }],
      ["POST", `/api/v1/cards/${K}/queue`, {}],
      ["POST", `/api/v1/cards/${K}/unqueue`, {}],
    ],
  );
});

test("session, sign-out and the GitHub picker hit their endpoints", async () => {
  const { fn, calls } = fakeFetch((url) =>
    url === "/auth/logout" ? [204, "no body"] : [200, { results: [] }],
  );
  const api = createApi({ fetchFn: fn });
  await api.session();
  assert.equal(await api.logout({ forgetToken: true }), null);
  await api.logout();
  await api.githubRepos();
  await api.githubRepos({ page: 3 });
  await api.importRepos(["me/a", "org/b"]);
  assert.deepEqual(
    calls.map((c) => [c.method, c.url, c.body]),
    [
      ["GET", "/api/v1/session", undefined],
      ["POST", "/auth/logout", { forgetToken: true }],
      ["POST", "/auth/logout", { forgetToken: false }],
      ["GET", "/api/v1/github/repos?page=1", undefined],
      ["GET", "/api/v1/github/repos?page=3", undefined],
      ["POST", "/api/v1/github/import", { repos: ["me/a", "org/b"] }],
    ],
  );
});

test("a 401 calls onUnauthorized and still rejects", async () => {
  let seen = 0;
  const { fn } = fakeFetch(() =>
    fail(401, "unauthorized", "sign in with GitHub"),
  );
  const api = createApi({ fetchFn: fn, onUnauthorized: () => seen++ });
  await assert.rejects(api.comment("CO-AB12CD34-1", "x"), {
    code: "unauthorized",
    status: 401,
  });
  await assert.rejects(api.githubRepos(), { code: "unauthorized" });
  assert.equal(seen, 2);

  const other = fakeFetch(() => fail(404, "not_found", "off"));
  const quiet = createApi({ fetchFn: other.fn, onUnauthorized: () => seen++ });
  await assert.rejects(quiet.githubRepos(), { code: "not_found" });
  assert.equal(seen, 2);
});

test("an import notifies once and drops one repos echo per created repo", async () => {
  const { fn } = fakeFetch(() => [
    200,
    {
      results: [
        { fullName: "me/a", status: "created" },
        { fullName: "me/b", status: "exists" },
        { fullName: "me/c", status: "created" },
        { fullName: "me/d", status: "error" },
      ],
    },
  ]);
  let onChange;
  const api = createApi({
    fetchFn: fn,
    connectFn: (opts) => {
      onChange = opts.onChange;
      return () => {};
    },
  });
  let fired = 0;
  api.subscribe(() => fired++);
  api.watch("AB12CD34");
  await api.importRepos(["me/a", "me/b", "me/c", "me/d"]);
  assert.equal(fired, 1);
  onChange({ changes: [{ kind: "repos" }] });
  onChange({ changes: [{ kind: "repos" }] });
  assert.equal(fired, 1, "both created repos' changes are echoes");
  onChange({ changes: [{ kind: "repos" }] });
  assert.equal(fired, 2);
});

test("watch passes keepHidden through to the stream", () => {
  let got;
  const api = createApi({
    fetchFn: async () => {},
    connectFn: (opts) => {
      got = opts;
      return () => {};
    },
  });
  const keepHidden = () => true;
  api.watch("AB12CD34", { keepHidden });
  assert.equal(got.keepHidden, keepHidden);
});

test("an import that created nothing expects no echo", async () => {
  const { fn } = fakeFetch(() => [
    200,
    { results: [{ fullName: "me/b", status: "exists" }] },
  ]);
  let onChange;
  const api = createApi({
    fetchFn: fn,
    connectFn: (opts) => {
      onChange = opts.onChange;
      return () => {};
    },
  });
  let fired = 0;
  api.subscribe(() => fired++);
  api.watch("AB12CD34");
  await api.importRepos(["me/b"]);
  onChange({ changes: [{ kind: "repos" }] });
  assert.equal(fired, 2);
});

test("an issue import expects the echo of the cards it filed", async () => {
  const filed = ["CO-AB12CD34-7", "CO-AB12CD34-8"];
  const { fn } = fakeFetch(() => [
    200,
    { imported: filed.map((key) => ({ key })), skipped: 1 },
  ]);
  let onChange;
  const api = createApi({
    fetchFn: fn,
    connectFn: (opts) => {
      onChange = opts.onChange;
      return () => {};
    },
  });
  let fired = 0;
  api.subscribe(() => fired++);
  api.watch("AB12CD34");
  assert.deepEqual(await api.importIssues("AB12CD34"), {
    imported: filed.map((key) => ({ key })),
    skipped: 1,
  });
  assert.equal(fired, 1);
  onChange({ changes: [{ kind: "cards", keys: filed }] });
  assert.equal(fired, 1, "the import's own change is an echo");
  onChange({ changes: [{ kind: "cards", keys: filed }] });
  assert.equal(fired, 2);
});

test("queueing an epic expects one echo per card it moved", async () => {
  const moved = ["CO-AB12CD34-3", "CO-AB12CD34-4"];
  const { fn } = fakeFetch(() => [200, moved.map((key) => ({ key }))]);
  let onChange;
  const api = createApi({
    fetchFn: fn,
    connectFn: (opts) => {
      onChange = opts.onChange;
      return () => {};
    },
  });
  let fired = 0;
  api.subscribe(() => fired++);
  api.watch("AB12CD34");
  const out = await api.queueCard("CO-AB12CD34-1");
  assert.deepEqual(
    out.map((c) => c.key),
    moved,
  );
  assert.equal(fired, 1);
  for (const key of moved)
    onChange({ changes: [{ kind: "cards", keys: [key] }] });
  assert.equal(fired, 1, "each moved card's change is an echo");
  onChange({ changes: [{ kind: "cards", keys: ["CO-AB12CD34-1"] }] });
  assert.equal(fired, 2, "the epic itself was not moved");
  await api.unqueueCard("CO-AB12CD34-1");
  assert.equal(fired, 3);
  onChange({ changes: [{ kind: "cards", keys: moved }] });
  assert.equal(fired, 3, "one change carrying every moved key is an echo too");
});

test("non-2xx rejects with the server's code and message", async () => {
  const { fn } = fakeFetch(() => fail(409, "forbidden", "cannot close"));
  const api = createApi({ fetchFn: fn });
  await assert.rejects(api.close("CO-AB12CD34-1", "x"), (err) => {
    assert.ok(err instanceof ApiError);
    assert.equal(err.code, "forbidden");
    assert.equal(err.message, "cannot close");
    assert.equal(err.status, 409);
    return true;
  });
});

test("an error without a JSON body still rejects with the status", async () => {
  const { fn } = fakeFetch(() => [502, "Bad Gateway"]);
  const api = createApi({ fetchFn: fn });
  await assert.rejects(api.listRepos(), { code: "http", status: 502 });
});

test("a fetch rejection becomes a network ApiError", async () => {
  const api = createApi({
    fetchFn: async () => {
      throw new TypeError("Failed to fetch");
    },
  });
  await assert.rejects(api.listRepos(), (err) => {
    assert.ok(err instanceof ApiError);
    assert.equal(err.code, "network");
    assert.match(err.message, /server/);
    return true;
  });
});

test("getCard is null on not_found and rules is null on 404", async () => {
  const { fn } = fakeFetch(() => fail(404, "not_found", "missing"));
  const api = createApi({ fetchFn: fn });
  assert.equal(await api.getCard("CO-AB12CD34-9"), null);
  assert.equal(await api.rules({ repo: "AB12CD34" }), null);
  await assert.rejects(api.getTree("CO-AB12CD34-9"), { code: "not_found" });
});

test("getCard and rules still reject on other errors", async () => {
  const { fn } = fakeFetch(() => fail(400, "invalid", "bad"));
  const api = createApi({ fetchFn: fn });
  await assert.rejects(api.getCard("x"), { code: "invalid" });
  await assert.rejects(api.rules({ repo: "x" }), { code: "invalid" });
});

test("subscribe fires after each successful write only", async () => {
  let ok = true;
  const { fn } = fakeFetch(() => (ok ? [200, {}] : fail(400, "invalid", "x")));
  const api = createApi({ fetchFn: fn });
  let fired = 0;
  const off = api.subscribe(() => fired++);
  await api.listRepos();
  await api.comment("CO-AB12CD34-1", "hi");
  assert.equal(fired, 1);
  ok = false;
  await assert.rejects(api.comment("CO-AB12CD34-1", ""));
  assert.equal(fired, 1);
  ok = true;
  off();
  await api.comment("CO-AB12CD34-1", "hi");
  assert.equal(fired, 1);
});

test("the default fetch is called with globalThis as this", async () => {
  const seen = [];
  const original = globalThis.fetch;
  globalThis.fetch = function () {
    seen.push(this);
    return Promise.resolve({ ok: true, status: 200, json: async () => [] });
  };
  try {
    await createApi().listRepos();
  } finally {
    globalThis.fetch = original;
  }
  assert.equal(seen.length, 1);
  assert.equal(seen[0], globalThis);
});

test("the shared fake offers the same methods as the real client", () => {
  const methods = (o) =>
    Object.keys(o)
      .filter((k) => typeof o[k] === "function")
      .sort();
  assert.deepEqual(
    methods(createFakeApi()),
    methods(createApi({ fetchFn: async () => {} })),
  );
});

test("the shared fake rejects with the server's ApiError codes", async () => {
  const fake = createFakeApi({
    repos: [
      { hash: "AB12CD34", name: "a", url: "https://github.com/me/taken" },
      { hash: "CD34AB12", name: "b" },
    ],
    cards: [
      { key: "CO-AB12CD34-1", repo: "AB12CD34", id: 1, type: "task" },
      { key: "CO-CD34AB12-1", repo: "CD34AB12", id: 1, type: "task" },
      {
        key: "CO-AB12CD34-2",
        repo: "AB12CD34",
        id: 2,
        type: "task",
        status: "closed",
      },
    ],
  });
  const code = async (p) => {
    const err = await p.then(
      () => null,
      (e) => e,
    );
    assert.ok(err instanceof ApiError, String(err));
    return err.code;
  };
  assert.equal(await code(fake.listCards({ repo: "00000000" })), "not_found");
  assert.equal(await code(fake.comment("CO-AB12CD34-1", " ")), "invalid");
  assert.equal(await code(fake.close("CO-AB12CD34-2", "x")), "forbidden");
  assert.equal(
    await code(fake.moveCard("CO-AB12CD34-1", { before: "CO-CD34AB12-1" })),
    "cross_repo",
  );
  assert.equal(
    await code(fake.createRepo({ url: "https://github.com/me/taken" })),
    "conflict",
  );
  assert.equal(await fake.getCard("CO-AB12CD34-9"), null);
  assert.equal(await fake.rules({ repo: "00000000" }), null);
  const card = await fake.createCard({
    repo: "AB12CD34",
    type: "bug",
    subject: "x",
  });
  assert.equal(card.key, "CO-AB12CD34-3");
  assert.deepEqual(card.activity[0].actor, { kind: "human", name: "local" });
  assert.equal(fake.calls.at(-1).method, "createCard");
});

test("derive follows the server: done → merged/closed, started → queued", () => {
  assert.equal(derive([]), "initial");
  assert.equal(derive(["initial", "initial"]), "initial");
  assert.equal(derive(["initial", "queued"]), "queued");
  assert.equal(derive(["initial", "planning"]), "queued");
  assert.equal(derive(["merged", "blocked"]), "queued");
  assert.equal(derive(["merged", "closed"]), "merged");
  assert.equal(derive(["closed", "closed"]), "closed");
});

test("the shared fake derives epic/story status in every read, an empty one keeps its own", async () => {
  const R = "AB12CD34";
  const card = (id, type, extra = {}) => ({
    key: `CO-${R}-${id}`,
    repo: R,
    id,
    type,
    subject: `S${id}`,
    ...extra,
  });
  const fake = createFakeApi({
    repos: [{ hash: R, name: "a" }],
    cards: [
      card(1, "epic", { status: "verifying" }),
      card(2, "story", { parent: `CO-${R}-1` }),
      card(3, "task", { parent: `CO-${R}-2`, status: "planning" }),
      card(4, "task", { parent: `CO-${R}-2` }),
      card(5, "story"),
      card(6, "epic", { status: "closed" }),
      card(7, "task", { status: "merged" }),
    ],
  });
  const byKey = async (q) =>
    Object.fromEntries(
      (await fake.listCards({ repo: R, ...q })).map((c) => [
        c.id,
        [c.status, c.derived],
      ]),
    );
  assert.deepEqual(await byKey({}), {
    1: ["queued", true],
    2: ["queued", true],
    3: ["planning", false],
    4: ["initial", false],
    5: ["initial", false],
    6: ["closed", false],
    7: ["merged", false],
  });
  assert.deepEqual(Object.keys(await byKey({ status: "queued" })), ["1", "2"]);
  assert.deepEqual(await fake.counts({ repo: R }), {
    initial: 2,
    queued: 2,
    planning: 1,
    processing: 0,
    verifying: 0,
    merged: 1,
    closed: 1,
    blocked: 0,
  });
  assert.equal((await fake.getCard(`CO-${R}-1`)).status, "queued");
  const tree = await fake.getTree(`CO-${R}-1`);
  assert.deepEqual(
    [tree.card.derived, tree.children[0].card.status],
    [true, "queued"],
  );

  await fake.close(`CO-${R}-3`, "dropped");
  await fake.close(`CO-${R}-4`, "dropped");
  assert.equal((await fake.getCard(`CO-${R}-1`)).status, "closed");
});

test("the shared fake closes merged cards like the server", async () => {
  const R = "AB12CD34";
  const k = (id) => `CO-${R}-${id}`;
  const fake = createFakeApi({
    repos: [{ hash: R, name: "a" }],
    cards: [
      { key: k(1), repo: R, id: 1, type: "story", subject: "S1" },
      {
        key: k(2),
        repo: R,
        id: 2,
        type: "task",
        subject: "S2",
        parent: k(1),
        status: "merged",
      },
      {
        key: k(3),
        repo: R,
        id: 3,
        type: "bug",
        subject: "S3",
        status: "verifying",
      },
      {
        key: k(4),
        repo: R,
        id: 4,
        type: "task",
        subject: "S4",
        status: "merged",
      },
    ],
  });
  const closed = await fake.closeMerged(R);
  assert.deepEqual(
    closed.map((c) => [c.key, c.status]),
    [
      [k(1), "closed"],
      [k(2), "closed"],
      [k(4), "closed"],
    ],
  );
  assert.deepEqual(
    closed.map((c) => "activity" in c),
    [false, false, false],
  );
  assert.deepEqual(
    (await Promise.all(closed.map((c) => fake.getCard(c.key)))).map(
      (c) => c.activity.at(-1).from,
    ),
    ["merged", "merged", "merged"],
  );
  assert.equal((await fake.getCard(k(3))).status, "verifying");
  assert.deepEqual(await fake.closeMerged(R), []);
  await assert.rejects(fake.closeMerged("00000000"), { code: "invalid" });
  const single = createFakeApi({
    repos: [{ hash: R, name: "a" }],
    cards: [
      {
        key: k(1),
        repo: R,
        id: 1,
        type: "task",
        subject: "S",
        status: "merged",
      },
    ],
  });
  assert.equal((await single.close(k(1), "done")).status, "closed");
});

test("the shared fake queues and unqueues like the server", async () => {
  const R = "AB12CD34";
  const card = (id, type, extra = {}) => ({
    key: `CO-${R}-${id}`,
    repo: R,
    id,
    type,
    subject: `S${id}`,
    ...extra,
  });
  const k = (id) => `CO-${R}-${id}`;
  const picked = { agent: "codex", at: "2026-11-30T11:00:00Z" };
  const fake = createFakeApi({
    repos: [{ hash: R, name: "a" }],
    cards: [
      card(1, "epic"),
      card(2, "story", { parent: k(1) }),
      card(3, "task", { parent: k(2) }),
      card(4, "bug", { parent: k(1) }),
      card(5, "task", { parent: k(1), status: "planning" }),
      card(6, "task", { status: "queued", pick: picked }),
    ],
  });
  const keys = (cards) => cards.map((c) => c.key);

  assert.deepEqual(keys(await fake.queueCard(k(1))), [k(3), k(4)]);
  assert.equal((await fake.getCard(k(3))).status, "queued");
  assert.deepEqual((await fake.getCard(k(4))).activity.at(-1), {
    at: (await fake.getCard(k(4))).activity.at(-1).at,
    actor: { kind: "human", name: "local" },
    kind: "queue",
    text: "Queued",
    from: "initial",
    to: "queued",
  });
  await assert.rejects(fake.queueCard(k(1)), { code: "invalid" });
  await assert.rejects(fake.queueCard(k(5)), {
    message: "cannot queue a planning card",
  });
  await assert.rejects(fake.unqueueCard(k(6)), {
    message: `${k(6)} is held by codex`,
  });

  assert.deepEqual(keys(await fake.unqueueCard(k(3))), [k(3)]);
  assert.equal((await fake.getCard(k(3))).status, "initial");
  await assert.rejects(fake.unqueueCard(k(2)), {
    message: "nothing to unqueue",
  });
  assert.deepEqual(keys(await fake.unqueueCard(k(1))), [k(4)]);
});

test("the shared fake queues an empty goal itself and an epic's empty stories with its tasks", async () => {
  const R = "AB12CD34";
  const k = (id) => `CO-${R}-${id}`;
  const card = (id, type, extra = {}) => ({
    key: k(id),
    repo: R,
    id,
    type,
    subject: `S${id}`,
    ...extra,
  });
  const picked = { agent: "codex", at: "2026-11-30T11:00:00Z" };
  const fake = createFakeApi({
    repos: [{ hash: R, name: "a" }],
    cards: [
      card(1, "epic"),
      card(2, "story", { parent: k(1) }),
      card(3, "task", { parent: k(1) }),
      card(4, "story", { parent: k(1), status: "queued", pick: picked }),
      card(5, "story", { status: "planning" }),
    ],
  });
  const keys = (cards) => cards.map((c) => c.key);

  assert.deepEqual(keys(await fake.queueCard(k(1))), [k(2), k(3)]);
  assert.deepEqual(
    [(await fake.getCard(k(2))).status, (await fake.getCard(k(2))).derived],
    ["queued", false],
  );
  assert.deepEqual(keys(await fake.unqueueCard(k(2))), [k(2)]);
  assert.deepEqual(keys(await fake.queueCard(k(2))), [k(2)]);
  await assert.rejects(fake.unqueueCard(k(4)), {
    message: `${k(4)} is held by codex`,
  });
  await assert.rejects(fake.queueCard(k(5)), {
    message: "cannot queue a planning card",
  });
});

test("the shared fake unblocks an empty goal only to initial or queued", async () => {
  const R = "AB12CD34";
  const k = (id) => `CO-${R}-${id}`;
  const fake = createFakeApi({
    repos: [{ hash: R, name: "a" }],
    cards: [
      { key: k(1), repo: R, id: 1, type: "story", status: "blocked" },
      { key: k(2), repo: R, id: 2, type: "epic", status: "blocked" },
    ],
  });
  await assert.rejects(fake.unblock(k(1), "verifying", "why"), {
    code: "invalid",
  });
  const back = await fake.unblock(k(1), "queued", "agreed");
  assert.equal(back.status, "queued");
  assert.equal(back.activity.at(-1).kind, "queue");
  assert.equal(
    (await fake.unblock(k(2), "initial", "later")).status,
    "initial",
  );
});

test("the shared fake carries blockCause like the server", async () => {
  const R = "AB12CD34";
  const k = (id) => `CO-${R}-${id}`;
  const fake = createFakeApi({
    repos: [{ hash: R, name: "a" }],
    cards: [
      { key: k(1), repo: R, id: 1, type: "task", status: "blocked" },
      {
        key: k(2),
        repo: R,
        id: 2,
        type: "task",
        status: "blocked",
        blockCause: "question",
      },
      { key: k(3), repo: R, id: 3, type: "task", blockCause: "question" },
    ],
  });
  const cause = async (key) => (await fake.getCard(key)).blockCause;
  assert.equal(await cause(k(1)), "unknown");
  assert.equal(await cause(k(2)), "question");
  assert.equal(await cause(k(3)), null);
  assert.equal(
    (await fake.unblock(k(2), "queued", "answered")).blockCause,
    null,
  );
  const made = await fake.createCard({ repo: R, type: "task", subject: "x" });
  assert.equal(made.blockCause, null);
});

test("the shared fake lists cards without activity, with lastQueue and lastBlock", async () => {
  const R = "AB12CD34";
  const k = (id) => `CO-${R}-${id}`;
  const agent = { kind: "agent", name: "claude" };
  const move = { at: "2026-11-23T09:00:00Z", actor: agent, kind: "block" };
  const fake = createFakeApi({
    repos: [{ hash: R, name: "a" }],
    cards: [
      { key: k(1), repo: R, id: 1, type: "story" },
      {
        key: k(2),
        repo: R,
        id: 2,
        type: "task",
        parent: k(1),
        status: "blocked",
        activity: [{ ...move, to: "blocked", text: "Which one?" }],
      },
      {
        key: k(3),
        repo: R,
        id: 3,
        type: "task",
        activity: [{ ...move, to: "blocked", text: "old" }],
      },
    ],
  });
  const [queued] = await fake.queueCard(k(3));
  const tree = await fake.getTree(k(1));
  const lists = [
    await fake.listCards({ repo: R }),
    await fake.getAncestors(k(2)),
    await fake.moveCard(k(3), { before: k(2) }),
    [queued, tree.card, tree.children[0].card],
  ];
  for (const list of lists)
    for (const c of list) assert.equal("activity" in c, false, c.key);
  const listed = Object.fromEntries(lists[0].map((c) => [c.key, c]));
  assert.deepEqual(listed[k(2)].lastBlock, {
    at: move.at,
    actor: agent,
    text: "Which one?",
  });
  assert.equal(listed[k(2)].lastQueue, undefined);
  assert.equal(listed[k(3)].lastBlock, undefined);
  assert.deepEqual(listed[k(3)].lastQueue, queued.lastQueue);
  assert.deepEqual(queued.lastQueue.actor, { kind: "human", name: "local" });

  const one = await fake.getCard(k(3));
  assert.deepEqual(
    one.activity.map((a) => a.kind),
    ["block", "queue", "reorder"],
  );
  assert.deepEqual(one.lastQueue, queued.lastQueue);
  const back = (await fake.unqueueCard(k(3)))[0];
  assert.deepEqual(back.lastQueue, queued.lastQueue);
  assert.equal(
    (await fake.unblock(k(2), "queued", "the first")).lastBlock,
    undefined,
  );
});

test("the shared fake rejects a closed parent like the server", async () => {
  const R = "AB12CD34";
  const fake = createFakeApi({
    repos: [{ hash: R, name: "a" }],
    cards: [
      { key: `CO-${R}-1`, repo: R, id: 1, type: "task", status: "closed" },
      { key: `CO-${R}-2`, repo: R, id: 2, type: "task" },
      { key: `CO-${R}-3`, repo: R, id: 3, type: "epic" },
      {
        key: `CO-${R}-4`,
        repo: R,
        id: 4,
        type: "task",
        status: "closed",
        parent: `CO-${R}-3`,
      },
    ],
  });
  const input = { repo: R, type: "task", subject: "x" };
  await assert.rejects(fake.createCard({ ...input, parent: `CO-${R}-1` }), {
    code: "forbidden",
    status: 409,
    message: `parent CO-${R}-1 is closed`,
  });
  await assert.rejects(fake.updateCard(`CO-${R}-2`, { parent: `CO-${R}-1` }), {
    code: "forbidden",
    status: 409,
  });
  // An epic that only reads as closed (derived) still takes children.
  assert.equal((await fake.getCard(`CO-${R}-3`)).status, "closed");
  const child = await fake.createCard({ ...input, parent: `CO-${R}-3` });
  assert.equal(child.parent, `CO-${R}-3`);
});

// connectFn stand-in: records each stream and lets a test push a change.
function fakeConnect() {
  const streams = [];
  const fn = (opts) => {
    const stream = { ...opts, closed: false };
    streams.push(stream);
    return () => (stream.closed = true);
  };
  return { fn, streams };
}

test("watch fires the subscribers on each live change", () => {
  const live = fakeConnect();
  const api = createApi({ fetchFn: async () => {}, connectFn: live.fn });
  let fired = 0;
  api.subscribe(() => fired++);
  const statuses = [];
  const stop = api.watch("AB12CD34", { onStatus: (s) => statuses.push(s) });
  assert.equal(live.streams[0].repo, "AB12CD34");
  live.streams[0].onStatus("live");
  live.streams[0].onChange({ kinds: ["cards"] });
  assert.equal(fired, 1);
  assert.deepEqual(statuses, ["live"]);
  stop();
  assert.equal(live.streams[0].closed, true);
});

test("a watched stream asks a plain read whether it is still signed in", async () => {
  const live = fakeConnect();
  let status = 200;
  let unauthorized = 0;
  const { fn, calls } = fakeFetch(() =>
    status === 200 ? [200, {}] : fail(status, "unauthorized", "sign in"),
  );
  const api = createApi({
    fetchFn: fn,
    connectFn: live.fn,
    onUnauthorized: () => unauthorized++,
  });
  api.watch("AB12CD34");
  const { authorized } = live.streams[0];
  assert.equal(await authorized(), true);
  assert.equal(calls[0].url, "/api/v1/repos/AB12CD34/counts");
  status = 503;
  assert.equal(await authorized(), true);
  status = 401;
  assert.equal(await authorized(), false);
  assert.equal(unauthorized, 1);
});

test("watching every repo streams with a null repo and checks the repo list", async () => {
  const live = fakeConnect();
  const { fn, calls } = fakeFetch(() => [200, []]);
  const api = createApi({ fetchFn: fn, connectFn: live.fn });
  api.watch(null);
  assert.equal(live.streams[0].repo, null);
  assert.equal(await live.streams[0].authorized(), true);
  assert.equal(calls[0].url, "/api/v1/repos");
});

test("watching another repo closes the previous stream", () => {
  const live = fakeConnect();
  const api = createApi({ fetchFn: async () => {}, connectFn: live.fn });
  const stopA = api.watch("AAAAAAAA");
  api.watch("BBBBBBBB");
  assert.deepEqual(
    live.streams.map((s) => [s.repo, s.closed]),
    [
      ["AAAAAAAA", true],
      ["BBBBBBBB", false],
    ],
  );
  // A stale stop does not close the newer stream.
  stopA();
  assert.equal(live.streams[1].closed, false);
});

test("a live change waits while busy and fires once when it ends", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const live = fakeConnect();
  const api = createApi({ fetchFn: async () => {}, connectFn: live.fn });
  let fired = 0;
  api.subscribe(() => fired++);
  let busy = true;
  const stop = api.watch("AB12CD34", { busy: () => busy });
  live.streams[0].onChange({ kinds: ["cards"] });
  live.streams[0].onChange({ kinds: ["cards"] });
  t.mock.timers.tick(2000);
  assert.equal(fired, 0);
  busy = false;
  t.mock.timers.tick(500);
  assert.equal(fired, 1);
  t.mock.timers.tick(5000);
  assert.equal(fired, 1);
  // Stopping drops a held change.
  busy = true;
  live.streams[0].onChange({ kinds: ["cards"] });
  stop();
  busy = false;
  t.mock.timers.tick(5000);
  assert.equal(fired, 1);
});

test("a live change says whether the repositories changed, kept while busy", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const live = fakeConnect();
  const api = createApi({ fetchFn: async () => {}, connectFn: live.fn });
  const seen = [];
  api.subscribe((info) => seen.push(info));
  let busy = false;
  api.watch("AB12CD34", { busy: () => busy });
  live.streams[0].onChange({ changes: [{ kind: "cards", keys: ["x"] }] });
  live.streams[0].onChange({ changes: [{ kind: "repos", keys: [] }] });
  busy = true;
  live.streams[0].onChange({ changes: [{ kind: "repos", keys: [] }] });
  live.streams[0].onChange({ changes: [{ kind: "cards", keys: ["y"] }] });
  busy = false;
  t.mock.timers.tick(500);
  assert.deepEqual(seen, [{ repos: false }, { repos: true }, { repos: true }]);
});

const complete = (...keys) => ({ kind: "cards", keys, complete: true });

test("a live burst of only complete cards changes tells which cards to read again", () => {
  const live = fakeConnect();
  const api = createApi({ fetchFn: async () => {}, connectFn: live.fn });
  const seen = [];
  api.subscribe((info) => seen.push(info));
  api.watch("AB12CD34");
  const burst = (...changes) => live.streams[0].onChange({ changes });
  burst(complete("a"));
  burst(complete("a", "b"), complete("c"));
  assert.deepEqual(seen, [
    { repos: false, touched: ["a"] },
    { repos: false, touched: ["a", "b", "c"] },
  ]);
  seen.length = 0;
  burst({ kind: "ready", keys: [] });
  burst({ kind: "resync", keys: [] });
  burst({ kind: "rules", keys: [] });
  burst({ kind: "cards", keys: ["a"] });
  burst(complete("a"), { kind: "cards", keys: ["b"] });
  burst(complete(...Array.from({ length: 51 }, (_, i) => `k${i}`)));
  burst(complete("a"), { kind: "repos", keys: [] });
  assert.deepEqual(seen, [
    { repos: false },
    { repos: false },
    { repos: false },
    { repos: false },
    { repos: false },
    { repos: false },
    { repos: true },
  ]);
});

test("changes held while busy tell together which cards to read again", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const live = fakeConnect();
  const api = createApi({ fetchFn: async () => {}, connectFn: live.fn });
  const seen = [];
  api.subscribe((info) => seen.push(info));
  let busy = true;
  api.watch("AB12CD34", { busy: () => busy });
  const burst = (...changes) => live.streams[0].onChange({ changes });
  burst(complete("a"));
  burst(complete("b", "a"));
  busy = false;
  t.mock.timers.tick(500);
  assert.deepEqual(seen, [{ repos: false, touched: ["a", "b"] }]);
  // One held change that names no cards makes the whole of them a refetch.
  busy = true;
  burst(complete("a"));
  burst({ kind: "cards", keys: ["b"] });
  burst(complete("c"));
  busy = false;
  t.mock.timers.tick(500);
  assert.deepEqual(seen[1], { repos: false });
  // What was held is told once: the next change starts over.
  burst(complete("d"));
  assert.deepEqual(seen[2], { repos: false, touched: ["d"] });
});

test("a complete change that echoes an own write is still dropped", async () => {
  const live = fakeConnect();
  const { fn } = fakeFetch();
  const api = createApi({ fetchFn: fn, connectFn: live.fn });
  const seen = [];
  api.subscribe((info) => seen.push(info));
  api.watch("AB12CD34");
  await api.comment("CO-AB12CD34-1", "hi");
  live.streams[0].onChange({ changes: [complete("CO-AB12CD34-1")] });
  assert.deepEqual(seen, [{ repos: false }], "only the own write told");
  live.streams[0].onChange({ changes: [complete("CO-AB12CD34-1")] });
  assert.deepEqual(seen[1], { repos: false, touched: ["CO-AB12CD34-1"] });
});

test("own writes notify subscribers even while busy", async () => {
  const live = fakeConnect();
  const { fn } = fakeFetch();
  const api = createApi({ fetchFn: fn, connectFn: live.fn });
  let fired = 0;
  api.subscribe(() => fired++);
  api.watch("AB12CD34", { busy: () => true });
  await api.comment("CO-AB12CD34-1", "hi");
  assert.equal(fired, 1);
});

test("a close expects the echo of the stacked cards it blocked", async () => {
  const live = fakeConnect();
  const { fn } = fakeFetch(() => [
    200,
    { key: "CO-AB12CD34-1", stackedBlocked: ["CO-AB12CD34-2"] },
  ]);
  const api = createApi({ fetchFn: fn, connectFn: live.fn });
  let fired = 0;
  api.subscribe(() => fired++);
  api.watch("AB12CD34");
  const { onChange } = live.streams[0];
  const out = await api.close("CO-AB12CD34-1", "done");
  assert.deepEqual(out.stackedBlocked, ["CO-AB12CD34-2"]);
  assert.equal(fired, 1);
  const change = { kind: "cards", keys: ["CO-AB12CD34-1", "CO-AB12CD34-2"] };
  onChange({ kinds: ["cards"], changes: [change] });
  assert.equal(
    fired,
    1,
    "the close's change, stacked keys and all, is its echo",
  );
  onChange({ kinds: ["cards"], changes: [change] });
  assert.equal(fired, 2, "a second one is not");
});

test("only a change an own write just caused is dropped as its echo", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const live = fakeConnect();
  const { fn } = fakeFetch((url) =>
    url.endsWith("/repos/AB12CD34/cards")
      ? [200, { key: "CO-AB12CD34-9" }]
      : [200, {}],
  );
  const api = createApi({ fetchFn: fn, connectFn: live.fn });
  let fired = 0;
  api.subscribe(() => fired++);
  api.watch("AB12CD34");
  const { onChange } = live.streams[0];
  const burst = (...changes) =>
    onChange({ kinds: [...new Set(changes.map((c) => c.kind))], changes });
  const cards = (...keys) => ({ kind: "cards", keys });
  const own = "CO-AB12CD34-1";

  await api.comment(own, "hi");
  await api.comment(own, "again");
  await api.moveCard("CO-AB12CD34-2", { before: own });
  await api.createCard({ repo: "AB12CD34", type: "task", subject: "x" });
  assert.equal(fired, 4);
  burst(cards(own), cards("CO-AB12CD34-2"));
  burst(cards("CO-AB12CD34-9"));
  assert.equal(fired, 4, "own keys are echoes");

  // Another client's change in the same window still fires; so does a second
  // change on a key whose one echo was used up.
  for (const other of [
    [cards("CO-AB12CD34-2")],
    [cards("CO-AB12CD34-5")],
    [cards("CO-AB12CD34-9", "CO-AB12CD34-5")],
    [cards()],
    [{ kind: "rules", keys: [] }],
    [{ kind: "repos", keys: [] }],
    [{ kind: "ready", keys: [] }],
    [{ kind: "resync", keys: [] }],
  ]) {
    const before = fired;
    burst(...other);
    assert.equal(fired, before + 1, JSON.stringify(other));
  }

  // The second comment's echo is still expected.
  let before = fired;
  burst(cards(own));
  assert.equal(fired, before, "second comment echo");
  burst(cards(own));
  assert.equal(fired, before + 1, "both comment echoes used up");

  await api.createRepo({ url: "https://github.com/x/y" });
  before = fired;
  burst({ kind: "repos", keys: [] });
  assert.equal(fired, before, "own createRepo echo");
  burst({ kind: "repos", keys: [] });
  assert.equal(fired, before + 1, "one createRepo, one echo");

  // An echo that never came expires.
  await api.comment(own, "late");
  before = fired;
  t.mock.timers.tick(2000);
  burst(cards(own));
  assert.equal(fired, before + 1, "expired");
});

test("workspaces are listed, created and deleted under /api/v1", async () => {
  const { fn, calls } = fakeFetch((url, init) =>
    init.method === "DELETE" ? [204, null] : [200, [{ slug: "default" }]],
  );
  const api = createApi({ fetchFn: fn });
  assert.deepEqual(await api.listWorkspaces(), [{ slug: "default" }]);
  await api.createWorkspace({ slug: "acme", name: "Acme" });
  await api.createWorkspace({ slug: "beta" });
  await api.deleteWorkspace("acme", "acme");
  assert.deepEqual(
    calls.map((c) => [c.method, c.url, c.body]),
    [
      ["GET", "/api/v1/workspaces", undefined],
      ["POST", "/api/v1/workspaces", { slug: "acme", name: "Acme" }],
      ["POST", "/api/v1/workspaces", { slug: "beta" }],
      ["DELETE", "/api/v1/w/acme", { confirm: "acme" }],
    ],
  );
});

test("a workspace shown sends every repo and card call to its routes", async () => {
  const { fn, calls } = fakeFetch((url, init) =>
    url.endsWith("/overview")
      ? [200, { repos: [] }]
      : [init.method === "POST" ? 201 : 200, []],
  );
  const streams = [];
  const api = createApi({
    fetchFn: fn,
    connectFn: (opts) => {
      streams.push(opts);
      return () => {};
    },
  });
  const urls = () => calls.splice(0).map((c) => `${c.method} ${c.url}`);

  assert.equal(api.workspace(), null);
  await api.listRepos();
  await api.overview();
  api.watch(null);
  assert.deepEqual(urls(), ["GET /api/v1/repos", "GET /api/v1/overview"]);
  assert.equal(streams.at(-1).base, "/api/v1");

  api.setWorkspace("acme");
  assert.equal(api.workspace(), "acme");
  await api.listRepos();
  await api.overview();
  await api.getCard("CO-1", { repo: "BBBBBBBB" });
  await api.createRepo({ url: "https://github.com/o/r" });
  await api.githubRepos();
  await api.listWorkspaces();
  await api.session();
  api.watch("BBBBBBBB");
  assert.deepEqual(urls(), [
    "GET /api/v1/w/acme/repos",
    "GET /api/v1/w/acme/overview",
    "GET /api/v1/w/acme/cards/CO-1?repo=BBBBBBBB",
    "POST /api/v1/w/acme/repos",
    "GET /api/v1/w/acme/github/repos?page=1",
    "GET /api/v1/workspaces",
    "GET /api/v1/session",
  ]);
  assert.deepEqual(calls.length, 0);
  assert.equal(streams.at(-1).base, "/api/v1/w/acme");

  api.setWorkspace("default");
  await api.listRepos();
  api.setWorkspace(null);
  await api.listRepos();
  assert.deepEqual(urls(), ["GET /api/v1/repos", "GET /api/v1/repos"]);
});

test("the shared fake scopes and manages workspaces as the server does", async () => {
  const fake = createFakeApi({
    repos: [
      { hash: "AAAAAAAA", name: "a", url: "https://github.com/o/a" },
      {
        hash: "BBBBBBBB",
        name: "b",
        url: "https://github.com/o/b",
        workspace: "acme",
      },
    ],
    workspaces: [
      { slug: "default", name: "Default", role: "owner" },
      { slug: "acme", name: "Acme", role: "owner" },
      { slug: "shared", name: "Shared", role: "admin" },
    ],
  });
  assert.equal((await fake.listWorkspaces()).length, 3);
  fake.setWorkspace("acme");
  assert.equal(fake.workspace(), "acme");
  assert.deepEqual(
    (await fake.listRepos()).map((r) => r.hash),
    ["BBBBBBBB"],
  );
  assert.deepEqual(
    (await fake.overview()).map((r) => r.hash),
    ["BBBBBBBB"],
  );
  const made = await fake.createRepo({ url: "https://github.com/o/c" });
  assert.equal(made.workspace, "acme");

  await assert.rejects(fake.createWorkspace({ slug: "1x" }), {
    code: "invalid",
  });
  await assert.rejects(fake.createWorkspace({ slug: "acme" }), {
    code: "conflict",
  });
  assert.equal(
    (await fake.createWorkspace({ slug: "new-one" })).name,
    "new-one",
  );
  await assert.rejects(fake.deleteWorkspace("nope", "nope"), {
    code: "not_found",
  });
  await assert.rejects(fake.deleteWorkspace("default", "default"), {
    code: "conflict",
  });
  await assert.rejects(fake.deleteWorkspace("shared", "shared"), {
    code: "forbidden",
  });
  await assert.rejects(fake.deleteWorkspace("acme", "x"), { code: "invalid" });
  await fake.deleteWorkspace("acme", "acme");
  assert.deepEqual(
    (await fake.listRepos()).map((r) => r.hash),
    [],
  );
  fake.setWorkspace(null);
  assert.deepEqual(
    (await fake.listRepos()).map((r) => r.hash),
    ["AAAAAAAA"],
  );
});

test("members and grants go to the shown workspace's routes", async () => {
  const { fn, calls } = fakeFetch((url, init) =>
    init.method === "DELETE" ? [204, null] : [200, []],
  );
  const api = createApi({ fetchFn: fn });
  let notified = 0;
  api.subscribe(() => notified++);
  await api.listMembers();
  await api.addMember({ login: "octocat", role: "viewer" });
  await api.setMemberRole(583231, "admin");
  await api.removeMember(583231);
  api.setWorkspace("acme");
  await api.listGrants();
  await api.setGrant({ subject: "583231", repo: "772154CE", access: "read" });
  await api.removeGrant({ subject: "583231", repo: "772154CE" });
  assert.deepEqual(
    calls.map((c) => [c.method, c.url, c.body]),
    [
      ["GET", "/api/v1/members", undefined],
      ["POST", "/api/v1/members", { login: "octocat", role: "viewer" }],
      ["PATCH", "/api/v1/members/583231", { role: "admin" }],
      ["DELETE", "/api/v1/members/583231", undefined],
      ["GET", "/api/v1/w/acme/grants", undefined],
      [
        "PUT",
        "/api/v1/w/acme/grants",
        { subject: "583231", repo: "772154CE", access: "read" },
      ],
      [
        "DELETE",
        "/api/v1/w/acme/grants",
        { subject: "583231", repo: "772154CE" },
      ],
    ],
  );
  assert.equal(notified, 5);
});

test("the CardOut admin's calls go to the server's own routes, whichever workspace is shown", async () => {
  const { fn, calls } = fakeFetch(() => [200, {}]);
  const api = createApi({ fetchFn: fn });
  let notified = 0;
  api.subscribe(() => notified++);
  api.setWorkspace("acme");
  await api.adminOverview();
  await api.adminUsers({
    q: "oct",
    state: "deactivated",
    limit: 50,
    offset: 0,
  });
  await api.adminUsers();
  await api.adminUser(583231);
  await api.deactivateUser(583231);
  await api.reactivateUser(583231);
  await api.signOutUser(583231);
  await api.adminRepos({
    q: "",
    workspace: "acme",
    status: "unreadable",
    limit: 50,
    offset: 50,
  });
  await api.adminRepos({ review: "pending", limit: 1 });
  await api.approveRepo("AB12CD34", "https://github.com/me/app");
  await api.rejectRepo("AB/../34", "https://github.com/me/app");
  await api.adminWorkspaces({ q: "a b", limit: 200, offset: null });
  await api.adminPlans();
  await api.adminAudit();
  await api.adminAudit(41);
  await api.setPlan("team/x", { maxRepos: 10, maxCards: 0 });
  await api.assignPlan("default", "team");
  await api.alertChannels();
  await api.testAlerts();
  assert.deepEqual(
    calls.map((c) => [c.method, c.url, c.body]),
    [
      ["GET", "/api/v1/admin/overview", undefined],
      [
        "GET",
        "/api/v1/admin/users?q=oct&state=deactivated&limit=50&offset=0",
        undefined,
      ],
      ["GET", "/api/v1/admin/users", undefined],
      ["GET", "/api/v1/admin/users/583231", undefined],
      ["POST", "/api/v1/admin/users/583231/deactivate", undefined],
      ["POST", "/api/v1/admin/users/583231/reactivate", undefined],
      ["POST", "/api/v1/admin/users/583231/signout", undefined],
      [
        "GET",
        "/api/v1/admin/repos?workspace=acme&status=unreadable&limit=50&offset=50",
        undefined,
      ],
      ["GET", "/api/v1/admin/repos?review=pending&limit=1", undefined],
      [
        "POST",
        "/api/v1/admin/repos/AB12CD34/approve",
        { url: "https://github.com/me/app" },
      ],
      [
        "POST",
        "/api/v1/admin/repos/AB%2F..%2F34/reject",
        { url: "https://github.com/me/app" },
      ],
      ["GET", "/api/v1/admin/workspaces?q=a+b&limit=200", undefined],
      ["GET", "/api/v1/admin/plans", undefined],
      ["GET", "/api/v1/admin/audit", undefined],
      ["GET", "/api/v1/admin/audit?before=41", undefined],
      ["PUT", "/api/v1/admin/plans/team%2Fx", { maxRepos: 10, maxCards: 0 }],
      ["PUT", "/api/v1/admin/w/default/plan", { plan: "team" }],
      ["GET", "/api/v1/admin/alerts", undefined],
      ["POST", "/api/v1/admin/alerts/test", undefined],
    ],
  );
  assert.equal(notified, 0);
});

test("a 429 carries its Retry-After in seconds; other errors carry none", async () => {
  const reply = (status, headers) => async () => ({
    ok: false,
    status,
    headers: new Headers(headers),
    json: async () => ({ error: { code: "rate_limited", message: "slow" } }),
  });
  const err = (fetchFn) =>
    createApi({ fetchFn })
      .testAlerts()
      .then(
        () => assert.fail("resolved"),
        (e) => e,
      );
  const limited = await err(reply(429, { "Retry-After": "7" }));
  assert.ok(limited instanceof ApiError);
  assert.deepEqual(
    [limited.status, limited.code, limited.retryAfter],
    [429, "rate_limited", 7],
  );
  assert.equal((await err(reply(429, {}))).retryAfter, null);
  assert.equal(
    (await err(reply(409, { "Retry-After": "7" }))).retryAfter,
    null,
  );
  // fakeFetch answers carry no headers at all
  const { fn } = fakeFetch(() => fail(429, "rate_limited", "slow"));
  assert.equal((await err(fn)).retryAfter, null);
});

test("the shared fake answers the admin routes for a CardOut admin only", async () => {
  const fake = (admin) =>
    createFakeApi({
      session: { authEnabled: true, user: { login: "root", admin } },
      repos: [
        {
          hash: "AAAA0001",
          name: "acme/api",
          url: "https://github.com/acme/api",
          workspace: "acme",
        },
        {
          hash: "AAAA0002",
          name: "me/demo",
          readStatus: "unreadable",
          hasToken: true,
        },
      ],
      workspaces: [
        { slug: "default", name: "Default", createdAt: "2026-11-01T00:00:00Z" },
        {
          slug: "acme",
          name: "Acme",
          createdAt: "2026-11-02T00:00:00Z",
          plan: "free",
          owners: ["ann"],
          members: 4,
        },
      ],
      users: [
        {
          userId: 1,
          login: "root",
          name: "Root",
          protected: true,
          sessions: 2,
          agentTokens: 1,
        },
        { userId: 2, login: "bob", name: "Bob", sessions: 3, agentTokens: 0 },
      ],
    });
  await assert.rejects(fake(false).adminOverview(), { code: "forbidden" });
  const api = fake(true);
  assert.deepEqual(await api.adminOverview(), {
    users: { total: 2, deactivated: 0 },
    workspaces: { total: 2, grace: 1, readOnly: 0 },
    repos: { total: 2, unreadable: 1 },
    pendingRepos: 0,
    cards: 0,
    sessions: 5,
    agentTokens: 1,
  });
  const repos = await api.adminRepos({ status: "unreadable" });
  assert.equal(repos.total, 1);
  assert.equal(repos.repos[0].tokenSource, "repo");
  assert.equal(
    (await api.adminRepos({ workspace: "acme", q: "API" })).total,
    1,
  );
  assert.equal(
    (await api.adminRepos({ limit: 1, offset: 1 })).repos[0].hash,
    "AAAA0002",
  );
  await assert.rejects(api.adminRepos({ limit: 0 }), { code: "invalid" });
  const acme = (await api.adminWorkspaces({ q: "acme" })).workspaces[0];
  assert.equal(acme.state, "grace");
  assert.deepEqual(acme.owners, ["ann"]);
  assert.equal((await api.assignPlan("acme", "unlimited")).state, "ok");
  await assert.rejects(api.assignPlan("acme", "gold"), { code: "not_found" });
  await assert.rejects(api.assignPlan("nope", "free"), { code: "not_found" });
  await assert.rejects(api.setPlan("free", {}), { code: "conflict" });
  assert.deepEqual(await api.setPlan("team", { maxRepos: 5 }), {
    name: "team",
    maxRepos: 5,
    maxMembers: null,
    maxCards: null,
  });
  await api.setPlan("team", { maxCards: 9 });
  const plans = (await api.adminPlans()).plans;
  assert.deepEqual(
    plans.map((p) => [p.name, p.builtin, p.workspaces, p.maxRepos, p.maxCards]),
    [
      ["free", true, 0, 3, 500],
      ["unlimited", true, 2, null, null],
      ["team", false, 0, null, 9],
    ],
  );
  assert.equal((await api.adminUsers({ state: "active", q: "BO" })).total, 1);
  await assert.rejects(api.deactivateUser(1), { code: "conflict" });
  assert.ok((await api.deactivateUser(2)).deactivatedAt);
  assert.equal((await api.adminUsers({ state: "deactivated" })).total, 1);
  assert.equal((await api.adminUser(2)).login, "bob");
  await assert.rejects(api.adminUser(9), { code: "not_found" });
  assert.equal((await api.reactivateUser(2)).deactivatedAt, null);
  assert.deepEqual(await api.signOutUser(1), { ended: 2 });
  const log = await api.adminAudit();
  assert.deepEqual(
    log.entries.map((e) => e.action),
    ["user.signout", "user.reactivate"],
  );
  const older = await api.adminAudit(log.next);
  assert.equal(older.entries[0].action, "user.deactivate");
});

test("fileTrees posts the roots and queue, and fires the subscribers", async () => {
  const K = "CO-AB12CD34-2";
  const out = {
    roots: [
      {
        card: { key: "CO-AB12CD34-5" },
        children: [{ card: { key: "CO-AB12CD34-6" }, children: [] }],
      },
    ],
  };
  const { fn, calls } = fakeFetch(() => [201, out]);
  const api = createApi({ fetchFn: fn });
  let fired = 0;
  api.subscribe(() => fired++);
  const roots = [{ type: "task", subject: "Do it" }];
  assert.deepEqual(await api.fileTrees(K, { roots }), out);
  await api.fileTrees(K, { roots, queue: true });
  assert.equal(fired, 2);
  assert.deepEqual(
    calls.map((c) => [c.method, c.url, c.body]),
    [
      ["POST", `/api/v1/cards/${K}/tree`, { roots, queue: false }],
      ["POST", `/api/v1/cards/${K}/tree`, { roots, queue: true }],
    ],
  );
});

test("convertCard posts the conversion; only a real one fires the subscribers", async () => {
  const K = "CO-AB12CD34-2";
  const out = { key: K, changes: [{ key: K }, { key: "CO-AB12CD34-3" }] };
  const { fn, calls } = fakeFetch(() => [200, out]);
  const api = createApi({ fetchFn: fn });
  let fired = 0;
  api.subscribe(() => fired++);
  assert.deepEqual(
    await api.convertCard(K, { type: "story", mode: "detach", dryRun: true }),
    out,
  );
  assert.equal(fired, 0);
  await api.convertCard(K, { type: "bug" });
  assert.equal(fired, 1);
  assert.deepEqual(
    calls.map((c) => [c.method, c.url, c.body]),
    [
      [
        "POST",
        `/api/v1/cards/${K}/convert`,
        { type: "story", mode: "detach", dryRun: true },
      ],
      ["POST", `/api/v1/cards/${K}/convert`, { type: "bug", dryRun: false }],
    ],
  );
});

// A fetch for the export: answers a file with headers, or an error body.
function exportFetch(reply) {
  const calls = [];
  const fn = async (url, init) => {
    calls.push({ url, method: init.method });
    const { status = 200, body = "", headers = {}, throws } = reply(url);
    if (throws) throw new TypeError("failed to fetch");
    return {
      ok: status >= 200 && status < 300,
      status,
      headers: { get: (k) => headers[k] ?? null },
      json: async () => JSON.parse(body),
      blob: async () => new Blob([body], { type: "application/json" }),
    };
  };
  return { fn, calls };
}

test("exportWorkspace downloads the shown workspace's file under the server's name", async () => {
  const { fn, calls } = exportFetch((url) => ({
    body: '{"format":"cardout-board"}',
    headers: url.includes("/w/acme/")
      ? {
          "Content-Disposition":
            'attachment; filename="cardout-acme-2026-12-09.json"',
        }
      : {},
  }));
  const api = createApi({ fetchFn: fn });
  const plain = await api.exportWorkspace();
  assert.match(plain.filename, /^cardout-default-\d{4}-\d{2}-\d{2}\.json$/);
  api.setWorkspace("acme");
  const out = await api.exportWorkspace();
  assert.equal(out.filename, "cardout-acme-2026-12-09.json");
  assert.equal(await out.blob.text(), '{"format":"cardout-board"}');
  assert.deepEqual(
    calls.map((c) => `${c.method} ${c.url}`),
    ["GET /api/v1/export", "GET /api/v1/w/acme/export"],
  );
});

test("exportWorkspace rejects with the server's error, and a 401 signs out", async () => {
  let unauthorized = 0;
  let reply = {
    status: 409,
    body: JSON.stringify({
      error: { code: "forbidden", message: "only an owner or admin" },
    }),
  };
  const { fn } = exportFetch(() => reply);
  const api = createApi({ fetchFn: fn, onUnauthorized: () => unauthorized++ });
  await assert.rejects(api.exportWorkspace(), {
    name: "ApiError",
    code: "forbidden",
    message: "only an owner or admin",
    status: 409,
  });
  reply = { status: 401, body: "not json" };
  await assert.rejects(api.exportWorkspace(), { code: "http", status: 401 });
  assert.equal(unauthorized, 1);
  reply = { throws: true };
  await assert.rejects(api.exportWorkspace(), { code: "network", status: 0 });
});

test("importWorkspace sends the file as it is, a dry run or a confirmed replace", async () => {
  const calls = [];
  const preview = {
    dryRun: true,
    added: [],
    replaced: [],
    refused: [],
    repos: 1,
    cards: 2,
  };
  const fn = async (url, init) => {
    calls.push({ url, method: init.method, body: init.body });
    return { ok: true, status: 200, json: async () => preview };
  };
  const api = createApi({ fetchFn: fn });
  let fired = 0;
  api.subscribe(() => fired++);
  const file = new Blob(['{"format":"cardout-board"}']);
  assert.deepEqual(await api.importWorkspace(file, { dryRun: true }), preview);
  assert.equal(fired, 0);
  api.setWorkspace("acme");
  await api.importWorkspace(file, { replace: true, confirm: "acme" });
  assert.equal(fired, 1);
  await api.importWorkspace(file);
  assert.deepEqual(
    calls.map((c) => `${c.method} ${c.url}`),
    [
      "POST /api/v1/import?dry_run=true",
      "POST /api/v1/w/acme/import?on_conflict=replace&confirm=acme",
      "POST /api/v1/w/acme/import",
    ],
  );
  assert.ok(calls.every((c) => c.body === file));
});

test("importWorkspace rejects with the server's error, as too_large", async () => {
  const fn = async () => ({
    ok: false,
    status: 413,
    json: async () => ({
      error: { code: "too_large", message: "the import file is over 50 MiB" },
    }),
  });
  const api = createApi({ fetchFn: fn });
  await assert.rejects(api.importWorkspace(new Blob(["x"]), { dryRun: true }), {
    code: "too_large",
    status: 413,
    message: "the import file is over 50 MiB",
  });
});
