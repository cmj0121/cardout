import { csvFilename, downloadCSV, toCSV } from "../csv.js";
import { clear, h } from "../dom.js";
import { BOARD_STATUSES, SIDE_STATUSES, TYPES } from "../store.js";
import {
  LABELS,
  boardHash,
  chips,
  pickRepo,
  repoPicker,
  settingsHash,
  toggleFilter,
  typeMark,
} from "./board.js";

export const SETUP_STATUSES = [...BOARD_STATUSES, ...SIDE_STATUSES];

export const cardsText = (n) => `${n} card${n === 1 ? "" : "s"}`;

export const exportedText = (n) => `Exported ${cardsText(n)}`;

// [] means every type, as on the board.
export function exportCards(cards, type) {
  return type.length ? cards.filter((c) => type.includes(c.type)) : cards;
}

export function statusRows(counts) {
  return SETUP_STATUSES.map((status) => ({
    status,
    count: counts[status] ?? 0,
  }));
}

function section(id, title, ...body) {
  return h(
    "section",
    { class: "setup-section", "aria-labelledby": id },
    h("h2", { class: "setup-title", id }, title),
    ...body,
  );
}

function field(label, value) {
  return h("div", {}, h("dt", {}, label), h("dd", {}, value));
}

function strip(rows, total) {
  return h(
    "div",
    { class: "status-strip", "aria-hidden": "true" },
    total === 0
      ? h("span", { class: "strip-empty" })
      : rows
          .filter((r) => r.count > 0)
          .map((r) => {
            const el = h("span", { class: `strip-${r.status}` });
            el.style.setProperty("--share", String(r.count));
            return el;
          }),
  );
}

function details(repo, rows) {
  const total = rows.reduce((n, r) => n + r.count, 0);
  return section(
    "setup-repo",
    "Repository",
    h(
      "dl",
      { class: "fields setup-fields" },
      field("Name", repo.name),
      field("Key prefix", h("code", {}, `CO-${repo.hash}`)),
      field("Next card", h("code", {}, `CO-${repo.hash}-${repo.nextId}`)),
    ),
    h(
      "div",
      { class: "setup-counts" },
      h("p", { class: "setup-total" }, cardsText(total)),
      strip(rows, total),
      h(
        "ul",
        { class: "status-counts", "aria-label": "Cards per status" },
        rows.map((r) =>
          h(
            "li",
            { class: `status-count count-${r.status}` },
            h("span", { class: "swatch", "aria-hidden": "true" }),
            LABELS[r.status],
            h("span", { class: "count" }, r.count),
          ),
        ),
      ),
    ),
    h(
      "p",
      { class: "setup-note" },
      "Editing repo settings comes with service mode.",
    ),
  );
}

export function render(root, { store, route, go, toast }) {
  let turn = 0;
  let type = [];
  let confirming = false;
  let focus = null;

  async function draw() {
    const t = ++turn;
    const repos = await store.listRepos();
    const hash = pickRepo(route.query, repos);
    const repo = repos.find((r) => r.hash === hash);
    const [cards, counts] = await Promise.all([
      store.listCards({ repo: hash }),
      store.counts({ repo: hash }),
    ]);
    if (t !== turn) return;

    const picked = exportCards(cards, type);
    const redraw = (next) => {
      focus = next;
      draw();
    };

    async function reset() {
      confirming = false;
      focus = ".reset-start";
      await store.reset();
      toast("Demo data reset");
    }

    const demo = confirming
      ? h(
          "div",
          {
            class: "confirm",
            role: "group",
            "aria-labelledby": "reset-ask",
          },
          h(
            "p",
            { class: "confirm-ask", id: "reset-ask" },
            "Reset demo data? Cards you created, moved, commented on or closed go back to the seed.",
          ),
          h(
            "div",
            { class: "confirm-actions" },
            h(
              "button",
              {
                type: "button",
                class: "button reset-cancel",
                onClick: () => {
                  confirming = false;
                  redraw(".reset-start");
                },
              },
              "Cancel",
            ),
            h(
              "button",
              {
                type: "button",
                class: "button button-danger",
                onClick: reset,
              },
              "Reset demo data",
            ),
          ),
        )
      : h(
          "button",
          {
            type: "button",
            class: "button reset-start",
            onClick: () => {
              confirming = true;
              redraw(".reset-cancel");
            },
          },
          "Reset demo data",
        );

    clear(root);
    root.append(
      h(
        "div",
        { class: "toolbar" },
        h(
          "a",
          { class: "back-link", href: boardHash({ repo: hash }) },
          "Back to board",
        ),
        repoPicker(repos, hash, (next) => go(settingsHash(next))),
      ),
      h(
        "main",
        { class: "page setup-page" },
        h("h1", { class: "page-title" }, "Repo setup"),
        details(repo, statusRows(counts)),
        section(
          "setup-export",
          "Export cards",
          h(
            "p",
            { class: "setup-text" },
            `Download the cards of ${repo.name} as a CSV file, in board order, closed and blocked cards included.`,
          ),
          h(
            "div",
            { class: "setup-types" },
            chips(
              "Types to export",
              TYPES,
              type,
              (v) => {
                type = toggleFilter(type, v, TYPES);
                redraw(`.setup-types .chip:nth-child(${TYPES.indexOf(v) + 1})`);
              },
              typeMark,
            ),
          ),
          h(
            "div",
            { class: "setup-actions" },
            h(
              "button",
              {
                type: "button",
                class: "button button-primary",
                onClick: () => {
                  downloadCSV(csvFilename(repo.name), toCSV(picked));
                  toast(exportedText(picked.length));
                },
              },
              "Export CSV",
            ),
            h(
              "span",
              { class: "setup-hint" },
              `${cardsText(picked.length)} selected`,
            ),
          ),
        ),
        section(
          "setup-demo",
          "Demo data",
          h(
            "p",
            { class: "setup-text" },
            "Cards live in this browser only. Resetting puts back the seeded repositories and cards; you stay signed in.",
          ),
          demo,
        ),
      ),
    );
    if (focus) {
      root.querySelector(focus)?.focus();
      focus = null;
    }
  }

  draw();
  const unsubscribe = store.subscribe(draw);
  return () => {
    turn++;
    unsubscribe();
  };
}
