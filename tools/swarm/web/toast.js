"use strict";

/* Toasts for new task runs. They appear for events that arrive while the page is open, never for the backlog
   loaded at start. Hovering or focusing a toast keeps it; Escape or the close button dismisses it. */

const TOAST_MAX = 4, TOAST_MS = 6000;
let toastsOn = localStorage.getItem("hive.toasts") !== "off";

function renderToastToggle() {
  const b = $("toast-toggle");
  b.classList.toggle("off", !toastsOn);
  b.textContent = toastsOn ? "Toasts on" : "Toasts off";
}

function initToasts() {
  renderToastToggle();
  $("toast-toggle").addEventListener("click", () => {
    toastsOn = !toastsOn;
    localStorage.setItem("hive.toasts", toastsOn ? "on" : "off");
    if (!toastsOn) clearToasts();
    renderToastToggle();
  });
}

function clearToasts() { $("toasts").replaceChildren(); }

function toast({ title, text, meta, onOpen }) {
  if (!toastsOn) return;
  const list = $("toasts");
  let timer = null;
  const li = h("li", { class: "toast" });
  const close = () => { clearTimeout(timer); li.remove(); };
  const arm = (ms) => { clearTimeout(timer); timer = setTimeout(close, ms); };
  const open = h("button", { type: "button", class: "open", onclick: () => { close(); if (onOpen) onOpen(); } },
    h("strong", {}, title), h("span", {}, text), meta ? h("span", { class: "meta" }, meta) : null);
  const x = h("button", { type: "button", class: "x", "aria-label": "Dismiss", onclick: close }, "\u00d7");
  li.append(open, x);
  li.addEventListener("mouseenter", () => clearTimeout(timer));
  li.addEventListener("mouseleave", () => arm(2000));
  li.addEventListener("focusin", () => clearTimeout(timer));
  li.addEventListener("focusout", () => arm(2000));
  li.addEventListener("keydown", (ev) => { if (ev.key === "Escape") close(); });
  list.append(li);
  while (list.children.length > TOAST_MAX) list.firstChild.remove();
  arm(TOAST_MS);
}

/* A task run started. Opens the events of that run. */
function toastRunStart(e) {
  toast({
    title: short(e.agent) || "agent",
    text: `Started ${e.item || "goal"}`,
    meta: `${e.text || "run"} \u00b7 ${e.run}`,
    onOpen: () => { $("f-run").value = e.run; $("f-agent").value = ""; $("f-item").value = ""; $("f-q").value = ""; showTab("feed"); setFeedView("events"); },
  });
}
