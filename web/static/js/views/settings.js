import { signInURL } from "../auth.js";
import { csvFilename, downloadCSV, toCSV } from "../csv.js";
import { clear, h, iconAction, setBusy } from "../dom.js";
import { BOARD_STATUSES, SIDE_STATUSES, TYPES } from "../model.js";
import {
  LABELS,
  chips,
  loadOrShow,
  pickRepo,
  settingsHash,
  toggleFilter,
  typeMark,
} from "./board.js";
import { addRepoButton } from "./add-repo.js";
import { safeHref, when } from "./card.js";
import { sentence } from "./create.js";
import {
  authNotice,
  linkSignIn,
  readBadge,
  sourceForm,
  tokenForm,
} from "./repo-form.js";

export const SETUP_STATUSES = [...BOARD_STATUSES, ...SIDE_STATUSES];

export const cardsText = (n) => `${n} card${n === 1 ? "" : "s"}`;

export const exportedText = (n) => `Exported ${cardsText(n)}`;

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
      label: "Prompt for your agent",
      what: "install prompt",
      text: `Read ${origin}/skill/ and install CardOut.`,
    },
    {
      label: "MCP server only",
      what: "MCP command",
      text: `claude mcp add --transport http cardout ${origin}/mcp`,
    },
  ];
}

// false when the clipboard is missing (insecure origin) or refuses.
export async function copyText(
  text,
  clipboard = globalThis.navigator?.clipboard,
) {
  try {
    await clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

export function installSection(origin, onCopy) {
  return section(
    "setup-install",
    "Install for agents",
    h(
      "p",
      { class: "setup-text" },
      "Paste the prompt into your coding agent. It reads the index and installs the skill itself, MCP server included.",
    ),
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
            copyAction(id, () => onCopy(line, code)),
          ),
        );
      }),
    ),
  );
}

// Copy, as an icon; `id` names the text it copies.
const copyAction = (id, onClick) =>
  iconAction("button", {
    name: "copy",
    label: "Copy",
    className: "install-copy",
    "aria-describedby": id,
    onClick,
  });

export const SEO_SNIPPET = "seo:\n  visibility: public";

// rules is the parsed /rules body, or null when the server does not know the repo.
export function visibilityText(rules) {
  if (!rules) return "Private (not registered on this server)";
  return rules.visibility === "public" ? "Public" : "Private";
}

export function seoLinks(origin, hash, visibility) {
  const links = [
    { label: "robots.txt", href: `${origin}/robots.txt` },
    { label: "sitemap.xml", href: `${origin}/sitemap.xml` },
    { label: "sitemap.txt", href: `${origin}/sitemap.txt` },
  ];
  if (visibility === "public")
    links.push({ label: "Public repo page", href: `${origin}/r/${hash}` });
  return links;
}

