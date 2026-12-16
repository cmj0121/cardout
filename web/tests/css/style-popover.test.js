// A menu's panel is a popover the browser hides with display: none while it is
// closed. A rule that gives a panel class a display of its own outranks that,
// and leaves the panel open on the page; such a rule must say :popover-open.
import { test } from "node:test";
import assert from "node:assert/strict";

import { readCss, readModules, stripComments } from "../support/sources.js";

// Every class a menu() panel is given, from the views' and libraries' sources.
const panelClasses = () =>
  new Set(
    [...readModules("js/views/"), ...readModules("js/lib/")].flatMap(
      ([, text]) =>
        [...text.matchAll(/panelClass: "([^"]+)"/g)].flatMap((m) =>
          m[1].split(" "),
        ),
    ),
  );

test("a menu panel's class sets a display only while the popover is open", () => {
  const classes = panelClasses();
  assert.ok(classes.has("filter-menu"), "the filter menu is a panel");
  const rules = stripComments(readCss()).matchAll(/([^{}]+)\{([^}]*)\}/g);
  const wrong = [];
  for (const [, selectors, body] of rules) {
    if (!/(^|;|\s)display\s*:/.test(body)) continue;
    for (const raw of selectors.split(",")) {
      const sel = raw.trim();
      // The rule styles the panel itself: its selector ends at the class.
      const own = [...classes].some((c) =>
        new RegExp(`\\.${c}(\\.[\\w-]+)*$`).test(sel),
      );
      if (own && !sel.includes(":popover-open")) wrong.push(sel);
    }
  }
  assert.deepEqual(wrong, []);
});
