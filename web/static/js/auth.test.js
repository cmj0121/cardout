import { beforeEach, test } from "node:test";
import assert from "node:assert/strict";

import {
  MOCK_USERS,
  authorize,
  beginSignIn,
  completeSignIn,
  loadSession,
  safeNext,
  saveSession,
  signOut,
  takeNext,
} from "./auth.js";
import { parse } from "./router.js";

beforeEach(() => {
  globalThis.location = { hash: "" };
  signOut();
});

const now = () => "2026-12-01T00:00:00Z";

function signInAs(login, next) {
  beginSignIn(next);
  const state = parse(location.hash).query.get("state");
  authorize(login, state);
  return parse(location.hash);
}

test("beginSignIn goes to the authorize screen with a random state", () => {
  beginSignIn("#/board");
  const first = parse(location.hash);
  assert.equal(first.name, "authorize");
  assert.match(first.query.get("state"), /^[0-9a-f]{32}$/);
  beginSignIn("#/board");
  assert.notEqual(
    parse(location.hash).query.get("state"),
    first.query.get("state"),
  );
});

test("authorize and callback complete a session for the chosen mock user", () => {
  const callback = signInAs(MOCK_USERS[1].login, "#/card/CO-3F9A1B2C-42");
  assert.equal(callback.name, "callback");
  assert.equal(callback.query.get("code"), `mock-${MOCK_USERS[1].login}`);
  const session = completeSignIn(callback.query, now);
  assert.deepEqual(session, {
    provider: "github",
    user: MOCK_USERS[1],
    signedInAt: "2026-12-01T00:00:00Z",
  });
  assert.equal(takeNext(), "#/card/CO-3F9A1B2C-42");
  assert.equal(takeNext(), "#/board");
});

test("completeSignIn rejects a wrong, missing or reused state", () => {
  const callback = signInAs("cmj", "#/board");
  const forged = new URLSearchParams({
    code: "mock-cmj",
    state: "0".repeat(32),
  });
  assert.throws(() => completeSignIn(forged, now), /state mismatch/);
  assert.throws(
    () => completeSignIn(callback.query, now),
    /state mismatch/,
    "state is single-use",
  );

  signOut();
  assert.throws(
    () =>
      completeSignIn(
        new URLSearchParams({ code: "mock-cmj", state: "x" }),
        now,
      ),
    /state mismatch/,
  );
});

test("completeSignIn rejects an unknown account", () => {
  const callback = signInAs("nobody", "#/board");
  assert.throws(() => completeSignIn(callback.query, now), /unknown account/);
});

test("safeNext accepts only in-app hashes outside the sign-in flow", () => {
  assert.equal(safeNext("#/card/CO-3F9A1B2C-42"), "#/card/CO-3F9A1B2C-42");
  for (const bad of [
    null,
    "",
    "https://evil.example",
    "//evil.example",
    "javascript:alert(1)",
    "#board",
    "#/signin",
    "#/oauth/github/callback?code=x",
  ]) {
    assert.equal(safeNext(bad), "#/board", String(bad));
  }
});

function memoryStorage(init = {}) {
  const map = new Map(Object.entries(init));
  return {
    getItem: (k) => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => map.set(k, String(v)),
    removeItem: (k) => map.delete(k),
    keys: () => [...map.keys()],
  };
}

const good = {
  provider: "github",
  user: { login: "octo", name: "Octo", initials: "OC", hue: 200 },
  signedInAt: "2026-12-01T00:00:00Z",
};

test("saveSession round-trips through loadSession and clears on null", () => {
  const storage = memoryStorage();
  assert.equal(loadSession(storage), null);
  saveSession(storage, good);
  assert.deepEqual(storage.keys(), ["cardout.mock.session"]);
  assert.deepEqual(loadSession(storage), good);
  saveSession(storage, null);
  assert.equal(loadSession(storage), null);
  saveSession(storage, good);
  saveSession(storage, undefined);
  assert.equal(storage.getItem("cardout.mock.session"), null);
});

test("loadSession signs out on a malformed session", () => {
  const bad = [
    "{}",
    "null",
    "42",
    '"x"',
    "{not json",
    JSON.stringify({ ...good, user: null }),
    JSON.stringify({ ...good, user: { ...good.user, login: 7 } }),
    JSON.stringify({ ...good, user: { ...good.user, login: "" } }),
    JSON.stringify({ ...good, user: { ...good.user, initials: undefined } }),
    JSON.stringify({ ...good, user: { ...good.user, hue: "200" } }),
  ];
  for (const raw of bad) {
    const storage = memoryStorage({ "cardout.mock.session": raw });
    assert.equal(loadSession(storage), null, raw);
    assert.equal(storage.getItem("cardout.mock.session"), null, raw);
  }
});
