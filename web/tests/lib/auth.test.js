// Tests for auth.js: the session read, the sign-in and sign-out requests, safe
// return hashes and the callback error messages.
import { test } from "node:test";
import assert from "node:assert/strict";

import {
  avatarFace,
  fetchSession,
  lockOut,
  needsSignIn,
  safeNext,
  signInError,
  signInURL,
  signOut,
  signinHash,
} from "../../static/js/lib/auth.js";

const apiWith = (session) => {
  const calls = [];
  return {
    calls,
    session: async () => session,
    logout: async (body) => {
      calls.push(body);
    },
  };
};

test("fetchSession reports auth off, signed out and signed in", async () => {
  assert.deepEqual(
    await fetchSession(apiWith({ authEnabled: false, user: null })),
    { authEnabled: false, user: null },
  );
  assert.deepEqual(
    await fetchSession(apiWith({ authEnabled: true, user: null })),
    { authEnabled: true, user: null },
  );
  const user = {
    login: "octo",
    name: "Octo Cat",
    avatarUrl: "https://avatars.githubusercontent.com/u/1",
  };
  assert.deepEqual(await fetchSession(apiWith({ authEnabled: true, user })), {
    authEnabled: true,
    user: { ...user, admin: false },
  });
});

test("fetchSession passes on whether the user is a CardOut admin, and only a true one", async () => {
  const read = async (admin) =>
    (
      await fetchSession(
        apiWith({ authEnabled: true, user: { login: "o", admin } }),
      )
    ).user.admin;
  assert.equal(await read(true), true);
  assert.equal(await read(false), false);
  assert.equal(await read("true"), false);
  assert.equal(await read(undefined), false);
});

test("fetchSession passes on repoReview only when the server says true", async () => {
  const user = { login: "o" };
  const read = (repoReview) =>
    fetchSession(apiWith({ authEnabled: true, user, repoReview }));
  assert.equal((await read(true)).repoReview, true);
  for (const other of [undefined, false, "true", 1])
    assert.equal("repoReview" in (await read(other)), false, String(other));
});

test("fetchSession treats a malformed answer as signed out with auth off", async () => {
  for (const bad of [null, {}, { authEnabled: "yes" }]) {
    assert.deepEqual(await fetchSession(apiWith(bad)), {
      authEnabled: false,
      user: null,
    });
  }
  assert.deepEqual(
    await fetchSession(apiWith({ authEnabled: true, user: { login: "" } })),
    { authEnabled: true, user: null },
  );
  assert.deepEqual(
    (await fetchSession(apiWith({ authEnabled: true, user: { login: "o" } })))
      .user,
    { login: "o", name: "o", avatarUrl: "", admin: false },
  );
});

test("signInURL points at the server's login with a safe next", () => {
  assert.deepEqual(
    ["#/card/CO-3F9A1B2C-42", "#/signin?next=%23%2Fboard", null].map(signInURL),
    [
      "/auth/github/login?next=%23%2Fcard%2FCO-3F9A1B2C-42",
      "/auth/github/login?next=%23%2F",
      "/auth/github/login?next=%23%2F",
    ],
  );
});

test("needsSignIn: signed out with GitHub on, or locked out by a 401", () => {
  const off = { authEnabled: false, user: null };
  const on = { authEnabled: true, user: null };
  const me = { login: "o", name: "o", avatarUrl: "" };
  assert.equal(needsSignIn(off), false);
  assert.equal(needsSignIn(on), true);
  assert.equal(needsSignIn({ ...on, user: me }), false);
  // A 401 locks the board whether or not the server offers GitHub sign-in.
  assert.equal(needsSignIn(lockOut(off)), true);
  assert.equal(needsSignIn(lockOut({ ...on, user: me })), true);
  assert.deepEqual(lockOut({ ...on, user: me }), { ...on, locked: true });
});

test("signOut posts forgetToken, false unless asked", async () => {
  const api = apiWith(null);
  await signOut(api);
  await signOut(api, { forgetToken: true });
  assert.deepEqual(api.calls, [{ forgetToken: false }, { forgetToken: true }]);
});

test("signinHash keeps the page to return to, never the sign-in page", () => {
  assert.equal(
    signinHash("#/board?repo=AB"),
    "#/signin?next=%23%2Fboard%3Frepo%3DAB",
  );
  for (const hash of ["", "#", "#/signin", "#/signin?next=%23%2Fboard", "x"])
    assert.equal(signinHash(hash), "#/signin", hash);
});

test("safeNext accepts only in-app hashes outside sign-in", () => {
  assert.equal(safeNext("#/card/CO-3F9A1B2C-42"), "#/card/CO-3F9A1B2C-42");
  assert.equal(safeNext("#/signing-off"), "#/signing-off");
  for (const bad of [
    null,
    "",
    "https://evil.example",
    "//evil.example",
    "javascript:alert(1)",
    "#board",
    "#/signin",
    "#/signin?error=state",
  ]) {
    assert.equal(safeNext(bad), "#/", String(bad));
  }
});

test("sign-in with no page to return to lands on the landing route", () => {
  assert.equal(signInURL(null), "/auth/github/login?next=%23%2F");
  assert.equal(signinHash("#/"), "#/signin?next=%23%2F");
});

test("signInError has a message for each callback code", () => {
  assert.equal(signInError(null), null);
  assert.equal(signInError(""), null);
  const seen = new Set();
  for (const code of [
    "denied",
    "state",
    "exchange",
    "profile",
    "deactivated",
  ]) {
    const text = signInError(code);
    assert.match(text, /\.$/, code);
    seen.add(text);
  }
  assert.equal(seen.size, 5);
  assert.match(signInError("other"), /sign-in failed/i);
  assert.match(signInError("denied"), /cancelled/);
  assert.match(signInError("state"), /expired/);
  assert.match(signInError("deactivated"), /deactivated on this server/);
});

test("avatarFace gives two initials on a hue fixed by the login", () => {
  const a = avatarFace("octo-ana");
  assert.equal(a.initials, "OC");
  assert.ok(a.hue >= 0 && a.hue < 360);
  assert.deepEqual(avatarFace("octo-ana"), a);
  assert.notEqual(avatarFace("devon-k").hue, a.hue);
});
