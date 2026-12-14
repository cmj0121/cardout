// The GitHub App of the workspace shown, for its owners and admins: whether an installation
// is linked, the steps that fix it when it cannot be or is not yet, and the button that
// installs the App and links it. GitHub sends the browser back to the Members tab with the
// installation and the one-time state; load() links them.
import { h, iconAction, setBusy } from "../lib/dom.js";
import { t } from "../lib/i18n.js";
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

// What the status line says for { configured, installation, clientId, appClientId,
// signInClientId }; null reads as not configured.
export function appStatus(s) {
  if (!s?.configured) return t("app.off");
  if (s.clientId === "mismatch")
    return t("app.mismatch", { app: s.appClientId, signIn: s.signInClientId });
  if (!s.installation) return t("app.none");
  return t("app.linked", { account: s.installation.account });
}

// The steps that fix the App's state, in order: sign-in on another client ID first, then a
// workspace with no installation linked; none when nothing needs fixing.
export function appSteps(s) {
  if (!s?.configured) return [];
  if (s.clientId === "mismatch")
    return [1, 2, 3, 4].map((n) => t(`app.fix.client.${n}`));
  if (!s.installation) return [1, 2, 3, 4].map((n) => t(`app.fix.link.${n}`));
  return [];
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
  const steps = h("ol", { class: "setup-steps", hidden: true });
  const button = iconAction("button", {
    name: "add",
    label: t("app.install"),
    className: "icon-button-labelled",
    disabled: true,
  });
  button.addEventListener("click", install);
  const node = h(
    "section",
    { class: "setup-section", "aria-labelledby": "setup-app" },
    h("h2", { class: "setup-title", id: "setup-app" }, t("app.title")),
    h("p", { class: "setup-text" }, t("app.text")),
    status,
    steps,
    h("div", { class: "setup-actions" }, button),
  );

  function show(s) {
    status.textContent = appStatus(s);
    const fix = appSteps(s);
    steps.replaceChildren(...fix.map((text) => h("li", {}, text)));
    steps.hidden = fix.length === 0;
    button.disabled = !s?.configured || s.clientId === "mismatch";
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
