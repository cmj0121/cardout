// Human action rules (docs/lifecycle.md), shared by the board and the card detail.
import { STATUSES } from "./model.js";

// A merged card too: only a human closes it, and the board is a human's.
export const canClose = (card) => card.status !== "closed";

export const mergedCount = (cards) =>
  cards.filter((c) => c.status === "merged").length;

// A blocked epic or story failed its goal verification: a human sends it to
// verifying for another check, or accepts it as merged.
export const unblockTargets = (card) => {
  if (card.status !== "blocked") return [];
  if (nests(card)) return ["verifying", "merged"];
  return STATUSES.filter((s) => s !== "merged" && s !== "blocked");
};

// The card's pick while its lease runs; an expired lease reads as unpicked.
export function activePick(card, now = new Date()) {
  const until = card.pick?.leaseUntil;
  return card.pick && !(until && new Date(until) <= now) ? card.pick : null;
}

export const nests = (card) => card.type === "epic" || card.type === "story";

// Queue and Unqueue move unpicked tasks and bugs out of `from`. An epic or
// story never moves by its own (derived) status: it acts on its descendants,
// `below`. → the cards the action would move.
function moves(card, below, from, now) {
  const fits = (c) => !nests(c) && c.status === from && !activePick(c, now);
  return (nests(card) ? below : [card]).filter(fits);
}

export const toQueue = (card, below = [], now = new Date()) =>
  moves(card, below, "initial", now);

export const toUnqueue = (card, below = [], now = new Date()) =>
  moves(card, below, "queued", now);

export const canQueue = (...args) => toQueue(...args).length > 0;

export const canUnqueue = (...args) => toUnqueue(...args).length > 0;
