// The top bar: project, status, the two things you do all the time (pause, new goal) and a menu for the rest.

import { $, h } from "../lib/dom.js";
import { store, on, info, actions, selectProject } from "../lib/store.js";
import { pillOf } from "../lib/model.js";
import { setText, setClass, setHidden, setAttr, reconcile, memo } from "../lib/component.js";
import { openGoalDialog, openProject, openManageDialog } from "./dialogs.js";
import { openNotify } from "./notify.js";
import { openProduction } from "./production.js";
import { getJSON, post } from "../lib/api.js";

const DOCS_URL = "https://zakcrust.github.io/sabit-hive/";
let browser = { ok: true, installed: true, error: "", hint: "" };

/* One line of git state for the project list: branch, * when dirty, arrows when ahead or behind. */
const gitHint = (p) => {
  const g = p.git;
  if (!g || !g.checked) return "";
  if (!g.repo) return "no repo";
  return [g.branch, g.dirty && "*", g.ahead && `\u2191${g.ahead}`, g.behind && `\u2193${g.behind}`].filter(Boolean).join(" ");
};
const optionLabel = (p) => [p.escalated ? `${p.name} (needs you)` : p.name, gitHint(p) && `\u00b7 ${gitHint(p)}`].filter(Boolean).join(" ");

