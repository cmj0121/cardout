// The Repo setup view: its tabs and their sections (status counts, install
// lines, visibility, rules, source, issues, rename, delete, language).
import { signInURL } from "../lib/auth.js";
import { csvFilename, downloadCSV, toCSV } from "../lib/csv.js";
import {
  clear,
  copyText,
  errorLine,
  h,
  iconAction,
  relabel,
  setBusy,
  tabbed,
} from "../lib/dom.js";
import { SETUP_TABS } from "../lib/router.js";

export { SETUP_TABS, copyText };
import { BOARD_STATUSES, SIDE_STATUSES, STEPS, TYPES } from "../lib/model.js";
import {
  LABELS,
  chips,
  loadOrShow,
  moreActions,
  pickRepo,
  settingsHash,
  toggleFilter,
  typeMark,
} from "./board.js";
import { addRepoButton } from "./add-repo.js";
import { when } from "./card.js";
import { safeHref } from "../lib/markdown.js";
import { sentence } from "./create.js";
import {
  authNotice,
  linkSignIn,
  isSample,
  needsAttention,
  readBadge,
  reviewNotice,
  sourceForm,
  tokenForm,
} from "./repo-form.js";
import { languageField } from "./language.js";
import { planSection } from "./plan.js";
import { stepFor, stepName } from "./steps.js";
import { tokensSection } from "./tokens.js";
import { appSection } from "./github-app.js";
import { accessSection, canManage, membersSection } from "./members.js";
import { auditSection } from "./audit.js";
import { canExport, workspaceExportSection } from "./workspace-export.js";
import { workspaceImportSection } from "./workspace-import.js";
import { landing } from "./overview.js";
import { parseRepoURL } from "../lib/repourl.js";
import { trackDirty } from "./create.js";
import { t, tn, withName } from "../lib/i18n.js";
import { closedLabel, isClosed } from "../lib/review.js";

export const SETUP_STATUSES = [...BOARD_STATUSES, ...SIDE_STATUSES];

export const cardsText = (n) => tn("setup.cards", n);

export const exportedText = (n) => tn("setup.exported", n);

// [] means every type, as on the board.
export function exportCards(cards, type) {
  return type.length ? cards.filter((c) => type.includes(c.type)) : cards;
}

export function statusRows(counts) {
  return SETUP_STATUSES.map((status) => ({
    status,
    count: counts[status] ?? 0,
  }));
}

export function installLines(origin) {
  return [
    {
      label: t("setup.install.prompt"),
      what: t("setup.install.promptWhat"),
      text: `Read ${origin}/skill/ and install CardOut.`,
    },
    {
      label: t("setup.install.mcp"),
      what: t("setup.install.mcpWhat"),
      text: `claude mcp add --transport http cardout ${origin}/mcp`,
    },
  ];
}

export function installSection(origin, onCopy) {
  return section(
    "setup-install",
    t("setup.install.title"),
    h("p", { class: "setup-text" }, t("setup.install.text")),
    h(
      "ul",
      { class: "install-lines" },
      installLines(origin).map((line, i) => {
        const id = `install-line-${i}`;
        const code = h("code", { class: "install-text", id }, line.text);
        return h(
          "li",
          { class: "install-line" },
          h("span", { class: "install-label" }, line.label),
          h(
            "div",
            { class: "install-row" },
            code,
            copyAction(id, () => onCopy(line, code), i === 0),
          ),
        );
      }),
    ),
  );
}

// Copy, as an icon; `id` names the text it copies. The first install line's
// Copy is the Agents tab's one primary action.
const copyAction = (id, onClick, primary = false) =>
  iconAction("button", {
    name: "copy",
    label: t("setup.copy"),
    className: primary ? "install-copy icon-button-primary" : "install-copy",
    "aria-describedby": id,
    onClick,
  });

export const SEO_SNIPPET = "seo:\n  visibility: public";

// rules is the parsed /rules body, or null when the server does not know the repo.
export function visibilityText(rules) {
  if (!rules) return t("setup.private.unknown");
  return rules.visibility === "public" ? t("setup.public") : t("setup.private");
}

// workspace is the repo's workspace slug; "" or undefined is the default one.
export function seoLinks(origin, hash, visibility, workspace) {
  const links = [
    { label: "robots.txt", href: `${origin}/robots.txt` },
    { label: "sitemap.xml", href: `${origin}/sitemap.xml` },
    { label: "sitemap.txt", href: `${origin}/sitemap.txt` },
  ];
  if (visibility === "public")
    links.push({
      label: t("setup.seo.page"),
      href: `${origin}/w/${workspace || "default"}/r/${hash}`,
    });
  return links;
}

