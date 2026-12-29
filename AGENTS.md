# AGENTS.md

Template for Go (backend) + SvelteKit (frontend) projects, built spec-first. Run `make init NAME=<app>` after copying to replace the `<PROJECT>` and `example.com/app` placeholders. Detail lives in `.agents/docs/` and `.agents/workflows/`. Read those only when the task needs them.

## Hard constraints (read first)

These are defaults. The user may change any of them; never work around one silently. See `extending.md` for approved escape hatches.

1. **Spec before code.** No feature code without a requirement in `docs/requirements/` (ID `REQ-###`). Run `01-spec` first.
2. **Contract first.** `docs/api/openapi.yaml` is the source of truth for HTTP. Change the spec first, then the code. Never hand-edit `frontend/src/lib/api/schema.d.ts`.
3. **Schema only through migrations.** DDL changes go in `backend/db/migrations/`. Update `docs/database/erd.md` and `data-dictionary.md` in the same change.
4. **UI follows mockups.** Every screen implemented cites a mockup ID (`MK-###`) from `docs/design/mockups/`. No mockup means run the `mockup` workflow first (or the user waives it in the requirement). Never invent layout.
5. **Anti-slop applies to all UI and copy.** Load `.agents/skills/antislop` + `antislop-ui` + `antislop-extended-ux` before UI work. Every visible string needs a reason; default is no explanatory text. Run the Delivery Gate and the extended-ux supplement and put both PASS/FAIL reports and the copy inventory in the PR.
6. **Layer direction is one-way.** Backend: `handler → service → repository`. Frontend: `routes → features → shared`. See `architecture.md`.
7. **Never invent** endpoints, env vars, commands, columns or colors. Unknown means `TBD-critical|important|optional` in the doc and a question to the user.
8. **Secrets** are env var names only (`.env.example`). Never commit values. Every env var the app reads goes in `.env.example` and, if production needs it, in `.env.prod.example` too: the Production view builds its form from the second one, and a variable missing there shows up only as a crash after release.
9. **Tests ship with code.** Bug fix means a failing test first.
10. **Don't claim done** until `make verify` output is pasted as evidence.
11. **Hard-to-reverse choices** (stack, schema shape, auth model) get an ADR in `docs/adr/` after the user agrees.
12. **Ask before** destructive actions (drop tables, force push, delete files you didn't create).

## Autonomy mode (default for the agent swarm)

When the team runs under `tools/swarm` (`swarm.config.json` `"autonomy": "full"`), the user is not asked for approvals. Rules 1-12 stay in force except where they say "ask the user" or "after the user agrees": there, an approval becomes `status: needs-review` for `swarm-po`, and a question becomes an expert decision recorded in `docs/decisions/`. Escalate to the user only for the urgent cases E1-E7 in `.agents/docs/autonomy.md`. This replaces the "Starting a real project" interview with a product-direction record written by `swarm-po`. Without the swarm (a person using one agent), the rules read as written.

## Quick start

```bash
make setup        # install deps, tools, git hooks
make db-up        # postgres via docker compose
make migrate-up   # apply migrations
make dev          # api :8080 + web :5173
make docs-serve   # Stoplight Elements at :8081 (docs/api)
make verify       # lint + test + spec/doc drift + trace-check (the DoD gate). STRICT=1: a skipped DDL check fails
make trace-check  # REQ <-> mockup <-> operationId <-> test links
make backlog      # backlog items by stage, owner, status
make hive        # run the agent team + web monitor on http://127.0.0.1:7777
```

Other targets: `make prod-build|prod-migrate|prod-up` (UAT/prod under pm2) and `make prod-launch` (Cloudflare DNS, nginx, certbot TLS; see `deployment.md`), `make gen` (sqlc + TS API types), `make db-ddl` (dump schema to `docs/database/schema.sql`), `make mockups-index`. See `Makefile`.

## Workflows (`.agents/workflows/`)

| File | Run when |
|---|---|
| `mockup.md` | Separate flow. A screen or flow has no approved mockup. Output goes to `docs/design/mockups/`. |
| `01-spec.md` | New feature or change. Writes `REQ-###` with mockup references. |
| `02-backend.md` | Spec approved. ERD, DDL, diagrams, OpenAPI, then Go code. |
| `03-frontend.md` | OpenAPI + mockups exist. Svelte implementation. |
| `04-verify.md` | Before any "done" claim or PR. |
| `05-user-docs.md` | After the user signs off UAT. End-user handbook, tutorials, FAQ, release notes in `docs/user/`. |

Order: `mockup` (if needed) → `01-spec` → `02-backend` → `03-frontend` → `04-verify` → UAT (user) → `05-user-docs`. Backend and frontend may run in parallel once `openapi.yaml` is merged.

## Topic docs (`.agents/docs/`)

| Doc | Read when |
|---|---|
| `stack.md` | Choosing/adding a dependency, tool versions, commands |
| `architecture.md` | Placing code, creating a module, crossing layers |
| `backend.md` | Writing Go: errors, context, transactions, sqlc, testing |
| `frontend.md` | Writing Svelte: runes, state, services, components, testing |
| `docs-standards.md` | ERD, DDL, diagrams, OpenAPI, ADR, requirement formats |
| `workflow.md` | Branching, commits, PR template, definition of done |
| `deployment.md` | Building, migrating and running the API and web app under pm2 on UAT/production |
| `swarm.md` | Running the agent team (`.agents/agents/`, `.kiro/agents/`): roles, backlog items, scheduler, web monitor |
| `projects.md` | Many projects from one monitor: where they live, shared Postgres, ports, sessions |
| `presets.md` | Adding or changing a preset (kind of project: pipelines, roles, template), or creating a project of another kind |
| `autonomy.md` | The user is not available: who approves, what is escalated (E1-E7), decision records |
| `extending.md` | A rule does not fit, or the need is not covered (realtime, jobs, uploads, multi-tenant, other DB) |

## Skills (`.agents/skills/`)

`antislop` (core filter, always with UI/copy work), `antislop-ui`, `antislop-human` (a11y), `antislop-layoutmobile` (responsive), `antislop-copywriting` (tone of prose), `antislop-code` (comment hygiene), `antislop-pixel` (measure a reference into HTML/CSS). Vendored from github.com/miqdadbadjuber/anti-slop (MIT, license in `.agents/skills/ANTISLOP-LICENSE`). Update with `make skills-update`.

`antislop-extended-ux` is local to this template, not vendored. It limits how much text and redundant UI a screen carries (over-explaining, restated headings, padded empty/error states) with word budgets and a copy inventory. `make skills-update` does not touch it.

UI direction comes from `DESIGN.md`. antislop filters, it does not choose a style.

## Starting a real project

This repo is a template. `DESIGN.md` is empty (`STATUS: TEMPLATE`) and no mockups exist on purpose. When the user starts an actual project, before any UI work: run `make init`, then the `mockup` workflow step 1 to interview the user (product, audience, tone, references, brand constraints) and fill `DESIGN.md`. Then keep, adapt or delete the starter `REQ-001` (auth) and `docs/design/mockups/_briefs/auth.md`. Do not pick a style yourself.

## Definition of done

- [ ] `make verify STRICT=1` passes, output pasted
- [ ] Requirement, mockup ID, OpenAPI operation and test trace to each other
- [ ] ERD, data dictionary and DDL match migrations (no drift)
- [ ] Swagger renders in Stoplight Elements without errors
- [ ] UI matches its mockup at mobile and desktop widths; antislop Delivery Gate = PASS; `antislop-extended-ux` = PASS with copy inventory
- [ ] ADR written for any hard-to-reverse decision
- [ ] After UAT: user docs in `docs/user/` cover every implemented REQ
