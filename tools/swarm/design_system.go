package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The design system lock: after the user approves the first mockup batch (E8), the scheduler copies the approved
// :root tokens and font links into docs/design/design-system.md. Later batches inherit it: they skip variants
// and project-level research, and swarm-ux and swarm-critic read it. TASTE.md collects the user's E8 change
// requests so the same feedback does not have to be given twice.

const (
	designSystemRel = "docs/design/design-system.md"
	tasteRel        = "docs/design/TASTE.md"
	maxTasteEntries = 30
)

var (
	fontLinkRe  = regexp.MustCompile(`(?i)<link[^>]+fonts\.(?:googleapis|bunny)\.[a-z]+[^>]*>`)
	fontFaceRe  = regexp.MustCompile(`(?is)@font-face\s*\{[^}]*\}`)
	plainOKRe   = regexp.MustCompile(`(?i)^\s*(approved?|ok(ay)?|yes|lgtm|looks good|go( ahead)?)[.!]?\s*$`)
	surfaceRe   = regexp.MustCompile(`(?im)^\s*[-*]?\s*\**surface mode\**\s*:\s*(.+)$`)
	styleDialRe = regexp.MustCompile(`(?im)^\s*[-*]?\s*\**(energy|density|motion|typography|palette[ _]mode)\**\s*:\s*(.+)$`)
)

func designSystemLocked(root string) bool {
	fi, err := os.Stat(filepath.Join(root, designSystemRel))
	return err == nil && fi.Size() > 40
}

// lockDesignSystem writes docs/design/design-system.md from the approved mockups of a batch, once. It returns
// the path it wrote, or "" when the lock already exists or no approved mockup has a :root block.
func lockDesignSystem(root, itemID string, mockups []string) string {
	if designSystemLocked(root) {
		return ""
	}
	var src, rootCSS, fonts string
	for _, dir := range mockups {
		notes, _ := os.ReadFile(filepath.Join(dir, "notes.md"))
		if !regexp.MustCompile(`(?im)^\s*status\s*:\s*approved`).Match(notes) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, "index.html"))
		if err != nil {
			continue
		}
		m := rootBlockRe.FindStringSubmatch(string(b))
		if m == nil {
			continue
		}
		src = filepath.Base(dir)
		var lines []string
		for _, l := range strings.Split(m[1], "\n") {
			if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "/*") {
				lines = append(lines, "  "+t)
			}
		}
		rootCSS = strings.Join(lines, "\n")
		var fl []string
		for _, f := range fontLinkRe.FindAllString(string(b), -1) {
			fl = append(fl, strings.TrimSpace(f))
		}
		fl = append(fl, fontFaceRe.FindAllString(string(b), -1)...)
		fonts = strings.Join(fl, "\n")
		break
	}
	if src == "" {
		return ""
	}
	design, _ := os.ReadFile(filepath.Join(root, "DESIGN.md"))
	var sb strings.Builder
	fmt.Fprintf(&sb, "# Locked design system\n\nStatus: approved\nSource: %s (approved by the user in the E8 review of %s, %s)\n\n", src, itemID, time.Now().Format("2006-01-02"))
	sb.WriteString("Written by the scheduler from the approved mockup. Every later mockup reuses these fonts, tokens, spacing rhythm and elevation exactly. Later batches do not explore variants and do not redo project-level design research; a batch only writes its feature research note. Changing the direction needs a decision record from swarm-po in docs/decisions/ and the user's approval; then delete this file in the same change.\n")
	if m := surfaceRe.FindStringSubmatch(string(design)); m != nil {
		fmt.Fprintf(&sb, "\nSurface mode: %s\n", strings.TrimSpace(m[1]))
	}
	for _, m := range styleDialRe.FindAllStringSubmatch(string(design), -1) {
		fmt.Fprintf(&sb, "- %s: %s\n", strings.ToLower(m[1]), strings.TrimSpace(m[2]))
	}
	if fonts != "" {
		fmt.Fprintf(&sb, "\n## Fonts\n\n```html\n%s\n```\n", fonts)
	}
	fmt.Fprintf(&sb, "\n## Tokens\n\n```css\n:root {\n%s\n}\n```\n", rootCSS)
	p := filepath.Join(root, designSystemRel)
	if os.MkdirAll(filepath.Dir(p), 0o755) != nil || writeAtomic(p, []byte(sb.String())) != nil {
		return ""
	}
	return designSystemRel
}

// rememberTaste appends the user's E8 change request to docs/design/TASTE.md under "## Learned feedback",
// keeping the newest maxTasteEntries. A plain approval is not feedback and is not recorded.
func rememberTaste(root, itemID, mockups, reply string) {
	reply = strings.TrimSpace(reply)
	if reply == "" || plainOKRe.MatchString(reply) {
		return
	}
	p := filepath.Join(root, tasteRel)
	old, _ := os.ReadFile(p)
	head := "# Taste memory\n\nThe user's own words from mockup reviews, newest last. swarm-ux and swarm-critic apply every entry unless a newer one overrides it.\n\n## Learned feedback\n\n"
	var entries []string
	if i := strings.Index(string(old), "## Learned feedback"); i >= 0 {
		for _, l := range strings.Split(string(old)[i:], "\n")[1:] {
			if strings.HasPrefix(l, "- ") {
				entries = append(entries, l)
			}
		}
	}
	what := itemID
	if mockups != "" {
		what += " " + mockups
	}
	entries = append(entries, fmt.Sprintf("- %s (%s): %s", time.Now().Format("2006-01-02"), what, cell(reply)))
	if len(entries) > maxTasteEntries {
		entries = entries[len(entries)-maxTasteEntries:]
	}
	if os.MkdirAll(filepath.Dir(p), 0o755) == nil {
		_ = writeAtomic(p, []byte(head+strings.Join(entries, "\n")+"\n"))
	}
}