export function seoSection(origin, hash, rules, onCopy, workspace) {
  const line = { text: SEO_SNIPPET, what: t("setup.seo.what") };
  const id = "seo-snippet";
  const code = h("code", { class: "install-text seo-snippet", id }, line.text);
  return section(
    "setup-seo",
    t("setup.seo.title"),
    h(
      "dl",
      { class: "fields setup-fields" },
      field(t("setup.seo.visibility"), visibilityText(rules)),
    ),
    h(
      "ul",
      { class: "seo-links", "aria-label": t("setup.seo.files") },
      seoLinks(origin, hash, rules?.visibility, workspace).map((link) =>
        h(
          "li",
          {},
          h(
            "a",
            { href: link.href, target: "_blank", rel: "noopener" },
            link.label,
          ),
        ),
      ),
    ),
    h("p", { class: "setup-text" }, t("setup.seo.text")),
    h(
      "div",
      { class: "install-row" },
      code,
      copyAction(id, () => onCopy(line, code)),
    ),
  );
}

export function minutesText(n) {
  if (n < 60) return tn("time.minutes", n);
  const hours = Math.floor(n / 60);
  const rest = n % 60;
  return rest
    ? t("time.hoursMinutes", {
        hours: tn("time.hours", hours),
        minutes: tn("time.minutes", rest),
      })
    : tn("time.hours", hours);
}

// The rules as the board reads them, in .cardout.yaml order; verify stays a list.
export function rulesRows(rules, hash) {
  return [
    {
      label: t("rules.defaultBranch"),
      key: "git.default_branch",
      value: h("code", {}, rules.defaultBranch),
    },
    {
      label: t("rules.trailer"),
      key: "git.trailer",
      value: h("code", {}, `${rules.trailer}: CO-${hash}-42`),
    },
    { label: t("rules.verify"), key: "verify", value: rules.verify },
    {
      label: t("rules.maxRetries"),
      key: "blocked.max_retries",
      value: String(rules.maxRetries),
    },
    {
      label: t("rules.maxReviewRounds"),
      key: "blocked.max_review_rounds",
      value: String(rules.maxReviewRounds),
    },
    {
      label: t("rules.missingAc"),
      key: "blocked.on_missing_ac",
      value: rules.onMissingAc
        ? t("rules.missingAc.block")
        : t("rules.missingAc.work"),
    },
    {
      label: t("rules.handleTime"),
      key: "handle_time",
      value: minutesText(rules.handleTimeMinutes),
    },
    {
      label: t("rules.parallel"),
      key: "agents.parallel",
      value: String(rules.parallel),
    },
    {
      label: t("rules.language"),
      key: "agents.language",
      value: rules.language
        ? h("code", { lang: rules.language }, rules.language)
        : h("span", { class: "rules-none" }, t("rules.language.none")),
    },
    {
      label: t("rules.skills"),
      key: "agents.skills",
      value: skillList(rules.skills),
    },
    ...stepRows(rules.steps),
    {
      label: t("rules.autoMerge"),
      key: "agents.auto_merge",
      value: rules.autoMerge
        ? t("rules.autoMerge.on")
        : t("rules.autoMerge.off"),
    },
    {
      label: t("rules.mergeMethod"),
      key: "agents.merge_method",
      value: t(`rules.mergeMethod.${mergeMethod(rules.mergeMethod)}`),
    },
    {
      label: t("rules.autoQueuedBy"),
      key: "agents.auto_queued_by",
      value:
        rules.autoQueuedBy === "any"
          ? t("rules.autoQueuedBy.any")
          : t("rules.autoQueuedBy.human"),
    },
    {
      label: t("rules.mergeInterval"),
      key: "merge_check.interval",
      value: minutesText(rules.mergeIntervalMinutes),
    },
    {
      label: t("rules.mergeLimit"),
      key: "merge_check.limit",
      value: String(rules.mergeLimit),
    },
    {
      label: t("rules.visibility"),
      key: "seo.visibility",
      value:
        rules.visibility === "public" ? t("setup.public") : t("setup.private"),
    },
    {
      label: t("rules.issueSync"),
      key: "github.issue_sync",
      value: t(`rules.issueSync.${issueSync(rules.issueSync)}`),
    },
  ];
}

function verifyList(commands) {
  if (commands.length === 0)
    return h("span", { class: "rules-none" }, t("rules.verify.none"));
  return h(
    "ol",
    { class: "rules-verify" },
    commands.map((cmd) => h("li", {}, h("code", {}, cmd))),
  );
}

// mergeMethod reads an older board's missing value, or any other, as the default merge.
const mergeMethod = (m) => (m === "rebase" || m === "squash" ? m : "merge");

// issueSync reads an older board's missing value, or any other, as the default linked.
const issueSync = (m) => (m === "off" || m === "all" ? m : "linked");

// The skills every agent invokes, in order, to work a card.
function skillList(skills, none = t("rules.skills.none")) {
  if (!skills || skills.length === 0)
    return h("span", { class: "rules-none" }, none);
  return h(
    "ol",
    { class: "rules-verify rules-skills" },
    skills.map((name) => h("li", {}, h("code", {}, name))),
  );
}

