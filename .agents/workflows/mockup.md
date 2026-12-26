# Workflow: mockup (separate flow)

Produces approved, referenceable UI mockups. It runs on its own, before or beside `01-spec`. Implementation never starts from an unapproved mockup.

**Inputs:** a feature idea or a draft `REQ-###`, brand notes if any.
**Outputs:** `DESIGN.md` (first run only), `docs/design/mockups/MK-###-slug/`, updated `docs/design/mockups/INDEX.md`.
**Skills:** `antislop`, `antislop-ui`, `antislop-human`, `antislop-layoutmobile`, `antislop-copywriting`, `antislop-extended-ux` (all in `.agents/skills/`). Optional: `design-taste-frontend`, `imagegen-frontend-web`, `antislop-pixel` (when the user supplies a reference).

## Steps

### 0. Mode
Ask the user once: antislop **During** (guide while building) or **After** (audit). Default to During.

### 1a. Research (required, before `DESIGN.md` and any mockup)
Run `.agents/workflows/design-research.md`. It produces `docs/design/research/design-research.md` (project) and `feature-<REQ-###>.md` (this batch). Deep, sourced analysis of product direction, audience, brand, references, taste and feel, theme options and the decision comes first. Mockups drawn without it are rejected: the scheduler returns the item to `swarm-ux` if the project research file is missing a required section.

### 1. Direction (`DESIGN.md`)
If `DESIGN.md` is missing or its first line is `<!-- STATUS: TEMPLATE -->`, this is a project start: stop and run the interview below. Never fill it in from guesses, and never proceed to mockups without it. Ask the user for: product in one sentence, audience, tone words (3), references they like, hard constraints (brand colors, fonts, logo). If they have none, propose two directions and let them pick; never choose silently.
`DESIGN.md` sections: Purpose, Audience, Tone, Color roles (token name → value → use), Typography (roles, scale, fonts), Spacing and radius scale, Elevation, Motion rules, Iconography, Imagery, Component notes, Do/Don't. Values appear here once and become CSS custom properties later.

### 2. Inventory
Check `docs/design/mockups/_briefs/` for starter briefs (for example `auth.md`) and reuse them. List the screens and states needed. For each: purpose, who, entry point, primary action, data shown, states (loading, empty, error, success, permission denied), responsive behavior. Write them into a table in the draft `notes.md`. Confirm the list with the user.

### 3. Build each mockup
Assign the next ID `MK-###`. Create `docs/design/mockups/MK-###-slug/`:

| File | Content |
|---|---|
| `index.html` | Static, self-contained HTML + CSS. Token variables at the top of one `<style>`. Mobile first with a 360 / 768 / 1280 px layout. Real, plausible content. No JS unless it shows an interaction state. |
| `states/` | Optional extra HTML for empty, error, loading |
| `screenshots/` | `360.png`, `768.png`, `1280.png`. The scheduler renders any that are missing |
| `variants/` | First batch only: `variant-a.html`, `variant-b.html` (optional `variant-c.html`), divergent directions |
| `critique.md` | Written by `swarm-critic`, not by the designer |
| `notes.md` | Template below |

`notes.md` template:
```
# MK-### Title
Status: draft | approved
Requirement: REQ-### (or TBD)
Screens/states covered:
Components used (shared vs feature-specific):
Data fields -> API fields (operationId.field), TBD if the API does not exist yet:
Responsive behavior:
Accessibility notes (focus order, landmarks, contrast pairs):
Surface mode per screen (Persuade | Operate | Read | Experience; copy density operate | persuade):
Style dials (energy, density, motion, typography, palette mode), from DESIGN.md:
Copy inventory (antislop-extended-ux table: location, text, role, words, why it stays; words before and after cuts):
Open questions (TBD-*):

## Critique fixes
One line per FAIL in critique.md: what you changed, in the critic's words.
```

Rules:
- Use only tokens from `DESIGN.md`. Do not invent colors, fonts or stats.
- No placeholder lorem ipsum, fake logos, fake testimonials or invented metrics. Use clearly marked sample data.
- Draft each screen with titles, labels, data, actions and states only. Add explanatory text back one string at a time, each with a reason (`antislop-extended-ux` U-01). Stay inside its budgets unless `DESIGN.md` sets others.
- Reuse the component set from earlier mockups. A new component is called out in `notes.md`.
- If the user gives a screenshot, link or recording, use `antislop-pixel` to measure it instead of guessing.

### 4. Gate
Run the antislop Delivery Gate and the `antislop-extended-ux` supplement on each mockup and include both PASS/FAIL reports at the bottom of `notes.md`. Fix every FAIL. Check at 360 and 1280 px.

### 5. Approval
Run the self-check from `design-research.md`, then hand over with `status: needs-review`. In the swarm, the scheduler first runs the mockup gates in code (see `.agents/docs/swarm.md`, Stage gates), then `swarm-critic` writes `critique.md` per mockup; fix every `FAIL:` and answer it under `## Critique fixes` in `notes.md`. On the first batch of a project (no `docs/design/design-system.md` yet), offer 2 or 3 divergent directions in `variants/` and build `index.html` from the one you recommend; the user's E8 reply picks. After that approval the scheduler locks the tokens in `docs/design/design-system.md` and appends any change request to `docs/design/TASTE.md`. In the swarm, the scheduler escalates every finished mockup batch to the user as **E8** before any later stage starts, regardless of autonomy mode. The user reviews in the monitor and replies. On "approved", set `Status: approved` in `notes.md` and run `make mockups-index`. If the user asks for changes, edit in place; if a change alters an approved mockup's meaning, bump to `MK-###` revision `r2` in `notes.md`, do not silently overwrite.

### 6. Hand-off
Link the IDs in the requirement (`Mockups:` field). The frontend workflow reads `index.html`, `notes.md` and the tokens.

## Done when
- [ ] `docs/design/research/design-research.md` and the batch's `feature-<REQ-###>.md` exist with every required section
- [ ] `DESIGN.md` exists and cites the research
- [ ] Every screen and state in the inventory has an approved `MK-###`
- [ ] Each `notes.md` has a Delivery Gate = PASS
- [ ] `INDEX.md` regenerated
- [ ] Each MK folder has a `critique.md` from `swarm-critic`, and `notes.md` answers its FAILs under `## Critique fixes`
- [ ] The user approved the batch (E8 reply)
