// Why a blocked card is blocked, short enough for a tip: the cause's label
// and the first paragraph of the latest block text as plain text.
import { h } from "./dom.js";
import { t } from "./i18n.js";
import { plainText } from "./markdown.js";

// The longest summary, in characters; a longer one ends in "…".
export const SUMMARY_MAX = 140;

export const BLOCK_CAUSES = [
  "retry_limit",
  "merge_limit",
  "review_limit",
  "missing_ac",
  "base_closed",
  "question",
  "proposal",
  "gaps",
  "agent_failed",
  "rules_change",
  "unknown",
];

// The causes a human only has to lift a limit for; every other cause, an
// unknown one and none ask a human to decide.
const LIMIT_CAUSES = ["retry_limit", "merge_limit"];

// Which part of the Blocked page a card's cause puts it in: "limit" or
// "decision".
export const causeGroup = (cause) =>
  LIMIT_CAUSES.includes(cause) ? "limit" : "decision";

// The latest event that moved the card into blocked (a block or a failed
// verification) as the server summarises it, { at, actor, text }, or null.
// A review-round limit logs the reviewer's comment on that move and its
// notice as a later system block with no `to`, so the reviewer's words are
// the ones kept.
export function blockEvent(card) {
  return card.lastBlock ?? null;
}

// The cause's name; an unknown or missing cause reads as "unknown".
export function causeLabel(cause) {
  return t(`blockCause.${BLOCK_CAUSES.includes(cause) ? cause : "unknown"}`);
}

// text cut to at most max characters (code points), ending in "…" when cut.
export function clip(text, max = SUMMARY_MAX) {
  const chars = Array.from(text);
  if (chars.length <= max) return text;
  return `${chars
    .slice(0, max - 1)
    .join("")
    .trimEnd()}…`;
}

// → { cause, label, text, at }: text is the one-line summary, or null when
// the move into blocked carried none; at is when it happened.
export function blockSummary(card) {
  const move = blockEvent(card);
  const cause = card.blockCause ?? "unknown";
  const text = plainText(move?.text ?? "");
  return {
    cause,
    label: causeLabel(cause),
    text: text ? clip(text) : null,
    at: move?.at ?? card.updatedAt ?? null,
  };
}

export const noReason = () => t("status.noReason");

// The cause's label and the one-line summary of why a card is blocked: the
// body of its tip.
export function blockTipBody(card) {
  const s = blockSummary(card);
  return [
    h("strong", { class: "block-tip-cause" }, s.label),
    " ",
    h(
      "span",
      { class: s.text ? "block-tip-text" : "block-tip-text block-tip-none" },
      s.text ?? noReason(),
    ),
  ];
}
