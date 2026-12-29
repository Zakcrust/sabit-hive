import { $, h, kb, when } from "../lib/dom.js";
import { store, apiPath, onReset } from "../lib/store.js";
import { getJSON, post } from "../lib/api.js";

/* ---------- Git tab: read a project's repository, set its origin, keep its GitHub token (REQ-002) ---------- */

const SUBS = [["commits", "Commits"], ["branches", "Branches"], ["changes", "Changes"], ["files", "Files"], ["remote", "Remote"]];

let sub = "commits";
let data = null; // { status, token } from /git/status
let seq = 0;
let busy = "";
let notice = null; // { tone: "ok" | "err", text }
let testRes = null;

const g = (p) => apiPath("/git" + p);
const q = (o) => "?" + new URLSearchParams(o).toString();
const put = (el, ...kids) => el.replaceChildren(...kids.flat().filter((k) => k != null && k !== false));
const failure = (e) => h("p", { class: "err", role: "alert" }, e.message || String(e));

export async function loadGit() {
  if (!store.cur) return;
  const mine = ++seq;
  const cur = store.cur;
  try {
    const d = await getJSON(g("/status"));
    if (mine !== seq || cur !== store.cur) return;
    data = d;
  } catch (e) {
    if (mine !== seq) return;
    data = null;
    put($("git-head"), failure(e));
    put($("git-body"), );
    return;
  }
  renderHead();
  renderSubs();
  renderBody();
}

function renderHead() {
  const st = data.status;
  const head = $("git-head");
  if (!st.repo) {
    put(head, h("p", { class: "empty" }, "This folder is not a git repository."));
    return;
  }
  const dirty = [["staged", st.staged], ["modified", st.modified], ["untracked", st.untracked], ["conflicts", st.conflicts]].filter(([, n]) => n);
  const last = st.last;
  const refresh = h("button", { type: "button", disabled: !st.origin || !!busy }, busy === "fetch" ? "Fetching" : "Refresh remote");
  refresh.addEventListener("click", fetchRemote);
  put(head, 
    h("div", { class: "git-line" },
      h("strong", { class: "mono" }, st.detached ? "detached HEAD" : st.branch || "no branch"),
      h("span", { class: "chip" + (st.clean ? "" : " st-todo") }, st.clean ? "clean" : dirty.map(([k, n]) => `${n} ${k}`).join(", ")),
      st.upstream ? h("span", { class: "meta", title: st.upstream }, `\u2191${st.ahead} \u2193${st.behind}`) : h("span", { class: "meta" }, "no upstream"),
      h("span", { class: "spacer" }), refresh),
    last ? h("p", { class: "meta git-last" }, `${last.short} ${last.subject} \u00b7 ${last.author} \u00b7 ${when(last.date)}`) : h("p", { class: "meta" }, "No commits yet."),
    h("p", { class: "meta git-origin" }, st.origin ? "origin " + st.origin : "No origin."),
    notice ? h("p", { class: notice.tone === "err" ? "err" : "legend", role: notice.tone === "err" ? "alert" : "status" }, notice.text) : null);
}

function renderSubs() {
  const root = $("git-subs");
  root.replaceChildren(...SUBS.map(([k, label]) => {
    const b = h("button", { type: "button", "aria-pressed": sub === k ? "true" : "false" }, label);
    b.addEventListener("click", () => { sub = k; renderSubs(); renderBody(); });
    return b;
  }));
  root.hidden = !data || !data.status.repo;
}

async function renderBody() {
  const body = $("git-body");
  if (!data || !data.status.repo) { put(body, ); return; }
  const mine = sub;
  const my = seq;
  const into = (...kids) => { if (mine === sub && my === seq) put(body, ...kids); };
  if (sub === "remote") { into(remotePanel()); return; }
  into(h("p", { class: "legend" }, "Loading"));
  try {
    if (sub === "commits") into(...await commitsView(1));
    else if (sub === "branches") into(await branchesView());
    else if (sub === "changes") into(await changesView());
    else into(await filesView(""));
  } catch (e) { into(failure(e)); }
}

/* ----- commits ----- */

async function commitsView(page) {
  const r = await getJSON(g("/commits" + q({ page })));
  if (!r.commits.length && page === 1) return [h("p", { class: "empty" }, "No commits yet.")];
  const list = h("ul", { class: "git-list" }, r.commits.map((c) => {
    const b = h("button", { type: "button" },
      h("span", { class: "n" }, c.subject), h("span", { class: "m" }, `${c.short} \u00b7 ${c.author} \u00b7 ${when(c.date)}`));
    b.addEventListener("click", () => openCommit(c.hash));
    return h("li", null, b);
  }));
  const pager = h("div", { class: "git-pager" },
    page > 1 ? pageBtn("Newer", () => swap(commitsView(page - 1))) : null,
    r.more ? pageBtn("Older", () => swap(commitsView(page + 1))) : null);
  return [list, pager];
}
const pageBtn = (label, fn) => { const b = h("button", { type: "button" }, label); b.addEventListener("click", fn); return b; };
async function swap(p) { try { put($("git-body"), ...await p); } catch (e) { put($("git-body"), failure(e)); } }

