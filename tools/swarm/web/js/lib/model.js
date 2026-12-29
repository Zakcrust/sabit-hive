// What the state means for the person looking at it. Pure functions: no DOM, no network. Tested in model.test.mjs.

export const FALLBACK_STAGES = ["spec", "mockup", "api", "build", "verify", "uat", "userdocs", "done"];

/* One plain sentence for each stage a preset may use. Unknown stages get a generic one. */
export const STAGE_HELP = {
  spec: "A requirement with numbered acceptance criteria is written",
  mockup: "Screens are designed and wait for your review",
  api: "The API contract, database and diagrams are designed",
  build: "Backend and frontend are built, tests first",
  verify: "QA checks the result on its own",
  uat: "The product owner signs off for you",
  userdocs: "User documentation is written and checked",
  done: "Finished",
  discover: "Questions about the goal are asked and answered",
  recon: "Existing code and outside services are studied",
  intake: "The uploaded material is read and sorted",
  audit: "Gaps are found and ranked",
  research: "Sources are found and opened",
  outline: "The structure is planned",
  draft: "The text is written",
  format: "The formatting rules are applied",
  review: "The result is checked and approved",
  capture: "The legacy system is recorded",
  design: "The target is designed",
  script: "The script is written",
  storyboard: "The storyboard is drawn",
  analysis: "The findings are analysed",
};

export const STATUS_LABEL = {
  ready: "Queued",
  "in-progress": "In progress",
  blocked: "Waiting for an answer",
  "needs-review": "Waiting for review",
  escalated: "Needs you",
  done: "Done",
};
export const statusLabel = (s) => STATUS_LABEL[s] || (s || "Queued");

export const pipelines = (state) => (state && state.preset && state.preset.pipelines) || [];
export const pipelineFor = (state, kind) =>
  pipelines(state).find((p) => p.name === kind) || pipelines(state).find((p) => p.name === ((state.preset || {}).defaultPipeline));

/* Every stage any pipeline uses, the default pipeline's first. */
export function allStages(state) {
  const ps = pipelines(state);
  if (!ps.length) return FALLBACK_STAGES;
  const out = [...pipelineFor(state, "").stages];
  for (const p of ps) p.stages.forEach((s, i) => {
    if (out.includes(s)) return;
    const j = i > 0 ? out.indexOf(p.stages[i - 1]) : -1;
    out.splice(j >= 0 ? j + 1 : out.length, 0, s);
  });
  return out;
}

export const stageOf = (it) => (it.status === "done" ? "done" : it.stage);

export function stepOf(state, it) {
  const pl = pipelineFor(state, it.kind);
  const stages = pl ? pl.stages : FALLBACK_STAGES;
  const stage = stageOf(it);
  const idx = Math.max(0, stages.indexOf(stage));
  return { stages, stage, idx, total: stages.length };
}

/* Where an item sits on the board: who has to act next. */
export function laneOf(it, runningItems) {
  if (it.status === "done") return "done";
  if (it.status === "escalated") return "needs";
  if (it.status === "in-progress" || runningItems.has(it.id)) return "working";
  return "waiting";
}

export const LANES = [
  ["needs", "Needs you", "Decisions only you can make"],
  ["working", "Working now", "An agent is on it"],
  ["waiting", "Up next", "Queued, or waiting for an answer or a review"],
  ["done", "Done", "Finished and checked"],
];

export function runningItemIds(state) {
  return new Set(state.agents.filter((a) => a.status === "running" && a.item).map((a) => a.item));
}

export function counts(state) {
  const running = runningItemIds(state);
  const c = { needs: 0, working: 0, waiting: 0, done: 0 };
  for (const it of state.items) c[laneOf(it, running)]++;
  return c;
}

const short = (n) => (n || "").replace(/^swarm-/, "");
const itemNoun = (n) => (n === 1 ? "item" : "items");

/* The one sentence at the top of the page, and what to do about it.
   info: the project's entry from /api/projects. meta: that response's top level. */
