// Tests for a card's steps on the board: what the card, its tile and Repo setup
// show of them, who an unpicked card waits for, and setting and clearing them
// in both forms, on the fake DOM and API.
import { test } from "node:test";
import assert from "node:assert/strict";

import { ApiError } from "../../static/js/lib/api.js";
import { cardFace } from "../../static/js/views/board.js";
import {
  editPatch,
  editValues,
  fields,
  show,
} from "../../static/js/views/card.js";
import {
  assignField,
  checkSteps,
  fieldMessage,
  render,
} from "../../static/js/views/create.js";
import { rulesSection } from "../../static/js/views/settings.js";
import { DEFAULT_RULES, createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { settle, settleAll, tipOf } from "../support/helpers.js";

const REPO = "3F9A1B2C";
const KEY = `CO-${REPO}-1`;
const pick = { at: "2026-12-01T00:00:00Z", agent: "claude-1" };
const RULES = {
  ...DEFAULT_RULES,
  steps: {
    plan: { model: "opus", skills: ["wisdom:architecture"] },
    verify: { agent: "codex", model: "gpt-5", skills: [] },
  },
};

// The forms read their fields with FormData, which the fake DOM has none of.
function fakeFormData() {
  const real = globalThis.FormData;
  globalThis.FormData = class {
    constructor(form) {
      const picked = (n) =>
        n.children.find((o) => o.attrs?.selected !== undefined);
      this.map = new Map(
        [...form.querySelectorAll("[name]")]
          .filter((n) => n.attrs.type !== "checkbox" && !n.disabled)
          .map((n) => [
            n.attrs.name,
            n.value || (n.attrs.value ?? picked(n)?.attrs.value ?? ""),
          ]),
      );
    }
    get(name) {
      return this.map.get(name) ?? null;
    }
    [Symbol.iterator]() {
      return this.map[Symbol.iterator]();
    }
  };
  return () => (globalThis.FormData = real);
}

// Runs fn with card 1, as `card` says, open in the modal.
async function withCard(card, fn, { rules } = {}) {
  const { doc, uninstall } = installDom();
  const restore = fakeFormData();
  const api = createFakeApi({
    repos: [{ hash: REPO, name: "cmj/cardout" }],
    rules: rules ? { [REPO]: rules } : {},
    cards: [
      { id: 1, key: KEY, repo: REPO, type: "task", subject: "one", ...card },
    ].concat(card.children ?? []),
  });
  const toasts = [];
  show(
    {
      api,
      session: null,
      route: { params: { key: KEY }, query: new URLSearchParams() },
      go() {},
      toast: (...a) => toasts.push(a),
    },
    { base: "#/board" },
  );
  await settleAll();
  const dialog = doc.body.querySelector("dialog.card-modal");
  // The card's facts, term → text.
  const facts = () =>
    Object.fromEntries(
      [...dialog.querySelectorAll(".fields > div")].map((d) =>
        d.children.map((c) => c.textContent),
      ),
    );
  const edit = async () => {
    dialog.querySelector('[data-action="edit"]').click();
    await settleAll();
    return dialog.querySelector(".card-edit");
  };
  const save = async (form) => {
    await form.listeners.submit[0].fn({ preventDefault() {} });
    await settleAll();
  };
  try {
    await fn({ doc, api, dialog, facts, edit, save, toasts });
  } finally {
    dialog.close();
    restore();
    uninstall();
  }
}

const input = (form, name) => form.querySelector(`[name="${name}"]`);
const patches = (api) => api.calls.filter((c) => c.method === "updateCard");

test("the card shows its own steps, the current one with its source and who it waits for", () =>
  withCard(
    {
      status: "queued",
      steps: {
        plan: { agent: "claude", skills: ["wisdom:plan", "wisdom:spec"] },
        verify: { skills: [] },
      },
    },
    ({ facts, dialog }) => {
      const f = facts();
      assert.equal(f.Holder, "NobodyWaiting for claude agents");
      assert.equal(
        f["Current step"],
        "PlanFor claude agentsset for this step on the cardSkills: wisdom:plan, wisdom:specreported before the card leaves this step",
      );
      assert.equal(
        f["Steps set on this card"],
        "PlanFor claude agentsSkills: wisdom:plan, wisdom:specVerifyFor any agentNo skills",
      );
      assert.equal(dialog.querySelectorAll(".step-line").length, 3);
    },
  ));

test("a repository's step names its source, and the card's own agent wins over it", async () => {
  await withCard(
    { status: "verifying" },
    ({ facts }) => {
      const f = facts();
      assert.equal(f.Holder, "NobodyWaiting for codex agents on model gpt-5");
      assert.equal(
        f["Current step"],
        "VerifyFor codex agents on model gpt-5from the repository's rules",
      );
      assert.equal(f["Steps set on this card"], undefined);
    },
    { rules: RULES },
  );
  await withCard(
    {
      status: "queued",
      agent: "grok",
      steps: { verify: { model: "haiku" } },
    },
    ({ facts }) => {
      const f = facts();
      assert.equal(f.Holder, "NobodyWaiting for grok agents");
      assert.match(
        f["Current step"],
        /^PlanFor grok agentsfrom the card's own agent and model/,
      );
    },
    { rules: RULES },
  );
});

test("a picked card shows its holder and waits for nobody", () =>
  withCard(
    { status: "processing", pick, steps: { process: { model: "sonnet" } } },
    ({ facts }) => {
      const f = facts();
      assert.match(f.Holder, /^Picked at .* by claude-1/);
      assert.doesNotMatch(f.Holder, /Waiting/);
      assert.match(f["Current step"], /^ProcessFor any agent on model sonnet/);
    },
  ));

test("a passed card is in no step: it keeps only the steps it sets", () =>
  withCard(
    {
      status: "verifying",
      passedAt: "2026-12-01T00:00:00Z",
      steps: { verify: { agent: "codex" } },
    },
    ({ facts }) => {
      const f = facts();
      assert.equal(f.Holder, "Nobody");
      assert.equal(f["Current step"], undefined);
      assert.equal(f["Steps set on this card"], "VerifyFor codex agents");
    },
  ));

test("a goal in verifying says who it waits for, though its status is derived", () => {
  const goal = {
    key: KEY,
    type: "epic",
    status: "verifying",
    derived: true,
    subject: "goal",
    step: {
      name: "verify",
      agent: "codex",
      model: null,
      source: "rules",
      skills: [],
      enforced: false,
    },
  };
  const { uninstall } = installDom();
  try {
    assert.match(
      fields(goal).textContent,
      /^HolderNobodyWaiting for codex agents/,
    );
    assert.equal(fields({ ...goal, step: null }).textContent, "");
    // Queued only because its cards are: in no step, so it waits for nobody.
    assert.doesNotMatch(
      fields({ ...goal, status: "queued", step: null }).textContent,
      /Waiting/,
    );
  } finally {
    uninstall();
  }
});

test("a tile says who an unpicked card waits for, only when its step names one", () => {
  const { uninstall } = installDom();
  try {
    const base = { key: KEY, type: "task", status: "queued", subject: "s" };
    const step = (over) => ({
      name: "plan",
      agent: null,
      model: null,
      source: "",
      skills: [],
      enforced: false,
      ...over,
    });
    const mark = (card) => cardFace(card).querySelector(".assign-mark");
    const codex = step({ agent: "codex", source: "rules" });
    const waiting = mark({ ...base, step: codex });
    assert.equal(tipOf(waiting), "Waiting for codex agents");
    assert.equal(waiting.attrs["aria-label"], "Waiting for codex agents");
    assert.match(waiting.children[0].attrs.class, /agent-codex/);
    const model = mark({
      ...base,
      step: step({ model: "opus", source: "step" }),
    });
    assert.equal(tipOf(model), "Waiting for an agent on model opus");
    assert.match(model.children[0].attrs.class, /icon-model/);
    assert.equal(mark({ ...base, step: codex, pick }), null, "picked");
    assert.equal(
      mark({ ...base, step: step({ skills: ["a"], enforced: true }) }),
      null,
      "a step of skills alone is for any agent",
    );
    // Without steps the tile is the one it always was.
    const own = { ...base, agent: "codex", model: "gpt-5" };
    const plain = step({ agent: "codex", model: "gpt-5", source: "card" });
    assert.equal(tipOf(mark({ ...own, step: plain })), tipOf(mark(own)));
    assert.equal(mark({ ...base, step: step() }), null);
  } finally {
    uninstall();
  }
});

test("a card without steps shows the facts it always did", () =>
  withCard({ status: "queued", agent: "codex" }, ({ facts }) => {
    assert.deepEqual(facts(), { Holder: "Nobody", Agent: "codex" });
  }));

test("card and rule text stays text", () =>
  withCard(
    { status: "queued", steps: { plan: { model: "<img src=x>" } } },
    ({ facts, dialog }) => {
      assert.match(facts().Holder, /<img src=x>/);
      assert.equal(dialog.querySelector("img"), null);
    },
  ));

test("the edit form sets steps, keeps the others and clears them", () =>
  withCard(
    {
      status: "queued",
      steps: { plan: { model: "opus" }, verify: { skills: [] } },
    },
    async ({ api, edit, save }) => {
      let form = await edit();
      assert.equal(input(form, "steps.plan.model").value, "opus");
      assert.notEqual(form.querySelector(".step-fields").attrs.open, undefined);
      const none = input(form, "steps.verify.none");
      assert.equal(none.checked, true);
      assert.equal(input(form, "steps.verify.skills").disabled, true);
      input(form, "steps.process.agent").value = " Codex ";
      input(form, "steps.process.skills").value = "wisdom:code, wisdom:commit";
      await save(form);
      assert.deepEqual(patches(api).at(-1).args[1], {
        steps: {
          plan: { model: "opus" },
          process: { agent: "codex", skills: ["wisdom:code", "wisdom:commit"] },
          verify: { skills: [] },
        },
      });

      form = await edit();
      for (const name of ["plan.model", "process.agent", "process.skills"])
        input(form, `steps.${name}`).value = "";
      const box = input(form, "steps.verify.none");
      box.checked = false;
      box.dispatchEvent({ type: "change" });
      assert.equal(input(form, "steps.verify.skills").disabled, false);
      await save(form);
      assert.deepEqual(patches(api).at(-1).args[1], { steps: null });
      assert.equal((await api.getCard(KEY)).steps, undefined);
    },
  ));

const openWithPlan = { status: "queued", steps: { plan: { agent: "codex" } } };
const remotely = (api, steps) =>
  api.remote.quiet(() => api.updateCard(KEY, { steps }));

for (const live of [true, false])
  test(`a save keeps the steps another person set while the form was open, ${live ? "seen live" : "unseen by the page"}`, () =>
    withCard(openWithPlan, async ({ api, edit, save }) => {
      const form = await edit();
      await remotely(api, {
        plan: { agent: "codex", model: "gpt-5" },
        verify: { agent: "grok" },
      });
      if (live) {
        api.remote.live();
        await settleAll();
      }
      input(form, "steps.plan.agent").value = "claude";
      await save(form);
      assert.deepEqual((await api.getCard(KEY)).steps, {
        plan: { agent: "claude", model: "gpt-5" },
        verify: { agent: "grok" },
      });
    }));

test("the typed value wins over a remote edit of the same field, and a clear leaves the rest", async () => {
  await withCard(openWithPlan, async ({ api, edit, save }) => {
    const form = await edit();
    await remotely(api, { plan: { agent: "grok" } });
    input(form, "steps.plan.agent").value = "claude";
    await save(form);
    assert.deepEqual((await api.getCard(KEY)).steps, {
      plan: { agent: "claude" },
    });
  });
  await withCard(openWithPlan, async ({ api, edit, save }) => {
    const form = await edit();
    await remotely(api, { verify: { skills: [] } });
    input(form, "steps.plan.agent").value = "";
    await save(form);
    assert.deepEqual((await api.getCard(KEY)).steps, {
      verify: { skills: [] },
    });
  });
});

test("a failed read before the save sends nothing and keeps what was typed", () =>
  withCard(openWithPlan, async ({ api, dialog, edit, save }) => {
    const form = await edit();
    const agent = input(form, "steps.plan.agent");
    agent.value = "claude";
    const { getCard } = api;
    api.getCard = async () => {
      throw new ApiError("network", "the server cannot be reached", 0);
    };
    await save(form);
    assert.equal(patches(api).length, 0);
    assert.equal(dialog.querySelector(".card-edit"), form);
    assert.equal(
      form.querySelector(".form-error").textContent,
      "The server cannot be reached",
    );
    assert.equal(agent.value, "claude");
    api.getCard = getCard;
    await save(form);
    assert.deepEqual((await api.getCard(KEY)).steps, {
      plan: { agent: "claude" },
    });
  }));

test("a skill listed twice is refused beside its field, whatever separates them", () =>
  withCard({ status: "queued" }, async ({ api, edit, save }) => {
    const form = await edit();
    const skills = input(form, "steps.plan.skills");
    skills.value = "wisdom:plan，wisdom:spec、wisdom:plan";
    await save(form);
    assert.equal(
      form.querySelector('[id="edit-steps.plan.skills-error"]').textContent,
      "Skills lists wisdom:plan twice",
    );
    assert.equal(skills.value, "wisdom:plan，wisdom:spec、wisdom:plan");
    skills.value = "wisdom:plan，wisdom:spec、wisdom:test";
    await save(form);
    assert.deepEqual((await api.getCard(KEY)).steps, {
      plan: { skills: ["wisdom:plan", "wisdom:spec", "wisdom:test"] },
    });
  }));

test("an untouched form sends no steps, whatever the card has", () => {
  for (const steps of [
    undefined,
    { plan: { agent: "codex" }, verify: { skills: [] } },
  ]) {
    const card = { subject: "s", type: "task", steps };
    assert.deepEqual(editPatch(card, editValues(card)), {});
  }
});

test("a refused step is said beside its field and keeps what was typed", () =>
  withCard({ status: "queued" }, async ({ doc, api, dialog, edit, save }) => {
    const form = await edit();
    const details = form.querySelector(".step-fields");
    assert.equal(details.attrs.open, undefined, "folded without steps");
    const skills = input(form, "steps.verify.skills");
    skills.value = "bad.name";
    // A live redraw keeps the form, its text and its focus.
    skills.focus();
    await api.comment(KEY, "meanwhile");
    await settleAll();
    assert.equal(dialog.querySelector(".card-edit"), form);
    assert.equal(doc.activeElement, skills);
    await save(form);
    assert.equal(dialog.querySelector(".card-edit"), form);
    assert.equal(skills.value, "bad.name");
    assert.equal(skills.attrs["aria-invalid"], "true");
    assert.equal(details.open, true);
    assert.equal(doc.activeElement, skills);
    assert.match(
      form.querySelector('[id="edit-steps.verify.skills-error"]').textContent,
      /^Skills must list skill names/,
    );
  }));

test("a bad agent or model of a step is refused before it is sent", () =>
  withCard({ status: "queued" }, async ({ api, edit, save }) => {
    const form = await edit();
    input(form, "steps.plan.agent").value = "co dex";
    await save(form);
    assert.equal(patches(api).length, 0);
    assert.match(
      form.querySelector('[id="edit-steps.plan.agent-error"]').textContent,
      /^Agent must start with a letter/,
    );
  }));

test("a read-only visitor sees the steps; the server refuses the edit and the form stays", async () => {
  const steps = { plan: { agent: "codex" } };
  await withCard({ status: "queued", steps }, async (m) => {
    assert.match(m.facts().Holder, /Waiting for codex agents/);
    m.api.updateCard = async () => {
      throw new ApiError(
        "forbidden",
        "read-only access to repository 3F9A1B2C",
        403,
      );
    };
    const form = await m.edit();
    input(form, "steps.plan.agent").value = "grok";
    await m.save(form);
    assert.equal(
      form.querySelector(".form-error").textContent,
      "Read-only access to repository 3F9A1B2C",
    );
    assert.equal(input(form, "steps.plan.agent").value, "grok");
  });
  // A merged card takes no edit from anybody.
  await withCard({ status: "merged", steps }, ({ dialog, facts }) => {
    assert.equal(dialog.querySelector('[data-action="edit"]'), null);
    assert.equal(facts()["Steps set on this card"], "PlanFor codex agents");
  });
});

test("the create form files a card with steps, and says a refusal beside the field", async () => {
  const { doc, uninstall } = installDom();
  const restore = fakeFormData();
  try {
    const api = createFakeApi({ repos: [{ hash: REPO, name: "a" }] });
    const root = doc.createElement("dialog");
    doc.body.append(root);
    const made = [];
    render(root, { api, toast() {}, onCreated: (c) => made.push(c) });
    await settle();
    const form = root.querySelector(".create-form");
    for (const [name, value] of [
      ["repo", REPO],
      ["type", "task"],
      ["subject", "s"],
      ["place", "bottom"],
      ["steps.plan.model", "opus"],
      ["steps.plan.skills", "bad.name"],
    ])
      input(form, name).value = value;
    const submit = () =>
      form.listeners.submit[0].fn({ preventDefault() {}, currentTarget: form });
    await submit();
    assert.equal(made.length, 0);
    assert.equal(form.querySelector(".create-more").open, true);
    assert.equal(form.querySelector(".step-fields").open, true);
    const skills = input(form, "steps.plan.skills");
    assert.equal(doc.activeElement, skills);
    assert.equal(skills.value, "bad.name");
    skills.value = "wisdom:plan";
    await submit();
    assert.deepEqual(made[0].steps, {
      plan: { model: "opus", skills: ["wisdom:plan"] },
    });
    for (const name of ["steps.plan.model", "steps.plan.skills"])
      input(form, name).value = "";
    await submit();
    const sent = api.calls.filter((c) => c.method === "createCard").at(-1);
    assert.ok(!("steps" in sent.args[0]), "none set, none sent");
  } finally {
    restore();
    uninstall();
  }
});

test("a server message finds its step's field, whatever else it names", () => {
  assert.equal(
    assignField("steps.plan.skills lists branch twice"),
    "steps.plan.skills",
  );
  assert.equal(
    fieldMessage("steps.plan.skills lists branch twice"),
    "Skills lists branch twice",
  );
  assert.equal(assignField("steps.land.agent is unknown"), null);
  assert.deepEqual(checkSteps(null), {});
});

test("Repo setup shows each step with its source once the repository sets one", () => {
  const { uninstall } = installDom();
  try {
    const rows = (rules) =>
      [...rulesSection(rules, REPO).querySelectorAll(".rules-row")]
        .map((row) => row.children.map((c) => c.textContent))
        .filter(([, , key]) => key.startsWith("agents.steps"));
    const sources = {
      "agents.steps.plan": "home",
      "agents.steps.process": "built-in",
      "agents.steps.verify": "repo",
    };
    assert.deepEqual(rows({ ...RULES, sources }), [
      [
        "Plan step",
        "For any agent on model opuswisdom:architecture",
        "agents.steps.plan home",
      ],
      ["Process step", "Not set", "agents.steps.process built-in"],
      [
        "Verify step",
        "For codex agents on model gpt-5No skills",
        "agents.steps.verify repo",
      ],
    ]);
    assert.deepEqual(rows({ ...DEFAULT_RULES, sources }), []);
  } finally {
    uninstall();
  }
});
