// Live updates: one EventSource on a repo's /events stream, or with a null
// repo on the every-repo /events stream (docs/api.md), under base: /api/v1 for
// the default workspace, /api/v1/w/<slug> for another.
// The server sends `ready` on connect and `change` after each write, from the
// web or MCP alike; both mean "refetch", so onChange gets a burst at once, at
// most once per debounce window: { kinds, changes: [{ kind, keys }] }, a change
// the server marked complete carrying `complete: true` as on the wire.
// A burst of only complete `cards` changes names every card to read again
// (touchedBy); any other means everything.
import { labelTable } from "./i18n.js";

const FIRST_RETRY_MS = 1000;
const MAX_RETRY_MS = 30000;
const CLOSED = 2; // EventSource.CLOSED

// The most cards a board reads again by key; past it one full refetch is
// cheaper, and the server refuses a list of more than 100.
export const TOUCHED_MAX = 50;

// → the card keys `changes` name when reading those cards again shows all
// that changed: every change is a `cards` one the server marked complete,
// naming at most TOUCHED_MAX cards between them. Else null: read everything.
export function touchedBy(changes) {
  if (changes.length === 0) return null;
  const keys = new Set();
  for (const c of changes) {
    if (c.kind !== "cards" || c.complete !== true || c.keys.length === 0)
      return null;
    for (const key of c.keys) keys.add(key);
  }
  return keys.size > TOUCHED_MAX ? null : [...keys];
}

// What two sets of changes ask to be read again, taken together: each is the
// keys of touchedBy (none: nothing changed) or null for everything.
export function joinTouched(a, b) {
  if (a == null || b == null) return null;
  const keys = new Set([...a, ...b]);
  return keys.size > TOUCHED_MAX ? null : [...keys];
}

// onStatus(state): "connecting" | "live" | "reconnecting" | "paused", or null
// once authorized() resolves false after a closed stream: a 401 the
// EventSource cannot see, so the stream stops for good instead of retrying.
// keepHidden() true when the tab hides keeps the stream open (the user opted
// in to background notifications).
export function connect({
  base = "/api/v1",
  repo,
  onChange,
  onStatus = () => {},
  authorized = async () => true,
  keepHidden = () => false,
  EventSourceImpl = globalThis.EventSource,
  doc = globalThis.document,
  debounceMs = 250,
}) {
  const url =
    repo == null
      ? `${base}/events`
      : `${base}/repos/${encodeURIComponent(repo)}/events`;
  let source = null;
  let flushTimer = null;
  let retryTimer = null;
  let retryMs = FIRST_RETRY_MS;
  let changes = [];
  let ended = false;

  function queue(kind, keys = [], complete = false) {
    changes.push(complete ? { kind, keys, complete } : { kind, keys });
    flushTimer ??= setTimeout(() => {
      flushTimer = null;
      const burst = changes;
      changes = [];
      onChange({
        kinds: [...new Set(burst.map((c) => c.kind))],
        changes: burst,
      });
    }, debounceMs);
  }

  function open() {
    const es = new EventSourceImpl(url);
    source = es;
    onStatus("connecting");
    es.addEventListener("ready", () => {
      if (es !== source) return;
      retryMs = FIRST_RETRY_MS;
      onStatus("live");
      queue("ready");
    });
    es.addEventListener("change", (e) => {
      if (es !== source) return;
      let data;
      try {
        data = JSON.parse(e.data);
      } catch {
        data = null;
      }
      queue(data?.kind ?? "resync", data?.keys ?? [], data?.complete === true);
    });
    // The browser retries a dropped stream by itself; it gives up (CLOSED) on
    // an HTTP error such as a 404 or a server that is gone, so retry from here.
    es.addEventListener("error", () => {
      if (es !== source) return;
      onStatus("reconnecting");
      if (es.readyState !== CLOSED) return;
      close();
      retryTimer = setTimeout(() => {
        retryTimer = null;
        open();
      }, retryMs);
      retryMs = Math.min(retryMs * 2, MAX_RETRY_MS);
      authorized().then(
        (ok) => ok || signedOut(),
        () => {},
      );
    });
  }

  function close() {
    source?.close();
    source = null;
  }

  function stopRetry() {
    clearTimeout(retryTimer);
    retryTimer = null;
  }

  function signedOut() {
    if (ended) return;
    stop();
    onStatus(null);
  }

  // A hidden tab drops its stream; showing it again reconnects, and the
  // `ready` that follows refetches whatever changed meanwhile.
  function onVisibility() {
    if (doc.visibilityState === "hidden") {
      if (keepHidden()) return;
      close();
      stopRetry();
      onStatus("paused");
    } else if (!source && !retryTimer) {
      retryMs = FIRST_RETRY_MS;
      open();
    }
  }

  function stop() {
    ended = true;
    doc.removeEventListener("visibilitychange", onVisibility);
    close();
    stopRetry();
    clearTimeout(flushTimer);
    flushTimer = null;
  }

  doc.addEventListener("visibilitychange", onVisibility);
  if (doc.visibilityState === "hidden") onStatus("paused");
  else open();

  return stop;
}

const FIELDS = "input, textarea, select";

