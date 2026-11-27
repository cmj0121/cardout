import { beginSignIn } from "../auth.js";
import { h } from "../dom.js";

export const PREVIEW_BADGE = "Service mode preview — mock sign-in";

export function render(root, ctx) {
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
      h(
        "button",
        {
          type: "button",
          class: "button button-primary signin-button",
          onClick: () => beginSignIn(ctx.route.query.get("next")),
        },
        "Sign in with GitHub",
      ),
      h("p", { class: "badge" }, PREVIEW_BADGE),
    ),
  );
}
