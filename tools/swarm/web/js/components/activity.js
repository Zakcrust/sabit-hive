import { $, h, short, plural, clock, stamp, lasted, matchesQuery } from "../lib/dom.js";
import { store, on, onReset } from "../lib/store.js";
import { renderMarkdown } from "../lib/markdown.js";
import { dataTable } from "./data-table.js";


/* The Feed tab: events, tasks and tool calls, one list at a time, with search, filters and order. */

const fv = {
  view: "events",
  order: "asc", // events only; the tables sort by column
  sort: { tasks: { key: "start", dir: "desc" }, tools: { key: "ts", dir: "desc" } },
  limit: { tasks: 200, tools: 200 },
  total: -1,
};
const TIME_KEY = { tasks: "start", tools: "ts" };
const FEED_CAP = 1500;

const filterValues = () => ({ a: $("f-agent").value, i: $("f-item").value, r: $("f-run").value.trim(), q: $("f-q").value });

function passes(e) {
  const { a, i, r, q } = filterValues();
  if (e.kind === "tool" || e.kind === "tool_result") return false;
  if (a && e.agent !== a && e.from !== a && e.to !== a) return false;
  if (i && e.item !== i) return false;
  if (r && e.run !== r) return false;
  return !q || matchesQuery(q, [e.agent, e.item, e.run, e.kind, e.from, e.to, e.text, e.detail].join("\n"));
}

function rowPasses(row, text) {
  const { a, i, r, q } = filterValues();
  if (a && row.agent !== a) return false;
  if (i && row.item !== i) return false;
  if (r && row.run !== r) return false;
  return !q || matchesQuery(q, text);
}

/* ---------- tasks and tool calls, derived from the event log ---------- */

function buildTasks() {
  const out = [], open = {};
  for (const e of store.events) {
    if (e.kind === "run_start") {
      const t = { run: e.run, agent: e.agent, item: e.item || "", mode: e.text || "", model: e.model || "default", start: Date.parse(e.ts), ts: e.ts, task: e.detail || "", tools: 0, status: "running", credits: 0, result: "", end: 0 };
      out.push(t);
      open[e.run] = t;
    } else if (e.kind === "run_end" && open[e.run]) {
      Object.assign(open[e.run], { end: Date.parse(e.ts), status: e.status === "ok" ? "ok" : "failed", credits: e.credits || 0, result: e.text || "" });
      delete open[e.run];
    } else if (e.kind === "tool" && open[e.run]) open[e.run].tools++;
  }
  return out;
}

function buildTools() {
  const out = [], pending = {};
  for (const e of store.events) {
    if (e.kind === "tool") {
      const t = { seq: e.seq, ts: e.ts, agent: e.agent, item: e.item || "", run: e.run || "", name: e.text || "", input: e.detail || "", result: "", output: "", done: false };
      out.push(t);
      (pending[e.run] ||= []).push(t);
    } else if (e.kind === "tool_result") {
      const q = pending[e.run] || [];
      const t = q.find((x) => !x.done && x.name === e.text) || q.find((x) => !x.done);
      if (t) { t.done = true; t.result = e.status || "ok"; t.output = e.detail || e.text || ""; }
    }
  }
  return out;
}

/* One disclosure per row, holding every non-empty part, so a row has one control. */
function detailsCell(parts) {
  const have = parts.filter(([, text]) => text);
  if (!have.length) return "";
  return h("details", {}, h("summary", {}, "View"), have.map(([label, text]) => [h("strong", { class: "dl" }, label), h("pre", { tabindex: "0" }, text)]));
}
const statusBadge = (s) => (s ? h("span", { class: "badge st-" + s }, s) : "");
const runLink = (run) => h("button", { type: "button", class: "link", title: "Show its events", onclick: () => { $("f-run").value = run; setFeedView("events"); } }, run);

function taskCols() {
  return [
    { key: "start", label: "Started", sortable: true, cls: "c-time", cell: (r) => stamp(r.ts) },
    { key: "agent", label: "Agent", sortable: true, value: (r) => short(r.agent), cell: (r) => short(r.agent) },
    { key: "item", label: "Item", sortable: true, cls: "c-nowrap", cell: (r) => r.item || "goal" },
    { key: "mode", label: "Mode", sortable: true },
    { key: "model", label: "Model", sortable: true, cls: "c-nowrap" },
    { key: "run", label: "Run", sortable: true, cell: (r) => runLink(r.run) },
    { key: "status", label: "Status", sortable: true, cell: (r) => statusBadge(r.status) },
    { key: "dur", label: "Time taken", sortable: true, value: (r) => (r.end ? r.end - r.start : Infinity), cell: (r) => (r.end ? lasted(r.end - r.start) : "") },
    { key: "tools", label: "Tools", sortable: true },
    { key: "credits", label: "Credits", sortable: true, cell: (r) => (r.credits ? r.credits.toFixed(2) : "") },
    { key: "more", label: "Details", cls: "c-wide", cell: (r) => detailsCell([["Task", r.task], ["Result", r.result]]) },
  ];
}

