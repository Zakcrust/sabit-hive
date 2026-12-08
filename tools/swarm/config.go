package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Config is read from swarm.config.json at the repository root. Missing file or
// fields fall back to the defaults below.
type Config struct {
	// Autonomy "full": the PO approves on the user's behalf and only urgent
	// cases (E1-E7 in .agents/docs/autonomy.md) reach the user.
	// "gated": every approval also waits for the user.
	Autonomy          string  `json:"autonomy"`
	MaxAttempts       int     `json:"maxAttempts"`
	Parallel          int     `json:"parallel"`
	MaxCredits        float64 `json:"maxCredits"`
	PollSeconds       int     `json:"pollSeconds"`
	RunTimeoutMinutes int     `json:"runTimeoutMinutes"`
	// MockupReview holds every finished mockup batch for the user (E8) before the item leaves the
	// mockup stage, in any autonomy mode. On by default; set false to let the PO approve mockups.
	MockupReview bool `json:"mockupReview"`

	// Hive-level only (ignored in a project's own swarm.config.json).
	// ProjectsDir is where every project lives, one folder each. "~" is the home
	// directory; any other relative path is relative to the Sabit Hive repository.
	// MaxCreditsTotal caps credits across all projects (0 = no cap).
	ProjectsDir     string  `json:"projectsDir,omitempty"`
	MaxCreditsTotal float64 `json:"maxCreditsTotal,omitempty"`
}

func defaultConfig() Config {
	return Config{Autonomy: "full", MaxAttempts: 3, Parallel: 1, PollSeconds: 5, RunTimeoutMinutes: 45, MockupReview: true, ProjectsDir: "~/sabit-hive-project"}
}

func loadConfig(root string) (Config, error) {
	c := defaultConfig()
	b, err := os.ReadFile(filepath.Join(root, "swarm.config.json"))
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	if c.Autonomy != "full" && c.Autonomy != "gated" {
		c.Autonomy = "full"
	}
	if c.MaxAttempts < 1 {
		c.MaxAttempts = 3
	}
	if c.Parallel < 1 {
		c.Parallel = 1
	}
	if c.PollSeconds < 1 {
		c.PollSeconds = 5
	}
	if c.RunTimeoutMinutes < 1 {
		c.RunTimeoutMinutes = 45
	}
	if c.ProjectsDir == "" {
		c.ProjectsDir = "~/sabit-hive-project"
	}
	return c, nil
}
