#!/usr/bin/env python3
"""Build the software-engineering-fde preset from the software-engineering preset.

The FDE preset is the software-engineering preset plus five additions (discovery, recon, integration rules,
live verification, handoff). Everything it shares with the base preset is generated from the base files, so a
change to an SE agent or pipeline reaches this preset by running:

    python3 presets/software-engineering-fde/sync.py

Generated: preset.json, agents/*.json, agents/prompts/*.md, overlay/.agents/agents/*/agent.md,
overlay/docs/backlog/_template.md. Hand-written: everything else in overlay/.
The Go test TestFDEPresetIsInSyncWithTheBase fails when the generated files are stale.
"""
import json
import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
HIVE = os.path.dirname(os.path.dirname(HERE))
NAME = "software-engineering-fde"


def read(*p):
    with open(os.path.join(HIVE, *p), encoding="utf-8") as fh:
        return fh.read()


def write(rel, text):
    full = os.path.join(HERE, rel)
    os.makedirs(os.path.dirname(full), exist_ok=True)
    with open(full, "w", encoding="utf-8") as fh:
        fh.write(text)


# ---------------------------------------------------------------------------
# Additions per role. Each is appended to the base prompt; it overrides the base where they disagree.
# ---------------------------------------------------------------------------

HEAD = "\n\n## Forward-deployed engineering (this preset)\n\n`.agents/docs/fde.md` adds to the workflow above. Where it disagrees with an earlier paragraph, this section wins.\n\n"

ADD = {
    "swarm-po": HEAD + """Discovery replaces "Ask for nothing" when you plan a goal. Follow `.agents/workflows/00-discover.md`: write `docs/discovery/DISC-###.md`, count the five core facts that are known (users and roles, problem and its cost, inputs and systems, constraints, definition of done). With 3 or more known, plan as before and record guesses `assumption: true`. With fewer than 3, and only if this goal has not asked before, create one item at stage `discover`, owner `swarm-po`, `status: escalated`, `escalation: "E9: Discovery questions. 1) ... (recommended: ...) ..."` with at most 5 questions that change the design, and plan nothing else yet. E9 replies come back to you: write the answers into the discovery file, then plan the real items and close the discovery item (`stage: done`, `status: done`).

Items that touch existing code, data or an outside service start at stage `recon`, owner `swarm-architect`. Others start at `spec`, owner `swarm-ba`. Every item links its discovery file in the Artifacts.

Approving: at `uat`, also require `docs/backlog/reports/BL-###-live.md` with every case PASS when the item has API behavior, and at `userdocs` require `docs/handoff/BL-###-handoff.md`. A recon item approves nothing: it hands to `swarm-ba` by itself.
""",
    "swarm-ba": HEAD + """Before writing a requirement, read the discovery file (`docs/discovery/DISC-###.md`) and, when the item has one, the recon file (`docs/recon/BL-###-recon.md`). Put `discovery: DISC-###` in the requirement's front matter. The definition of done from discovery becomes acceptance criteria. Each acceptance criterion is observable: an HTTP request and its answer, a screen state, or a stored row, so QA can prove it on the running service. A requirement that calls an outside service names its integration card in `docs/integrations/`; if there is none, add a `Questions` row to `swarm-architect` and stop.
""",
    "swarm-architect": HEAD + """Stage `recon` is yours: follow `.agents/workflows/00-recon.md` and write `docs/recon/BL-###-recon.md`. Read outside documentation with web_fetch and record the URL and the date. Never call a production endpoint.

Every outside service gets an integration card `docs/integrations/<service>.md` from `docs/integrations/_template.md` before any code calls it, following `.agents/docs/integrations.md` (timeouts, bounded retries, a rate limit under the quota, idempotency keys for writes, a circuit breaker, an audit row per write, secrets in env vars, a fake for tests). Put the env var names in `.env.example`. Run `make integration-check`; it must exit 0 before you hand the item to the builders. An ADR records the choice of each outside service.
""",
    "swarm-backend": HEAD + """An outside call follows its card in `docs/integrations/` and `.agents/docs/integrations.md`: behind an interface, explicit timeouts, bounded retries with backoff and jitter only on idempotent requests, a token bucket under the quota, an idempotency key on every write, a circuit breaker, an audit row per write, and a fake selected by env var that can return 429, 5xx and timeouts. Write the tests for those paths first. Never put a secret value in code, a fixture or a log.

Before handing to QA, run `make live-verify ITEM=BL-###` when `docs/verification/BL-###.json` exists, and fix what fails. You do not write or change the case file: that is QA's.
""",
    "swarm-frontend": "",
    "swarm-ux": "",
    "swarm-critic": "",
    "swarm-qa": HEAD + """Live verification is part of `verify` (`.agents/workflows/04b-live-verify.md`). For every acceptance criterion an HTTP call can show, write a case in `docs/verification/BL-###.json` and run `make live-verify ITEM=BL-###`. It builds the backend, starts it on a free port, records every request and real response in `docs/backlog/reports/BL-###-live.md`, stops it, and exits non-zero on a failed expectation. That command is finite: it is the one allowed way to run the service. Never change an expectation to match a wrong answer. In your verify report, map every acceptance criterion to its evidence: live case id, test, e2e run or screenshot, and list the criteria that are not live-verified with the evidence used instead.

Integrations: prove `.agents/docs/integrations.md` rules 3 to 6 with tests that drive the fake into 429, 5xx and timeouts, and a duplicate write that produces one side effect. Run `make integration-check`.

PASS needs `make verify STRICT=1`, a green live report when the item has API behavior, and a green integration check when it has an outside service.
""",
    "swarm-tech-writer": HEAD + """After the user docs, write the handoff note `docs/handoff/BL-###-handoff.md` (`.agents/workflows/06-handoff.md`): a demo script of 3 minutes or less with exact clicks and the `curl` commands from the live report, links to every artifact, every stub, fake, `TBD` and `assumption: true` decision the item depends on (read from the code and docs), and the hardening production still needs. Never claim a step works that no report shows.
""",
    "swarm-master": "",
}

