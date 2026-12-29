// The panel under the header: one sentence on where things stand, what to do about it, and the pipeline at a glance.

import { $, h } from "../lib/dom.js";
import { store, on, emit, info, actions, refreshProjects } from "../lib/store.js";
import { summarize, counts, allStages, stageOf, laneOf, runningItemIds, STAGE_HELP } from "../lib/model.js";
import { setText, setAttr, setClass, setHidden, reconcile, memo } from "../lib/component.js";
import { openGoalDialog } from "./dialogs.js";
import { showTab } from "./tabs.js";
import { openProduction } from "./production.js";

export function initNow() {
  const root = $("c-now");
  const head = h("h2", { id: "now-h" });
  const detail = h("p", { id: "now-p" });
  const acts = h("div", { class: "now-actions" });
  const meter = h("div", { class: "meter", role: "img" }, h("i"));
  const meterText = h("p", { class: "meter-text" });
  const tally = h("ul", { class: "tally", "aria-label": "Items by who has to act" });
  const strip = h("ol", { class: "strip", "aria-label": "Items per stage. Choose a stage to filter the board." });
  const credits = h("p", { class: "credits" });
  root.replaceChildren(
    h("div", { class: "now-main" }, head, detail, acts),
    h("div", { class: "now-side" }, meter, meterText, tally, credits),
    strip);
  setAttr(root, "aria-labelledby", "now-h");

  const doAction = (a) => {
    switch (a.id) {
      case "new-goal": openGoalDialog(); break;
      case "open-prod": openProduction(); break;
      case "resume": actions.resume(); break;
      case "retry-setup": actions.retrySetup().then(refreshProjects); break;
      case "retry-goal": actions.retryGoal(a.file); break;
      case "jump-needs": {
        showTab("board");
        const card = document.querySelector('[data-lane="needs"] .card');
        if (card) { card.scrollIntoView({ block: "center", behavior: "smooth" }); const t = card.querySelector("textarea"); if (t) t.focus({ preventScroll: true }); }
        break;
      }
    }
  };

  function update() {
    const s = store.state;
    if (!store.cur) { setHidden(root, true); return; }
    setHidden(root, false);
    const sum = summarize(s, info(), store.meta);
    setAttr(root, "data-tone", sum.tone);
    setText(head, sum.headline);
    setText(detail, sum.detail);
    memo(acts, "a", JSON.stringify(sum.actions), () => {
      acts.replaceChildren(...sum.actions.map((a) => {
        const b = h("button", { type: "button", class: a.primary || a.id === "jump-needs" ? "primary" : "" }, a.label);
        b.addEventListener("click", () => doAction(a));
        return b;
      }));
    });
    if (!s) { setHidden(strip, true); return; }

    const items = s.items.filter((i) => !/-report$/.test(i.id));
    const c = counts({ ...s, items });
    const total = items.length;
    setHidden(meter.parentElement, !total);
    meter.firstChild.style.width = total ? Math.round((c.done / total) * 100) + "%" : "0%";
    setAttr(meter, "aria-label", `${c.done} of ${total} items done`);
    setText(meterText, total ? `${c.done} of ${total} done` : "");
    memo(tally, "t", JSON.stringify(c), () => {
      tally.replaceChildren(...[["needs", "need you", c.needs], ["working", "working", c.working], ["waiting", "up next", c.waiting]].filter((x) => x[2] > 0)
        .map(([k, label, n]) => h("li", { class: "t-" + k }, h("b", {}, n), " " + label)));
    });
    setText(credits, `Credits today ${(s.dayCredits || 0).toFixed(1)}` + (s.maxCreditsPerDay ? ` of ${s.maxCreditsPerDay}` : "")
      + (s.maxCredits ? `, session ${s.credits.toFixed(1)} of ${s.maxCredits}` : "") + ` \u00b7 autonomy ${s.autonomy}`
      + (s.efficiency && s.efficiency.codeDecisions ? ` \u00b7 ${s.efficiency.codeDecisions} decided in code, ${s.efficiency.runs} agent runs` : ""));

    // The stage strip: one chip per stage, with how many items are there and one flag word.
    const running = runningItemIds(s);
    const stages = allStages(s).map((st) => {
      const here = items.filter((i) => stageOf(i) === st);
      let flag = "", cls = here.length ? "" : "none";
      if (here.some((i) => i.status === "escalated")) { flag = "needs you"; cls = "stop"; }
      else if (here.some((i) => i.status === "needs-review")) { flag = "in review"; cls = "wait"; }
      else if (here.some((i) => i.status === "blocked")) { flag = "waiting"; cls = "wait"; }
      else if (here.some((i) => laneOf(i, running) === "working")) { flag = "working"; cls = "run"; }
      return { st, n: here.length, flag, cls, picked: store.ui.stage === st };
    });
    setHidden(strip, !total);
    reconcile(strip, stages, {
      key: (x) => x.st,
      create: (x) => {
        const b = h("button", { type: "button", "aria-pressed": "false" }, h("span", { class: "n" }), h("span", { class: "s" }), h("span", { class: "f" }));
        b.addEventListener("click", () => {
          store.ui.stage = store.ui.stage === b.parentElement.__key ? "" : b.parentElement.__key;
          emit("ui");
        });
        const li = h("li", {}, b);
        li.__btn = b;
        return paint(li, x);
      },
      update: (li, x) => paint(li, x),
    });
  }

  function paint(li, x) {
    const b = li.__btn;
    li.className = x.cls;
    setText(b.children[0], x.n);
    setText(b.children[1], x.st);
    setText(b.children[2], x.flag);
    setAttr(b, "aria-pressed", x.picked ? "true" : "false");
    setAttr(b, "title", `${x.st}: ${STAGE_HELP[x.st] || "A step of the work"}. ${x.n} ${x.n === 1 ? "item" : "items"}.`);
    setAttr(b, "aria-label", `${x.st}, ${x.n} ${x.n === 1 ? "item" : "items"}${x.flag ? ", " + x.flag : ""}`);
    return li;
  }

  on("state", update);
  on("cur", update);
  on("ui", update);
  on("projects", update);
  update();
}
