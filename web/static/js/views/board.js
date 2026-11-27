import { csvFilename, downloadCSV, toCSV } from "../csv.js";
import { clear, h } from "../dom.js";
import { enableReorder } from "../dnd.js";
import { BOARD_STATUSES, SIDE_STATUSES, TYPES } from "../store.js";
import { openCreate } from "./create.js";

export const LABELS = {
  initial: "Initial",
  planning: "Planning",
  processing: "Processing",
  verifying: "Verifying",
  merged: "Merged",
  closed: "Closed",
  blocked: "Blocked",
  epic: "Epic",
  story: "Story",
  task: "Task",
  bug: "Bug",
};

export function pickRepo(query, repos) {
  const want = query.get("repo");
  return (repos.find((r) => r.hash === want) ?? repos[0]).hash;
}

// Comma list from the query, kept to `allowed` and in its order; [] means all.
function listParam(query, name, allowed) {
  const want = (query.get(name) ?? "").split(",");
  const out = allowed.filter((v) => want.includes(v));
  return out.length === allowed.length ? [] : out;
}

export function parseBoardQuery(query, repos) {
  return {
    repo: pickRepo(query, repos),
    status: listParam(query, "status", BOARD_STATUSES),
    type: listParam(query, "type", TYPES),
  };
}

export function boardHash({ repo, status = [], type = [] }) {
  const q = new URLSearchParams({ repo });
  if (status.length) q.set("status", status.join(","));
  if (type.length) q.set("type", type.join(","));
  return `#/board?${q.toString().replaceAll("%2C", ",")}`;
}

// Flip one value of a filter; the last shown value cannot be turned off.
export function toggleFilter(selected, value, all) {
  const shown = selected.length ? selected : all;
  const next = shown.includes(value)
    ? shown.filter((v) => v !== value)
    : all.filter((v) => v === value || shown.includes(v));
  if (next.length === 0) return selected;
  return next.length === all.length ? [] : next;
}

export function pickLabel(pick, now = new Date()) {
  const at = new Date(pick.at);
  const time = at.toLocaleTimeString("en", {
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });
  const sameDay = at.toDateString() === now.toDateString();
  const day = sameDay
    ? ""
    : `${at.toLocaleDateString("en", { month: "short", day: "numeric" })}, `;
  return `picked at ${day}${time} by ${pick.agent}`;
}

export function typeMark(type) {
  return h("span", { class: `type type-${type}` }, LABELS[type]);
}

export function cardFace(card, { movable = false, first, last } = {}) {
  const moveButton = (dir, glyph, disabled) =>
    h(
      "button",
      {
        type: "button",
        class: "move",
        dataset: { move: dir },
        disabled,
        "aria-label": `Move ${card.key} ${dir}`,
        title: `Move ${dir}`,
      },
      glyph,
    );
  return h(
    "li",
    {
      class: `board-card status-${card.status}${card.pick ? " picked" : ""}`,
      dataset: { key: card.key },
      draggable: movable ? "true" : null,
    },
    h("span", { class: "card-key" }, card.key),
    h(
      "a",
      {
        class: "card-subject",
        href: `#/card/${card.key}`,
        draggable: "false",
        "aria-keyshortcuts": movable ? "Alt+ArrowUp Alt+ArrowDown" : null,
      },
      card.subject,
    ),
    h(
      "span",
      { class: "card-foot" },
      typeMark(card.type),
      movable &&
        h(
          "span",
          { class: "moves" },
          moveButton("up", "↑", first),
          moveButton("down", "↓", last),
        ),
    ),
    card.pick &&
      h(
        "p",
        { class: "pick-label" },
        h("time", { datetime: card.pick.at }, pickLabel(card.pick)),
      ),
  );
}

export function repoPicker(repos, current, onPick) {
  return h(
    "label",
    { class: "repo-picker" },
    h("span", { class: "visually-hidden" }, "Repository"),
    h(
      "select",
      { onChange: (e) => onPick(e.target.value) },
      repos.map((r) =>
        h("option", { value: r.hash, selected: r.hash === current }, r.name),
      ),
    ),
  );
}

export function sideLinks(counts, repo, current = null) {
  return h(
    "nav",
    { class: "side-links", "aria-label": "Cards off the board" },
    SIDE_STATUSES.map((s) =>
      h(
        "a",
        {
          class: `side-link side-${s}`,
          href: `#/status/${s}?repo=${repo}`,
          "aria-current": s === current ? "page" : null,
        },
        LABELS[s],
        h("span", { class: "count" }, counts[s]),
      ),
    ),
  );
}

