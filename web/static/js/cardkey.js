// Card keys as people read them. The full key CO-<HASH>-<ID> stays the one
// formal key (URLs, data-key, API calls); the short key CO-<ID> is what the
// board shows and what people type (docs/mcp.md, Short keys).

const FULL = /^CO-([0-9A-F]{8})-(\d+)$/;
const SHORT = /^CO-(\d+)$/;
// A key inside free text: a full key, or a short one not followed by more key.
const IN_TEXT = /\bCO-(?:([0-9A-F]{8})-)?(\d+)\b(?!-)/g;

export const isShortKey = (key) => SHORT.test(String(key ?? ""));

// CO-<ID> for a card or a full key; anything else is returned as it is.
export function shortKey(cardOrKey) {
  if (cardOrKey && typeof cardOrKey === "object")
    return cardOrKey.shortKey || shortKey(cardOrKey.key);
  const key = String(cardOrKey ?? "");
  const m = FULL.exec(key);
  return m ? `CO-${Number(m[2])}` : key;
}

// The full key a short key names in `repo`; a full key is returned as it is.
export function fullKey(key, repo) {
  const m = SHORT.exec(String(key ?? ""));
  return m && repo ? `CO-${repo}-${m[1]}` : key;
}

// Splits text into strings and { key, text } parts, one per card key in it:
// every full key, and every short key when `repo` says which card it names.
export function keyParts(text, repo) {
  const source = String(text ?? "");
  const out = [];
  let at = 0;
  for (const m of source.matchAll(IN_TEXT)) {
    const key = m[1] ? m[0] : repo ? `CO-${repo}-${m[2]}` : null;
    if (!key) continue;
    if (m.index > at) out.push(source.slice(at, m.index));
    out.push({ key, text: m[0] });
    at = m.index + m[0].length;
  }
  if (at < source.length) out.push(source.slice(at));
  return out;
}

// The card ID a search names: CO-86, #86, 86 or a full key; null otherwise.
function searchId(q) {
  const m = /^(?:CO-(?:[0-9A-F]{8}-)?|#)?(\d+)$/i.exec(q);
  return m ? Number(m[1]) : null;
}

// Whether a card matches the board search: by its ID (CO-86, #86, 86 or the
// full key), or by a case-insensitive part of its subject. Empty matches all.
export function matchesSearch(card, query) {
  const q = String(query ?? "").trim();
  if (!q) return true;
  const id = searchId(q);
  if (id !== null) {
    const full = FULL.exec(q.toUpperCase());
    const own = card.id ?? Number(FULL.exec(card.key)?.[2]);
    if (own === id && (!full || full[1] === card.repo)) return true;
  }
  return String(card.subject ?? "")
    .toLowerCase()
    .includes(q.toLowerCase());
}
