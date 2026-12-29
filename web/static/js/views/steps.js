// A card's steps (plan, process, verify) in words: who works each, the skills
// it runs, where that comes from, and who an unpicked card waits for.
import { h } from "../lib/dom.js";
import { t } from "../lib/i18n.js";
import { STEPS } from "../lib/model.js";
import { activePick } from "../lib/rules.js";

export const stepName = (name) => t(`step.${name}`);

// An agent and model said under `key`: step.for or step.waits, each in a form
// for both, for one of them alone, and step.for for neither.
const pairText = (key, { agent, model }) =>
  t(
    `${key}.${agent && model ? "both" : agent ? "agent" : model ? "model" : "any"}`,
    {
      agent,
      model,
    },
  );

// The card's current step (the server's `step`) when a step setting has a say
// in it, else null: a card with no steps, in a repository with none, is in a
// step too, and only its own agent and model matter there.
export function stepShown(card) {
  const { step } = card;
  const set =
    card.steps || step?.enforced || ["step", "rules"].includes(step?.source);
  return step && set ? step : null;
}

// Who an unpicked card waits for, or null: it is held, or its step names
// neither an agent nor a model.
export function waitsFor(card) {
  const step = stepShown(card);
  if (!step || activePick(card) || !(step.agent || step.model)) return null;
  return pairText("step.waits", step);
}

const note = (text) => h("span", { class: "stack-note" }, text);

// One step: its name, who works it and its skills; `skills` null says nothing
// of them. source and enforced are the current step's.
function stepLine(name, { agent, model, skills, source, enforced }) {
  return h(
    "div",
    { class: "step-line", dataset: { step: name } },
    h("strong", {}, stepName(name)),
    h("span", {}, pairText("step.for", { agent, model })),
    source && note(t(`step.source.${source}`)),
    skills &&
      h(
        "span",
        { class: "step-skills" },
        skills.length > 0
          ? t("step.skills", { skills: skills.join(t("list.sep")) })
          : t("step.noSkills"),
      ),
    enforced && note(t("step.enforced")),
  );
}

// The current step of `card`, resolved, with where its agent and model come from.
export const currentStep = (step) =>
  stepLine(step.name, {
    ...step,
    skills: step.skills.length > 0 ? step.skills : null,
  });

// The steps a card sets itself, each as it was set.
export const ownSteps = (steps) =>
  STEPS.filter((name) => steps[name]).map((name) =>
    stepLine(name, steps[name]),
  );

// Who a repository's step is for, for its rules list.
export const stepFor = (set) => pairText("step.for", set);
