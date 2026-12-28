// The card vocabulary the server defines: statuses, the board's columns and
// side lists, card types and a card's steps.

export const STATUSES = [
  "initial",
  "queued",
  "planning",
  "processing",
  "verifying",
  "merged",
  "closed",
  "blocked",
];
export const BOARD_STATUSES = [
  "initial",
  "queued",
  "planning",
  "processing",
  "verifying",
  "merged",
];
export const SIDE_STATUSES = ["blocked", "closed"];
export const TYPES = ["epic", "story", "task", "bug"];
export const STEPS = ["plan", "process", "verify"];

// Orders one repository's cards as the server lists them: by rank, an opaque
// sort key that may be negative or far apart, then by id where an old board
// repeats a rank.
export const byRank = (a, b) => a.rank - b.rank || a.id - b.id;