async function openCommit(hash) {
  const body = $("git-body");
  put(body, h("p", { class: "legend" }, "Loading"));
  try {
    const c = await getJSON(g("/commits/" + encodeURIComponent(hash)));
    const back = pageBtn("Back to commits", renderBody);
    put(body, back,
      h("h3", { class: "git-title" }, c.subject),
      h("p", { class: "meta" }, `${c.hash} \u00b7 ${c.author} <${c.email}> \u00b7 ${when(c.date)}`),
      c.message.includes("\n") ? h("pre", { class: "out-text" }, c.message) : null,
      h("ul", { class: "git-files" }, c.files.map((f) => h("li", null, h("span", { class: "chip st-" + statusClass(f.status) }, f.status), " ", h("span", { class: "mono" }, f.from ? `${f.from} \u2192 ${f.path}` : f.path)))),
      diffView(c.diff, c.truncated ? "Diff cut at 1 MB." : ""));
  } catch (e) { put(body, pageBtn("Back to commits", renderBody), failure(e)); }
}
const statusClass = (s) => (s === "A" ? "create" : s === "D" ? "todo" : "update");

function diffView(text, note) {
  if (!text) return h("p", { class: "legend" }, note || "No textual changes.");
  const pre = h("pre", { class: "diff", tabindex: "0", "aria-label": "Diff" });
  for (const line of text.split("\n")) {
    const k = line.startsWith("+++") || line.startsWith("---") || line.startsWith("diff ") || line.startsWith("index ") ? "meta"
      : line.startsWith("@@") ? "hunk" : line.startsWith("+") ? "add" : line.startsWith("-") ? "del" : "";
    pre.append(h("span", { class: "dl " + k }, line + "\n"));
  }
  return h("div", null, pre, note ? h("p", { class: "legend" }, note) : null);
}

/* ----- branches ----- */

async function branchesView() {
  const r = await getJSON(g("/branches"));
  if (!r.branches.length) return h("p", { class: "empty" }, "No branches yet.");
  const row = (b) => h("li", null, h("div", { class: "git-row" },
    h("span", { class: "n mono" }, b.name, b.current ? h("span", { class: "chip" }, "checked out") : null),
    h("span", { class: "m" }, `${b.hash} \u00b7 ${b.subject} \u00b7 ${when(b.date)}`)));
  const local = r.branches.filter((b) => !b.remote), remote = r.branches.filter((b) => b.remote);
  return h("div", null,
    h("h3", { class: "git-title" }, "Local"), h("ul", { class: "git-list" }, local.map(row)),
    remote.length ? [h("h3", { class: "git-title" }, "Remote"), h("ul", { class: "git-list" }, remote.map(row))] : null);
}

/* ----- changes ----- */

async function changesView() {
  const r = await getJSON(g("/changes"));
  if (!r.changes.length) return h("p", { class: "empty" }, "Working tree clean.");
  const view = h("div", { class: "git-diff", "aria-live": "polite" }, h("p", { class: "empty" }, "Select a file."));
  const list = h("ul", { class: "git-list" }, r.changes.map((c) => {
    const b = h("button", { type: "button" }, h("span", { class: "n mono" }, c.path),
      h("span", { class: "m" }, c.worktree === "?" ? "untracked" : [c.index && "staged " + c.index, c.worktree && "worktree " + c.worktree].filter(Boolean).join(", ")));
    b.addEventListener("click", async () => {
      view.replaceChildren(h("p", { class: "legend" }, "Loading"));
      try {
        const d = await getJSON(g("/changes/diff" + q({ path: c.path })));
        view.replaceChildren(h("strong", { class: "mono" }, d.path), diffView(d.diff, d.note));
      } catch (e) { view.replaceChildren(failure(e)); }
    });
    return h("li", null, b);
  }));
  return h("div", { class: "git-split" }, list, view);
}

/* ----- files at HEAD ----- */

