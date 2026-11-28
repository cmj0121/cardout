import { clear, h, icon } from "../dom.js";
import { canClose, unblockTargets } from "../rules.js";
import {
  LABELS,
  activePick,
  boardHash,
  expiryTimer,
  pickLabel,
  pickTip,
  typeMark,
} from "./board.js";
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

export const moveLabel = (to) => `Move to ${LABELS[to].toLowerCase()}`;

// One action: a required text box, optional controls, a submit button.
// focusAfter(name) runs before the API call: the redraw it triggers restores focus.
function actionForm({
  name,
  title,
  label,
  button,
  primary,
  controls,
  run,
  focusAfter,
  toast,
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
          toast(sentence(err.message), "error");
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

function breadcrumb(card, ancestors, base) {
  return h(
    "nav",
    { class: "breadcrumb", "aria-label": "Parent cards" },
    h(
      "ol",
      {},
      h("li", {}, h("a", { href: base }, "Board")),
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
  const pick = activePick(card);
  return h(
    "div",
    { class: `mini-card status-${card.status}${pick ? " picked" : ""}` },
    h("span", { class: "card-key" }, card.key),
    h("a", { class: "card-subject", href: `#/card/${card.key}` }, card.subject),
    h(
      "span",
      { class: "card-foot" },
      typeMark(card.type),
      pick &&
        h(
          "span",
          {
            class: "pick-mark",
            role: "img",
            "aria-label": pickTip(pick),
            title: pickTip(pick),
          },
          icon("picked"),
        ),
      status(card.status),
    ),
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

function section(title, ...body) {
  return h(
    "section",
    { class: "card-section" },
    h("h2", { class: "section-title" }, title),
    ...body,
  );
}

function actions(card, { api, toast, actor, focusAfter }) {
  const forms = [];

  forms.push(
    actionForm({
      name: "comment",
      focusAfter,
      toast,
      title: "Review",
      label: "Comment",
      button: "Add comment",
      primary: true,
      run: async (data) => {
        await api.comment(card.key, data.get("text"), actor);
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
      toast,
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
        await api.unblock(card.key, to, data.get("text"), actor);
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
        toast,
        title: "Close",
        label: "Reason",
        button: "Close card",
        run: async (data) => {
          await api.close(card.key, data.get("text"), actor);
          toast("Card closed");
        },
      }).form,
    );

  return forms;
}

export const ACTIONS = ["comment", "close", "unblock"];

// The control a `?action=` query focuses on open; unknown actions focus the title.
export function focusSelector(action) {
  return ACTIONS.includes(action)
    ? `[data-action="${action}"] textarea`
    : ".card-title";
}

// The list view under the modal: the last one shown, else the card's board.
export function baseHash(remembered, card) {
  return remembered ?? (card ? boardHash({ repo: card.repo }) : "#/board");
}

// True when a pointer at (x, y) is outside the dialog box, i.e. on its backdrop.
export function onBackdrop(rect, x, y) {
  return x < rect.left || x > rect.right || y < rect.top || y > rect.bottom;
}

function notFound(key, close) {
  return h(
    "div",
    { class: "modal-missing" },
    h(
      "h2",
      {
        class: "modal-title card-title",
        id: "card-modal-title",
        tabindex: "-1",
      },
      "Card not found",
    ),
    h("p", { class: "empty" }, `There is no card ${key} on this server.`),
    h(
      "p",
      {},
      h(
        "button",
        { type: "button", class: "button", onClick: close },
        "Back to the board",
      ),
    ),
  );
}

function loadFailed(err, retry) {
  return h(
    "div",
    { class: "modal-missing" },
    h(
      "h2",
      {
        class: "modal-title card-title",
        id: "card-modal-title",
        tabindex: "-1",
      },
      "Cannot load this card",
    ),
    h("p", { class: "empty" }, sentence(err.message)),
    h(
      "p",
      {},
      h(
        "button",
        { type: "button", class: "button", onClick: retry },
        "Try again",
      ),
    ),
  );
}

function content(card, ancestors, tree, ctx, m) {
  const { api, toast, actor } = ctx;
  const addChild = h(
    "button",
    {
      type: "button",
      class: "button",
      onClick: () => openCreate(ctx, { repo: card.repo, parent: card.key }),
    },
    "Add child",
  );
  const body = [
    h(
      "article",
      { class: "card-detail" },
      h(
        "p",
        { class: "modal-kicker" },
        typeMark(card.type),
        h("span", { class: "card-key" }, card.key),
      ),
      h(
        "h2",
        {
          class: "modal-title card-title",
          id: "card-modal-title",
          tabindex: "-1",
        },
        card.subject,
      ),
      activePick(card) &&
        h(
          "p",
          { class: "pick-label" },
          icon("picked"),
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
    section(
      "Nested cards",
      tree.children.length > 0
        ? branch(tree.children)
        : h("p", { class: "empty" }, "No nested cards yet"),
      h("p", {}, addChild),
    ),
    section("Activity", activity(card)),
  ];
  const forms = actions(card, {
    api,
    toast,
    actor,
    focusAfter: (name) => {
      m.refocus = name;
    },
  });
  return { crumbs: breadcrumb(card, ancestors, m.base), body, forms };
}

const descendants = (node) =>
  node.children.flatMap((n) => [n.card, ...descendants(n)]);

// One card modal at a time; a new key swaps its content in place.
let modal = null;

function createModal(ctx) {
  const crumbs = h("div", { class: "modal-crumbs" });
  const body = h("div", { class: "modal-body" });
  const foot = h("div", { class: "modal-foot" });
  const dialog = h(
    "dialog",
    { class: "card-modal", "aria-labelledby": "card-modal-title" },
    h(
      "header",
      { class: "modal-head" },
      crumbs,
      h(
        "button",
        {
          type: "button",
          class: "modal-close",
          "aria-label": "Close card",
          title: "Close card",
          onClick: () => dialog.close(),
        },
        icon("close"),
      ),
    ),
    body,
    foot,
  );
  const m = {
    ctx,
    dialog,
    crumbs,
    body,
    foot,
    key: null,
    origin: null,
    opener: document.activeElement,
    base: null,
    focus: null,
    refocus: null,
    silent: false,
    turn: 0,
    unsubscribe: null,
    expiry: null,
  };
  m.expiry = expiryTimer(() => draw(m));

  // Backdrop: the press and the release both land outside the box.
  let pressed = false;
  const outside = (e) =>
    e.target === dialog &&
    onBackdrop(dialog.getBoundingClientRect(), e.clientX, e.clientY);
  dialog.addEventListener("pointerdown", (e) => {
    pressed = outside(e);
  });
  dialog.addEventListener("click", (e) => {
    if (pressed && outside(e)) dialog.close();
    pressed = false;
  });
  dialog.addEventListener("close", () => finish(m), { once: true });

  m.unsubscribe = ctx.api.subscribe(() => draw(m));
  document.body.append(dialog);
  dialog.showModal();
  return m;
}

function finish(m) {
  m.turn++;
  m.expiry.stop();
  m.unsubscribe();
  m.dialog.remove();
  if (modal === m) modal = null;
  if (!m.silent) m.ctx.go(m.base);
  const tile = document.querySelector(`.view [data-key="${m.origin}"]`);
  const opener = m.opener?.isConnected && m.opener;
  (tile?.contains(opener)
    ? opener
    : tile?.querySelector(".card-subject")
  )?.focus();
}

async function draw(m) {
  const t = ++m.turn;
  m.expiry.stop();
  const { api } = m.ctx;
  const key = m.key;
  let card, ancestors, tree;
  try {
    card = await api.getCard(key);
    [ancestors, tree] = card
      ? await Promise.all([api.getAncestors(key), api.getTree(key)])
      : [[], null];
  } catch (err) {
    if (t !== m.turn) return;
    m.ctx.toast(sentence(err.message), "error");
    clear(m.crumbs);
    m.body.replaceChildren(loadFailed(err, () => draw(m)));
    clear(m.foot);
    m.body.querySelector(".card-title")?.focus();
    return;
  }
  if (t !== m.turn) return;

  // The body scrolls on wide screens, the whole sheet on narrow ones.
  const scroll = m.focus ? [0, 0] : [m.body.scrollTop, m.dialog.scrollTop];
  m.dialog.className = `card-modal status-${card?.status ?? "missing"}`;
  if (card) {
    const parts = content(card, ancestors, tree, m.ctx, m);
    m.crumbs.replaceChildren(parts.crumbs);
    m.body.replaceChildren(...parts.body);
    m.foot.replaceChildren(...parts.forms);
    m.expiry.set([card, ...descendants(tree)]);
  } else {
    clear(m.crumbs);
    m.body.replaceChildren(notFound(key, () => m.dialog.close()));
    clear(m.foot);
  }
  [m.body.scrollTop, m.dialog.scrollTop] = scroll;

  const want = m.refocus
    ? focusSelector(m.refocus)
    : m.focus && focusSelector(m.focus);
  m.refocus = null;
  m.focus = null;
  if (want)
    (
      m.dialog.querySelector(want) ?? m.dialog.querySelector(".card-title")
    )?.focus();
}

// Opens the card modal for route #/card/:key over the list view at `base`,
// or swaps the open modal to that card.
export function show(ctx, { base }) {
  const { route, session } = ctx;
  const actor = { kind: "human", name: session.user.login };
  const m = modal ?? (modal = createModal({ ...ctx, actor }));
  m.key = route.params.key;
  m.origin ??= m.key;
  m.base = base;
  m.focus = route.query.get("action") || "title";
  draw(m);
}

// Closes the modal without navigating (the route already left the card).
export function hide() {
  if (!modal) return;
  modal.silent = true;
  modal.dialog.close();
}
