"use strict";

// Everything an agent wrote is untrusted text. Nodes are built with textContent only.
const $ = (id) => document.getElementById(id);

/* Stages come from the project's preset. Until the first state arrives, a project is software-engineering. */
const FALLBACK_STAGES = ["spec", "mockup", "api", "build", "verify", "uat", "userdocs", "done"];
const pipelines = () => (state && state.preset && state.preset.pipelines) || [];
const pipelineFor = (kind) => pipelines().find((p) => p.name === kind) || pipelines().find((p) => p.name === (state.preset || {}).defaultPipeline);
/* Every stage any pipeline uses, the default pipeline's first. */
function allStages() {
  const ps = pipelines();
  if (!ps.length) return FALLBACK_STAGES;
  const out = [...pipelineFor("").stages];
  for (const p of ps) p.stages.forEach((s, i) => {
    if (out.includes(s)) return;
    const j = i > 0 ? out.indexOf(p.stages[i - 1]) : -1;
    out.splice(j >= 0 ? j + 1 : out.length, 0, s);
  });
  return out;
}

let state = null;
let events = [];
let lastSeq = 0;
let renderedSeq = 0;
let eventsLoaded = false;
let eventsFailed = false;
let projects = [];
let projectsMeta = { dir: "", dirExists: true, monitorOnly: false };
let cur = null;
let es = null;
let switchSeq = 0;
let ready = false;

const api = (path) => `/api/projects/${encodeURIComponent(cur)}${path}`;

function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === false || v == null) continue;
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else el.setAttribute(k, v === true ? "" : v);
  }
  for (const kid of kids.flat()) {
    if (kid == null || kid === false) continue;
    el.append(kid.nodeType ? kid : document.createTextNode(String(kid)));
  }
  return el;
}

const short = (n) => (n || "").replace(/^swarm-/, "");
const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;
const clock = (ts) => new Date(ts).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });

async function post(path, body) {
  const r = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Swarm": "1" },
    body: JSON.stringify(body || {}),
  });
  if (!r.ok) throw new Error((await r.text()).trim() || r.statusText);
  return r.json();
}

/* ---------- state ---------- */

function setPill(text, cls) {
  const p = $("run-state");
  p.textContent = text;
  p.className = "pill" + (cls ? " " + cls : "");
}

async function refreshState() {
  if (!cur) return;
  const mine = cur;
  try {
    const r = await fetch(api("/state"));
    if (!r.ok) throw new Error(r.statusText);
    const s = await r.json();
    if (mine !== cur) return;
    state = s;
  } catch (e) {
    setPill("Server unreachable", "paused");
    return;
  }
  renderState();
}

/* ---------- projects ---------- */

async function refreshProjects() {
  try {
    const r = await fetch("/api/projects");
    if (!r.ok) throw new Error(r.statusText);
    projectsMeta = await r.json();
  } catch (e) {
    setPill("Server unreachable", "paused");
    return;
  }
  projects = projectsMeta.projects;
  renderProjectSwitch();
  const asked = new URLSearchParams(location.search).get("project");
  const want = projects.some((p) => p.name === cur) ? cur
    : projects.some((p) => p.name === asked) ? asked
    : projects.length ? projects[0].name : null;
  if (!ready || want !== cur) { ready = true; await selectProject(want); }
  else if (state) renderAlerts();
}

function renderProjectSwitch() {
  const sel = $("project");
  const sig = projects.map((p) => `${p.name}:${p.escalated}`).join("|");
  sel.hidden = projects.length === 0;
  $("new-project").hidden = projectsMeta.monitorOnly || projects.length === 0;
  $("manage-project").hidden = projectsMeta.monitorOnly || projects.length === 0;
  if (sel.dataset.sig !== sig) {
    sel.dataset.sig = sig;
    sel.replaceChildren(...projects.map((p) => h("option", { value: p.name }, p.escalated ? `${p.name} (${p.escalated} need you)` : p.name)));
  }
  if (cur) sel.value = cur;
}

async function selectProject(name) {
  const mine = ++switchSeq;
  if (es) { es.close(); es = null; }
  cur = name;
  state = null; events = []; lastSeq = 0; renderedSeq = 0; eventsLoaded = false; eventsFailed = false;
  $("feed").replaceChildren();
  $("alerts").replaceChildren();
  $("alerts").dataset.sig = "";
  $("f-run").value = "";
  $("f-agent").value = "";
  $("f-item").value = "";
  const u = new URL(location.href);
  if (name) u.searchParams.set("project", name); else u.searchParams.delete("project");
  history.replaceState(null, "", u);
  if (name) $("project").value = name;

  const has = !!name;
  $("workspace").hidden = !has;
  $("no-project").hidden = has;
  if (!has) {
    const m = projectsMeta;
    $("no-project-text").textContent = m.monitorOnly ? "This monitor is read-only, and nothing was found in " + m.dir + "."
      : m.dirExists ? `Each project gets its own folder in ${m.dir}, its own goals and its own agents.`
      : `${m.dir} does not exist or is not writable.`;
    $("no-project-new").hidden = m.monitorOnly;
    $("toggle-run").hidden = true;
    $("new-goal").hidden = true;
    setPill(m.monitorOnly ? "Monitor only" : "Idle");
    $("autonomy").textContent = "";
    $("credits").textContent = "";
    $("rail").replaceChildren();
    return;
  }
  renderFeedEmpty();
  await refreshState();
  if (mine !== switchSeq) return;
  try {
    const r = await fetch(api("/events?limit=1500"));
    if (!r.ok) throw new Error(r.statusText);
    const evs = await r.json();
    if (mine !== switchSeq) return;
    events = evs;
    lastSeq = events.length ? events[events.length - 1].seq : 0;
    eventsLoaded = true;
    renderFeed(true);
    renderGraph();
  } catch (e) {
    if (mine !== switchSeq) return;
    eventsFailed = true;
    renderFeedEmpty();
    return;
  }
  es = new EventSource(api(`/stream?since=${lastSeq}`));
  es.onmessage = (m) => onEvent(JSON.parse(m.data));
  es.onerror = () => setPill("Reconnecting", "paused");
  es.onopen = () => { if (state) renderState(); };
}

