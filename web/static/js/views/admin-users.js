// The CardOut admin's Users tab (#/admin/users). It lists everyone who has signed in, a page
// at a time, searched and filtered by state. Each row shows the user's sessions, agent tokens
// and whether they are deactivated, and opens to their workspaces and the repositories that
// borrow their sign-in. Deactivate, reactivate and sign out everywhere each ask first in the
// shared dialog. Before deactivating, the dialog names the repositories that lose their token
// and the workspaces left without an active owner.
import { avatarFace } from "../lib/auth.js";
import {
  avatar,
  errorLine,
  fieldFor,
  h,
  iconAction,
  modalFocus,
  setBusy,
} from "../lib/dom.js";
import { formatDate, t, tn } from "../lib/i18n.js";
import {
  PAGE,
  SEARCH_MS,
  facts,
  fill,
  filters,
  offsetPage,
  searchBox,
  section,
} from "./admin.js";
import { pagedList } from "./audit.js";
import { sentence } from "./create.js";

// The states the filter offers; "" is everyone.
const STATES = ["active", "deactivated"];

// A sign-in time, or the line for one from before the server kept them.
export const signInText = (at) =>
  at ? formatDate(at) : t("admin.users.beforeUpgrade");

// Who deactivated the user and when, or null for an active one.
export function deactivatedText(user) {
  if (!user.deactivatedAt) return null;
  const at = formatDate(user.deactivatedAt);
  return user.deactivatedBy
    ? t("admin.users.deactivatedBy", { by: user.deactivatedBy, at })
    : t("admin.users.deactivatedAt", { at });
}

// What the row offers: nothing for an account from before user ids, else sign out
// everywhere while active, and deactivate (never to a protected user) or reactivate.
export function userActions(user) {
  if (!user.userId) return [];
  if (user.deactivatedAt) return ["reactivate"];
  return user.protected ? ["signout"] : ["signout", "deactivate"];
}

// What deactivating loses, from GET /admin/users/:id: the repositories that read with the
// user's sign-in and the workspaces nobody active would own.
export const losses = (detail) => ({
  repos: detail.borrowing ?? [],
  ownerless: (detail.workspaces ?? []).filter((w) => w.soleOwner),
});

const repoText = (r) =>
  t("admin.users.repoIn", { name: r.name, workspace: r.workspace });

const wsText = (w) =>
  w.name && w.name.toLowerCase() !== w.slug
    ? `${w.name} (${w.slug})`
    : w.name || w.slug;

// A titled list in the deactivate question or a user's detail; tone "alarm" edges a loss.
const group = (title, items, { tone, note } = {}) =>
  h(
    "div",
    { class: tone ? `admin-group admin-group-${tone}` : "admin-group" },
    h("h3", { class: "admin-group-title" }, title),
    h(
      "ul",
      { class: "admin-group-list" },
      items.map((text) => h("li", {}, text)),
    ),
    note && h("p", { class: "admin-group-note" }, note),
  );

// The deactivate question's body for detail.
export function lossNodes(detail) {
  const { repos, ownerless } = losses(detail);
  if (detail.protected)
    return [
      h("p", { class: "admin-confirm-text" }, t("admin.users.protected")),
    ];
  return [
    h(
      "p",
      { class: "admin-confirm-text" },
      t("admin.users.deactivateText", { login: detail.login }),
    ),
    repos.length
      ? group(t("admin.users.losesToken"), repos.map(repoText), {
          tone: "alarm",
          note: t("admin.users.rateLimit"),
        })
      : h("p", { class: "admin-confirm-text" }, t("admin.users.noBorrowing")),
    ownerless.length > 0 &&
      group(t("admin.users.ownerless"), ownerless.map(wsText), {
        tone: "alarm",
        note: t("admin.users.ownerlessNote"),
      }),
  ];
}

// A user's detail under their row: their workspaces with their role, and the repositories
// reading with their sign-in.
export function detailNodes(detail) {
  const workspaces = detail.workspaces ?? [];
  const repos = detail.borrowing ?? [];
  return [
    workspaces.length
      ? group(
          t("admin.users.workspaces"),
          workspaces.map((w) =>
            t(w.soleOwner ? "admin.users.wsSole" : "admin.users.wsRole", {
              workspace: wsText(w),
              role: t(`members.role.${w.role}`),
            }),
          ),
        )
      : h("p", { class: "admin-meta" }, t("admin.users.noWorkspace")),
    repos.length
      ? group(t("admin.users.borrowing"), repos.map(repoText))
      : h("p", { class: "admin-meta" }, t("admin.users.noBorrowing")),
  ];
}

const ACTIONS = {
  deactivate: { icon: "lock", danger: true },
  reactivate: { icon: "unblock" },
  signout: { icon: "signout" },
};

