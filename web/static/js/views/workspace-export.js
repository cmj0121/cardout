// The workspace export: one button that saves the shown workspace as a cardout-board file,
// for its owners and admins, to import on another server.
import { downloadBlob } from "../lib/csv.js";
import { h, iconAction, setBusy } from "../lib/dom.js";
import { t } from "../lib/i18n.js";
import { sentence } from "./create.js";

// Whether the caller may export: an owner or admin (manage is manageData's answer), or
// anyone while sign-in is off, as the server then makes everyone the owner.
export const canExport = (session, manage) =>
  manage != null || session?.authEnabled !== true;

export function workspaceExportSection({ api, toast, save = downloadBlob }) {
  const button = iconAction("button", {
    name: "download",
    label: t("wsExport.button"),
    className: "icon-button-labelled",
    onClick: () => run(),
  });

  async function run() {
    setBusy(button, true);
    try {
      const { blob, filename } = await api.exportWorkspace();
      save(filename, blob);
      toast(t("wsExport.done", { file: filename }));
    } catch (err) {
      toast(t("wsExport.failed", { why: sentence(err.message) }), "error");
    } finally {
      setBusy(button, false);
    }
  }

  const node = h(
    "section",
    { class: "setup-section", "aria-labelledby": "setup-ws-export" },
    h(
      "h2",
      { class: "setup-title", id: "setup-ws-export" },
      t("wsExport.title"),
    ),
    h("p", { class: "setup-text" }, t("wsExport.text")),
    h("div", { class: "setup-actions" }, button),
  );
  return { node, run };
}
