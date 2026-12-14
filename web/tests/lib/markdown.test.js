// Tests for markdown.js: what card text renders to, and that raw HTML, scripts
// and dangerous links never become live.
import { before, test } from "node:test";
import assert from "node:assert/strict";

import { markdown, plainText, safeHref } from "../../static/js/lib/markdown.js";

class FakeEl {
  constructor(tag) {
    Object.assign(this, { tag, attrs: {}, children: [], className: "" });
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  addEventListener(type) {
    throw new Error(`markdown must not add listeners (${type})`);
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
}

before(() => {
  globalThis.document = {
    createElement: (tag) => new FakeEl(tag),
    createTextNode: (text) => ({ text }),
  };
});

// A compact markup-like view of the tree; text is escaped so a "<" in text
// can never be confused with a real element.
function html(node) {
  if (!(node instanceof FakeEl))
    return node.text.replace(/&/g, "&amp;").replace(/</g, "&lt;");
  const cls = node.className ? ` class="${node.className}"` : "";
  const attrs = Object.entries(node.attrs)
    .map(([k, v]) => ` ${k}="${v}"`)
    .join("");
  return `<${node.tag}${cls}${attrs}>${node.children.map(html).join("")}</${node.tag}>`;
}

const md = (src, opts) =>
  html(markdown(src, "", opts)).replace(
    /^<div class="markdown">|<\/div>$/g,
    "",
  );

const ALLOWED = new Set(
  "p br strong em del code pre ul ol li blockquote hr h1 h2 h3 h4 h5 h6 a span input div table thead tbody tr th td".split(
    " ",
  ),
);

// Every element is allow-listed, no attribute is an event handler or style,
// and every href is http(s), mailto or a card on this board.
function assertSafe(node) {
  if (!(node instanceof FakeEl)) return;
  assert.ok(ALLOWED.has(node.tag), `unexpected <${node.tag}>`);
  const ref = node.className === "card-ref";
  for (const [k, v] of Object.entries(node.attrs)) {
    assert.ok(!/^on/i.test(k), `event attribute ${k}`);
    assert.notEqual(k, "style");
    assert.notEqual(k, "src");
    if (k === "href")
      assert.match(
        v,
        ref ? /^#\/card\/CO-[0-9A-F]{8}-\d+$/ : /^(https?:\/\/|mailto:)/,
      );
  }
  if (node.tag === "a" && !ref) {
    assert.equal(node.attrs.target, "_blank");
    assert.equal(node.attrs.rel, "noopener noreferrer");
  }
  node.children.forEach(assertSafe);
}

test("headings, emphasis and inline code render", () => {
  assert.equal(md("## Plan"), '<h2 class="md-heading">Plan</h2>');
  assert.equal(
    md("**bold** *it* `make test` ~~old~~"),
    "<p><strong>bold</strong> <em>it</em> <code>make test</code> <del>old</del></p>",
  );
});

test("ordered, unordered and task lists render", () => {
  assert.equal(md("- a\n- b"), "<ul><li>a</li><li>b</li></ul>");
  assert.equal(md("3. a\n4. b"), '<ol start="3"><li>a</li><li>b</li></ol>');
  assert.equal(md("1. a"), "<ol><li>a</li></ol>");
  assert.equal(
    md("- [x] done"),
    '<ul class="md-tasks"><li><input type="checkbox" checked="" disabled="" aria-label="done"></input>done</li></ul>',
  );
});

test("code blocks keep their text verbatim", () => {
  assert.equal(
    md("```\nif a < b {\n}\n```"),
    "<pre><code>if a &lt; b {\n}</code></pre>",
  );
});

test("a code block with a language shows it as a label beside the block", () => {
  assert.equal(
    md("```go\nif a < b {\n}\n```"),
    '<div class="md-code"><span class="md-code-lang">go</span><pre><code>if a &lt; b {\n}</code></pre></div>',
  );
  assert.equal(
    md("```js title=x.js\n1\n```"),
    '<div class="md-code"><span class="md-code-lang">js</span><pre><code>1</code></pre></div>',
  );
  assert.match(
    md(`\`\`\`${"x".repeat(40)}\n1\n\`\`\``),
    new RegExp(`<span class="md-code-lang">${"x".repeat(24)}</span>`),
  );
  const node = markdown("```<img/src=x/onerror=alert(1)>\n1\n```");
  assertSafe(node);
  assert.match(html(node), /<span class="md-code-lang">&lt;img\/src=x/);
});

test("tables render with alignment classes", () => {
  assert.equal(
    md("| a | b |\n|:-|-:|\n| `c` | d |"),
    '<div class="md-table"><table><thead><tr><th class="align-left">a</th><th class="align-right">b</th></tr></thead>' +
      '<tbody><tr><td class="align-left"><code>c</code></td><td class="align-right">d</td></tr></tbody></table></div>',
  );
});

test("links open in a new tab without an opener", () => {
  assert.equal(
    md("[PR](https://github.com/cmj0121/cardout/pull/1)"),
    '<p><a href="https://github.com/cmj0121/cardout/pull/1" target="_blank" rel="noopener noreferrer">PR</a></p>',
  );
  assert.equal(
    md("<https://x.test/a>"),
    '<p><a href="https://x.test/a" target="_blank" rel="noopener noreferrer">https://x.test/a</a></p>',
  );
  assert.match(md("[m](mailto:a@b.test)"), /href="mailto:a@b.test"/);
});

test("plain text keeps its line breaks", () => {
  assert.equal(md("Picked"), "<p>Picked</p>");
  assert.equal(md("line one\nline two"), "<p>line one<br></br>line two</p>");
  assert.equal(md("one\n\ntwo"), "<p>one</p><p>two</p>");
  assert.equal(md("a & b < c"), "<p>a &amp; b &lt; c</p>");
});

test("a bare & beside a numeric character reference stays one &", () => {
  assert.equal(md("R&D &#169;"), "<p>R&amp;D ©</p>");
  assert.equal(md("&#x41; & &#38;"), "<p>A &amp; &amp;</p>");
  assert.equal(md("**R&D** &#169;"), "<p><strong>R&amp;D</strong> ©</p>");
});

test("a typed &amp; stays as typed beside a numeric character reference", () => {
  assert.equal(md("&amp; &#169;"), "<p>&amp;amp; ©</p>");
  assert.equal(md("a &amp;amp; &#169;"), "<p>a &amp;amp;amp; ©</p>");
  assert.equal(md("x &amp;"), "<p>x &amp;amp;</p>");
});

test("an invalid numeric character reference reads as marked reads it", () => {
  assert.equal(md("a &#0; b"), "<p>a � b</p>");
  assert.equal(md("a &#xD800; b"), "<p>a � b</p>");
  assert.equal(md("a &#1114112; b"), "<p>a � b</p>");
  assert.equal(md("a &#xZZ; b"), "<p>a &amp;#xZZ; b</p>");
  assert.equal(md("a &#169 b"), "<p>a &amp;#169 b</p>");
});

test("className joins the markdown class", () => {
  assert.equal(markdown("x", "event-text").className, "markdown event-text");
});

test("safeHref allows only http(s) links", () => {
  assert.equal(
    safeHref("https://github.com/cmj/cardout/pull/17"),
    "https://github.com/cmj/cardout/pull/17",
  );
  assert.equal(safeHref("mailto:a@b.test"), null, "mailto needs the option");
  assert.equal(safeHref("javascript:alert(1)"), null);
  assert.equal(safeHref("not a url"), null);
  assert.equal(safeHref(null), null);
});

test("safeHref needs // and a host after the scheme, as Go's url.Parse does", () => {
  for (const bad of ["http:foo", "https:/x.test", "https:///x", "http://"])
    assert.equal(safeHref(bad), null, bad);
  assert.equal(safeHref("HTTP://X.test/1"), "http://x.test/1");
});

test("safeHref parses the trimmed URL only with trim, as Markdown links do", () => {
  const nbsp = "https://x.test/a ";
  assert.equal(
    safeHref(nbsp, { mailto: true, trim: true }),
    "https://x.test/a",
  );
  assert.equal(safeHref(`﻿${nbsp}`, { trim: true }), "https://x.test/a");
  assert.equal(
    safeHref(" https://x.test/a"),
    null,
    "card links parse as given",
  );
  assert.equal(safeHref(" https://x.test/a "), "https://x.test/a");
});

test("safeHref with mailto allows only http, https and mailto", () => {
  const href = (url) => safeHref(url, { mailto: true, trim: true });
  assert.equal(href("https://x.test/a"), "https://x.test/a");
  assert.equal(href("mailto:a@b.test"), "mailto:a@b.test");
  assert.equal(href(" MAILTO:a@b.test "), "mailto:a@b.test");
  for (const bad of [
    "javascript:alert(1)",
    "JaVaScRiPt:alert(1)",
    " javascript:alert(1)",
    "java\tscript:alert(1)",
    "data:text/html,<script>alert(1)</script>",
    "vbscript:msgbox(1)",
    "file:///etc/passwd",
    "/relative",
    "//evil.test",
    "http:evil",
    "https:///x",
    "mailto",
    null,
  ])
    assert.equal(href(bad), null, String(bad));
});

const XSS = [
  "<script>alert(1)</script>",
  "<img src=x onerror=alert(1)>",
  '<a href="javascript:alert(1)">x</a>',
  '<div onclick="alert(1)">hi</div>',
  "<svg onload=alert(1)>",
  '<iframe src="https://evil.test"></iframe>',
  "<style>body{display:none}</style>",
  "[x](javascript:alert(1))",
  "[x](JAVASCRIPT:alert(1))",
  "[x](javascript&#58;alert(1))",
  "[x](data:text/html;base64,PHNjcmlwdD4=)",
  '[x](https://ok.test "a\\" onmouseover=\\"alert(1)")',
  "![x](javascript:alert(1))",
  "![x](https://evil.test/track.png)",
  "<javascript:alert(1)>",
  "[ref][1]\n\n[1]: javascript:alert(1)",
  "**<b onmouseover=alert(1)>bold</b>**",
  "| a |\n|-|\n| <img src=x onerror=alert(1)> |",
  "- <script>alert(1)</script>",
  "> <iframe srcdoc='<script>alert(1)</script>'>",
  "`<script>`",
];

test("raw HTML, scripts, handlers and dangerous links never become live", () => {
  for (const src of XSS) {
    const el = markdown(src);
    assertSafe(el);
  }
});

test("raw HTML stays visible as text, set as code", () => {
  assert.equal(
    md("<script>alert(1)</script>"),
    '<pre class="md-raw"><code>&lt;script>alert(1)&lt;/script></code></pre>',
  );
  assert.equal(
    md("hi <b onmouseover=x>there</b>"),
    '<p>hi <code class="md-raw">&lt;b onmouseover=x></code>there<code class="md-raw">&lt;/b></code></p>',
  );
});

test("dangerous links keep their text but lose the link", () => {
  assert.equal(
    md("[x](javascript:alert(1))"),
    '<p><span class="md-unsafe-link">x</span></p>',
  );
});

test("images show as a link to the image and never load", () => {
  assert.equal(
    md("![shot](https://x.test/a.png)"),
    '<p><a href="https://x.test/a.png" target="_blank" rel="noopener noreferrer">shot</a></p>',
  );
});

test("card keys link to their card; short ones only with a repo", () => {
  const ref = (key, text) =>
    `<a class="card-ref" href="#/card/${key}">${text}</a>`;
  assert.equal(
    md("see CO-3F9A1B2C-42 and CO-7", { repo: "A7C04E91" }),
    `<p>see ${ref("CO-3F9A1B2C-42", "CO-3F9A1B2C-42")} and ${ref("CO-A7C04E91-7", "CO-7")}</p>`,
  );
  assert.equal(
    md("CO-7 and CO-3F9A1B2C-42"),
    `<p>CO-7 and ${ref("CO-3F9A1B2C-42", "CO-3F9A1B2C-42")}</p>`,
  );
  assert.equal(
    md("- **CO-7** done", { repo: "A7C04E91" }),
    `<ul><li><strong>${ref("CO-A7C04E91-7", "CO-7")}</strong> done</li></ul>`,
  );
});

test("card keys in code and links stay as they are", () => {
  const opts = { repo: "A7C04E91" };
  assert.equal(md("`CO-7`", opts), "<p><code>CO-7</code></p>");
  assert.equal(
    md("[CO-7](https://x.test/7)", opts),
    '<p><a href="https://x.test/7" target="_blank" rel="noopener noreferrer">CO-7</a></p>',
  );
  assert.equal(md("CO-7-x and XCO-7", opts), "<p>CO-7-x and XCO-7</p>");
  const node = markdown("CO-7 <b>CO-3F9A1B2C-1</b>", "", opts);
  assertSafe(node);
});

test("plainText keeps the first paragraph as one line of plain text", () => {
  assert.equal(
    plainText(
      "Needs **an** `example` and [docs](https://x.test).\nSee *it*.\n\nLater.",
    ),
    "Needs an example and docs. See it.",
  );
  assert.equal(plainText("# Head ~~old~~\n\nbody"), "Head old");
  assert.equal(plainText("> quoted _text_\n\nafter"), "quoted text");
  assert.equal(plainText("- one `a`\n- two\n\nafter"), "one a; two");
  assert.equal(plainText("![shot](https://x.test/a.png) seen"), "shot seen");
  assert.equal(plainText("- [x] done task"), "done task");
  assert.equal(plainText("|a|b|\n|-|-|\n|1|2|"), "a | b");
});

test("plainText drops fenced code, rules and raw HTML blocks", () => {
  assert.equal(
    plainText(
      "```text\nFAIL ./...\n```\n\n---\n\n<div>\nraw\n</div>\n\nTests failed.",
    ),
    "Tests failed.",
  );
  assert.equal(plainText("```\nonly code\n```"), "");
  assert.equal(plainText(""), "");
  assert.equal(plainText(null), "");
  assert.equal(plainText("a & b < c"), "a & b < c");
});