// A row per step once the repository sets one; a step it leaves out says so.
function stepRows(steps) {
  if (!steps) return [];
  return STEPS.map((name) => ({
    label: t("rules.step", { step: stepName(name) }),
    key: `agents.steps.${name}`,
    value: steps[name]
      ? h(
          "div",
          { class: "rules-step" },
          stepFor(steps[name]),
          steps[name].skills &&
            skillList(steps[name].skills, t("step.noSkills")),
        )
      : h("span", { class: "rules-none" }, t("rules.step.none")),
  }));
}

const YAML = () => h("code", {}, ".cardout.yaml");

const lastRead = (repo) =>
  repo.lastReadAt
    ? [t("setup.lastRead"), when(repo.lastReadAt)]
    : t("repo.read.pending");

// Where the rules in force came from, and who last synced them when. An
// agent's rules (the default branch has no .cardout.yaml) name the agent.
export function rulesSource(repo) {
  if (!repo?.rulesSource) return null;
  const agent = repo.rulesSource === "agent";
  return h(
    "p",
    { class: "setup-hint rules-source" },
    t("rules.source"),
    h("code", {}, repo.rulesSource),
    agent && repo.rulesSyncedBy
      ? [
          t("rules.source.sentBy"),
          h("code", {}, repo.rulesSyncedBy),
          ...(repo.rulesSyncedAt ? [" ", when(repo.rulesSyncedAt)] : []),
        ]
      : null,
    agent ? t("rules.source.agent") : null,
    !agent && repo.rulesFile === "missing" ? t("rules.source.missing") : null,
  );
}

// Where one rule in force comes from: built-in, home (an agent's
// ~/.cardout.yaml) or repo; nothing for rules synced before sources were kept.
const ORIGINS = ["built-in", "home", "repo"];
export function ruleOrigin(from) {
  if (!ORIGINS.includes(from)) return null;
  return [
    " ",
    h(
      "span",
      { class: `rules-origin rules-origin-${from}` },
      t(`rules.origin.${from}`),
    ),
  ];
}

// repo and onRefresh are given for a repo the server can read itself (it has a URL).
export function rulesSection(rules, hash, { repo, onRefresh } = {}) {
  const remote = Boolean(repo?.url);
  const closed = isClosed(repo);
  return section(
    "setup-rules",
    t("rules.title"),
    h(
      "p",
      { class: "setup-text" },
      t("rules.from"),
      YAML(),
      remote ? t("rules.from.remote") : t("rules.from.agent"),
    ),
    remote && rulesSource(repo),
    remote &&
      h(
        "div",
        { class: "setup-actions rules-refresh" },
        iconAction("button", {
          name: "retry",
          label: closed ? closedLabel(t("rules.refresh")) : t("rules.refresh"),
          className: "icon-button-primary",
          disabled: closed,
          onClick: (e) => onRefresh(e.currentTarget),
        }),
        h(
          "span",
          { class: "setup-hint" },
          closed ? t("review.noRead") : lastRead(repo),
        ),
      ),
    rules?.defaultsBy &&
      h(
        "p",
        { class: "setup-hint rules-defaults" },
        t("rules.defaultsBy"),
        h("code", {}, rules.defaultsBy),
      ),
    rules
      ? h(
          "dl",
          { class: "rules-list" },
          rulesRows(rules, hash).map((row) =>
            h(
              "div",
              { class: "rules-row" },
              h("dt", {}, row.label),
              h(
                "dd",
                {},
                Array.isArray(row.value) ? verifyList(row.value) : row.value,
              ),
              h(
                "dd",
                { class: "rules-key" },
                h("code", {}, row.key),
                ruleOrigin(rules.sources?.[row.key]),
              ),
            ),
          ),
        )
      : h("p", { class: "setup-text" }, t("rules.none")),
    h("p", { class: "setup-note" }, t("rules.change")),
  );
}

export function registerSection({ api, toast, go, session }) {
  return section(
    "setup-register",
    t("setup.register.title"),
    h(
      "p",
      { class: "setup-text" },
      session?.authEnabled
        ? t("setup.register.github")
        : t("setup.register.local"),
    ),
    addRepoButton(
      {
        api,
        toast,
        onCreated: (repo) => go(settingsHash(repo.hash, null, api.workspace())),
        github: session?.authEnabled === true,
        review: session?.repoReview === true,
      },
      { primary: false },
    ),
  );
}