function renderState() {
  const running = state.agents.filter((a) => a.status === "running").length;
  const pinfo = projects.find((p) => p.name === cur);
  const settingUp = !!pinfo && pinfo.setup === "running";
  if (state.monitorOnly) setPill("Monitor only");
  else if (settingUp) setPill("Setting up", "paused");
  else if (state.paused) setPill("Paused", "paused");
  else setPill(running ? `Running ${running}` : "Idle", running ? "running" : "");
  $("autonomy").textContent = `autonomy ${state.autonomy}`;
  $("credits").textContent = `credits ${state.credits.toFixed(1)}` + (state.maxCredits ? ` of ${state.maxCredits}` : "");
  $("toggle-run").hidden = state.monitorOnly || settingUp;
  $("toggle-run").textContent = state.paused ? "Resume" : "Pause";
  $("new-goal").hidden = state.monitorOnly;

  renderRail();
  renderAgents();
  renderAlerts();
  renderItems();
  renderDecisions();
  fillSelect($("f-agent"), state.agents.map((a) => a.name));
  fillSelect($("f-item"), state.items.map((i) => i.id));
  renderGraph();
  renderFeedEmpty();
}

function fillSelect(sel, values) {
  const cur = sel.value;
  const have = [...sel.options].slice(1).map((o) => o.value).join();
  if (have === values.join()) return;
  sel.replaceChildren(h("option", { value: "" }, "All"), ...values.map((v) => h("option", { value: v }, v)));
  sel.value = values.includes(cur) ? cur : "";
}

function stageOf(it) {
  return it.status === "done" ? "done" : it.stage;
}

/* The header rail: one segment per stage, count of items, one flag word. */
function renderRail() {
  const runningItems = new Set(state.agents.filter((a) => a.status === "running" && a.item).map((a) => a.item));
  const cells = allStages().map((st) => {
    const here = state.items.filter((i) => stageOf(i) === st);
    let flag = "", cls = here.length ? "" : "none";
    if (here.some((i) => i.status === "escalated")) { flag = "escalated"; cls = "stop"; }
    else if (here.some((i) => i.status === "blocked" || i.status === "needs-review")) { flag = here.some((i) => i.status === "needs-review") ? "needs review" : "blocked"; cls = "wait"; }
    else if (here.some((i) => runningItems.has(i.id))) { flag = "running"; cls = "run"; }
    return h("li", { class: cls },
      h("div", { class: "n" }, here.length),
      h("div", { class: "s" }, st),
      h("div", { class: "f" }, flag));
  });
  $("rail").replaceChildren(...cells);
}

function renderAgents() {
  if (!state.agents.length) {
    $("agents").replaceChildren(h("li", { class: "empty" }, "No agents in .agents/agents or .kiro/agents."));
    return;
  }
  $("agents").replaceChildren(...state.agents.map((a) =>
    h("li", { class: "agent " + a.status },
      h("button", { type: "button", "aria-label": `Show ${short(a.name)} in the feed`, onclick: () => { $("f-agent").value = a.name; showTab("feed"); renderFeed(true); } },
        h("div", { class: "name" }, h("span", { class: "dot", "aria-hidden": "true" }), short(a.name)),
        h("div", { class: "state" }, a.status === "running" ? `${a.mode} on ${a.item || "goal"}` : "Idle"),
        a.last ? h("div", { class: "last" }, a.last) : null))));
}

