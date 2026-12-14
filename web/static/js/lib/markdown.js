// Markdown for untrusted card text (comments, summaries). The vendored marked
// lexer parses; this file builds the DOM from its tokens with h(), so no markup
// string ever reaches the page. Raw HTML stays visible as text set as code,
// links keep only http, https and mailto targets, and images show as links
// instead of loading.
import { Lexer } from "../../vendor/marked/marked.esm.js";
import { h } from "./dom.js";
import { t as tr } from "./i18n.js";
import { keyParts } from "./cardkey.js";

// The href to use for an untrusted link, or null when it must not be
// clickable. Only http(s) links with a host qualify, and mailto ones as well
// when `mailto` is set. Like Go's url.Parse (the server's check), a host needs
// "//" after the scheme: "http:foo" has none. With `trim`, the URL is parsed
// without the whitespace trim() removes; else only URL's own trim applies.
export function safeHref(url, { mailto = false, trim = false } = {}) {
  if (typeof url !== "string") return null;
  const raw = url.trim();
  const allowed = mailto ? /^(https?:\/\/[^/]|mailto:)/i : /^https?:\/\/[^/]/i;
  if (!allowed.test(raw)) return null;
  try {
    const u = new URL(trim ? raw : url);
    return u.protocol === "mailto:" || u.host ? u.href : null;
  } catch {
    return null;
  }
}

