// Small helpers the test files share: waiting for async work to land, walking
// a tree of fake nodes, and a document that only knows whether it is visible.

// One turn of the event loop: the promises already queued have run.
export const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

// Five turns, for work that awaits several requests one after another.
export const settleAll = async () => {
  for (let i = 0; i < 5; i++) await settle();
};

// walk(node) for a test's own node class: the node and every descendant that
// is a Type, parents first. Text nodes and other plain objects are left out.
export const walker = (Type) =>
  function walk(node, out = []) {
    if (node instanceof Type) {
      out.push(node);
      node.children.forEach((c) => walk(c, out));
    }
    return out;
  };

// A node and all its descendants, whatever they are, parents first.
export const flatten = (n) => [n, ...(n.children ?? []).flatMap(flatten)];

// A document with a visibilityState and its listeners; show(state) changes
// it and tells them, as the browser does when a tab is hidden or shown.
export function fakeDocument(state = "visible") {
  const listeners = new Set();
  return {
    visibilityState: state,
    addEventListener: (name, fn) =>
      name === "visibilitychange" && listeners.add(fn),
    removeEventListener: (_, fn) => listeners.delete(fn),
    listeners,
    show(next) {
      this.visibilityState = next;
      for (const fn of [...listeners]) fn();
    },
  };
}
