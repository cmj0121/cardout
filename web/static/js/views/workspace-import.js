// The workspace import: a cardout-board file from another server, previewed by a dry run
// before anything is written, for the workspace's owners and admins.
import { clear, h, iconAction, setBusy } from "../lib/dom.js";
import { t, tn, withName } from "../lib/i18n.js";
import { isClosed } from "../lib/review.js";
import { sentence } from "./create.js";

// The largest file the server imports; a larger one goes through `cardout import`.
export const MAX_IMPORT_BYTES = 50 << 20;

export const confirmsImport = (slug, typed) => typed.trim() === slug;

// Whether a previewed file may be imported: nothing refuses it, and a repository already
// here is replaced only once replace is ticked and the workspace's slug typed.
export function canImport(preview, { replace, typed, slug }) {
  if (!preview || preview.refused.length > 0) return false;
  if (preview.replaced.length === 0) return true;
  return replace && confirmsImport(slug, typed);
}

const reposText = (n) => tn("wsImport.repos", n);
const cardsText = (n) => tn("setup.cards", n);

// Where a repository of the file reads from, and, unless it is approved, its state once
// imported; both are the file's and the server's text, never a link.
const repoDetail = (r) => [
  h("code", { class: "ws-import-url" }, r.url ?? t("repo.read.noUrl")),
  " ",
  isClosed(r) &&
    h("span", { class: "ws-import-review" }, t(`wsImport.review.${r.review}`)),
];

function repoList(title, repos, line) {
  if (repos.length === 0) return null;
  return [
    h("h3", { class: "ws-import-heading" }, title),
    h(
      "ul",
      { class: "delete-list" },
      repos.map((r) => h("li", {}, line(r), " ", repoDetail(r))),
    ),
  ];
}

// The preview of a dry run: what is added and replaced, and the workspace afterwards.
export function previewNode(p) {
  const empty = p.added.length === 0 && p.replaced.length === 0;
  return h(
    "div",
    { class: "ws-import-preview" },
    empty && h("p", { class: "setup-text" }, t("wsImport.empty")),
    repoList(t("wsImport.adds"), p.added, (r) =>
      t("wsImport.repo", {
        name: r.name,
        hash: r.hash,
        cards: cardsText(r.cards),
      }),
    ),
    repoList(t("wsImport.replaces"), p.replaced, (r) =>
      t("wsImport.replaceRepo", {
        name: r.name,
        hash: r.hash,
        cards: cardsText(r.cards),
        current: cardsText(r.currentCards),
      }),
    ),
    p.refused.length === 0 &&
      h(
        "p",
        { class: "setup-hint" },
        t("wsImport.after", {
          repos: reposText(p.repos),
          cards: cardsText(p.cards),
        }),
      ),
  );
}

