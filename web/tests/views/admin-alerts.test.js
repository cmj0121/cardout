// Tests for views/admin-alerts.js: the CardOut admin's Alerts tab, which channels are on without
// their settings' values, what to set with none, and Send a test with each channel's result, the
// server's repeat limit and a refused test.
import { afterEach, test } from "node:test";
import assert from "node:assert/strict";

import { createFakeApi } from "../support/fake-api.js";
import { installDom } from "../support/fake-dom.js";
import { setLocale } from "../../static/js/lib/i18n.js";
import { parse } from "../../static/js/lib/router.js";
import { render } from "../../static/js/views/admin.js";
import { channelName, resultText } from "../../static/js/views/admin-alerts.js";
import { settleAll as settle } from "../support/helpers.js";

afterEach(() => setLocale("en"));

const ADMIN = { authEnabled: true, user: { login: "root", admin: true } };
const START = Date.parse("2026-12-15T08:00:00Z");

// A fake API whose clock is clock.at, in ms.
function fakeApi(alerts, clock = { at: START }) {
  return createFakeApi({
    session: ADMIN,
    alerts,
    now: () => new Date(clock.at).toISOString(),
  });
}

async function mount(t, api) {
  const dom = installDom();
  t.after(dom.uninstall);
  const root = dom.doc.createElement("div");
  dom.doc.body.append(root);
  const stop = render(root, {
    api,
    route: parse("#/admin/alerts"),
    toast: () => {},
    setHash: () => {},
    delay: 0,
  });
  t.after(stop);
  await settle();
  return { root, panel: root.querySelector("#setup-panel-alerts") };
}

const row = (panel, channel) =>
  panel.querySelector(`li[data-channel=${channel}]`);
const sendButton = (panel) =>
  [...panel.querySelectorAll("button")].find(
    (b) => b.attrs["aria-label"] === "Send a test",
  );

test("channelName and resultText name each channel and reason, and an unknown one", () => {
  assert.equal(channelName("slack"), "Slack");
  assert.equal(channelName("pager"), "pager");
  assert.equal(resultText({ ok: true, reason: "" }), "Delivered");
  assert.equal(
    resultText({ ok: false, reason: "refused" }),
    "Refused: check the webhook URL, or the bot token and chat.",
  );
  assert.equal(
    resultText({ ok: false, reason: "timeout" }),
    "No answer in time.",
  );
  assert.equal(
    resultText({ ok: false, reason: "odd" }),
    "Not delivered (odd).",
  );
  setLocale("zh-TW");
  assert.equal(resultText({ ok: true, reason: "" }), "已送達");
});

test("the Alerts tab shows which channels are on and names their settings, never their values", async (t) => {
  const api = fakeApi({ channels: ["slack"], reasons: {} });
  const { root, panel } = await mount(t, api);
  assert.equal(
    root.querySelector("#setup-tab-alerts").attrs["aria-selected"],
    "true",
  );
  assert.equal(panel.querySelector("h2").textContent, "Alert channels");
  const slack = row(panel, "slack");
  const telegram = row(panel, "telegram");
  assert.ok(slack.classList.contains("admin-alert-on"));
  assert.ok(telegram.classList.contains("admin-alert-off"));
  assert.equal(slack.querySelector(".admin-alert-state").textContent, "On");
  assert.equal(telegram.querySelector(".admin-alert-state").textContent, "Off");
  assert.deepEqual(
    [...telegram.querySelectorAll("code")].map((c) => c.textContent),
    ["CARDOUT_ALERT_TELEGRAM_TOKEN", "CARDOUT_ALERT_TELEGRAM_CHAT"],
  );
  assert.deepEqual(
    [...slack.querySelectorAll("code")].map((c) => c.textContent),
    ["CARDOUT_ALERT_SLACK_WEBHOOK"],
  );
  // nothing on the page leads off the server
  assert.equal(panel.querySelectorAll("a").length, 0);
  assert.equal(panel.querySelector(".admin-alerts-none"), null);
  assert.deepEqual(
    api.calls.map((c) => c.method),
    ["alertChannels"],
  );
});

test("with no channel on, the tab says what to set and offers no test", async (t) => {
  const { panel } = await mount(t, fakeApi({ channels: [] }));
  assert.match(
    panel.querySelector(".admin-alerts-none").textContent,
    /No channel is on/,
  );
  assert.equal(panel.querySelectorAll(".admin-alert-on").length, 0);
  assert.equal(panel.querySelectorAll("code").length, 3);
  assert.equal(sendButton(panel), undefined);
  assert.equal(panel.querySelectorAll("a").length, 0);
});

