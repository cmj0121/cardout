import { clear, h } from "../dom.js";
import { SIDE_STATUSES } from "../store.js";
import {
  LABELS,
  boardHash,
  cardFace,
  parseBoardQuery,
  repoPicker,
  sideCounts,
  sideHash,
  sideLinks,
} from "./board.js";

const EMPTY = {
  blocked: "Nothing needs a human right now.",
  closed: "No closed cards yet.",
};

export function render(root, { store, route, go }) {
  const status = route.params.status;
  let turn = 0;

  async function draw() {
    const t = ++turn;
    const repos = await store.listRepos();
    const f = parseBoardQuery(route.query, repos);
    const type = f.type.length ? f.type : undefined;
    const side = await store.listCards({
      repo: f.repo,
      status: SIDE_STATUSES,
      type,
    });
    const cards = side.filter((c) => c.status === status);
    if (t !== turn) return;

    clear(root);
    root.append(
      h(
        "div",
        { class: "toolbar" },
        h("a", { class: "back-link", href: boardHash(f) }, "Board"),
        repoPicker(repos, f.repo, (repo) =>
          go(sideHash(status, { ...f, repo })),
        ),
        h("span", { class: "spacer" }),
        sideLinks(sideCounts(side), f, status),
      ),
      h(
        "main",
        { class: `page status-page status-page-${status}` },
        h("h1", { class: "page-title" }, LABELS[status]),
        cards.length > 0
          ? h(
              "ol",
              { class: "stack status-list" },
              cards.map((c) => cardFace(c)),
            )
          : h("p", { class: "empty" }, EMPTY[status]),
      ),
    );
  }

  draw();
  const unsubscribe = store.subscribe(draw);
  return () => {
    turn++;
    unsubscribe();
  };
}
