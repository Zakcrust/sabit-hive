#!/usr/bin/env python3
"""Stands in for kiro-cli in tests. Plays each role by editing the backlog item
named in the task, then prints a stream-json run."""
import json, re, sys, os

args = sys.argv[1:]
if args[:1] == ["--version"]:
    print("kiro-cli 3.0.0 (fake)"); sys.exit(0)
if args[:2] == ["chat", "--help"]:
    print("Usage: kiro-cli chat [OPTIONS]\n      --output-format <FORMAT>\n      --trust-workspace"); sys.exit(0)
agent = args[args.index("--agent") + 1]
task = args[-1]
m = re.search(r"docs/backlog/BL-[^ ]+\.md", task)
mode = "work"
if "triaging" in task: mode = "route"
if "reviewing this item" in task: mode = "approve"
if "executing the user's reply" in task: mode = "execute"

def emit(o): print(json.dumps(o), flush=True)
def upd(**u): emit({"type": "sessionUpdate", "data": {"sessionId": "s", "update": u}})

def setfm(t, k, v):
    return re.sub(rf"^{k}:.*$", f"{k}: {v}", t, count=1, flags=re.M)

def handoff(t, frm, to, done, nxt):
    rows = [l for l in t.split("\n") if l.startswith("|")]
    # last row of the Handoff log table = last '|' line before '## Questions'
    head, tail = t.split("## Questions")
    lines = head.split("\n")
    idx = max(i for i, l in enumerate(lines) if l.startswith("|"))
    row = f"| 2025-01-01 | {frm} | {to} | {done} | {nxt} |"
    if re.fullmatch(r"\|[\s|]*\|", lines[idx]):
        lines[idx] = row
    else:
        lines.insert(idx + 1, row)
    return "\n".join(lines) + "## Questions" + tail

emit({"type": "runStarted", "data": {}})
if os.environ.get("FAKE_SCENARIO") == "limit":
    # What kiro-cli 3.x does when the account's monthly limit is used up: log chatter on stderr, the real
    # reason only as a displayError in the stream, then exit 1 without runFinished.
    sys.stderr.write("[ERROR] (node:1) ExperimentalWarning: SQLite is an experimental feature and might change at any time\n(Use `node --trace-warnings ...` to show where the warning was created)\n[INFO] fs.workflow.recipes.readDir.ok {\"system\":\"fs\"}\n")
    upd(sessionUpdate="session_info_update", _meta={"kiro": {"kind": "display_error", "displayError": {"message": "MCP server \"x\" failed to connect", "errorType": "mcp_connection_error"}}})
    upd(sessionUpdate="session_info_update", _meta={"kiro": {"kind": "display_error", "displayError": {"message": "You've reached your monthly usage limit. Please return next month to continue building.", "errorType": "UsageLimitReachedError"}}})
    sys.exit(1)
upd(sessionUpdate="agent_message_chunk", content={"type": "text", "text": f"{agent} {mode}"})

if m and os.path.exists(m.group(0)):
    p = m.group(0)
    t = open(p).read()
    fm = dict(re.findall(r"^(\w+):\s*([^#\n]*)", t.split("---")[1], flags=re.M))
    stage, status = fm["stage"].strip(), fm["status"].strip()
    scenario = os.environ.get("FAKE_SCENARIO", "happy")
    if scenario == "stuck":
        pass  # makes no change
    elif scenario == "escalate" and agent == "swarm-ba":
        t = setfm(t, "status", "escalated")
        t = setfm(t, "escalation", '"E2: needs the production API key"')
    elif mode == "execute":
        t = setfm(t, "owner", "swarm-po"); t = setfm(t, "status", "ready")
        t = handoff(t, "swarm-master", "swarm-po", "Executed the reply", "continue")
    elif mode == "approve":
        nxt = {"spec": ("api", "swarm-architect"), "uat": ("userdocs", "swarm-tech-writer"), "done": ("done", "swarm-po")}[stage]
        if stage == "done":
            t = setfm(t, "status", "done")
        else:
            t = setfm(t, "stage", nxt[0]); t = setfm(t, "owner", nxt[1]); t = setfm(t, "status", "ready")
        t = handoff(t, "swarm-po", nxt[1], "Approved", "go")
    elif agent == "swarm-ba":
        t = setfm(t, "status", "needs-review")
        t = handoff(t, "swarm-ba", "swarm-po", "REQ drafted", "approve it")
    elif agent == "swarm-architect":
        if scenario == "question" and "Is AC-2" not in t:
            t = t.replace("| | | | | | |", "| Q1 | swarm-architect | swarm-ba | Is AC-2 in scope? | | open |")
            t = setfm(t, "status", "blocked"); t = setfm(t, "owner", "swarm-ba")
        else:
            t = setfm(t, "stage", "verify"); t = setfm(t, "owner", "swarm-qa")
            t = handoff(t, "swarm-architect", "swarm-qa", "Contract merged", "verify")
    elif mode == "route":
        t = t.replace("| Q1 | swarm-architect | swarm-ba | Is AC-2 in scope? | | open |", "| Q1 | swarm-architect | swarm-ba | Is AC-2 in scope? | Yes | answered |")
        t = setfm(t, "status", "ready"); t = setfm(t, "owner", "swarm-architect")
    elif agent == "swarm-qa":
        t = setfm(t, "stage", "uat"); t = setfm(t, "status", "needs-review")
        t = handoff(t, "swarm-qa", "swarm-po", "PASS", "sign off UAT")
    elif agent == "swarm-tech-writer":
        t = setfm(t, "stage", "done"); t = setfm(t, "status", "needs-review")
        t = handoff(t, "swarm-tech-writer", "swarm-po", "Docs written", "review")
    open(p, "w").write(t)
elif mode != "approve" and agent == "swarm-po":
    # goal planning: create one item
    g = re.search(r"docs/backlog/goals/GOAL-[^ .]+\.md", task)
    if g and os.environ.get("FAKE_SCENARIO") != "nogoal":
        tpl = open("docs/backlog/_template.md").read()
        tpl = tpl.replace("id: BL-###", "id: BL-001").replace("title: Template. Copy this file to BL-###-slug.md", "title: Planned item")
        tpl = re.sub(r"^stage:.*$", "stage: spec", tpl, flags=re.M)
        tpl = re.sub(r"^owner:.*$", "owner: swarm-ba", tpl, flags=re.M)
        open("docs/backlog/BL-001-planned.md", "w").write(tpl)
        gt = open(g.group(0)).read().replace("status: new", "status: planned")
        open(g.group(0), "w").write(gt)

upd(sessionUpdate="tool_call", toolCallId="t", title="did a thing", kind="other", rawInput={})
upd(sessionUpdate="tool_call_update", toolCallId="t", status="completed", title="did a thing", content=[])
emit({"type": "metadata", "data": {"meteringUsage": [{"value": 0.5}]}})
emit({"type": "runFinished", "data": {"status": "success", "finalText": "ok"}})
