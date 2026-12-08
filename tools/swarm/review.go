package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var mockupID = regexp.MustCompile(`MK-\d+`)

// researchHeadings are the sections docs/design/research/design-research.md must carry
// (see .agents/workflows/design-research.md).
var researchHeadings = []string{
	"Product direction", "Audience", "Brand", "References", "Taste and feel",
	"Theme options", "Decision", "Principles", "Assumptions and risks",
}

const minResearchBytes = 3000

// researchIssues reports what is missing from the project design research. Empty means mockups may go to review.
func researchIssues(root string) []string {
	b, err := os.ReadFile(filepath.Join(root, "docs", "design", "research", "design-research.md"))
	if err != nil {
		return []string{"docs/design/research/design-research.md does not exist"}
	}
	return validateResearch(string(b))
}

func validateResearch(text string) []string {
	var out []string
	have := map[string]bool{}
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "## ") {
			have[strings.TrimSpace(strings.TrimPrefix(l, "## "))] = true
		}
	}
	for _, h := range researchHeadings {
		if !have[h] {
			out = append(out, "missing section: ## "+h)
		}
	}
	if len(strings.TrimSpace(text)) < minResearchBytes {
		out = append(out, fmt.Sprintf("too thin: under %d characters", minResearchBytes))
	}
	if !regexp.MustCompile(`https?://`).MatchString(text) {
		out = append(out, "no sources: no URL appears anywhere")
	}
	return out
}

// mockupReviewReason is the E8 escalation text. It names the mockups the owner listed in the last handoff.
func mockupReviewReason(it Item) string {
	ids := map[string]bool{}
	var list []string
	if n := len(it.Handoffs); n > 0 {
		for _, c := range it.Handoffs[n-1] {
			for _, id := range mockupID.FindAllString(c, -1) {
				if !ids[id] {
					ids[id] = true
					list = append(list, id)
				}
			}
		}
	}
	what := "Mockups"
	if len(list) > 0 {
		what = strings.Join(list, ", ")
	}
	return fmt.Sprintf("E8: Mockup review. %s ready for your review. Open the Docs tab, Mockups, Mockup gallery; research is in Docs, Brief and design system. Recommended: approve, or reply with the changes you want. Nothing after the mockup stage starts until you reply.", what)
}

// isMockupReviewReply reports whether the newest handoff row is the user's answer to an E8 escalation.
func isMockupReviewReply(it Item) bool {
	n := len(it.Handoffs)
	if n == 0 {
		return false
	}
	r := it.Handoffs[n-1]
	return len(r) > 3 && r[1] == "user" && strings.Contains(r[3], "E8:")
}

// bounceNoResearch returns a mockup batch to swarm-ux when the design research is missing or thin.
func (s *Sched) bounceNoResearch(it Item, issues []string) {
	s.mu.Lock()
	busy := s.inflight[it.ID]
	s.mu.Unlock()
	if busy {
		return
	}
	p := filepath.Join(s.Root, it.Path)
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	row := "Mockups returned: the design research is not complete. " + strings.Join(issues, "; ")
	next := "Run .agents/workflows/design-research.md and write docs/design/research/design-research.md with every required section, sourced. Then re-submit the mockups with status needs-review."
	t, err := appendRow(string(b), "Handoff log", time.Now().Format("2006-01-02"), "swarm-scheduler", uxAgent, row, next)
	if err != nil {
		return
	}
	t = setFrontMatter(t, "status", "ready")
	t = setFrontMatter(t, "owner", uxAgent)
	if writeAtomic(p, []byte(t)) != nil {
		return
	}
	s.Hub.Emit(Event{Item: it.ID, Kind: "handoff", From: "swarm-scheduler", To: uxAgent, Text: row})
}

func stageIndex(stage string) int {
	for i, s := range STAGES {
		if s == stage {
			return i
		}
	}
	return -1
}

// blockersOpen reports whether an item listed in blocked_by still holds this one back. Spec work is never held. From the
// mockup stage on, an item waits until each blocker is done or has left the mockup stage (its mockups and design
// system were approved). A blocker that does not exist does not hold anything back.
func blockersOpen(it Item, all []Item) bool {
	if len(it.BlockedBy) == 0 || stageIndex(it.Stage) < stageIndex("mockup") {
		return false
	}
	for _, id := range it.BlockedBy {
		for _, b := range all {
			if b.ID != id && !strings.HasPrefix(b.ID, id+"-") {
				continue
			}
			if b.Status != "done" && stageIndex(b.Stage) <= stageIndex("mockup") {
				return true
			}
		}
	}
	return false
}
