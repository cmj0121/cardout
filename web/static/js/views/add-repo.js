// "Add repository": one dialog, two tabs. From GitHub imports repositories the
// signed-in account can reach; Manual registers one by its git URL. Without
// GitHub sign-in the GitHub tab stays visible but disabled, with the reason.
import { clear, h, iconAction, modalFocus } from "../dom.js";
import { repoForm } from "./repo-form.js";
import { repoPicker } from "./repo-picker.js";
import { labelTable, t } from "../i18n.js";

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
// The picker loads only when its tab is first shown.
export function addRepoView({
  api,
  toast,
  github = false,
  onCreated,
  onImported,
  onClose,
  tab,
}) {
  const tabs = {};
  const panels = {};
  let picker = null;
  let current = null;

  for (const name of TABS) {
    const off = name === "github" && !github;
    tabs[name] = h(
      "button",
      {
        type: "button",
        role: "tab",
        class: "add-repo-tab",
        id: `add-repo-tab-${name}`,
        "aria-controls": `add-repo-panel-${name}`,
        "aria-selected": "false",
        "aria-disabled": off ? "true" : null,
        "aria-describedby": off ? "add-repo-off" : null,
        tabindex: "-1",
        onClick: () => select(name),
      },
      TAB_LABEL[name],
    );
    panels[name] = h("div", {
      role: "tabpanel",
      class: "add-repo-panel",
      id: `add-repo-panel-${name}`,
      "aria-labelledby": `add-repo-tab-${name}`,
      hidden: true,
    });
  }

  panels.manual.append(repoForm({ api, toast, onCreated, onCancel: onClose }));

  const usable = (name) => name === "manual" || github;

  // → the panel's first focusable control, for the caller to focus.
  function select(name) {
    if (!usable(name)) return null;
    current = name;
    for (const n of TABS) {
      const on = n === name;
      tabs[n].setAttribute("aria-selected", String(on));
      tabs[n].setAttribute("tabindex", on ? "0" : "-1");
      if (on) panels[n].removeAttribute("hidden");
      else panels[n].setAttribute("hidden", "");
    }
    if (name === "github" && !picker) {
      picker = repoPicker({ api, toast, onImported, onClose, titled: false });
      panels.github.append(picker.form);
    }
    return name === "github"
      ? picker.form.querySelector?.("[name=filter]")
      : panels.manual.querySelector?.("[name=url]");
  }

  // Left and Right (Home, End) move between the usable tabs and show them.
  const list = h(
    "div",
    {
      role: "tablist",
      class: "add-repo-tabs",
      "aria-label": t("addRepo.how"),
      onKeydown: (e) => {
        const order = TABS.filter(usable);
        const at = order.indexOf(current);
        const next = {
          ArrowRight: order[(at + 1) % order.length],
          ArrowLeft: order[(at - 1 + order.length) % order.length],
          Home: order[0],
          End: order.at(-1),
        }[e.key];
        if (!next) return;
        e.preventDefault();
        select(next);
        tabs[next].focus();
      },
    },
    TABS.map((n) => tabs[n]),
  );

  const el = h(
    "div",
    { class: "add-repo", "aria-labelledby": "add-repo-title" },
    h(
      "h2",
      { class: "dialog-title", id: "add-repo-title" },
      t("addRepo.title"),
    ),
    list,
    !github &&
      h(
        "p",
        { class: "field-hint add-repo-off", id: "add-repo-off" },
        githubOffHint(),
      ),
    TABS.map((n) => panels[n]),
  );
  select(firstTab(github, tab));
  return {
    el,
    tabs,
    panels,
    select,
    get current() {
      return current;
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

// The button that opens the dialog, for the empty board and the settings page.
export const addRepoButton = (ctx) =>
  iconAction("button", {
    name: "add",
    label: t("addRepo.title"),
    className: "icon-button-primary add-repo-open",
    onClick: () => openAddRepo(ctx),
  });
