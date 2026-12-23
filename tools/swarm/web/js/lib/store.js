// The page's data and the one place that talks to the server for it. Components subscribe to topics and are
// called once per tick however many times a topic was emitted.

import { getJSON, post } from "./api.js";

export const store = {
  projects: [],
  meta: { dir: "", dirExists: true, monitorOnly: false, kiro: null, agy: null },
  cur: null,
  state: null,
  events: [],
  lastSeq: 0,
  eventsLoaded: false,
  eventsFailed: false,
  conn: "connecting", // connecting | ok | down | reconnecting
  ui: { stage: "" },
};

const listeners = new Map();
const pending = new Set();
let queued = false;

export function on(topic, fn) {
  if (!listeners.has(topic)) listeners.set(topic, new Set());
  listeners.get(topic).add(fn);
  return () => listeners.get(topic).delete(fn);
}

export function emit(...topics) {
  for (const t of topics) pending.add(t);
  if (queued) return;
  queued = true;
  queueMicrotask(() => {
    queued = false;
    const now = [...pending];
    pending.clear();
    for (const t of now) for (const fn of [...(listeners.get(t) || [])]) {
      try { fn(); } catch (e) { console.error("component failed on " + t, e); }
    }
  });
}

/* Stream events and project switches are not "state": they go straight to whoever asked. */
const eventHooks = new Set();
const resetHooks = new Set();
export const onEvent = (fn) => { eventHooks.add(fn); };
export const onReset = (fn) => { resetHooks.add(fn); };

export const apiPath = (path) => `/api/projects/${encodeURIComponent(store.cur)}${path}`;
export const info = () => store.projects.find((p) => p.name === store.cur) || null;

let es = null;
let switchSeq = 0;
let ready = false;

export async function refreshProjects() {
  try {
    store.meta = await getJSON("/api/projects");
  } catch (e) {
    store.conn = "down";
    emit("conn");
    return;
  }
  if (store.conn === "down" || store.conn === "connecting") store.conn = "ok";
  store.projects = store.meta.projects;
  emit("projects", "conn");
  const asked = new URLSearchParams(location.search).get("project");
  const names = store.projects.map((p) => p.name);
  const want = names.includes(store.cur) ? store.cur : names.includes(asked) ? asked : names[0] || null;
  if (!ready || want !== store.cur) { ready = true; await selectProject(want); }
}

export async function refreshState() {
  if (!store.cur) return;
  const mine = store.cur;
  try {
    const s = await getJSON(apiPath("/state"));
    if (mine !== store.cur) return;
    store.state = s;
    if (store.conn === "down" || store.conn === "connecting") store.conn = "ok";
  } catch (e) {
    store.conn = "down";
    emit("conn");
    return;
  }
  emit("state", "conn");
}

export async function selectProject(name) {
  const mine = ++switchSeq;
  if (es) { es.close(); es = null; }
  store.cur = name;
  store.state = null;
  store.events = [];
  store.lastSeq = 0;
  store.eventsLoaded = false;
  store.eventsFailed = false;
  store.ui.stage = "";
  for (const fn of resetHooks) fn();
  const u = new URL(location.href);
  if (name) u.searchParams.set("project", name); else u.searchParams.delete("project");
  history.replaceState(null, "", u);
  emit("cur", "state", "events", "projects");
  if (!name) return;

  await refreshState();
  if (mine !== switchSeq) return;
  try {
    const evs = await getJSON(apiPath("/events?limit=1500"));
    if (mine !== switchSeq) return;
    store.events = evs;
    store.lastSeq = evs.length ? evs[evs.length - 1].seq : 0;
    store.eventsLoaded = true;
    emit("events");
  } catch (e) {
    if (mine !== switchSeq) return;
    store.eventsFailed = true;
    emit("events");
    return;
  }
  es = new EventSource(apiPath(`/stream?since=${store.lastSeq}`));
  es.onmessage = (m) => handleEvent(JSON.parse(m.data));
  es.onerror = () => { if (store.conn === "ok") { store.conn = "reconnecting"; emit("conn"); } };
  es.onopen = () => { if (store.conn !== "ok") { store.conn = "ok"; emit("conn"); } refreshState(); };
}

function handleEvent(e) {
  if (e.seq <= store.lastSeq) return;
  store.lastSeq = e.seq;
  store.events.push(e);
  if (store.events.length > 5000) store.events = store.events.slice(-5000);
  for (const fn of eventHooks) fn(e);
  emit("events");
  if (["run_start", "run_end", "escalation", "handoff", "answer", "question"].includes(e.kind)) refreshState();
}

export function startPolling() {
  setInterval(async () => { await refreshProjects(); await refreshState(); }, 4000);
}

/* Actions the interface can take. Each refreshes what it changed. */
export const actions = {
  async pause() { await post(apiPath("/pause")); await refreshState(); },
  async resume() { await post(apiPath("/resume")); await refreshState(); },
  async retrySetup() { await post(apiPath("/setup")); await refreshProjects(); },
  async retryGoal(file) { await post(apiPath(`/goals/${encodeURIComponent(file)}/retry`)); await refreshState(); },
  async answer(id, text) { await post(apiPath(`/escalations/${encodeURIComponent(id)}/answer`), { text }); await refreshState(); },
  async addGoal(text, mode) { await post(apiPath("/goals"), { text, mode: mode || "" }); await refreshState(); },
  async setRunner(runner) { await post("/api/runner", { runner }); await refreshProjects(); if (store.cur) await refreshState(); },
};