// True while a redraw would wipe the user's input: a field has focus inside an
// open dialog or a form not marked data-live-ok (navigation), or a form holds
// unsent changes (its owner sets data-dirty).
export function editing(doc = globalThis.document) {
  const el = doc.activeElement;
  if (el?.matches?.(FIELDS)) {
    if (el.closest("dialog[open]")) return true;
    const form = el.closest("form");
    if (form && !form.hasAttribute("data-live-ok")) return true;
  }
  return doc.querySelector("form[data-dirty]") != null;
}

// True from a dragstart until the drag ends: dragend/drop, a pointer or mouse
// release, or after timeoutMs in case the browser never reports the end.
export function trackDrag(
  doc = globalThis.document,
  { timeoutMs = 10000 } = {},
) {
  let timer = null;
  const end = () => {
    clearTimeout(timer);
    timer = null;
  };
  doc.addEventListener(
    "dragstart",
    () => {
      end();
      timer = setTimeout(end, timeoutMs);
    },
    true,
  );
  for (const name of ["dragend", "drop", "pointerup", "mouseup"])
    doc.addEventListener(name, end, true);
  return () => timer != null;
}

// A press of the pointer, until its click has run: a redraw meanwhile would take
// the pressed element out of the page, and the browser then sends no click.
// → { pressed(), stop() }; onEnd() runs as each press ends: its click, a cancel,
// a drag that takes over, a pointer back with no button down (let go outside the
// window), or timeoutMs in case the browser never reports the end. A mouse's click
// runs with its release; a tap's comes in a later task, awaited for clickMs.
export function trackPress(
  onEnd,
  doc = globalThis.document,
  { timeoutMs = 10000, clickMs = 300 } = {},
) {
  let timer = null;
  const done = () => {
    timer = null;
    onEnd();
  };
  const endIn = (ms) => {
    clearTimeout(timer);
    timer = setTimeout(done, ms);
  };
  const end = (ms = 0) => {
    if (timer != null) endIn(ms);
  };
  const on = {
    pointerdown: () => endIn(timeoutMs),
    pointermove: (e) => e.buttons === 0 && end(),
    pointerup: (e) => end(e.pointerType === "mouse" ? 0 : clickMs),
    click: () => end(),
    pointercancel: () => end(),
    dragstart: () => end(),
  };
  for (const [name, fn] of Object.entries(on))
    doc.addEventListener(name, fn, true);
  return {
    pressed: () => timer != null,
    stop() {
      clearTimeout(timer);
      timer = null;
      for (const [name, fn] of Object.entries(on))
        doc.removeEventListener(name, fn, true);
    },
  };
}

// Keeps one api.watch stream on the repo a route shows: ?repo= when it names a
// known repo, else the one pickRepo(query, repos) falls back to. Routes not in
// `routes`, or a server without repos, close the stream and report status null.
// While a followed route has no stream and no listRepos is pending, an api
// change or a poll every pollMs follows it again, so a later repo opens one.
// Routes in `wide` follow every repo at once on one stream (watching() is EVERY).
// A stream belongs to the workspace api.workspace() names when it opens; a route in
// another workspace opens a new one.
export const EVERY = "*";

export function createFollower({
  api,
  pickRepo,
  routes,
  wide = [],
  pollMs = 5000,
  ...watchOpts
}) {
  let watching = null;
  // api.workspace() when the stream on `watching` opened.
  let watchingIn = null;
  let stop = null;
  let turn = 0;
  let route = null;
  let poll = null;
  let loading = 0;

  function retry() {
    if (route && !stop && !loading) follow(route);
  }

  // After a repos change, a stream on a repo that is gone (deleted) moves to
  // the one the route now falls back to.
  async function recheck() {
    if (!route || !stop || loading || watching === EVERY) return;
    const t = turn;
    const repos = await api.listRepos().catch(() => null);
    if (t !== turn || !repos || repos.some((r) => r.hash === watching)) return;
    close();
    follow(route);
  }

  function stopPoll() {
    clearInterval(poll);
    poll = null;
  }

  function close() {
    if (!stop) return;
    stop();
    stop = null;
    watching = null;
    watchOpts.onStatus?.(null);
  }

  function idle() {
    close();
    poll ??= setInterval(retry, pollMs);
  }

  function unwatch() {
    turn++;
    route = null;
    stopPoll();
    close();
  }

  // Whether the stream open is on `repo` in the workspace shown now.
  const watches = (repo) => repo === watching && watchingIn === api.workspace();

  function watchOn(repo) {
    stop?.();
    watching = repo;
    watchingIn = api.workspace();
    stop = api.watch(repo === EVERY ? null : repo, watchOpts);
  }

  async function follow(next) {
    if (wide.includes(next.name)) {
      route = next;
      turn++;
      stopPoll();
      if (!watches(EVERY)) watchOn(EVERY);
      return;
    }
    if (!routes.includes(next.name)) return unwatch();
    route = next;
    const t = ++turn;
    const want = next.query.get("repo");
    if (want && watches(want)) return;
    loading = t;
    const repos = await api.listRepos().catch(() => null);
    if (loading === t) loading = 0;
    if (t !== turn) return;
    if (!repos) return stop || idle();
    if (repos.length === 0) return idle();
    stopPoll();
    const repo = pickRepo(next.query, repos);
    if (!watches(repo)) watchOn(repo);
  }

  api.subscribe((info) => (info?.repos ? recheck() : retry()));

  return { follow, unwatch, watching: () => watching };
}

export const LIVE_TEXT = labelTable("live", [
  "connecting",
  "live",
  "reconnecting",
  "paused",
]);