// Everyone who has signed in, searched and filtered by state; query is the URL's, whose q
// and state start the filters. me is the signed-in admin's login; onChanged() runs after a
// deactivation, reactivation or sign-out.
export function usersSection({
  api,
  toast,
  me = null,
  query = new URLSearchParams(),
  delay = SEARCH_MS,
  dialog = () => document.getElementById("dialog"),
  onChanged = () => {},
}) {
  const search = searchBox("admin-user-q", () => paged.load(), delay);
  search.input.value = query.get("q") ?? "";
  const state = h(
    "select",
    { id: "admin-user-state", name: "state" },
    h("option", { value: "" }, t("admin.users.anyState")),
    STATES.map((s) => h("option", { value: s }, t(`admin.users.state.${s}`))),
  );
  state.value = STATES.includes(query.get("state")) ? query.get("state") : "";
  state.addEventListener("change", () => paged.load());

  const paged = pagedList({
    read: offsetPage(
      (offset) =>
        api.adminUsers({
          q: search.value(),
          state: state.value,
          limit: PAGE,
          offset,
        }),
      "users",
    ),
    row,
    empty: () =>
      t(
        search.value() || state.value
          ? "admin.users.noMatch"
          : "admin.users.empty",
      ),
    listClass: "admin-list",
    toast,
  });
  const list = paged.nodes[0];

  function row(user) {
    const id = user.userId;
    const login = user.login;
    const known = Boolean(id);
    const off = Boolean(user.deactivatedAt);
    // An account from before user ids has no detail to read, so no region for one.
    const detailId = known ? `admin-user-detail-${id}` : null;
    const detail =
      known &&
      h("div", {
        class: "admin-user-detail",
        id: detailId,
        role: "region",
        "aria-label": t("admin.users.detailOf", { login }),
        hidden: true,
      });
    let read = false;
    const toggle =
      known &&
      iconAction("button", {
        name: "chevron",
        label: t("admin.users.details", { login }),
        className: "admin-user-toggle",
        "aria-expanded": "false",
        "aria-controls": detailId,
        onClick: () => {
          const open = toggle.getAttribute("aria-expanded") !== "true";
          toggle.setAttribute("aria-expanded", String(open));
          if (!open) return detail.setAttribute("hidden", "");
          detail.removeAttribute("hidden");
          if (read) return;
          read = true;
          fill(detail, () => api.adminUser(id), detailNodes);
        },
      });
    const buttons = userActions(user).map((action) => {
      const b = iconAction("button", {
        name: ACTIONS[action].icon,
        label: t(`admin.users.${action}`, { login }),
        className: ACTIONS[action].danger ? "admin-user-danger" : "",
        dataset: { action },
        onClick: () => ask(action, user, b),
      });
      return b;
    });
    const name = user.name && user.name !== login ? user.name : null;
    return h(
      "li",
      {
        class: off
          ? "admin-row admin-user admin-user-off"
          : "admin-row admin-user",
        dataset: known ? { user: String(id) } : null,
      },
      avatar(avatarFace(login || "?"), user.avatarUrl || ""),
      h(
        "div",
        { class: "admin-main" },
        h("strong", { class: "admin-name" }, login),
        name && h("span", { class: "admin-meta" }, name),
        known
          ? facts([
              [t("admin.users.firstSignIn"), signInText(user.firstSignInAt)],
              [t("admin.users.lastSignIn"), signInText(user.lastSignInAt)],
              [t("admin.users.sessions"), String(user.sessions ?? 0)],
              [t("admin.users.agentTokens"), String(user.agentTokens ?? 0)],
            ])
          : h("p", { class: "admin-meta" }, t("admin.users.unidentifiedText")),
        !known &&
          h("p", { class: "admin-flag" }, t("admin.users.unidentified")),
        off && h("p", { class: "admin-flag" }, deactivatedText(user)),
        known &&
          user.protected &&
          h("p", { class: "admin-meta" }, t("admin.users.protected")),
      ),
      (toggle || buttons.length > 0) &&
        h("div", { class: "admin-controls" }, toggle, buttons),
      detail,
    );
  }

  // After a change the list is read again, then the dialog closes: focus goes back to the
  // user's row when it is still listed, else to the search box.
  const back = (id) => () =>
    list.querySelector(`[data-user="${id}"] .admin-controls button`) ??
    search.input;

  async function changed() {
    onChanged();
    await paged.load();
  }

  // Asks before action on user in the shared dialog; opener gets focus back.
  function ask(action, user, opener) {
    const login = user.login;
    const self = me != null && login === me;
    const runs = {
      deactivate: async () => {
        await api.deactivateUser(user.userId);
        toast(t("admin.users.deactivated", { login }));
      },
      reactivate: async () => {
        await api.reactivateUser(user.userId);
        toast(t("admin.users.reactivated", { login }));
      },
      signout: async () => {
        const out = await api.signOutUser(user.userId);
        toast(tn("admin.users.signedOut", out.ended ?? 0, { login }));
      },
    };
    const c = confirmDialog(dialog(), {
      title: t(`admin.users.${action}.title`, { login }),
      action: t(`admin.users.${action}`, { login }),
      icon: ACTIONS[action].icon,
      danger: ACTIONS[action].danger,
      opener,
      fallback: back(user.userId),
      toast,
      run: async () => {
        await runs[action]();
        await changed();
      },
    });
    if (action === "reactivate")
      c.slot.append(
        h(
          "p",
          { class: "admin-confirm-text" },
          t("admin.users.reactivateText", { login }),
        ),
      );
    if (action === "signout")
      c.slot.append(
        h(
          "p",
          { class: "admin-confirm-text" },
          tn("admin.users.signoutText", user.sessions ?? 0, { login }),
        ),
        self &&
          h(
            "p",
            { class: "admin-confirm-text admin-flag" },
            t("admin.users.signoutSelf"),
          ),
      );
    if (action === "deactivate") {
      c.submit.disabled = true;
      fill(
        c.slot,
        () => api.adminUser(user.userId),
        (detail) => {
          if (detail.protected) c.submit.remove();
          else c.submit.disabled = false;
          return lossNodes(detail);
        },
      );
    }
  }

  const node = section(
    "admin-users",
    t("admin.users.title"),
    filters(
      t("admin.users.filters"),
      search,
      fieldFor("admin-user-state", t("admin.users.state"), state),
    ),
    ...paged.nodes,
  );
  return { node, load: paged.load, stop: search.stop };
}