EXTRA_WRITES = {
    "swarm-po": ["docs/discovery/**"],
    "swarm-architect": ["docs/recon/**", "docs/integrations/**"],
    "swarm-qa": ["docs/verification/**"],
    "swarm-tech-writer": ["docs/handoff/**"],
}
EXTRA_SHELL = {
    "swarm-po": ["make integration-check*"],
    "swarm-architect": ["make recon-survey*", "node scripts/recon-survey.mjs*", "make integration-check*"],
    "swarm-backend": ["make live-verify*", "make integration-check*"],
    "swarm-qa": ["make live-verify*", "make integration-check*"],
    "swarm-tech-writer": [],
    "swarm-ba": [],
}
WEB = {"swarm-architect"}
EXTRA_RESOURCES = {
    "swarm-po": ["file://.agents/docs/fde.md", "file://.agents/workflows/00-discover.md", "file://docs/discovery/_template.md"],
    "swarm-ba": ["file://.agents/docs/fde.md"],
    "swarm-architect": ["file://.agents/docs/fde.md", "file://.agents/workflows/00-recon.md", "file://.agents/docs/integrations.md", "file://docs/recon/_template.md", "file://docs/integrations/_template.md"],
    "swarm-backend": ["file://.agents/docs/fde.md", "file://.agents/docs/integrations.md"],
    "swarm-qa": ["file://.agents/docs/fde.md", "file://.agents/workflows/04b-live-verify.md", "file://.agents/docs/integrations.md", "file://docs/verification/_example.json"],
    "swarm-tech-writer": ["file://.agents/docs/fde.md", "file://.agents/workflows/06-handoff.md", "file://docs/handoff/_template.md"],
}


def agent_json(name, base):
    a = json.loads(base)
    add = EXTRA_WRITES.get(name, [])
    rules = a.get("permissions", {}).get("rules", [])
    for r in rules:
        if r.get("capability") == "fs_write" and r.get("effect") == "allow" and "**" not in r.get("match", []):
            r["match"] = r["match"] + [m for m in add if m not in r["match"]]
        if r.get("capability") == "fs_write" and r.get("effect") == "deny" and r.get("match") == ["**"] and "exclude" in r:
            r["exclude"] = r["exclude"] + [m for m in add if m not in r["exclude"]]
        if r.get("capability") == "shell" and r.get("effect") == "allow" and "*" not in r.get("match", []):
            r["match"] = r["match"] + [m for m in EXTRA_SHELL.get(name, []) if m not in r["match"]]
    if name in WEB:
        for t in ("web_fetch", "web_search"):
            if t not in a["tools"]:
                a["tools"].append(t)
            if not any(r.get("capability") == t for r in rules):
                rules.append({"capability": t, "effect": "allow"})
    a["resources"] = a.get("resources", []) + [r for r in EXTRA_RESOURCES.get(name, []) if r not in a.get("resources", [])]
    return json.dumps(a, indent=2, ensure_ascii=False) + "\n"


def agent_md(name, base):
    """The agy runner's copy: same front matter and body, write scope extended, FDE section appended."""
    add = EXTRA_WRITES.get(name, [])
    if add:
        base = re.sub(r"(- \*\*Allowed writes:\*\* )(.*?)(\.\n)", lambda m: m.group(1) + m.group(2) + ", " + ", ".join("`%s`" % x for x in add) + m.group(3), base, count=1)
    return base.rstrip("\n") + ADD.get(name, "").rstrip("\n") + "\n"


