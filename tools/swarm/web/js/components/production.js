import { $, h, when } from "../lib/dom.js";
import { getJSON, post } from "../lib/api.js";
import { store, apiPath } from "../lib/store.js";

/* ---------- production: the Cloudflare token, the domain, the environment, the launch steps and what is running ---------- */

const S = { scanError: "", cf: null, view: null, plan: null, scan: null, steps: [], log: [], next: 0, job: null, scanning: false, all: null, project: "" };
let polling = null;

const root = () => $("prod-body");
const errBox = (id) => h("p", { class: "err", id, role: "alert" });
const say = (id, msg) => { const el = $(id); if (el) el.textContent = msg || ""; };
const busy = async (btn, fn) => {
  const old = btn.textContent;
  btn.disabled = true;
  try { return await fn(); } finally { btn.disabled = false; btn.textContent = old; }
};

export function openProduction() {
  S.project = store.cur;
  S.plan = null; S.log = []; S.next = 0; S.job = null; S.scan = null; S.all = null;
  $("prod-title").textContent = "Production: " + store.cur;
  root().replaceChildren(h("p", { class: "legend", role: "status" }, "Loading"));
  if (!$("prod-dialog").open) $("prod-dialog").showModal();
  load();
}

async function load() {
  const mine = S.project;
  try {
    const [cf, view, job] = await Promise.all([getJSON("/api/cloudflare"), getJSON(apiPath("/prod")), getJSON(apiPath("/prod/job?since=0"))]);
    if (mine !== S.project) return;
    S.cf = cf; S.view = view; S.steps = view.steps; S.scan = view.scan || null;
    if (job.job) { S.job = job.job; S.log = job.job.lines; S.next = job.job.next; }
    paintAll();
    if (S.job && S.job.status === "running") poll();
    if (!S.scan) scan();
  } catch (e) { root().replaceChildren(h("p", { class: "err" }, e.message)); }
}

function paintAll() {
  root().replaceChildren(
    h("p", { id: "prod-state", class: "banner", role: "status" }),
    h("section", { id: "prod-cf", class: "prod-sec" }),
    h("section", { id: "prod-domain", class: "prod-sec" }),
    h("section", { id: "prod-env", class: "prod-sec" }),
    h("section", { id: "prod-steps", class: "prod-sec" }),
    h("section", { id: "prod-scan", class: "prod-sec" }));
  paintState(); paintCF(); paintDomain(); paintEnv(); paintSteps(); paintScan();
}

/* ---------- headline ---------- */

function paintState() {
  const el = $("prod-state");
  if (!el) return;
  const v = S.view, sc = S.scan;
  let text, cls = "banner";
  if (S.scanning && !sc) text = "Looking at what is running";
  else if (sc && sc.summary === "running") { text = `Live at https://${sc.domain}.`; cls += " ok"; }
  else if (sc && sc.summary === "partial") { text = "Something is running, but it is not fully on a domain yet."; cls += " warn"; }
  else if (v && v.info.ready) text = "The whole backlog is done. Launch it below.";
  else if (v) text = `The backlog is not finished (${v.info.done} of ${v.info.total} done). You can still launch.`;
  else text = "";
  el.className = cls;
  el.textContent = text;
}

/* ---------- Cloudflare ---------- */