test("Send a test writes each channel's result into its row, busy while in flight", async (t) => {
  const api = fakeApi({
    channels: ["slack", "telegram"],
    reasons: { telegram: "refused" },
  });
  const { panel } = await mount(t, api);
  const send = sendButton(panel);
  assert.equal(
    send.attrs["aria-describedby"],
    "admin-alerts-hint admin-alerts-status",
  );
  send.click();
  assert.equal(send.disabled, true);
  assert.equal(send.attrs["aria-busy"], "true");
  await settle();
  assert.equal(send.disabled, false);
  assert.equal(send.attrs["aria-busy"], undefined);
  const slack = row(panel, "slack");
  const telegram = row(panel, "telegram");
  assert.ok(slack.classList.contains("admin-alert-ok"));
  assert.equal(
    slack.querySelector(".admin-alert-result").textContent,
    "Delivered",
  );
  assert.ok(telegram.classList.contains("admin-alert-failed"));
  assert.match(
    telegram.querySelector(".admin-alert-result").textContent,
    /^Refused/,
  );
  const status = panel.querySelector("#admin-alerts-status");
  assert.equal(status.attrs.role, "status");
  assert.equal(status.textContent, "Test sent: 1 of 2 channels delivered it.");
  assert.ok(!status.classList.contains("admin-alerts-error"));
});

test("a repeat within 10 seconds says when to try again, and keeps the last results away", async (t) => {
  const clock = { at: START };
  const api = fakeApi({ channels: ["slack"], reasons: {} }, clock);
  const { panel } = await mount(t, api);
  const send = sendButton(panel);
  send.click();
  await settle();
  clock.at += 3000;
  send.click();
  await settle();
  const status = panel.querySelector("#admin-alerts-status");
  assert.equal(
    status.textContent,
    "A test went out moments ago. Try again in 7 seconds.",
  );
  assert.ok(status.classList.contains("admin-alerts-error"));
  assert.equal(
    row(panel, "slack").querySelector(".admin-alert-result").textContent,
    "",
  );
  assert.equal(send.disabled, false);
  clock.at += 6500;
  send.click();
  await settle();
  assert.equal(
    status.textContent,
    "A test went out moments ago. Try again in 1 second.",
  );
  clock.at += 1000;
  send.click();
  await settle();
  assert.equal(status.textContent, "Test sent: 1 of 1 channel delivered it.");
  assert.ok(!status.classList.contains("admin-alerts-error"));
  // each test sent is in the server-wide log, with its results
  const audit = await api.adminAudit();
  assert.deepEqual(
    audit.entries.map((e) => [e.action, e.detail]),
    [
      [
        "alerts.test",
        { results: [{ channel: "slack", ok: true, reason: "" }] },
      ],
      [
        "alerts.test",
        { results: [{ channel: "slack", ok: true, reason: "" }] },
      ],
    ],
  );
});

test("a 429 without Retry-After waits the server's 10 seconds; another refusal says why", async (t) => {
  const api = fakeApi({ channels: ["slack"] });
  api.testAlerts = async () => {
    throw Object.assign(new Error("rate limited"), { status: 429 });
  };
  const { panel } = await mount(t, api);
  const send = sendButton(panel);
  const status = panel.querySelector("#admin-alerts-status");
  send.click();
  await settle();
  assert.equal(
    status.textContent,
    "A test went out moments ago. Try again in 10 seconds.",
  );
  api.testAlerts = async () => {
    throw Object.assign(new Error("no alert channel is set"), { status: 409 });
  };
  send.click();
  await settle();
  assert.equal(status.textContent, "No alert channel is set");
  assert.equal(send.disabled, false);
});

test("a result for a channel the tab does not show is left out", async (t) => {
  const api = fakeApi({ channels: ["slack"] });
  api.testAlerts = async () => ({
    results: [
      { channel: "slack", ok: false, reason: "timeout" },
      { channel: "pager", ok: true, reason: "" },
    ],
  });
  const { panel } = await mount(t, api);
  sendButton(panel).click();
  await settle();
  assert.equal(
    row(panel, "slack").querySelector(".admin-alert-result").textContent,
    "No answer in time.",
  );
  assert.equal(
    panel.querySelector("#admin-alerts-status").textContent,
    "Test sent: 1 of 2 channels delivered it.",
  );
});

test("the Alerts tab reads in zh-TW", async (t) => {
  setLocale("zh-TW");
  const { root, panel } = await mount(t, fakeApi({ channels: ["telegram"] }));
  assert.equal(root.querySelector("#setup-tab-alerts").textContent, "通知");
  assert.equal(
    row(panel, "telegram").querySelector(".admin-alert-state").textContent,
    "已開啟",
  );
  assert.equal(sendButton(panel), undefined);
  assert.ok(
    [...panel.querySelectorAll("button")].some(
      (b) => b.attrs["aria-label"] === "傳送測試",
    ),
  );
});