function chips(label, all, selected, onToggle, mark) {
  const shown = selected.length ? selected : all;
  return h(
    "div",
    { class: "chips", role: "group", "aria-label": label },
    all.map((v) =>
      h(
        "button",
        {
          type: "button",
          class: "chip",
          "aria-pressed": String(shown.includes(v)),
          onClick: () => onToggle(v),
        },
        mark ? mark(v) : LABELS[v],
      ),
    ),
  );
}

function pile(status, cards) {
  const id = `pile-${status}`;
  const list =
    cards.length > 0
      ? h(
          "ol",
          { class: "stack", "aria-labelledby": id },
          cards.map((c, i) =>
            cardFace(c, {
              movable: true,
              first: i === 0,
              last: i === cards.length - 1,
            }),
          ),
        )
      : h("p", { class: "empty" }, "No cards here yet");
  return h(
    "section",
    { class: `pile pile-${status}` },
    h(
      "h2",
      { class: "pile-title", id },
      LABELS[status],
      h("span", { class: "count" }, cards.length),
    ),
    list,
  );
}

function restoreFocus(root, focus) {
  const item = root.querySelector(`[data-key="${focus.key}"]`);
  if (!item) return;
  const button = item.querySelector(`[data-move="${focus.control}"]`);
  (button && !button.disabled
    ? button
    : item.querySelector(".card-subject")
  ).focus();
}

export function render(root, ctx) {
  const { store, session, route, go, toast } = ctx;
  const actor = { kind: "human", name: session.user.login };
  let turn = 0;
  let detach = [];
  let focus = null;
  let moved = null;

  const unhook = () => {
    for (const fn of detach) fn();
    detach = [];
  };

  function onMove(key, target) {
    focus = { key, control: document.activeElement?.dataset?.move ?? null };
    moved = key;
    store.moveCard(key, target, actor).then(
      () => toast("Card moved"),
      (err) => {
        focus = null;
        moved = null;
        toast(err.message, "error");
      },
    );
  }

  async function draw() {
    const t = ++turn;
    const repos = await store.listRepos();
    const f = parseBoardQuery(route.query, repos);
    const [cards, counts] = await Promise.all([
      store.listCards({
        repo: f.repo,
        type: f.type.length ? f.type : undefined,
      }),
      store.counts({ repo: f.repo }),
    ]);
    if (t !== turn) return;

    const columns = f.status.length ? f.status : BOARD_STATUSES;
    const visible = cards.filter((c) => columns.includes(c.status));
    const repoName = repos.find((r) => r.hash === f.repo).name;
    const board = h(
      "main",
      { class: "board" },
      columns.map((s) =>
        pile(
          s,
          cards.filter((c) => c.status === s),
        ),
      ),
    );
    unhook();
    clear(root);
    root.append(
      h(
        "div",
        { class: "toolbar" },
        repoPicker(repos, f.repo, (repo) => go(boardHash({ ...f, repo }))),
        chips("Columns", BOARD_STATUSES, f.status, (s) =>
          go(
            boardHash({
              ...f,
              status: toggleFilter(f.status, s, BOARD_STATUSES),
            }),
          ),
        ),
        chips(
          "Types",
          TYPES,
          f.type,
          (v) => go(boardHash({ ...f, type: toggleFilter(f.type, v, TYPES) })),
          typeMark,
        ),
        h("span", { class: "spacer" }),
        sideLinks(counts, f.repo),
        h(
          "button",
          {
            type: "button",
            class: "button",
            onClick: () => {
              downloadCSV(csvFilename(repoName), toCSV(visible));
              toast(
                `Exported ${visible.length} card${visible.length === 1 ? "" : "s"}`,
              );
            },
          },
          "Export CSV",
        ),
        h(
          "button",
          {
            type: "button",
            class: "button button-primary",
            onClick: () =>
              openCreate(
                {
                  ...ctx,
                  onCreated: (card) => {
                    const hideStatus =
                      f.status.length > 0 && !f.status.includes(card.status);
                    const hideType =
                      f.type.length > 0 && !f.type.includes(card.type);
                    if (card.repo !== f.repo || hideStatus || hideType)
                      go(
                        boardHash({
                          repo: card.repo,
                          status: hideStatus ? [] : f.status,
                          type: hideType ? [] : f.type,
                        }),
                      );
                  },
                },
                { repo: f.repo },
              ),
          },
          "New card",
        ),
      ),
      board,
    );
    for (const list of board.querySelectorAll(".stack"))
      detach.push(enableReorder(list, { onMove }));

    if (moved) {
      board.querySelector(`[data-key="${moved}"]`)?.classList.add("settled");
      moved = null;
    }
    if (focus) {
      restoreFocus(board, focus);
      focus = null;
    }
  }

  draw();
  const unsubscribe = store.subscribe(draw);
  return () => {
    turn++;
    unsubscribe();
    unhook();
  };
}
