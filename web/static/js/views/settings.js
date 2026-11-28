import { csvFilename, downloadCSV, toCSV } from "../csv.js";
import { clear, h } from "../dom.js";
import { BOARD_STATUSES, SIDE_STATUSES, TYPES } from "../store.js";
import {
  LABELS,
  boardHash,
  chips,
  pickRepo,
  repoPicker,
  settingsHash,
  toggleFilter,
  typeMark,
} from "./board.js";

export const SETUP_STATUSES = [...BOARD_STATUSES, ...SIDE_STATUSES];

export const cardsText = (n) => `${n} card${n === 1 ? "" : "s"}`;

export const exportedText = (n) => `Exported ${cardsText(n)}`;

// [] means every type, as on the board.
export function exportCards(cards, type) {
  return type.length ? cards.filter((c) => type.includes(c.type)) : cards;
}

export function statusRows(counts) {
  return SETUP_STATUSES.map((status) => ({
    status,
    count: counts[status] ?? 0,
  }));
}

export function installLines(origin) {
  return [
    {
      label: "Prompt for your agent",
      what: "install prompt",
      text: `Read ${origin}/skill/ and install CardOut.`,
    },
    {
      label: "MCP server only",
      what: "MCP command",
      text: `claude mcp add --transport http cardout ${origin}/mcp`,
    },
  ];
}

