import { signIn, signInError } from "../auth.js";
import { h } from "../dom.js";

export function render(root, ctx) {
  const error = signInError(ctx.route.query.get("error"));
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
      h(
        "button",
        {
          type: "button",
          class: "button button-primary signin-button",
          onClick: () => signIn(ctx.route.query.get("next")),
        },
        error ? "Try signing in again" : "Sign in with GitHub",
      ),
      h(
        "p",
        { class: "signin-note" },
        "GitHub asks you to authorize CardOut, then brings you back to the board.",
      ),
    ),
  );
}
