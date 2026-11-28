// Human action rules (docs/lifecycle.md), shared by the board and the card detail.
import { STATUSES } from "./model.js";

export const canClose = (card) =>
  card.status !== "merged" && card.status !== "closed";

export const unblockTargets = (card) =>
  card.status === "blocked"
    ? STATUSES.filter((s) => s !== "merged" && s !== "blocked")
    : [];
