import { $, h, short, plural } from "../lib/dom.js";
import { store, apiPath, actions, onReset } from "../lib/store.js";
import { allStages } from "../lib/model.js";
import { renderMarkdown, setDocContext, diagramFrames } from "../lib/markdown.js";

/* ---------- docs viewer ---------- */

let docs = [];
export const hasDocs = () => docs.length;
let docPath = null;
let docsFor = null;
const docUrl = (path) => apiPath("/docs/file?path=" + encodeURIComponent(path));

async function loadDocs() {
  try {
    const r = await fetch(apiPath("/docs"));
    if (!r.ok) throw new Error(r.statusText);
    docs = await r.json();
    docsFor = store.cur;
  } catch (e) { docs = []; }
  renderDocList();
}

export function openDocsTab() {
  if (docsFor !== store.cur) { docPath = null; $("doc-view").replaceChildren(h("p", { class: "empty" }, "Select a document.")); }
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

export async function showDoc(path, quiet) {
  diagramFrames.clear();
  const d = docs.find((x) => x.path === path) || (path.startsWith("view:") ? { kind: "view", title: path } : null);
  docPath = path;
  history.replaceState(null, "", "#doc=" + encodeURIComponent(path));
  if (!quiet) renderDocList();
  const view = $("doc-view");
  if (path === "view:board") { renderBacklogTable(view); return; }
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

// A page or mockup is shown at an exact viewport. The frame gets the real width and height, so its media queries
// fire as they would on that device, and the whole frame is scaled down to fit the panel. "Actual size" turns the
// scaling off and scrolls. "Fit" keeps the old behavior: the frame follows the width of the panel.
const VIEWPORTS = [["360", 360, 800, "Phone"], ["768", 768, 1024, "Tablet"], ["1280", 1280, 800, "Desktop"]];
const VP_GAP = 24;
let vpChoice = "fit";
let vpActual = false;
let vpWatch = null;

function vpSize(choice) {
  const v = VIEWPORTS.find((x) => x[0] === choice);
  if (v) return [v[1], v[2], v[3]];
  const w = Number(choice);
  return [w, w < 600 ? 800 : w < 1000 ? 1024 : 800, "Custom"];
}

function renderPage(view, path, d) {
  if (vpWatch) { vpWatch.disconnect(); vpWatch = null; }
  const stage = h("div", { class: "vp-stage", "aria-live": "polite" });
  const note = h("p", { class: "legend vp-note", role: "status" });
  const press = (el, on) => el.setAttribute("aria-pressed", on ? "true" : "false");
  const buttons = [];
  const choose = (c) => { vpChoice = c; layout(); };
  const mkBtn = (label, c, title) => {
    const b = h("button", { type: "button", "aria-pressed": "false", title: title || "", onclick: () => choose(c) }, label);
    b.dataset.choice = c;
    buttons.push(b);
    return b;
  };
  const actual = h("button", { type: "button", "aria-pressed": vpActual ? "true" : "false", title: "Show at 100% and scroll instead of scaling down", onclick: () => { vpActual = !vpActual; layout(); } }, "Actual size");
  const custom = h("input", { type: "number", id: "vp-custom", min: "280", max: "2560", step: "10", inputmode: "numeric", placeholder: "px", "aria-label": "Custom width in pixels" });
  custom.addEventListener("keydown", (ev) => { if (ev.key === "Enter") { ev.preventDefault(); applyCustom(); } });
  const applyCustom = () => {
    const w = Math.round(Number(custom.value));
    if (w >= 280 && w <= 2560) choose(String(w));
    else note.textContent = "Width must be between 280 and 2560 px.";
  };
  const bar = h("div", { class: "vp", role: "group", "aria-label": "Preview size" },
    mkBtn("Fit", "fit", "The frame follows the width of this panel"),
    ...VIEWPORTS.map(([c, w, hh, name]) => mkBtn(c, c, `${name}: ${w} x ${hh} px`)),
    mkBtn("All", "all", "Phone, tablet and desktop side by side"),
    h("span", { class: "vp-sep" }), actual,
    h("label", { class: "vp-custom", for: "vp-custom" }, "Width"), custom,
    h("button", { type: "button", onclick: applyCustom }, "Set"));

  // The page's CSP forbids style attributes, so sizes are set through the style object, which it allows.
  const frameFor = (w, hh) => {
    const f = h("iframe", { class: "doc-frame", src: docUrl(path), sandbox: "allow-scripts", title: `${d.title} at ${w} px`, loading: "lazy" });
    f.style.width = w + "px";
    f.style.height = hh + "px";
    return f;
  };

  function layout() {
    const cw = stage.clientWidth || 600;
    for (const b of buttons) press(b, b.dataset.choice === vpChoice);
    press(actual, vpActual);
    stage.replaceChildren();
    if (vpChoice === "fit") {
      const f = h("iframe", { class: "doc-frame vp-fit", src: docUrl(path), sandbox: "allow-scripts", title: d.title });
      stage.append(f);
      note.textContent = `Fit: the page uses the width of this panel (${cw} px).`;
      return;
    }
    const items = vpChoice === "all" ? VIEWPORTS.map(([, w, hh, name]) => [w, hh, name]) : [vpSize(vpChoice)];
    const sum = items.reduce((n, [w]) => n + w, 0);
    // Side by side when that stays readable (40% or more), otherwise one under the other, each scaled on its own.
    const rowScale = Math.min(1, (cw - 2 - VP_GAP * (items.length - 1)) / sum);
    const stacked = !vpActual && items.length > 1 && rowScale < 0.4;
    const scales = items.map(([w]) => (vpActual ? 1 : stacked ? Math.min(1, (cw - 2) / w) : rowScale));
    const row = h("div", { class: "vp-row" + (vpActual ? " actual" : "") + (stacked ? " stacked" : "") });
    items.forEach(([w, hh, name], i) => {
      const scale = scales[i];
      const f = frameFor(w, hh);
      f.style.transform = `scale(${scale})`;
      const clip = h("div", { class: "vp-clip" }, f);
      clip.style.width = Math.round(w * scale) + "px";
      clip.style.height = Math.round(hh * scale) + "px";
      row.append(h("figure", { class: "vp-slot" }, clip,
        h("figcaption", { class: "legend" }, `${name} ${w} \u00d7 ${hh} px` + (scale < 0.995 ? `, shown at ${Math.round(scale * 100)}%` : ", actual size"))));
    });
    stage.append(row);
    const [w0, h0] = items[0];
    const shrunk = scales.some((s) => s < 0.995);
    note.textContent = items.length > 1
      ? `Each frame has the real width of its device, so the layout is the one that device would get${shrunk ? "; they are scaled down to fit this panel" : ""}.`
      : `The page is laid out at ${w0} px wide and ${h0} px tall${shrunk ? `, scaled to ${Math.round(scales[0] * 100)}% to fit this panel. Choose Actual size to see it at 100%.` : "."} Scroll inside the frame for the rest of the page.`;
  }

  const barNode = reviewBar();
  view.replaceChildren(...(barNode ? [docHead(path, d), barNode, bar, note, stage] : [docHead(path, d), bar, note, stage]));
  layout();
  if (typeof ResizeObserver === "function") {
    let last = stage.clientWidth;
    vpWatch = new ResizeObserver(() => {
      if (!stage.isConnected) { vpWatch.disconnect(); vpWatch = null; return; }
      if (Math.abs(stage.clientWidth - last) < 2) return;
      last = stage.clientWidth;
      requestAnimationFrame(layout);
    });
    vpWatch.observe(stage);
  }
}

const itemLink = (it) => h("a", { href: "#doc=" + encodeURIComponent(it.path), onclick: (ev) => { ev.preventDefault(); showDoc(it.path); } }, it.id);

function renderBacklogTable(view) {
  const items = ((store.state && store.state.items) || []).filter((it) => !/-report$/.test(it.id));
  view.replaceChildren(h("header", { class: "doc-head" }, h("strong", {}, "Backlog board"), h("span", { class: "meta" }, plural(items.length, "item"))));
  if (!items.length) { view.append(h("p", { class: "empty" }, "No items yet.")); return; }
  const order = (it) => allStages(store.state).indexOf(it.stage);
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
  const barNode = reviewBar();
  view.replaceChildren(...(barNode ? [h("header", { class: "doc-head" }, h("strong", {}, "Mockup gallery"), h("span", { class: "meta" }, plural(shots.length, "mockup"))), barNode, h("ul", { class: "gallery" }, cards)]
    : [h("header", { class: "doc-head" }, h("strong", {}, "Mockup gallery"), h("span", { class: "meta" }, plural(shots.length, "mockup"))), h("ul", { class: "gallery" }, cards)]));
}

function reviewBar() {
  const items = (store.state && store.state.items) || [];
  const it = items.find((x) => x.status === "escalated" && (x.escalation || "").startsWith("E8"));
  if (!it) return null;
  const note = h("input", { type: "text", placeholder: "Changes requested (leave empty to approve)", "aria-label": `Review feedback for ${it.id}` });
  const err = h("p", { class: "err", role: "alert" });
  const btn = h("button", { type: "button", class: "primary" }, "Approve");
  note.addEventListener("input", () => { btn.textContent = note.value.trim() ? "Request changes" : "Approve"; });
  btn.addEventListener("click", async () => {
    err.textContent = "";
    btn.disabled = true;
    const msg = note.value.trim() ? "Changes requested: " + note.value.trim() : "Approved. Release to the next stage.";
    try { await actions.answer(it.id, msg); } catch (e) { err.textContent = e.message; } finally { btn.disabled = false; }
  });
  return h("div", { class: "doc-review", role: "region", "aria-label": "Mockup review" },
    h("strong", {}, `${it.id} ready for review`), note, btn, err);
}


export function initDocs() {
  setDocContext({ docs: () => docs, open: (p) => showDoc(p), url: docUrl });
  $("doc-q").addEventListener("input", renderDocList);
  $("doc-refresh").addEventListener("click", () => { loadDocs().then(() => docPath && showDoc(docPath, true)); });
  onReset(() => { docs = []; docsFor = null; docPath = null; $("doc-q").value = ""; $("doc-view").replaceChildren(h("p", { class: "empty" }, "Select a document.")); });
}
