// The workspace's plan and how much of it is used, for any of its members. Only a CardOut
// admin changes a plan, so the section only reads.
import { h } from "../lib/dom.js";
import { formatDate, t } from "../lib/i18n.js";

// One usage line: "2 of 3", or "5 (no limit)" when the plan sets none.
export function usageText(used, max) {
  return max == null
    ? t("plan.unlimitedOf", { used })
    : t("plan.of", { used, max });
}

// Whether used has reached max; never for no limit.
export const full = (used, max) => max != null && used >= max;

// The rows the section shows for /plan's answer.
export function planRows(plan) {
  const p = plan.plan;
  const u = plan.usage;
  return [
    { key: "repos", used: u.repos, max: p.maxRepos },
    { key: "members", used: u.members, max: p.maxMembers },
    { key: "cards", used: u.cards, max: p.maxCards },
  ].map((r) => ({
    label: t(`plan.${r.key}`),
    text: usageText(r.used, r.max),
    full: full(r.used, r.max),
  }));
}

// The workspace's state: ok, grace (until when) or read only.
export function stateText(plan) {
  if (plan.state === "grace" && plan.graceUntil)
    return t("plan.state.graceUntil", { at: formatDate(plan.graceUntil) });
  return t(`plan.state.${plan.state ?? "ok"}`);
}

const field = (label, value, cls) =>
  h("div", cls ? { class: cls } : {}, h("dt", {}, label), h("dd", {}, value));

export function planSection(plan) {
  return h(
    "section",
    { class: "setup-section", "aria-labelledby": "setup-plan" },
    h("h2", { class: "setup-title", id: "setup-plan" }, t("plan.title")),
    h("p", { class: "setup-text" }, t("plan.text")),
    h(
      "dl",
      { class: "fields setup-fields plan-fields" },
      field(t("plan.name"), h("code", {}, plan.plan.name)),
      planRows(plan).map((r) =>
        field(r.label, r.text, r.full ? "plan-full" : null),
      ),
      field(t("plan.state"), stateText(plan)),
    ),
  );
}

const DAY = 24 * 60 * 60 * 1000;

// Whole days left of the grace period at now (ms), counting a part day as one; 0 once it ended.
export function graceDaysLeft(graceUntil, now = Date.now()) {
  const end = Date.parse(graceUntil);
  if (Number.isNaN(end)) return 0;
  return Math.max(0, Math.ceil((end - now) / DAY));
}

// The banner over every view while the workspace is over its plan: a warning with the days
// left in grace, an alert while it is read only; null while it is within its plan.
export function planBanner(plan, now = Date.now()) {
  if (plan?.state === "grace") {
    const days = plan.graceUntil ? graceDaysLeft(plan.graceUntil, now) : null;
    return h(
      "div",
      { class: "plan-banner plan-banner-grace", role: "status" },
      h("strong", {}, t("plan.banner.grace")),
      " ",
      days == null
        ? t("plan.banner.graceText")
        : t(days === 1 ? "plan.banner.graceDay" : "plan.banner.graceDays", {
            days,
          }),
    );
  }
  if (plan?.state === "read_only")
    return h(
      "div",
      { class: "plan-banner plan-banner-read-only", role: "alert" },
      h("strong", {}, t("plan.banner.readOnly")),
      " ",
      t("plan.banner.readOnlyText"),
    );
  return null;
}