// Where the server reads the repo from. forms: the repo's { source, token }
// forms, built once by the caller so a redraw keeps what is typed in them.
// appHref: where the workspace's GitHub App is linked, for those who may.
export function sourceSection(
  repo,
  { api, toast, forms, signIn = false, appHref = null },
) {
  if (repo.readStatus === "no_url")
    return section(
      "setup-source",
      t("setup.source.addTitle"),
      h(
        "p",
        { class: "setup-text" },
        t("setup.source.noUrl.before"),
        YAML(),
        t("setup.source.noUrl.after"),
      ),
      reviewNotice(repo),
      forms.source,
    );
  const href = safeHref(repo.url);
  const github = href !== null && new URL(href).hostname === "github.com";
  return section(
    "setup-source",
    t("setup.source.title"),
    h(
      "dl",
      { class: "fields setup-fields" },
      field(
        t("setup.source.url"),
        href && !isClosed(repo)
          ? h("a", { href, target: "_blank", rel: "noopener" }, repo.url)
          : h("code", {}, repo.url),
      ),
      field(
        t("rules.defaultBranch"),
        repo.defaultBranch
          ? h("code", {}, repo.defaultBranch)
          : t("repo.read.pending"),
      ),
      field(
        t("setup.source.readStatus"),
        h(
          "span",
          { class: "read-line" },
          readBadge(repo),
          repo.lastReadAt && when(repo.lastReadAt),
        ),
      ),
      github &&
        field(
          t("repo.token"),
          tokenLine(repo, { api, toast, form: forms.token }),
        ),
    ),
    repo.readStatus === "unreadable" &&
      !isClosed(repo) &&
      h(
        "p",
        { class: "read-error", role: "status" },
        readError(repo),
        t("setup.source.readError"),
      ),
    authNotice(repo, {
      next: settingsHash(repo.hash, "source", api.workspace()),
      signIn,
      onLink: () => linkSignIn({ api, toast, repo }),
      onToken: github
        ? () => {
            forms.token.removeAttribute("hidden");
            forms.token.querySelector?.("input")?.focus();
          }
        : null,
      appHref,
    }),
    github && forms.token,
  );
}

// What an issue import did, as one line.
export function importedIssuesText({ imported, skipped }) {
  const skip = skipped > 0 ? tn("issues.skip", skipped) : "";
  if (imported.length === 0)
    return skip ? t("issues.nothingNew", { skip }) : t("issues.none");
  const done = tn("issues.imported", imported.length);
  return skip ? t("issues.importedSkipped", { done, skip }) : done;
}

// Files the repo's open GitHub issues as cards, for a signed-in person only.
// note: the last import's result line, kept by the caller across redraws.
export function issuesSection(
  repo,
  { api, toast, session, note = "", onImported = () => {} },
) {
  const href = safeHref(repo.url);
  if (!session?.authEnabled || !href || new URL(href).hostname !== "github.com")
    return null;
  const closed = isClosed(repo);
  const status = h(
    "p",
    { class: "setup-hint", role: "status" },
    closed ? t("review.noIssues") : note,
  );
  const action = session.user
    ? iconAction("button", {
        name: "tray",
        label: closed ? closedLabel(t("issues.import")) : t("issues.import"),
        className: "icon-button-primary",
        disabled: closed,
        onClick: async () => {
          setBusy(action, true);
          try {
            const text = importedIssuesText(await api.importIssues(repo.hash));
            status.textContent = text;
            onImported(text);
            toast(text);
          } catch (err) {
            toast(sentence(err.message), "error");
          } finally {
            setBusy(action, false);
          }
        },
      })
    : iconAction("a", {
        name: "signin",
        label: t("issues.signIn"),
        className: "icon-button-primary",
        href: signInURL(settingsHash(repo.hash, "issues", api.workspace())),
      });
  return section(
    "setup-issues",
    t("issues.title"),
    h("p", { class: "setup-text" }, t("issues.text", { name: repo.name })),
    h("div", { class: "setup-actions" }, action, status),
  );
}

// The last read error as a sentence without its final period.
export const readError = (repo) =>
  sentence(repo.lastReadError ?? t("setup.readError")).replace(/\.$/, "");

const smallAction = (name, label, onClick, className = "") =>
  iconAction("button", { name, label, onClick, className });

// The token as set or not set, never its value. Remove asks once, in place.
function tokenLine(repo, { api, toast, form }) {
  const line = h("span", { class: "token-line" });
  const show = (...nodes) => line.replaceChildren(...nodes.filter(Boolean));
  const open = () => {
    form.removeAttribute("hidden");
    form.querySelector?.("input")?.focus();
  };
  // Remove waits in the token's More menu. Returns its button, where focus
  // goes back after "Keep it".
  const idle = () => {
    // The menu closes before the line swaps it for the question.
    const more =
      repo.hasToken &&
      moreActions(
        [
          smallAction(
            "trash",
            t("token.remove"),
            () => {
              more.close(false);
              ask();
            },
            "menu-danger",
          ),
        ],
        t("token.more"),
      );
    show(
      h("span", {}, repo.hasToken ? t("token.set") : t("token.notSet")),
      repo.hasToken
        ? smallAction("edit", t("token.replace"), open)
        : smallAction("lock", t("token.add"), open),
      more && more.el,
    );
    return more && more.button;
  };
  function ask() {
    const keep = smallAction("close", t("token.keep"), () => idle().focus());
    const remove = smallAction(
      "trash",
      t("token.removeConfirm"),
      async () => {
        setBusy(remove, true);
        keep.disabled = true;
        try {
          await api.updateRepo(repo.hash, { token: null });
          toast(t("token.removed"));
        } catch (err) {
          toast(sentence(err.message), "error");
          idle();
        }
      },
      "icon-button-danger",
    );
    show(h("span", { class: "token-confirm" }, t("token.ask")), remove, keep);
    keep.focus();
  }
  idle();
  return line;
}

