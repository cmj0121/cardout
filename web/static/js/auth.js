// GitHub sign-in (PLAN D2, D3): the server owns the session cookie; the board
// only asks who is signed in, links the browser to GitHub and signs out.

const DEFAULT_NEXT = "#/board";

export function safeNext(next) {
  if (typeof next !== "string" || !next.startsWith("#/")) return DEFAULT_NEXT;
  if (/^#\/signin(\?|$)/.test(next)) return DEFAULT_NEXT;
  return next;
}

// The sign-in route for a page the user could not see; never next=#/signin.
export function signinHash(current) {
  const next = safeNext(current);
  return next === current
    ? `#/signin?next=${encodeURIComponent(next)}`
    : "#/signin";
}

export const signInURL = (next) =>
  `/auth/github/login?next=${encodeURIComponent(safeNext(next))}`;

const isText = (v) => typeof v === "string" && v !== "";

// → { authEnabled, user: { login, name, avatarUrl } | null }
export async function fetchSession(api) {
  const s = await api.session();
  const u = s?.user;
  const user = isText(u?.login)
    ? {
        login: u.login,
        name: isText(u.name) ? u.name : u.login,
        avatarUrl: isText(u.avatarUrl) ? u.avatarUrl : "",
      }
    : null;
  return { authEnabled: s?.authEnabled === true, user };
}

// A 401 ends the session; it also locks a board whose server said sign-in is
// off, because only service mode (bearer token, no GitHub) answers that way.
export const lockOut = (session) => ({ ...session, user: null, locked: true });

// True when the board must show only the sign-in screen.
export const needsSignIn = (session) =>
  !session.user && (session.authEnabled || session.locked === true);

export function signOut(api, { forgetToken = false } = {}) {
  return api.logout({ forgetToken });
}

// The signed-in user's stand-in for views when sign-in is off (D5's actor).
export const LOCAL_USER = { login: "local", name: "local", avatarUrl: "" };

export const SIGNIN_ERRORS = {
  denied:
    "GitHub sign-in was cancelled. Sign in again and choose Authorize to use the board.",
  state:
    "That sign-in link expired or was already used. Start the sign-in again.",
  exchange:
    "GitHub did not accept the sign-in. Try again; if it keeps failing, check the server's GitHub OAuth app settings.",
  profile:
    "Signed in, but GitHub did not return your profile. Try again in a moment.",
};

// → the message for a callback error code, or null when there is none.
export function signInError(code) {
  if (!code) return null;
  return SIGNIN_ERRORS[code] ?? "GitHub sign-in failed. Try again.";
}

// Initials on a hue fixed by the login, shown until (or instead of) the photo.
export function avatarFace(login) {
  let hue = 0;
  for (const ch of login) hue = (hue * 31 + ch.codePointAt(0)) % 360;
  return { initials: login.slice(0, 2).toUpperCase(), hue };
}