function toolCols() {
  return [
    { key: "ts", label: "Time", sortable: true, cls: "c-time", value: (r) => r.seq, cell: (r) => stamp(r.ts) },
    { key: "agent", label: "Agent", sortable: true, value: (r) => short(r.agent), cell: (r) => short(r.agent) },
    { key: "item", label: "Item", sortable: true, cls: "c-nowrap" },
    { key: "run", label: "Run", sortable: true, cell: (r) => (r.run ? runLink(r.run) : "") },
    { key: "name", label: "Tool", sortable: true },
    { key: "result", label: "Result", sortable: true, cell: (r) => statusBadge(r.result) },
    { key: "more", label: "Details", cls: "c-wide", cell: (r) => detailsCell([["Input", r.input], ["Output", r.output]]) },
  ];
}

/* ---------- rendering ---------- */

function feedOrder() {
  if (fv.view === "events") return fv.order;
  const s = fv.sort[fv.view];
  return s.key === TIME_KEY[fv.view] ? s.dir : null;
}

function renderFeedControls() {
  for (const [id, v] of [["v-events", "events"], ["v-tasks", "tasks"], ["v-tools", "tools"]]) $(id).setAttribute("aria-pressed", String(fv.view === v));
  const o = feedOrder();
  $("f-order").textContent = o === "desc" ? "Newest first" : o === "asc" ? "Oldest first" : "Sort by time";
  $("f-follow").disabled = fv.view !== "events" || fv.order !== "asc";
  $("f-follow-label").classList.toggle("off", $("f-follow").disabled);
}

export function setFeedView(v) {
  fv.view = v;
  renderFeedControls();
  renderFeed(true);
}

function setFeedOrder(dir) {
  if (fv.view === "events") fv.order = dir;
  else fv.sort[fv.view] = { key: TIME_KEY[fv.view], dir };
  renderFeedControls();
  renderFeed(true);
}

let renderedSeq = 0;
let actFrame = 0;
function scheduleActivity() {
  if (actFrame) return;
  actFrame = requestAnimationFrame(() => { actFrame = 0; renderActivity(); });
}

function renderActivity() {
  const box = $("activity");
  const tasks = fv.view === "tasks";
  const all = tasks ? buildTasks() : buildTools();
  const text = tasks
    ? (r) => [r.agent, r.item, r.run, r.mode, r.model, r.status, r.task, r.result].join("\n")
    : (r) => [r.agent, r.item, r.run, r.name, r.result, r.input, r.output].join("\n");
  const rows = all.filter((r) => rowPasses(r, text(r)));
  const noun = tasks ? "task" : "tool call";
  const shown = Math.min(rows.length, fv.limit[fv.view]);
  box.replaceChildren(
    h("p", { class: "count", role: "status" }, rows.length === all.length ? plural(all.length, noun) : `${rows.length} of ${plural(all.length, noun)}`),
    rows.length ? dataTable({
      caption: tasks ? "Tasks" : "Tool calls",
      cols: tasks ? taskCols() : toolCols(),
      rows, sort: fv.sort[fv.view], limit: shown,
      onSort: (s) => { fv.sort[fv.view] = s; renderFeedControls(); renderActivity(); },
      onMore: () => { fv.limit[fv.view] += 200; renderActivity(); },
    }) : null);
  fv.total = rows.length === 0 ? all.length : -1;
  renderFeedEmpty();
}

function more(label, text) {
  return text ? h("details", {}, h("summary", {}, label), h("pre", { tabindex: "0" }, text)) : null;
}

function evNode(e) {
  const who = h("div", { class: "who" });
  if (e.agent) who.append(h("span", { class: "a" }, short(e.agent)));
  if (e.item) who.append(h("span", {}, e.item));
  if (e.run) who.append(h("span", {}, e.run));
  let body;
  switch (e.kind) {
    case "run_start": body = h("div", { class: "body" }, `Started ${e.text}${e.status === "resumed" ? ", resumed session" : ""}`, more("Task", e.detail)); break;
    case "run_end": body = h("div", { class: "body" }, `${e.status === "ok" ? "Finished" : "Failed"}${e.credits ? `, ${e.credits.toFixed(2)} credits` : ""}`, more("Result", e.text)); break;
    case "handoff": body = h("div", { class: "body" }, `${short(e.from)} to ${short(e.to)}: ${e.text}`, e.detail ? h("div", { class: "meta" }, `Next: ${e.detail}`) : null); break;
    case "question": body = h("div", { class: "body" }, `${short(e.from)} asks ${short(e.to)}: ${e.text}`); break;
    case "answer": body = h("div", { class: "body" }, `${short(e.from)} answers ${short(e.to)}: ${e.text}`); break;
    case "escalation": body = h("div", { class: "body" }, e.text); break;
    case "gate": body = h("div", { class: "body" }, e.status === "passed" ? `Checks passed at ${e.text.replace(/^gate passed at /, "")}` : `${e.text}${e.to ? `, back to ${short(e.to)}` : ""}`, more("Findings", e.detail)); break;
    case "message": {
      body = h("div", { class: "body md" });
      renderMarkdown(e.text || "", body, "");
      break;
    }
    default: body = h("div", { class: "body" }, e.text, more("More", e.detail));
  }
  return h("li", { class: `ev ${e.kind}` }, h("time", { datetime: e.ts, title: new Date(e.ts).toLocaleString() }, clock(e.ts)), who.children.length ? who : null, body);
}