export function seoSection(origin, hash, rules, onCopy) {
  const line = { text: SEO_SNIPPET, what: "YAML snippet" };
  const id = "seo-snippet";
  const code = h("code", { class: "install-text seo-snippet", id }, line.text);
  return section(
    "setup-seo",
    "Search engines",
    h(
      "dl",
      { class: "fields setup-fields" },
      field("Visibility", visibilityText(rules)),
    ),
    h(
      "ul",
      { class: "seo-links", "aria-label": "Search engine files" },
      seoLinks(origin, hash, rules?.visibility).map((link) =>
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
    h(
      "p",
      { class: "setup-text" },
      "To make this repo public, add to .cardout.yaml and land it on the default branch; the agent syncs it on its next run.",
    ),
    h(
      "div",
      { class: "install-row" },
      code,
      copyAction(id, () => onCopy(line, code)),
    ),
  );
}

const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;

export function minutesText(n) {
  if (n < 60) return plural(n, "minute");
  const hours = Math.floor(n / 60);
  const rest = n % 60;
  return rest
    ? `${plural(hours, "hour")} ${plural(rest, "minute")}`
    : plural(hours, "hour");
}

// The rules as the board reads them, in .cardout.yaml order; verify stays a list.
export function rulesRows(rules, hash) {
  return [
    {
      label: "Default branch",
      key: "git.default_branch",
      value: h("code", {}, rules.defaultBranch),
    },
    {
      label: "Commit trailer",
      key: "git.trailer",
      value: h("code", {}, `${rules.trailer}: CO-${hash}-42`),
    },
    { label: "Verify commands", key: "verify", value: rules.verify },
    {
      label: "Failed verifications before blocked",
      key: "blocked.max_retries",
      value: String(rules.maxRetries),
    },
    {
      label: "Card without acceptance criteria",
      key: "blocked.on_missing_ac",
      value: rules.onMissingAc ? "Blocked when picked" : "Worked as is",
    },
    {
      label: "Handle time",
      key: "handle_time",
      value: minutesText(rules.handleTimeMinutes),
    },
    {
      label: "Parallel agents",
      key: "agents.parallel",
      value: String(rules.parallel),
    },
    {
      label: "Card language",
      key: "agents.language",
      value: rules.language
        ? h("code", { lang: rules.language }, rules.language)
        : h("span", { class: "rules-none" }, "Not set, each agent's own"),
    },
    {
      label: "Required skills",
      key: "agents.skills",
      value: skillList(rules.skills),
    },
    {
      label: "Merge check interval",
      key: "merge_check.interval",
      value: minutesText(rules.mergeIntervalMinutes),
    },
    {
      label: "Merge checks before blocked",
      key: "merge_check.limit",
      value: String(rules.mergeLimit),
    },
    {
      label: "Search visibility",
      key: "seo.visibility",
      value: rules.visibility === "public" ? "Public" : "Private",
    },
  ];
}

function verifyList(commands) {
  if (commands.length === 0)
    return h("span", { class: "rules-none" }, "None, acceptance criteria only");
  return h(
    "ol",
    { class: "rules-verify" },
    commands.map((cmd) => h("li", {}, h("code", {}, cmd))),
  );
}

// The skills every agent invokes, in order, to work a card.
function skillList(skills) {
  if (!skills || skills.length === 0)
    return h("span", { class: "rules-none" }, "None, each agent's own");
  return h(
    "ol",
    { class: "rules-verify rules-skills" },
    skills.map((name) => h("li", {}, h("code", {}, name))),
  );
}

const YAML = () => h("code", {}, ".cardout.yaml");

const lastRead = (repo) =>
  repo.lastReadAt ? ["Last read ", when(repo.lastReadAt)] : "Not read yet";

// repo and onRefresh are given for a repo the server can read itself (it has a URL).
export function rulesSection(rules, hash, { repo, onRefresh } = {}) {
  const remote = Boolean(repo?.url);
  return section(
    "setup-rules",
    "Rules",
    h(
      "p",
      { class: "setup-text" },
      "Rules come from ",
      YAML(),
      remote
        ? " on the default branch. The server reads it on register, on each merge check, and when you refresh."
        : " on the default branch; the agent syncs them on each run.",
    ),
    remote &&
      h(
        "div",
        { class: "setup-actions rules-refresh" },
        iconAction("button", {
          name: "retry",
          label: "Refresh rules",
          onClick: (e) => onRefresh(e.currentTarget),
        }),
        h("span", { class: "setup-hint" }, lastRead(repo)),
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
              h("dd", { class: "rules-key" }, h("code", {}, row.key)),
            ),
          ),
        )
      : h(
          "p",
          { class: "setup-text" },
          "This server has no rules for the repository.",
        ),
    h(
      "p",
      { class: "setup-note" },
      "To change a rule, edit .cardout.yaml and land it on the default branch. Editing rules here comes later.",
    ),
  );
}

export function registerSection({ api, toast, go, session }) {
  return section(
    "setup-register",
    "Register a repository",
    h(
      "p",
      { class: "setup-text" },
      session?.authEnabled
        ? "Import several of yours from GitHub at once, or add one by its git URL. A repository added by URL opens its setup."
        : "Add another repository to this server by its git URL. Its setup opens once it is registered.",
    ),
    addRepoButton({
      api,
      toast,
      onCreated: (repo) => go(settingsHash(repo.hash)),
      github: session?.authEnabled === true,
    }),
  );
}

