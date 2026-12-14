// The Agent tokens section of Repo setup: create a token, show its value once,
// list and revoke.
import { h, iconAction, setBusy } from "../lib/dom.js";
import { t } from "../lib/i18n.js";
import { moreActions } from "./board.js";
import { when } from "./card.js";
import { sentence } from "./create.js";

// The default and longest lifetime of an agent token, in days, as the server keeps them.
export const DEFAULT_TOKEN_DAYS = 90;
export const MAX_TOKEN_DAYS = 365;

// What the create form sends for its fields; throws for what the server would refuse.
// fields: { name, access, allRepos, repos: [hash], days }.
export function tokenInput({ name, access, allRepos, repos, days }) {
  const trimmed = String(name ?? "").trim();
  if (trimmed === "") throw new Error(t("tokens.nameRequired"));
  if (!allRepos && repos.length === 0)
    throw new Error(t("tokens.reposRequired"));
  const n = Number(days);
  if (!Number.isInteger(n) || n < 1 || n > MAX_TOKEN_DAYS)
    throw new Error(t("tokens.days", { max: MAX_TOKEN_DAYS }));
  return {
    name: trimmed,
    access,
    ...(allRepos ? { allRepos: true } : { repos }),
    expiresInDays: n,
  };
}

// What a token reaches, for its row: every repository, or the names of its own.
export function scopeText(token, repos) {
  if (token.allRepos) return t("tokens.allRepos");
  const names = new Map(repos.map((r) => [r.hash, r.name]));
  return token.repos.map((hash) => names.get(hash) ?? hash).join(", ");
}

export const expired = (token, now = Date.now()) =>
  Date.parse(token.expiresAt) <= now;

// Revoke waits in the row's More menu.
function tokenRow(token, repos, onRevoke) {
  const more = moreActions(
    [
      iconAction("button", {
        name: "trash",
        label: t("tokens.revoke", { name: token.name }),
        className: "menu-danger",
        onClick: () => onRevoke(token, more.button),
      }),
    ],
    t("tokens.more", { name: token.name }),
  );
  return h(
    "li",
    { class: "token-row" },
    h(
      "div",
      { class: "token-main" },
      h("strong", { class: "token-name" }, token.name),
      h(
        "span",
        { class: "token-meta" },
        t(`tokens.access.${token.access}`),
        " · ",
        scopeText(token, repos),
      ),
      h(
        "span",
        { class: "token-meta" },
        expired(token) ? t("tokens.expired") : t("tokens.expires"),
        " ",
        when(token.expiresAt),
        " · ",
        token.lastUsedAt
          ? [t("tokens.lastUsed"), " ", when(token.lastUsedAt)]
          : t("tokens.neverUsed"),
      ),
    ),
    more.el,
  );
}

