# Workflow: design research (before any mockup)

`swarm-ux` runs this before the first mockup of a project, and again (feature section only) before each mockup batch that introduces a new kind of screen. Mockups are not started, and the scheduler does not accept a mockup for review, until `docs/design/research/design-research.md` exists with every required section.

**Output:** `docs/design/research/design-research.md` (project level, written once, amended later) and `docs/design/research/feature-<REQ-###>.md` (one per mockup batch). Then `DESIGN.md`, which cites them.
**Rule:** every claim names its source (URL with the date read, a file in this repo, or "assumption"). Assumptions are listed in one table with the cost of being wrong. Do not fill a section with generic design advice. If you cannot find evidence, say so and mark it an assumption.

## Tools
Read the product-direction record in `docs/decisions/`, `CONTEXT.md`, the REQs, and any brand notes. Use `web_search` and `web_fetch` to read the product's own site, social profiles, public brand or press pages, and the references you analyse. Stylesheets and meta tags are evidence: measure real colors, fonts and radii from the brand's CSS instead of guessing.

## Project-level sections (all required, in this order)
Use these exact `##` headings.

1. **Product direction.** What the product is, who pays or benefits, the job it does, the measurable outcome, what it is not. Quote the decision record. List the 3 to 5 user goals the interface must serve, ranked.
2. **Audience.** Segments with: context of use, devices and connection, skill level, language, accessibility needs, emotional state when they arrive. One paragraph each, from evidence, not stereotypes. Say which segment wins when they conflict.
3. **Brand.** The organisation's existing identity, read from its real sources: name usage, logo rules, palette (hex, measured), typefaces, voice, imagery, what it has said about itself. Separate "fixed by the brand" from "open to us". If no brand exists, say so and treat the brand as a design output.
4. **References.** At least five comparable or adjacent products or sites, at least two outside the product's own category. For each: URL and date read, what it does well, what it does badly, the specific pattern we adopt or avoid, and why that fits our audience. A table plus short prose. No more than two references from the same visual family.
5. **Taste and feel.** Six to ten adjectives for the feel, each paired with an anti-adjective ("calm, not sleepy"). Describe density, contrast, rhythm, motion, tone of voice, how it should feel on a bad day of the user's. State what would make it look generic for this product.
6. **Theme options.** Three genuinely different directions (name, one-paragraph idea, palette sketch, type pairing, layout character, risks, what it signals to the audience). Score each against the user goals and brand with a small table. Do not offer three variants of one idea.
7. **Decision.** The chosen direction, why it beats the other two, what is borrowed from them, what was rejected and why. Record it as a `docs/decisions/DEC-###` with `assumption: true` unless the brand source settled it, and link it here.
8. **Principles.** Five to eight design principles, each testable ("a primary action is reachable in one tap at 360 px"), each tied to a finding above. These are what the self-critique and the user review use.
9. **Assumptions and risks.** Table: assumption, evidence for, evidence against, cost if wrong, how the user can correct it in review.

Amendments to an approved mockup (backlog size S) need no feature file. The project file must still exist, and the critique and the user review still apply.

## Feature-level sections (`feature-<REQ-###>.md`, all required)
1. **Jobs and flows.** The user's tasks for this REQ as flows with entry, steps, exit, and failure paths.
2. **Information architecture.** What is on each screen, in what order, and why that order.
3. **Pattern choices.** For each non-trivial screen, at least two layout options considered, the one chosen, and the reason. Cite a reference from the project research or a new one.
4. **State inventory.** Loading, empty, error, success, permission denied, long content, many items, one item, offline or slow, per screen.
5. **Accessibility and responsive plan.** Reading order, focus path, contrast pairs to check, what changes at 360, 768 and 1280 px.
6. **Fit to principles.** A table of the project principles against these screens, with the plan to meet each.

## After research
- `DESIGN.md` is built from the research and cites it (Purpose, Audience, Tone, Color roles, Typography, Spacing, Component notes, Do and Don't). Values appear once.
- Mockups follow `.agents/workflows/mockup.md`.
- Before handing over, run a **self-check**: open each mockup at 360 and 1280 px, test it against every principle and every state, and note in `notes.md` what you changed because of it. The scheduler then checks the batch in code, and the independent `swarm-critic` writes `critique.md` in each MK folder; answer every `FAIL:` under `## Critique fixes` in `notes.md`.
- **Once the design system is locked** (`docs/design/design-system.md`, written by the scheduler after the first approved batch), the project-level file is not rewritten for later batches: write only the feature file, and reuse the locked tokens.

## Review package for the user
The handoff row lists: the research file, the decision record, each MK id, and three sentences on what the user should look for. The user reviews in the monitor (Docs tab, Mockup gallery) and replies to the escalation. Their reply is authoritative.
