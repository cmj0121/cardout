const CARDOUT = "3F9A1B2C";
const WISDOM = "A7C04E91";

const human = { kind: "human", name: "cmj" };
const claude = { kind: "agent", name: "claude-code" };
const codex = { kind: "agent", name: "codex" };
const system = { kind: "system", name: "cardout" };

const ev = (at, actor, kind, text, extra = {}) => ({
  at,
  actor,
  kind,
  text,
  ...extra,
});
const move = (at, actor, from, to, text) =>
  ev(at, actor, "status", text, { from, to });

// Cards are listed per repository in rank order; key, repo and rank are derived.
const tree = {
  [CARDOUT]: [
    {
      id: 1,
      type: "epic",
      subject: "Service mode: hosted board for teams",
      summary:
        "Run CardOut as a shared service so a team can sign in and work one board per repository.",
      ac: [
        "Team members sign in with GitHub",
        "Each repository has its own board",
        "Agents reach the service over MCP",
      ],
      status: "planning",
      parent: null,
      activity: [
        ev("2026-11-02T09:12:00Z", human, "created", "Created epic"),
        move(
          "2026-11-03T10:40:00Z",
          claude,
          "initial",
          "planning",
          "Broke the epic into sign-in, board and export stories",
        ),
      ],
    },
    {
      id: 2,
      type: "story",
      subject: "Sign in with GitHub",
      summary:
        "Users authenticate with GitHub OAuth; the session identifies the human actor on every action.",
      ac: [
        "Sign-in redirects to GitHub and back",
        "Session survives a page reload",
        "Sign out clears the session",
      ],
      status: "processing",
      parent: 1,
      activity: [
        ev("2026-11-03T10:41:00Z", claude, "created", "Created story"),
        move(
          "2026-11-05T08:00:00Z",
          claude,
          "initial",
          "processing",
          "Plan approved; starting on the callback",
        ),
      ],
    },
    {
      id: 3,
      type: "task",
      subject: "Add OAuth callback handler",
      summary:
        "Handle /oauth/github/callback: verify state, exchange the code, create the session.",
      ac: [
        "Mismatched state is rejected",
        "A valid code creates a session",
        "Handler has unit tests",
      ],
      status: "verifying",
      parent: 2,
      pick: { agent: "claude-code", at: "2026-11-20T14:05:00Z" },
      branch: "feat/oauth-callback",
      pr: "https://github.com/cmj/cardout/pull/17",
      activity: [
        ev("2026-11-05T08:10:00Z", claude, "created", "Created task"),
        ev(
          "2026-11-20T14:05:00Z",
          claude,
          "pick",
          "picked at 2026-11-20T14:05:00Z by claude-code",
        ),
        move(
          "2026-11-20T14:06:00Z",
          claude,
          "initial",
          "processing",
          "Working on branch feat/oauth-callback",
        ),
        move(
          "2026-11-21T09:30:00Z",
          claude,
          "processing",
          "verifying",
          "Opened PR #17; running review",
        ),
      ],
    },
    {
      id: 4,
      type: "task",
      subject: "Store session in a signed cookie",
      summary:
        "Persist the session as an HMAC-signed cookie so the server stays stateless.",
      ac: [
        "Tampered cookies are rejected",
        "Cookie is HttpOnly, Secure and SameSite=Lax",
      ],
      status: "processing",
      parent: 2,
      pick: { agent: "codex", at: "2026-11-24T11:00:00Z" },
      branch: "feat/signed-session",
      activity: [
        ev("2026-11-05T08:12:00Z", claude, "created", "Created task"),
        ev(
          "2026-11-24T11:00:00Z",
          codex,
          "pick",
          "picked at 2026-11-24T11:00:00Z by codex",
        ),
        move(
          "2026-11-24T11:02:00Z",
          codex,
          "initial",
          "processing",
          "Working on branch feat/signed-session",
        ),
        ev(
          "2026-11-25T16:20:00Z",
          human,
          "comment",
          "Rotate the signing key from an env var, not a file.",
        ),
      ],
    },
    {
      id: 5,
      type: "bug",
      subject: "Callback drops ?next= after redirect",
      summary:
        "After sign-in the user always lands on the board instead of the page they asked for.",
      ac: [],
      status: "blocked",
      parent: 2,
      activity: [
        ev("2026-11-22T13:00:00Z", human, "created", "Created bug"),
        ev(
          "2026-11-23T09:00:00Z",
          claude,
          "pick",
          "picked at 2026-11-23T09:00:00Z by claude-code",
        ),
        move(
          "2026-11-23T09:01:00Z",
          claude,
          "initial",
          "blocked",
          "No acceptance criteria; which next values are allowed?",
        ),
      ],
    },
    {
      id: 6,
      type: "story",
      subject: "Board with five status columns",
      summary:
        "Show initial through merged as columns ordered by rank; blocked and closed as counted labels.",
      ac: [
        "Columns follow the global rank",
        "Blocked and closed open a standalone list",
      ],
      status: "merged",
      parent: 1,
      branch: "feat/board-columns",
      pr: "https://github.com/cmj/cardout/pull/12",
      activity: [
        ev("2026-11-03T10:42:00Z", claude, "created", "Created story"),
        move(
          "2026-11-10T15:00:00Z",
          claude,
          "verifying",
          "merged",
          "PR #12 merged",
        ),
      ],
    },
    {
      id: 7,
      type: "task",
      subject: "Render columns ordered by rank",
      summary: "Each column lists its cards in the repository's rank order.",
      ac: ["Moving a card updates every column"],
      status: "merged",
      parent: 6,
      branch: "feat/board-columns",
      pr: "https://github.com/cmj/cardout/pull/12",
      activity: [
        ev("2026-11-04T09:00:00Z", claude, "created", "Created task"),
        move(
          "2026-11-10T15:00:00Z",
          system,
          "verifying",
          "merged",
          "PR #12 merged",
        ),
      ],
    },
    {
      id: 8,
      type: "task",
      subject: "Drag cards between columns",
      summary:
        "Let humans change a card's status by dragging it across columns.",
      ac: ["Dropping on a column changes the status"],
      status: "closed",
      parent: 6,
      activity: [
        ev("2026-11-04T09:02:00Z", claude, "created", "Created task"),
        ev(
          "2026-11-06T10:00:00Z",
          human,
          "close",
          "Status changes go through card actions; dragging only reorders.",
          { from: "initial", to: "closed" },
        ),
      ],
    },
    {
      id: 9,
      type: "story",
      subject: "Export cards as CSV",
      summary:
        "Download the filtered card list as CSV for reporting outside CardOut.",
      ac: [
        "Export respects the active filters",
        "Cells starting with = + - @ are escaped",
      ],
      status: "initial",
      parent: 1,
      activity: [
        ev("2026-11-03T10:43:00Z", claude, "created", "Created story"),
      ],
    },
    {
      id: 10,
      type: "bug",
      subject: "Card key collides after repository rename",
      summary:
        "Renaming a repository recomputes its hash, so new cards reuse existing keys.",
      ac: ["The hash is fixed when the repository is first added"],
      status: "initial",
      parent: null,
      activity: [ev("2026-11-26T08:30:00Z", human, "created", "Created bug")],
    },
    {
      id: 11,
      type: "task",
      subject: "Document the pick label format",
      summary: "Describe 'picked at <time> by <agent>' in docs/agents.md.",
      ac: ["docs/agents.md shows an example label"],
      status: "planning",
      parent: null,
      pick: { agent: "claude-code", at: "2026-11-26T10:00:00Z" },
      activity: [
        ev("2026-11-25T17:00:00Z", human, "created", "Created task"),
        ev(
          "2026-11-26T10:00:00Z",
          claude,
          "pick",
          "picked at 2026-11-26T10:00:00Z by claude-code",
        ),
        move(
          "2026-11-26T10:01:00Z",
          claude,
          "initial",
          "planning",
          "Drafting the wording",
        ),
      ],
    },
  ],
  [WISDOM]: [
    {
      id: 1,
      type: "epic",
      subject: "Skill marketplace listing",
      summary: "Publish the wisdom skills so other projects can install them.",
      ac: ["Every skill has a listing entry", "Install works from the index"],
      status: "planning",
      parent: null,
      activity: [
        ev("2026-11-10T09:00:00Z", human, "created", "Created epic"),
        move(
          "2026-11-11T09:00:00Z",
          claude,
          "initial",
          "planning",
          "Split into index and docs stories",
        ),
      ],
    },
    {
      id: 2,
      type: "story",
      subject: "Publish skill index as JSON",
      summary:
        "Generate index.json with each skill's name, description and version.",
      ac: ["index.json validates against the schema", "CI regenerates it"],
      status: "processing",
      parent: 1,
      pick: { agent: "claude-code", at: "2026-11-25T13:00:00Z" },
      branch: "feat/skill-index",
      activity: [
        ev("2026-11-11T09:05:00Z", claude, "created", "Created story"),
        ev(
          "2026-11-25T13:00:00Z",
          claude,
          "pick",
          "picked at 2026-11-25T13:00:00Z by claude-code",
        ),
        move(
          "2026-11-25T13:01:00Z",
          claude,
          "initial",
          "processing",
          "Working on branch feat/skill-index",
        ),
      ],
    },
    {
      id: 3,
      type: "bug",
      subject: "plan skill drops the Setup table on rewrite",
      summary:
        "Re-running plan on an existing PLAN_DETAILS.md loses the Setup section.",
      ac: [],
      status: "blocked",
      parent: 1,
      activity: [
        ev("2026-11-18T08:00:00Z", human, "created", "Created bug"),
        move(
          "2026-11-18T09:00:00Z",
          codex,
          "initial",
          "blocked",
          "Cannot reproduce without an example file; please attach one",
        ),
      ],
    },
    {
      id: 4,
      type: "task",
      subject: "Add tests for the changelog skill",
      summary: "Cover grouping by change type and empty history.",
      ac: ["Empty history yields no entries"],
      status: "merged",
      parent: null,
      pr: "https://github.com/cmj/wisdom/pull/8",
      activity: [
        ev("2026-11-08T10:00:00Z", human, "created", "Created task"),
        move(
          "2026-11-12T12:00:00Z",
          system,
          "verifying",
          "merged",
          "PR #8 merged",
        ),
      ],
    },
    {
      id: 5,
      type: "task",
      subject: "Port skills to the legacy prompt format",
      summary: "Convert every skill to the old single-file prompt layout.",
      ac: ["Each skill renders as one file"],
      status: "closed",
      parent: null,
      activity: [
        ev("2026-11-09T10:00:00Z", human, "created", "Created task"),
        ev(
          "2026-11-09T15:00:00Z",
          human,
          "close",
          "Legacy format is no longer supported.",
          { from: "initial", to: "closed" },
        ),
      ],
    },
    {
      id: 6,
      type: "task",
      subject: "Write install guide for the marketplace",
      summary: "Explain adding the marketplace and installing one skill.",
      ac: ["Guide covers install and update"],
      status: "initial",
      parent: 1,
      activity: [ev("2026-11-11T09:06:00Z", claude, "created", "Created task")],
    },
  ],
};

const build = (hash, specs) =>
  specs.map((spec, rank) => {
    const { activity } = spec;
    return {
      key: `CO-${hash}-${spec.id}`,
      repo: hash,
      id: spec.id,
      type: spec.type,
      subject: spec.subject,
      summary: spec.summary,
      ac: spec.ac,
      status: spec.status,
      parent: spec.parent === null ? null : `CO-${hash}-${spec.parent}`,
      rank,
      pick: spec.pick ?? null,
      branch: spec.branch ?? null,
      pr: spec.pr ?? null,
      createdAt: activity[0].at,
      updatedAt: activity[activity.length - 1].at,
      activity,
    };
  });

export default {
  repos: [
    { hash: CARDOUT, name: "cmj/cardout", nextId: tree[CARDOUT].length + 1 },
    { hash: WISDOM, name: "cmj/wisdom", nextId: tree[WISDOM].length + 1 },
  ],
  cards: [...build(CARDOUT, tree[CARDOUT]), ...build(WISDOM, tree[WISDOM])],
};
