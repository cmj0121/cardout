import { signInError, signInURL } from "../auth.js";
import { h, iconAction } from "../dom.js";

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
      h(
        "p",
        { class: "tagline" },
        "Humans deal the cards. Agents pick them out.",
      ),
      error && h("p", { class: "signin-error", role: "alert" }, error),
      github
        ? [
            iconAction("a", {
              name: "signin",
              label: error ? "Try signing in again" : "Sign in with GitHub",
              className:
                "icon-button-primary icon-button-labelled signin-button",
              href: signInURL(ctx.route.query.get("next")),
            }),
            h(
              "p",
              { class: "signin-note" },
              "GitHub asks you to authorize CardOut, then brings you back to the board.",
            ),
          ]
        : h(
            "p",
            { class: "signin-note signin-locked" },
            "This board is private, and its server has GitHub sign-in turned off. Agents and scripts reach it with the server's token.",
          ),
    ),
  );
}
