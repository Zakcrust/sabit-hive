# AGENTS.md

A content project built by Sabit Hive from the Content studio preset: sourced research, market analysis, and video made with Remotion. Run by a team of agents (`.kiro/agents`, `.agents/agents`). The protocol is in `.agents/docs/content-workflow.md`; read it first.

## Hard constraints

1. **Brief before work.** Every item has a brief in `docs/briefs/BL-###-brief.md` (audience, goal, format, tone, call to action, must-include, must-avoid). No research, script or build without one.
2. **Every claim has a source.** A figure, date, quote or fact in a script, analysis or video cites a numbered source in `docs/research/`. Never invent a source, a statistic, a quote or a person.
3. **Assets have a license.** Use an asset only with a source and a license written in the storyboard, or generate it in code. No scraped images, music or footage.
4. **Prose follows antislop.** Load `.agents/skills/antislop` and `antislop-copywriting` before writing any script, caption or report text.
5. **Video lives in `video/`.** It is a Remotion project. Read `video/.agents/skills/remotion-best-practices` before writing code. One composition per deliverable, id = item id.
6. **Remotion license.** Free for individuals and companies of up to 3 people. Do not use the Remotion MCP server, buy licenses or create accounts. If the team may be larger, that is E3.
7. **Secrets** are env var names only. Never commit values.
8. **Nothing is published by an agent.** Posting, sending or uploading is E1 and waits for the user.
9. **Hard-to-reverse choices** (brand voice, format, a recommendation that commits money) are recorded in `docs/decisions/`.
10. **Don't claim done** without the reviewer's report in `docs/backlog/reports/BL-###-review.md`.

## Pipelines

| Kind | Stages | Use for |
|---|---|---|
| `video` (default) | research, script, storyboard, build, review, done | A finished video |
| `report` | research, analysis, review, done | A market or topic report |
| `revise` | build, review, done | A small change to an existing video |

## Folders

`docs/briefs`, `docs/research`, `docs/analysis`, `docs/scripts`, `docs/storyboards`, `docs/backlog` (items, goals, reports), `docs/decisions`, `video/` (Remotion project; renders go to `video/out/`, git-ignored).

## Remotion commands (from the project root)

```bash
npm --prefix video run dev            # Remotion Studio preview
npm --prefix video run lint
npm --prefix video run compositions
npm --prefix video run still -- src/index.ts BL-001 out/BL-001/scene-1.png --frame=45
npm --prefix video run render -- src/index.ts BL-001 out/BL-001.mp4
```

Remotion reports render usage to its servers (telemetry); see remotion.dev/docs/telemetry.