function paintCF() {
  const box = $("prod-cf");
  if (!box) return;
  const cf = S.cf;
  const kids = [h("h3", {}, "Cloudflare")];
  if (!cf.configured) {
    kids.push(
      h("p", { class: "legend" }, "One token for every project, kept in a private file on this server. Create it in Cloudflare under My Profile, API Tokens, from the Edit zone DNS template, limited to your zone. Add Zone Settings Read to let the launch check the SSL mode."),
      h("label", { class: "field", for: "cf-token" }, "API token"),
      h("input", { id: "cf-token", type: "password", autocomplete: "off", spellcheck: "false" }),
      h("label", { class: "field", for: "cf-ip" }, "This server's address (optional)"),
      h("input", { id: "cf-ip", type: "text", autocomplete: "off", spellcheck: "false", placeholder: cf.detected || "found automatically", value: cf.serverIP || "" }),
      errBox("cf-err"),
      h("div", { class: "row" }, h("button", { type: "button", class: "primary", id: "cf-save", onclick: (ev) => saveCF(ev.target) }, "Save and check")));
  } else {
    const ipInput = h("input", { id: "cf-ip", type: "text", autocomplete: "off", spellcheck: "false", placeholder: cf.detected || "found automatically", value: cf.serverIP || "" });
    kids.push(
      h("p", {}, "Connected with the token ending ", h("b", { class: "mono" }, cf.hint), cf.zones.length ? ` (${cf.zones.length} ${cf.zones.length === 1 ? "zone" : "zones"}: ${cf.zones.map((z) => z.name).join(", ")})` : "."),
      cf.error ? h("p", { class: "err" }, cf.error) : null,
      h("label", { class: "field", for: "cf-ip" }, "This server's address"),
      ipInput,
      h("p", { class: "legend" }, cf.serverIP ? "Set by you." : cf.detected ? `Found automatically: ${cf.detected}.` : "Could not be found: set it above."),
      errBox("cf-err"),
      h("div", { class: "row" },
        h("button", { type: "button", onclick: (ev) => saveCF(ev.target, true) }, "Save address"),
        h("button", { type: "button", onclick: replaceToken }, "Replace token"),
        h("button", { type: "button", class: "danger", onclick: (ev) => removeCF(ev.target) }, "Remove token")));
  }
  box.replaceChildren(...kids.filter(Boolean));
}

async function saveCF(btn, addressOnly) {
  say("cf-err", "");
  const token = addressOnly ? "" : ($("cf-token") ? $("cf-token").value.trim() : "");
  await busy(btn, async () => {
    btn.textContent = "Checking";
    try {
      S.cf = await post("/api/cloudflare", { token, serverIP: $("cf-ip").value.trim() });
      S.plan = null;
      paintCF(); paintDomain(); paintSteps();
      scan();
    } catch (e) { say("cf-err", e.message); }
  });
}

function replaceToken() {
  S.cf = { ...S.cf, configured: false };
  paintCF();
  $("cf-token").focus();
}

async function removeCF(btn) {
  if (btn.dataset.armed !== "1") { btn.dataset.armed = "1"; btn.textContent = "Confirm"; setTimeout(() => { btn.dataset.armed = ""; btn.textContent = "Remove token"; }, 4000); return; }
  try { S.cf = await post("/api/cloudflare/delete", {}); S.plan = null; paintCF(); paintDomain(); } catch (e) { say("cf-err", e.message); }
}

/* ---------- domain and DNS ---------- */

function paintDomain() {
  const box = $("prod-domain");
  if (!box) return;
  const v = S.view, cf = S.cf;
  const kids = [h("h3", {}, "Domain")];
  const zones = cf.configured ? cf.zones : [];
  kids.push(
    h("label", { class: "field", for: "pd-domain" }, "Domain of the app"),
    h("input", { id: "pd-domain", type: "text", autocomplete: "off", spellcheck: "false", placeholder: zones.length ? "app." + zones[0].name : "app.example.com", value: v.domain || "", list: "pd-zones" }),
    h("datalist", { id: "pd-zones" }, zones.map((z) => h("option", { value: "app." + z.name }))),
    h("label", { class: "field", for: "pd-api" }, "Separate domain for the API only (optional)"),
    h("input", { id: "pd-api", type: "text", autocomplete: "off", spellcheck: "false", value: v.apiDomain || "" }),
    h("label", { class: "check" }, h("input", { id: "pd-proxy", type: "checkbox", checked: v.proxied }), " Proxy through Cloudflare (orange cloud) once the certificate is in place"),
    errBox("pd-err"),
    h("div", { class: "row" }, h("button", { type: "button", id: "pd-go", onclick: (ev) => saveDomain(ev.target) }, "Save and check DNS")));
  if (S.plan) kids.push(planTable(S.plan));
  box.replaceChildren(...kids);
}

