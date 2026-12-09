package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Problem is a project document the scheduler cannot use as written.
type Problem struct {
	Path    string   `json:"path"`
	Kind    string   `json:"kind"` // backlog | decision
	Issues  []string `json:"issues"`
	Repairs int      `json:"repairs"`
}

const maxRepairs = 2

var (
	validStatus  = map[string]bool{"ready": true, "in-progress": true, "blocked": true, "needs-review": true, "escalated": true, "done": true}
	itemNumber   = regexp.MustCompile(`^(BL-\d+)`)
	decisionFile = regexp.MustCompile(`^DEC-\d+.*\.md$`)
)

// hasFrontMatter reports whether text opens with a closed --- block.
func hasFrontMatter(text string) bool {
	lines := strings.Split(text, "\n")
	if len(lines) < 2 || strings.TrimSpace(lines[0]) != "---" {
		return false
	}
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "---" {
			return true
		}
	}
	return false
}

// validateBacklog returns what is wrong with one docs/backlog/BL-*.md file. An empty result means the
// scheduler can route it. Stage, status and owner decide what runs next, so each must be a known value.
func (p *Preset) validateBacklog(name, text string) []string {
	if !hasFrontMatter(text) {
		return []string{"no front matter: the file must start with a --- block holding id, stage, owner and status"}
	}
	fm := frontMatter(text)
	var out []string
	if want := itemNumber.FindString(name); fm["id"] == "" {
		out = append(out, "id is missing")
	} else if want != "" && !strings.HasPrefix(fm["id"], want) {
		out = append(out, fmt.Sprintf("id %q does not start with %s from the file name", fm["id"], want))
	}
	if all := p.allStages(); !contains(all, fm["stage"]) {
		out = append(out, fmt.Sprintf("stage %q is not one of %s", fm["stage"], strings.Join(all, ", ")))
	}
	if kind := fm["kind"]; kind != "" {
		if pl := p.pipeline(kind); pl == nil {
			out = append(out, fmt.Sprintf("kind %q is not one of %s", kind, strings.Join(p.pipelineNames(), ", ")))
		} else if contains(p.allStages(), fm["stage"]) && !contains(pl.Stages, fm["stage"]) {
			out = append(out, fmt.Sprintf("kind %s only uses stages %s; to use the full cycle set kind: %s", kind, strings.Join(pl.Stages, ", "), p.DefaultPipeline))
		}
	}
	if !validStatus[fm["status"]] {
		out = append(out, fmt.Sprintf("status %q is not one of ready, in-progress, blocked, needs-review, escalated, done", fm["status"]))
	}
	if fm["owner"] == "" && fm["status"] != "done" {
		out = append(out, "owner is missing")
	}
	if fm["status"] == "escalated" && fm["escalation"] == "" {
		out = append(out, "status is escalated but escalation is empty")
	}
	return out
}

// validateDecision checks a docs/decisions/DEC-*.md file. Decisions do not route work, so this only guards the Decisions view.
func validateDecision(text string) []string {
	if !hasFrontMatter(text) {
		return []string{"no front matter: the file must start with a --- block holding id, title, by and date"}
	}
	fm := frontMatter(text)
	var out []string
	for _, k := range []string{"id", "title", "by", "date"} {
		if fm[k] == "" {
			out = append(out, k+" is missing")
		}
	}
	return out
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// loadProblems scans the backlog and decision folders.
func (p *Preset) loadProblems(root string) []Problem {
	var out []Problem
	scan := func(sub string, match *regexp.Regexp, kind string, check func(name, text string) []string) {
		dir := filepath.Join(root, "docs", sub)
		ents, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range ents {
			if e.IsDir() || !match.MatchString(e.Name()) {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			if issues := check(e.Name(), string(b)); len(issues) > 0 {
				out = append(out, Problem{Path: filepath.ToSlash(filepath.Join("docs", sub, e.Name())), Kind: kind, Issues: issues})
			}
		}
	}
	scan("backlog", itemFile, "backlog", p.validateBacklog)
	scan("decisions", decisionFile, "decision", func(_, t string) []string { return validateDecision(t) })
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// repairTask tells the product owner exactly what to fix and nothing else.
func (pr *Preset) repairTask(p Problem, cfg Config) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Document check failed: %s.\n", p.Path)
	fmt.Fprintf(&sb, "Autonomy mode: %s. The user is not available.\n", cfg.Autonomy)
	fmt.Fprintf(&sb, "Problems:\n- %s\n", strings.Join(p.Issues, "\n- "))
	sb.WriteString("Fix only the front matter of this file and change nothing else. ")
	if p.Kind == "decision" {
		sb.WriteString("Required keys: id (DEC-###), title, by (the role that decided), date (YYYY-MM-DD). Read the body to fill them.\n")
		return sb.String()
	}
	fmt.Fprintf(&sb, "Required keys: id (starts with the BL-### of the file name), title, req, size, kind (one of %s), stage (one of %s), owner, status (ready, in-progress, blocked, needs-review, escalated or done), escalation, blocked_by. See docs/backlog/_template.md.\n", strings.Join(pr.pipelineNames(), ", "), strings.Join(pr.allStages(), ", "))
	sb.WriteString("If the file is an attachment such as a frontend report and not a work item, use: id: BL-###-report, title: Attachment to BL-### (frontend report), not a work item, the REQ it covers, size: S, stage: done, owner: swarm-po, status: done, escalation: \"\", blocked_by: []. ")
	sb.WriteString("If it is a work item, set stage, owner and status from its handoff log. Add one handoff row only if you changed a work item's routing.\n")
	return sb.String()
}
