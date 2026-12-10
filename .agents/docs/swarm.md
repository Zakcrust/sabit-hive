# Sabit Hive (the agent swarm)

Nine agents (`.agents/agents/*/agent.md` for Antigravity `agy`, and `.kiro/agents/*.json` for Kiro `kiro-cli`), one per role, run by a small scheduler (`tools/swarm`) that also serves a web monitor and an optional Telegram bot. The scheduler is plain Go with no model calls: it reads the backlog, starts the agent that owns the next step as its own `agy -p` or `kiro-cli chat` process (configured via `SWARM_RUNNER=auto|agy|kiro` or `--runner`), and records everything that happens. The user gives goals and answers urgent escalations (via web monitor or Telegram). Nothing else needs them. See `autonomy.md`.

## Projects

The scheduler runs many projects, each in `<projectsDir>/<name>` with its own backlog, scheduler, events and ports. Everything below happens per project. See `projects.md`.

## Roles

| Agent | Owns (writes only here) | Workflow |
|---|---|---|
| `swarm-po` | `docs/backlog/**`, `docs/decisions/**`, `CONTEXT.md`. Approves stages for the user: may flip the `status` line of a REQ, ADR or mockup `notes.md` it reviewed. Writes no code. | `workflow.md`, `autonomy.md` |
| `swarm-ba` | `docs/requirements/**`, `CONTEXT.md` | `01-spec` |
| `swarm-ux` | `DESIGN.md`, `docs/design/**`, `frontend/src/lib/shared/ui/tokens.css` | `mockup` |
| `swarm-architect` | `docs/api/**`, `docs/database/**`, `docs/diagrams/**`, `docs/adr/**`, `backend/db/migrations/**` | `02-backend` steps 1-6 |
| `swarm-backend` | `backend/**` except migrations | `02-backend` steps 7-11 |
| `swarm-frontend` | `frontend/**` except `schema.d.ts` | `03-frontend` |
| `swarm-qa` | `docs/backlog/reports/**`, test files. Never fixes product code. | `04-verify` |
| `swarm-tech-writer` | `docs/user/**` | `05-user-docs` |
| `swarm-master` | Full shell and file access, used only for what the user's newest reply authorises. Runs only when the newest handoff row is the user's reply (an item handed to it by another agent goes to `swarm-po`, which escalates for a yes). A destructive step (force-push, `rm -rf`, dropping data, `sudo`) needs the reply to name it. Writes no product code unless the reply says to. | `autonomy.md` |

Every agent also edits its own backlog item. Writes outside the table are denied by the agent's permission rules.

## Backlog item lifecycle

`docs/backlog/BL-###-slug.md` (from `_template.md`) is the only channel between agents. Three fields drive the scheduler:

- `stage`: `spec` → `mockup` → `api` → `build` → `verify` → `uat` → `userdocs` → `done`
- `owner`: the agent that acts next
- `status`: `ready` (owner acts), `in-progress`, `blocked` (open question, PO routes it), `needs-review` (PO approves for the user), `escalated` (waits for the user), `done`

```
spec ─ba─▶ review ─po─▶ mockup ─ux─▶ review ─po─▶ api ─architect─▶ build ─backend─▶ ─frontend─▶
verify ─qa─▶ uat review ─po─▶ userdocs ─tech-writer─▶ review ─po─▶ done
```

`mockup` is skipped when the REQ waives mockups. `verify` failing sends the item back to the stage that owns the cause.

## Goal modes

These are the pipelines of the `software-engineering` preset (`presets/software-engineering/preset.json`; see `presets.md`). A goal has a `mode` (front matter of `docs/backlog/goals/GOAL-*.md`). Pick it in the **New goal** dialog, or in Telegram with `/goal patch <text>` or `/goal spec <text>` (plain text is `spec`). A goal without a mode is `spec`.

| Mode | Use for | What happens |
|---|---|---|
| `spec` (default) | Features and anything that changes a contract | `swarm-po` plans items that run the full lifecycle above. |
| `patch` | A bug fix or small tweak, such as moving a button | The scheduler writes one item (`kind: patch`, size S, stage `build`) with no agent run. It goes `build` ─developer─▶ `verify` ─qa─▶ `done`. |