function planTable(plan) {
  if (plan.error) return h("p", { class: plan.rows && plan.rows.length ? "banner warn" : "banner bad" }, plan.error);
  const out = [h("p", { class: "legend" }, `Records for this server, ${plan.serverIP}:`)];
  const label = { create: "Will be created", update: "Will be changed", same: "Already set", conflict: "Blocked" };
  out.push(h("table", { class: "mini" }, h("thead", {}, h("tr", {}, ...["Host", "Now", "After the launch", ""].map((t) => h("th", {}, t)))),
    h("tbody", {}, plan.rows.map((r) => h("tr", {}, h("td", { class: "mono" }, r.host), h("td", {}, r.current || "none"), h("td", {}, r.target), h("td", {}, h("span", { class: "chip st-" + r.action }, label[r.action] || r.action), r.note ? " " + r.note : ""))))));
  if (plan.sslMode && plan.sslMode !== "strict") out.push(h("p", { class: "banner warn" }, `The zone's SSL mode is "${plan.sslMode}". Set it to Full (strict) in Cloudflare (SSL/TLS, Overview) before turning the proxy on, or visitors get redirect loops.`));
  return h("div", {}, ...out);
}

async function saveDomain(btn) {
  say("pd-err", "");
  await busy(btn, async () => {
    btn.textContent = "Checking";
    try {
      const r = await post(apiPath("/prod/domain"), { domain: $("pd-domain").value, apiDomain: $("pd-api").value, proxied: $("pd-proxy").checked });
      S.view = r.view; S.plan = r.plan; S.steps = r.view.steps;
      paintDomain(); paintEnv(); paintSteps();
      scan();
    } catch (e) { say("pd-err", e.message); }
  });
}

/* ---------- environment ---------- */

const MANAGED = new Set(["ORIGIN", "API_DOMAIN"]);

function paintEnv() {
  const box = $("prod-env");
  if (!box) return;
  const v = S.view;
  const open = box.querySelector("details") ? box.querySelector("details").open : v.missing.length > 0;
  const rows = v.env.filter((e) => !MANAGED.has(e.name)).map((e) => {
    const shared = e.name === "DATABASE_URL" && v.sharedDB && !e.set;
    const input = h("input", { type: e.secret ? "password" : "text", id: "env-" + e.name, "data-name": e.name, value: e.value, autocomplete: "off", spellcheck: "false", disabled: shared,
      placeholder: e.secret ? (e.set ? "Set. Leave empty to keep it" : shared ? "Created for you" : "") : "", "aria-describedby": e.hint ? "envh-" + e.name : null });
    const make = shared ? h("label", { class: "check" }, h("input", { id: "env-create-db", type: "checkbox", checked: true, onchange: (ev) => { input.disabled = ev.target.checked; if (!ev.target.checked) input.focus(); } }),
      ` Create ${v.sharedDB} in the shared Postgres on this server`) : null;
    return h("div", { class: "env-row" },
      h("label", { for: "env-" + e.name }, h("span", { class: "mono" }, e.name), e.required ? h("span", { class: "req", title: "Needed to launch" }, " required") : null, e.suggested ? h("span", { class: "legend" }, " suggested") : null),
      make, input, e.hint && !shared ? h("small", { id: "envh-" + e.name, class: "legend" }, e.hint) : null,
      shared ? h("small", { id: "envh-" + e.name, class: "legend" }, "Like the apps already in production: its own database and user, with a random password the hive writes into .env.prod. Untick to use a database you already have.") : null);
  });
  box.replaceChildren(h("h3", {}, "Environment"),
    h("details", { open }, h("summary", {}, v.missing.length ? `${v.envFile}: ${v.missing.join(", ")} still needed` : `${v.envFile}: complete`),
      h("p", { class: "legend" }, `Written to ${v.envFile} in the project, readable only by you. Secrets are never shown again: leave a secret field empty to keep what is stored.`),
      h("div", { class: "env-grid" }, rows), errBox("env-err"),
      h("div", { class: "row" }, h("button", { type: "button", class: "primary", onclick: (ev) => saveEnv(ev.target) }, "Save environment"))));
}