// The longest display name the server takes, in characters.
export const MAX_REPO_NAME = 200;

// What the rename sends for `typed`: the trimmed name, "" to go back to
// owner/repo. Throws for a name the server would refuse, so nothing is sent.
export function renameInput(repo, typed) {
  const name = String(typed ?? "").trim();
  if (name === "" && !repo.url) throw new Error(t("rename.required"));
  const n = [...name].length;
  if (n > MAX_REPO_NAME)
    throw new Error(t("rename.tooLong", { n, max: MAX_REPO_NAME }));
  return { name };
}

// The rename form: the display name, blank for owner/repo. Built once per
// repo name by the caller, so a live redraw keeps what is typed.
export function renameForm({ api, toast, repo }) {
  const id = `rename-${repo.hash}`;
  const fallback = repo.url ? parseRepoURL(repo.url)?.displayName : null;
  const input = h("input", {
    id,
    name: "name",
    type: "text",
    autocomplete: "off",
    spellcheck: "false",
    placeholder: fallback ?? "",
    "aria-describedby": `${id}-hint ${id}-error`,
  });
  input.value = repo.name;
  const error = errorLine(`${id}-error`);
  const button = iconAction("button", {
    type: "submit",
    name: "check",
    label: t("rename.button"),
    className: "icon-button-primary icon-button-labelled",
  });
  const form = h(
    "form",
    { class: "rename-form", novalidate: true },
    h(
      "label",
      { class: "field", for: id },
      h("span", { class: "field-label" }, t("repo.name")),
      h(
        "span",
        { class: "field-hint", id: `${id}-hint` },
        fallback ? t("rename.hint", { fallback }) : t("rename.hintNoUrl"),
        " ",
        t("rename.yaml"),
      ),
      input,
    ),
    error,
    h("div", { class: "setup-actions" }, button),
  );
  const dirty = trackDirty(form);
  input.addEventListener("input", () => {
    error.textContent = "";
    input.removeAttribute("aria-invalid");
  });
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    let patch;
    try {
      patch = renameInput(repo, input.value);
    } catch (err) {
      error.textContent = err.message;
      input.setAttribute("aria-invalid", "true");
      input.focus();
      return;
    }
    setBusy(button, true);
    try {
      const renamed = await api.updateRepo(repo.hash, patch);
      dirty.clear();
      toast(t("rename.done", { name: renamed?.name ?? patch.name }));
    } catch (err) {
      error.textContent = sentence(err.message);
      toast(sentence(err.message), "error");
    } finally {
      setBusy(button, false);
    }
  });
  return form;
}

// True once `typed` names the repo exactly, as the delete asks.
export const confirmsDelete = (repo, typed) => typed.trim() === repo.name;

// The delete's confirmation form: the repo's name typed in full enables the
// button. Built once per repo by the caller, so a live redraw keeps what is typed.
// onDeleted runs after the server deleted the repo.
export function deleteForm({ api, toast, repo, onDeleted }) {
  const id = `delete-confirm-${repo.hash}`;
  const input = h("input", {
    id,
    name: "confirm",
    type: "text",
    autocomplete: "off",
    spellcheck: "false",
    autocapitalize: "off",
    "aria-describedby": `${id}-error`,
  });
  const error = errorLine(`${id}-error`);
  const button = iconAction("button", {
    type: "submit",
    name: "trash",
    label: t("delete.button"),
    className: "icon-button-danger icon-button-labelled",
    disabled: true,
  });
  const form = h(
    "form",
    { class: "delete-form", novalidate: true },
    h(
      "label",
      { class: "field", for: id },
      h(
        "span",
        { class: "field-label" },
        withName(t("delete.confirm"), h("code", {}, repo.name)),
      ),
      input,
    ),
    error,
    h("div", { class: "setup-actions" }, button),
  );
  const dirty = trackDirty(form);
  input.addEventListener("input", () => {
    button.disabled = !confirmsDelete(repo, input.value);
    error.textContent = "";
  });
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    if (!confirmsDelete(repo, input.value)) {
      error.textContent = t("delete.mismatch");
      input.focus();
      return;
    }
    setBusy(button, true);
    try {
      await api.deleteRepo(repo.hash);
      dirty.clear();
      toast(t("delete.done", { name: repo.name }));
      await onDeleted();
    } catch (err) {
      error.textContent = sentence(err.message);
      toast(sentence(err.message), "error");
      setBusy(button, false);
    }
  });
  return form;
}

