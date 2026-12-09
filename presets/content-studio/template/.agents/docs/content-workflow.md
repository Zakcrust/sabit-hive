# Content workflow

The team works without the user by default. Each role decides inside its expertise. The user gives goals and answers urgent escalations. Everything else is decided, recorded and reversible.

## Roles

| Agent | Does | Writes only |
|---|---|---|
| `swarm-editor` | Plans goals into items and briefs, routes questions, approves finished pieces for the user | `docs/backlog/**`, `docs/briefs/**`, `docs/decisions/**` |
| `swarm-researcher` | Sourced research that answers the brief | `docs/research/**` |
| `swarm-analyst` | Market analysis from the research | `docs/analysis/**` |
| `swarm-writer` | Script, then storyboard | `docs/scripts/**`, `docs/storyboards/**` |
| `swarm-producer` | Builds and renders the Remotion project | `video/src/**`, `video/public/**`, render reports |
| `swarm-reviewer` | Independent check; fixes nothing | `docs/backlog/reports/**` |

Every role also edits its own backlog item. Writes outside the table are denied by the agent's permission rules.

## Item lifecycle

`docs/backlog/BL-###-slug.md` (from `_template.md`) is the only channel between agents. Three fields drive the scheduler:
- `kind`: `video`, `report` or `revise` (the pipeline)
- `stage`: where the item is in its pipeline
- `owner`: the agent that acts next
- `status`: `ready` (owner acts), `in-progress`, `blocked` (open question, the editor routes it), `needs-review` (the editor approves), `escalated` (waits for the user), `done`

```
video : research ─▶ script ─▶ storyboard ─▶ build ─▶ review ─editor─▶ done
report: research ─▶ analysis ─▶ review ─editor─▶ done
revise: build ─▶ review ─▶ done
```

A failed review returns the item to the stage that owns the cause. `revise` skips the editor: a reviewer PASS sets `stage: done`.

## Handoff protocol

1. Start: read the item, its last handoff row, the brief and the artifacts it links.
2. Work inside your table row.
3. Finish: append one handoff row, link artifacts, set `stage`, `owner`, `status`.
4. Need another role: add a `Questions` row, set `status: blocked`, stop.
5. Need the user (E1-E7 only): `status: escalated` with the reason code.

## Escalate to the user only for these

Set `status: escalated` and `escalation: "E<n>: the one decision needed, with your recommended answer"`, then stop.

| Code | Case |
|---|---|
| E1 | Anything that leaves the project: publish, post, upload, send, or spend money. |
| E2 | Something agents cannot get: credentials, accounts, paid assets or services, third-party permission. |
| E3 | Legal, license or reputational exposure the docs do not settle: copyright, a real person's likeness or words, claims about named companies, the Remotion license if the team may exceed three people. |
| E4 | A business fact that cannot be inferred and is costly to get wrong: pricing, a commitment to a third party. |
| E5 | Same item, three runs in a row without progress. Raised by the runner. |
| E6 | The credit budget is reached. Raised by the runner. |
| E7 | The environment is broken: Node, Chromium, network, or changes nobody on the team made. |

Anything else is not urgent. Pick the expert answer, record it in `docs/decisions/`, continue. A guess is allowed; a silent guess is not: write a decision with `assumption: true`.

## Reaching the user

The monitor shows escalations with a reply box. The reply is written to the item's handoff log and goes to `swarm-editor`, which continues the item. With `"autonomy": "gated"` in `swarm.config.json`, every `needs-review` waits for the user too. Use it when you want to approve each finished piece yourself.