// The caller's own agent tokens in the workspace shown: create one (its value shows once),
// see what each reaches and when it was last used, and revoke it. Built once by the caller;
// update(repos) gives it the repositories to choose from.
export function tokensSection({ api, toast, copy }) {
  let repos = [];
  // One checkbox per repository, in repos order.
  let boxes = [];
  const chosen = () => boxes.filter((b) => b.checked).map((b) => b.value);
  const list = h("ul", { class: "token-list", "aria-live": "polite" });
  const created = h("div", { class: "token-created", hidden: true });
  const error = h("p", {
    class: "form-error",
    id: "token-error",
    role: "alert",
  });
  const name = h("input", {
    id: "token-name",
    name: "name",
    type: "text",
    autocomplete: "off",
    maxlength: "100",
    "aria-describedby": "token-error",
  });
  const access = h(
    "select",
    { id: "token-access", name: "access" },
    h("option", { value: "write" }, t("tokens.access.write")),
    h("option", { value: "read" }, t("tokens.access.read")),
  );
  const days = h("input", {
    id: "token-days",
    name: "days",
    type: "number",
    min: "1",
    max: String(MAX_TOKEN_DAYS),
    step: "1",
  });
  days.value = String(DEFAULT_TOKEN_DAYS);
  const all = h("input", { type: "checkbox", id: "token-all", checked: true });
  const picks = h("fieldset", { class: "token-repos", hidden: true });
  all.addEventListener("change", () => {
    if (all.checked) picks.setAttribute("hidden", "");
    else picks.removeAttribute("hidden");
  });
  const button = iconAction("button", {
    type: "submit",
    name: "add",
    label: t("tokens.create"),
    className: "icon-button-primary icon-button-labelled",
  });
  const label = (id, text, control) =>
    h(
      "label",
      { class: "field", for: id },
      h("span", { class: "field-label" }, text),
      control,
    );
  const form = h(
    "form",
    { class: "token-form", novalidate: true },
    label("token-name", t("tokens.name"), name),
    label("token-access", t("tokens.access"), access),
    label("token-days", t("tokens.daysLabel"), days),
    h(
      "label",
      { class: "token-all", for: "token-all" },
      all,
      " ",
      t("tokens.allRepos"),
    ),
    picks,
    error,
    h("div", { class: "setup-actions" }, button),
  );

  function show(value) {
    const code = h("code", { class: "install-text token-value" }, value);
    created.replaceChildren(
      h("p", { class: "setup-text" }, t("tokens.once")),
      h(
        "div",
        { class: "install-row" },
        code,
        iconAction("button", {
          name: "copy",
          label: t("setup.copy"),
          className: "install-copy",
          onClick: () => copy({ text: value, what: t("tokens.what") }, code),
        }),
      ),
    );
    created.removeAttribute("hidden");
  }

  async function load() {
    try {
      const tokens = await api.listTokens();
      list.replaceChildren(
        ...(tokens.length === 0
          ? [h("li", { class: "token-empty" }, t("tokens.none"))]
          : tokens.map((tok) => tokenRow(tok, repos, revoke))),
      );
    } catch (err) {
      list.replaceChildren(
        h("li", { class: "token-empty" }, sentence(err.message)),
      );
    }
  }

  async function revoke(token, control) {
    setBusy(control, true);
    try {
      await api.revokeToken(token.id);
      toast(t("tokens.revoked", { name: token.name }));
      await load();
    } catch (err) {
      toast(sentence(err.message), "error");
      setBusy(control, false);
    }
  }

  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    error.textContent = "";
    let body;
    try {
      body = tokenInput({
        name: name.value,
        access: access.value,
        allRepos: all.checked,
        repos: chosen(),
        days: days.value,
      });
    } catch (err) {
      error.textContent = err.message;
      return;
    }
    setBusy(button, true);
    try {
      const out = await api.createToken(body);
      show(out.token);
      name.value = "";
      toast(t("tokens.created", { name: out.name }));
      await load();
    } catch (err) {
      error.textContent = sentence(err.message);
    } finally {
      setBusy(button, false);
    }
  });

  const node = h(
    "section",
    { class: "setup-section", "aria-labelledby": "setup-tokens" },
    h("h2", { class: "setup-title", id: "setup-tokens" }, t("tokens.title")),
    h("p", { class: "setup-text" }, t("tokens.text")),
    created,
    list,
    form,
  );

  // Gives the section the workspace's repositories; it lists its tokens again when they change.
  let shown = null;
  function update(next) {
    const key = next.map((r) => `${r.hash}:${r.name}`).join(",");
    if (key === shown) return;
    shown = key;
    const checked = new Set(chosen());
    repos = next;
    boxes = repos.map((r) =>
      h("input", {
        type: "checkbox",
        value: r.hash,
        checked: checked.has(r.hash),
      }),
    );
    picks.replaceChildren(
      h("legend", {}, t("tokens.repos")),
      ...repos.map((r, i) =>
        h("label", { class: "token-repo" }, boxes[i], " ", r.name),
      ),
    );
    load();
  }
  return { node, update };
}
