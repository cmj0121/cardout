// The workspace's members and their repository grants, for its owners and admins: invite a
// GitHub account, change a role, remove a member, and choose what each member or viewer
// reaches. Each section is built once and redrawn by update(), so a typed invite survives.
import { h, iconAction, setBusy } from "../lib/dom.js";
import { t } from "../lib/i18n.js";
import { moreActions } from "./board.js";
import { sentence } from "./create.js";

export const ROLES = ["owner", "admin", "member", "viewer"];

// Owners and admins manage members and grants; members and viewers never see them.
export const canManage = (role) => role === "owner" || role === "admin";

// Members and viewers reach only what is granted; owners and admins reach every repository.
export const needsGrant = (role) => role === "member" || role === "viewer";

export const ownerCount = (members) =>
  members.filter((m) => m.role === "owner").length;

// Why `member`'s role or removal is locked for a caller of role `by`: "lastOwner" for the
// workspace's only owner, "ownerByAdmin" for an owner an admin may not change, else null.
export function memberLock(member, members, by) {
  if (member.role !== "owner") return null;
  if (by !== "owner") return "ownerByAdmin";
  return ownerCount(members) === 1 ? "lastOwner" : null;
}

// The roles a caller of role `by` may give: an admin cannot make an owner.
export const givableRoles = (by) =>
  by === "owner" ? ROLES : ROLES.filter((r) => r !== "owner");

// What the invite sends for the typed login (a leading @ is dropped); throws for an empty one.
export function inviteInput(login, role) {
  const name = String(login ?? "")
    .trim()
    .replace(/^@/, "");
  if (name === "") throw new Error(t("members.loginRequired"));
  return { login: name, role };
}

// The grant `subject` holds on `repo`: "read", "write" or "" for none.
export function grantOf(grants, subject, repo) {
  const g = grants.find(
    (x) =>
      (x.subjectKind ?? "member") === "member" &&
      x.subject === subject &&
      x.repo === repo,
  );
  return g?.access ?? "";
}

const roleOptions = (roles, current) =>
  roles.map((r) =>
    h("option", { value: r, selected: r === current }, t(`members.role.${r}`)),
  );

const sameLogin = (a, b) =>
  Boolean(a) && Boolean(b) && a.toLowerCase() === b.toLowerCase();