function renderAlerts() {
  const out = [];
  const info = projects.find((p) => p.name === cur);
  const setup = info ? info.setup : "";
  for (const [key, cli] of [["kiro", projectsMeta.kiro], ["agy", projectsMeta.agy]]) {
    if (cli && !cli.ok) {
      out.push(h("div", { class: "alert", role: "alert", "data-key": key + ":" + cli.message },
        h("strong", {}, "Agents are on hold"), cli.message));
    }
  }
  if (setup === "running") {
    out.push(h("div", { class: "alert warn", role: "status", "data-key": "setup:running" },
      h("strong", {}, `Setting up ${cur}`), "Installing dependencies and creating the database. Agents start when this finishes."));
  } else if (setup === "failed") {
    out.push(h("div", { class: "alert", role: "alert", "data-key": "setup:failed" },
      h("strong", {}, `Setup of ${cur} failed`), info.setupMsg || "See the feed for the output.",
      h("div", { class: "row" }, h("button", { type: "button", onclick: () => post(api("/setup")).then(refreshProjects) }, "Retry setup"))));
  }
  for (const o of projects.filter((p) => p.name !== cur && p.escalated > 0)) {
    out.push(h("div", { class: "alert", role: "alert", "data-key": `other:${o.name}:${o.escalated}` },
      h("strong", {}, `${o.name} needs you`), `${o.escalated} escalated ${o.escalated === 1 ? "item" : "items"}.`,
      h("div", { class: "row" }, h("button", { type: "button", onclick: () => selectProject(o.name) }, `Open ${o.name}`))));
  }
  if (state.paused && state.pauseReason && !state.pauseReason.startsWith("paused from") && setup !== "running" && setup !== "failed") {
    out.push(h("div", { class: "alert warn", role: "alert" },
      h("strong", {}, "Hive paused"), state.pauseReason,
      h("div", { class: "row" }, h("button", { type: "button", onclick: () => post(api("/resume")).then(refreshState) }, "Resume"))));
  }
  for (const p of state.problems || []) {
    const gaveUp = p.repairs >= 2;
    out.push(h("div", { class: "alert" + (gaveUp ? "" : " warn"), role: gaveUp ? "alert" : "status", "data-key": "doc:" + p.path + ":" + p.repairs },
      h("strong", {}, `${p.path} is not valid`),
      h("ul", {}, p.issues.map((i) => h("li", {}, i))),
      gaveUp ? "Automatic repair did not fix it. Edit the file, then it is picked up on the next check."
        : p.repairs ? "Repair run started." : "The product owner repairs it next. Until then it is not routed."));
  }
  for (const g of state.goals.filter((x) => x.status === "stuck")) {
    out.push(h("div", { class: "alert", role: "alert", "data-key": g.file },
      h("strong", {}, `Goal ${g.file} was not planned`),
      "Planning failed repeatedly. Check the feed, then retry.",
      h("div", { class: "row" }, h("button", { type: "button", onclick: () => post(api(`/goals/${encodeURIComponent(g.file)}/retry`)).then(refreshState) }, "Retry"))));
  }
  for (const it of state.items.filter((i) => i.status === "escalated")) {
    const ta = h("textarea", { rows: 3, id: `reply-${it.id}` });
    const err = h("div", { class: "err", role: "alert" });
    const review = (it.escalation || "").startsWith("E8");
    const approve = h("button", { type: "button", class: "primary", onclick: () => send(ta.value.trim() ? "Changes requested: " + ta.value.trim() : "Approved. Release to the next stage.") }, "Approve");
    ta.addEventListener("input", () => { approve.textContent = ta.value.trim() ? "Request changes" : "Approve"; });
    const send = async (text) => {
      try { await post(api(`/escalations/${encodeURIComponent(it.id)}/answer`), { text }); refreshState(); }
      catch (e) { err.textContent = e.message; }
    };
    out.push(h("div", { class: "alert", role: "alert", "data-key": it.id },
      h("strong", {}, `${it.id} ${it.title}`),
      it.escalation || "No reason recorded.",
      h("label", { for: ta.id }, review ? "Changes you want (leave empty to approve)" : "Reply"), ta, err,
      h("div", { class: "row" },
        review ? h("button", { type: "button", onclick: () => { showTab("docs"); showDoc("view:gallery"); } }, "Open mockups") : null,
        review ? approve : null,
        review ? null : h("button", { type: "button", class: "primary", onclick: () => send(ta.value) }, "Send reply"))));
  }
  // Rebuild only when the set of alerts changes, so typed text survives a refresh.
  const sig = out.map((n) => n.dataset.key || n.textContent).join("|");
  if (sig !== $("alerts").dataset.sig) {
    $("alerts").dataset.sig = sig;
    $("alerts").replaceChildren(...out);
  }
}

function track(it) {
  const pl = pipelineFor(it.kind);
  const stages = pl ? pl.stages : FALLBACK_STAGES;
  const idx = stages.indexOf(stageOf(it));
  const segs = stages.map((_, i) => h("i", { class: i < idx || (i === idx && it.status === "done") ? "past" : i === idx ? "now" : "" }));
  return h("span", { class: "track", role: "img", "aria-label": `Stage ${stageOf(it)}, ${idx + 1} of ${stages.length}` }, segs);
}

function renderItems() {
  $("board-empty").hidden = state.items.length > 0;
  $("board").replaceChildren(...state.items.map((it) => {
    const hand = it.handoffs || [], qs = it.questions || [];
    return h("li", { class: "item" + (it.status === "done" ? " done" : "") },
      h("div", { class: "head" }, h("span", { class: "id" }, it.id), h("span", { class: "t" }, it.title), it.kind && state.preset && it.kind !== state.preset.defaultPipeline ? h("span", { class: "mono" }, it.kind) : null),
      h("div", { class: "line" }, track(it), h("span", {}, stageOf(it)), h("span", {}, short(it.owner)),
        h("span", { class: "badge " + it.status }, (it.status || "ready").replace("-", " ")),
        it.req && it.req !== "TBD" ? h("span", { class: "mono" }, it.req) : null, it.size ? h("span", { class: "mono" }, it.size) : null),
      (hand.length || qs.length) ? h("details", {},
        h("summary", {}, `${plural(hand.length, "handoff")}, ${plural(qs.length, "question")}`),
        h("ul", {},
          hand.map((r) => h("li", {}, `${short(r[1])} to ${short(r[2])}: ${r[3] || ""}`)),
          qs.map((q) => h("li", {}, `${short(q[1])} asks ${short(q[2])}: ${q[3] || ""} (${q[5] || "open"})`)))) : null);
  }));
}

function renderDecisions() {
  const ul = $("decisions");
  $("dec-empty").hidden = state.decisions.length > 0;
  $("dec-note").hidden = state.decisions.length === 0;
  ul.replaceChildren(...state.decisions.map((d) => h("li", {},
    h("strong", {}, `${d.id} ${d.title}`), d.assumption ? " (assumption)" : "",
    h("div", { class: "meta" }, `${short(d.by)}, ${d.date}, ${d.path}`))));
}

/* ---------- feed ---------- */