async function saveEnv(btn) {
  say("env-err", "");
  const values = {};
  for (const el of root().querySelectorAll("#prod-env input[data-name]")) if (!el.disabled) values[el.dataset.name] = el.value;
  const createDB = !!($("env-create-db") && $("env-create-db").checked);
  await busy(btn, async () => {
    btn.textContent = createDB ? "Creating the database" : "Saving";
    try {
      S.view = await post(apiPath("/prod/env"), { values, createDB });
      S.steps = S.view.steps;
      paintEnv(); paintSteps();
      say("env-err", "");
      scan();
    } catch (e) { say("env-err", e.message); }
  });
}

/* ---------- steps and the job ---------- */

function paintSteps() {
  const box = $("prod-steps");
  if (!box) return;
  const v = S.view;
  const typed = $("ps-confirm") ? $("ps-confirm").value : "";
  const running = S.job && S.job.status === "running";
  const dom = v.domain;
  const rows = S.steps.map((st) => h("li", { class: "step st-" + st.status },
    h("span", { class: "chip st-" + st.status }, { done: "Done", todo: "To do", blocked: "Blocked" }[st.status] || st.status),
    h("div", { class: "step-t" }, h("strong", {}, st.label), h("span", { class: "legend" }, " " + st.help), st.detail ? h("span", { class: "meta-line" }, st.detail) : null),
    h("button", { type: "button", disabled: running || st.status === "blocked" || !dom, "data-step": st.id, onclick: (ev) => run(st.id, ev.target) }, st.status === "done" ? "Run again" : "Run")));
  const kids = [h("h3", {}, "Launch"),
    h("p", { class: "legend" }, "Each step can be run alone, and run again. A step that is already done is skipped by Run all."),
    h("ol", { class: "steps" }, rows)];
  kids.push(
    h("label", { class: "field", for: "ps-confirm" }, dom ? `Type ${dom} to allow a step to change the public site` : "Choose a domain first"),
    h("input", { id: "ps-confirm", type: "text", autocomplete: "off", spellcheck: "false", value: typed, disabled: !dom }),
    errBox("ps-err"),
    h("div", { class: "row" },
      running ? h("button", { type: "button", class: "danger", onclick: cancelJob }, "Stop") : null,
      h("button", { type: "button", class: "primary", id: "ps-all", disabled: running || !dom, onclick: (ev) => run("all", ev.target) }, "Run all steps")));
  const j = S.job;
  if (j) {
    const state = { running: "Running", ok: "Finished", failed: "Failed", cancelled: "Stopped", "needs-root": "Waiting for you" }[j.status] || j.status;
    kids.push(h("p", { class: "legend", role: "status" }, `${j.step === "all" ? "All steps" : j.step}: ${state}${j.err ? ". " + j.err : ""}`));
    if (j.status === "needs-root") kids.push(rootBox(j));
    const pre = h("pre", { class: "joblog", tabindex: "0", "aria-label": "Output of the step", id: "joblog" }, S.log.join("\n"));
    kids.push(pre);
  }
  box.replaceChildren(...kids);
  const pre = $("joblog");
  if (pre) pre.scrollTop = pre.scrollHeight;
}

