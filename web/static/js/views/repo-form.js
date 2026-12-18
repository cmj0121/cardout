// A repo's source: the register, source and token forms, how the server's last
// read went, and the notice that asks for a sign-in or a new token.
import { signInURL } from "../lib/auth.js";
import { errorLine, h, iconAction, setBusy, withTip } from "../lib/dom.js";
import { parseRepoURL } from "../lib/repourl.js";
import { isClosed } from "../lib/review.js";
import { sentence, trackDirty } from "./create.js";
import { t } from "../lib/i18n.js";

const invalid = (message, field) =>
  Object.assign(new Error(message), { field });

// Form values → createRepo/updateRepo input; throws only for an empty URL, the
// server validates the rest. A token goes only with a github.com URL, the one host that takes one.
export function repoInput({ url, name = "", token = "" }) {
  const raw = String(url ?? "").trim();
  if (raw === "") throw invalid(t("repo.urlRequired"), "url");
  const n = String(name).trim();
  const secret = String(token).trim();
  return {
    url: raw,
    ...(n ? { name: n } : {}),
    ...(secret && parseRepoURL(raw)?.github ? { token: secret } : {}),
  };
}

// How the server last read the repo, for its badge; one it may not read yet says so.
export function readState(repo) {
  if (isClosed(repo))
    return {
      tone: repo.review === "rejected" ? "alarm" : "warn",
      label: t(`review.${repo.review}`),
    };
  switch (repo.readStatus) {
    case "ok":
      return { tone: "ok", label: t("repo.read.ok") };
    case "unreadable":
      return {
        tone: "alarm",
        label: t("repo.read.unreadable"),
        detail: repo.lastReadError,
      };
    case "no_url":
      return { tone: "warn", label: t("repo.read.noUrl") };
    default:
      return { tone: "pending", label: t("repo.read.pending") };
  }
}

// With href the badge links to where the problem is fixed (the board's use).
export function readBadge(repo, href) {
  const s = readState(repo);
  return withTip(
    h(
      href ? "a" : "span",
      { class: `read-badge read-${s.tone}`, href },
      s.label,
    ),
    s.detail,
  );
}

// What a closed repository still allows and what it does not, until a CardOut admin approves it;
// null for any other.
export function reviewNotice(repo) {
  if (!isClosed(repo)) return null;
  return h(
    "div",
    {
      class: `auth-notice review-notice review-notice-${repo.review}`,
      role: "status",
    },
    h(
      "p",
      {},
      h("strong", {}, t(`review.notice.${repo.review}`)),
      " ",
      t("review.notice.text"),
      !repo.url
        ? [" ", t("review.notice.noUrl")]
        : repo.review === "rejected"
          ? [" ", t("review.notice.later")]
          : null,
    ),
  );
}

// Said before a repository is added, or gets its first URL, while it will wait for approval.
export const reviewWarning = (id) =>
  h("p", { class: "field-hint review-warning", id }, t("review.before"));

// The board flags a repo that is not approved, one whose rules and merge checks are stuck, or one a
// workspace import brought in with no token and no GitHub App installation.
// A sample repo (`cardout serve --demo`) points at the reserved .invalid
// domain (RFC 2606), which never resolves: its failed reads are expected, so
// they raise no alarm.
export function isSample(repo) {
  try {
    return new URL(repo?.url ?? "").hostname.endsWith(".invalid");
  } catch {
    return false;
  }
}

export const needsAttention = (repo) =>
  isClosed(repo) ||
  (!isSample(repo) &&
    (repo?.readStatus === "unreadable" ||
      repo?.readStatus === "no_url" ||
      repo?.needsRelink === true));

// What fixes a repo GitHub refused for its token: "relogin" when it borrows a
// sign-in's token (and sign-in is on), "token" when it has its own. A GitHub
// repo read with no token that GitHub does not show (a private one, say one
// imported from an export): "link" to borrow the sign-in's token when sign-in
// is on, else "addtoken"; the same for a repo whose sign-in belongs to an
// account deactivated on this server, readable or not. Otherwise "relink" for
// a repo a workspace import brought in with no token and no installation,
// until the server reads it. Anything else: null.
export function authFix(repo, opts) {
  return readFix(repo, opts) ?? (repo?.needsRelink === true ? "relink" : null);
}

function readFix(repo, { signIn = true } = {}) {
  if (repo?.linkDeactivated === true) return signIn ? "link" : "addtoken";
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
    toast(t("repo.linked", { name: repo.name }));
  } catch (err) {
    toast(sentence(err.message), "error");
  }
}