function passes(e) {
  const a = $("f-agent").value, i = $("f-item").value, r = $("f-run").value.trim();
  if (a && e.agent !== a && e.from !== a && e.to !== a) return false;
  if (i && e.item !== i) return false;
  if (r && e.run !== r) return false;
  if (!$("f-tools").checked && (e.kind === "tool" || e.kind === "tool_result")) return false;
  return true;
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
    case "run_start": body = h("div", { class: "body" }, `Started ${e.text}`, more("Task", e.detail)); break;
    case "run_end": body = h("div", { class: "body" }, `${e.status === "ok" ? "Finished" : "Failed"}${e.credits ? `, ${e.credits.toFixed(2)} credits` : ""}`, more("Result", e.text)); break;
    case "tool": body = h("div", { class: "body" }, h("span", { class: "k" }, e.status || "tool"), e.text, more("Input", e.detail)); break;
    case "tool_result": body = h("div", { class: "body" }, `${e.status}: ${e.text || ""}`, more("Output", e.detail)); break;
    case "handoff": body = h("div", { class: "body" }, `${short(e.from)} to ${short(e.to)}: ${e.text}`, e.detail ? h("div", { class: "meta" }, `Next: ${e.detail}`) : null); break;
    case "question": body = h("div", { class: "body" }, `${short(e.from)} asks ${short(e.to)}: ${e.text}`); break;
    case "answer": body = h("div", { class: "body" }, `${short(e.from)} answers ${short(e.to)}: ${e.text}`); break;
    case "escalation": body = h("div", { class: "body" }, e.text); break;
    default: body = h("div", { class: "body" }, e.text, more("More", e.detail));
  }
  return h("li", { class: `ev ${e.kind} ${e.kind === "tool_result" ? e.status : ""}` }, h("time", { datetime: e.ts }, clock(e.ts)), who.children.length ? who : null, body);
}

function renderFeed(full) {
  const feed = $("feed");
  if (full) { feed.replaceChildren(); renderedSeq = 0; }
  const fresh = events.filter((e) => e.seq > renderedSeq && passes(e));
  for (const e of fresh) feed.append(evNode(e));
  renderedSeq = events.length ? events[events.length - 1].seq : 0;
  while (feed.children.length > 1500) feed.firstChild.remove();
  if ($("f-follow").checked && fresh.length) feed.lastElementChild.scrollIntoView({ block: "end" });
  renderFeedEmpty();
}

function renderFeedEmpty() {
  const p = $("feed-empty");
  let msg = "";
  if (eventsFailed) msg = "Could not load events. Reload the page.";
  else if (!eventsLoaded) msg = "Loading events.";
  else if (!$("feed").children.length) msg = events.length ? "No events match these filters." : "No events yet. Add a goal to start.";
  p.textContent = msg;
  p.hidden = !msg;
}

function onEvent(e) {
  if (e.seq <= lastSeq) return;
  lastSeq = e.seq;
  events.push(e);
  if (events.length > 5000) events = events.slice(-5000);
  renderFeed(false);
  if (["handoff", "question", "answer"].includes(e.kind)) renderGraph();
  if (["run_start", "run_end", "escalation", "handoff"].includes(e.kind)) refreshState();
}

/* ---------- interactions graph ---------- */

function renderGraph() {
  if (!state) return;
  const svg = $("graph");
  const names = [...state.agents.map((a) => a.name), "user"];
  const inter = events.filter((e) => ["handoff", "question", "answer"].includes(e.kind));
  $("graph-empty").hidden = inter.length > 0;
  const cx = 320, cy = 230, R = 175;
  const pos = {};
  names.forEach((n, i) => {
    const a = (2 * Math.PI * i) / names.length - Math.PI / 2;
    pos[n] = [cx + R * Math.cos(a), cy + R * Math.sin(a)];
  });
  const drawn = inter.filter((e) => pos[e.from] && pos[e.to]);
  const agg = new Map();
  for (const e of drawn) {
    const k = `${e.kind}|${e.from}|${e.to}`;
    agg.set(k, (agg.get(k) || 0) + 1);
  }
  const lastKey = drawn.length ? `${drawn.at(-1).kind}|${drawn.at(-1).from}|${drawn.at(-1).to}` : "";
  const NS = "http://www.w3.org/2000/svg";
  const s = (tag, attrs, text) => {
    const el = document.createElementNS(NS, tag);
    for (const [k, v] of Object.entries(attrs || {})) el.setAttribute(k, v);
    if (text != null) el.textContent = text;
    return el;
  };
  const kids = [];
  const defs = s("defs");
  const m = s("marker", { id: "arr", viewBox: "0 0 10 10", refX: 9, refY: 5, markerWidth: 9, markerHeight: 9, markerUnits: "userSpaceOnUse", orient: "auto-start-reverse" });
  m.append(s("path", { d: "M0 0L10 5L0 10z", fill: "context-stroke" }));
  defs.append(m);
  kids.push(defs);
  for (const [k, n] of agg) {
    const [kind, f, t] = k.split("|");
    const [x1, y1] = pos[f], [x2, y2] = pos[t];
    const dx = x2 - x1, dy = y2 - y1, len = Math.hypot(dx, dy) || 1;
    const ux = dx / len, uy = dy / len;
    const off = 14 * (kind === "handoff" ? 0 : kind === "question" ? 1 : -1);
    const sx = x1 + ux * 26 - uy * off, sy = y1 + uy * 26 + ux * off;
    const ex = x2 - ux * 30 - uy * off, ey = y2 - uy * 30 + ux * off;
    kids.push(s("line", { class: `edge ${kind}${k === lastKey ? " latest" : ""}`, x1: sx, y1: sy, x2: ex, y2: ey, "stroke-width": 1 + Math.min(5, Math.log2(n + 1) * 1.5), "marker-end": "url(#arr)" }));
    kids.push(s("text", { class: "count", x: (sx + ex) / 2, y: (sy + ey) / 2 + 4, "text-anchor": "middle" }, String(n)));
  }
  for (const n of names) {
    const a = state.agents.find((x) => x.name === n);
    const g = s("g", { class: "node" + (a && a.status === "running" ? " running" : "") });
    g.append(s("circle", { cx: pos[n][0], cy: pos[n][1], r: 24 }));
    g.append(s("text", { x: pos[n][0], y: pos[n][1] + 42, "text-anchor": "middle" }, short(n) || n));
    kids.push(g);
  }
  svg.replaceChildren(...kids);

  $("inter").replaceChildren(...inter.slice(-15).reverse().map((e) =>
    h("tr", {},
      h("td", { "data-label": "Time" }, clock(e.ts)),
      h("td", { "data-label": "From" }, short(e.from)),
      h("td", { "data-label": "To" }, short(e.to)),
      h("td", { "data-label": "Type" }, e.kind),
      h("td", { "data-label": "Item" }, e.item || ""),
      h("td", { "data-label": "Note" }, e.text || ""))));
}