// membersSection({ api, toast, keepFocus }): keepFocus(selector) names the control to focus
// once the redraw a write causes is on screen; keepFocus(null) drops it when the write fails. update({ members, role, me }) draws the list
// for a caller of `role`, whose GitHub login is `me`.
export function membersSection({ api, toast, keepFocus = () => {} }) {
  let by = "member";
  const list = h("ul", { class: "member-list", "aria-live": "polite" });
  const error = h("p", {
    class: "form-error",
    id: "member-invite-error",
    role: "alert",
  });
  const login = h("input", {
    id: "member-login",
    name: "login",
    type: "text",
    autocomplete: "off",
    autocapitalize: "off",
    spellcheck: "false",
    maxlength: "39",
    "aria-describedby": "member-invite-error",
  });
  const role = h("select", { id: "member-invite-role", name: "role" });
  const button = iconAction("button", {
    type: "submit",
    name: "add",
    label: t("members.invite"),
    className: "icon-button-primary icon-button-labelled",
  });
  const label = (id, text, control) =>
    h(
      "label",
      { class: "field", for: id },
      h("span", { class: "field-label" }, text),
      control,
    );
  const form = h(
    "form",
    { class: "member-form", novalidate: true },
    h(
      "div",
      { class: "member-form-fields" },
      label("member-login", t("members.login"), login),
      label("member-invite-role", t("members.role"), role),
    ),
    h("p", { class: "field-hint" }, t("members.inviteHint")),
    error,
    h("div", { class: "setup-actions" }, button),
  );
  login.addEventListener("input", () => {
    error.textContent = "";
    login.removeAttribute("aria-invalid");
  });
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    error.textContent = "";
    let body;
    try {
      body = inviteInput(login.value, role.value || "member");
    } catch (err) {
      error.textContent = err.message;
      login.setAttribute("aria-invalid", "true");
      login.focus();
      return;
    }
    setBusy(button, true);
    try {
      keepFocus("#member-login");
      const added = await api.addMember(body);
      login.value = "";
      toast(
        t("members.added", {
          login: added?.login ?? body.login,
          role: t(`members.role.${added?.role ?? body.role}`),
        }),
      );
    } catch (err) {
      keepFocus(null);
      error.textContent = sentence(err.message);
      login.setAttribute("aria-invalid", "true");
    } finally {
      setBusy(button, false);
    }
  });

  async function changeRole(member, select) {
    const next = select.value;
    if (next === member.role) return;
    setBusy(select, true);
    try {
      keepFocus(`#member-role-${member.userId}`);
      await api.setMemberRole(member.userId, next);
      toast(
        t("members.changed", {
          login: member.login,
          role: t(`members.role.${next}`),
        }),
      );
    } catch (err) {
      keepFocus(null);
      select.value = member.role;
      toast(sentence(err.message), "error");
    } finally {
      setBusy(select, false);
    }
  }

  // Remove, picked from the row's More menu, asks once in the row: Remove
  // again to confirm, Keep to go back to the menu.
  function askRemove(member, actions, more) {
    const back = () => {
      actions.replaceChildren(more.el);
      more.button.focus();
    };
    const keep = iconAction("button", {
      name: "close",
      label: t("members.keep"),
      onClick: back,
    });
    const confirm = iconAction("button", {
      name: "trash",
      label: t("members.removeConfirm", { login: member.login }),
      className: "icon-button-danger",
      onClick: async () => {
        setBusy(confirm, true);
        keep.disabled = true;
        try {
          keepFocus("#member-login");
          await api.removeMember(member.userId);
          toast(t("members.removed", { login: member.login }));
        } catch (err) {
          keepFocus(null);
          toast(sentence(err.message), "error");
          back();
        }
      },
    });
    actions.replaceChildren(
      h("span", { class: "member-confirm" }, t("members.ask")),
      confirm,
      keep,
    );
    keep.focus();
  }

  function row(member, members, me) {
    const id = member.userId;
    const lock = memberLock(member, members, by);
    const hintId = `member-hint-${id}`;
    const roles = lock ? ROLES : givableRoles(by);
    const select = h(
      "select",
      {
        id: `member-role-${id}`,
        name: "role",
        "aria-label": t("members.roleOf", { login: member.login }),
        "aria-describedby": lock ? hintId : null,
        disabled: Boolean(lock),
        onChange: (e) => changeRole(member, e.currentTarget),
      },
      roleOptions(roles, member.role),
    );
    const remove = iconAction("button", {
      name: "trash",
      label: t("members.remove", { login: member.login }),
      className: "menu-danger",
    });
    const more = moreActions(
      [remove],
      t("members.more", { login: member.login }),
    );
    if (lock) {
      more.button.disabled = true;
      more.button.setAttribute("aria-describedby", hintId);
    }
    const actions = h("span", { class: "member-actions" }, more.el);
    // The menu closes before the row swaps it for the question.
    remove.addEventListener("click", () => {
      more.close(false);
      askRemove(member, actions, more);
    });
    return h(
      "li",
      { class: `member-row member-${member.role}` },
      h(
        "div",
        { class: "member-main" },
        h(
          "strong",
          { class: "member-login" },
          member.login,
          sameLogin(member.login, me) &&
            h("span", { class: "member-you" }, ` ${t("members.you")}`),
        ),
        lock &&
          h("span", { class: "member-hint", id: hintId }, t(`members.${lock}`)),
      ),
      h("span", { class: "member-controls" }, select, actions),
    );
  }

  const node = h(
    "section",
    { class: "setup-section", "aria-labelledby": "setup-members" },
    h("h2", { class: "setup-title", id: "setup-members" }, t("members.title")),
    h("p", { class: "setup-text" }, t("members.text")),
    list,
    h(
      "h3",
      { class: "setup-subtitle", id: "setup-members-invite" },
      t("members.inviteTitle"),
    ),
    form,
  );

  function update({ members, role: caller, me }) {
    by = caller;
    const keep = role.value || "member";
    const roles = givableRoles(by);
    role.replaceChildren(
      ...roleOptions(roles, roles.includes(keep) ? keep : "member"),
    );
    list.replaceChildren(
      ...(members.length === 0
        ? [h("li", { class: "member-empty" }, t("members.none"))]
        : members.map((m) => row(m, members, me))),
    );
  }
  return { node, update };
}

