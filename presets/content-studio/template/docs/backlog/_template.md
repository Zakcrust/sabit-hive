---
id: BL-###
title: Template. Copy this file to BL-###-slug.md
req: TBD            # not used by this preset
size: M             # S | M | L. Larger than L: split before starting
kind: video         # video | report | revise
stage: research     # research | script | storyboard | build | analysis | review | done
owner: swarm-editor # the agent role that acts next
status: ready       # ready | in-progress | blocked | needs-review | escalated | done
escalation: ""      # with status escalated: "E<n>: the one decision the user must make"
blocked_by: []      # BL-### ids
---

## Goal
One or two sentences from the editor. What the user gets, in the user's words.

## Artifacts
Links only. Each agent adds its own line when it finishes.
- Brief: `docs/briefs/BL-###-brief.md`
- Research: `docs/research/BL-###-research.md`
- Analysis: `docs/analysis/BL-###-analysis.md`
- Script: `docs/scripts/BL-###-script.md`
- Storyboard: `docs/storyboards/BL-###-storyboard.md`
- Video: `video/out/BL-###.mp4`
- Render report: `docs/backlog/reports/BL-###-render.md`
- Review report: `docs/backlog/reports/BL-###-review.md`

## Handoff log
Append only. One row per handoff. The next agent starts from the last row.

| Date | From | To | Done | Next agent must know |
|---|---|---|---|---|
| | | | | |

## Questions
Agents do not talk during a run. Ask here, set `status: blocked`, and stop. The editor answers or routes each open question, writes the answer in the row, sets the State to `answered`, and hands the item back. Number rows Q1, Q2, ... State is `open` or `answered`.

| # | From | To | Question | Answer | State |
|---|---|---|---|---|---|
| | | | | | |

## Escalation
Normally empty. Only for urgent cases E1-E7 in `.agents/docs/content-workflow.md`. Set `status: escalated` and fill `escalation:` with the reason code and the one decision the user must make.
