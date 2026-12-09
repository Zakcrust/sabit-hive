# Build

For one `video` or `revise` item. Work only in `video/`.

1. Read the storyboard (for `revise`, the Goal and the original storyboard) and `video/.agents/skills/remotion-best-practices/SKILL.md`, then the skill that fits the scene (`remotion-markup`, `remotion-captions`, `remotion-maps`, ...). Use `remotion-docs` to check an API before you use it.
2. One composition per deliverable, id = item id. Register it in `video/src/Root.tsx`, one file per scene under `video/src/`.
3. Take size, fps and frame counts from the storyboard. Keep timing in one place.
4. Use only assets listed in the storyboard. Put files in `video/public/` and load them with `staticFile`.
5. Check: `npm --prefix video run lint`, `npm --prefix video run compositions`, a still for each scene, and read the stills. Fix what you see: clipped text, overlaps, low contrast.
6. Render: `npm --prefix video run render -- src/index.ts BL-001 out/BL-001.mp4`.
7. Write `docs/backlog/reports/BL-###-render.md` (commands, output tail, length, stills, assets with licenses).
8. Hand off per your prompt.