// Opens a question in dialog: title, a body slot the caller fills, an error line and Cancel
// beside the action. run() does it; the dialog closes when it is done, or shows why it was
// refused and stays. A question that left the screen meanwhile is not touched: its refusal
// goes to toast instead. With `arm`, the action works only that many milliseconds after the
// question opened: until then it is aria-disabled, stays in the tab order, and a line it is
// described by says so, then that it is ready. A held key and the second click of a double click never press a button here.
// → { slot, submit }.
export function confirmDialog(
  dialog,
  {
    title,
    action,
    icon,
    danger = false,
    run,
    opener,
    fallback,
    toast,
    arm = 0,
  },
) {
  const slot = h("div", {
    class: "admin-confirm-body",
    id: "admin-confirm-body",
  });
  const error = errorLine("admin-confirm-error");
  const cancel = iconAction("button", {
    name: "close",
    label: t("common.cancel"),
    onClick: () => dialog.close(),
  });
  // While run() is in flight the question stays: Cancel is disabled and Escape refused.
  let busy = false;
  const hold = (e) => {
    if (busy) e.preventDefault();
  };
  dialog.addEventListener("cancel", hold);
  dialog.addEventListener(
    "close",
    () => dialog.removeEventListener("cancel", hold),
    { once: true },
  );
  // Whether this question is still the one on screen: a browser may close the dialog anyway,
  // and another question may have taken its place.
  const shown = () => dialog.open && form.parentElement === dialog;
  const submit = iconAction("button", {
    type: "submit",
    name: icon,
    label: action,
    className: danger
      ? "icon-button-danger icon-button-labelled"
      : "icon-button-primary icon-button-labelled",
    onClick: (e) => {
      if (e.detail > 1 || !armed) e.preventDefault();
    },
  });
  let armed = arm <= 0;
  const wait =
    !armed &&
    h(
      "p",
      { class: "field-hint", id: "admin-confirm-wait", role: "status" },
      t("admin.confirm.wait"),
    );
  if (wait) {
    submit.setAttribute("aria-disabled", "true");
    submit.setAttribute("aria-describedby", wait.id);
    setTimeout(() => {
      armed = true;
      submit.removeAttribute("aria-disabled");
      wait.textContent = t("admin.confirm.ready");
      wait.classList.add("visually-hidden");
    }, arm);
  }
  const form = h(
    "form",
    {
      class: "card-action admin-confirm",
      "aria-labelledby": "admin-confirm-title",
      "aria-describedby": "admin-confirm-body",
      novalidate: true,
      onKeydown: (e) => {
        if (e.repeat && (e.key === "Enter" || e.key === " "))
          e.preventDefault();
      },
      onSubmit: async (e) => {
        e.preventDefault();
        if (!armed || submit.disabled || !submit.isConnected) return;
        error.textContent = "";
        busy = true;
        setBusy(submit, true);
        cancel.disabled = true;
        try {
          await run();
          if (shown()) dialog.close();
        } catch (err) {
          if (shown()) error.textContent = sentence(err.message);
          else toast(sentence(err.message), "error");
        } finally {
          busy = false;
          setBusy(submit, false);
          cancel.disabled = false;
          // Disabled while it ran, the action lost focus to the page.
          if (shown()) cancel.focus();
        }
      },
    },
    h("h2", { class: "dialog-title", id: "admin-confirm-title" }, title),
    slot,
    error,
    wait,
    h("div", { class: "dialog-actions" }, cancel, submit),
  );
  dialog.replaceChildren(form);
  modalFocus(dialog, { opener, fallback });
  dialog.showModal();
  cancel.focus();
  return { slot, submit };
}
