// "From GitHub": pick repositories the signed-in account can reach and import
// them in one request (PLAN D6). Rows are built once per repo and updated in
// place, so focus and typed filter text survive every change.
import { h, iconAction, loader, relabel, setBusy } from "../dom.js";
import { sentence } from "./create.js";

export const MAX_IMPORT = 50;

// Row ids for label/describedby; unique in the page whatever the repo names.
let rowIds = 0;

export const importLabel = (n) =>
  n === 0
    ? "Import repositories"
    : `Import ${n} ${n === 1 ? "repository" : "repositories"}`;

export function matches(repo, query) {
  const q = query.trim().toLowerCase();
  if (q === "") return true;
  return `${repo.fullName}\n${repo.description ?? ""}`
    .toLowerCase()
    .includes(q);
}

// What a row shows after an import, or for a repo already on the server.
export function rowNote(repo, result) {
  if (result?.status === "created") return { tone: "ok", text: "Imported" };
  if (result?.status === "linked")
    return { tone: "ok", text: "Now reads with your sign-in" };
  if (result?.status === "exists")
    return { tone: "muted", text: "Already on the board" };
  if (result?.status === "error")
    return { tone: "alarm", text: sentence(result.message ?? "import failed") };
  if (repo.imported) return { tone: "muted", text: "On the board" };
  return null;
}

// Selection state, kept apart from the DOM. api: githubRepos, importRepos.
export function createPicker(api) {
  const s = {
    repos: [],
    nextPage: 1,
    query: "",
    selected: new Set(),
    results: new Map(),
    loading: false,
    importing: false,
  };

  const byName = (name) => s.repos.find((r) => r.fullName === name);
  const settled = (name) => {
    const st = s.results.get(name)?.status;
    return st === "created" || st === "linked" || st === "exists";
  };
  const selectable = (repo) => !repo.imported && !settled(repo.fullName);
  const visible = () => s.repos.filter((r) => matches(r, s.query));
  const open = () => visible().filter(selectable);

  return {
    state: s,
    selectable,
    visible,
    // → "all" | "some" | "none" of the visible, selectable rows picked.
    allState() {
      const rows = open();
      const n = rows.filter((r) => s.selected.has(r.fullName)).length;
      if (n === 0) return "none";
      return n === rows.length ? "all" : "some";
    },
    async loadMore() {
      if (s.loading || s.nextPage == null) return;
      s.loading = true;
      try {
        const out = await api.githubRepos({ page: s.nextPage });
        const known = new Set(s.repos.map((r) => r.fullName));
        s.repos.push(...out.repos.filter((r) => !known.has(r.fullName)));
        s.nextPage = out.nextPage ?? null;
      } finally {
        s.loading = false;
      }
    },
    setQuery(q) {
      s.query = q;
    },
    toggle(name, on = !s.selected.has(name)) {
      const repo = byName(name);
      if (!repo || !selectable(repo)) return;
      if (on) s.selected.add(name);
      else s.selected.delete(name);
    },
    // Picks every visible row, or clears them when all are already picked.
    toggleAll() {
      const on = this.allState() !== "all";
      for (const r of open())
        if (on) s.selected.add(r.fullName);
        else s.selected.delete(r.fullName);
    },
    // In list order; the server takes at most MAX_IMPORT at once.
    picked: () =>
      s.repos.map((r) => r.fullName).filter((n) => s.selected.has(n)),
    // → the results; created, linked and exists rows leave the selection.
    async importSelected() {
      const names = this.picked();
      if (names.length === 0 || s.importing) return [];
      s.importing = true;
      try {
        const { results } = await api.importRepos(names);
        for (const r of results) {
          s.results.set(r.fullName, r);
          if (r.status !== "error") s.selected.delete(r.fullName);
        }
        return results;
      } finally {
        s.importing = false;
      }
    },
  };
}

export function summary(results) {
  const n = (st) => results.filter((r) => r.status === st).length;
  const parts = [];
  if (n("created"))
    parts.push(
      `Imported ${n("created")} ${n("created") === 1 ? "repository" : "repositories"}`,
    );
  if (n("linked"))
    parts.push(`${n("linked")} now read with your GitHub sign-in`);
  if (n("exists")) parts.push(`${n("exists")} already on the board`);
  if (n("error")) parts.push(`${n("error")} failed`);
  return parts.join(", ");
}

