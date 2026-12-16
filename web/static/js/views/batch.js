// Picking several cards of one repository and one group, and running one
// single-card action on each in turn. A page keeps one batch for its whole
// life, so the picks and the last run's results outlive a live redraw.
import { h, iconAction, withTip } from "../lib/dom.js";
import { t, tn } from "../lib/i18n.js";
import { shortKey } from "../lib/cardkey.js";
import { sentence } from "./create.js";

// → the batch: state ({ repo, group, keys, running, results }) and the moves
// on it. results is { group, action, list: [{ card, ok, error, value }] } of
// the last run, value being what the action returned for the card.
export function createBatch() {
  const keys = new Set();
  const state = {
    repo: null,
    group: null,
    keys,
    running: false,
    results: null,
  };
  const reset = (repo = null, group = null) => {
    keys.clear();
    state.repo = repo;
    state.group = group;
  };
  const settle = () => keys.size === 0 && reset();

  return {
    state,
    has: (key) => keys.has(key),
    // How many cards are picked in group.
    count: (group) => (state.group === group ? keys.size : 0),
    // Picks or drops one card; a card of another repository or group drops
    // the earlier picks first.
    toggle(card, group, on) {
      if (state.running) return;
      if (on) {
        if (state.repo !== card.repo || state.group !== group)
          reset(card.repo, group);
        keys.add(card.key);
      } else keys.delete(card.key);
      settle();
    },
    // Picks every card of group in the picked repository, or in the first
    // card's repository when nothing in group is picked.
    selectAll(cards, group) {
      if (state.running || cards.length === 0) return;
      const repo =
        state.group === group && state.repo !== null
          ? state.repo
          : cards[0].repo;
      reset(repo, group);
      for (const c of cards) if (c.repo === repo) keys.add(c.key);
      settle();
    },
    clear() {
      if (!state.running) reset();
    },
    // Keeps only the picks still among cards (the picked group's cards now).
    prune(cards) {
      if (state.running) return;
      const here = new Set(
        cards.filter((c) => c.repo === state.repo).map((c) => c.key),
      );
      for (const key of keys) if (!here.has(key)) keys.delete(key);
      settle();
    },
    // Runs action(card) on each picked card among cards, one after another;
    // a card that fails keeps its pick, one that succeeds drops it. name
    // tells the results which action ran. → the results' list, or null while
    // a run is already going.
    async run(cards, action, name = null) {
      if (state.running) return null;
      const group = state.group;
      const picked = cards.filter((c) => keys.has(c.key));
      const list = [];
      state.running = true;
      state.results = null;
      try {
        for (const card of picked) {
          try {
            const value = await action(card);
            keys.delete(card.key);
            list.push({ card, ok: true, error: null, value });
          } catch (err) {
            list.push({
              card,
              ok: false,
              error: String(err?.message ?? err),
              value: null,
            });
          }
        }
      } finally {
        state.running = false;
      }
      settle();
      state.results = { group, action: name, list };
      return list;
    },
    // Shows list as the results of action in group, as if a run made it:
    // a card answered on its own row reports what a batch would. Ignored
    // while a run is going.
    record(group, action, list) {
      if (!state.running) state.results = { group, action, list };
    },
    dismiss() {
      state.results = null;
    },
  };
}

// One card's line in a batch's results: its key, done or failed, and why.
function resultRow({ card, ok, error }) {
  return h(
    "li",
    { class: "batch-result", dataset: { key: card.key, ok: String(ok) } },
    withTip(
      h("a", { class: "tile-key", href: `#/card/${card.key}` }, shortKey(card)),
      card.key,
    ),
    h(
      "span",
      { class: "batch-outcome" },
      t(ok ? "batch.done" : "batch.failed"),
    ),
    !ok && error && h("span", { class: "batch-reason" }, sentence(error)),
  );
}

// The results of one run: how many went through and failed, then each card
// and any extra nodes the action adds. onDismiss closes the list.
export function batchResults(list, { onDismiss, extra = [] } = {}) {
  const failed = list.filter((r) => !r.ok).length;
  return h(
    "section",
    {
      class: "batch-results",
      role: "status",
      "aria-label": t("batch.results"),
    },
    h(
      "p",
      { class: "batch-summary" },
      tn("batch.summary", list.length - failed, { failed }),
      onDismiss &&
        iconAction("button", {
          name: "close",
          label: t("batch.dismiss"),
          className: "batch-dismiss",
          onClick: onDismiss,
        }),
    ),
    h("ol", { class: "batch-result-list" }, list.map(resultRow)),
    ...extra,
  );
}
