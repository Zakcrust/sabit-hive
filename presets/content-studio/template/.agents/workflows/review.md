# Review

Independent. Rerun and reread; do not trust the earlier reports. Write `docs/backlog/reports/BL-###-review.md` with each check, its evidence and its result.

## Video
1. Read the brief, script and storyboard.
2. `npm --prefix video run lint`, `npm --prefix video run compositions`: the composition exists with the storyboard's size, fps and frame count.
3. A still for every scene (`npm --prefix video run still -- src/index.ts BL-001 out/BL-001/scene-1.png --frame=<n>`); read each image. Text legible and inside the frame, nothing overlapping, matches the storyboard.
4. Every factual line against `docs/research/`: open the source. Length against the brief. No placeholder text. Asset licenses present.
5. Render the final file if `video/out/BL-###.mp4` is missing.

## Report
1. Open every source the analysis relies on; check each figure and claim against it.
2. Recompute every total and range.
3. The recommendation must follow from the evidence. Note what the report does not cover.

## Verdict
`PASS` or `FAIL` with the list of failed checks and the stage that owns each. List what you could not check and why.
