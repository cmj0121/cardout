import { clear, h } from "../dom.js";
import { STATUSES } from "../store.js";
import { LABELS, boardHash, pickLabel, typeMark } from "./board.js";
import { openCreate, sentence } from "./create.js";

const VERBS = {
  created: "created the card",
  comment: "commented",
  pick: "picked the card",
  reorder: "reordered the card",
  close: "closed the card",
};

export function activityHeading(a) {
  if (a.kind === "status" && a.from && a.to)
    return `${a.actor.name} moved it from ${LABELS[a.from].toLowerCase()} to ${LABELS[a.to].toLowerCase()}`;
  return `${a.actor.name} ${VERBS[a.kind] ?? "changed the card"}`;
}

// Only http(s) links from card data become hrefs.
export function safeHref(url) {
  try {
    const u = new URL(url);
    return u.protocol === "https:" || u.protocol === "http:" ? u.href : null;
  } catch {
    return null;
  }
}

export const canClose = (card) =>
  card.status !== "merged" && card.status !== "closed";

export const unblockTargets = (card) =>
  card.status === "blocked"
    ? STATUSES.filter((s) => s !== "merged" && s !== "blocked")
    : [];

export const moveLabel = (to) => `Move to ${LABELS[to].toLowerCase()}`;

// One action: a required text box, optional controls, a submit button.
// focusAfter(name) runs before the store call: the redraw it triggers restores focus.
function actionForm({
  name,
  title,
  label,
  button,
  primary,
  controls,
  run,
  focusAfter,
}) {
  const id = `action-${name}`;
  const error = h("p", { class: "form-error", role: "alert" });
  const submit = h(
    "button",
    { type: "submit", class: `button${primary ? " button-primary" : ""}` },
    button,
  );
  const form = h(
    "form",
    {
      class: "action-form",
      dataset: { action: name },
      novalidate: true,
      "aria-labelledby": id,
      onSubmit: async (e) => {
        e.preventDefault();
        const data = new FormData(form);
        error.textContent = "";
        submit.disabled = true;
        focusAfter(name);
        try {
          await run(data);
        } catch (err) {
          focusAfter(null);
          error.textContent = sentence(err.message);
          form.querySelector("textarea").focus();
        } finally {
          submit.disabled = false;
        }
      },
    },
    h("h2", { class: "section-title", id }, title),
    controls,
    h(
      "label",
      { class: "field" },
      h("span", { class: "field-label" }, label),
      h("textarea", { name: "text", rows: 3, required: true }),
    ),
    error,
    h("div", { class: "action-buttons" }, submit),
  );
  return { form, submit };
}

function when(at) {
  return h(
    "time",
    { datetime: at },
    new Date(at).toLocaleString("en", {
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
      hourCycle: "h23",
    }),
  );
}

function status(s) {
  return h("span", { class: `status-tag status-${s}` }, LABELS[s]);
}

function breadcrumb(card, ancestors) {
  return h(
    "nav",
    { class: "breadcrumb", "aria-label": "Parent cards" },
    h(
      "ol",
      {},
      h("li", {}, h("a", { href: boardHash({ repo: card.repo }) }, "Board")),
      ancestors.map((a) =>
        h("li", {}, h("a", { href: `#/card/${a.key}` }, a.key, " ", a.subject)),
      ),
      h("li", { "aria-current": "page" }, card.key),
    ),
  );
}

function link(url) {
  const href = safeHref(url);
  return href ? h("a", { href, rel: "noreferrer" }, url) : url;
}

function fields(card) {
  const rows = [
    ["Status", status(card.status)],
    ["Type", typeMark(card.type)],
    card.branch && ["Branch", h("code", {}, card.branch)],
    card.pr && ["Pull request", link(card.pr)],
  ].filter(Boolean);
  return h(
    "dl",
    { class: "fields" },
    rows.map(([term, value]) =>
      h("div", {}, h("dt", {}, term), h("dd", {}, value)),
    ),
  );
}

function miniCard(card) {
  return h(
    "div",
    { class: `mini-card status-${card.status}${card.pick ? " picked" : ""}` },
    h("span", { class: "card-key" }, card.key),
    h("a", { class: "card-subject", href: `#/card/${card.key}` }, card.subject),
    h("span", { class: "card-foot" }, typeMark(card.type), status(card.status)),
  );
}

function branch(children) {
  return h(
    "ol",
    { class: "tree" },
    children.map((t) =>
      h(
        "li",
        {},
        miniCard(t.card),
        t.children.length > 0 && branch(t.children),
      ),
    ),
  );
}

