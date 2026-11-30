import { signInURL } from "../auth.js";
import { h, iconAction, setBusy } from "../dom.js";
import { parseRepoURL } from "../repourl.js";
import { sentence, trackDirty } from "./create.js";

const invalid = (message, field) =>
  Object.assign(new Error(message), { field });

// Form values → createRepo/updateRepo input; throws only for an empty URL, the
// server validates the rest. A token goes only with a github.com URL, the one host that takes one.
export function repoInput({ url, name = "", token = "" }) {
  const raw = String(url ?? "").trim();
  if (raw === "") throw invalid("repository URL is required", "url");
  const n = String(name).trim();
  const t = String(token).trim();
  return {
    url: raw,
    ...(n ? { name: n } : {}),
    ...(t && parseRepoURL(raw)?.github ? { token: t } : {}),
  };
}

// How the server last read the repo, for its badge.
export function readState(repo) {
  switch (repo.readStatus) {
    case "ok":
      return { tone: "ok", label: "Read" };
    case "unreadable":
      return { tone: "alarm", label: "Unreadable", detail: repo.lastReadError };
    case "no_url":
      return { tone: "warn", label: "No URL" };
    default:
      return { tone: "pending", label: "Not read yet" };
  }
}

// With href the badge links to where the problem is fixed (the board's use).
export function readBadge(repo, href) {
  const s = readState(repo);
  return h(
    href ? "a" : "span",
    { class: `read-badge read-${s.tone}`, href, title: s.detail },
    s.label,
  );
}

// The board flags a repo whose rules and merge checks are stuck.
export const needsAttention = (repo) =>
  repo?.readStatus === "unreadable" || repo?.readStatus === "no_url";

// What fixes a repo GitHub refused for its token: "relogin" when it borrows a
// sign-in's token (and sign-in is on), "token" when it has its own. A GitHub
// repo read with no token that GitHub does not show (a private one, say one
// imported from an export): "link" to borrow the sign-in's token when sign-in
// is on, else "addtoken". Anything else: null.
export function authFix(repo, { signIn = true } = {}) {
  if (repo?.readStatus !== "unreadable") return null;
  const error = repo.lastReadError ?? "";
  if (
    /unreadable: not_found$/.test(error) &&
    repo.tokenSource === "none" &&
    parseRepoURL(repo.url ?? "")?.github
  )
    return signIn ? "link" : "addtoken";
  if (!/unreadable: auth$/.test(error)) return null;
  if (repo.tokenSource === "login" && signIn) return "relogin";
  if (repo.tokenSource === "repo") return "token";
  return null;
}

// Links repo to the signed-in GitHub account's token; the server checks the
// token reads it first and reads it again right after.
export async function linkSignIn({ api, toast, repo }) {
  try {
    await api.linkLogin(repo.hash);
    toast(`${repo.name} now reads with your GitHub sign-in`);
  } catch (err) {
    toast(sentence(err.message), "error");
  }
}

const NOT_SHOWN =
  "GitHub does not show this repository to the server without a token, so its rules and merge checks wait. A private repository needs one";

// The plain explanation of an authFix, with the action that fixes it: sign in
// again (back to next), use the sign-in's token (onLink), or Repo setup
// (setupHref; none when already there).
export function authNotice(
  repo,
  { next, setupHref = null, signIn = true, onLink = null },
) {
  const fix = authFix(repo, { signIn });
  const setupLink = () =>
    setupHref &&
    iconAction("a", {
      name: "gear",
      label: "Open Repo setup",
      href: setupHref,
    });
  if (fix === "link") {
    const use = iconAction("button", {
      name: "signin",
      label: "Use my GitHub sign-in",
      className: "icon-button-primary icon-button-labelled",
      onClick: async () => {
        setBusy(use, true);
        try {
          await onLink?.();
        } finally {
          setBusy(use, false);
        }
      },
    });
    return h(
      "div",
      { class: "auth-notice", role: "status" },
      h(
        "p",
        {},
        `${NOT_SHOWN}: read it with your GitHub sign-in, or give it a token of its own ${setupHref ? "in Repo setup" : "below"}.`,
      ),
      use,
      setupLink(),
    );
  }
  if (fix === "addtoken")
    return h(
      "div",
      { class: "auth-notice", role: "status" },
      h(
        "p",
        {},
        `${NOT_SHOWN}: give it an access token ${setupHref ? "in Repo setup" : "below"}.`,
      ),
      setupLink(),
    );
  if (fix === "relogin")
    return h(
      "div",
      { class: "auth-notice", role: "status" },
      h(
        "p",
        {},
        "GitHub no longer accepts the sign-in token this repository reads with, so its rules and merge checks wait. Sign in to GitHub again to renew it; the server reads the repository again right after. A token of its own in Repo setup keeps it from depending on your sign-in.",
      ),
      iconAction("a", {
        name: "signin",
        label: "Sign in to GitHub again",
        className: "icon-button-primary icon-button-labelled",
        href: signInURL(next),
      }),
    );
  if (fix === "token")
    return h(
      "div",
      { class: "auth-notice", role: "status" },
      h(
        "p",
        {},
        setupHref
          ? "GitHub no longer accepts this repository's access token, so its rules and merge checks wait. Replace the token in Repo setup."
          : "GitHub no longer accepts this repository's access token, so its rules and merge checks wait. Replace the token below.",
      ),
      setupLink(),
    );
  return null;
}

const TOKEN_HINT =
  "Optional, for a private GitHub repository. Stored encrypted; the board only shows whether one is set.";