function rootBox(j) {
  return h("div", { class: "banner warn" },
    h("p", {}, "This step needs root for nginx and certbot, and the hive cannot use sudo without a password. Run this in a terminal on the server, then press Check again:"),
    h("pre", { class: "joblog cmd", tabindex: "0" }, j.command),
    h("div", { class: "row" },
      h("button", { type: "button", onclick: (ev) => copy(j.command, ev.target) }, "Copy command"),
      h("button", { type: "button", class: "primary", onclick: (ev) => busy(ev.target, async () => { await scan(); }) }, "Check again")));
}

async function copy(text, btn) {
  try { await navigator.clipboard.writeText(text); btn.textContent = "Copied"; }
  catch { btn.textContent = "Select the text and copy it"; }
  setTimeout(() => { btn.textContent = "Copy command"; }, 2500);
}

async function run(step, btn) {
  say("ps-err", "");
  const confirm = $("ps-confirm").value.trim();
  if (confirm !== S.view.domain) { say("ps-err", `Type ${S.view.domain} in the box to allow it.`); $("ps-confirm").focus(); return; }
  await busy(btn, async () => {
    try {
      const j = await post(apiPath("/prod/run"), { step, confirm });
      S.job = j; S.log = j.lines; S.next = j.next;
      paintSteps();
      poll();
    } catch (e) { say("ps-err", e.message); }
  });
}

async function cancelJob() {
  try { await post(apiPath("/prod/cancel"), {}); } catch (e) { say("ps-err", e.message); }
}

function poll() {
  clearTimeout(polling);
  const mine = S.project;
  const tick = async () => {
    if (mine !== S.project || !$("prod-dialog").open) return;
    try {
      const r = await getJSON(apiPath(`/prod/job?since=${S.next}`));
      if (r.job) {
        S.log = S.log.concat(r.job.lines).slice(-2000); S.next = r.job.next; S.job = { ...r.job, lines: undefined };
        paintSteps();
        if (r.job.status === "running") { polling = setTimeout(tick, 1000); return; }
        scan();
      }
    } catch { polling = setTimeout(tick, 2500); }
  };
  polling = setTimeout(tick, 600);
}

/* ---------- what is running ---------- */

async function scan() {
  const mine = S.project;
  S.scanning = true;
  paintState();
  const b = $("scan-btn");
  if (b) { b.disabled = true; b.textContent = "Scanning"; }
  try {
    const r = await getJSON(apiPath("/prod/scan"));
    if (mine !== S.project) return;
    S.scan = r.scan; S.steps = r.steps; S.scanError = "";
  } catch (e) { S.scanError = e.message; }
  S.scanning = false;
  paintState(); paintSteps(); paintScan();
}

const verdictText = { here: "Points here", proxied: "Proxied here", elsewhere: "Points elsewhere", missing: "No record", unverified: "Not verified" };

function table(head, rows) {
  if (!rows.length) return null;
  return h("table", { class: "mini" }, h("thead", {}, h("tr", {}, head.map((t) => h("th", {}, t)))), h("tbody", {}, rows.map((r) => h("tr", {}, r.map((c) => h("td", {}, c))))));
}