Patch rules:
- The developer is `swarm-frontend` unless the goal text mentions more backend words (api, endpoint, sql, migration...) than frontend words; `swarm-backend` then.
- No REQ, mockup, ADR, UAT or user docs. The item cites the existing REQ, `MK-###` and `operationId` it touches. A bug fix still gets a failing test first, and a UI change still runs the antislop gates.
- `swarm-qa` still runs `make verify STRICT=1` itself and closes the item. There is no PO approval step.
- A patch must not change `openapi.yaml`, add a migration, change auth, or add a screen or endpoint. If it needs to, the developer sets `status: blocked` with a question starting `needs spec mode:`, and the PO promotes the item to `kind: spec` at stage `spec` for `swarm-ba`.
- `validate.go` accepts only the stages `build`, `verify`, `done` for a patch item. The monitor shows a `patch` tag and a three-step track.

## What the scheduler does each tick

1. `ready` or `in-progress`: start the `owner` agent.
2. `blocked`: start `swarm-po` to answer or route the open questions.
3. `needs-review`: start `swarm-po` to approve or reject. (In `gated` mode: escalate instead.)
4. `escalated`: wait. It stays until the user replies in the monitor. The reply goes to `swarm-master` (owner), which runs in `execute` mode, carries out the reply, and hands the item to `swarm-po`.
5. After each run it compares the item with its state before. New handoff rows, questions and answers become interaction events. Three runs in a row with no change or a failure escalate as E5.
6. A new `spec` goal (from the monitor) is planned by `swarm-po` into backlog items. A `patch` goal becomes one item directly, without a run.

Settings are in `swarm.config.json`: `autonomy` (`full` or `gated`), `maxAttempts`, `parallel`, `maxCredits` (0 = no cap; the swarm pauses with E6 when reached), `maxCreditsPerDay`, `maxRunsPerStage`, `pollSeconds`, `runTimeoutMinutes`.

## Checkpoint commits and media

- After every run that changed files, the scheduler commits the project's working tree itself (`autoCommit`, default on), so the agents' work is in git without anyone asking for it. The subject names the item, stage, agent, mode and run (`BL-025 build: frontend work (r0142)`); the body is the first line of the agent's final message. Author `Sabit Hive`. It uses `--no-verify`: checking is QA's job, a checkpoint must not be blocked by a lint hook. It never pushes. It skips while a merge, rebase or cherry-pick is in progress and reports a failure in the feed instead of failing the run. With `parallel` above 1 a checkpoint can hold another run's half-done edits; the next checkpoint completes them.
- Screenshots and other media stay out of git. The folders are the preset's `media` list (software-engineering: `docs/design/screenshots`, `docs/user/assets`, media under `docs/backlog/reports`; content-studio: `video/out` and report media), ignored by the template's `.gitignore`.
- `docs/media-index.md` is tracked and rewritten at every checkpoint: every media file, one path per line, grouped by folder. Agents find evidence with `grep BL-024 docs/media-index.md` or `ls`, which works even with search tools that skip git-ignored files. Every agent prompt says so.

## Budgets and models

- **Daily cap** (`maxCreditsPerDay`, default 1000, per project, 0 = off): once the runs that finished today (local date) spent that much, the project pauses with E6, which sends the email. It resumes by itself the next day. Pressing Resume lets it run for the rest of today. Today's total is rebuilt from `.swarm/events.jsonl` on restart. The header shows `today 123.4 of 1000 credits`.
- **Runs per stage** (`maxRunsPerStage`, default 15, 0 = off): an item escalates as E5 after that many runs at one stage, even if every run changed the file (the no-progress check only catches runs that change nothing). The user's reply resets the count.
- **Models** (Kiro runner only): the preset's `models` table picks `--model` per run. Both presets send routing (`route`), front-matter repair (`repair`) and goal planning (`goal`) to `claude-haiku-5.5` and everything else to `auto`, Kiro's default. When a cheap run fails or changes nothing, the next attempt on the same work uses the next tier up, so a weak model costs a retry, not a worse result. The Tasks list has a Model column. See `presets.md`.
- **Ponytail** (github.com/DietrichGebert/ponytail, MIT): `swarm-backend`, `swarm-frontend` and the content preset's `swarm-producer` carry its rules for writing the least code that works, as a section of their prompts. `AGENTS.md` wins where they differ (every acceptance criterion still gets its test). The vendored copy and licence are in `.agents/skills/ponytail/`.

