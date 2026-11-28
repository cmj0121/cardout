import { before, test } from "node:test";
import assert from "node:assert/strict";

import { STATUSES } from "../store.js";
import {
  SETUP_STATUSES,
  cardsText,
  copyText,
  exportCards,
  exportedText,
  fetchRules,
  installLines,
  installSection,
  SEO_SNIPPET,
  seoLinks,
  seoSection,
  statusRows,
  visibilityText,
} from "./settings.js";

class FakeNode {
  constructor(tag) {
    Object.assign(this, { tag, attrs: {}, children: [], listeners: {} });
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  addEventListener(type, fn) {
    this.listeners[type] = fn;
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
  get textContent() {
    return this.children.map((c) => c.textContent ?? c.text).join("");
  }
}

const walk = (node, out = []) => {
  if (node instanceof FakeNode) {
    out.push(node);
    node.children.forEach((c) => walk(c, out));
  }
  return out;
};

before(() => {
  globalThis.document = {
    createElement: (tag) => new FakeNode(tag),
    createTextNode: (text) => ({ text }),
  };
});

const ORIGIN = "http://127.0.0.1:8080";

test("SETUP_STATUSES lists board columns, then blocked and closed", () => {
  assert.deepEqual(SETUP_STATUSES, [
    "initial",
    "planning",
    "processing",
    "verifying",
    "merged",
    "blocked",
    "closed",
  ]);
  assert.deepEqual([...SETUP_STATUSES].sort(), [...STATUSES].sort());
});

test("statusRows gives every status its count, zero when missing", () => {
  const rows = statusRows({ initial: 3, blocked: 1 });
  assert.equal(rows.length, SETUP_STATUSES.length);
  assert.deepEqual(rows[0], { status: "initial", count: 3 });
  assert.deepEqual(rows.find((r) => r.status === "blocked").count, 1);
  assert.equal(rows.find((r) => r.status === "merged").count, 0);
});

test("exportCards keeps every card for [] and filters by type otherwise", () => {
  const cards = [
    { key: "a", type: "epic" },
    { key: "b", type: "bug" },
    { key: "c", type: "task" },
  ];
  assert.equal(exportCards(cards, []), cards);
  assert.deepEqual(
    exportCards(cards, ["bug", "epic"]).map((c) => c.key),
    ["a", "b"],
  );
});

test("exportedText counts cards with the right plural", () => {
  assert.equal(exportedText(0), "Exported 0 cards");
  assert.equal(exportedText(1), "Exported 1 card");
  assert.equal(exportedText(12), "Exported 12 cards");
  assert.equal(cardsText(1), "1 card");
});

test("installLines builds the prompt and the MCP command from the origin", () => {
  assert.deepEqual(
    installLines(ORIGIN).map((l) => l.text),
    [
      "Read http://127.0.0.1:8080/skill/ and install CardOut.",
      "claude mcp add --transport http cardout http://127.0.0.1:8080/mcp",
    ],
  );
});

test("installSection renders both lines, each with a copy button", async () => {
  const copied = [];
  const el = installSection(ORIGIN, (line) => copied.push(line.text));
  const nodes = walk(el);
  assert.match(el.textContent, /Install for agents/);
  assert.match(el.textContent, /reads the index and installs the skill itself/);
  assert.deepEqual(
    nodes.filter((n) => n.tag === "code").map((n) => n.textContent),
    installLines(ORIGIN).map((l) => l.text),
  );
  const buttons = nodes.filter((n) => n.tag === "button");
  assert.equal(buttons.length, 2);
  buttons.forEach((b) => b.listeners.click());
  assert.deepEqual(
    copied,
    installLines(ORIGIN).map((l) => l.text),
  );
});

test("copyText writes to the clipboard and reports failure", async () => {
  const written = [];
  assert.equal(
    await copyText("x", { writeText: async (t) => written.push(t) }),
    true,
  );
  assert.deepEqual(written, ["x"]);
  assert.equal(
    await copyText("x", {
      writeText: async () => {
        throw new Error("denied");
      },
    }),
    false,
  );
  assert.equal(await copyText("x", undefined), false);
});

test("visibilityText reads the rules, private when the server does not know the repo", () => {
  assert.equal(visibilityText({ visibility: "public" }), "Public");
  assert.equal(visibilityText({ visibility: "private" }), "Private");
  assert.equal(visibilityText(null), "Private (not registered on this server)");
});

test("seoLinks lists the crawler files, plus the repo page when public", () => {
  assert.deepEqual(
    seoLinks(ORIGIN, "AB12", "private").map((l) => l.href),
    [`${ORIGIN}/robots.txt`, `${ORIGIN}/sitemap.xml`, `${ORIGIN}/sitemap.txt`],
  );
  assert.equal(seoLinks(ORIGIN, "AB12", undefined).length, 3);
  assert.equal(
    seoLinks(ORIGIN, "AB12", "public").at(-1).href,
    `${ORIGIN}/r/AB12`,
  );
});

test("fetchRules returns the body on 200 and null on 404, errors or no fetch", async () => {
  const urls = [];
  const ok = async (url) => {
    urls.push(url);
    return { ok: true, json: async () => ({ visibility: "public" }) };
  };
  assert.deepEqual(await fetchRules("AB12", ok), { visibility: "public" });
  assert.deepEqual(urls, ["/api/v1/repos/AB12/rules"]);
  assert.equal(
    await fetchRules("AB12", async () => ({ ok: false, status: 404 })),
    null,
  );
  assert.equal(
    await fetchRules("AB12", async () => {
      throw new TypeError("offline");
    }),
    null,
  );
  assert.equal(await fetchRules("AB12", undefined), null);
});

test("seoSection shows visibility, new-tab links and a copyable snippet", () => {
  const copied = [];
  const el = seoSection(ORIGIN, "AB12", { visibility: "public" }, (line) =>
    copied.push(line.text),
  );
  const nodes = walk(el);
  assert.match(el.textContent, /Search engines/);
  assert.match(el.textContent, /Public/);
  assert.match(el.textContent, /land it on the default branch/);
  const links = nodes.filter((n) => n.tag === "a");
  assert.equal(links.length, 4);
  links.forEach((a) => {
    assert.equal(a.attrs.target, "_blank");
    assert.equal(a.attrs.rel, "noopener");
  });
  assert.equal(nodes.find((n) => n.tag === "code").textContent, SEO_SNIPPET);
  nodes.find((n) => n.tag === "button").listeners.click();
  assert.deepEqual(copied, ["seo:\n  visibility: public"]);

  const unknown = seoSection(ORIGIN, "AB12", null, () => {});
  assert.match(unknown.textContent, /not registered on this server/);
  assert.equal(walk(unknown).filter((n) => n.tag === "a").length, 3);
});