// The token is typed once and never shown again.
const tokenInput = () =>
  h("input", {
    name: "token",
    type: "password",
    autocomplete: "off",
    spellcheck: "false",
    "aria-describedby": "repo-token-hint",
  });

const urlInput = () =>
  h("input", {
    name: "url",
    type: "url",
    required: true,
    autocomplete: "off",
    spellcheck: "false",
    placeholder: "https://github.com/owner/repo",
  });

const tokenLabel = (text, token) =>
  label(text, token, TOKEN_HINT, "repo-token-hint");

function label(text, control, hint, hintId) {
  return h(
    "label",
    { class: "field" },
    h("span", { class: "field-label" }, text),
    hint && h("span", { class: "field-hint", id: hintId }, hint),
    control,
  );
}

const errorLine = () => h("p", { class: "form-error", role: "alert" });

const primary = (name, label) =>
  iconAction("button", {
    type: "submit",
    name,
    label,
    className: "icon-button-primary",
  });

// The token field shows only while the URL points at github.com;
// then(parsed) also runs on each URL edit.
function watchURL(url, tokenField, then) {
  const sync = () => {
    const u = parseRepoURL(url.value);
    if (u?.github) tokenField.removeAttribute("hidden");
    else tokenField.setAttribute("hidden", "");
    then?.(u);
  };
  url.addEventListener("input", sync);
  sync();
}

// A repo form's submit: check, call, toast. The token input is emptied after
// every request so the secret never stays in the page.
// inputs: { url?, name?, token? } elements; values() → repoInput's argument.
function onSubmit(form, { inputs, values, check, error, button, toast, run }) {
  const dirty = trackDirty(form);
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    error.textContent = "";
    let input;
    try {
      input = repoInput(values());
      check?.(input);
    } catch (err) {
      error.textContent = sentence(err.message);
      inputs[err.field]?.focus();
      return;
    }
    setBusy(button, true);
    dirty.clear();
    try {
      await run(input);
      inputs.token.value = "";
    } catch (err) {
      inputs.token.value = "";
      dirty.check();
      error.textContent = sentence(err.message);
      toast(sentence(err.message), "error");
      const onToken = /token/i.test(err.message) || !inputs.url;
      (onToken ? inputs.token : inputs.url).focus();
    } finally {
      setBusy(button, false);
    }
  });
}

// Register-repo form; onCreated(repo) runs after the toast. onCancel adds a
// Cancel button (the add-repo dialog's Manual tab).
export function repoForm({ api, toast, onCreated, onCancel }) {
  const error = errorLine();
  const url = urlInput();
  const name = h("input", {
    name: "name",
    type: "text",
    autocomplete: "off",
    placeholder: "owner/repo",
    "aria-describedby": "repo-name-hint",
  });
  const token = tokenInput();
  const tokenField = tokenLabel("Access token", token);
  const submit = primary("add", "Register repository");
  watchURL(url, tokenField, (u) =>
    name.setAttribute("placeholder", u?.displayName ?? "owner/repo"),
  );
  const form = h(
    "form",
    { class: "repo-form", novalidate: true },
    label("Repository URL", url),
    label(
      "Name",
      name,
      "Optional. Defaults to owner/repo from the URL.",
      "repo-name-hint",
    ),
    tokenField,
    error,
    h(
      "div",
      { class: "dialog-actions" },
      onCancel &&
        iconAction("button", {
          name: "close",
          label: "Cancel",
          onClick: onCancel,
        }),
      submit,
    ),
  );
  onSubmit(form, {
    inputs: { url, name, token },
    values: () => ({ url: url.value, name: name.value, token: token.value }),
    error,
    button: submit,
    toast,
    async run(input) {
      const repo = await api.createRepo(input);
      toast(`Registered ${repo.name}`);
      onCreated?.(repo);
    },
  });
  return form;
}

// A repo registered before URLs: add its git URL, and a token for a private GitHub repo.
export function sourceForm({ api, toast, repo }) {
  const error = errorLine();
  const url = urlInput();
  const token = tokenInput();
  const tokenField = tokenLabel("Access token", token);
  const submit = primary("check", "Add URL");
  watchURL(url, tokenField);
  const form = h(
    "form",
    { class: "repo-form source-form", novalidate: true },
    label("Repository URL", url),
    tokenField,
    error,
    h("div", { class: "dialog-actions" }, submit),
  );
  onSubmit(form, {
    inputs: { url, token },
    values: () => ({ url: url.value, token: token.value }),
    error,
    button: submit,
    toast,
    async run(patch) {
      await api.updateRepo(repo.hash, patch);
      toast(`Added the URL to ${repo.name}`);
    },
  });
  return form;
}

// Set or replace a GitHub repo's token; hidden until its button opens it.
export function tokenForm({ api, toast, repo }) {
  const error = errorLine();
  const token = tokenInput();
  const submit = primary("lock", "Save token");
  const form = h(
    "form",
    { class: "token-form", novalidate: true, hidden: true },
    tokenLabel(repo.hasToken ? "New access token" : "Access token", token),
    error,
    h("div", { class: "dialog-actions" }, submit),
  );
  onSubmit(form, {
    inputs: { token },
    values: () => ({ url: repo.url, token: token.value }),
    check: (input) => {
      if (!input.token) throw invalid("enter the token to save", "token");
    },
    error,
    button: submit,
    toast,
    async run({ token: t }) {
      await api.updateRepo(repo.hash, { token: t });
      toast("Saved the access token");
      form.setAttribute("hidden", "");
    },
  });
  return form;
}
