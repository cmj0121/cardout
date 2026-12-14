// Tests for repourl.js: the host and owner/repo read from a typed git URL.
import { test } from "node:test";
import assert from "node:assert/strict";

import { parseRepoURL } from "../../static/js/lib/repourl.js";

test("parseRepoURL reads the host and owner/repo of https, ssh and scp-style URLs", () => {
  for (const raw of [
    "https://github.com/cmj0121/cardout",
    " https://GitHub.com/cmj0121/cardout.GIT ",
    "https://github.com/cmj0121/cardout.git/",
    "ssh://git@github.com:22/cmj0121/cardout.git",
    "git@github.com:cmj0121/cardout.git",
  ])
    assert.deepEqual(
      parseRepoURL(raw),
      { host: "github.com", github: true, displayName: "cmj0121/cardout" },
      raw,
    );
  assert.deepEqual(parseRepoURL("git@GitLab.com:Group/Sub/Repo.git"), {
    host: "gitlab.com",
    github: false,
    displayName: "Sub/Repo",
  });
});

test("parseRepoURL is null without a host and two path segments", () => {
  for (const raw of [
    "",
    "cardout",
    "me/demo",
    "/tmp/repo",
    "https://github.com/o",
  ])
    assert.equal(parseRepoURL(raw), null, raw);
});
