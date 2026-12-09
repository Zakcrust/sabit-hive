package main

// Thin wrappers that run the older, preset-free test calls against the built-in software-engineering preset.
// They keep the original tests unchanged, which is the regression check that preset-driven code behaves as before.

const (
	modeSpec  = "spec"
	modePatch = "patch"
)

func decide(it Item, cfg Config, roles map[string]bool) Action {
	return defaultPreset().decide(it, cfg, roles)
}

func buildTask(it Item, a Action, cfg Config) string {
	return defaultPreset().buildTask(it, a, cfg)
}

func blockersOpen(it Item, all []Item) bool { return defaultPreset().blockersOpen(it, all) }

func validateBacklog(name, text string) []string {
	return defaultPreset().validateBacklog(name, text)
}

func loadProblems(root string) []Problem { return defaultPreset().loadProblems(root) }

func repairTask(p Problem, cfg Config) string { return defaultPreset().repairTask(p, cfg) }

func patchGuidance(it Item, a Action) string { return defaultPreset().guidance(it, a) }

func pickPatchOwner(text string, roles map[string]bool) string {
	return defaultPreset().pickOwner(text, defaultPreset().pipeline(modePatch).Start.Owners, roles)
}

func goalMode(root, rel string) string {
	s := &Sched{Root: root, P: defaultPreset()}
	return s.goalMode(rel)
}