## Monitor

The monitor is branded Sabit Hive. Identifiers keep the `swarm` name: agent ids, `tools/swarm/`, `swarm.config.json`, `.swarm/`.

```bash
make hive            # agents + monitor at http://127.0.0.1:7777 (+ Telegram bot if configured)
make hive-monitor    # monitor only, starts no agents and no Telegram bot
```

If `agy` or `kiro-cli` is not on `$PATH`, set `SWARM_AGY_BIN` or `SWARM_KIRO_BIN` in `.env` (and optionally `SWARM_RUNNER=auto|agy|kiro`, or `--runner`). Custom agent definitions in `.agents/agents/*/agent.md` (for `agy`) must declare `tools:` (`read_file`, `write_file`, `edit_file`, `run_command`) in YAML frontmatter, while `.kiro/agents/*.json` configures `kiro-cli`. For `swarm-ux` FigCraft MCP integration (`figcraft-cli` + `FigCraft.app`), see `figcraft.md`.

- **Agents:** who is running what, and the last thing they said.
- **Feed:** three lists of the live event log. *Events* are messages (rendered as Markdown), handoffs, questions, answers, run starts and ends; *Tasks* is one row per run with agent, item, mode, status, time taken, tool count and credits; *Tool calls* is one row per call with its input and output. All three share a search box (every word must match, in any order), the agent, item and run filters, and a Newest or Oldest first button. In Tasks and Tool calls every column header sorts. A toast appears when a task starts while the page is open; the Toasts switch in the header mutes it.
- **Board:** backlog items by stage, with handoffs and questions.
- **Interactions:** a map of who handed to, asked or answered whom, with the router in the middle, and the same facts as a searchable, sortable list. Click an agent (or focus it and press Enter) to narrow the list to it.
- **Decisions:** records in `docs/decisions/`, with assumptions flagged.
- **Escalations:** a red banner with a reply box. **New goal** and **Pause** are in the header.

Design direction and the antislop report are in `tools/swarm/DESIGN.md` and `tools/swarm/ANTISLOP-REPORT.md`.

Security: it listens on loopback only. To expose it, set `SWARM_TOKEN` and `--addr 0.0.0.0:7777` (the server refuses a non-loopback address without a token), and put TLS in front. Every write needs an `X-Swarm` header and the Host header is checked on loopback. Agent output is shown as text only. Events are stored in `.swarm/events.jsonl` (not committed).

## Telegram bot

The Telegram adapter (`tools/swarm/telegram.go`) runs in-process as a goroutine inside `make hive` (not standalone, and disabled under `make hive-monitor`). It uses `net/http` long-polling and connects directly to `Manager` and each project's event `Hub`.

Required `.env` variables:
- `TELEGRAM_BOT_TOKEN`: bot token from `@BotFather`.
- `TELEGRAM_ALLOWED_CHAT_IDS`: comma-separated allowed chat IDs (required for safety; supergroups use the `-100...` prefix).

For groups, disable Group Privacy in `@BotFather` (`/setprivacy` → `Disable`) or make the bot an admin so plain-text messages can create goals without `/goal`. Commands: `/projects`, `/use`, `/newproject`, `/settopic`, `/topicinfo`, `/goal`, `/status`, `/reply`, `/retry`, `/pause`, `/resume`. Project deletion is currently available only in the web monitor (`Manager.Delete`).

## Email notifications

The hive emails you when a project needs a decision: an item goes `escalated` (E1-E5, E8, and an unplannable goal), or a project pauses with an E-code (E6 credit cap, E7 failed setup). Nothing else is mailed.

Settings are environment variables, names in `.env.example`: `SWARM_SMTP_HOST`, `SWARM_SMTP_PORT`, `SWARM_SMTP_USER`, `SWARM_SMTP_PASS`, `SWARM_SMTP_FROM`, `SWARM_EMAIL_TO` (comma-separated), `SWARM_SMTP_SECURITY` (`starttls`, `tls` or `none`; default follows the port: 587 STARTTLS, 465 TLS, 25 none) and `SWARM_PUBLIC_URL` (the monitor link in the mail). For the background service, put them in `~/.config/sabit-hive/env`. Without host, from and recipient, email stays off; a half configuration is logged and ignored.

