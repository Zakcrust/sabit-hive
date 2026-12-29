import test from "node:test";
import assert from "node:assert/strict";
import { laneOf, counts, summarize, pillOf, allStages, stepOf, statusLabel, FALLBACK_STAGES } from "../web/js/lib/model.js";

const item = (id, status, stage = "build", extra = {}) => ({ id, title: "T " + id, status, stage, ...extra });
const agent = (name, status = "idle", extra = {}) => ({ name, status, ...extra });
const mk = (items, agents = [], extra = {}) => ({ items, agents, goals: [], paused: false, monitorOnly: false, ...extra });

test("lanes follow who must act next", () => {
  const running = new Set(["BL-3"]);
  assert.equal(laneOf(item("BL-1", "escalated"), running), "needs");
  assert.equal(laneOf(item("BL-2", "done"), running), "done");
  assert.equal(laneOf(item("BL-3", "ready"), running), "working");
  assert.equal(laneOf(item("BL-4", "in-progress"), new Set()), "working");
  for (const s of ["ready", "blocked", "needs-review"]) assert.equal(laneOf(item("x", s), new Set()), "waiting");
});

test("counts adds up", () => {
  const s = mk([item("A", "done"), item("B", "escalated"), item("C", "ready"), item("D", "in-progress")]);
  assert.deepEqual(counts(s), { needs: 1, working: 1, waiting: 1, done: 1 });
});

test("an escalation outranks everything except a broken environment", () => {
  const s = mk([item("BL-4", "escalated", "mockup", { escalation: "E8: Mockup review" })], [agent("swarm-fe", "running", { item: "BL-3" })], { paused: true });
  const r = summarize(s, { setup: "" }, {});
  assert.equal(r.tone, "stop");
  assert.match(r.headline, /BL-4 needs your decision/);
  assert.match(r.detail, /mockups are ready/);
  const held = summarize(s, { setup: "" }, { kiro: { ok: false, message: "kiro-cli is too old" } });
  assert.equal(held.headline, "Agents are on hold");
});

test("a working agent is named, with the item and the progress", () => {
  const s = mk([item("BL-1", "done"), item("BL-2", "in-progress", "build", { title: "Cart" })], [agent("swarm-frontend", "running", { item: "BL-2" })]);
  const r = summarize(s, { setup: "" }, {});
  assert.equal(r.tone, "run");
  assert.equal(r.headline, "frontend is working");
  assert.match(r.detail, /BL-2 Cart\. 1 of 2 items done/);
});

test("an empty project asks for a goal, a planning one says so", () => {
  const r = summarize(mk([]), { setup: "" }, {});
  assert.equal(r.actions[0].id, "new-goal");
  const planning = summarize(mk([], [], { goals: [{ file: "G1.md", status: "new" }] }), { setup: "" }, {});
  assert.equal(planning.headline, "Planning your goal");
});

test("paused, setup and finished states", () => {
  assert.equal(summarize(mk([item("A", "ready")], [], { paused: true, pauseReason: "credit cap" }), { setup: "" }, {}).actions[0].id, "resume");
  assert.equal(summarize(mk([]), { setup: "failed", setupMsg: "npm failed" }, {}).actions[0].id, "retry-setup");
  assert.equal(summarize(mk([item("A", "done")]), { setup: "" }, {}).headline, "Everything is done");
});

test("a finished backlog offers the launch, and a launched one the production view", () => {
  const done = [item("A", "done"), item("B", "done")];
  const ready = summarize(mk(done, [], { launch: { ready: true, launched: false } }), { setup: "" }, {});
  assert.equal(ready.headline, "Everything is done. Ready to launch");
  assert.deepEqual(ready.actions.map((a) => a.id), ["open-prod", "new-goal"]);
  assert.equal(ready.actions[0].primary, true);
  const live = summarize(mk(done, [], { launch: { ready: true, launched: true, domain: "app.example.com" } }), { setup: "" }, {});
  assert.match(live.detail, /live at app\.example\.com/);
  assert.equal(live.actions[0].label, "Production");
  const plain = summarize(mk(done), { setup: "" }, {});
  assert.deepEqual(plain.actions.map((a) => a.id), ["new-goal"]);
  const mid = summarize(mk([item("A", "done"), item("B", "ready")], [], { launch: { ready: false } }), { setup: "" }, {});
  assert.ok(!mid.actions.some((a) => a.id === "open-prod"), "no launch while items are open");
});

test("the pill is plain language", () => {
  assert.equal(pillOf(null, null, "ok").text, "Connecting");
  assert.equal(pillOf(mk([]), null, "down").text, "Server unreachable");
  assert.equal(pillOf(mk([item("A", "escalated")]), null, "ok").text, "Needs you");
  assert.equal(pillOf(mk([], [agent("a", "running"), agent("b", "running")]), null, "ok").text, "2 agents working");
  assert.equal(pillOf(mk([], [], { paused: true }), null, "ok").text, "Paused");
});

test("stages come from the preset, with a fallback", () => {
  assert.deepEqual(allStages(mk([])), FALLBACK_STAGES);
  const s = mk([item("A", "ready", "audit", { kind: "gaps" })], [], { preset: { defaultPipeline: "import", pipelines: [
    { name: "import", stages: ["intake", "format", "done"] }, { name: "gaps", stages: ["intake", "audit", "format", "done"] }] } });
  assert.deepEqual(allStages(s), ["intake", "audit", "format", "done"]);
  assert.deepEqual(stepOf(s, s.items[0]), { stages: ["intake", "audit", "format", "done"], stage: "audit", idx: 1, total: 4 });
  assert.equal(statusLabel("needs-review"), "Waiting for review");
});
