// The board's served files, read as text for the tests that check the sources
// themselves: the stylesheet as the browser builds it, and the modules of a
// folder, so a new rule or view is checked without being listed anywhere.
import { readFileSync, readdirSync } from "node:fs";

const STATIC = new URL("../../static/", import.meta.url);

// The text of one served file, by its path under static/.
export const readStatic = (path) => readFileSync(new URL(path, STATIC), "utf8");

// The stylesheets index.html links, in link order: the order of the cascade.
export function stylesheets() {
  const links = readStatic("index.html").matchAll(
    /<link rel="stylesheet" href="([^"]+)"/g,
  );
  return [...links].map((m) => m[1]);
}

// The whole stylesheet: every linked file joined in link order.
export const readCss = () => stylesheets().map(readStatic).join("\n");

// Every module of a folder under static/ (such as "js/views/"), as
// [path, text] pairs.
export const readModules = (dir) =>
  readdirSync(new URL(dir, STATIC))
    .filter((f) => f.endsWith(".js"))
    .map((f) => [`${dir}${f}`, readStatic(dir + f)]);

// A stylesheet without its comments, so a check never reads prose as rules.
export const stripComments = (css) => css.replace(/\/\*[\s\S]*?\*\//g, "");