// accessSection({ api, toast, keepFocus }); update({ members, grants, repos }) draws one
// group per member or viewer, with a read / write / none choice for each repository.
export function accessSection({ api, toast, keepFocus = () => {} }) {
  const body = h("div", { class: "grant-groups" });

  async function change(member, repo, select, id, before) {
    const access = select.value;
    const subject = String(member.userId);
    setBusy(select, true);
    try {
      keepFocus(`#${id}`);
      if (access === "") await api.removeGrant({ subject, repo: repo.hash });
      else await api.setGrant({ subject, repo: repo.hash, access });
      toast(
        access === ""
          ? t("access.revoked", { login: member.login, repo: repo.name })
          : t("access.granted", {
              login: member.login,
              repo: repo.name,
              access: t(`access.${access}`),
            }),
      );
    } catch (err) {
      keepFocus(null);
      select.value = before;
      toast(sentence(err.message), "error");
    } finally {
      setBusy(select, false);
    }
  }

  function group(member, grants, repos) {
    const subject = String(member.userId);
    const viewer = member.role === "viewer";
    const hintId = `grant-hint-${member.userId}`;
    return h(
      "fieldset",
      { class: "grant-group", "aria-describedby": viewer ? hintId : null },
      h(
        "legend",
        { class: "grant-member" },
        h("strong", {}, member.login),
        " · ",
        t(`members.role.${member.role}`),
      ),
      viewer && h("p", { class: "field-hint", id: hintId }, t("access.viewer")),
      h(
        "ul",
        { class: "grant-list" },
        repos.map((repo) => {
          const id = `grant-${member.userId}-${repo.hash}`;
          const now = grantOf(grants, subject, repo.hash);
          const select = h(
            "select",
            {
              id,
              name: "access",
              onChange: (e) => change(member, repo, e.currentTarget, id, now),
            },
            ["", "read", "write"].map((v) =>
              h(
                "option",
                {
                  value: v,
                  selected: v === now,
                  disabled: viewer && v === "write" && now !== "write",
                },
                t(`access.${v || "none"}`),
              ),
            ),
          );
          return h(
            "li",
            { class: "grant-row" },
            h("label", { class: "grant-repo", for: id }, repo.name),
            select,
          );
        }),
      ),
    );
  }

  const node = h(
    "section",
    { class: "setup-section", "aria-labelledby": "setup-access" },
    h("h2", { class: "setup-title", id: "setup-access" }, t("access.title")),
    h("p", { class: "setup-text" }, t("access.text")),
    body,
  );

  function update({ members, grants, repos }) {
    const subjects = members.filter((m) => needsGrant(m.role));
    if (subjects.length === 0)
      return body.replaceChildren(
        h("p", { class: "setup-hint" }, t("access.noSubjects")),
      );
    if (repos.length === 0)
      return body.replaceChildren(
        h("p", { class: "setup-hint" }, t("access.noRepos")),
      );
    body.replaceChildren(...subjects.map((m) => group(m, grants, repos)));
  }
  return { node, update };
}