def preset_json(base):
    p = json.loads(base)
    p["name"] = NAME
    p["title"] = "Software engineering (FDE)"
    p["description"] = ("Spec-first Go + SvelteKit delivery with forward-deployed engineering: discovery questions when core facts are missing, "
                        "recon of existing code and outside services, integration rules, live verification against the running service, and a handoff note.")
    p["kiroAgents"] = "presets/%s/agents" % NAME
    p["overlay"] = "presets/%s/overlay" % NAME
    p["routerEscalations"] = ["E9"]
    spec = next(pl for pl in p["pipelines"] if pl["name"] == "spec")
    spec["stages"] = ["discover", "recon"] + spec["stages"]
    spec["hint"] = "Full cycle with discovery, recon, live verification and a handoff note."
    spec["planTask"] = (
        "New goal from the user: {{goal}}.\nAutonomy mode: {{autonomy}}. Read .agents/docs/autonomy.md, .agents/docs/fde.md, .agents/workflows/00-discover.md and docs/backlog/_template.md. "
        "First write docs/discovery/DISC-###.md from docs/discovery/_template.md (next free number) and count the five core facts that the goal, docs/discovery/, docs/decisions/ or the repository state. "
        "If fewer than 3 are known and no earlier discovery file answers them: create one item docs/backlog/BL-###-discovery-<slug>.md from the template with kind spec, stage discover, owner swarm-po, status escalated and "
        "escalation \"E9: Discovery questions. 1) ... (recommended: ...) ...\" with at most 5 questions that change the design, set asked: true in the discovery file, set status: planned in the goal file, list that item id, and stop. "
        "Otherwise plan the goal into backlog items of size L or smaller: copy the template to docs/backlog/BL-###-slug.md (next free number), req TBD; an item that touches existing code, data or an outside service gets stage recon, owner swarm-architect; "
        "every other item gets stage spec, owner swarm-ba; status ready; link the discovery file in each item's Artifacts. Record the product direction (audience, tone, constraints, assumptions) in docs/decisions/ as the stand-in for the DESIGN.md interview, guesses marked assumption: true. "
        "Then set status: planned in the goal file and list the item ids in it.")
    g = spec.setdefault("guidance", {})
    g["discover"] = (
        "This is a DISCOVERY item. If the newest handoff row is the user's reply to the E9 questions: copy each answer into the discovery file it names as a known fact, then plan the goal into real items as the planning rules in "
        ".agents/workflows/00-discover.md step 3 say (recon or spec start, discovery file linked), list the new ids in the goal file, and set this item stage done, status done. "
        "If there is no reply yet, change nothing. Never ask a second round of questions: decide what is still open and mark it assumption: true.\n")
    g["recon"] = (
        "This is the RECON stage (.agents/workflows/00-recon.md). Write docs/recon/BL-###-recon.md with evidence for every claim, create or update an integration card for every outside service, run make integration-check, "
        "then add a handoff row to swarm-ba, set stage spec, owner swarm-ba, status ready. Do not write the requirement, the API contract or code in this stage.\n")
    patch = next((pl for pl in p["pipelines"] if pl["name"] == "patch"), None)
    if patch and "verify" in patch.get("guidance", {}):
        patch["guidance"]["verify"] = patch["guidance"]["verify"].rstrip("\n") + (
            " If the patch changes API behavior and docs/verification/ has a case file for the item it fixes, run make live-verify ITEM=<that item> and paste the summary line.\n")
    return json.dumps(p, indent=2, ensure_ascii=False) + "\n"


def backlog_template(base):
    out, n = re.subn(r"^stage: spec\s+#.*$", "stage: spec         # discover | recon | spec | mockup | api | build | verify | uat | userdocs | done", base, count=1, flags=re.M)
    if n != 1:
        sys.exit("docs/backlog/_template.md: stage line not found")
    out = out.replace("## Artifacts\n", "## Artifacts\n- Discovery: `docs/discovery/DISC-###.md`\n- Recon: `docs/recon/BL-###-recon.md` (when the item started at recon)\n- Live verification: `docs/verification/BL-###.json`, `docs/backlog/reports/BL-###-live.md`\n- Handoff: `docs/handoff/BL-###-handoff.md`\n", 1)
    return out


def build():
    files = {"preset.json": preset_json(read("presets", "software-engineering", "preset.json"))}
    agents_dir = os.path.join(HIVE, ".kiro", "agents")
    for f in sorted(os.listdir(agents_dir)):
        if not (f.startswith("swarm-") and f.endswith(".json")):
            continue
        name = f[:-5]
        if name not in ADD:
            sys.exit("%s is new in the base preset: add it to ADD in sync.py" % name)
        files["agents/%s" % f] = agent_json(name, read(".kiro", "agents", f))
        files["agents/prompts/%s.md" % name] = read(".kiro", "agents", "prompts", name + ".md").rstrip("\n") + ADD[name].rstrip("\n") + "\n"
        md = os.path.join(HIVE, ".agents", "agents", name, "agent.md")
        if os.path.exists(md):
            files["overlay/.agents/agents/%s/agent.md" % name] = agent_md(name, read(".agents", "agents", name, "agent.md"))
    files["overlay/docs/backlog/_template.md"] = backlog_template(read("docs", "backlog", "_template.md"))
    return files


def main():
    check = "--check" in sys.argv
    stale = []
    for rel, text in build().items():
        full = os.path.join(HERE, rel)
        cur = open(full, encoding="utf-8").read() if os.path.exists(full) else None
        if cur != text:
            stale.append(rel)
            if not check:
                write(rel, text)
    if check:
        for s in stale:
            print("stale: presets/%s/%s" % (NAME, s))
        sys.exit(1 if stale else 0)
    print("wrote %d file(s)" % len(stale) if stale else "up to date")


if __name__ == "__main__":
    main()
