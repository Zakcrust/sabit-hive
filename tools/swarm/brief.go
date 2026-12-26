package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// This file holds what the scheduler adds around a run: the gate that runs before it, the run brief that tells
// the agent the facts the scheduler already knows, and the session an agent may resume.

func (s *Sched) reviewStage() string {
	if s.P.ReviewGate != nil {
		return s.P.ReviewGate.Stage
	}
	return ""
}

// startGate evaluates the item's gate off the tick, since a cmd check can take minutes. The item counts as busy
// until the gate is done, so no agent starts on it meanwhile.
func (s *Sched) startGate(ctx context.Context, it Item, g *StageGate) {
	s.mu.Lock()
	if s.inflight[it.ID] {
		s.mu.Unlock()
		return
	}
	s.inflight[it.ID] = true
	s.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.inflight, it.ID)
			s.mu.Unlock()
		}()
		res := s.evalGate(ctx, it, g)
		if ctx.Err() != nil {
			return
		}
		key := it.ID + "|" + it.Stage
		if res == nil {
			s.mu.Lock()
			s.gatePassed[it.ID] = it.Hash
			delete(s.gateFails, key)
			s.mu.Unlock()
			s.Hub.Emit(Event{Item: it.ID, Kind: "gate", Status: "passed", Text: "gate passed at " + it.Stage, Detail: strings.Join(g.Checks, ", ")})
			return
		}
		s.mu.Lock()
		s.gateFails[key]++
		n := s.gateFails[key]
		s.mu.Unlock()
		detail := strings.Join(res.Issues, "\n")
		s.Hub.Emit(Event{Item: it.ID, Kind: "gate", Status: "failed", Text: fmt.Sprintf("gate %s failed at %s", res.Check, it.Stage), Detail: clip(detail, 4000), To: res.To})
		if n > s.Cfg.MaxGateBounces {
			s.escalate(it, fmt.Sprintf("E5: the %s gate sent this item back %d times at stage %s. Last failure: %s. Recommended: read the handoff rows from swarm-scheduler and reply with what to do.", res.Check, n-1, it.Stage, clip(strings.Join(res.Issues, "; "), 400)))
			return
		}
		row := fmt.Sprintf("Gate %s failed (%d of %d before escalation): %s", res.Check, n, s.Cfg.MaxGateBounces, clip(strings.Join(res.Issues, "; "), 1800))
		next := "Fix every issue listed, then hand the item back the same way as before. The scheduler checks it again in code before anyone reviews it."
		if res.Check == "critique" {
			next = "Audit the mockups of this batch as the independent critic and write critique.md in each MK folder. Any FAIL: hand to swarm-ux, status ready. All PASS: hand to swarm-po, status needs-review."
		}
		s.bounce(it, res.To, row, next)
	}()
}

// bounce hands the item to role with a scheduler handoff row and status ready.
func (s *Sched) bounce(it Item, role, row, next string) {
	p := filepath.Join(s.Root, it.Path)
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	t, err := appendRow(string(b), "Handoff log", time.Now().Format("2006-01-02"), "swarm-scheduler", role, row, next)
	if err != nil {
		return
	}
	t = setFrontMatter(t, "status", "ready")
	t = setFrontMatter(t, "owner", role)
	if writeAtomic(p, []byte(t)) != nil {
		return
	}
	s.Hub.Emit(Event{Item: it.ID, Kind: "handoff", From: "swarm-scheduler", To: role, Text: row})
}

// agentWriteScope reads the fs_write allow list of a Kiro agent definition.
func agentWriteScope(root, agent string) []string {
	b, err := os.ReadFile(filepath.Join(root, ".kiro", "agents", agent+".json"))
	if err != nil {
		return nil
	}
	var def struct {
		Permissions struct {
			Rules []struct {
				Capability string   `json:"capability"`
				Match      []string `json:"match"`
				Effect     string   `json:"effect"`
			} `json:"rules"`
		} `json:"permissions"`
	}
	if json.Unmarshal(b, &def) != nil {
		return nil
	}
	for _, r := range def.Permissions.Rules {
		if r.Capability == "fs_write" && r.Effect == "allow" && !contains(r.Match, "**") {
			return r.Match
		}
	}
	return nil
}