const ENTITIES = {
  "&amp;": "&",
  "&lt;": "<",
  "&gt;": ">",
  "&quot;": '"',
  "&#39;": "'",
};
const unescape = (s) =>
  s.replace(/&(?:amp|lt|gt|quot|#39);/g, (e) => ENTITIES[e]);

// A text token's text, from its source: marked decodes numeric character
// references but writes every bare & as &amp; beside one, so only the
// references are decoded here, as marked does (an invalid one is U+FFFD).
const plain = (t) => {
  if (t.escaped) return unescape(t.text);
  return (t.raw ?? t.text).replace(
    /&#(?:(\d{1,7})|[Xx]([A-Fa-f0-9]{1,6}));/g,
    (_, dec, hex) => {
      const n = dec === undefined ? Number.parseInt(hex, 16) : Number(dec);
      const bad = n === 0 || n > 0x10ffff || (n >= 0xd800 && n <= 0xdfff);
      return bad ? "�" : String.fromCodePoint(n);
    },
  );
};

// Plain text with each card key in it linked to that card; `ctx.repo` lets a
// short key CO-<ID> link too, and `ctx.linked` (inside a link) links none.
function keyed(text, ctx) {
  if (ctx.linked) return text;
  return keyParts(text, ctx.repo).map((p) =>
    typeof p === "string"
      ? p
      : h("a", { class: "card-ref", href: `#/card/${p.key}` }, p.text),
  );
}

function inline(tokens = [], ctx = {}) {
  return tokens.map((t) => {
    switch (t.type) {
      case "strong":
        return h("strong", {}, inline(t.tokens, ctx));
      case "em":
        return h("em", {}, inline(t.tokens, ctx));
      case "del":
        return h("del", {}, inline(t.tokens, ctx));
      case "codespan":
        return h("code", {}, t.text);
      case "br":
        return h("br");
      case "link":
        return link(t.href, inline(t.tokens, { ...ctx, linked: true }));
      case "image":
        return link(t.href, t.text || t.href);
      case "checkbox":
        return h("input", {
          type: "checkbox",
          checked: t.checked,
          disabled: true,
          "aria-label": t.checked ? tr("markdown.done") : tr("markdown.todo"),
        });
      case "text":
        return t.tokens ? inline(t.tokens, ctx) : keyed(plain(t), ctx);
      case "html":
        return h("code", { class: "md-raw" }, t.text);
      default:
        return t.text ?? t.raw ?? "";
    }
  });
}

function link(href, children) {
  const safe = safeHref(href, { mailto: true, trim: true });
  if (!safe) return h("span", { class: "md-unsafe-link" }, children);
  return h(
    "a",
    { href: safe, target: "_blank", rel: "noopener noreferrer" },
    children,
  );
}

const ALIGN = {
  left: "align-left",
  center: "align-center",
  right: "align-right",
};

function cell(tag, c, ctx) {
  return h(tag, { class: ALIGN[c.align] }, inline(c.tokens, ctx));
}

// A fenced block, with the first word of its info string (the language) as a
// label outside the scrolling pre, so the label stays put.
function code(t) {
  const block = h("pre", {}, h("code", {}, t.text));
  const lang = (t.lang ?? "").trim().split(/\s/)[0].slice(0, 24);
  if (!lang) return block;
  return h(
    "div",
    { class: "md-code" },
    h("span", { class: "md-code-lang" }, lang),
    block,
  );
}

function blocks(tokens = [], ctx = {}) {
  return tokens.map((t) => {
    switch (t.type) {
      case "heading":
        return h(`h${t.depth}`, { class: "md-heading" }, inline(t.tokens, ctx));
      case "paragraph":
        return h("p", {}, inline(t.tokens, ctx));
      case "text":
        return t.tokens ? inline(t.tokens, ctx) : keyed(t.text, ctx);
      case "code":
        return code(t);
      case "blockquote":
        return h("blockquote", {}, blocks(t.tokens, ctx));
      case "hr":
        return h("hr");
      case "list":
        return h(
          t.ordered ? "ol" : "ul",
          {
            start:
              t.ordered && t.start !== "" && t.start !== 1 ? t.start : null,
            class: t.items.some((i) => i.task) ? "md-tasks" : null,
          },
          t.items.map((i) => h("li", {}, blocks(i.tokens, ctx))),
        );
      case "table":
        return h(
          "div",
          { class: "md-table" },
          h(
            "table",
            {},
            h(
              "thead",
              {},
              h(
                "tr",
                {},
                t.header.map((c) => cell("th", c, ctx)),
              ),
            ),
            h(
              "tbody",
              {},
              t.rows.map((r) =>
                h(
                  "tr",
                  {},
                  r.map((c) => cell("td", c, ctx)),
                ),
              ),
            ),
          ),
        );
      case "checkbox":
        return inline([t], ctx);
      case "html":
        return t.block
          ? h("pre", { class: "md-raw" }, h("code", {}, t.text.trimEnd()))
          : h("code", { class: "md-raw" }, t.text);
      case "space":
      case "def":
        return null;
      default:
        return t.raw ? h("p", {}, t.raw) : null;
    }
  });
}

// Renders text as Markdown into a div classed "markdown" plus className.
// Card keys in it link to their card; `repo` is the repository a short key
// CO-<ID> is in.
export function markdown(text, className = "", { repo } = {}) {
  const source = String(text ?? "");
  const attrs = { class: className ? `markdown ${className}` : "markdown" };
  try {
    return h(
      "div",
      attrs,
      blocks(new Lexer({ gfm: true, breaks: true }).lex(source), { repo }),
    );
  } catch {
    return h("div", attrs, h("p", {}, source));
  }
}

// The text a reader sees in inline tokens, without any markup.
function inlineText(tokens = []) {
  return tokens
    .map((t) => {
      switch (t.type) {
        case "br":
          return " ";
        case "image":
          return t.text || t.href;
        case "checkbox":
          return "";
        case "text":
          return t.tokens ? inlineText(t.tokens) : plain(t);
        default:
          return t.tokens ? inlineText(t.tokens) : (t.text ?? "");
      }
    })
    .join("");
}

// The plain text of one block, or "" for a block with none to show (fenced
// code, a rule, raw HTML).
function blockText(t) {
  switch (t.type) {
    case "heading":
    case "paragraph":
      return inlineText(t.tokens);
    case "text":
      return t.tokens ? inlineText(t.tokens) : t.text;
    case "blockquote":
      return firstText(t.tokens);
    case "list":
      return t.items
        .map((i) => firstText(i.tokens))
        .filter(Boolean)
        .join("; ");
    case "table":
      return t.header.map((c) => inlineText(c.tokens)).join(" | ");
    default:
      return "";
  }
}

const squash = (s) => s.replace(/\s+/g, " ").trim();

function firstText(tokens = []) {
  for (const t of tokens) {
    const text = squash(blockText(t));
    if (text) return text;
  }
  return "";
}

// The first paragraph of Markdown text as plain text on one line: markup,
// fenced code and raw HTML blocks dropped. "" when nothing is left.
export function plainText(text) {
  const source = String(text ?? "");
  try {
    return firstText(new Lexer({ gfm: true, breaks: true }).lex(source));
  } catch {
    return squash(source);
  }
}