// Deleting the repo for good: what goes, a pointer to the export, and the
// typed-name form (built by the caller). Shown whatever the repo's read status.
export function deleteSection(repo, { total, form, onExport }) {
  return h(
    "section",
    { class: "setup-section setup-danger", "aria-labelledby": "setup-delete" },
    h("h2", { class: "setup-title", id: "setup-delete" }, t("delete.title")),
    h("p", { class: "setup-text" }, t("delete.text", { name: repo.name })),
    h(
      "ul",
      { class: "delete-list" },
      h("li", {}, t("delete.what.cards", { cards: cardsText(total) })),
      h("li", {}, t("delete.what.links")),
      h("li", {}, t("delete.what.runs")),
      h("li", {}, t("delete.what.token")),
    ),
    h(
      "div",
      { class: "setup-actions delete-export" },
      h("span", { class: "setup-hint" }, t("delete.export")),
      iconAction("button", {
        name: "download",
        label: t("delete.exportLink"),
        onClick: onExport,
      }),
    ),
    form,
  );
}

// The UI language, kept in this browser: a switch redraws at once.
export function languageSection() {
  return section(
    "setup-language",
    t("lang.title"),
    h("p", { class: "setup-text" }, t("lang.text")),
    languageField("setup-language-select"),
  );
}

// Drops the query from the URL without a new history entry or a redraw.
function dropQuery() {
  const { history, location } = globalThis;
  if (!history?.replaceState || !location) return;
  const [path] = location.hash.split("?");
  history.replaceState(
    history.state,
    "",
    location.pathname + location.search + path,
  );
}

// The caller's role in the workspace shown, and its members and grants when that role
// manages them (owner, admin); null without GitHub sign-in, for anyone else, or when a read
// fails, so the page shows without the Members and Access tabs.
export async function manageData(api, session) {
  if (!session?.authEnabled || !session.user) return null;
  try {
    const slug = api.workspace() ?? "default";
    const role = (await api.listWorkspaces()).find(
      (w) => w.slug === slug,
    )?.role;
    if (!canManage(role)) return null;
    const [members, grants] = await Promise.all([
      api.listMembers(),
      api.listGrants(),
    ]);
    return { role, members, grants };
  } catch {
    return null;
  }
}

// The tab to open: the one the URL names when it is shown, else Connection
// when the repo needs attention there, else General.
export function initialTab(asked, shown, repo) {
  if (shown.includes(asked)) return asked;
  return needsAttention(repo) && shown.includes("source")
    ? "source"
    : "general";
}

// The setup page's tabs (see tabbed): each panel opens with an intro, and a
// marked tab says it needs attention to sighted and screen reader users alike.
// tabs: [{ id, label, text, mark, wide, body }]; onSelect(id) runs on each
// change after the first selection; label names the tab row.
export function setupTabs(
  tabs,
  selected,
  onSelect = () => {},
  label = t("setup.tabs"),
) {
  let ready = false;
  const ui = tabbed({
    name: "setup",
    label,
    tabs: tabs.map((tab) => ({
      id: tab.id,
      label: [
        h("span", { class: "setup-tab-label" }, tab.label),
        tab.mark && [
          h("span", { class: "setup-tab-mark", "aria-hidden": "true" }),
          h(
            "span",
            { class: "visually-hidden" },
            `, ${t("setup.tab.attention")}`,
          ),
        ],
      ],
      tab: tab.mark && { class: "setup-tab setup-tab-marked" },
      panel: { class: `setup-panel setup-panel-${tab.id}`, tabindex: "0" },
      body: [
        h("p", { class: "setup-intro" }, tab.text),
        h(
          "div",
          { class: tab.wide ? "setup-cols setup-cols-2" : "setup-cols" },
          tab.body,
        ),
      ],
    })),
    onSelect: (id) => ready && onSelect(id),
  });
  ui.select(selected);
  ready = true;
  return ui;
}

function section(id, title, ...body) {
  return h(
    "section",
    { class: "setup-section", "aria-labelledby": id },
    h("h2", { class: "setup-title", id }, title),
    ...body,
  );
}

function field(label, value) {
  return h("div", {}, h("dt", {}, label), h("dd", {}, value));
}

function strip(rows, total) {
  return h(
    "div",
    { class: "status-strip", "aria-hidden": "true" },
    total === 0
      ? h("span", { class: "strip-empty" })
      : rows
          .filter((r) => r.count > 0)
          .map((r) => {
            const el = h("span", { class: `strip-${r.status}` });
            el.style.setProperty("--share", String(r.count));
            return el;
          }),
  );
}

// rename: the repo's rename form, built by the caller.
function details(repo, rows, rename) {
  const total = rows.reduce((n, r) => n + r.count, 0);
  return section(
    "setup-repo",
    t("field.repo"),
    rename,
    h(
      "dl",
      { class: "fields setup-fields" },
      field(t("setup.keyPrefix"), h("code", {}, `CO-${repo.hash}`)),
      field(
        t("setup.nextCard"),
        h("code", {}, `CO-${repo.hash}-${repo.nextId}`),
      ),
    ),
    h(
      "div",
      { class: "setup-counts" },
      h("p", { class: "setup-total" }, cardsText(total)),
      strip(rows, total),
      h(
        "ul",
        { class: "status-counts", "aria-label": t("setup.perStatus") },
        rows.map((r) =>
          h(
            "li",
            { class: `status-count count-${r.status}` },
            h("span", { class: "swatch", "aria-hidden": "true" }),
            LABELS[r.status],
            h("span", { class: "count" }, r.count),
          ),
        ),
      ),
    ),
  );
}

