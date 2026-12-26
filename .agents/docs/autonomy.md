# Autonomy

The team works without the user by default (`swarm.config.json`: `"autonomy": "full"`). Each role decides inside its expertise. The user gives goals and answers urgent escalations. Everything else is decided, recorded, and reversible.

## What changes in `full` mode

Wherever a workflow or `AGENTS.md` says "ask the user", "wait for approval", or "user approves", do this instead:

| Was | Now |
|---|---|
| User approves the requirement, mockups, ADR, UAT | The author sets `status: needs-review`. `swarm-po` reviews as the user's stand-in and approves or sends it back. |
| DESIGN.md interview | `swarm-po` writes the answers from the goal into `docs/decisions/` (audience, tone, constraints; guesses marked `assumption: true`). `swarm-ux` works from that and `DESIGN.md` is filled from it. |
| Questions to the user | The owning expert decides. Cross-role questions go in the item's `Questions` table; the PO routes them. |
| ADR "after the user agrees" | The architect drafts, the PO approves, both named in the ADR. Keep the ADR rules otherwise. |
| User reviews user docs | `swarm-po` reviews against the requirements and the QA report. |

Nothing technical is relaxed: spec first, contract first, migrations only, mockups before UI, antislop gates, tests with code, `make verify STRICT=1` by `swarm-qa`.

## Rules for the PO as stand-in

- Review against the goal and the acceptance criteria, not against the author's summary. Open the artifacts.
- Never approve work that `swarm-po` produced. Send it to the role that can judge it (the BA for scope, the architect for design, QA for evidence).
- Approve with a row in the handoff log naming what was checked. Reject with specific reasons and the owner to fix it.
- A guess is allowed. A silent guess is not: write a decision record (`docs/decisions/_template.md`) with `assumption: true`. The monitor lists these so the user can audit them later.

## Escalate to the user only for these

Set `status: escalated` and `escalation: "E<n>: the one decision needed, with your recommended answer"`. Then stop. The runner shows it in the monitor and waits.

| Code | Case |
|---|---|
| E1 | An irreversible or production-affecting action: deploy to production, run a migration against real data, delete data, force-push, publish, send external messages. |
| E2 | Something agents cannot get: credentials, API keys, accounts, paid services, third-party approval. |
| E3 | Legal, compliance, security, or privacy exposure the docs do not settle (personal data, payments, licensing, weakening auth). |
| E4 | A business fact that cannot be inferred and is costly to get wrong: pricing, money movement, contract terms, a commitment to a third party. |
| E5 | Same item, three runs in a row without progress. Raised by the runner. |
| E6 | The credit budget is reached, or the agent CLI reports that the account's usage limit is used up. Raised by the runner, which pauses (every project, for the usage limit). |
| E7 | The environment is broken: toolchain, Docker, database, network, or changes in the repo nobody on the team made. |
| E8 | Mockup review. Every finished mockup batch waits for the user before the item leaves the `mockup` stage, in every autonomy mode. Raised by the scheduler (`mockupReview` in `swarm.config.json`, default on). The reply is an approval or a list of changes. |

Anything else is not urgent. Pick the expert answer, record it, continue. Do not escalate for taste, naming, scope trims inside a goal, library choices inside the stack, or because a decision feels weighty. The one standing exception is E8: the user sees every finished mockup batch.

## Reaching the user

The monitor shows an escalation as a card in the **Needs you** lane of the Board, with a reply box. A reply is written to the item's handoff log as the user's answer, with the escalation it answers in the row summary. `swarm-master` carries it out with full shell and file access, so no command is refused for being unlisted: it runs what the reply authorises (a deploy, a migration, a database restart, a force-push the reply names), writes a credential only to the git-ignored `.env*` files, records the result, and hands the item to `swarm-po`, which continues the item. The access is bounded by the reply, not by a command list. The scheduler starts `swarm-master` only when the newest handoff row is the user's reply; an item another agent hands to it goes to `swarm-po`, which escalates when the step needs a yes. A destructive step must be named in the reply ("force push", "drop the database"); a general "approved" does not cover it, and `swarm-master` asks again. A reply that is only a decision changes nothing and passes straight through. If the reply is ambiguous or does not match the escalation, `swarm-master` escalates again instead of acting. Without `.kiro/agents/swarm-master.json`, replies go to `swarm-po` directly. An E8 reply always goes to `swarm-po`: approval advances the stage, a list of changes sends the item back to `swarm-ux`. The user can also add goals there, pause the swarm, and read `docs/decisions/`.

## Changing the mode

`"autonomy": "gated"` makes every `needs-review` also wait for the user. Use it for a first run, or for work where you want to approve each stage.
