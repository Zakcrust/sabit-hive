---
id: BL-###
title: Template. Copy this file to BL-###-slug.md
req: TBD            # REQ-### once the BA has written it
size: M             # S | M | L. Larger than L: split before starting
kind: spec          # spec | patch. patch: short path build, verify, done (small fixes and tweaks)
stage: spec         # spec | mockup | api | build | verify | uat | userdocs | done
owner: swarm-po     # the agent role that acts next
status: ready       # ready | in-progress | blocked | needs-review | escalated | done
escalation: ""      # with status escalated: "E<n>: the one decision the user must make"
blocked_by: []      # BL-### ids
---

## Goal
One or two sentences from the PO. What the user gets, in the user's words.

## Artifacts
Links only. Each agent adds its own line when it finishes.
- Requirement: `docs/requirements/REQ-###-slug.md`
- Mockups: `MK-###`
- Operations: `operationId`
- Migration: `backend/db/migrations/...`
- Verify report: `docs/backlog/reports/BL-###-verify.md`
- User docs: `docs/user/...`

## Handoff log
Append only. One row per handoff. The next agent starts from the last row.

| Date | From | To | Done | Next agent must know |
|---|---|---|---|---|
| | | | | |

## Questions
Agents do not talk during a run. Ask here, set `status: blocked`, and stop. The PO answers or routes each open question, writes the answer in the row, sets the State to `answered`, and hands the item back. Number rows Q1, Q2, ... State is `open` or `answered`.

| # | From | To | Question | Answer | State |
|---|---|---|---|---|---|
| | | | | | |

## Escalation
Normally empty. Only for urgent cases E1-E7 in `.agents/docs/autonomy.md`. Set `status: escalated` and fill `escalation:` with the reason code and the one decision the user must make. Everything else is decided by the owning role or the PO and recorded in `docs/decisions/`.
