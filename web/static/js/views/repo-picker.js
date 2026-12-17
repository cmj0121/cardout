// "From GitHub": pick repositories the signed-in account can reach and import
// them in one request. Rows are built once per repo and updated in
// place, so focus and typed filter text survive every change.
import {
  errorLine,
  h,
  iconAction,
  loader,
  relabel,
  setBusy,
} from "../lib/dom.js";
import { sentence } from "./create.js";
import { reviewWarning } from "./repo-form.js";
import { t, tn } from "../lib/i18n.js";

export const MAX_IMPORT = 50;

// Row ids for label/describedby; unique in the page whatever the repo names.
let rowIds = 0;

export const importLabel = (n) =>
  n === 0 ? t("picker.import") : tn("picker.importN", n);

export function matches(repo, query) {
  const q = query.trim().toLowerCase();
  if (q === "") return true;
  return `${repo.fullName}\n${repo.description ?? ""}`
    .toLowerCase()
    .includes(q);
}

const waits = (result) =>
  result.status === "created" && result.repo?.review === "pending";

// What a row shows after an import, or for a repo already on the server.
export function rowNote(repo, result) {
  if (result && waits(result))
    return { tone: "muted", text: t("picker.note.waits") };
  if (result?.status === "created")
    return { tone: "ok", text: t("picker.note.created") };
  if (result?.status === "linked")
    return { tone: "ok", text: t("picker.note.linked") };
  if (result?.status === "exists")
    return { tone: "muted", text: t("picker.note.exists") };
  if (result?.status === "error")
    return {
      tone: "alarm",
      text: sentence(result.message ?? t("picker.note.failed")),
    };
  if (repo.imported) return { tone: "muted", text: t("picker.note.onBoard") };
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
  if (n("created")) parts.push(tn("picker.sum.created", n("created")));
  const waiting = results.filter(waits).length;
  if (waiting) parts.push(tn("picker.sum.waits", waiting));
  if (n("linked")) parts.push(tn("picker.sum.linked", n("linked")));
  if (n("exists")) parts.push(tn("picker.sum.exists", n("exists")));
  if (n("error")) parts.push(tn("picker.sum.error", n("error")));
  return parts.join(t("list.sep"));
}

// Builds the picker form and loads the first page; ready settles once it is in.
// onImported(results) runs after each import. titled: false drops the heading,
// for a host that labels the picker itself (the add-repo dialog's tab). review: the
// repositories will wait for a CardOut admin's approval, which the form says first.
export function repoPicker({
  api,
  toast,
  onImported,
  onClose,
  titled = true,
  review = false,
}) {
  const picker = createPicker(api);
  const s = picker.state;
  const rows = new Map();

  const error = errorLine();
  const status = h("p", { class: "gh-status", role: "status" });
  // The first page's wait; later pages animate the Load more button instead.
  const loading = loader(t("picker.loading"));
  loading.setAttribute("hidden", "");
  const search = h("input", {
    type: "search",
    name: "filter",
    autocomplete: "off",
    spellcheck: "false",
    placeholder: t("picker.filter"),
    "aria-controls": "gh-list",
  });
  const all = h("input", { type: "checkbox", name: "all" });
  const allLabel = h("span", {}, t("picker.all"));
  const list = h("ul", {
    class: "gh-list",
    id: "gh-list",
    "aria-label": t("picker.list"),
  });
  const more = iconAction("button", {
    name: "down",
    label: t("picker.more"),
    className: "gh-more",
    hidden: true,
  });
  const submit = iconAction("button", {
    type: "submit",
    name: "download",
    label: importLabel(0),
    className: "icon-button-primary",
    disabled: true,
    "aria-describedby": review ? "gh-review" : null,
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
            repo.private &&
              h("span", { class: "gh-private" }, t("picker.private")),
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
    allLabel.textContent = t("picker.allN", { n: shown.length });
    const n = s.selected.size;
    relabel(submit, s.importing ? t("picker.importing") : importLabel(n));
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
        ? t("picker.none")
        : shown.length === 0
          ? t("picker.noMatch", { query: s.query.trim() })
          : n > MAX_IMPORT
            ? t("picker.tooMany", { max: MAX_IMPORT, n })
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
      h("h2", { class: "dialog-title", id: "gh-title" }, t("picker.title")),
    h("p", { class: "field-hint gh-lead" }, t("picker.lead")),
    h(
      "div",
      { class: "gh-tools" },
      h(
        "label",
        { class: "gh-search" },
        h("span", { class: "visually-hidden" }, t("picker.filterLabel")),
        search,
      ),
      h("label", { class: "gh-all" }, all, allLabel),
    ),
    list,
    loading,
    status,
    more,
    review && reviewWarning("gh-review"),
    error,
    h(
      "div",
      { class: "dialog-actions" },
      iconAction("button", {
        name: "close",
        label: t("common.close"),
        onClick: onClose,
      }),
      submit,
    ),
  );
  return { form, picker, ready: load() };
}