/* ---------- docs viewer ---------- */

let docs = [];
let docPath = null;
let docsFor = null;
const docUrl = (path) => api("/docs/file?path=" + encodeURIComponent(path));

async function loadDocs() {
  try {
    const r = await fetch(api("/docs"));
    if (!r.ok) throw new Error(r.statusText);
    docs = await r.json();
    docsFor = cur;
  } catch (e) { docs = []; }
  renderDocList();
}

function openDocsTab() {
  if (docsFor !== cur) { docPath = null; $("doc-view").replaceChildren(h("p", { class: "empty" }, "Select a document.")); }
  loadDocs().then(() => {
    const want = decodeURIComponent((location.hash.match(/doc=([^&]+)/) || [])[1] || "");
    if (!docPath && want && (want.startsWith("view:") || docs.some((d) => d.path === want))) showDoc(want);
    else if (docPath) showDoc(docPath, true);
  });
}

const SECTIONS = [
  ["requirements", "Requirements"], ["backlog", "Backlog"], ["project", "Brief and design system"], ["mockups", "Mockups"],
  ["database", "Database and ERD"], ["diagrams", "Diagrams"], ["api", "API"], ["decisions", "Decisions"], ["adr", "ADRs"],
  ["user", "User docs"],
];
// Entries that are views, not files.
const VIEWS = {
  backlog: [{ path: "view:board", title: "Backlog board", kind: "view" }],
  mockups: [{ path: "view:gallery", title: "Mockup gallery", kind: "view" }],
};
const sectionLabel = (g) => (SECTIONS.find((s) => s[0] === g) || [g, g])[1];

function renderDocList() {
  const q = $("doc-q").value.trim().toLowerCase();
  const list = $("doc-list");
  const groups = new Map(SECTIONS.map((s) => [s[0], []]));
  for (const d of docs) {
    if (d.group === "mockups" && d.kind === "html") continue;
    if (q && !(d.path.toLowerCase().includes(q) || d.title.toLowerCase().includes(q))) continue;
    if (!groups.has(d.group)) groups.set(d.group, []);
    groups.get(d.group).push(d);
  }
  for (const [g, v] of Object.entries(VIEWS)) if (!q && groups.has(g) && (groups.get(g).length || docs.length)) groups.set(g, [...v, ...groups.get(g)]);
  for (const [g, items] of [...groups]) if (!items.length) groups.delete(g);
  $("doc-empty").hidden = groups.size > 0;
  $("doc-empty").textContent = docs.length ? "No match." : "No documents yet.";
  list.replaceChildren(...[...groups].map(([g, items]) => {
    const files = items.filter((d) => d.kind !== "view").length;
    return h("details", { open: q || items.some((d) => d.path === docPath) },
      h("summary", {}, sectionLabel(g), h("span", { class: "n" }, String(files))),
      h("ul", {}, items.map((d) => h("li", {},
        h("a", {
          href: "#doc=" + encodeURIComponent(d.path),
          "aria-current": d.path === docPath ? "page" : false,
          title: d.path,
          onclick: (ev) => { ev.preventDefault(); showDoc(d.path); },
        }, d.title, d.kind === "view" ? null : h("span", { class: "p" }, d.path.split("/").slice(1).join("/")))))));
  }));
}

async function showDoc(path, quiet) {
  diagramFrames.clear();
  const d = docs.find((x) => x.path === path) || (path.startsWith("view:") ? { kind: "view", title: path } : null);
  docPath = path;
  history.replaceState(null, "", "#doc=" + encodeURIComponent(path));
  if (!quiet) renderDocList();
  const view = $("doc-view");
  if (path === "view:board") { renderBoard(view); return; }
  if (path === "view:gallery") { renderGallery(view); return; }
  if (d && d.kind === "html") { renderPage(view, path, d); return; }
  try {
    const r = await fetch(docUrl(path));
    if (!r.ok) throw new Error((await r.text()).trim() || r.statusText);
    const text = await r.text();
    if (docPath !== path) return;
    const body = h("div", { class: "md" });
    if (d && d.kind === "text") body.append(h("pre", {}, h("code", {}, text)));
    else renderMarkdown(text, body, path);
    view.replaceChildren(docHead(path, d), body);
    if (!quiet) { view.scrollTop = 0; view.focus({ preventScroll: true }); }
  } catch (e) {
    view.replaceChildren(h("p", { class: "err" }, "Cannot open " + path + ": " + e.message));
  }
}

function docHead(path, d) {
  return h("header", { class: "doc-head" },
    h("span", { class: "mono" }, path),
    d ? h("span", { class: "meta" }, new Date(d.mtime * 1000).toLocaleString([], { dateStyle: "medium", timeStyle: "short" })) : null,
    h("a", { href: docUrl(path), target: "_blank", rel: "noopener" }, "Open raw"));
}

// Resolve a link or image target against the document that holds it. Returns a root-relative path or null.
function resolveDocPath(from, target) {
  const parts = from.split("/").slice(0, -1);
  for (const seg of target.split("/")) {
    if (seg === "" || seg === ".") continue;
    if (seg === "..") { if (!parts.length) return null; parts.pop(); } else parts.push(seg);
  }
  return parts.join("/");
}

