import { clear, h } from "../dom.js";
import {
  LABELS,
  boardHash,
  cardFace,
  pickRepo,
  repoPicker,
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
    const repo = pickRepo(route.query, repos);
    const [cards, counts] = await Promise.all([
      store.listCards({ repo, status }),
      store.counts({ repo }),
    ]);
    if (t !== turn) return;

    clear(root);
    root.append(
      h(
        "div",
        { class: "toolbar" },
        h("a", { class: "back-link", href: boardHash({ repo }) }, "Board"),
        repoPicker(repos, repo, (next) =>
          go(`#/status/${status}?repo=${next}`),
        ),
        h("span", { class: "spacer" }),
        sideLinks(counts, repo, status),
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