export function summarize(state, info, meta) {
  const none = { tone: "idle", headline: "", detail: "", actions: [] };
  if (!state) return { ...none, headline: "Loading", detail: "" };
  const items = state.items.filter((i) => !/-report$/.test(i.id));
  const c = counts({ ...state, items });
  const total = items.length;
  const running = state.agents.filter((a) => a.status === "running");
  const setup = info ? info.setup : "";

  for (const cli of [meta && meta.kiro, meta && meta.agy]) {
    if (cli && !cli.ok) return { tone: "stop", headline: "Agents are on hold", detail: cli.message, actions: [] };
  }
  if (state.monitorOnly) {
    return { tone: "idle", headline: "Read-only monitor", detail: "You can look at everything here. Agents run from the hive that owns this project.", actions: [] };
  }
  if (setup === "running") return { tone: "run", headline: "Setting up the project", detail: "Installing dependencies and creating the database. Agents start when this finishes.", actions: [] };
  if (setup === "failed") return { tone: "stop", headline: "Setup failed", detail: (info && info.setupMsg) || "Read the output in Activity, fix it, then try again.", actions: [{ id: "retry-setup", label: "Retry setup" }] };
  if (c.needs > 0) {
    const first = items.find((i) => i.status === "escalated");
    const review = first && (first.escalation || "").startsWith("E8");
    return {
      tone: "stop",
      headline: c.needs === 1 ? `${first.id} needs your decision` : `${c.needs} items need your decision`,
      detail: c.needs === 1 ? (review ? "The mockups are ready. Look at them, then approve or ask for changes." : "Read the reason below and reply. The team continues when you do.") : "Reply to each one below. The team continues when you do.",
      actions: [{ id: "jump-needs", label: c.needs === 1 ? "Go to it" : "Go to the first" }],
    };
  }
  if (state.paused) {
    return { tone: "wait", headline: "Paused", detail: state.pauseReason && !state.pauseReason.startsWith("paused from") ? state.pauseReason : "Nothing runs until you resume.", actions: [{ id: "resume", label: "Resume" }] };
  }
  const stuck = state.goals.filter((g) => g.status === "stuck");
  if (stuck.length) return { tone: "stop", headline: "A goal could not be planned", detail: "Planning failed repeatedly. Read the reason in Activity, then retry.", actions: [{ id: "retry-goal", label: "Retry", file: stuck[0].file }] };
  if (running.length) {
    const a = running[0];
    const on = a.item ? items.find((i) => i.id === a.item) : null;
    const what = on ? `${on.id} ${on.title}` : a.item || "the goal";
    const rest = running.length > 1 ? ` and ${running.length - 1} more` : "";
    return { tone: "run", headline: `${short(a.name)}${rest} ${running.length > 1 ? "are" : "is"} working`, detail: `${what}. ${progress(c, total)}`, actions: [] };
  }
  if (!total) {
    const open = state.goals.filter((g) => g.status !== "planned" && g.status !== "stuck");
    if (open.length) return { tone: "run", headline: "Planning your goal", detail: "The product owner is turning it into backlog items. They appear here in a moment.", actions: [] };
    return { tone: "idle", headline: "Nothing here yet", detail: "Describe what you want built. The team plans it, builds it, checks it and asks you only when it must.", actions: [{ id: "new-goal", label: "Describe a goal", primary: true }] };
  }
  if (c.done === total) {
    const l = state.launch || {};
    const add = { id: "new-goal", label: "New goal" };
    if (l.launched) return { tone: "done", headline: "Everything is done", detail: `${plural(total, "item")} finished. It is live${l.domain ? " at " + l.domain : ""}.`, actions: [{ id: "open-prod", label: "Production" }, add] };
    if (l.ready && !meta?.monitorOnly) return { tone: "done", headline: "Everything is done. Ready to launch", detail: `${plural(total, "item")} finished. Put it on its own domain with a certificate, or add another goal.`, actions: [{ id: "open-prod", label: "Launch to production", primary: true }, add] };
    return { tone: "done", headline: "Everything is done", detail: `${plural(total, "item")} finished. Add another goal when you are ready.`, actions: [{ ...add, primary: true }] };
  }
  if (c.working + c.waiting > 0) return { tone: "idle", headline: "Waiting for the next step", detail: `${progress(c, total)} The next agent starts in a moment.`, actions: [] };
  return { tone: "idle", headline: "Idle", detail: progress(c, total), actions: [] };
}

function plural(n, w) { return `${n} ${w}${n === 1 ? "" : "s"}`; }
function progress(c, total) {
  return `${c.done} of ${plural(total, "item")} done` + (c.waiting ? `, ${c.waiting} up next` : "") + ".";
}

/* The status pill in the header. */
export function pillOf(state, info, conn) {
  if (conn === "down") return { text: "Server unreachable", tone: "stop" };
  if (conn === "reconnecting") return { text: "Reconnecting", tone: "wait" };
  if (!state) return { text: "Connecting", tone: "idle" };
  if (state.monitorOnly) return { text: "Monitor only", tone: "idle" };
  if (info && info.setup === "running") return { text: "Setting up", tone: "run" };
  const needs = state.items.filter((i) => i.status === "escalated").length;
  if (needs) return { text: needs === 1 ? "Needs you" : `${needs} need you`, tone: "stop" };
  if (state.paused) return { text: "Paused", tone: "wait" };
  const n = state.agents.filter((a) => a.status === "running").length;
  if (n) return { text: n === 1 ? "Working" : `${n} agents working`, tone: "run" };
  return { text: "Idle", tone: "idle" };
}

export { itemNoun };
