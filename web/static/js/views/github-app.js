// The GitHub App of the workspace shown, for its owners and admins: whether an installation
// is linked, and the button that installs the App and links it. GitHub sends the browser back
// to the Members tab with the installation and the one-time state; load() links them.
import { h, iconAction, setBusy } from "../dom.js";
import { t } from "../i18n.js";
import { sentence } from "./create.js";

// The install the App sent back in the Members tab's query, { installationId, state }, or
// null without a well-formed one.
export function pendingLink(query) {
  const id = Number(query?.get("installation_id"));
  const state = query?.get("state") ?? "";
  if (!Number.isSafeInteger(id) || id <= 0 || !/^[0-9a-f]{64}$/.test(state))
    return null;
  return { installationId: id, state };
}

// What the status line says for { configured, installation }; null reads as not configured.
export function appStatus(s) {
  if (!s?.configured) return t("app.off");
  if (!s.installation) return t("app.none");
  return t("app.linked", { account: s.installation.account });
}

// appSection({ api, toast, navigate, clear }): navigate(url) opens the App's install page;
// clear() drops the install from the URL once load() has used it.
export function appSection({
  api,
  toast,
  navigate = (url) => globalThis.location.assign(url),
  clear = () => {},
}) {
  const status = h("p", { class: "setup-text", "aria-live": "polite" });
  const button = iconAction("button", {
    name: "add",
    label: t("app.install"),
    className: "icon-button-primary icon-button-labelled",
    disabled: true,
  });
  button.addEventListener("click", install);
  const node = h(
    "section",
    { class: "setup-section", "aria-labelledby": "setup-app" },
    h("h2", { class: "setup-title", id: "setup-app" }, t("app.title")),
    h("p", { class: "setup-text" }, t("app.text")),
    status,
    h("div", { class: "setup-actions" }, button),
  );

  function show(s) {
    status.textContent = appStatus(s);
    button.disabled = !s?.configured;
  }

  async function install() {
    setBusy(button, true);
    try {
      const { url } = await api.startInstallation();
      navigate(url);
    } catch (err) {
      toast(sentence(err.message), "error");
      setBusy(button, false);
    }
  }

  async function load(query) {
    const error = query?.get("appError");
    const link = pendingLink(query);
    if (error || link) clear();
    if (error)
      toast(
        t(error === "requested" ? "app.requested" : "app.expired"),
        "error",
      );
    if (link) {
      try {
        const linked = await api.linkInstallation(link);
        toast(t("app.done", { account: linked.account }));
      } catch (err) {
        toast(sentence(err.message), "error");
      }
    }
    try {
      show(await api.installation());
    } catch {
      show(null);
    }
  }

  return { node, load };
}
