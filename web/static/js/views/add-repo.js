// "Add repository": one dialog, two tabs. From GitHub imports repositories the
// signed-in account can reach; Manual registers one by its git URL. Without
// GitHub sign-in the GitHub tab stays visible but disabled, with the reason.
import { clear, h, iconAction, modalFocus, tabbed } from "../lib/dom.js";
import { repoForm } from "./repo-form.js";
import { repoPicker } from "./repo-picker.js";
import { labelTable, t } from "../lib/i18n.js";

export const TABS = ["github", "manual"];

const TAB_LABEL = labelTable("addRepo.tab", TABS);

export const githubOffHint = () => t("addRepo.githubOff");

// The tab a dialog opens on: the one asked for if it can be used, else GitHub
// when sign-in is on, else Manual.
export function firstTab(github, wanted) {
  if (wanted === "manual" || (wanted === "github" && github)) return wanted;
  return github ? "github" : "manual";
}

// Builds the tabbed view. onCreated(repo) runs after a manual register;
// onImported(results) after a GitHub import; onClose closes the dialog.
// The picker loads only when its tab is first shown. review: what is added
// will wait for a CardOut admin's approval, which each tab says first.
export function addRepoView({
  api,
  toast,
  github = false,
  onCreated,
  onImported,
  onClose,
  tab,
  review = false,
}) {
  let picker = null;
  const ui = tabbed({
    name: "add-repo",
    label: t("addRepo.how"),
    tabs: TABS.map((name) => {
      const off = name === "github" && !github;
      return {
        id: name,
        label: TAB_LABEL[name],
        disabled: off,
        tab: off && { "aria-describedby": "add-repo-off" },
      };
    }),
    onSelect: (name) => {
      if (name === "github" && !picker) {
        picker = repoPicker({
          api,
          toast,
          onImported,
          onClose,
          titled: false,
          review,
        });
        panels.github.append(picker.form);
      }
    },
  });
  const tabs = Object.fromEntries(TABS.map((n, i) => [n, ui.buttons[i]]));
  const panels = Object.fromEntries(TABS.map((n, i) => [n, ui.panels[i]]));

  panels.manual.append(
    repoForm({ api, toast, onCreated, onCancel: onClose, review }),
  );

  // → the panel's first focusable control, for the caller to focus; null
  // for a tab that cannot be used.
  function select(name) {
    ui.select(name);
    if (ui.selected() !== name) return null;
    return name === "github"
      ? picker.form.querySelector?.("[name=filter]")
      : panels.manual.querySelector?.("[name=url]");
  }

  const el = h(
    "div",
    { class: "add-repo", "aria-labelledby": "add-repo-title" },
    h(
      "h2",
      { class: "dialog-title", id: "add-repo-title" },
      t("addRepo.title"),
    ),
    ui.tablist,
    !github &&
      h(
        "p",
        { class: "field-hint add-repo-off", id: "add-repo-off" },
        githubOffHint(),
      ),
    ui.panels,
  );
  select(firstTab(github, tab));
  return {
    el,
    tabs,
    panels,
    select,
    get current() {
      return ui.selected();
    },
    get picker() {
      return picker;
    },
  };
}

// Opens the shared <dialog id="dialog"> on the add-repo view. A manual
// register closes it before onCreated runs, since that usually navigates.
export function openAddRepo(ctx) {
  const opener = document.activeElement;
  const dialog = document.getElementById("dialog");
  const close = () => dialog.close();
  const view = addRepoView({
    ...ctx,
    onClose: close,
    onCreated: (repo) => {
      close();
      ctx.onCreated?.(repo);
    },
  });
  clear(dialog);
  dialog.append(view.el);
  modalFocus(dialog, { opener });
  dialog.showModal();
  view.select(view.current)?.focus();
  return view;
}

// The button that opens the dialog, for the empty board and the settings page;
// primary unless its page already has one.
export const addRepoButton = (ctx, { primary = true } = {}) =>
  iconAction("button", {
    name: "add",
    label: t("addRepo.title"),
    className: primary ? "icon-button-primary add-repo-open" : "add-repo-open",
    onClick: () => openAddRepo(ctx),
  });