async function filesView(dir) {
  const r = await getJSON(g("/tree" + (dir ? q({ path: dir }) : "")));
  const view = h("div", { class: "git-diff", "aria-live": "polite" }, h("p", { class: "empty" }, "Select a file."));
  const up = dir ? pageBtn("Up", () => swap(filesView(dir.includes("/") ? dir.slice(0, dir.lastIndexOf("/")) : "").then((x) => [x]))) : null;
  if (!r.entries.length) return h("div", null, up, h("p", { class: "empty" }, "Nothing here."));
  const list = h("ul", { class: "git-list" }, r.entries.map((e) => {
    const full = dir ? dir + "/" + e.name : e.name;
    const b = h("button", { type: "button" }, h("span", { class: "n mono" }, e.type === "tree" ? e.name + "/" : e.name), h("span", { class: "m" }, e.type === "blob" ? kb(e.size) : ""));
    b.addEventListener("click", async () => {
      if (e.type === "tree") { swap(filesView(full).then((x) => [x])); return; }
      if (e.type !== "blob") return;
      view.replaceChildren(h("p", { class: "legend" }, "Loading"));
      try {
        const f = await getJSON(g("/file" + q({ path: full })));
        view.replaceChildren(h("strong", { class: "mono" }, f.path), f.note ? h("p", { class: "legend" }, f.note) : h("pre", { class: "out-text" }, f.text));
      } catch (er) { view.replaceChildren(failure(er)); }
    });
    return h("li", null, b);
  }));
  return h("div", null, h("p", { class: "meta" }, "/" + dir), up, h("div", { class: "git-split" }, list, view));
}

/* ----- remote and token ----- */

function remotePanel() {
  const st = data.status, tok = data.token;
  const urlIn = h("input", { id: "git-url", type: "text", value: st.origin || "", autocomplete: "off", spellcheck: "false", placeholder: "https://github.com/owner/repo", "aria-describedby": "git-url-err" });
  const urlErr = h("p", { class: "err", id: "git-url-err", role: "alert" });
  const save = h("button", { type: "button", class: "primary" }, "Save origin");
  save.addEventListener("click", async () => {
    urlErr.textContent = "";
    try {
      data = { ...data, ...(await post(g("/remote"), { url: urlIn.value })) };
      notice = { tone: "ok", text: "Origin saved." };
      renderHead(); renderBody();
    } catch (e) { urlErr.textContent = e.message; urlIn.focus(); }
  });

  const tokIn = h("input", { id: "git-token", type: "password", autocomplete: "off", spellcheck: "false", "aria-describedby": "git-token-err git-token-hint" });
  const tokErr = h("p", { class: "err", id: "git-token-err", role: "alert" });
  const saveTok = h("button", { type: "button", class: "primary" }, tok.set ? "Replace token" : "Save token");
  saveTok.addEventListener("click", async () => {
    tokErr.textContent = "";
    try {
      const r = await post(g("/token"), { token: tokIn.value });
      tokIn.value = ""; testRes = null;
      data = { ...data, token: r.token };
      notice = null;
      renderBody();
    } catch (e) { tokErr.textContent = e.message; tokIn.focus(); }
  });
  const test = h("button", { type: "button", disabled: !tok.set }, "Test");
  const result = h("div", { id: "git-test", role: "status" }, testRes ? testView(testRes) : null);
  test.addEventListener("click", async () => {
    test.disabled = true;
    result.replaceChildren(h("p", { class: "legend" }, "Testing"));
    try { testRes = await post(g("/token/test"), {}); result.replaceChildren(testView(testRes)); }
    catch (e) { result.replaceChildren(failure(e)); }
    test.disabled = false;
  });
  const remove = h("button", { type: "button", class: "danger", disabled: !tok.set }, "Remove");
  remove.addEventListener("click", async () => {
    try { const r = await post(g("/token/delete"), {}); data = { ...data, token: r.token }; testRes = null; renderBody(); }
    catch (e) { tokErr.textContent = e.message; }
  });

  return h("div", { class: "git-remote" },
    h("label", { for: "git-url", class: "field" }, "Origin"), urlIn, urlErr, h("div", { class: "git-actions" }, save),
    h("label", { for: "git-token", class: "field" }, "GitHub token"),
    h("p", { id: "git-token-hint", class: "legend" }, tok.set ? `Set, ends in ${tok.last4}. Only this project uses it.` : "Read-only access to Contents and Metadata is enough."),
    tokIn, tokErr, h("div", { class: "git-actions" }, saveTok, test, remove), result);
}

function testView(r) {
  if (!r.valid) return h("p", { class: "err", role: "alert" }, r.error || "The token is not valid.");
  return h("ul", { class: "git-list" },
    h("li", null, `Valid for ${r.login}.`),
    r.expires ? h("li", null, `Expires ${r.expires}.`) : null,
    r.repoChecked ? h("li", { class: r.repoReachable ? "" : "err" }, r.repoReachable ? `${r.repo} is reachable.` : `${r.repo} is not reachable with this token.`) : null);
}

async function fetchRemote() {
  busy = "fetch"; notice = null;
  renderHead();
  try {
    data = { ...data, ...(await post(g("/fetch"), {})) };
    notice = { tone: "ok", text: "Remote refreshed." };
  } catch (e) { notice = { tone: "err", text: e.message }; }
  busy = "";
  renderHead();
  renderBody();
}

export function initGit() {
  onReset(() => { data = null; seq++; sub = "commits"; notice = null; testRes = null; busy = ""; put($("git-head"), ); put($("git-body"), ); $("git-subs").replaceChildren(); });
}
