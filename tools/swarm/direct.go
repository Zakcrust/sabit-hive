package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// goalMode reads the mode of the goal file at rel. A goal without a mode, or with one the preset does not
// declare, uses the preset's default pipeline.
func (s *Sched) goalMode(rel string) string {
	b, err := os.ReadFile(filepath.Join(s.Root, rel))
	if err != nil {
		return s.P.DefaultPipeline
	}
	if m := frontMatter(string(b))["mode"]; s.P.pipeline(m) != nil {
		return m
	}
	return s.P.DefaultPipeline
}

var blNumber = regexp.MustCompile(`^BL-(\d+)`)
var slugBad = regexp.MustCompile(`[^a-z0-9]+`)

func nextItemNumber(root string) int {
	ents, _ := os.ReadDir(filepath.Join(root, "docs", "backlog"))
	max := 0
	for _, e := range ents {
		if m := blNumber.FindStringSubmatch(e.Name()); m != nil {
			if n, _ := strconv.Atoi(m[1]); n > max {
				max = n
			}
		}
	}
	return max + 1
}

func slugOf(text string) string {
	s := strings.Trim(slugBad.ReplaceAllString(strings.ToLower(firstLine(text)), "-"), "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	if s == "" {
		s = "item"
	}
	return s
}

// goalBody is the goal text after the front matter block.
func goalBody(file string) string {
	lines := strings.Split(file, "\n")
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "---" {
				return strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
			}
		}
	}
	return strings.TrimSpace(file)
}

func firstLine(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	return text
}

// planDirect turns a goal of a direct pipeline into one backlog item at the pipeline's start stage, with no agent
// run. The goal file is marked planned and lists the item. When the item cannot be written the goal is marked
// stuck so the monitor can retry it.
func (s *Sched) planDirect(rel string, pl *Pipeline) {
	abs := filepath.Join(s.Root, rel)
	b, err := os.ReadFile(abs)
	if err != nil {
		return
	}
	text := goalBody(string(b))
	stuck := func(why string) {
		_ = writeAtomic(abs, []byte(setFrontMatter(string(b), "status", "stuck")))
		s.Hub.Emit(Event{Kind: "escalation", Agent: s.P.Router, From: rel, Text: fmt.Sprintf("E5: %s goal %s could not be planned: %s", pl.Name, filepath.Base(rel), why)})
	}
	tpl, err := os.ReadFile(filepath.Join(s.Root, "docs", "backlog", "_template.md"))
	if err != nil {
		stuck("docs/backlog/_template.md is missing")
		return
	}
	id := fmt.Sprintf("BL-%03d", nextItemNumber(s.Root))
	owner := s.P.pickOwner(text, pl.Start.Owners, s.Roles)
	size := firstNonEmpty(pl.Start.Size, "S")

	t := string(tpl)
	t = setFrontMatter(t, "id", id)
	t = setFrontMatter(t, "title", strconv.Quote(clip(firstLine(text), 80)))
	t = setFrontMatter(t, "size", size)
	t = setFrontMatter(t, "kind", pl.Name)
	t = setFrontMatter(t, "stage", pl.Start.Stage)
	t = setFrontMatter(t, "owner", owner)
	t = setFrontMatter(t, "status", "ready")
	t = replaceGoalText(t, text)
	t, err = appendRow(t, "Handoff log", time.Now().UTC().Format("2006-01-02"), "user", owner, pl.Title+" goal "+filepath.Base(rel), clip(strings.ReplaceAll(text, "\n", " "), 600))
	if err != nil {
		stuck(err.Error())
		return
	}
	if err := writeAtomic(filepath.Join(s.Root, "docs", "backlog", id+"-"+slugOf(text)+".md"), []byte(t)); err != nil {
		stuck(err.Error())
		return
	}
	g := setFrontMatter(string(b), "status", "planned")
	g = setFrontMatter(g, "items", "["+id+"]")
	if err := writeAtomic(abs, []byte(g)); err != nil {
		return
	}
	s.Hub.Emit(Event{Item: id, Kind: "system", Text: fmt.Sprintf("%s goal planned as %s, owner %s", pl.Name, id, owner), Detail: clip(text, 600), From: s.P.Router, To: owner})
}

// replaceGoalText puts the goal under "## Goal" in place of the template's placeholder line.
func replaceGoalText(doc, text string) string {
	lines := strings.Split(doc, "\n")
	in := false
	for i, l := range lines {
		if strings.HasPrefix(l, "## ") {
			in = strings.TrimSpace(strings.TrimPrefix(l, "## ")) == "Goal"
			continue
		}
		if in && strings.TrimSpace(l) != "" {
			lines[i] = text
			break
		}
	}
	return strings.Join(lines, "\n")
}

// guidance is the pipeline's own instruction for this step, appended to the task. It is empty for a pipeline with
// none. Work steps look up the item's stage, then "work"; routing looks up "route".
func (p *Preset) guidance(it Item, a Action) string {
	pl := p.pipelineOf(it)
	if pl == nil || len(pl.Guidance) == 0 {
		return ""
	}
	switch a.Mode {
	case "work":
		return firstNonEmpty(pl.Guidance[it.Stage], pl.Guidance["work"])
	case "route":
		return pl.Guidance["route"]
	}
	return ""
}
