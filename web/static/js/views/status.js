import { clear, h } from "../dom.js";
import { enableDrag } from "../dnd.js";
import { SIDE_STATUSES } from "../model.js";
import {
  LABELS,
  PHONE,
  boardHash,
  carry,
  cardFace,
  enableDrops,
  heldRedraw,
  iconAction,
  loadOrShow,
  mediaQuery,
  parseBoardQuery,
  repoPicker,
  sideCounts,
  sideHash,
  sideLinks,
  toolbar,
  typeMark,
} from "./board.js";

const EMPTY = {
  blocked: "Nothing needs a human right now.",
  closed: "No closed cards yet.",
};

export const NO_REASON = "No block reason recorded";

// The latest move into blocked: why and when, or null when there is none.
export function blockReason(card) {
  const move = card.activity.findLast(
    (a) => a.kind === "status" && a.to === "blocked",
  );
  return move ? { text: move.text?.trim() || null, at: move.at } : null;
}

const UNITS = [
  ["year", 365 * 24 * 3600],
  ["month", 30 * 24 * 3600],
  ["week", 7 * 24 * 3600],
  ["day", 24 * 3600],
  ["hour", 3600],
  ["minute", 60],
];

export function relativeTime(at, now = new Date()) {
  const seconds = (new Date(at) - now) / 1000;
  const fmt = new Intl.RelativeTimeFormat("en", { numeric: "auto" });
  for (const [unit, size] of UNITS)
    if (Math.abs(seconds) >= size)
      return fmt.format(Math.round(seconds / size), unit);
  return "just now";
}

export function absoluteTime(at) {
  return new Date(at).toLocaleString("en", {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });
}

export const unblockHash = (card) => `#/card/${card.key}?action=unblock`;

function blockedRow(card) {
  const reason = blockReason(card);
  const at = reason?.at ?? card.updatedAt;
  return h(
    "li",
    { class: "blocked-row", dataset: { key: card.key }, draggable: "true" },
    h(
      "p",
      { class: "blocked-head" },
      typeMark(card.type),
      h("span", { class: "tile-key" }, card.key),
      h(
        "time",
        { class: "blocked-when", datetime: at, title: absoluteTime(at) },
        `Blocked ${relativeTime(at)}`,
      ),
    ),
    h(
      "a",
      { class: "card-subject", href: `#/card/${card.key}`, draggable: "false" },
      card.subject,
    ),
    reason?.text
      ? h("blockquote", { class: "block-reason" }, reason.text)
      : h("p", { class: "block-reason block-reason-none" }, NO_REASON),
    h(
      "p",
      { class: "blocked-actions" },
      h(
        "a",
        {
          class: "button unblock-button",
          href: unblockHash(card),
          draggable: "false",
          "aria-label": `Unblock ${card.key}`,
        },
        "Unblock…",
      ),
    ),
  );
}

// The columns a blocked card can be dropped on to unblock it; shown only
// while a drag that one of them accepts runs (the row's Unblock… is the
// keyboard way).
export function dropRail() {
  return h(
    "div",
    { class: "drop-rail", "aria-hidden": "true" },
    h("span", { class: "drop-rail-label" }, "Move to"),
    ["initial", "queued"].map((s) =>
      h(
        "span",
        { class: "side-link drop-target", dataset: { status: s } },
        LABELS[s],
      ),
    ),
  );
}

// Status toolbar: the repo and which off-board list, on the left; back to the
// board as an icon on the right. The drop rail stays with the filters — it is
// where a dragged card goes, not a general action.
export function statusToolbar({
  repos,
  filter,
  status,
  side,
  go,
  phone = false,
}) {
  return toolbar(
    [
      repoPicker(repos, filter.repo, (repo) =>
        go(sideHash(status, { ...filter, repo })),
      ),
      sideLinks(sideCounts(side), filter, status),
      status === "blocked" && dropRail(),
    ],
    [
      iconAction("a", {
        name: "columns",
        label: "Board",
        href: boardHash(filter),
      }),
    ],
    { phone },
  );
}

export function render(root, { api, route, go, toast }) {
  const status = route.params.status;
  const phone = mediaQuery(PHONE);
  let turn = 0;
  let detach = [];
  const unhook = () => {
    for (const fn of detach) fn();
    detach = [];
  };

  async function draw() {
    const t = ++turn;
    const live = () => t === turn;
    const loaded = await loadOrShow(
      root,
      { toast, live, label: "Loading cards…" },
      async () => {
        const repos = await api.listRepos();
        if (repos.length === 0) return { repos };
        const f = parseBoardQuery(route.query, repos);
        const type = f.type.length ? f.type : undefined;
        const side = await api.listCards({
          repo: f.repo,
          status: SIDE_STATUSES,
          type,
        });
        return { repos, f, side };
      },
      draw,
    );
    if (!live() || !loaded) return;
    const { repos, f, side } = loaded;
    if (repos.length === 0) return go("#/board");
    const cards = side.filter((c) => c.status === status);
    const blocked = status === "blocked";

    const row = blocked ? blockedRow : (c) => cardFace(c);
    unhook();
    clear(root);
    root.append(
      statusToolbar({
        repos,
        filter: f,
        status,
        side,
        go,
        phone: phone.matches,
      }),
      h(
        "main",
        { class: `page status-page status-page-${status}` },
        h("h1", { class: "page-title" }, LABELS[status]),
        cards.length > 0
          ? h("ol", { class: "stack status-list" }, cards.map(row))
          : h("p", { class: "empty" }, EMPTY[status]),
      ),
    );
    if (!blocked) return;
    const list = root.querySelector(".status-list");
    if (list) detach.push(enableDrag(list));
    detach.push(
      ...enableDrops(root, {
        all: side,
        below: () => [],
        // A blocked card only opens the close or unblock form.
        onCarry: (card, action, to) => carry({ go }, card, action, to, null),
      }),
    );
  }

  draw();
  // A live change waits for a drag in progress, so its row stays put.
  const held = heldRedraw(() => draw());
  const unsubscribe = api.subscribe(held.onChange);
  phone.addEventListener("change", draw);
  return () => {
    turn++;
    unsubscribe();
    phone.removeEventListener("change", draw);
    held.stop();
    unhook();
  };
}
