<!-- STATUS: TEMPLATE -->
# DESIGN.md

**This file is an empty template.** Do not build or mock up any UI until it is filled in. The agent must run the direction interview in `.agents/workflows/mockup.md` (step 1) with the user at the start of a real project, and must not choose a style on its own.

Remove the `STATUS: TEMPLATE` marker on the first line when the sections below are filled in and the user has agreed.

## Purpose
TBD-critical: product in one sentence.

## Audience
TBD-critical: who uses it, on what devices.

## Tone
TBD-critical: three words.

## References
TBD-optional: links or screenshots the user likes, and what to take from each.

## Color roles
TBD-critical. One row per token. The token names must match `frontend/src/lib/shared/ui/tokens.css`.

| Token | Value | Use |
|---|---|---|
| `--color-bg` | TBD | Page background |
| `--color-surface` | TBD | Cards, panels |
| `--color-text` | TBD | Body text |
| `--color-text-muted` | TBD | Secondary text |
| `--color-border` | TBD | Dividers, inputs |
| `--color-accent` | TBD | Primary action |
| `--color-accent-contrast` | TBD | Text on accent |
| `--color-danger` | TBD | Errors |
| `--color-success` | TBD | Confirmations |

Every text and background pair must meet WCAG AA contrast. Record checked pairs here.

## Surface mode and style dials
TBD-critical. The scheduler copies these lines into the locked design system after the first approved batch.

- Surface mode: TBD (`Persuade` | `Operate` | `Read` | `Experience`; per screen kind if it differs)
- Energy: TBD (`calm` | `balanced` | `expressive`)
- Density: TBD (`airy` | `comfortable` | `compact`)
- Motion: TBD (`still` | `subtle` | `tactile`)
- Typography: TBD (`editorial` | `geometric` | `humanist` | `mono-tech`)
- Palette mode: TBD (`monochrome-accent` | `warm-paper` | `high-contrast` | `dark-studio` | `vivid-brand`)

## Typography
TBD-critical: font families (display, body) by exact name, type scale ratio (for example 1.25 or 1.333), display line height (1.05-1.15), body line height (1.5-1.6), measure (65-72ch). Mockups may use only the fonts named here; the scheduler rejects others.

## Spacing, radius, elevation
TBD-important: spacing scale (4/8 px steps), gap between groups at least twice the gap inside a group, radius scale, one elevation layer (hairline border or one shadow, not both nested).

## Motion
TBD-optional: one authored motion signature, durations, easing, what may animate. Respect `prefers-reduced-motion`.

## Signature element
TBD-important: the one element that makes this product recognisable (a layout move, a type treatment, a data mark). Not a logo.

## Iconography and imagery
TBD-optional.

## Component notes
TBD-optional: buttons, inputs, tables, empty states.

## Copy density
TBD-important: per screen kind, `operate` (minimal, default for app screens) or `persuade`. List any override of the default word budgets in `.agents/skills/antislop-extended-ux/SKILL.md`, and any text the product wants on every screen (for example a greeting). Everything else follows the defaults.

## Do / Don't
TBD-important: project-specific rules on top of antislop.
