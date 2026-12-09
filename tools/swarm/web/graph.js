"use strict";

/* The Interactions tab. The map shows who handed work to, asked, or answered whom. The agent that routes work
   (the preset's router) sits in the middle because most traffic goes through it. Choosing an agent narrows
   the list below to that agent. The list holds the same facts as the map. */

const KINDS = ["handoff", "question", "answer"];
const KIND_LABEL = { handoff: "handoffs", question: "questions", answer: "answers" };
const ig = { node: null, sort: { key: "ts", dir: "desc" }, limit: 50, sig: "", tableSig: "" };
const SVG_NS = "http://www.w3.org/2000/svg";
const svgEl = (tag, attrs, text) => {
  const el = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs || {})) if (v != null && v !== false) el.setAttribute(k, v);
  if (text != null) el.textContent = text;
  return el;
};

const interEvents = () => events.filter((e) => KINDS.includes(e.kind));

/* Where each name sits: the router in the middle, "user" at the top, the rest evenly on an ellipse. */
function layoutNodes(names, hub) {
  const W = 760, H = 500, cx = W / 2, cy = H / 2;
  const ring = names.filter((n) => n !== hub);
  ring.sort((a, b) => (a === "user" ? -1 : b === "user" ? 1 : 0));
  const pos = {};
  if (names.includes(hub)) pos[hub] = [cx, cy];
  ring.forEach((n, i) => {
    const a = (2 * Math.PI * i) / ring.length - Math.PI / 2;
    pos[n] = [cx + 300 * Math.cos(a), cy + 195 * Math.sin(a)];
  });
  return { W, H, pos };
}

const nodeSize = (label) => ({ w: Math.max(72, label.length * 8 + 30), h: 34 });

/* The point where a line from the centre of a box towards `toward` leaves the box. */
function boxEdge(c, size, toward) {
  const dx = toward[0] - c[0], dy = toward[1] - c[1];
  const t = Math.min((size.w / 2 + 3) / (Math.abs(dx) || 1e-6), (size.h / 2 + 3) / (Math.abs(dy) || 1e-6));
  return [c[0] + dx * t, c[1] + dy * t];
}

function setHot(svg, name) {
  if (name) svg.dataset.hot = name; else delete svg.dataset.hot;
  for (const el of svg.querySelectorAll(".edge, .badge-n")) el.classList.toggle("on", !!name && (el.dataset.from === name || el.dataset.to === name));
}

function selectNode(name) {
  ig.node = ig.node === name ? null : name;
  ig.limit = 50;
  renderGraph(true);
}

function renderGraph(force) {
  if (!state) return;
  const names = [...state.agents.map((a) => a.name), "user"];
  const hub = (state.preset && state.preset.router) || "";
  const inter = interEvents().filter((e) => names.includes(e.from) && names.includes(e.to));
  $("graph-empty").hidden = inter.length > 0;
  $("graph-wrap").hidden = inter.length === 0;
  $("graph-bar").hidden = inter.length === 0;
  $("inter-box").hidden = inter.length === 0;

  const agg = new Map();
  for (const e of inter) {
    const k = `${e.kind}|${e.from}|${e.to}`;
    agg.set(k, (agg.get(k) || 0) + 1);
  }
  const last = inter.at(-1);
  const lastKey = last ? `${last.kind}|${last.from}|${last.to}` : "";
  const running = state.agents.filter((a) => a.status === "running").map((a) => a.name).join();
  const sig = [names.join(), hub, running, ig.node, lastKey, [...agg].join(";")].join("#");
  if (force || sig !== ig.sig) { ig.sig = sig; drawMap(names, hub, agg, lastKey); }
  renderInterTable(inter);
}