function paintScan() {
  const box = $("prod-scan");
  if (!box) return;
  const sc = S.scan;
  const kids = [h("h3", {}, "What is running"),
    h("div", { class: "row left" },
      h("button", { type: "button", id: "scan-btn", onclick: scan }, "Scan again"),
      h("button", { type: "button", onclick: (ev) => scanAll(ev.target) }, "Scan every project"))];
  if (S.scanError) kids.push(h("p", { class: "err" }, S.scanError));
  if (!sc) { kids.push(h("p", { class: "legend" }, S.scanning ? "Scanning" : "Not scanned yet.")); box.replaceChildren(...kids); return; }
  kids.push(h("p", { class: "legend" }, `Looked at pm2, the ports, nginx, the certificates, DNS and the health checks, ${when(sc.at)}. Environment: ${sc.envFile || "none found"}${sc.release ? ", release " + sc.release : ""}${sc.serverIP ? ", this server " + sc.serverIP : ""}.`));
  if (sc.summary === "none") kids.push(h("p", {}, "Nothing of this project is running on this server."));
  kids.push(
    table(["Process", "State", "Port", "Restarts", "Since"], sc.processes.map((p) => [h("span", { class: "mono" }, p.name), p.other ? `${p.status}, another instance` : p.status, p.port || "", p.restarts, p.upSince ? when(p.upSince) : ""])),
    table(["nginx site", "Domain", "Goes to", "TLS"], sc.sites.map((s) => [h("span", { class: "mono" }, s.file.split("/").pop()), s.names.join(", "), s.upstreams.join(", "), s.tls ? (s.ours ? "yes, written by the launch" : "yes") : "no"])),
    table(["Certificate", "Expires", "Issuer", ""], sc.certs.map((c) => [h("span", { class: "mono" }, c.host), c.notAfter ? `${when(c.notAfter)} (${c.daysLeft} days)` : "", c.issuer || "", c.valid ? h("span", { class: "chip st-done" }, "Valid") : h("span", { class: "chip st-blocked" }, c.err || "Not valid")])),
    table(["DNS", "Cloudflare record", "Resolves to", ""], sc.dns.map((d) => [h("span", { class: "mono" }, d.host), d.records.map((r) => `${r.type} ${r.content}${r.proxied ? " (proxied)" : ""}`).join(", ") || (sc.cf ? "not read" : ""), d.resolved.join(", "), h("span", { class: "chip st-" + (d.verdict === "here" || d.verdict === "proxied" ? "done" : d.verdict === "unverified" ? "todo" : "blocked"), title: d.detail }, verdictText[d.verdict] || d.verdict)])),
    table(["Health check", "Answer"], sc.health.map((x) => [h("span", { class: "mono" }, x.url), x.code ? String(x.code) : x.err])));
  if (sc.cf === "no token") kids.push(h("p", { class: "legend" }, "Without the Cloudflare token DNS records are not read."));
  else if (sc.cf) kids.push(h("p", { class: "err" }, sc.cf));
  if (sc.notes.length) kids.push(h("ul", { class: "notes" }, sc.notes.map((n) => h("li", {}, n))));
  kids.push(h("div", { id: "scan-all" }));
  box.replaceChildren(...kids.filter(Boolean));
  if (S.all) paintEveryProject();
}

async function scanAll(btn) {
  await busy(btn, async () => {
    btn.textContent = "Scanning";
    try { S.all = await getJSON("/api/prod/scan"); } catch (e) { S.all = { error: e.message, projects: [] }; }
    paintEveryProject();
  });
}

function paintEveryProject() {
  const el = $("scan-all");
  if (!el || !S.all) return;
  if (S.all.error) { el.replaceChildren(h("p", { class: "err" }, S.all.error)); return; }
  const t = table(["Project", "State", "Domain", "Certificate", "DNS", "Processes"], S.all.projects.map((p) => [
    h("button", { type: "button", class: "link", onclick: () => switchTo(p.project) }, p.project),
    h("span", { class: "chip st-" + ({ running: "done", partial: "todo", none: "blocked" }[p.summary] || "todo") }, { running: "Running", partial: "Partial", none: "Not running" }[p.summary] || p.summary),
    p.domain || "", p.certs.length ? p.certs.map((c) => c.valid ? c.daysLeft + " days" : "not valid").join(", ") : "",
    p.dns.map((d) => verdictText[d.verdict] || d.verdict).join(", "), `${p.processes.filter((x) => x.status === "online").length} of ${p.processes.length} online`]));
  el.replaceChildren(h("h3", {}, "Every project"), t || h("p", { class: "legend" }, "No projects."));
}

async function switchTo(name) {
  const { selectProject } = await import("../lib/store.js");
  await selectProject(name);
  openProduction();
}

$("prod-close").addEventListener("click", () => $("prod-dialog").close());
$("prod-dialog").addEventListener("close", () => { clearTimeout(polling); S.project = ""; });
