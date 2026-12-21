// A small DOM for rendering whole views under node --test: elements keep
// attributes, dataset, classes, children, listeners and focus, and answer the
// selectors the views use (tag, .class, #id, [attr], [attr=v], :scope, :not(),
// descendant and child combinators, comma lists). installDom() puts a document
// and window on globalThis; its uninstall() takes them away again.

const camel = (name) => name.replace(/-([a-z])/g, (_, c) => c.toUpperCase());

class Text {
  constructor(text) {
    this.text = String(text);
    this.parent = null;
  }
  get textContent() {
    return this.text;
  }
  remove() {
    this.parent?.removeChild(this);
  }
}

function classList(el) {
  const names = () => el.className.split(/\s+/).filter(Boolean);
  const set = (list) => (el.className = list.join(" "));
  return {
    contains: (c) => names().includes(c),
    add: (...cs) => set([...new Set([...names(), ...cs])]),
    remove: (...cs) => set(names().filter((n) => !cs.includes(n))),
    toggle(c, on = !names().includes(c)) {
      if (on) this.add(c);
      else this.remove(c);
      return on;
    },
  };
}

// One compound selector: tag, #id, .classes, [attr(=value)], :scope, :not(…).
function parseCompound(src) {
  const part = {
    tag: null,
    id: null,
    classes: [],
    attrs: [],
    scope: false,
    not: [],
  };
  let rest = src;
  while (rest) {
    let m;
    if ((m = /^:not\(([^)]*)\)/.exec(rest))) part.not.push(parseCompound(m[1]));
    else if ((m = /^:scope/.exec(rest))) part.scope = true;
    else if ((m = /^#([\w-]+)/.exec(rest))) part.id = m[1];
    else if ((m = /^\.([\w-]+)/.exec(rest))) part.classes.push(m[1]);
    else if ((m = /^\[([\w-]+)(?:=(?:"([^"]*)"|([^\]]*)))?\]/.exec(rest)))
      part.attrs.push({ name: m[1], value: m[2] ?? m[3] ?? null });
    else if ((m = /^[\w-]+/.exec(rest))) part.tag = m[0].toLowerCase();
    else throw new Error(`fake-dom: unsupported selector ${src}`);
    rest = rest.slice(m[0].length);
  }
  return part;
}

// A selector list → [[{ part, combinator }...]], right to left.
function parse(selector) {
  return selector.split(",").map((one) => {
    const tokens = one
      .trim()
      .replace(/\s*>\s*/g, " > ")
      .split(/\s+/);
    const chain = [];
    let comb = " ";
    for (const tok of tokens) {
      if (tok === ">") comb = ">";
      else {
        chain.push({ part: parseCompound(tok), comb });
        comb = " ";
      }
    }
    return chain.reverse();
  });
}

function attrOf(el, name) {
  if (name === "class") return el.className;
  if (name === "id") return el.id || null;
  if (name.startsWith("data-")) {
    const v = el.dataset[camel(name.slice(5))];
    return v === undefined ? null : String(v);
  }
  if (name in el.attrs) return el.attrs[name];
  return null;
}

function matchesPart(el, part, scope) {
  if (!(el instanceof Element)) return false;
  if (part.scope && el !== scope) return false;
  if (part.tag && el.tag !== part.tag) return false;
  if (part.id && el.id !== part.id) return false;
  if (part.classes.some((c) => !el.classList.contains(c))) return false;
  for (const { name, value } of part.attrs) {
    const v = attrOf(el, name);
    if (v === null || (value !== null && v !== value)) return false;
  }
  return !part.not.some((n) => matchesPart(el, n, scope));
}

function matchesChain(el, chain, scope, i = 0) {
  if (!matchesPart(el, chain[i].part, scope)) return false;
  if (i === chain.length - 1) return true;
  if (chain[i].comb === ">")
    return !!el.parent && matchesChain(el.parent, chain, scope, i + 1);
  for (let up = el.parent; up; up = up.parent)
    if (matchesChain(up, chain, scope, i + 1)) return true;
  return false;
}

const matches = (el, selector, scope) =>
  parse(selector).some((chain) => matchesChain(el, chain, scope));

// A browser NodeList's shape over an array of nodes.
function nodeList(nodes) {
  const list = Object.create({
    item: (i) => nodes[i] ?? null,
    forEach: (fn, self) => nodes.forEach(fn, self),
    entries: () => nodes.entries(),
    keys: () => nodes.keys(),
    values: () => nodes.values(),
    [Symbol.iterator]: () => nodes.values(),
  });
  nodes.forEach((n, i) => (list[i] = n));
  Object.defineProperty(list, "length", { value: nodes.length });
  return list;
}

export class Element {
  constructor(tag, doc) {
    this.tag = tag.toLowerCase();
    this.doc = doc;
    this.attrs = {};
    this.dataset = {};
    this.children = [];
    this.parent = null;
    this.listeners = {};
    this.className = "";
    this.id = "";
    this.value = "";
    this.disabled = false;
    this.hidden = false;
    this.scrollTop = 0;
    this.scrollLeft = 0;
    this.offsetWidth = 0;
    this.offsetHeight = 0;
    this.classList = classList(this);
    const style = {};
    style.setProperty = (k, v) => (style[k] = v);
    style.removeProperty = (k) => delete style[k];
    this.style = style;
    if (this.tag === "dialog") {
      this.open = false;
      this.showModal = () => (this.open = true);
      this.close = () => {
        if (!this.open) return;
        this.open = false;
        this.dispatchEvent({ type: "close" });
      };
    }
  }
  get parentElement() {
    return this.parent instanceof Element ? this.parent : null;
  }
  get firstChild() {
    return this.children[0] ?? null;
  }
  get isConnected() {
    let n = this;
    while (n.parent) n = n.parent;
    return n === this.doc.documentElement;
  }
  get textContent() {
    return this.children.map((c) => c.textContent).join("");
  }
  set textContent(text) {
    this.replaceChildren(...(text === "" ? [] : [new Text(text)]));
  }
  setAttribute(k, v) {
    if (k === "disabled") this.disabled = true;
    if (k === "id") this.id = String(v);
    else if (k.startsWith("data-")) this.dataset[camel(k.slice(5))] = String(v);
    else this.attrs[k] = String(v);
  }
  getAttribute(k) {
    return attrOf(this, k);
  }
  removeAttribute(k) {
    if (k === "disabled") this.disabled = false;
    if (k.startsWith("data-")) delete this.dataset[camel(k.slice(5))];
    else delete this.attrs[k];
  }
  insertAt(node, at) {
    node.remove?.();
    node.parent = this;
    this.children.splice(at, 0, node);
  }
  append(...nodes) {
    for (const n of nodes)
      this.insertAt(
        typeof n === "object" ? n : new Text(n),
        this.children.length,
      );
  }
  prepend(...nodes) {
    nodes.forEach((n, i) =>
      this.insertAt(typeof n === "object" ? n : new Text(n), i),
    );
  }
  removeChild(node) {
    const at = this.children.indexOf(node);
    if (at !== -1) this.children.splice(at, 1);
    node.parent = null;
    return node;
  }
  replaceChildren(...nodes) {
    for (const c of this.children) c.parent = null;
    this.children = [];
    this.append(...nodes);
  }
  replaceChild(next, old) {
    old.replaceWith(next);
    return old;
  }
  replaceWith(node) {
    const p = this.parent;
    if (!p) return;
    const at = p.children.indexOf(this);
    p.removeChild(this);
    p.insertAt(node, at);
  }
  remove() {
    this.parent?.removeChild(this);
  }
  contains(node) {
    for (let n = node; n; n = n.parent) if (n === this) return true;
    return false;
  }
  descendants(out = []) {
    for (const c of this.children)
      if (c instanceof Element) {
        out.push(c);
        c.descendants(out);
      }
    return out;
  }
  closest(selector) {
    for (let n = this; n instanceof Element; n = n.parent)
      if (matches(n, selector, this)) return n;
    return null;
  }
  // A NodeList, as a browser's: indexed and iterable, but with no filter,
  // map or other array method, so a view that needs one must spread it.
  querySelectorAll(selector) {
    return nodeList(
      this.descendants().filter((n) => matches(n, selector, this)),
    );
  }
  querySelector(selector) {
    return this.querySelectorAll(selector)[0] ?? null;
  }
  addEventListener(type, fn, opts) {
    (this.listeners[type] ??= []).push({ fn, once: opts?.once === true });
  }
  removeEventListener(type, fn) {
    this.listeners[type] = (this.listeners[type] ?? []).filter(
      (l) => l.fn !== fn,
    );
  }
  // Runs this element's listeners, then bubbles to its ancestors.
  dispatchEvent(event) {
    event.target ??= this;
    event.preventDefault ??= () => (event.defaultPrevented = true);
    event.stopPropagation ??= () => (event.stopped = true);
    for (let n = this; n && !event.stopped; n = n.parent) {
      const run = n.listeners?.[event.type] ?? [];
      n.listeners[event.type] = run.filter((l) => !l.once);
      for (const l of run) l.fn.call(n, event);
    }
    return !event.defaultPrevented;
  }
  click() {
    this.dispatchEvent({ type: "click" });
  }
  focus() {
    this.doc.activeElement = this;
  }
  getBoundingClientRect() {
    return { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 };
  }
  scrollIntoView() {}
}

export function installDom() {
  const doc = {
    visibilityState: "visible",
    listeners: {},
    activeElement: null,
    createElement: (tag) => new Element(tag, doc),
    createElementNS: (_ns, tag) => new Element(tag, doc),
    createTextNode: (text) => new Text(text),
    getElementById: (id) => doc.body.querySelector(`#${id}`),
    querySelector: (s) => doc.documentElement.querySelector(s),
    querySelectorAll: (s) => doc.documentElement.querySelectorAll(s),
    addEventListener(type, fn) {
      (doc.listeners[type] ??= []).push(fn);
    },
    removeEventListener(type, fn) {
      doc.listeners[type] = (doc.listeners[type] ?? []).filter((f) => f !== fn);
    },
  };
  doc.documentElement = new Element("html", doc);
  doc.body = new Element("body", doc);
  doc.documentElement.append(doc.body);
  doc.scrollingElement = doc.documentElement;
  doc.activeElement = doc.body;
  const saved = {
    document: globalThis.document,
    window: globalThis.window,
    Element: globalThis.Element,
  };
  globalThis.document = doc;
  globalThis.window = { innerHeight: 800, innerWidth: 1200 };
  globalThis.Element = Element;
  const uninstall = () => {
    for (const [k, v] of Object.entries(saved))
      if (v === undefined) delete globalThis[k];
      else globalThis[k] = v;
  };
  return { doc, uninstall };
}