function inline(text, from) {
  const out = [];
  const re = /(`[^`]+`)|(!\[([^\]]*)\]\(([^)\s]+)(?:\s+"[^"]*")?\))|(\[([^\]]+)\]\(([^)\s]+)(?:\s+"[^"]*")?\))|(\*\*([^*]+)\*\*)|(\*([^*\s][^*]*)\*)|(<(https?:\/\/[^>\s]+)>)/g;
  let last = 0, m;
  while ((m = re.exec(text))) {
    if (m.index > last) out.push(text.slice(last, m.index));
    if (m[1]) out.push(h("code", {}, m[1].slice(1, -1)));
    else if (m[2]) {
      const t = m[4];
      if (/^(https?:|data:|\/\/)/i.test(t)) out.push(h("span", { class: "img-ext" }, "[image: " + (m[3] || t) + "]"));
      else { const p = resolveDocPath(from, t.split("#")[0]); out.push(p ? h("img", { src: docUrl(p), alt: m[3] || "", loading: "lazy" }) : m[3]); }
    } else if (m[5]) out.push(linkNode(m[6], m[7], from));
    else if (m[8]) out.push(h("strong", {}, m[9]));
    else if (m[10]) out.push(h("em", {}, m[11]));
    else if (m[12]) out.push(linkNode(m[13], m[13], from));
    last = re.lastIndex;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}

function linkNode(label, target, from) {
  if (/^https?:\/\//i.test(target)) return h("a", { href: target, target: "_blank", rel: "noopener noreferrer" }, label);
  if (/^[a-z][a-z0-9+.-]*:/i.test(target) || target.startsWith("//")) return label;
  if (target.startsWith("#")) return label;
  const p = resolveDocPath(from, target.split("#")[0]);
  const known = p && docs.find((d) => d.path === p);
  if (!known) return h("span", { class: "dead", title: target }, label);
  return h("a", { href: "#doc=" + encodeURIComponent(p), onclick: (ev) => { ev.preventDefault(); showDoc(p); } }, label);
}

function renderMarkdown(src, into, from) {
  let lines = src.replace(/\r\n?/g, "\n").split("\n");
  if (lines[0] === "---") {
    const end = lines.indexOf("---", 1);
    if (end > 0) {
      const rows = lines.slice(1, end).map((l) => l.match(/^([A-Za-z_][\w-]*):\s*(.*)$/)).filter(Boolean);
      if (rows.length) into.append(h("dl", { class: "fm" }, rows.flatMap((r) => [h("dt", {}, r[1]), h("dd", {}, r[2].replace(/^"|"$/g, ""))])));
      lines = lines.slice(end + 1);
    }
  }
  const cells = (l) => l.trim().replace(/^\||\|$/g, "").split("|").map((c) => c.trim());
  const isRule = (l) => /^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$/.test(l);
  const item = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/;
  let i = 0;
  while (i < lines.length) {
    const l = lines[i];
    if (!l.trim()) { i++; continue; }
    let m;
    if ((m = l.match(/^(```|~~~)\s*(\S*)/))) {
      const buf = [];
      i++;
      while (i < lines.length && !lines[i].startsWith(m[1])) buf.push(lines[i++]);
      i++;
      if (m[2] === "mermaid") into.append(diagramNode(buf.join("\n")));
      else into.append(h("pre", {}, h("code", {}, buf.join("\n"))));
    } else if ((m = l.match(/^(#{1,6})\s+(.*?)\s*#*$/))) {
      into.append(h("h" + Math.min(m[1].length + 1, 6), {}, inline(m[2], from)));
      i++;
    } else if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(l)) { into.append(h("hr")); i++; }
    else if (l.includes("|") && i + 1 < lines.length && isRule(lines[i + 1])) {
      const head = cells(l);
      i += 2;
      const rows = [];
      while (i < lines.length && lines[i].includes("|") && lines[i].trim()) rows.push(cells(lines[i++]));
      into.append(h("div", { class: "tbl" }, h("table", {},
        h("thead", {}, h("tr", {}, head.map((c) => h("th", { scope: "col" }, inline(c, from))))),
        h("tbody", {}, rows.map((r) => h("tr", {}, head.map((_, k) => h("td", {}, inline(r[k] || "", from)))))))));
    } else if (l.startsWith(">")) {
      const buf = [];
      while (i < lines.length && lines[i].startsWith(">")) buf.push(lines[i++].replace(/^>\s?/, ""));
      const bq = h("blockquote", {});
      renderMarkdown(buf.join("\n"), bq, from);
      into.append(bq);
    } else if (item.test(l)) {
      const base = l.match(item)[1].length;
      const ordered = /\d/.test(l.match(item)[2]);
      const list = h(ordered ? "ol" : "ul", {});
      while (i < lines.length) {
        const im = lines[i].match(item);
        if (!im || im[1].length < base) break;
        if (im[1].length > base) {
          const sub = [];
          while (i < lines.length && (item.test(lines[i]) ? lines[i].match(item)[1].length > base : /^\s+\S/.test(lines[i]))) sub.push(lines[i++]);
          const holder = h("div", {});
          renderMarkdown(sub.map((x) => x.slice(Math.min(base + 2, x.match(/^\s*/)[0].length))).join("\n"), holder, from);
          (list.lastChild || list.appendChild(h("li"))).append(...holder.childNodes);
          continue;
        }
        const task = im[3].match(/^\[( |x|X)\]\s+(.*)$/);
        list.append(h("li", {}, task ? [h("input", { type: "checkbox", disabled: true, checked: task[1] !== " ", "aria-label": task[1] !== " " ? "done" : "not done" }), " ", inline(task[2], from)] : inline(im[3], from)));
        i++;
      }
      into.append(list);
    } else {
      const buf = [l];
      i++;
      while (i < lines.length && lines[i].trim() && !/^(#{1,6}\s|```|~~~|>|\s*([-*+]|\d+[.)])\s)/.test(lines[i]) && !(lines[i].includes("|") && i + 1 < lines.length && isRule(lines[i + 1]))) buf.push(lines[i++]);
      into.append(h("p", {}, inline(buf.join(" "), from)));
    }
  }
}

function renderPage(view, path, d) {
  const frame = h("iframe", { class: "doc-frame", src: docUrl(path), sandbox: "", title: d.title });
  const sizes = [["Fit", ""], ["360", "360px"], ["768", "768px"], ["1280", "1280px"]];
  const bar = h("div", { class: "vp", role: "group", "aria-label": "Preview width" }, sizes.map(([l, w]) =>
    h("button", { type: "button", "aria-pressed": w === "", onclick: (ev) => {
      frame.style.maxWidth = w || "none";
      for (const b of bar.children) b.setAttribute("aria-pressed", b === ev.currentTarget);
    } }, l)));
  view.replaceChildren(docHead(path, d), bar, frame);
}

const itemLink = (it) => h("a", { href: "#doc=" + encodeURIComponent(it.path), onclick: (ev) => { ev.preventDefault(); showDoc(it.path); } }, it.id);

function renderBoard(view) {
  const items = ((state && state.items) || []).filter((it) => !/-report$/.test(it.id));
  view.replaceChildren(h("header", { class: "doc-head" }, h("strong", {}, "Backlog board"), h("span", { class: "meta" }, plural(items.length, "item"))));
  if (!items.length) { view.append(h("p", { class: "empty" }, "No items yet.")); return; }
  const order = (it) => allStages().indexOf(it.stage);
  const sorted = [...items].sort((a, b) => order(a) - order(b) || a.id.localeCompare(b.id));
  view.append(h("div", { class: "tbl" }, h("table", {},
    h("thead", {}, h("tr", {}, ["Item", "Title", "Req", "Stage", "Owner", "Status", "Size"].map((c) => h("th", { scope: "col" }, c)))),
    h("tbody", {}, sorted.map((it) => h("tr", { class: "st-" + it.status },
      h("td", {}, itemLink(it)), h("td", {}, it.title), h("td", {}, it.req || ""), h("td", {}, it.stage),
      h("td", {}, short(it.owner)), h("td", {}, it.status), h("td", {}, it.size || "")))))));
}

async function renderGallery(view) {
  view.replaceChildren(h("header", { class: "doc-head" }, h("strong", {}, "Mockup gallery")), h("p", { class: "empty" }, "Loading"));
  const shots = docs.filter((d) => d.group === "mockups" && d.kind === "html" && /\/index\.html$/.test(d.path));
  const meta = new Map();
  try {
    const r = await fetch(docUrl("docs/design/mockups/INDEX.md"));
    if (r.ok) for (const l of (await r.text()).split("\n")) {
      const m = l.match(/^\|\s*\[(MK-\d+)\]\(([^)]+)\)(?:\s*\(\[preview\]\(([^)]+)\)\))?\s*\|\s*([^|]*)\|\s*([^|]*)\|\s*([^|]*)\|/);
      if (m) meta.set(m[1], { preview: m[3] ? "docs/design/mockups/" + m[3].trim() : "", title: m[4].trim(), status: m[5].trim(), req: m[6].trim() });
    }
  } catch (e) { /* index is optional */ }
  if (docPath !== "view:gallery") return;
  if (!shots.length) { view.replaceChildren(h("header", { class: "doc-head" }, h("strong", {}, "Mockup gallery")), h("p", { class: "empty" }, "No mockups yet.")); return; }
  const cards = shots.map((d) => {
    const id = (d.path.match(/(MK-\d+)/) || [])[1] || d.path;
    const m = meta.get(id) || {};
    const notes = docs.find((x) => x.path === d.path.replace(/index\.html$/, "notes.md"));
    const thumb = m.preview
      ? h("img", { src: docUrl(m.preview), alt: id + " preview", loading: "lazy" })
      : h("iframe", { src: docUrl(d.path), sandbox: "", tabindex: "-1", title: "", loading: "lazy", "aria-hidden": "true" });
    return h("li", { class: "card" },
      h("button", { type: "button", class: "thumb", "aria-label": "Open " + id, onclick: () => showDoc(d.path) }, thumb),
      h("div", { class: "cap" }, h("strong", {}, id + " " + (m.title || "")),
        h("span", { class: "meta" }, [m.status, m.req].filter(Boolean).join(" · ")),
        h("span", { class: "meta" },
          notes ? h("a", { href: "#doc=" + encodeURIComponent(notes.path), onclick: (ev) => { ev.preventDefault(); showDoc(notes.path); } }, "Notes") : null,
          notes && m.preview ? " · " : null,
          m.preview ? h("a", { href: docUrl(m.preview), target: "_blank", rel: "noopener" }, "Preview PNG") : null)));
  });
  view.replaceChildren(h("header", { class: "doc-head" }, h("strong", {}, "Mockup gallery"), h("span", { class: "meta" }, plural(shots.length, "mockup"))), h("ul", { class: "gallery" }, cards));
}

