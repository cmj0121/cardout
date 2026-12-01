// Markdown for untrusted card text (comments, summaries). The vendored marked
// lexer parses; this file builds the DOM from its tokens with h(), so no markup
// string ever reaches the page. Raw HTML stays visible as text, links keep only
// http, https and mailto targets, and images show as links instead of loading.
import { Lexer } from "../vendor/marked/marked.esm.js";
import { h } from "./dom.js";
import { t as tr } from "./i18n.js";
import { keyParts } from "./cardkey.js";

const SCHEMES = new Set(["http:", "https:", "mailto:"]);

// The href to use for a Markdown link, or null when it must not be clickable.
export function markdownHref(href) {
  if (typeof href !== "string") return null;
  const raw = href.trim();
  if (!/^(https?:\/\/[^/]|mailto:)/i.test(raw)) return null;
  try {
    const u = new URL(raw);
    if (!SCHEMES.has(u.protocol)) return null;
    if (u.protocol !== "mailto:" && !u.host) return null;
    return u.href;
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
        return t.tokens
          ? inline(t.tokens, ctx)
          : keyed(t.escaped ? unescape(t.text) : t.text, ctx);
      default:
        return t.text ?? t.raw ?? "";
    }
  });
}

function link(href, children) {
  const safe = markdownHref(href);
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
        return h("pre", {}, h("code", {}, t.text));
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
        return t.block ? h("p", {}, t.text.trimEnd()) : t.text;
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