export function initHeader() {
  const root = $("c-header");
  const select = h("select", { id: "project", "aria-label": "Project" });
  const title = h("span", { class: "project-name" });
  const runnerBtn = h("button", { type: "button", id: "runner-btn", "aria-haspopup": "menu", "aria-expanded": "false", "aria-label": "Agent runner", title: "Switch agent runner for next runs (in-flight runs finish safely)", hidden: true }, h("span", { id: "runner-label" }, ""), h("span", { class: "caret", "aria-hidden": "true" }, "\u25be"));
  const runnerMenu = h("div", { class: "menu runner-menu", id: "runner-menu", role: "menu", hidden: true });
  const pill = h("span", { class: "pill idle", id: "run-state", role: "status" });
  const pause = h("button", { type: "button", id: "toggle-run" }, "Pause");
  const goal = h("button", { type: "button", id: "new-goal", class: "primary" }, "New goal");
  const more = h("button", { type: "button", id: "menu-btn", "aria-haspopup": "menu", "aria-expanded": "false", "aria-label": "More" }, h("span", { class: "dots", "aria-hidden": "true" }, "\u22ef"), h("span", { class: "more-l" }, "More"), h("span", { class: "warn-dot", hidden: true }));
  const menu = h("div", { class: "menu", id: "menu", role: "menu", hidden: true });
  root.replaceChildren(h("div", { class: "bar" },
    h("h1", {}, "Sabit ", h("span", { class: "hive" }, "Hive")), select, title, pill,
    h("span", { class: "spacer" }), h("div", { class: "menu-wrap" }, runnerBtn, runnerMenu), pause, goal, h("div", { class: "menu-wrap" }, more, menu)));

  select.addEventListener("change", () => selectProject(select.value));
  let switchingRunner = false;
  function closeRunnerMenu() { runnerMenu.hidden = true; runnerBtn.setAttribute("aria-expanded", "false"); }
  function openRunnerMenu() { closeMenu(); runnerMenu.hidden = false; runnerBtn.setAttribute("aria-expanded", "true"); (runnerMenu.querySelector("button:not(:disabled)") || runnerMenu).focus(); }
  async function pickRunner(next) {
    closeRunnerMenu();
    if (switchingRunner || store.meta.monitorOnly || next === store.meta.runner) return;
    switchingRunner = true;
    update();
    try { await actions.setRunner(next); }
    finally { switchingRunner = false; update(); }
  }
  runnerBtn.addEventListener("click", () => (runnerMenu.hidden ? openRunnerMenu() : closeRunnerMenu()));
  goal.addEventListener("click", () => openGoalDialog());
  pause.addEventListener("click", () => (store.state && store.state.paused ? actions.resume() : actions.pause()));

  const item = (id, label, fn, extra) => {
    const b = h("button", { type: "button", role: "menuitem", id, class: "menu-item" }, h("span", {}, label), extra || null);
    b.addEventListener("click", () => { closeMenu(); fn(); });
    return b;
  };
  const browserItem = item("mi-browser", "Check the browser", checkBrowser, h("small", { id: "mi-browser-s" }, ""));
  const link = h("a", { role: "menuitem", class: "menu-item", href: DOCS_URL, target: "_blank", rel: "noopener" }, h("span", {}, "Help and documentation"), h("small", {}, "Opens in a new tab"));
  const pauseItem = item("mi-pause", "Pause", () => (store.state && store.state.paused ? actions.resume() : actions.pause()));
  pauseItem.classList.add("only-narrow");
  menu.replaceChildren(
    pauseItem,
    item("mi-project", "New project", openProject),
    item("mi-manage", "Manage this project", openManageDialog, h("small", {}, "Remove or purge")),
    item("mi-prod", "Production", openProduction, h("small", {}, "Cloudflare, domain, launch and what is running")),
    item("mi-notify", "Email notifications", openNotify, h("small", {}, "Who is told, and about what")),
    browserItem, link);

  function closeMenu() { menu.hidden = true; more.setAttribute("aria-expanded", "false"); }
  function openMenu() { closeRunnerMenu(); menu.hidden = false; more.setAttribute("aria-expanded", "true"); (menu.querySelector("button:not(:disabled)") || menu).focus(); }
  more.addEventListener("click", () => (menu.hidden ? openMenu() : closeMenu()));
  document.addEventListener("click", (ev) => {
    if (!menu.hidden && !menu.contains(ev.target) && ev.target !== more && !more.contains(ev.target)) closeMenu();
    if (!runnerMenu.hidden && !runnerMenu.contains(ev.target) && ev.target !== runnerBtn && !runnerBtn.contains(ev.target)) closeRunnerMenu();
  });
  const bindMenuKeys = (el, opener, closer) => {
    el.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape") { closer(); opener.focus(); return; }
      const items = [...el.querySelectorAll(".menu-item:not(:disabled)")];
      if (!items.length) return;
      const i = items.indexOf(document.activeElement);
      if (ev.key === "ArrowDown") { ev.preventDefault(); items[(i + 1) % items.length].focus(); }
      if (ev.key === "ArrowUp") { ev.preventDefault(); items[(i - 1 + items.length) % items.length].focus(); }
    });
  };
  bindMenuKeys(menu, more, closeMenu);
  bindMenuKeys(runnerMenu, runnerBtn, closeRunnerMenu);

  async function loadBrowser() {
    try { browser = await getJSON("/api/browser"); } catch { return; }
    paintBrowser();
  }
  async function checkBrowser() {
    setText($("mi-browser-s"), "Checking\u2026");
    try { browser = await post("/api/browser/check", {}); } catch (e) { browser = { ok: false, installed: true, error: e.message, hint: "" }; }
    paintBrowser();
  }
  function paintBrowser() {
    const bad = !browser.ok && (browser.checked || !browser.installed);
    setHidden(more.querySelector(".warn-dot"), !bad);
    setText($("mi-browser-s"), bad ? [browser.error, browser.hint].filter(Boolean).join(". ") : browser.ok ? `Ready (Chromium ${browser.chromium || ""})`.replace(" )", ")") : "Not checked yet");
    setClass($("mi-browser"), "bad", bad);
  }

  function update() {
    const projects = store.projects;
    const ro = store.meta.monitorOnly;
    const sig = projects.map((p) => `${p.name}:${p.escalated}:${gitHint(p)}`).join("|") + "#" + store.cur;
    memo(select, "opts", sig, () => {
      reconcile(select, projects, {
        key: (p) => p.name,
        sig: (p) => `${p.name}:${p.escalated}:${gitHint(p)}`,
        create: (p) => h("option", { value: p.name }, optionLabel(p)),
        update: (o, p) => { o.textContent = optionLabel(p); },
      });
      if (store.cur) select.value = store.cur;
    });
    const many = projects.length > 1;
    setHidden(select, !many);
    setHidden(title, many || !projects.length);
    setText(title, store.cur || "");

    const runners = store.meta.runners || [];
    const curRunner = store.meta.runner || "";
    memo(runnerMenu, "opts", runners.join("|") + "#" + curRunner + "#" + switchingRunner + "#" + ro, () => {
      reconcile(runnerMenu, runners, {
        key: (r) => r,
        sig: (r) => `${r}:${r === curRunner}:${switchingRunner || ro}`,
        create: (r) => h("button", { type: "button", role: "menuitemradio", class: "menu-item", onclick: () => pickRunner(r) }, h("span", {}, r), h("small", {}, "")),
        update: (b, r) => {
          const on = r === curRunner;
          setAttr(b, "aria-checked", on ? "true" : "false");
          b.disabled = switchingRunner || ro;
          setText(b.children[1], on ? "Active · applies to next runs" : "Switch for next runs");
        },
      });
    });
    setHidden(runnerBtn, runners.length === 0);
    runnerBtn.disabled = switchingRunner || ro;
    setText($("runner-label"), switchingRunner ? "Switching…" : (curRunner || "Agent"));

    const st = store.state;
    const p = pillOf(st, info(), store.conn);
    setHidden(pill, !store.cur && store.conn === "ok");
    setText(pill, p.text);
    setAttr(pill, "class", `pill ${p.tone}`);
    setHidden(pause, !st || ro || !!(info() && info().setup === "running"));
    setText(pause, st && st.paused ? "Resume" : "Pause");
    setText(pauseItem.firstChild, st && st.paused ? "Resume the team" : "Pause the team");
    setHidden(pauseItem, !st || ro);
    setAttr(pause, "title", st && st.paused ? "Let the team run again" : "Stop starting new work. A run in progress finishes");
    setHidden(goal, !store.cur || ro);
    for (const id of ["mi-manage"]) $(id).disabled = !store.cur || ro;
    $("mi-prod").disabled = !store.cur;
    $("mi-project").disabled = ro;
  }
  on("state", update);
  on("projects", update);
  on("conn", update);
  on("cur", update);
  update();
  loadBrowser();
}
