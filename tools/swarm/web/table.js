"use strict";

/* A sortable list table. Used by the task list, the tool-call list and the interaction list.
   cols: [{ key, label, sortable, value(row), cell(row), cls }]. sort: { key, dir }. */

const ARROW = { asc: "\u2191", desc: "\u2193" };

function sortRows(rows, cols, sort) {
  const col = cols.find((c) => c.key === sort.key) || cols[0];
  const val = col.value || ((r) => r[col.key]);
  const dir = sort.dir === "asc" ? 1 : -1;
  return [...rows].sort((a, b) => {
    const x = val(a), y = val(b);
    const c = typeof x === "number" && typeof y === "number" ? x - y : String(x ?? "").localeCompare(String(y ?? ""), undefined, { numeric: true });
    return c * dir;
  });
}

/* Words typed in a search box. Every word must appear somewhere in the text, in any order. */
function matchesQuery(q, text) {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return true;
  const t = text.toLowerCase();
  return words.every((w) => t.includes(w));
}

function dataTable({ caption, cols, rows, sort, onSort, limit, onMore }) {
  const sorted = sortRows(rows, cols, sort);
  const shown = sorted.slice(0, limit);
  const head = cols.map((c) => {
    const on = c.key === sort.key;
    const th = h("th", { scope: "col", class: c.cls, "aria-sort": c.sortable ? (on ? (sort.dir === "asc" ? "ascending" : "descending") : "none") : null });
    if (!c.sortable) { th.append(h("span", { class: "plain" }, c.label)); return th; }
    th.append(h("button", { type: "button", class: "sort", onclick: () => onSort({ key: c.key, dir: on && sort.dir === "desc" ? "asc" : "desc" }) },
      c.label, h("span", { class: "arrow", "aria-hidden": "true" }, on ? ARROW[sort.dir] : "")));
    return th;
  });
  const body = shown.map((r) => h("tr", {}, cols.map((c) => h("td", { class: c.cls, "data-label": c.label }, c.cell ? c.cell(r) : (r[c.key] ?? "")))));
  const more = sorted.length > shown.length
    ? h("button", { type: "button", class: "more", onclick: onMore }, `Show ${Math.min(200, sorted.length - shown.length)} more`)
    : null;
  return h("div", { class: "datatable" },
    h("div", { class: "scroll" }, h("table", {}, h("caption", { class: "sr" }, caption), h("thead", {}, h("tr", {}, head)), h("tbody", {}, body))),
    more);
}

/* Date and time for lists that can span days: the time today, the day and time otherwise. */
function stamp(ts) {
  const d = new Date(ts);
  if (isNaN(d)) return "";
  const t = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  return d.toDateString() === new Date().toDateString() ? t : d.toLocaleDateString([], { month: "short", day: "numeric" }) + " " + t;
}

function lasted(ms) {
  if (!(ms >= 0)) return "";
  const s = Math.round(ms / 1000);
  if (s < 60) return s + "s";
  const m = Math.floor(s / 60);
  return m < 60 ? `${m}m ${s % 60}s` : `${Math.floor(m / 60)}h ${m % 60}m`;
}
