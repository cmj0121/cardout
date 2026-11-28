// Mock GitHub OAuth (PLAN D4): a throwaway stub for the service-mode preview.
// The pending state lives in module memory only, so a reload mid-flow fails the state check.
import { go } from "./router.js";

export const MOCK_USERS = [
  { login: "cmj", name: "C. M. J.", initials: "CM", hue: 222 },
  { login: "octo-ana", name: "Ana Rivera", initials: "AR", hue: 160 },
  { login: "devon-k", name: "Devon Kim", initials: "DK", hue: 20 },
];

const DEFAULT_NEXT = "#/board";
let pending = null;

export function safeNext(next) {
  if (typeof next !== "string" || !next.startsWith("#/")) return DEFAULT_NEXT;
  if (/^#\/(signin|oauth\/)/.test(next)) return DEFAULT_NEXT;
  return next;
}

function randomState() {
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

export function beginSignIn(next) {
  pending = { state: randomState(), next: safeNext(next) };
  go(`#/oauth/github/authorize?state=${pending.state}`);
}

export function authorize(login, state) {
  const query = new URLSearchParams({
    code: `mock-${login}`,
    state: state ?? "",
  });
  go(`#/oauth/github/callback?${query}`);
}

// → Session; throws when the state does not match the one beginSignIn remembered.
export function completeSignIn(query, now = () => new Date().toISOString()) {
  const expected = pending?.state;
  pending = expected ? { ...pending, state: null } : null;
  if (!expected || query.get("state") !== expected)
    throw new Error("Sign-in failed: state mismatch");
  const login = (query.get("code") ?? "").replace(/^mock-/, "");
  const user = MOCK_USERS.find((u) => u.login === login);
  if (!user) throw new Error("Sign-in failed: unknown account");
  return { provider: "github", user: { ...user }, signedInAt: now() };
}

// Where to go after completeSignIn; consumes the remembered next.
export function takeNext() {
  const next = pending?.next ?? DEFAULT_NEXT;
  pending = null;
  return next;
}

export function signOut() {
  pending = null;
}

const SESSION_KEY = "cardout.mock.session";

const isText = (v) => typeof v === "string";
const isObject = (v) => typeof v === "object" && v !== null;

const validSession = (s) =>
  isObject(s) &&
  isObject(s.user) &&
  isText(s.user.login) &&
  s.user.login !== "" &&
  isText(s.user.name) &&
  isText(s.user.initials) &&
  Number.isFinite(s.user.hue);

// → the stored Session, or null; a malformed one is removed (signed out).
export function loadSession(storage) {
  const raw = storage.getItem(SESSION_KEY);
  if (raw === null) return null;
  try {
    const session = JSON.parse(raw);
    if (validSession(session)) return session;
  } catch {
    // unparsable session falls through to sign-out
  }
  storage.removeItem(SESSION_KEY);
  return null;
}

export function saveSession(storage, session) {
  if (session == null) storage.removeItem(SESSION_KEY);
  else storage.setItem(SESSION_KEY, JSON.stringify(session));
}
