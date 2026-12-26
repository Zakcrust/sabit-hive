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
	// IdleMinutes ends a run whose agent is silent this long with no tool call in flight
	// (default 8, negative turns it off). It frees runs a leftover background job holds open.
	IdleMinutes int `json:"idleMinutes"`
	// MockupReview holds every finished mockup batch for the user (E8) before the item leaves the
	// mockup stage, in any autonomy mode. On by default; set false to let the PO approve mockups.
	MockupReview bool `json:"mockupReview"`
	// MaxCreditsPerDay pauses the project with E6 once the runs that finished today (local time) spent this much.
	// It resumes by itself the next day. 0 turns the cap off.
	MaxCreditsPerDay float64 `json:"maxCreditsPerDay"`
	// MaxRunsPerStage escalates an item with E5 after this many runs at one stage, whatever they changed.
	// It stops loops that change the file each time and so never trip the no-progress check. 0 turns it off.
	MaxRunsPerStage int `json:"maxRunsPerStage"`
	// AutoCommit commits the working tree after every run that changed files (checkpoint.go). On by default.
	AutoCommit bool `json:"autoCommit"`
	// MaxGateBounces escalates an item with E5 once a preset gate (gates.go) has sent it back this many times in a
	// row at one stage. Default 4.
	MaxGateBounces int `json:"maxGateBounces"`
	// MaxQuestionHops escalates an item with E5 after this many question rounds (status blocked, routed by the
	// router) at one stage. It stops agents asking each other in circles. Default 3, negative turns it off.
	MaxQuestionHops int `json:"maxQuestionHops"`
	// ResumeSessions lets a role's next run on the same item and stage continue its previous Kiro session
	// (kiro-cli --resume-id) instead of starting cold, for at most maxSessionTurns runs. Off by default.
	ResumeSessions bool `json:"resumeSessions"`
	// CommandGates runs the preset's cmd: gate checks (make verify before QA). On by default; false skips them,
	// for a project whose toolchain is not installed on this machine.
	CommandGates bool `json:"commandGates"`

	// Hive-level only (ignored in a project's own swarm.config.json).
	// ProjectsDir is where every project lives, one folder each. "~" is the home
	// directory; any other relative path is relative to the Sabit Hive repository.
	// MaxCreditsTotal caps credits across all projects (0 = no cap).
	ProjectsDir     string  `json:"projectsDir,omitempty"`
	MaxCreditsTotal float64 `json:"maxCreditsTotal,omitempty"`
}

func defaultConfig() Config {
	return Config{Autonomy: "full", MaxAttempts: 3, Parallel: 1, PollSeconds: 5, RunTimeoutMinutes: 45, IdleMinutes: 8, MockupReview: true, ProjectsDir: "~/sabit-hive-project",
		MaxCreditsPerDay: 1000, MaxRunsPerStage: 15, AutoCommit: true, MaxGateBounces: 4, MaxQuestionHops: 3, CommandGates: true}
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
	if c.IdleMinutes == 0 {
		c.IdleMinutes = 8
	}
	if c.MaxGateBounces < 1 {
		c.MaxGateBounces = 4
	}
	if c.MaxQuestionHops == 0 {
		c.MaxQuestionHops = 3
	}
	if c.ProjectsDir == "" {
		c.ProjectsDir = "~/sabit-hive-project"
	}
	return c, nil
}