var designRoles = map[string]bool{"swarm-ux": true, "swarm-critic": true, "swarm-frontend": true}

// runBrief is the part of a run's task the scheduler can state as fact, so the agent does not spend turns
// finding it: where it may write, what the item links, the design system and taste memory, and why the
// previous attempt failed.
func (s *Sched) runBrief(it Item, a Action) string {
	var lines []string
	if scope := agentWriteScope(s.Root, a.Agent); len(scope) > 0 {
		lines = append(lines, "You may write only: "+strings.Join(scope, ", ")+".")
	}
	b, _ := os.ReadFile(filepath.Join(s.Root, it.Path))
	var links []string
	for _, l := range section(string(b), "Artifacts") {
		l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "- "))
		if l != "" && !strings.HasSuffix(l, "TBD") && strings.Contains(l, "`") && !strings.Contains(l, "###") {
			links = append(links, l)
		}
	}
	if len(links) > 0 {
		if len(links) > 12 {
			links = links[len(links)-12:]
		}
		lines = append(lines, "Artifacts linked on the item: "+strings.Join(links, "; ")+".")
	}
	if designRoles[a.Agent] {
		if designSystemLocked(s.Root) {
			lines = append(lines, "The design system is locked in "+designSystemRel+": reuse its fonts and tokens exactly. Do not explore variants and do not redo project-level design research; write only the feature research note.")
		} else if a.Agent == "swarm-ux" && it.Stage == s.reviewStage() {
			lines = append(lines, "No design system is locked yet: this batch sets the direction. Offer 2 or 3 divergent directions in variants/ of the main MK folder (different layout geometry, font pairing and color temperature), build index.html from the one you recommend, and say which in the handoff row.")
		}
		if fi, err := os.Stat(filepath.Join(s.Root, tasteRel)); err == nil && fi.Size() > 0 {
			lines = append(lines, "Read "+tasteRel+" first: it is the user's own feedback from earlier reviews, and every entry applies.")
		}
	}
	s.mu.Lock()
	lastErr := s.lastErr[it.ID]
	s.mu.Unlock()
	if lastErr != "" {
		lines = append(lines, "The previous run on this item failed: "+clip(lastErr, 400)+". Find out why before you repeat what it did.")
	}
	if n := len(it.Handoffs); n > 0 && len(it.Handoffs[n-1]) > 1 && it.Handoffs[n-1][1] == "swarm-scheduler" {
		lines = append(lines, "The last handoff row is a check the scheduler ran in code. Its findings are facts, not opinions: fix each one.")
	}
	if len(lines) == 0 {
		return ""
	}
	return "Run brief (from the scheduler):\n- " + strings.Join(lines, "\n- ") + "\n"
}

/* ---------- session resume (Kiro runner) ---------- */

const maxSessionTurns = 4

type sessionState struct {
	ID    string
	Stage string
	Turns int
}

// resumeFor continues the agent's previous session on this item when it is still at the same stage and has not
// used its turn budget. Everything else starts cold.
func (s *Sched) resumeFor(spec *RunSpec, it Item) {
	if !s.Cfg.ResumeSessions {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.sessions[it.ID+"|"+spec.Agent]
	if st != nil && st.ID != "" && st.Stage == it.Stage && st.Turns < maxSessionTurns {
		spec.ResumeID = st.ID
	}
}

// noteSession records the session a run used, or forgets it when the run failed or the item left the stage.
func (s *Sched) noteSession(spec RunSpec, before Item, res RunResult) {
	if !s.Cfg.ResumeSessions {
		return
	}
	key := before.ID + "|" + spec.Agent
	s.mu.Lock()
	defer s.mu.Unlock()
	if !res.OK || res.SessionID == "" {
		delete(s.sessions, key)
		return
	}
	st := s.sessions[key]
	if st == nil || st.ID != res.SessionID || st.Stage != before.Stage {
		st = &sessionState{ID: res.SessionID, Stage: before.Stage}
		s.sessions[key] = st
	}
	st.Turns++
	if st.Turns >= maxSessionTurns {
		delete(s.sessions, key) // rotate: the next run starts a fresh session
	}
}
