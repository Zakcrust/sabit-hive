package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Row is one markdown table row split into trimmed cells.
type Row []string

type Item struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Req        string   `json:"req"`
	Size       string   `json:"size"`
	Kind       string   `json:"kind"`
	Stage      string   `json:"stage"`
	Owner      string   `json:"owner"`
	Status     string   `json:"status"`
	Escalation string   `json:"escalation"`
	BlockedBy  []string `json:"blockedBy"`
	Path       string   `json:"path"`
	Hash       string   `json:"-"`
	Handoffs   []Row    `json:"handoffs"`
	Questions  []Row    `json:"questions"`
}

var blockerID = regexp.MustCompile(`BL-\d+`)

var itemFile = regexp.MustCompile(`^BL-\d+.*\.md$`)

func frontMatter(text string) map[string]string {
	fm := map[string]string{}
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return fm
	}
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "---" {
			break
		}
		i := strings.Index(l, ":")
		if i < 0 {
			continue
		}
		k := strings.TrimSpace(l[:i])
		v := strings.TrimSpace(l[i+1:])
		if j := strings.Index(v, " #"); j >= 0 {
			v = strings.TrimSpace(v[:j])
		}
		v = strings.Trim(v, `"`)
		fm[k] = v
	}
	return fm
}

// section returns the lines under "## name" up to the next "## ".
func section(text, name string) []string {
	var out []string
	on := false
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "## ") {
			on = strings.TrimSpace(strings.TrimPrefix(l, "## ")) == name
			continue
		}
		if on {
			out = append(out, l)
		}
	}
	return out
}

func splitRow(l string) Row {
	l = strings.TrimSpace(l)
	l = strings.TrimPrefix(l, "|")
	l = strings.TrimSuffix(l, "|")
	parts := strings.Split(l, "|")
	r := make(Row, len(parts))
	for i, p := range parts {
		r[i] = strings.TrimSpace(p)
	}
	return r
}

func isSeparator(r Row) bool {
	for _, c := range r {
		if strings.Trim(c, "-: ") != "" {
			return false
		}
	}
	return true
}

// isBlank reports a placeholder row: every cell empty except possibly the
// last one (a pre-filled State column such as "open").
func isBlank(r Row) bool {
	for i := 0; i < len(r)-1; i++ {
		if r[i] != "" {
			return false
		}
	}
	return true
}

// tableRows returns data rows (header, separator and all-empty rows removed).
func tableRows(text, name string) []Row {
	var rows []Row
	seen := 0
	for _, l := range section(text, name) {
		if !strings.HasPrefix(strings.TrimSpace(l), "|") {
			continue
		}
		r := splitRow(l)
		seen++
		if seen == 1 || isSeparator(r) || isBlank(r) {
			continue
		}
		rows = append(rows, r)
	}
	return rows
}

func parseItem(path string, b []byte) Item {
	text := string(b)
	fm := frontMatter(text)
	sum := sha256.Sum256(b)
	return Item{
		ID: fm["id"], Title: fm["title"], Req: fm["req"], Size: fm["size"], Kind: fm["kind"],
		Stage: fm["stage"], Owner: fm["owner"], Status: fm["status"],
		Escalation: fm["escalation"], BlockedBy: blockerID.FindAllString(fm["blocked_by"], -1), Path: path, Hash: hex.EncodeToString(sum[:8]),
		Handoffs: tableRows(text, "Handoff log"), Questions: tableRows(text, "Questions"),
	}
}

func loadItems(root string) ([]Item, error) {
	dir := filepath.Join(root, "docs", "backlog")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, e := range ents {
		if e.IsDir() || !itemFile.MatchString(e.Name()) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if len(frontMatter(string(b))) == 0 {
			continue // an attachment such as BL-008-frontend-report.md is not a work item
		}
		it := parseItem(filepath.Join("docs", "backlog", e.Name()), b)
		if it.ID == "" {
			it.ID = strings.TrimSuffix(e.Name(), ".md")
		}
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items, nil
}

func writeAtomic(path string, b []byte) error {
	tmp := path + ".swarm.tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// setFrontMatter replaces (or inserts) key: value in the front matter.
func setFrontMatter(text, key, value string) string {
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return text
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
		if strings.HasPrefix(lines[i], key+":") {
			lines[i] = key + ": " + value
			return strings.Join(lines, "\n")
		}
	}
	if end < 0 {
		return text
	}
	lines = append(lines[:end], append([]string{key + ": " + value}, lines[end:]...)...)
	return strings.Join(lines, "\n")
}

func cell(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", "/")
	return strings.TrimSpace(s)
}

// appendRow adds a table row to "## name". An all-empty template row is replaced.
func appendRow(text, name string, cells ...string) (string, error) {
	lines := strings.Split(text, "\n")
	start, last := -1, -1
	for i, l := range lines {
		if strings.HasPrefix(l, "## ") {
			if start >= 0 {
				break
			}
			if strings.TrimSpace(strings.TrimPrefix(l, "## ")) == name {
				start = i
			}
			continue
		}
		if start >= 0 && strings.HasPrefix(strings.TrimSpace(l), "|") {
			last = i
		}
	}
	if start < 0 || last < 0 {
		return text, fmt.Errorf("no table under %q", name)
	}
	cs := make([]string, len(cells))
	for i, c := range cells {
		cs[i] = cell(c)
	}
	row := "| " + strings.Join(cs, " | ") + " |"
	if isBlank(splitRow(lines[last])) {
		lines[last] = row
	} else {
		lines = append(lines[:last+1], append([]string{row}, lines[last+1:]...)...)
	}
	return strings.Join(lines, "\n"), nil
}