- **Test:** `cd tools/swarm && go run . --email-test` sends a sample escalation and prints the result.
- **STARTTLS is never optional.** With `starttls` the send fails if the server does not offer it. `none` sends in plaintext and credentials with it only to localhost.
- **Duplicates:** the same project, item and reason is sent once per 15 minutes. A failed send is retried twice, then logged (`email: not sent for ...`) and tried again on the next identical event.
- **Templates:** `tools/swarm/emailtmpl/` holds `escalation` and `paused`, each as `.subject.tmpl`, `.txt.tmpl` and `.html.tmpl`. Every mail has a text and an HTML part. Set `SWARM_EMAIL_TEMPLATES_DIR` to a folder and any file with the same name there replaces the built-in one; a template that fails to parse is an error, not a silent fallback. Fields: `Subject Kind Project Item Title Stage Pipeline Owner Code Summary Reason LastHandoff Link Time`. The HTML template escapes agent text.

## Handoff protocol

1. Start: read the backlog item, its last handoff row, and the artifacts it links. Nothing else is guaranteed to be in context.
2. Work inside your table row.
3. Finish: append one handoff row, link artifacts, set `stage`, `owner`, `status`.
4. Need another role: add a `Questions` row, set `status: blocked`, stop.
5. Need the user (E1-E7 only): `status: escalated` with the reason code.

## Verification

- `swarm-qa` runs `make verify STRICT=1` itself. A developer's pasted output is not accepted.
- `make trace-check` fails when a requirement is not linked to its mockups, `operationId`s and tests. Each link is checked once the work that makes it is done: mockups from stage `api`, operations from `build`, tests from `verify`, taken from the furthest backlog item whose `req:` names the requirement. So an approved requirement for an item still in spec or build does not fail QA's gate on another item, and nobody needs to set it back to `draft`. An `implemented` requirement, or one no item names, gets every check. A `NOTE` line lists the requirements with checks still waiting.
- `make backlog` lists items. `make hive-test` tests the scheduler against fake `agy` and `kiro-cli` runners and uses no credits.

## Limits

- Runs are sequential by default (`parallel: 1`). With `parallel > 1` different items run at once in the same working tree; concurrent git operations can collide, so use it only for items that touch different areas.
- Agents have no memory between runs. The backlog item is the memory.
- Each run spends credits. Set `maxCredits` for unattended runs.
- Autonomy removes the user's approvals, not the checks: the PO reviews the artifacts and QA verifies independently. Review `docs/decisions/` for assumptions the team made.

## Document checks
Every scheduler tick validates `docs/backlog/BL-*.md` and `docs/decisions/DEC-*.md`.
- A backlog file needs a closed `---` front matter block with `id` (starts with the file's `BL-###`), `stage` (one of the eight), `status` (`ready`, `in-progress`, `blocked`, `needs-review`, `escalated`, `done`) and `owner` (unless done); `escalated` needs `escalation`. A decision needs `id`, `title`, `by`, `date`.
- An invalid file is never routed. The monitor shows it as an alert with the reasons, and `swarm-po` gets a `repair` run limited to the front matter, at most twice per file. After that the alert stays until someone fixes the file.
- Attachments to an item (for example `BL-008-frontend-report.md`) are backlog files too: give them `id: BL-###-report`, `stage: done`, `owner: swarm-po`, `status: done`.

## Design research and mockup review
- `swarm-ux` writes `docs/design/research/design-research.md` before any mockup (`.agents/workflows/design-research.md`): product direction, audience, brand, references, taste and feel, theme options, decision, principles, assumptions. It uses `web_search` and `web_fetch` and cites sources.
- When a mockup batch reaches `status: needs-review` at stage `mockup`, the scheduler first checks that file for every required section, at least 3000 characters, and at least one URL. If it fails, the item goes back to `swarm-ux` with a handoff row saying what is missing.
- If it passes, the scheduler escalates the batch as E8 in every autonomy mode (`mockupReview`, default true). The reply goes to `swarm-po`: approval flips the mockups to approved and advances the stage; changes go to `swarm-ux` in the handoff row. No `api` or `build` work starts before then.

## Dependencies
`blocked_by: [BL-###]` is enforced from the `mockup` stage on: the item waits until each blocker is `done` or has left the `mockup` stage (its mockups were approved). Spec work is never held, and a blocker that does not exist holds nothing back.
