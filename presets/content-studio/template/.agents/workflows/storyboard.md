# Storyboard

For one `video` item, after the script. Output: `docs/storyboards/BL-###-storyboard.md`.

1. Start with the format: width, height, fps, total frames, safe margins, fonts and colors (from the brief and `docs/decisions/`; do not invent a brand).
2. One entry per scene: `id`, start and duration in seconds and frames, the visual, the exact on-screen text, the motion and easing, assets, audio.
3. Each asset names its source and license, or says `generated in code`. No asset without one.
4. Scene durations add up to the script's length. Every script line appears in exactly one scene.
5. The producer must be able to build the video from this file alone. If a choice is open, make it and write it down.
6. Hand off per your prompt.
