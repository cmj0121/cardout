// Tests for agents.js: an agent's kind and initial from its name, and the logo
// drawn for it.
import { before, test } from "node:test";
import assert from "node:assert/strict";

import {
  agentInitial,
  agentKind,
  agentLogo,
} from "../../static/js/lib/agents.js";

class FakeNode {
  constructor(tag) {
    Object.assign(this, { tag, attrs: {}, children: [], textContent: "" });
  }
  setAttribute(k, v) {
    this.attrs[k] = v;
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
}

before(() => {
  globalThis.document = {
    createElementNS: (ns, tag) => Object.assign(new FakeNode(tag), { ns }),
  };
});

test("agentKind maps claude-*, grok* and codex* names to their logos", () => {
  const cases = [
    ["claude", "claude"],
    ["claude-code", "claude"],
    ["claude-k7q2m-3", "claude"],
    ["Claude-Code", "claude"],
    ["grok", "grok"],
    ["grok-4", "grok"],
    ["grokker", "grok"],
    ["codex", "codex"],
    ["codex-cli", "codex"],
    [" CODEX ", "codex"],
  ];
  for (const [name, kind] of cases) assert.equal(agentKind(name), kind, name);
});

test("agentKind reads any other name as a generic agent", () => {
  for (const name of ["claudette", "my-claude", "gemini", "cmj0121", "", null])
    assert.equal(agentKind(name), "generic", String(name));
});

test("agentInitial is the first letter or digit, upper-cased", () => {
  assert.equal(agentInitial("gemini-2"), "G");
  assert.equal(agentInitial("_bot"), "B");
  assert.equal(agentInitial("42agent"), "4");
  assert.equal(agentInitial("élan"), "É");
  assert.equal(agentInitial("--"), "?");
  assert.equal(agentInitial(undefined), "?");
});

const texts = (svg) =>
  svg.children.filter((c) => c.tag === "text").map((c) => c.textContent);

test("agentLogo is a decorative monochrome inline SVG per kind", () => {
  for (const [name, kind] of [
    ["claude-code", "claude"],
    ["grok-4", "grok"],
    ["codex", "codex"],
    ["gemini", "generic"],
  ]) {
    const svg = agentLogo(name);
    assert.equal(svg.tag, "svg");
    assert.equal(svg.ns, "http://www.w3.org/2000/svg");
    assert.equal(svg.attrs.class, `agent-logo agent-${kind}`);
    assert.equal(svg.attrs.viewBox, "0 0 16 16");
    assert.equal(svg.attrs["aria-hidden"], "true");
    assert.equal(svg.attrs.stroke, "currentColor");
    assert.ok(svg.children.length > 0, name);
    for (const part of svg.children)
      for (const paint of ["fill", "stroke"])
        assert.ok(
          [undefined, "none", "currentColor"].includes(part.attrs[paint]),
          `${name}: ${part.tag} ${paint} is monochrome`,
        );
  }
});

test("agentLogo draws the Claude spark, monograms for Grok and Codex, the initial otherwise", () => {
  const claude = agentLogo("claude-code");
  assert.deepEqual(texts(claude), []);
  assert.ok(claude.children.every((c) => c.tag === "line"));
  assert.deepEqual(texts(agentLogo("grok-4")), ["G"]);
  assert.deepEqual(texts(agentLogo("codex")), ["C"]);
  const other = agentLogo("gemini");
  assert.deepEqual(texts(other), ["G"]);
  assert.ok(
    other.children.some((c) => c.tag === "circle"),
    "a head, not a tile",
  );
  assert.deepEqual(texts(agentLogo("")), ["?"]);
});