function activity(card) {
  return h(
    "ol",
    { class: "activity" },
    [...card.activity]
      .reverse()
      .map((a) =>
        h(
          "li",
          { class: `event event-${a.kind} actor-${a.actor.kind}` },
          h(
            "p",
            { class: "event-head" },
            h("span", {}, activityHeading(a)),
            when(a.at),
          ),
          a.text && h("p", { class: "event-text" }, a.text),
        ),
      ),
  );
}

function notFound(key) {
  return h(
    "main",
    { class: "page card-page" },
    h("h1", { class: "page-title" }, "Card not found"),
    h(
      "p",
      { class: "empty" },
      `There is no card ${key}. It may belong to demo data that was reset.`,
    ),
    h(
      "p",
      {},
      h("a", { class: "button", href: "#/board" }, "Back to the board"),
    ),
  );
}

function section(title, ...body) {
  return h(
    "section",
    { class: "card-section" },
    h("h2", { class: "section-title" }, title),
    ...body,
  );
}

function actions(card, { store, toast, actor, focusAfter }) {
  const forms = [];

  forms.push(
    actionForm({
      name: "comment",
      focusAfter,
      title: "Review",
      label: "Comment",
      button: "Add comment",
      primary: true,
      run: async (data) => {
        await store.comment(card.key, data.get("text"), actor);
        toast("Comment added");
      },
    }).form,
  );

  const targets = unblockTargets(card);
  if (targets.length > 0) {
    const select = h(
      "select",
      { name: "to" },
      targets.map((s) => h("option", { value: s }, LABELS[s])),
    );
    const { form, submit } = actionForm({
      name: "unblock",
      focusAfter,
      title: "Unblock",
      label: "Reason",
      button: moveLabel(targets[0]),
      controls: h(
        "label",
        { class: "field" },
        h("span", { class: "field-label" }, "Move to"),
        select,
      ),
      run: async (data) => {
        const to = data.get("to");
        await store.unblock(card.key, to, data.get("text"), actor);
        toast(`Card moved to ${LABELS[to].toLowerCase()}`);
      },
    });
    select.addEventListener("change", () => {
      submit.textContent = moveLabel(select.value);
    });
    forms.push(form);
  }

  if (canClose(card))
    forms.push(
      actionForm({
        name: "close",
        focusAfter,
        title: "Close",
        label: "Reason",
        button: "Close card",
        run: async (data) => {
          await store.close(card.key, data.get("text"), actor);
          toast("Card closed");
        },
      }).form,
    );

  return forms;
}

export function render(root, ctx) {
  const { store, session, route, toast } = ctx;
  const actor = { kind: "human", name: session.user.login };
  const key = route.params.key;
  let turn = 0;
  let refocus = null;

  async function draw() {
    const t = ++turn;
    const card = await store.getCard(key);
    const [ancestors, tree] = card
      ? await Promise.all([store.getAncestors(key), store.getTree(key)])
      : [[], null];
    if (t !== turn) return;

    clear(root);
    if (!card) return root.append(notFound(key));

    const addChild = h(
      "button",
      {
        type: "button",
        class: "button",
        onClick: () => openCreate(ctx, { repo: card.repo, parent: card.key }),
      },
      "Add child",
    );

    root.append(
      h(
        "main",
        { class: `page card-page status-${card.status}` },
        breadcrumb(card, ancestors),
        h(
          "article",
          { class: `card-detail${card.pick ? " picked" : ""}` },
          h("p", { class: "card-key" }, card.key),
          h(
            "h1",
            { class: "page-title card-title", tabindex: "-1" },
            card.subject,
          ),
          card.pick &&
            h(
              "p",
              { class: "pick-label" },
              h("time", { datetime: card.pick.at }, pickLabel(card.pick)),
            ),
          fields(card),
          card.summary && h("p", { class: "summary" }, card.summary),
          section(
            "Acceptance criteria",
            card.ac.length > 0
              ? h(
                  "ul",
                  { class: "ac" },
                  card.ac.map((x) => h("li", {}, x)),
                )
              : h("p", { class: "empty" }, "No acceptance criteria yet"),
          ),
        ),
        h(
          "div",
          { class: "card-actions" },
          actions(card, {
            store,
            toast,
            actor,
            focusAfter: (name) => {
              refocus = name;
            },
          }),
        ),
        section(
          "Nested cards",
          tree.children.length > 0
            ? branch(tree.children)
            : h("p", { class: "empty" }, "No nested cards yet"),
          h("p", {}, addChild),
        ),
        section("Activity", activity(card)),
      ),
    );

    if (refocus) {
      (
        root.querySelector(`[data-action="${refocus}"] textarea`) ??
        root.querySelector(".card-title")
      ).focus();
      refocus = null;
    }
  }

  draw();
  const unsubscribe = store.subscribe(draw);
  return () => {
    turn++;
    unsubscribe();
  };
}
