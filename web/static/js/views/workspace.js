// The workspace switcher in the navbar: shown only while the signed-in account
// belongs to more than one workspace. Picking one opens its board under
// #/w/<slug>, so the URL names the workspace.
import { h } from "../lib/dom.js";
import { scoped } from "../lib/router.js";
import { t } from "../lib/i18n.js";

// Two or more workspaces call for a switcher.
export const switches = (list) => (list?.length ?? 0) > 1;

// → { el, paint(list, current) }; list is listWorkspaces()'s answer.
export function workspaceSwitcher({ go }) {
  let sig = null;
  const select = h("select", {
    name: "workspace",
    onChange: (e) => go(scoped("#/board", e.target.value)),
  });
  const el = h(
    "label",
    { class: "repo-picker workspace-picker", hidden: true },
    h("span", { class: "visually-hidden" }, t("workspace.label")),
    select,
  );
  return {
    el,
    paint(list, current) {
      const shown = switches(list) ? list : [];
      const next = JSON.stringify(shown.map((w) => [w.slug, w.name]));
      if (next !== sig) {
        sig = next;
        select.replaceChildren(
          ...shown.map((w) => h("option", { value: w.slug }, w.name)),
        );
      }
      shown.forEach(
        (w, i) => (select.children[i].selected = w.slug === current),
      );
      el.hidden = shown.length === 0;
    },
  };
}