function drawMap(names, hub, agg, lastKey) {
  const svg = $("graph");
  const { W, H, pos } = layoutNodes(names, hub);
  svg.setAttribute("viewBox", `0 0 ${W} ${H}`);
  const size = {};
  for (const n of names) size[n] = nodeSize(short(n) || n);
  const touches = (n) => [...agg].reduce((s, [k, c]) => s + (k.split("|").slice(1).includes(n) ? c : 0), 0);

  const defs = svgEl("defs");
  const m = svgEl("marker", { id: "arr", viewBox: "0 0 10 10", refX: 9, refY: 5, markerWidth: 9, markerHeight: 9, markerUnits: "userSpaceOnUse", orient: "auto" });
  m.append(svgEl("path", { d: "M0 0L10 5L0 10z", fill: "context-stroke" }));
  defs.append(m);

  const edges = svgEl("g", { class: "edges" }), badges = svgEl("g", { class: "badges" });
  for (const [k, n] of agg) {
    const [kind, f, t] = k.split("|");
    const a = pos[f], b = pos[t];
    const dx = b[0] - a[0], dy = b[1] - a[1], len = Math.hypot(dx, dy) || 1;
    const bend = 20 + KINDS.indexOf(kind) * 22;
    const ctrl = [(a[0] + b[0]) / 2 - (dy / len) * bend, (a[1] + b[1]) / 2 + (dx / len) * bend];
    const s = boxEdge(a, size[f], ctrl), e = boxEdge(b, size[t], ctrl);
    const w = 1.5 + Math.min(4, Math.log2(n + 1) * 1.2);
    const path = svgEl("path", { class: `edge ${kind}${k === lastKey ? " latest" : ""}`, d: `M${s[0]} ${s[1]}Q${ctrl[0]} ${ctrl[1]} ${e[0]} ${e[1]}`, "stroke-width": w, "marker-end": "url(#arr)", "data-from": f, "data-to": t });
    path.append(svgEl("title", {}, `${short(f)} to ${short(t)}: ${n} ${n === 1 ? kind : KIND_LABEL[kind]}`));
    edges.append(path);
    if (n > 1) {
      const mx = 0.25 * s[0] + 0.5 * ctrl[0] + 0.25 * e[0], my = 0.25 * s[1] + 0.5 * ctrl[1] + 0.25 * e[1];
      const g = svgEl("g", { class: "badge-n", "data-from": f, "data-to": t, transform: `translate(${mx} ${my})` });
      const wd = String(n).length * 8 + 12;
      g.append(svgEl("rect", { x: -wd / 2, y: -9, width: wd, height: 18, rx: 5 }), svgEl("text", { y: 4.5, "text-anchor": "middle" }, String(n)));
      badges.append(g);
    }
  }

  const nodes = svgEl("g", { class: "nodes" });
  for (const n of names) {
    const a = state.agents.find((x) => x.name === n);
    const isRunning = !!a && a.status === "running";
    const label = short(n) || n, sz = size[n], c = touches(n);
    const g = svgEl("g", {
      class: "node" + (isRunning ? " running" : "") + (c === 0 ? " quiet" : "") + (ig.node === n ? " picked" : ""),
      transform: `translate(${pos[n][0]} ${pos[n][1]})`, tabindex: 0, role: "button", "aria-pressed": String(ig.node === n),
      "aria-label": `${label}, ${plural(c, "interaction")}${isRunning ? ", running" : ""}. Filter the list.`,
    });
    g.append(svgEl("rect", { x: -sz.w / 2, y: -sz.h / 2, width: sz.w, height: sz.h, rx: 10 }), svgEl("text", { y: 5, "text-anchor": "middle" }, label));
    g.addEventListener("click", () => selectNode(n));
    g.addEventListener("keydown", (ev) => { if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); selectNode(n); } });
    g.addEventListener("pointerenter", () => setHot(svg, n));
    g.addEventListener("pointerleave", () => setHot(svg, ig.node));
    g.addEventListener("focus", () => setHot(svg, n));
    g.addEventListener("blur", () => setHot(svg, ig.node));
    nodes.append(g);
  }
  svg.replaceChildren(defs, edges, badges, nodes);
  setHot(svg, ig.node);
}

function interCols() {
  return [
    { key: "ts", label: "Time", sortable: true, cls: "c-time", value: (r) => r.seq, cell: (r) => stamp(r.ts) },
    { key: "from", label: "From", sortable: true, cell: (r) => short(r.from) },
    { key: "to", label: "To", sortable: true, cell: (r) => short(r.to) },
    { key: "kind", label: "Type", sortable: true },
    { key: "item", label: "Item", sortable: true, cls: "c-nowrap" },
    { key: "text", label: "Note", cls: "c-wide" },
  ];
}

function renderInterTable(inter) {
  const q = $("i-q").value;
  const rows = inter.filter((e) => (!ig.node || e.from === ig.node || e.to === ig.node)
    && matchesQuery(q, [e.from, e.to, e.kind, e.item, e.text, e.detail].join("\n")));
  const sig = [inter.length, inter.at(-1)?.seq, q, ig.node, ig.sort.key, ig.sort.dir, ig.limit].join("|");
  renderInterBar(rows.length, inter.length);
  if (sig === ig.tableSig) return;
  ig.tableSig = sig;
  const box = $("inter-table");
  if (!rows.length) { box.replaceChildren(h("p", { class: "empty" }, "Nothing matches.")); return; }
  box.replaceChildren(dataTable({
    caption: "Interactions", cols: interCols(), rows, sort: ig.sort, limit: ig.limit,
    onSort: (s) => { ig.sort = s; ig.tableSig = ""; renderGraph(); },
    onMore: () => { ig.limit += 200; ig.tableSig = ""; renderGraph(); },
  }));
}

function renderInterBar(shown, total) {
  $("i-count").textContent = shown === total ? plural(total, "interaction") : `${shown} of ${plural(total, "interaction")}`;
  const chip = $("i-clear");
  chip.hidden = !ig.node;
  if (ig.node) chip.textContent = `${short(ig.node) || ig.node} \u00d7`;
  if (ig.node) chip.setAttribute("aria-label", `Clear filter on ${short(ig.node) || ig.node}`);
  $("i-order").textContent = ig.sort.key !== "ts" ? "Sort by time" : ig.sort.dir === "desc" ? "Newest first" : "Oldest first";
}

function initGraph() {
  $("i-q").addEventListener("input", () => { ig.limit = 50; renderGraph(); });
  $("i-clear").addEventListener("click", () => { ig.node = null; renderGraph(true); });
  $("i-order").addEventListener("click", () => { ig.sort = { key: "ts", dir: ig.sort.key === "ts" && ig.sort.dir === "desc" ? "asc" : "desc" }; ig.tableSig = ""; renderGraph(); });
  const key = h("ul", { class: "key", "aria-label": "Line styles" }, KINDS.map((k) => {
    const s = svgEl("svg", { width: 36, height: 10, viewBox: "0 0 36 10", "aria-hidden": "true" });
    s.append(svgEl("line", { class: "edge " + k, x1: 2, y1: 5, x2: 34, y2: 5, "stroke-width": 2 }));
    return h("li", {}, s, k);
  }), h("li", {}, "Width is count"));
  $("graph-key").replaceChildren(key);
}