// The plain explanation of an authFix, with the action that fixes it: sign in
// again (back to next), use the sign-in's token (onLink), or Repo setup
// (setupHref; none when already there). A repo to re-link also offers, in Repo
// setup, its token form (onToken) and the workspace's GitHub App (appHref).
// A repo that still reads without its deactivated account's token is explained
// in Repo setup only: its board works. For a closed repo no token helps, so it
// gets its reviewNotice instead.
export function authNotice(
  repo,
  {
    next,
    setupHref = null,
    signIn = true,
    onLink = null,
    onToken = null,
    appHref = null,
  },
) {
  if (isClosed(repo)) return reviewNotice(repo);
  const gone = repo?.linkDeactivated === true;
  if (gone && setupHref && repo.readStatus === "ok") return null;
  const fix = authFix(repo, { signIn });
  const why = (kind) =>
    t(
      `repo.notice.${gone ? "deactivated." : ""}${kind}.${setupHref ? "setup" : "below"}`,
    );
  const setupLink = () =>
    setupHref &&
    iconAction("a", {
      name: "gear",
      label: t("repo.openSetup"),
      href: setupHref,
    });
  if (fix === "link") {
    const use = iconAction("button", {
      name: "signin",
      label: t("repo.useSignIn"),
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
      h("p", {}, why("link")),
      use,
      setupLink(),
    );
  }
  if (fix === "addtoken")
    return h(
      "div",
      { class: "auth-notice", role: "status" },
      h("p", {}, why("addtoken")),
      setupLink(),
    );
  if (fix === "relogin")
    return h(
      "div",
      { class: "auth-notice", role: "status" },
      h("p", {}, t("repo.notice.relogin")),
      iconAction("a", {
        name: "signin",
        label: t("repo.signInAgain"),
        className: "icon-button-primary icon-button-labelled",
        href: signInURL(next),
      }),
    );
  if (fix === "relink")
    return h(
      "div",
      { class: "auth-notice", role: "status" },
      h(
        "p",
        {},
        t(setupHref ? "repo.notice.relink.setup" : "repo.notice.relink.below"),
      ),
      setupLink(),
      !setupHref &&
        onToken &&
        iconAction("button", {
          name: "lock",
          label: t("token.add"),
          className: "icon-button-primary icon-button-labelled",
          onClick: onToken,
        }),
      !setupHref &&
        appHref &&
        iconAction("a", {
          name: "add",
          label: t("repo.linkApp"),
          className: "icon-button-labelled",
          href: appHref,
        }),
    );
  if (fix === "token")
    return h(
      "div",
      { class: "auth-notice", role: "status" },
      h(
        "p",
        {},
        t(setupHref ? "repo.notice.token.setup" : "repo.notice.token.below"),
      ),
      setupLink(),
    );
  return null;
}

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
  label(text, token, t("repo.tokenHint"), "repo-token-hint");

function label(text, control, hint, hintId) {
  return h(
    "label",
    { class: "field" },
    h("span", { class: "field-label" }, text),
    hint && h("span", { class: "field-hint", id: hintId }, hint),
    control,
  );
}

const primary = (name, label, describedBy = null) =>
  iconAction("button", {
    type: "submit",
    name,
    label,
    className: "icon-button-primary",
    "aria-describedby": describedBy,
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
// Cancel button (the add-repo dialog's Manual tab). review: the repo will wait
// for a CardOut admin's approval, which the form says first.
export function repoForm({ api, toast, onCreated, onCancel, review = false }) {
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
  const tokenField = tokenLabel(t("repo.token"), token);
  const submit = primary(
    "add",
    t("repo.register"),
    review ? "repo-review" : null,
  );
  watchURL(url, tokenField, (u) =>
    name.setAttribute("placeholder", u?.displayName ?? "owner/repo"),
  );
  const form = h(
    "form",
    { class: "repo-form", novalidate: true },
    label(t("repo.url"), url),
    label(t("repo.name"), name, t("repo.nameHint"), "repo-name-hint"),
    tokenField,
    review && reviewWarning("repo-review"),
    error,
    h(
      "div",
      { class: "dialog-actions" },
      onCancel &&
        iconAction("button", {
          name: "close",
          label: t("common.cancel"),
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
      toast(
        t(
          repo.review === "pending"
            ? "repo.registeredWaits"
            : "repo.registered",
          { name: repo.name },
        ),
      );
      onCreated?.(repo);
    },
  });
  return form;
}

// A repo registered before URLs: add its git URL, and a token for a private GitHub repo.
// review as in repoForm.
export function sourceForm({ api, toast, repo, review = false }) {
  const error = errorLine();
  const url = urlInput();
  const token = tokenInput();
  const tokenField = tokenLabel(t("repo.token"), token);
  const submit = primary(
    "check",
    t("repo.addUrl"),
    review ? "source-review" : null,
  );
  watchURL(url, tokenField);
  const form = h(
    "form",
    { class: "repo-form source-form", novalidate: true },
    label(t("repo.url"), url),
    tokenField,
    review && reviewWarning("source-review"),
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
      const out = await api.updateRepo(repo.hash, patch);
      toast(
        t(out?.review === "pending" ? "repo.urlAddedWaits" : "repo.urlAdded", {
          name: repo.name,
        }),
      );
    },
  });
  return form;
}

// Set or replace a GitHub repo's token; hidden until its button opens it.
export function tokenForm({ api, toast, repo }) {
  const error = errorLine();
  const token = tokenInput();
  const submit = primary("lock", t("repo.saveToken"));
  const form = h(
    "form",
    { class: "token-form", novalidate: true, hidden: true },
    tokenLabel(t(repo.hasToken ? "repo.newToken" : "repo.token"), token),
    error,
    h("div", { class: "dialog-actions" }, submit),
  );
  onSubmit(form, {
    inputs: { token },
    values: () => ({ url: repo.url, token: token.value }),
    check: (input) => {
      if (!input.token) throw invalid(t("repo.tokenRequired"), "token");
    },
    error,
    button: submit,
    toast,
    async run({ token: secret }) {
      await api.updateRepo(repo.hash, { token: secret });
      toast(t("repo.tokenSaved"));
      form.setAttribute("hidden", "");
    },
  });
  return form;
}
