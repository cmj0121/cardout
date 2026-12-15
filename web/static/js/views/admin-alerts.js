// The CardOut admin's Alerts tab (#/admin/alerts): which channels tell the admins what happens
// on the server, Slack and Telegram, set in the server's environment alone, so the tab names
// the settings and never shows their values. Send a test posts one message to each channel
// that is on and writes each one's result into its row; the server takes one test every 10 s.
import { h, iconAction, setBusy } from "../lib/dom.js";
import { t, tn } from "../lib/i18n.js";
import { facts, fill, section } from "./admin.js";
import { sentence } from "./create.js";

// The channels the server knows, each with the environment settings that turn it on.
export const CHANNELS = {
  slack: ["CARDOUT_ALERT_SLACK_WEBHOOK"],
  telegram: ["CARDOUT_ALERT_TELEGRAM_TOKEN", "CARDOUT_ALERT_TELEGRAM_CHAT"],
};
// The wait a 429 without Retry-After is read as: the server's repeat limit.
const TEST_EVERY_S = 10;

// A channel's name as the tab shows it.
export function channelName(channel) {
  const key = `admin.alerts.channel.${channel}`;
  const text = t(key);
  return text === key ? channel : text;
}

// One channel's test result as a sentence: delivered, or why not.
export function resultText({ ok, reason }) {
  if (ok) return t("admin.alerts.result.ok");
  const key = `admin.alerts.reason.${reason}`;
  const text = t(key);
  return text === key ? t("admin.alerts.unknownReason", { reason }) : text;
}

const envList = (names) =>
  h(
    "span",
    { class: "admin-alert-env" },
    names.map((name) => h("code", {}, name)),
  );

// A channel's row: its name, whether it is on and the settings that turn it on; result is
// where its test's outcome is written.
function channelRow(channel, on) {
  const result = h("p", {
    class: "admin-alert-result",
    id: `admin-alert-result-${channel}`,
  });
  const node = h(
    "li",
    {
      class: `admin-row admin-alert ${on ? "admin-alert-on" : "admin-alert-off"}`,
      "data-channel": channel,
    },
    h(
      "div",
      { class: "admin-main" },
      h("strong", { class: "admin-name" }, channelName(channel)),
      h(
        "span",
        { class: "admin-meta admin-alert-state" },
        t(on ? "admin.alerts.on" : "admin.alerts.off"),
      ),
      facts([[t("admin.alerts.settings"), envList(CHANNELS[channel] ?? [])]]),
      result,
    ),
  );
  return { node, result };
}

export function alertsSection({ api }) {
  const slot = h("div", { class: "admin-alerts" });
  const node = section(
    "admin-alerts",
    t("admin.alerts.title"),
    h("p", { class: "setup-text" }, t("admin.alerts.text")),
    slot,
  );

  function draw({ channels = [] }) {
    const names = [...new Set([...Object.keys(CHANNELS), ...channels])];
    const rows = new Map(
      names.map((ch) => [ch, channelRow(ch, channels.includes(ch))]),
    );
    const list = h(
      "ul",
      { class: "admin-list", "aria-label": t("admin.alerts.title") },
      [...rows.values()].map((r) => r.node),
    );
    if (channels.length === 0)
      return [
        list,
        h(
          "p",
          { class: "setup-text admin-alerts-none" },
          t("admin.alerts.none"),
        ),
      ];

    const status = h("p", {
      class: "admin-alerts-status",
      id: "admin-alerts-status",
      role: "status",
    });
    const send = iconAction("button", {
      name: "bell",
      label: t("admin.alerts.test"),
      className: "icon-button-primary icon-button-labelled",
      "aria-describedby": "admin-alerts-hint admin-alerts-status",
      onClick: () => test(),
    });

    async function test() {
      setBusy(send, true);
      status.textContent = "";
      status.classList.remove("admin-alerts-error");
      for (const { node, result } of rows.values()) {
        result.textContent = "";
        node.classList.remove("admin-alert-ok", "admin-alert-failed");
      }
      try {
        const { results = [] } = await api.testAlerts();
        for (const r of results) {
          const row = rows.get(r.channel);
          if (!row) continue;
          row.result.textContent = resultText(r);
          row.node.classList.add(
            r.ok ? "admin-alert-ok" : "admin-alert-failed",
          );
        }
        status.textContent = tn("admin.alerts.sent", results.length, {
          ok: results.filter((r) => r.ok).length,
        });
      } catch (err) {
        status.classList.add("admin-alerts-error");
        status.textContent =
          err.status === 429
            ? tn("admin.alerts.wait", err.retryAfter ?? TEST_EVERY_S)
            : sentence(err.message);
      } finally {
        setBusy(send, false);
      }
    }

    return [
      list,
      h(
        "div",
        { class: "setup-actions admin-alerts-actions" },
        send,
        h(
          "p",
          { class: "field-hint", id: "admin-alerts-hint" },
          t("admin.alerts.testText"),
        ),
      ),
      status,
    ];
  }

  return { node, load: () => fill(slot, () => api.alertChannels(), draw) };
}