export function renderFeed(full) {
  const feed = $("feed");
  const events_ = fv.view === "events";
  feed.hidden = !events_;
  $("activity").hidden = events_;
  if (!events_) { full ? renderActivity() : scheduleActivity(); return; }
  if (full) { feed.replaceChildren(); renderedSeq = 0; }
  let fresh = store.events.filter((e) => e.seq > renderedSeq && passes(e));
  if (full) fresh = fresh.slice(-FEED_CAP);
  const asc = fv.order === "asc";
  for (const e of fresh) (asc ? feed.append(evNode(e)) : feed.prepend(evNode(e)));
  renderedSeq = store.events.length ? store.events[store.events.length - 1].seq : 0;
  while (feed.children.length > FEED_CAP) (asc ? feed.firstChild : feed.lastChild).remove();
  if (asc && $("f-follow").checked && fresh.length) feed.lastElementChild.scrollIntoView({ block: "end" });
  renderFeedEmpty();
}

/* fv.total: how many rows exist before filtering in a table view; -1 when there are rows to show. */
export function renderFeedEmpty() {
  const p = $("feed-empty");
  let msg = "";
  const filtered = !!(filterValues().a || filterValues().i || filterValues().r || filterValues().q);
  if (store.eventsFailed) msg = "Could not load events. Reload the page.";
  else if (!store.eventsLoaded) msg = "Loading events.";
  else if (fv.view === "events" && !$("feed").children.length) msg = store.events.length ? "No events match." : "No events yet. Add a goal to start.";
  else if (fv.view !== "events" && fv.total >= 0) msg = fv.total && filtered ? "Nothing matches." : fv.view === "tasks" ? "No tasks yet." : "No tool calls yet.";
  p.textContent = msg;
  p.hidden = !msg;
}

export function initActivity() {
  for (const [id, v] of [["v-events", "events"], ["v-tasks", "tasks"], ["v-tools", "tools"]]) $(id).addEventListener("click", () => setFeedView(v));
  for (const id of ["f-agent", "f-item"]) $(id).addEventListener("change", () => renderFeed(true));
  for (const id of ["f-run", "f-q"]) $(id).addEventListener("input", () => renderFeed(true));
  $("f-order").addEventListener("click", () => setFeedOrder(feedOrder() === "desc" ? "asc" : "desc"));
  const topBtn = $("feed-top");
  const syncTopBtn = () => { if (topBtn) topBtn.hidden = window.scrollY < 320; };
  window.addEventListener("scroll", syncTopBtn, { passive: true });
  if (topBtn) topBtn.addEventListener("click", () => {
    const reduce = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    window.scrollTo({ top: 0, behavior: reduce ? "auto" : "smooth" });
  });
  syncTopBtn();
  renderFeedControls();
  on("state", () => {
    if (!store.state) return;
    fillSelect($("f-agent"), store.state.agents.map((x) => x.name));
    fillSelect($("f-item"), store.state.items.map((x) => x.id));
    fillRunList($("f-run-list"), store.state.runs || []);
    renderFeedEmpty();
  });
  on("events", () => {
    if (!store.eventsLoaded && !store.eventsFailed) { renderFeedEmpty(); return; }
    renderFeed(!renderedSeq && !$("feed").children.length);
    if (fv.view !== "events") scheduleActivity();
  });
  onReset(() => {
    $("feed").replaceChildren();
    renderedSeq = 0;
    for (const id of ["f-run", "f-agent", "f-item", "f-q"]) $(id).value = "";
    fv.limit = { tasks: 200, tools: 200 };
    renderFeedEmpty();
  });
}

function fillSelect(sel, values) {
  const current = sel.value;
  const have = [...sel.options].slice(1).map((o) => o.value).join();
  if (have === values.join()) return;
  sel.replaceChildren(h("option", { value: "" }, "All"), ...values.map((v) => h("option", { value: v }, v)));
  sel.value = values.includes(current) ? current : "";
}

function fillRunList(listEl, runs) {
  if (!listEl) return;
  const sig = runs.map((r) => `${r.id}:${r.status}`).join("|");
  if (listEl.dataset.sig === sig) return;
  listEl.dataset.sig = sig;
  listEl.replaceChildren(...[...runs].reverse().map((r) =>
    h("option", { value: r.id }, `${r.id} \u00b7 ${r.agent} \u00b7 ${r.item || r.mode} (${r.status})`)));
}