// Where the server reads the repo from. forms: the repo's { source, token }
// forms, built once by the caller so a redraw keeps what is typed in them.
export function sourceSection(repo, { api, toast, forms, signIn = false }) {
  if (repo.readStatus === "no_url")
    return section(
      "setup-source",
      "Add repository URL",
      h(
        "p",
        { class: "setup-text" },
        "This repository was registered without its git URL, so the server cannot read its ",
        YAML(),
        " or check merges itself. Add the URL it is hosted at.",
      ),
      forms.source,
    );
  const href = safeHref(repo.url);
  const github = href !== null && new URL(href).hostname === "github.com";
  return section(
    "setup-source",
    "Source",
    h(
      "dl",
      { class: "fields setup-fields" },
      field(
        "URL",
        href
          ? h("a", { href, target: "_blank", rel: "noopener" }, repo.url)
          : h("code", {}, repo.url),
      ),
      field(
        "Default branch",
        repo.defaultBranch ? h("code", {}, repo.defaultBranch) : "Not read yet",
      ),
      field(
        "Read status",
        h(
          "span",
          { class: "read-line" },
          readBadge(repo),
          repo.lastReadAt && when(repo.lastReadAt),
        ),
      ),
      github &&
        field(
          "Access token",
          tokenLine(repo, { api, toast, form: forms.token }),
        ),
    ),
    repo.readStatus === "unreadable" &&
      h(
        "p",
        { class: "read-error", role: "status" },
        readError(repo),
        ". Rules and merge checks stay on the last good read until it can.",
      ),
    authNotice(repo, {
      next: settingsHash(repo.hash),
      signIn,
      onLink: () => linkSignIn({ api, toast, repo }),
    }),
    github && forms.token,
  );
}

const issuesText = (n) => `${n} issue${n === 1 ? "" : "s"}`;

// What an issue import did, as one line.
export function importedIssuesText({ imported, skipped }) {
  const skip = skipped > 0 ? `${issuesText(skipped)} already on a card` : "";
  if (imported.length === 0)
    return skip ? `Nothing new: ${skip}` : "No open issues to import";
  return `Imported ${issuesText(imported.length)}${skip ? `; skipped ${skip}` : ""}`;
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
  const status = h("p", { class: "setup-hint", role: "status" }, note);
  const action = session.user
    ? iconAction("button", {
        name: "tray",
        label: "Import issues",
        className: "icon-button-primary",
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
        label: "Sign in to import",
        className: "icon-button-primary",
        href: signInURL(settingsHash(repo.hash)),
      });
  return section(
    "setup-issues",
    "Import GitHub issues",
    h(
      "p",
      { class: "setup-text" },
      `File every open issue of ${repo.name} as an initial card linked to its issue: the title becomes the subject, the body the summary, and a bug label makes it a bug. Pull requests stay out, and an issue already on a card is skipped. Add acceptance criteria before you queue them.`,
    ),
    h("div", { class: "setup-actions" }, action, status),
  );
}

// The last read error as a sentence without its final period.
export const readError = (repo) =>
  sentence(
    repo.lastReadError ?? "the server could not read the repository",
  ).replace(/\.$/, "");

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
  // Returns the Remove button, where focus goes back after "Keep it".
  const idle = () => {
    const remove = repo.hasToken && smallAction("trash", "Remove", ask);
    show(
      h("span", {}, repo.hasToken ? "Set" : "Not set"),
      repo.hasToken
        ? smallAction("edit", "Replace", open)
        : smallAction("lock", "Add token", open),
      remove,
    );
    return remove;
  };
  function ask() {
    const keep = smallAction("close", "Keep it", () => idle().focus());
    const remove = smallAction(
      "trash",
      "Remove token",
      async () => {
        setBusy(remove, true);
        keep.disabled = true;
        try {
          await api.updateRepo(repo.hash, { token: null });
          toast("Removed the access token");
        } catch (err) {
          toast(sentence(err.message), "error");
          idle();
        }
      },
      "icon-button-danger",
    );
    show(
      h(
        "span",
        { class: "token-confirm" },
        "Remove the token? A private repository becomes unreadable.",
      ),
      remove,
      keep,
    );
    keep.focus();
  }
  idle();
  return line;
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

