// The row of views. Panels are in index.html; this switches between them and keeps the Board badge.

import { $, h } from "../lib/dom.js";
import { store, on } from "../lib/store.js";
import { counts } from "../lib/model.js";
import { setText, setHidden, setAttr } from "../lib/component.js";
import { openDocsTab } from "./docs.js";
import { loadUploads } from "./files.js";
import { loadOutputs } from "./outputs.js";
import { loadGit } from "./git.js";
import { renderGraph } from "./graph.js";

const TABS = [
  ["board", "Board", "Where every item stands"],
  ["feed", "Activity", "Every message, tool call and handoff, live"],
  ["graph", "Interactions", "Who handed work to or asked whom"],
  ["dec", "Decisions", "What the team assumed on your behalf"],
  ["docs", "Docs", "Everything the team wrote"],
  ["files", "Files", "Upload your files"],
  ["output", "Output", "What the team produced"],
  ["git", "Git", "The project's repository, origin and GitHub token"],
];

let current = "board";
const btn = (name) => $("t-" + name);

export function showTab(name) {
  current = name;
  document.body.dataset.tab = name;
  for (const [n] of TABS) {
    const on_ = n === name;
    const b = btn(n);
    setAttr(b, "aria-selected", on_ ? "true" : "false");
    b.tabIndex = on_ ? 0 : -1;
    setHidden($("p-" + n), !on_);
  }
  if (name === "graph") renderGraph();
  if (name === "docs") openDocsTab();
  if (name === "files") loadUploads();
  if (name === "output") loadOutputs();
  if (name === "git") loadGit();
}

export const currentTab = () => current;

export function initTabs() {
  const root = $("c-tabs");
  root.setAttribute("role", "tablist");
  root.setAttribute("aria-label", "Views");
  root.replaceChildren(...TABS.map(([name, label, hint]) => {
    const b = h("button", { type: "button", role: "tab", id: "t-" + name, "aria-controls": "p-" + name, "aria-selected": "false", title: hint, tabindex: "-1" },
      h("span", { class: "tl" }, label), h("span", { class: "tn", hidden: true }));
    b.addEventListener("click", () => showTab(name));
    b.addEventListener("keydown", (ev) => {
      const d = ev.key === "ArrowRight" ? 1 : ev.key === "ArrowLeft" ? -1 : 0;
      if (!d) return;
      const shown = TABS.map((t) => btn(t[0])).filter((x) => !x.hidden);
      const n = shown[(shown.indexOf(b) + d + shown.length) % shown.length];
      n.focus();
      showTab(n.id.slice(2));
    });
    return b;
  }));

  const update = () => {
    const s = store.state;
    const has = (k) => !!(s && s.preset && s.preset[k] && s.preset[k].length);
    setHidden(btn("files"), !has("uploads"));
    setHidden(btn("output"), !has("outputs"));
    if (btn(current).hidden) showTab("board");
    const n = s ? counts(s).needs : 0;
    const badge = btn("board").querySelector(".tn");
    setHidden(badge, !n);
    setText(badge, n);
  };
  on("state", update);
  on("cur", update);
  showTab(/doc=/.test(location.hash) ? "docs" : "board");
}
