// Things that need a look but are not the headline: other projects that need you, and documents the scheduler
// found invalid. Each alert is a node that is kept while it stays true, so nothing flickers or loses a click.

import { $, h } from "../lib/dom.js";
import { store, on, selectProject } from "../lib/store.js";
import { reconcile } from "../lib/component.js";

function build(a) {
  const el = h("div", { class: "alert " + a.tone, role: a.tone === "stop" ? "alert" : "status" });
  fill(el, a);
  return el;
}

function fill(el, a) {
  el.className = "alert " + a.tone;
  const kids = [h("strong", {}, a.title), h("span", {}, a.text)];
  if (a.list) kids.push(h("ul", {}, a.list.map((i) => h("li", {}, i))));
  if (a.action) {
    const b = h("button", { type: "button" }, a.action.label);
    b.addEventListener("click", a.action.run);
    kids.push(b);
  }
  el.replaceChildren(...kids);
}

export function initAlerts() {
  const root = $("c-alerts");
  function update() {
    const s = store.state;
    const out = [];
    const cli = store.meta && store.meta.cli;
    if (cli && !cli.ok) {
      out.push({ key: `cli:${store.meta.runner || ""}`, tone: "stop", title: "Agents are on hold", text: cli.message || "Agent CLI is not ready.", sig: `${store.meta.runner}:${cli.message}` });
    }
    for (const o of store.projects.filter((p) => p.name !== store.cur && p.escalated > 0)) {
      out.push({ key: `other:${o.name}`, tone: "stop", title: `${o.name} needs you`, text: `${o.escalated} ${o.escalated === 1 ? "item is" : "items are"} waiting for your decision.`, action: { label: `Open ${o.name}`, run: () => selectProject(o.name) }, sig: `${o.name}:${o.escalated}` });
    }
    for (const p of (s && s.problems) || []) {
      const gaveUp = p.repairs >= 2;
      out.push({ key: `doc:${p.path}`, tone: gaveUp ? "stop" : "wait", title: `${p.path} is not valid`, list: p.issues,
        text: gaveUp ? "Automatic repair did not fix it. Edit the file; it is picked up on the next check." : p.repairs ? "Repair run started." : "The product owner repairs it next. Until then it is not routed.", sig: `${p.path}:${p.repairs}:${p.issues.join("|")}` });
    }
    reconcile(root, out, { key: (a) => a.key, sig: (a) => a.sig, create: build, update: fill });
  }
  on("state", update);
  on("projects", update);
  on("cur", update);
}