function details(repo, rows) {
  const total = rows.reduce((n, r) => n + r.count, 0);
  return section(
    "setup-repo",
    "Repository",
    h(
      "dl",
      { class: "fields setup-fields" },
      field("Name", repo.name),
      field("Key prefix", h("code", {}, `CO-${repo.hash}`)),
      field("Next card", h("code", {}, `CO-${repo.hash}-${repo.nextId}`)),
    ),
    h(
      "div",
      { class: "setup-counts" },
      h("p", { class: "setup-total" }, cardsText(total)),
      strip(rows, total),
      h(
        "ul",
        { class: "status-counts", "aria-label": "Cards per status" },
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
    h(
      "p",
      { class: "setup-note" },
      "Editing repo settings comes with service mode.",
    ),
  );
}

export function render(
  root,
  { api, route, go, toast, session, origin = location.origin },
) {
  let turn = 0;
  let type = [];
  let focus = null;
  // Built once: redraws re-attach it, so typed values and errors survive.
  const register = registerSection({ api, toast, go, session });
  // One pair per repo, rebuilt when its URL or token state changes, so a
  // saved token gets a fresh, closed form.
  const forms = new Map();
  // repo hash → the result line of its last issue import.
  const issueNotes = new Map();
  const formsFor = (repo) => {
    const kept = forms.get(repo.hash);
    if (kept?.url === repo.url && kept.hasToken === repo.hasToken) return kept;
    const made = {
      url: repo.url,
      hasToken: repo.hasToken,
      source: sourceForm({ api, toast, repo }),
      token: tokenForm({ api, toast, repo }),
    };
    forms.set(repo.hash, made);
    return made;
  };

  async function refresh(hash, button) {
    setBusy(button, true);
    button.textContent = "Refreshing";
    try {
      const repo = await api.refreshRepo(hash);
      if (repo.readStatus === "unreadable") toast(readError(repo), "error");
      else toast("Refreshed rules");
    } catch (err) {
      toast(sentence(err.message), "error");
    } finally {
      setBusy(button, false);
      button.textContent = "Refresh rules";
    }
  }

  async function draw() {
    const t = ++turn;
    const live = () => t === turn;
    const loaded = await loadOrShow(
      root,
      { toast, live, label: "Loading repo setup…" },
      async () => {
        const repos = await api.listRepos();
        if (repos.length === 0) return { repos };
        const hash = pickRepo(route.query, repos);
        const [cards, counts, rules] = await Promise.all([
          api.listCards({ repo: hash }),
          api.counts({ repo: hash }),
          api.rules({ repo: hash }),
        ]);
        return { repos, hash, cards, counts, rules };
      },
      draw,
    );
    if (!live() || !loaded) return;
    const { repos, hash, cards, counts, rules } = loaded;
    if (repos.length === 0) return go("#/board");
    const repo = repos.find((r) => r.hash === hash);

    const picked = exportCards(cards, type);
    const redraw = (next) => {
      focus = next;
      draw();
    };

    async function copy(line, code) {
      if (await copyText(line.text)) {
        toast(`Copied ${line.what}`);
        return;
      }
      getSelection().selectAllChildren(code);
      toast(
        "Copy blocked by the browser. The line is selected; copy it with your keyboard.",
      );
    }

    clear(root);
    root.append(
      h(
        "main",
        { class: "page setup-page" },
        h("h1", { class: "page-title" }, "Repo setup"),
        details(repo, statusRows(counts)),
        sourceSection(repo, {
          api,
          toast,
          forms: formsFor(repo),
          signIn: session?.authEnabled === true,
        }),
        rulesSection(rules, hash, {
          repo,
          onRefresh: (button) => refresh(hash, button),
        }),
        issuesSection(repo, {
          api,
          toast,
          session,
          note: issueNotes.get(hash) ?? "",
          onImported: (text) => issueNotes.set(hash, text),
        }),
        section(
          "setup-export",
          "Export cards",
          h(
            "p",
            { class: "setup-text" },
            `Download the cards of ${repo.name} as a CSV file, in board order, closed and blocked cards included.`,
          ),
          h(
            "div",
            { class: "setup-types" },
            chips(
              "Types to export",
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
              label: "Export CSV",
              className: "icon-button-primary",
              onClick: () => {
                downloadCSV(csvFilename(repo.name), toCSV(picked));
                toast(exportedText(picked.length));
              },
            }),
            h(
              "span",
              { class: "setup-hint" },
              `${cardsText(picked.length)} selected`,
            ),
          ),
        ),
        register,
        installSection(origin, copy),
        seoSection(origin, hash, rules, copy),
        h(
          "p",
          { class: "setup-note setup-demo" },
          "Demo data comes from ",
          h("code", {}, "cardout serve --demo"),
          ".",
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