// slug() → the shown workspace's slug; relinkHref(hash) → where a repository is re-linked.
export function workspaceImportSection({ api, toast, slug, relinkHref }) {
  let file = null;
  let preview = null;
  let refused = [];
  let turn = 0;

  const fileInput = h("input", {
    id: "ws-import-file",
    name: "file",
    type: "file",
    accept: ".json,application/json",
  });
  const replaceInput = h("input", {
    type: "checkbox",
    name: "replace",
    class: "ws-import-replace-input",
  });
  const confirmInput = h("input", {
    id: "ws-import-confirm",
    name: "confirm",
    type: "text",
    autocomplete: "off",
    spellcheck: "false",
    autocapitalize: "off",
    "aria-describedby": "ws-import-error",
  });
  const confirmLabel = h("span", { class: "field-label" });
  const status = h("div", { class: "ws-import-status", role: "status" });
  const error = h("div", {
    class: "form-error",
    id: "ws-import-error",
    role: "alert",
  });
  const result = h("div", { class: "ws-import-result", role: "status" });
  const replaceBlock = h(
    "div",
    { class: "ws-import-replace" },
    h("p", { class: "setup-text" }, t("wsImport.replaceWarn")),
    h(
      "label",
      { class: "routine-field" },
      replaceInput,
      h("span", {}, t("wsImport.replaceCheck")),
    ),
    h(
      "label",
      { class: "field", for: "ws-import-confirm" },
      confirmLabel,
      confirmInput,
    ),
  );
  const button = iconAction("button", {
    type: "submit",
    name: "add",
    label: t("wsImport.button"),
    className: "icon-button-labelled",
    disabled: true,
  });

  const nameSlug = () =>
    confirmLabel.replaceChildren(
      ...withName(t("wsImport.confirm"), h("code", {}, slug())),
    );
  const typed = () => confirmInput.value;
  const ready = () =>
    canImport(preview, {
      replace: replaceInput.checked,
      typed: typed(),
      slug: slug(),
    });

  function sync() {
    replaceBlock.hidden =
      !preview || preview.replaced.length === 0 || refused.length > 0;
    confirmInput.disabled = !replaceInput.checked;
    button.disabled = !ready();
  }

  function showRefused() {
    clear(error);
    if (refused.length === 0) return;
    error.append(
      h("p", {}, t("wsImport.refused")),
      h(
        "ul",
        { class: "delete-list" },
        refused.map((r) => h("li", {}, sentence(r))),
      ),
    );
  }

  function reset() {
    preview = null;
    refused = [];
    replaceInput.checked = false;
    confirmInput.value = "";
    clear(status);
    clear(error);
  }

  async function pick(picked) {
    const mine = ++turn;
    reset();
    clear(result);
    file = picked ?? null;
    nameSlug();
    if (!file) return sync();
    if (file.size > MAX_IMPORT_BYTES) {
      refused = [t("wsImport.tooLarge")];
      showRefused();
      return sync();
    }
    status.append(
      h(
        "p",
        { class: "setup-hint" },
        t("wsImport.checking", { file: file.name }),
      ),
    );
    sync();
    let p = null;
    let why = [];
    try {
      p = await api.importWorkspace(file, {
        dryRun: true,
        replace: true,
        confirm: slug(),
      });
    } catch (err) {
      why = [err.code === "too_large" ? t("wsImport.tooLarge") : err.message];
    }
    if (mine !== turn) return;
    preview = p;
    refused = p ? p.refused : why;
    clear(status);
    if (p) status.append(previewNode(p));
    showRefused();
    sync();
  }

  async function run() {
    if (!ready()) {
      if (preview?.replaced.length > 0 && replaceInput.checked) {
        error.textContent = t("wsImport.mismatch");
        confirmInput.focus();
      }
      return;
    }
    const replace = preview.replaced.length > 0;
    const mine = turn;
    setBusy(button, true);
    try {
      const out = await api.importWorkspace(file, {
        replace,
        confirm: replace ? typed().trim() : undefined,
      });
      const moved = [...out.added, ...out.replaced];
      const hashes = new Set(moved.map((r) => r.hash));
      const repos = await api.listRepos().catch(() => []);
      const relink = repos.filter(
        (r) => hashes.has(r.hash) && r.needsRelink === true,
      );
      // A file picked while this one was importing keeps its own preview.
      if (mine === turn) {
        file = null;
        fileInput.value = "";
        reset();
      }
      showResult(
        out,
        relink,
        moved.filter((r) => r.review === "pending"),
      );
      toast(
        t("wsImport.done", {
          repos: reposText(moved.length),
          cards: cardsText(moved.reduce((n, r) => n + r.cards, 0)),
        }),
      );
    } catch (err) {
      error.textContent = t("wsImport.failed", { why: sentence(err.message) });
      toast(t("wsImport.failed", { why: sentence(err.message) }), "error");
    } finally {
      setBusy(button, false);
      sync();
    }
  }

  function showResult(out, relink, waiting) {
    clear(result);
    result.append(
      h(
        "p",
        { class: "setup-text" },
        t("wsImport.result", {
          repos: reposText(out.repos),
          cards: cardsText(out.cards),
        }),
      ),
    );
    if (waiting.length > 0)
      result.append(
        h("p", { class: "setup-text" }, t("wsImport.waiting")),
        h(
          "ul",
          { class: "delete-list ws-import-waiting" },
          waiting.map((r) => h("li", {}, r.name)),
        ),
      );
    if (relink.length === 0) return;
    result.append(
      h("p", { class: "setup-text" }, t("wsImport.relink")),
      h(
        "ul",
        { class: "delete-list ws-import-relink" },
        relink.map((r) =>
          h("li", {}, h("a", { href: relinkHref(r.hash) }, r.name)),
        ),
      ),
    );
  }

  fileInput.addEventListener("change", () => pick(fileInput.files?.[0]));
  replaceInput.addEventListener("change", () => {
    if (!replaceInput.checked) confirmInput.value = "";
    clear(error);
    sync();
  });
  confirmInput.addEventListener("input", () => {
    clear(error);
    sync();
  });

  const form = h(
    "form",
    { class: "ws-import-form", novalidate: true },
    h(
      "label",
      { class: "field", for: "ws-import-file" },
      h("span", { class: "field-label" }, t("wsImport.file")),
      fileInput,
    ),
    status,
    error,
    replaceBlock,
    h("div", { class: "setup-actions" }, button),
  );
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    run();
  });

  const node = h(
    "section",
    { class: "setup-section", "aria-labelledby": "setup-ws-import" },
    h(
      "h2",
      { class: "setup-title", id: "setup-ws-import" },
      t("wsImport.title"),
    ),
    h("p", { class: "setup-text" }, t("wsImport.text")),
    form,
    result,
  );
  nameSlug();
  sync();
  return { node, pick, run };
}