// The address bar shows the tab without a hashchange, so switching tabs
// neither remounts the view nor drops what is typed in it.
const replaceHash = (next) => history.replaceState(null, "", next);

export function render(
  root,
  {
    api,
    route,
    go,
    toast,
    session,
    origin = location.origin,
    setHash = replaceHash,
  },
) {
  let turn = 0;
  let type = [];
  let focus = null;
  // The tab on screen; the URL's until the first draw settles it.
  let tab = route.params?.tab ?? null;
  // Built once: redraws re-attach it, so typed values and errors survive.
  const register = registerSection({ api, toast, go, session });
  // A signed-in member's own agent tokens; built on the first draw, then kept.
  let tokens = null;
  // The Members and Access sections; built on the first draw that shows them, then kept.
  let members = null;
  let access = null;
  // The audit log; built and loaded on the first draw that shows it, then kept.
  let audit = null;
  // The workspace export; built on the first draw that shows it, then kept.
  let wsExport = null;
  // The workspace import; built on the first draw that shows it, then kept, so a redraw
  // keeps the picked file, its preview and the typed slug.
  let wsImport = null;
  // The GitHub App section; built, and loaded with the URL's query, on the first draw that
  // shows the Members tab.
  let app = null;
  const keepFocus = (selector) => {
    focus = selector;
  };
  // One pair per repo, rebuilt when its URL or token state changes, so a
  // saved token gets a fresh, closed form.
  const forms = new Map();
  // repo hash → the result line of its last issue import.
  const issueNotes = new Map();
  // repo hash → its delete form, kept so a live redraw keeps the typed name.
  const deleteForms = new Map();
  const deleteFormFor = (repo) => {
    const kept = deleteForms.get(repo.hash);
    if (kept?.name === repo.name) return kept.form;
    const form = deleteForm({
      api,
      toast,
      repo,
      onDeleted: async () => go(await landing(api)),
    });
    deleteForms.set(repo.hash, { name: repo.name, form });
    return form;
  };
  // repo hash → its rename form, rebuilt once the name changes.
  const renameForms = new Map();
  const renameFormFor = (repo) => {
    const kept = renameForms.get(repo.hash);
    if (kept?.name === repo.name && kept.url === repo.url) return kept.form;
    const form = renameForm({ api, toast, repo });
    renameForms.set(repo.hash, { name: repo.name, url: repo.url, form });
    return form;
  };
  const formsFor = (repo) => {
    const kept = forms.get(repo.hash);
    if (kept?.url === repo.url && kept.hasToken === repo.hasToken) return kept;
    const made = {
      url: repo.url,
      hasToken: repo.hasToken,
      source: sourceForm({
        api,
        toast,
        repo,
        review: session?.repoReview === true,
      }),
      token: tokenForm({ api, toast, repo }),
    };
    forms.set(repo.hash, made);
    return made;
  };

  async function refresh(hash, button) {
    setBusy(button, true);
    relabel(button, t("rules.refreshing"));
    try {
      const repo = await api.refreshRepo(hash);
      if (repo.readStatus === "unreadable") toast(readError(repo), "error");
      else toast(t("rules.refreshed"));
    } catch (err) {
      toast(sentence(err.message), "error");
    } finally {
      setBusy(button, false);
      relabel(button, t("rules.refresh"));
    }
  }

  async function draw() {
    const mine = ++turn;
    const live = () => mine === turn;
    const loaded = await loadOrShow(
      root,
      { toast, live, label: t("setup.loading") },
      async () => {
        const repos = await api.listRepos();
        if (repos.length === 0) return { repos };
        const hash = pickRepo(route.query, repos);
        const [cards, counts, rules, manage, plan] = await Promise.all([
          api.listCards({ repo: hash }),
          api.counts({ repo: hash }),
          api.rules({ repo: hash }),
          manageData(api, session),
          api.plan().catch(() => null),
        ]);
        return { repos, hash, cards, counts, rules, manage, plan };
      },
      draw,
    );
    if (!live() || !loaded) return;
    const { repos, hash, cards, counts, rules, manage, plan } = loaded;
    if (repos.length === 0) return go("#/board");
    const repo = repos.find((r) => r.hash === hash);

    const picked = exportCards(cards, type);
    const redraw = (next) => {
      focus = next;
      draw();
    };

    function tokensFor(list) {
      if (!session?.user) return null;
      tokens ??= tokensSection({ api, toast, copy });
      tokens.update(list);
      return tokens.node;
    }

    function membersFor() {
      if (!manage) return null;
      members ??= membersSection({ api, toast, keepFocus });
      members.update({ ...manage, me: session.user.login });
      if (!app) {
        app = appSection({ api, toast, clear: dropQuery });
        app.load(route.query);
      }
      return [members.node, app.node];
    }

    function accessFor() {
      if (!manage) return null;
      access ??= accessSection({ api, toast, keepFocus });
      access.update({ ...manage, repos });
      return [access.node];
    }

    function wsExportFor() {
      if (!canExport(session, manage)) return null;
      wsExport ??= workspaceExportSection({ api, toast });
      return wsExport.node;
    }

    function wsImportFor() {
      if (!canExport(session, manage)) return null;
      wsImport ??= workspaceImportSection({
        api,
        toast,
        slug: () => api.workspace() ?? "default",
        relinkHref: (h) => settingsHash(h, "source", api.workspace()),
      });
      return wsImport.node;
    }

    function auditFor() {
      if (!manage) return null;
      if (!audit) {
        audit = auditSection({ api, toast });
        audit.load();
      }
      return [audit.node];
    }

    async function copy(line, code) {
      if (await copyText(line.text)) {
        toast(t("setup.copied", { what: line.what }));
        return;
      }
      getSelection().selectAllChildren(code);
      toast(t("setup.copyBlocked"));
    }

    const exportSection = section(
      "setup-export",
      t("export.title"),
      h("p", { class: "setup-text" }, t("export.text", { name: repo.name })),
      h(
        "div",
        { class: "setup-types" },
        chips(
          t("export.types"),
          TYPES,
          type,
          (v) => {
            type = toggleFilter(type, v, TYPES);
            redraw(`.setup-types .chip:nth-child(${TYPES.indexOf(v) + 1})`);
          },
          typeMark,
        ),
      ),
      h(
        "div",
        { class: "setup-actions" },
        iconAction("button", {
          name: "download",
          label: t("export.csv"),
          className: "icon-button-primary",
          onClick: () => {
            downloadCSV(csvFilename(repo.name), toCSV(picked, cards));
            toast(exportedText(picked.length));
          },
        }),
        h(
          "span",
          { class: "setup-hint" },
          t("export.selected", { cards: cardsText(picked.length) }),
        ),
      ),
    );
    const issues = issuesSection(repo, {
      api,
      toast,
      session,
      note: issueNotes.get(hash) ?? "",
      onImported: (text) => issueNotes.set(hash, text),
    });
    const bodies = {
      general: [
        details(repo, statusRows(counts), renameFormFor(repo)),
        plan && planSection(plan),
        wsExportFor(),
        wsImportFor(),
        languageSection(),
      ].filter(Boolean),
      rules: [
        rulesSection(rules, hash, {
          repo,
          onRefresh: (button) => refresh(hash, button),
        }),
      ],
      agents: [installSection(origin, copy), register],
      tokens: session?.user ? [tokensFor(repos)] : null,
      members: membersFor(),
      access: accessFor(),
      audit: auditFor(),
      source: [
        sourceSection(repo, {
          api,
          toast,
          forms: formsFor(repo),
          signIn: session?.authEnabled === true,
          appHref: manage
            ? settingsHash(hash, "members", api.workspace())
            : null,
        }),
      ],
      issues: issues && [issues],
      data: [
        exportSection,
        seoSection(origin, hash, rules, copy, repo.workspace),
      ],
      danger: [
        deleteSection(repo, {
          total: statusRows(counts).reduce((n, r) => n + r.count, 0),
          form: deleteFormFor(repo),
          onExport: () => {
            tabs.select("data");
            exportSection.querySelector(".icon-button-primary")?.focus();
          },
        }),
      ],
    };
    const shown = SETUP_TABS.filter((id) => bodies[id]);
    tab = initialTab(tab, shown, repo);
    const tabs = setupTabs(
      shown.map((id) => ({
        id,
        label: t(`setup.tab.${id}`),
        text: t(`setup.tab.${id}.text`),
        mark: id === "source" && needsAttention(repo),
        wide: bodies[id].length > 1,
        body: bodies[id],
      })),
      tab,
      (id) => {
        tab = id;
        setHash(settingsHash(hash, id, api.workspace()));
      },
    );

    // A live redraw keeps focus on the tab it was on.
    const focusedTab = root.querySelector("[role='tab']:focus")?.id;
    if (focusedTab) focus ??= `#${focusedTab}`;
    clear(root);
    root.append(
      h(
        "main",
        { class: "page setup-page" },
        h("h1", { class: "page-title" }, t("nav.settings")),
        tabs.tablist,
        tabs.panels,
        // Only a sample repo says where its data came from.
        isSample(repo) &&
          h(
            "p",
            { class: "setup-note setup-demo" },
            t("setup.demo.before"),
            h("code", {}, "cardout serve --demo"),
            t("setup.demo.after"),
          ),
      ),
    );
    if (focus) {
      root.querySelector(focus)?.focus();
      focus = null;
    }
  }

  draw();
  const unsubscribe = api.subscribe(draw);
  return () => {
    turn++;
    unsubscribe();
  };
}