// Builds the picker form and loads the first page; ready settles once it is in.
// onImported(results) runs after each import. titled: false drops the heading,
// for a host that labels the picker itself (the add-repo dialog's tab).
export function repoPicker({ api, toast, onImported, onClose, titled = true }) {
  const picker = createPicker(api);
  const s = picker.state;
  const rows = new Map();

  const error = h("p", { class: "form-error", role: "alert" });
  const status = h("p", { class: "gh-status", role: "status" });
  // The first page's wait; later pages animate the Load more button instead.
  const loading = loader("Loading your repositories…");
  loading.setAttribute("hidden", "");
  const search = h("input", {
    type: "search",
    name: "filter",
    autocomplete: "off",
    spellcheck: "false",
    placeholder: "Filter by name or description",
    "aria-controls": "gh-list",
  });
  const all = h("input", { type: "checkbox", name: "all" });
  const allLabel = h("span", {}, "Select all shown");
  const list = h("ul", {
    class: "gh-list",
    id: "gh-list",
    "aria-label": "Your GitHub repositories",
  });
  const more = iconAction("button", {
    name: "down",
    label: "Load more",
    className: "gh-more",
    hidden: true,
  });
  const submit = iconAction("button", {
    type: "submit",
    name: "download",
    label: importLabel(0),
    className: "icon-button-primary",
    disabled: true,
  });

  function row(repo) {
    const id = `gh-row-${++rowIds}`;
    const box = h("input", {
      type: "checkbox",
      name: "repo",
      value: repo.fullName,
      id,
      "aria-describedby": `${id}-note`,
    });
    const note = h("span", { class: "gh-note", id: `${id}-note` });
    const el = h(
      "li",
      { class: "gh-row" },
      h(
        "label",
        { class: "gh-pick", for: id },
        box,
        h(
          "span",
          { class: "gh-text" },
          h(
            "span",
            { class: "gh-head" },
            h("span", { class: "gh-name" }, repo.fullName),
            repo.private && h("span", { class: "gh-private" }, "Private"),
          ),
          repo.description && h("span", { class: "gh-desc" }, repo.description),
        ),
        note,
      ),
    );
    box.addEventListener("change", () => {
      picker.toggle(repo.fullName, box.checked);
      sync();
    });
    return { el, box, note };
  }

  // Up and Down move between the rows' checkboxes; Space picks (native).
  list.addEventListener("keydown", (e) => {
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
    const boxes = picker
      .visible()
      .map((r) => rows.get(r.fullName).box)
      .filter((b) => !b.disabled);
    const at = boxes.indexOf(e.target);
    if (at === -1) return;
    const next = boxes[at + (e.key === "ArrowDown" ? 1 : -1)];
    if (!next) return;
    e.preventDefault();
    next.focus();
  });

  function sync() {
    for (const repo of s.repos) {
      if (!rows.has(repo.fullName)) {
        const r = row(repo);
        rows.set(repo.fullName, r);
        list.append(r.el);
      }
      const { el, box, note } = rows.get(repo.fullName);
      const result = s.results.get(repo.fullName);
      const shown = picker.visible().includes(repo);
      const open = picker.selectable(repo);
      if (shown) el.removeAttribute("hidden");
      else el.setAttribute("hidden", "");
      box.checked = !open || s.selected.has(repo.fullName);
      box.disabled = !open || s.importing;
      el.className = `gh-row${box.checked && open ? " is-picked" : ""}${open ? "" : " is-done"}`;
      const n = rowNote(repo, result);
      note.className = n ? `gh-note gh-note-${n.tone}` : "gh-note";
      note.textContent = n?.text ?? "";
    }
    const shown = picker.visible();
    const state = picker.allState();
    all.checked = state === "all";
    all.indeterminate = state === "some";
    all.disabled = s.importing || !shown.some(picker.selectable);
    allLabel.textContent = `Select all ${shown.length} shown`;
    const n = s.selected.size;
    relabel(submit, s.importing ? "Importing" : importLabel(n));
    setBusy(submit, s.importing);
    if (!s.importing) submit.disabled = n === 0 || n > MAX_IMPORT;
    const first = s.loading && s.repos.length === 0;
    if (s.nextPage == null || first) more.setAttribute("hidden", "");
    else more.removeAttribute("hidden");
    setBusy(more, s.loading);
    if (first) loading.removeAttribute("hidden");
    else loading.setAttribute("hidden", "");
    status.textContent = first
      ? ""
      : s.repos.length === 0
        ? "No repositories on this GitHub account."
        : shown.length === 0
          ? `No repository matches “${s.query.trim()}”.`
          : n > MAX_IMPORT
            ? `Pick at most ${MAX_IMPORT} at a time; ${n} are picked.`
            : "";
  }

  async function load() {
    error.textContent = "";
    const pending = picker.loadMore();
    sync();
    try {
      await pending;
    } catch (err) {
      error.textContent = sentence(err.message);
    }
    sync();
  }

  search.addEventListener("input", () => {
    picker.setQuery(search.value);
    sync();
  });
  all.addEventListener("change", () => {
    picker.toggleAll();
    sync();
  });
  more.addEventListener("click", load);

  const form = h(
    "form",
    {
      class: "gh-picker",
      novalidate: true,
      "aria-labelledby": titled ? "gh-title" : null,
      onSubmit: async (e) => {
        e.preventDefault();
        error.textContent = "";
        const pending = picker.importSelected();
        sync();
        try {
          const results = await pending;
          if (results.length === 0) return;
          const failed = results.some((r) => r.status === "error");
          toast(summary(results), failed ? "error" : "info");
          onImported?.(results);
        } catch (err) {
          error.textContent = sentence(err.message);
          toast(sentence(err.message), "error");
        }
        sync();
      },
    },
    titled &&
      h("h2", { class: "dialog-title", id: "gh-title" }, "Import from GitHub"),
    h(
      "p",
      { class: "field-hint gh-lead" },
      "Repositories your GitHub account can reach, most recently pushed first. Imports read with your sign-in, private ones included.",
    ),
    h(
      "div",
      { class: "gh-tools" },
      h(
        "label",
        { class: "gh-search" },
        h("span", { class: "visually-hidden" }, "Filter repositories"),
        search,
      ),
      h("label", { class: "gh-all" }, all, allLabel),
    ),
    list,
    loading,
    status,
    more,
    error,
    h(
      "div",
      { class: "dialog-actions" },
      iconAction("button", { name: "close", label: "Close", onClick: onClose }),
      submit,
    ),
  );
  return { form, picker, ready: load() };
}