// false when the clipboard is missing (insecure origin) or refuses.
export async function copyText(
  text,
  clipboard = globalThis.navigator?.clipboard,
) {
  try {
    await clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

export function installSection(origin, onCopy) {
  return section(
    "setup-install",
    "Install for agents",
    h(
      "p",
      { class: "setup-text" },
      "Paste the prompt into your coding agent. It reads the index and installs the skill itself, MCP server included.",
    ),
    h(
      "ul",
      { class: "install-lines" },
      installLines(origin).map((line, i) => {
        const id = `install-line-${i}`;
        const code = h("code", { class: "install-text", id }, line.text);
        return h(
          "li",
          { class: "install-line" },
          h("span", { class: "install-label" }, line.label),
          h(
            "div",
            { class: "install-row" },
            code,
            h(
              "button",
              {
                type: "button",
                class: "button install-copy",
                "aria-describedby": id,
                onClick: () => onCopy(line, code),
              },
              "Copy",
            ),
          ),
        );
      }),
    ),
  );
}

export const SEO_SNIPPET = "seo:\n  visibility: public";

// rules is the parsed /rules body, or null when the server does not know the repo.
export function visibilityText(rules) {
  if (!rules) return "Private (not registered on this server)";
  return rules.visibility === "public" ? "Public" : "Private";
}

export function seoLinks(origin, hash, visibility) {
  const links = [
    { label: "robots.txt", href: `${origin}/robots.txt` },
    { label: "sitemap.xml", href: `${origin}/sitemap.xml` },
    { label: "sitemap.txt", href: `${origin}/sitemap.txt` },
  ];
  if (visibility === "public")
    links.push({ label: "Public repo page", href: `${origin}/r/${hash}` });
  return links;
}

// null on 404, network failure or no fetch at all: the repo reads as private.
export async function fetchRules(hash, fetchFn = globalThis.fetch) {
  try {
    const res = await fetchFn(
      `/api/v1/repos/${encodeURIComponent(hash)}/rules`,
    );
    return res.ok ? await res.json() : null;
  } catch {
    return null;
  }
}

export function seoSection(origin, hash, rules, onCopy) {
  const line = { text: SEO_SNIPPET, what: "YAML snippet" };
  const id = "seo-snippet";
  const code = h("code", { class: "install-text seo-snippet", id }, line.text);
  return section(
    "setup-seo",
    "Search engines",
    h(
      "dl",
      { class: "fields setup-fields" },
      field("Visibility", visibilityText(rules)),
    ),
    h(
      "ul",
      { class: "seo-links", "aria-label": "Search engine files" },
      seoLinks(origin, hash, rules?.visibility).map((link) =>
        h(
          "li",
          {},
          h(
            "a",
            { href: link.href, target: "_blank", rel: "noopener" },
            link.label,
          ),
        ),
      ),
    ),
    h(
      "p",
      { class: "setup-text" },
      "To make this repo public, add to .cardout.yaml and land it on the default branch; the agent syncs it on its next run.",
    ),
    h(
      "div",
      { class: "install-row" },
      code,
      h(
        "button",
        {
          type: "button",
          class: "button install-copy",
          "aria-describedby": id,
          onClick: () => onCopy(line, code),
        },
        "Copy",
      ),
    ),
  );
}

function section(id, title, ...body) {
  return h(
    "section",
    { class: "setup-section", "aria-labelledby": id },
    h("h2", { class: "setup-title", id }, title),
    ...body,
  );
}

function field(label, value) {
  return h("div", {}, h("dt", {}, label), h("dd", {}, value));
}

function strip(rows, total) {
  return h(
    "div",
    { class: "status-strip", "aria-hidden": "true" },
    total === 0
      ? h("span", { class: "strip-empty" })
      : rows
          .filter((r) => r.count > 0)
          .map((r) => {
            const el = h("span", { class: `strip-${r.status}` });
            el.style.setProperty("--share", String(r.count));
            return el;
          }),
  );
}

function details(repo, rows) {
  const total = rows.reduce((n, r) => n + r.count, 0);
  return section(
    "setup-repo",
    "Repository",
    h(
      "dl",
      { class: "fields setup-fields" },
      field("Name", repo.name),
      field("Key prefix", h("code", {}, `CO-${repo.hash}`)),
      field("Next card", h("code", {}, `CO-${repo.hash}-${repo.nextId}`)),
    ),
    h(
      "div",
      { class: "setup-counts" },
      h("p", { class: "setup-total" }, cardsText(total)),
      strip(rows, total),
      h(
        "ul",
        { class: "status-counts", "aria-label": "Cards per status" },
        rows.map((r) =>
          h(
            "li",
            { class: `status-count count-${r.status}` },
            h("span", { class: "swatch", "aria-hidden": "true" }),
            LABELS[r.status],
            h("span", { class: "count" }, r.count),
          ),
        ),
      ),
    ),
    h(
      "p",
      { class: "setup-note" },
      "Editing repo settings comes with service mode.",
    ),
  );
}

export function render(
  root,
  { store, route, go, toast, origin = location.origin, fetch: fetchFn },
) {
  let turn = 0;
  let type = [];
  let confirming = false;
  let focus = null;

  async function draw() {
    const t = ++turn;
    const repos = await store.listRepos();
    const hash = pickRepo(route.query, repos);
    const repo = repos.find((r) => r.hash === hash);
    const [cards, counts, rules] = await Promise.all([
      store.listCards({ repo: hash }),
      store.counts({ repo: hash }),
      fetchRules(hash, fetchFn),
    ]);
    if (t !== turn) return;

    const picked = exportCards(cards, type);
    const redraw = (next) => {
      focus = next;
      draw();
    };

    async function reset() {
      confirming = false;
      focus = ".reset-start";
      await store.reset();
      toast("Demo data reset");
    }

    async function copy(line, code) {
      if (await copyText(line.text)) {
        toast(`Copied ${line.what}`);
        return;
      }
      getSelection().selectAllChildren(code);
      toast(
        "Copy blocked by the browser. The line is selected; copy it with your keyboard.",
      );
    }

    const demo = confirming
      ? h(
          "div",
          {
            class: "confirm",
            role: "group",
            "aria-labelledby": "reset-ask",
          },
          h(
            "p",
            { class: "confirm-ask", id: "reset-ask" },
            "Reset demo data? Cards you created, moved, commented on or closed go back to the seed.",
          ),
          h(
            "div",
            { class: "confirm-actions" },
            h(
              "button",
              {
                type: "button",
                class: "button reset-cancel",
                onClick: () => {
                  confirming = false;
                  redraw(".reset-start");
                },
              },
              "Cancel",
            ),
            h(
              "button",
              {
                type: "button",
                class: "button button-danger",
                onClick: reset,
              },
              "Reset demo data",
            ),
          ),
        )
      : h(
          "button",
          {
            type: "button",
            class: "button reset-start",
            onClick: () => {
              confirming = true;
              redraw(".reset-cancel");
            },
          },
          "Reset demo data",
        );

    clear(root);
    root.append(
      h(
        "div",
        { class: "toolbar" },
        h(
          "a",
          { class: "back-link", href: boardHash({ repo: hash }) },
          "Back to board",
        ),
        repoPicker(repos, hash, (next) => go(settingsHash(next))),
      ),
      h(
        "main",
        { class: "page setup-page" },
        h("h1", { class: "page-title" }, "Repo setup"),
        details(repo, statusRows(counts)),
        section(
          "setup-export",
          "Export cards",
          h(
            "p",
            { class: "setup-text" },
            `Download the cards of ${repo.name} as a CSV file, in board order, closed and blocked cards included.`,
          ),
          h(
            "div",
            { class: "setup-types" },
            chips(
              "Types to export",
              TYPES,
              type,
              (v) => {
                type = toggleFilter(type, v, TYPES);
                redraw(`.setup-types .chip:nth-child(${TYPES.indexOf(v) + 1})`);
              },
              typeMark,
            ),
          ),
          h(
            "div",
            { class: "setup-actions" },
            h(
              "button",
              {
                type: "button",
                class: "button button-primary",
                onClick: () => {
                  downloadCSV(csvFilename(repo.name), toCSV(picked));
                  toast(exportedText(picked.length));
                },
              },
              "Export CSV",
            ),
            h(
              "span",
              { class: "setup-hint" },
              `${cardsText(picked.length)} selected`,
            ),
          ),
        ),
        installSection(origin, copy),
        seoSection(origin, hash, rules, copy),
        section(
          "setup-demo",
          "Demo data",
          h(
            "p",
            { class: "setup-text" },
            "Cards live in this browser only. Resetting puts back the seeded repositories and cards; you stay signed in.",
          ),
          demo,
        ),
      ),
    );
    if (focus) {
      root.querySelector(focus)?.focus();
      focus = null;
    }
  }

  draw();
  const unsubscribe = store.subscribe(draw);
  return () => {
    turn++;
    unsubscribe();
  };
}