// Mermaid source is drawn by /diagram inside a sandboxed iframe with no network. Nothing it returns is inserted here.
const diagramFrames = new Map();
let diagramSeq = 0;
addEventListener("message", (ev) => {
  const d = ev.data;
  if (!d || d.swarmDiagram == null) return;
  for (const [id, f] of diagramFrames) {
    if (f.frame.contentWindow !== ev.source) continue;
    if (d.swarmDiagram === "ready") f.frame.contentWindow.postMessage({ id, src: f.src }, "*");
    else if (d.swarmDiagram === id) {
      f.frame.style.height = Math.min(Math.max(d.height || 0, 40), 4000) + 2 + "px";
      f.frame.style.width = "max(100%, " + Math.min(d.width || 0, 6000) + "px)";
      f.frame.classList.toggle("failed", !!d.failed);
    }
  }
});
function diagramNode(src) {
  const id = "g" + ++diagramSeq;
  const frame = h("iframe", { class: "diagram", src: "/diagram", sandbox: "allow-scripts", title: "Diagram", loading: "lazy" });
  diagramFrames.set(id, { frame, src });
  return h("figure", { class: "mermaid" }, frame, h("details", {}, h("summary", {}, "Source"), h("pre", {}, h("code", {}, src))));
}

$("doc-q").addEventListener("input", renderDocList);
$("doc-refresh").addEventListener("click", () => { loadDocs().then(() => docPath && showDoc(docPath, true)); });

