import { beforeEach, test } from "node:test";
import assert from "node:assert/strict";

import {
  MOCK_USERS,
  authorize,
  beginSignIn,
  completeSignIn,
  safeNext,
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
