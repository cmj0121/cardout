// The sign-in view: the one screen a signed-out browser gets.
import { signInError, signInURL } from "../lib/auth.js";
import { h, iconAction } from "../lib/dom.js";
import { t } from "../lib/i18n.js";

// The only screen a signed-out browser gets. A link, not a script: GitHub's
// consent screen, then the server's callback, which only lets the owner in.
export function render(root, ctx) {
  const github = ctx.session.authEnabled;
  const error = github && signInError(ctx.route.query.get("error"));
  root.append(
    h(
      "main",
      { class: "table" },
      h(
        "div",
        { class: "deck", "aria-hidden": "true" },
        h("span", { class: "card card-back" }),
        h("span", { class: "card card-back" }),
        h("span", { class: "card card-picked" }),
      ),
      h("h1", {}, "CardOut"),
      h("p", { class: "tagline" }, t("signin.tagline")),
      error && h("p", { class: "signin-error", role: "alert" }, error),
      github
        ? [
            iconAction("a", {
              name: "signin",
              label: error ? t("signin.retry") : t("signin.github"),
              className:
                "icon-button-primary icon-button-labelled signin-button",
              href: signInURL(ctx.route.query.get("next")),
            }),
            h("p", { class: "signin-note" }, t("signin.note")),
          ]
        : h("p", { class: "signin-note signin-locked" }, t("signin.locked")),
    ),
  );
}