/* ---------- tabs, dialog, wiring ---------- */

function showTab(name) {
  for (const t of document.querySelectorAll("[role=tab]")) {
    const on = t.id === "t-" + name;
    t.setAttribute("aria-selected", on);
    t.tabIndex = on ? 0 : -1;
    $(t.getAttribute("aria-controls")).hidden = !on;
  }
  if (name === "graph") renderGraph();
  if (name === "docs") openDocsTab();
}
const tabIds = { "t-feed": "feed", "t-board": "board", "t-graph": "graph", "t-dec": "dec", "t-docs": "docs" };
const tabs = [...document.querySelectorAll("[role=tab]")];
tabs.forEach((t, i) => {
  t.addEventListener("click", () => showTab(tabIds[t.id]));
  t.addEventListener("keydown", (ev) => {
    const d = ev.key === "ArrowRight" ? 1 : ev.key === "ArrowLeft" ? -1 : 0;
    if (!d) return;
    const n = tabs[(i + d + tabs.length) % tabs.length];
    n.focus();
    showTab(tabIds[n.id]);
  });
});

for (const id of ["f-agent", "f-item", "f-tools"]) $(id).addEventListener("change", () => renderFeed(true));
$("f-run").addEventListener("input", () => renderFeed(true));

$("toggle-run").addEventListener("click", async () => {
  await post(api(state.paused ? "/resume" : "/pause"));
  refreshState();
});

const dlg = $("goal-dialog");
$("new-goal").addEventListener("click", () => {
  $("goal-err").textContent = "";
  const ps = pipelines();
  const def = state && state.preset ? state.preset.defaultPipeline : "";
  $("goal-modes").replaceChildren(...ps.map((p) => {
    const input = h("input", { type: "radio", name: "goal-mode", value: p.name });
    input.checked = p.name === def;
    return h("label", { title: p.hint || "" }, input, " " + p.title);
  }));
  $("goal-modes").hidden = ps.length < 2;
  dlg.showModal();
  $("goal-text").focus();
});
$("goal-cancel").addEventListener("click", () => dlg.close());
$("goal-form").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  try {
    await post(api("/goals"), { text: $("goal-text").value, mode: (document.querySelector('input[name="goal-mode"]:checked') || {}).value || "" });
    $("goal-text").value = "";
    dlg.close();
    refreshState();
  } catch (e) { $("goal-err").textContent = e.message; }
});

const pdlg = $("project-dialog");
function openProjectDialog() {
  $("project-err").textContent = "";
  $("project-hint").textContent = `Lowercase letters, digits and hyphens. Created in ${projectsMeta.dir}/<name>.`;
  loadPresetChoices();
  pdlg.showModal();
  $("project-name").focus();
}
async function loadPresetChoices() {
  const sel = $("project-preset");
  try {
    const r = await fetch("/api/presets");
    const j = await r.json();
    sel.replaceChildren(...j.presets.map((p) => {
      const o = h("option", { value: p.name }, p.title);
      o.title = p.description || "";
      if (p.name === j.default) o.selected = true;
      return o;
    }));
    $("project-preset-row").hidden = j.presets.length < 2;
  } catch { $("project-preset-row").hidden = true; }
}
$("new-project").addEventListener("click", openProjectDialog);
$("no-project-new").addEventListener("click", openProjectDialog);
$("project-cancel").addEventListener("click", () => pdlg.close());
$("project").addEventListener("change", (ev) => selectProject(ev.target.value));
$("project-form").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const name = $("project-name").value.trim();
  const btn = ev.submitter;
  if (btn) btn.disabled = true;
  try {
    await post("/api/projects", { name, preset: $("project-preset-row").hidden ? "" : $("project-preset").value });
    $("project-name").value = "";
    pdlg.close();
    await refreshProjects();
    await selectProject(name);
    renderProjectSwitch();
  } catch (e) { $("project-err").textContent = e.message; }
  finally { if (btn) btn.disabled = false; }
});

const mdlg = $("manage-dialog");
const manageMode = () => document.querySelector("#manage-form input[name=mode]:checked").value;
function syncManage() {
  $("manage-go").textContent = manageMode() === "purge" ? "Purge project" : "Remove project";
  $("manage-go").disabled = $("manage-confirm").value !== cur;
}
$("manage-project").addEventListener("click", () => {
  const p = projects.find((x) => x.name === cur);
  if (!p) return;
  $("manage-title").textContent = p.name;
  $("manage-name").textContent = p.name;
  $("manage-facts").replaceChildren(...[["Folder", p.path], ["API port", p.apiPort], ["Web port", p.webPort], ["Database", p.db]]
    .flatMap(([k, v]) => [h("dt", {}, k), h("dd", {}, String(v))]));
  $("manage-confirm").value = "";
  $("manage-err").textContent = "";
  document.querySelector("#manage-form input[value=remove]").checked = true;
  syncManage();
  mdlg.showModal();
});
$("manage-cancel").addEventListener("click", () => mdlg.close());
$("manage-confirm").addEventListener("input", syncManage);
for (const r of document.querySelectorAll("#manage-form input[name=mode]")) r.addEventListener("change", syncManage);
$("manage-form").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const go = $("manage-go"), label = go.textContent;
  go.disabled = true;
  go.textContent = "Working";
  try {
    await post(api("/delete"), { mode: manageMode(), confirm: $("manage-confirm").value });
    mdlg.close();
    await refreshProjects();
  } catch (e) {
    $("manage-err").textContent = e.message;
    go.textContent = label;
    syncManage();
  }
});

async function start() {
  await refreshProjects();
  setInterval(async () => { await refreshProjects(); await refreshState(); }, 4000);
}
start();
