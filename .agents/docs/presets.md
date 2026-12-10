# Presets

A preset is a kind of work the hive can run. It decides what a project is made from, which agents it has, the stages an item moves through, and what is held for the user. The scheduler has no stage or role names of its own: it reads them from the project's preset.

Presets live in `presets/<name>/preset.json`. Two exist:
- `software-engineering`: everything this repository was before presets existed (the Go + SvelteKit template at the repository root, the `swarm-*` agents in `.kiro/agents`, the spec-first lifecycle).
- `content-studio`: sourced research, market analysis and video made with Remotion. See below.

New kinds of work are a new folder in `presets/`.

## preset.json

| Field | Meaning |
|---|---|
| `name`, `title`, `description` | `name` must equal the folder name. |
| `template` | Folder copied into a new project, relative to the hive. `.` is the hive itself, with the hive-only folders (`tools`, `infra`, `presets`, ...) left out. Any other folder is copied whole, except `.git` and `node_modules`. |
| `kiroAgents` | Folder linked as the project's `.kiro/agents`, relative to the hive. |
| `database` | `true`: the project gets a database and role in the shared Postgres and a `.env`. |
| `setup` | Commands run in order in a new project (`[["make","setup"],["make","db-up"]]`). Empty is allowed. |
| `router` | The agent that plans goals, answers questions and approves. |
| `executor` | The agent that carries out the user's reply to an escalation. May be empty. |
| `reviewGate` | `{stage, role, check}`: finished batches at `stage` wait for the user (E8) and return to `role`. `check: "design-research"` also requires the design research file. Optional. |
| `blockersFrom` | `blocked_by` is enforced from this stage of the default pipeline on. Optional. |
| `defaultPipeline` | Pipeline a goal or item uses when it names none. |
| `pipelines` | The ways through the work. See below. |
| `media` | Optional. Folders whose screenshots and media stay out of git and are listed in `docs/media-index.md` at each checkpoint commit. The template's `.gitignore` must ignore them. |
| `models` | Optional. `tiers` (cheapest first: `name`, `model` for `kiro-cli --model`, optional `effort`), `use` (map of `role:mode`, `role` or `mode` to a tier name, most specific wins) and `default`. A run that fails or changes nothing is retried one tier up. Without `models` every run uses the CLI's default. |

A pipeline has `name`, `title`, `hint`, `stages` (ends with `done`) and `plan`:
- `router`: the router agent plans a goal into items. `planTask` is its instruction; `{{goal}}` and `{{autonomy}}` are filled in.
- `direct`: the scheduler writes one item without running an agent. `start` gives the stage, the size and `owners`. The owner with the most keyword matches in the goal text wins, a tie goes to the one marked `default`.

`guidance` (optional) maps a stage, `work`, or `route` to extra instructions appended to that step's task. The pipeline an item runs in is its `kind` front matter key; an item without one uses the default pipeline. A goal carries its pipeline in `mode`.

The hive checks every preset when it reads it (stages, roles, one default owner, known gate checks) and refuses a bad one by name.

## Using a preset

- Monitor: **New project** shows a preset list when more than one exists. **New goal** shows the pipelines of the project's preset.
- Telegram: `/newproject <name> [preset]`, `/goal [pipeline] <text>`.
- API: `GET /api/presets`; `POST /api/projects` takes `preset`; `POST .../goals` takes `mode`.
- A project records its preset in `swarm.project.json` (`"preset"`). A project without the field was made before presets and is `software-engineering`. The hive never rewrites that file.
- A project whose preset cannot be loaded is skipped at start with a log line. The other projects keep running.

## Adding a preset

1. Create `presets/<name>/preset.json`, a `template/` folder, and an `agents/` folder (the Kiro agent JSON files and prompts). Agent names start with `swarm-`; the project template needs `.agents/agents/swarm-*/agent.md` too if you run the `agy` runner.
2. The template needs `docs/backlog/_template.md` with the stages of your default pipeline, and an `AGENTS.md` for the agents.
3. Add a test with the folder layout in `tools/swarm/swarm_test.go` (see `TestCreateProjectFromAnotherPreset`).
4. `make hive-test`.

## Limits

- Existing projects are frozen on the copy they were made from. Changing a preset's template, workflows or docs does not update them. Pipelines, roles and gates in `preset.json` are read live, so a change there applies to every project of that preset at the next restart.
- The scheduler still ships the software-engineering handling of the E8 mockup review and `design-research` check. Another preset opts in by naming them in `reviewGate`, or leaves `reviewGate` out.

## content-studio

Files: `presets/content-studio/preset.json`, `agents/` (Kiro agent JSON and prompts), `template/` (what a project starts with: `AGENTS.md`, `.agents/docs/content-workflow.md`, workflows, backlog template, antislop skills).

| Pipeline | Stages | Plan |
|---|---|---|
| `video` (default) | research, script, storyboard, build, review, done | `swarm-editor` plans goals and writes briefs |
| `report` | research, analysis, review, done | `swarm-editor` |
| `revise` | build, review, done | direct: one item for `swarm-producer` |

Agents: `swarm-editor` (router, the user's stand-in), `swarm-researcher`, `swarm-analyst`, `swarm-writer` (script and storyboard), `swarm-producer` (Remotion), `swarm-reviewer`. There is no database, no executor and no review gate. The reviewer's PASS sets `needs-review` for the editor, which approves. To approve each finished piece yourself, set `"autonomy": "gated"` in the project's `swarm.config.json`.

Creating a project runs two setup steps: `npx create-video@latest --yes --blank --skills video` in a temporary folder (it refuses to run inside a git repository), moved to `video/`, then `npm pkg set` adds `render`, `still` and `compositions` scripts. This needs Node 22 and network access, and downloads a browser on the first render. Remotion's agent skills land in `video/.agents/skills/`.

Remotion is free for individuals and companies of up to 3 people. The preset never uses the Remotion MCP server: it only manages licenses, and video creation does not need it. Remotion sends render-usage telemetry (remotion.dev/docs/telemetry).

Stage order in the monitor: a stage only one pipeline has (`analysis`) is placed after the stage that precedes it in that pipeline.
