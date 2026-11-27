import { MOCK_USERS, authorize } from "../auth.js";
import { avatar, h } from "../dom.js";
import { PREVIEW_BADGE } from "./signin.js";

export function render(root, ctx) {
  const state = ctx.route.query.get("state");
  const choices = MOCK_USERS.map((user, i) =>
    h(
      "label",
      { class: "account" },
      h("input", {
        type: "radio",
        name: "login",
        value: user.login,
        checked: i === 0,
      }),
      avatar(user),
      h(
        "span",
        { class: "account-name" },
        h("strong", {}, user.login),
        h("span", {}, user.name),
      ),
    ),
  );
  const form = h(
    "form",
    {
      class: "consent",
      "aria-labelledby": "consent-title",
      onSubmit: (event) => {
        event.preventDefault();
        authorize(new FormData(form).get("login"), state);
      },
    },
    h("p", { class: "badge" }, PREVIEW_BADGE),
    h("img", {
      class: "consent-logo",
      src: "logo.svg",
      alt: "",
      width: 48,
      height: 48,
    }),
    h(
      "h1",
      { id: "consent-title", class: "consent-title" },
      "CardOut (mock) wants to access your account",
    ),
    h(
      "p",
      { class: "consent-note" },
      "Choose a mock account to sign in with. No data leaves this browser.",
    ),
    h("fieldset", { class: "accounts" }, h("legend", {}, "Account"), choices),
    h(
      "div",
      { class: "consent-actions" },
      h(
        "button",
        {
          type: "button",
          class: "button",
          onClick: () => {
            ctx.toast("Sign-in cancelled");
            ctx.go("#/signin");
          },
        },
        "Cancel",
      ),
      h(
        "button",
        { type: "submit", class: "button button-primary" },
        "Authorize",
      ),
    ),
  );
  root.append(h("main", { class: "table" }, form));
}
