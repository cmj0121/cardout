// The card vocabulary the server defines: statuses, the board's columns and
// side lists, and card types.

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
