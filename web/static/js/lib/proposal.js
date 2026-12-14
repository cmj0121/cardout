// The cards a blocked goal proposes: a verify-goal or plan-goal agent blocks
// an epic or story with `gaps` or `proposal` and puts the cards to file in a
// fenced `json` block of that block's text, one array of card_file_tree
// roots. The vendored marked lexer finds the fence the page renders, and
// JSON.parse reads it.
import { Lexer } from "../../vendor/marked/marked.esm.js";
import { blockEvent } from "./blockreason.js";
import { TYPES } from "./model.js";

const GOALS = ["epic", "story"];
const CAUSES = ["gaps", "proposal"];

// Each code block of a Markdown text, nested ones too (in a list or quote).
function codeBlocks(tokens, out = []) {
  for (const tok of tokens ?? []) {
    if (tok.type === "code") out.push(tok);
    codeBlocks(tok.tokens, out);
    for (const item of tok.items ?? []) codeBlocks(item.tokens, out);
  }
  return out;
}

const isText = (v) => typeof v === "string";
const textList = (v) => Array.isArray(v) && v.every(isText);

// One proposed card and its children in the shape POST /cards/:key/tree
// takes, or null when it is not one: a type, a non-blank subject, and only
// text where text goes.
function proposedCard(v) {
  if (v === null || typeof v !== "object" || Array.isArray(v)) return null;
  if (!TYPES.includes(v.type) || !isText(v.subject) || !v.subject.trim())
    return null;
  if (v.summary != null && !isText(v.summary)) return null;
  for (const k of ["ac", "depends_on", "children"])
    if (v[k] != null && !Array.isArray(v[k])) return null;
  if ((v.ac && !textList(v.ac)) || (v.depends_on && !textList(v.depends_on)))
    return null;
  for (const k of ["for_agent", "model", "ref"])
    if (v[k] != null && !isText(v[k])) return null;
  if (v.routine != null && typeof v.routine !== "boolean") return null;
  const children = (v.children ?? []).map(proposedCard);
  if (children.includes(null)) return null;
  return {
    type: v.type,
    subject: v.subject,
    summary: v.summary ?? "",
    ac: [...(v.ac ?? [])],
    depends_on: [...(v.depends_on ?? [])],
    ...(v.for_agent ? { for_agent: v.for_agent } : {}),
    ...(v.model ? { model: v.model } : {}),
    ...(v.ref ? { ref: v.ref } : {}),
    ...(v.routine ? { routine: true } : {}),
    children,
  };
}

const CARD_KEY = /^CO-[0-9A-F]{8}-[1-9][0-9]*$/i;

// Each depends_on entry in `roots` the server cannot resolve, as
// { subject, dep }: neither a full card key nor the ref of a card filed
// earlier in the pre-order walk (root, then its children, roots in order).
export function unresolvedDeps(roots) {
  const refs = new Set();
  const out = [];
  const walk = (cards) => {
    for (const c of cards) {
      for (const dep of c.depends_on ?? [])
        if (!CARD_KEY.test(dep.trim()) && !refs.has(dep.trim()))
          out.push({ subject: c.subject, dep });
      if (c.ref) refs.add(c.ref);
      walk(c.children ?? []);
    }
  };
  walk(roots);
  return out;
}

// The roots a Markdown text proposes: its first `json` code block that holds
// a non-empty array of cards, or null.
export function parseProposal(text) {
  if (!isText(text) || !text.trim()) return null;
  for (const block of codeBlocks(Lexer.lex(text))) {
    if ((block.lang ?? "").trim().split(/\s+/)[0].toLowerCase() !== "json")
      continue;
    let value;
    try {
      value = JSON.parse(block.text);
    } catch {
      continue;
    }
    if (!Array.isArray(value) || value.length === 0) continue;
    const roots = value.map(proposedCard);
    if (!roots.includes(null)) return roots;
  }
  return null;
}

// The roots a blocked epic or story proposes in its latest block, or null:
// only a `gaps` or `proposal` block carries cards to file.
export function proposalOf(card) {
  if (!card || !GOALS.includes(card.type) || card.status !== "blocked")
    return null;
  if (!CAUSES.includes(card.blockCause)) return null;
  return parseProposal(blockEvent(card)?.text ?? "");
}
