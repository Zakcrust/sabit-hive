package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Stage gates are checks the scheduler runs in Go, with no model call, when an item reaches a point the preset
// names (stage, status and optionally owner). A failing gate sends the item back with the reasons in a handoff
// row, so the next run starts from the exact failure. A passing gate is remembered for the item's current file
// content and not run again until the file changes.

// StageGate is one entry of a preset's "gates" list.
type StageGate struct {
	Stage  string `json:"stage"`
	Status string `json:"status"`          // the item status that triggers the gate (needs-review, ready)
	Owner  string `json:"owner,omitempty"` // optional: only when the item is handed to this owner
	// Checks run in order; the first failing one decides where the item goes. "name@role" sends a failure of that
	// check to role instead of ReturnTo (critique@swarm-critic: no critique yet, so the critic runs next).
	Checks []string `json:"checks"`
	// ReturnTo is the role a failed gate hands the item to. "@sender" is whoever wrote the newest handoff row.
	ReturnTo string `json:"returnTo"`
}

var knownChecks = map[string]bool{
	"design-research": true, "html-craft": true, "viewports": true, "copy-inventory": true,
	"critique": true, "critique-fixes": true, "variants": true,
}

func (g StageGate) validate(p *Preset) error {
	if !contains(p.allStages(), g.Stage) {
		return fmt.Errorf("gates: stage %q is not used by any pipeline", g.Stage)
	}
	if g.Status != "needs-review" && g.Status != "ready" {
		return fmt.Errorf("gates: status must be needs-review or ready, not %q", g.Status)
	}
	if g.ReturnTo == "" || len(g.Checks) == 0 {
		return fmt.Errorf("gates: a gate needs checks and returnTo")
	}
	for _, c := range g.Checks {
		name, _ := splitCheck(c)
		if strings.HasPrefix(name, "cmd:") {
			if err := cmdAllowed(strings.TrimPrefix(name, "cmd:")); err != nil {
				return fmt.Errorf("gates: %w", err)
			}
			continue
		}
		if !knownChecks[name] {
			return fmt.Errorf("gates: check %q is unknown", name)
		}
	}
	return nil
}

// splitCheck separates "critique@swarm-critic" into the check and the role a failure goes to.
func splitCheck(c string) (name, role string) {
	if strings.HasPrefix(c, "cmd:") {
		return c, ""
	}
	if i := strings.LastIndex(c, "@"); i > 0 {
		return c[:i], c[i+1:]
	}
	return c, ""
}

// gateFor returns the gate that applies to the item now, or nil.
func (p *Preset) gateFor(it Item) *StageGate {
	for i := range p.Gates {
		g := &p.Gates[i]
		if g.Stage == it.Stage && g.Status == it.Status && (g.Owner == "" || g.Owner == it.Owner) {
			return g
		}
	}
	return nil
}

// gateCtx is what a check looks at.
type gateCtx struct {
	ctx     context.Context
	root    string
	item    Item
	mockups []string // absolute MK-### folders the newest handoff row names
	timeout time.Duration
}

// gateResult is the outcome of one gate: the first failing check, where it sends the item, and its reasons.
type gateResult struct {
	Check  string
	To     string
	Issues []string
}

// runGate evaluates the checks in order and stops at the first that fails.
func (s *Sched) evalGate(ctx context.Context, it Item, g *StageGate) *gateResult {
	gc := gateCtx{ctx: ctx, root: s.Root, item: it, mockups: batchMockups(s.Root, it), timeout: time.Duration(s.Cfg.RunTimeoutMinutes) * time.Minute}
	for _, c := range g.Checks {
		name, role := splitCheck(c)
		if role != "" && !s.Roles[role] {
			continue // the role this check feeds does not exist in this project
		}
		var issues []string
		switch {
		case strings.HasPrefix(name, "cmd:"):
			if s.Cfg.CommandGates {
				issues = checkCmd(gc, strings.TrimPrefix(name, "cmd:"))
			}
		case name == "design-research":
			issues = researchIssues(s.Root)
		case name == "html-craft":
			issues = checkHTMLCraft(gc)
		case name == "viewports":
			issues = checkViewports(gc)
		case name == "copy-inventory":
			issues = checkCopyInventory(gc)
		case name == "critique":
			issues = checkCritiqueExists(gc)
		case name == "critique-fixes":
			issues = checkCritiqueFixes(gc)
		case name == "variants":
			issues = checkVariants(gc)
		}
		if len(issues) > 0 {
			to := role
			if to == "" {
				to = g.ReturnTo
			}
			if to == "@sender" {
				to = s.lastSender(it)
			}
			return &gateResult{Check: name, To: to, Issues: issues}
		}
	}
	return nil
}

// lastSender is the role of the newest handoff row that was not written by the scheduler or the user.
func (s *Sched) lastSender(it Item) string {
	for i := len(it.Handoffs) - 1; i >= 0; i-- {
		r := it.Handoffs[i]
		if len(r) < 2 {
			continue
		}
		if who := s.normRole(r[1]); s.Roles[who] && who != s.P.Router {
			return who
		}
	}
	return s.P.Router
}

// batchMockups lists the mockup folders named in the newest handoff row (or anywhere in the item if that row
// names none) that exist under docs/design/mockups.
func batchMockups(root string, it Item) []string {
	var ids []string
	seen := map[string]bool{}
	add := func(text string) {
		for _, id := range mockupID.FindAllString(text, -1) {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	if n := len(it.Handoffs); n > 0 {
		add(strings.Join(it.Handoffs[n-1], " "))
	}
	if len(ids) == 0 {
		for _, r := range it.Handoffs {
			add(strings.Join(r, " "))
		}
	}
	var out []string
	for _, id := range ids {
		m, _ := filepath.Glob(filepath.Join(root, "docs", "design", "mockups", id+"-*"))
		if d, err := os.Stat(filepath.Join(root, "docs", "design", "mockups", id)); err == nil && d.IsDir() {
			m = append(m, filepath.Join(root, "docs", "design", "mockups", id))
		}
		for _, p := range m {
			if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

func noMockups(gc gateCtx) []string {
	if len(gc.mockups) == 0 {
		return []string{"the newest handoff row names no MK-### folder that exists under docs/design/mockups; list the MK ids of the batch in the handoff row"}
	}
	return nil
}

/* ---------- cmd: run a command and require exit code 0 ---------- */

// blockedCmd lists commands a gate never runs, whatever a preset says.
var blockedCmd = []*regexp.Regexp{
	regexp.MustCompile(`\brm\s+-[a-zA-Z]*[rf]`),
	regexp.MustCompile(`\bgit\s+push\b.*(--force|-f\b)`),
	regexp.MustCompile(`\bgit\s+(reset\s+--hard|clean)\b`),
	regexp.MustCompile(`(^|\s)sudo\b`),
	regexp.MustCompile(`\b(drop|truncate)\s+(table|database)\b`),
	regexp.MustCompile(`[;&|><` + "`" + `$]`),
}

func cmdAllowed(cmd string) error {
	if strings.TrimSpace(cmd) == "" {
		return fmt.Errorf("cmd check is empty")
	}
	for _, re := range blockedCmd {
		if re.MatchString(strings.ToLower(cmd)) {
			return fmt.Errorf("cmd check %q is not allowed (destructive command or shell syntax)", cmd)
		}
	}
	return nil
}

// checkCmd runs the command without a shell in the project root. A make target in a project without a Makefile
// is skipped, so a preset gate does not fail a project that has no build.
func checkCmd(gc gateCtx, cmdline string) []string {
	if err := cmdAllowed(cmdline); err != nil {
		return []string{err.Error()}
	}
	argv := strings.Fields(cmdline)
	if argv[0] == "make" {
		if _, err := os.Stat(filepath.Join(gc.root, "Makefile")); err != nil {
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(gc.ctx, gc.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = gc.root
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	killTree(cmd)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	logRel := filepath.Join(".swarm", "gates", gc.item.ID+"-"+time.Now().Format("20060102-150405")+".log")
	_ = os.MkdirAll(filepath.Join(gc.root, ".swarm", "gates"), 0o755)
	_ = os.WriteFile(filepath.Join(gc.root, logRel), out, 0o644)
	return []string{fmt.Sprintf("`%s` failed (%v). Full output: %s. Last lines: %s", cmdline, err, logRel, lastLines(string(out), 8))}
}

/* ---------- html-craft ---------- */

var (
	fontFamilyRe   = regexp.MustCompile(`(?i)font-family\s*:\s*([^;}]+)`)
	emptyIconDivRe = regexp.MustCompile(`(?is)<(div|span|i)\b[^>]*class\s*=\s*["'][^"']*\b(icon|avatar|placeholder)[a-z0-9_-]*\b[^"']*["'][^>]*>\s*</(div|span|i)>`)
	cssBlockRe     = regexp.MustCompile(`(?is)\.(panel|card)\s*\{([^}]*)\}`)
	borderedPropRe = regexp.MustCompile(`(?i)border\s*:\s*1px\s+solid\b`)
	nestedCardRe   = regexp.MustCompile(`(?is)<div\b[^>]*class\s*=\s*["'][^"']*\bpanel\b[^"']*["'][^>]*>.*?<div\b[^>]*class\s*=\s*["'][^"']*\bcard\b`)
	slopEmojiRe    = regexp.MustCompile(`[👋📊💬⏰🚀✨🔥💡🎉✅❌⭐📈📉🔒💰]`)
	rootBlockRe    = regexp.MustCompile(`(?is):root\s*\{([^}]*)\}`)
	hexRe          = regexp.MustCompile(`#[0-9a-fA-F]{6}\b|#[0-9a-fA-F]{3}\b`)
	genericFonts   = map[string]bool{"serif": true, "sans-serif": true, "monospace": true, "system-ui": true, "cursive": true,
		"inherit": true, "initial": true, "ui-sans-serif": true, "ui-serif": true, "ui-monospace": true, "-apple-system": true}
)

// designTokens reads DESIGN.md: the font names and hex colors it declares. ok is false while it is a template.
func designTokens(root string) (text string, hexes map[string]bool, ok bool) {
	b, err := os.ReadFile(filepath.Join(root, "DESIGN.md"))
	if err != nil || strings.HasPrefix(strings.TrimSpace(string(b)), "<!-- STATUS: TEMPLATE") {
		return "", nil, false
	}
	hexes = map[string]bool{}
	for _, h := range hexRe.FindAllString(string(b), -1) {
		hexes[normHex(h)] = true
	}
	return strings.ToLower(string(b)), hexes, true
}

func normHex(h string) string {
	h = strings.ToLower(h)
	if len(h) == 4 {
		return "#" + string([]byte{h[1], h[1], h[2], h[2], h[3], h[3]})
	}
	return h
}

func htmlFiles(dir string) []string {
	var out []string
	_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && strings.HasSuffix(strings.ToLower(p), ".html") {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func checkHTMLCraft(gc gateCtx) []string {
	if v := noMockups(gc); v != nil {
		return v
	}
	design, hexes, haveDesign := designTokens(gc.root)
	var issues []string
	for _, dir := range gc.mockups {
		for _, f := range htmlFiles(dir) {
			raw, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			rel, _ := filepath.Rel(gc.root, f)
			for _, msg := range inspectHTMLCraft(string(raw), design, hexes, haveDesign) {
				issues = append(issues, rel+": "+msg)
			}
		}
	}
	return issues
}

// inspectHTMLCraft checks one document for the failure modes agents fall into most: the default font, empty icon
// boxes, emoji as icons, the stock palette, nested bordered containers, and colors or fonts DESIGN.md does not have.
func inspectHTMLCraft(html, design string, hexes map[string]bool, haveDesign bool) []string {
	var issues []string
	low := strings.ToLower(html)
	reported := map[string]bool{}
	for _, m := range fontFamilyRe.FindAllStringSubmatch(html, -1) {
		first := strings.TrimSpace(strings.Split(m[1], ",")[0])
		first = strings.ToLower(strings.Trim(first, `'" `))
		if first == "" || strings.HasPrefix(first, "var(") || genericFonts[first] || reported[first] {
			continue
		}
		if first == "inter" && !strings.Contains(design, "inter") {
			issues = append(issues, "uses Inter as the primary font; use the DESIGN.md font pairing")
			reported[first] = true
		} else if haveDesign && !strings.Contains(design, first) {
			issues = append(issues, fmt.Sprintf("font %q is not in DESIGN.md", first))
			reported[first] = true
		}
	}
	if emptyIconDivRe.MatchString(html) {
		issues = append(issues, "empty icon/avatar/placeholder element: use an inline <svg> or a label")
	}
	if strings.Contains(low, "#10b981") && (strings.Contains(low, "#f5f5f5") || strings.Contains(low, "#fafaf9")) {
		issues = append(issues, "stock palette #10B981 with #F5F5F5/#FAFAF9: use the DESIGN.md tokens")
	}
	bordered := map[string]bool{}
	for _, m := range cssBlockRe.FindAllStringSubmatch(html, -1) {
		if borderedPropRe.MatchString(m[2]) {
			bordered[strings.ToLower(m[1])] = true
		}
	}
	if bordered["panel"] && bordered["card"] && nestedCardRe.MatchString(html) {
		issues = append(issues, "nested bordered .panel > .card: keep one elevation layer")
	}
	if slopEmojiRe.MatchString(html) {
		issues = append(issues, "emoji used as an icon or decoration: use an inline <svg>")
	}
	if haveDesign && len(hexes) > 0 {
		var foreign []string
		for _, m := range rootBlockRe.FindAllStringSubmatch(html, -1) {
			for _, h := range hexRe.FindAllString(m[1], -1) {
				if n := normHex(h); !hexes[n] && !contains(foreign, n) {
					foreign = append(foreign, n)
				}
			}
		}
		if len(foreign) > 0 {
			issues = append(issues, "colors in :root that DESIGN.md does not declare: "+strings.Join(foreign, ", ")+" (add them to DESIGN.md first or use its tokens)")
		}
	}
	return issues
}

/* ---------- viewports: screenshots at 360, 768 and 1280 px ---------- */

var viewportShots = []struct{ file, size string }{
	{"360.png", "360,800"}, {"768.png", "768,1024"}, {"1280.png", "1280,800"},
}

// findChrome locates a headless Chrome or Chromium: SWARM_CHROME_BIN, PATH, then the Playwright cache that
// make browser-setup fills.
func findChrome() string {
	if p := os.Getenv("SWARM_CHROME_BIN"); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	for _, n := range []string{"google-chrome", "chromium", "chromium-browser", "chrome"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	home, _ := os.UserHomeDir()
	for _, pat := range []string{
		filepath.Join(home, ".cache", "ms-playwright", "chromium_headless_shell-*", "*", "chrome-headless-shell"),
		filepath.Join(home, ".cache", "ms-playwright", "chromium-*", "*", "chrome"),
		filepath.Join(home, "Library", "Caches", "ms-playwright", "chromium-*", "*", "Chromium.app", "Contents", "MacOS", "Chromium"),
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
	} {
		if m, _ := filepath.Glob(pat); len(m) > 0 {
			sort.Strings(m)
			return m[len(m)-1]
		}
	}
	return ""
}

// captureScreenshots renders index.html of a mockup folder at each viewport that has no screenshot yet.
func captureScreenshots(ctx context.Context, dir string) error {
	index := filepath.Join(dir, "index.html")
	if _, err := os.Stat(index); err != nil {
		return fmt.Errorf("%s has no index.html", filepath.Base(dir))
	}
	bin := findChrome()
	if bin == "" {
		return fmt.Errorf("no headless browser found: run make browser-setup or set SWARM_CHROME_BIN")
	}
	shots := filepath.Join(dir, "screenshots")
	if err := os.MkdirAll(shots, 0o755); err != nil {
		return err
	}
	for _, v := range viewportShots {
		out := filepath.Join(shots, v.file)
		if fi, err := os.Stat(out); err == nil && fi.Size() > 0 {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		cmd := exec.CommandContext(cctx, bin, "--headless=new", "--disable-gpu", "--no-sandbox", "--hide-scrollbars",
			"--window-size="+v.size, "--screenshot="+out, "file://"+index)
		killTree(cmd)
		err := cmd.Run()
		cancel()
		if err != nil {
			return fmt.Errorf("screenshot %s at %s: %v", filepath.Base(dir), v.file, err)
		}
	}
	return nil
}

// checkViewports takes the missing screenshots itself, then requires all three for every mockup in the batch.
func checkViewports(gc gateCtx) []string {
	if v := noMockups(gc); v != nil {
		return v
	}
	var issues []string
	for _, dir := range gc.mockups {
		captureErr := captureScreenshots(gc.ctx, dir)
		var missing []string
		for _, v := range viewportShots {
			if fi, err := os.Stat(filepath.Join(dir, "screenshots", v.file)); err != nil || fi.Size() == 0 {
				missing = append(missing, v.file)
			}
		}
		if len(missing) > 0 {
			msg := fmt.Sprintf("%s: missing screenshots/%s", filepath.Base(dir), strings.Join(missing, ", "))
			if captureErr != nil {
				msg += " (" + captureErr.Error() + ")"
			}
			issues = append(issues, msg)
		}
	}
	return issues
}

/* ---------- copy-inventory and Delivery Gate reports in notes.md ---------- */

func checkCopyInventory(gc gateCtx) []string {
	if v := noMockups(gc); v != nil {
		return v
	}
	var issues []string
	for _, dir := range gc.mockups {
		name := filepath.Base(dir)
		b, err := os.ReadFile(filepath.Join(dir, "notes.md"))
		if err != nil {
			issues = append(issues, name+": notes.md is missing")
			continue
		}
		text := string(b)
		if !hasTableAfter(text, "copy inventory") {
			issues = append(issues, name+": notes.md has no copy inventory table (antislop-extended-ux)")
		}
		low := strings.ToLower(text)
		if !strings.Contains(low, "delivery gate") {
			issues = append(issues, name+": notes.md has no antislop Delivery Gate report")
		}
	}
	return issues
}

// hasTableAfter reports whether a markdown table with at least one data row follows the first line that
// mentions marker.
func hasTableAfter(text, marker string) bool {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if !strings.Contains(strings.ToLower(l), marker) {
			continue
		}
		rows := 0
		for _, n := range lines[i+1:] {
			t := strings.TrimSpace(n)
			if strings.HasPrefix(t, "|") {
				if !regexp.MustCompile(`^\|[\s:|-]+\|$`).MatchString(t) {
					rows++
				}
				continue
			}
			if rows > 0 || strings.HasPrefix(t, "#") {
				break
			}
		}
		if rows >= 2 { // header and one data row
			return true
		}
	}
	return false
}

/* ---------- critique (written by swarm-critic) and critique-fixes ---------- */

func checkCritiqueExists(gc gateCtx) []string {
	if v := noMockups(gc); v != nil {
		return v
	}
	var issues []string
	for _, dir := range gc.mockups {
		if _, err := os.Stat(filepath.Join(dir, "critique.md")); err != nil {
			issues = append(issues, filepath.Base(dir)+": no critique.md yet")
		}
	}
	if len(issues) > 0 {
		return []string{"independent critique needed: " + strings.Join(issues, "; ") +
			". Audit every mockup of the batch and write critique.md in each MK folder (see your prompt)"}
	}
	return nil
}

var critiqueFailRe = regexp.MustCompile(`(?i)(?:❌\s*)?\bFAIL\b\s*[:\-–—]\s*(.+)`)

var critiqueStopwords = map[string]bool{
	"with": true, "from": true, "that": true, "this": true, "into": true, "missing": true, "the": true, "and": true,
	"for": true, "critical": true, "states": true, "items": true, "violations": true, "ensure": true, "enforced": true,
	"complete": true, "incomplete": true, "should": true, "must": true, "does": true, "have": true, "there": true,
}

var wordSplitRe = regexp.MustCompile(`[^a-z0-9]+`)

// checkCritiqueFixes requires every FAIL in a mockup's critique.md to be answered in the "## Critique fixes"
// section of its notes.md: a FAIL whose keywords do not appear there was not fixed.
func checkCritiqueFixes(gc gateCtx) []string {
	var issues []string
	for _, dir := range gc.mockups {
		raw, err := os.ReadFile(filepath.Join(dir, "critique.md"))
		if err != nil {
			continue
		}
		var fails []string
		for _, l := range strings.Split(string(raw), "\n") {
			if m := critiqueFailRe.FindStringSubmatch(l); m != nil {
				if t := strings.TrimRight(strings.TrimSpace(m[1]), "*` "); t != "" {
					fails = append(fails, t)
				}
			}
		}
		if len(fails) == 0 {
			continue
		}
		notes, _ := os.ReadFile(filepath.Join(dir, "notes.md"))
		fixes := " " + strings.Join(wordSplitRe.Split(strings.ToLower(strings.Join(section(string(notes), "Critique fixes"), " ")), -1), " ") + " "
		name := filepath.Base(dir)
		if strings.TrimSpace(fixes) == "" {
			issues = append(issues, fmt.Sprintf("%s: critique.md has %d FAIL findings and notes.md has no ## Critique fixes section", name, len(fails)))
			continue
		}
		for _, f := range fails {
			terms := critiqueKeywords(f)
			if len(terms) == 0 {
				continue
			}
			hits := 0
			for _, t := range terms {
				if strings.Contains(fixes, " "+t) {
					hits++
				}
			}
			need := 1
			if len(terms) >= 3 {
				need = 2
			}
			if hits < need {
				issues = append(issues, fmt.Sprintf("%s: critique FAIL %q is not addressed in ## Critique fixes", name, clip(f, 120)))
			}
		}
	}
	return issues
}

func critiqueKeywords(title string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range wordSplitRe.Split(strings.ToLower(title), -1) {
		if len(w) < 4 || critiqueStopwords[w] || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
		if len(out) == 6 {
			break
		}
	}
	return out
}

/* ---------- variants: divergent directions before the design system is locked ---------- */

var (
	cssLayoutRe = regexp.MustCompile(`(?i)(display\s*:\s*(?:grid|flex)|grid-template-columns\s*:[^;}]+|grid-template-areas\s*:[^;}]+|flex-direction\s*:[^;}]+|max-width\s*:[^;}]+|position\s*:\s*(?:sticky|fixed))`)
	htmlTagRe   = regexp.MustCompile(`(?i)<(section|article|header|nav|aside|main|footer|div|button|table|form)\b`)
)

// layoutFingerprint is a coarse structural signature: the layout declarations and how many of each structural
// element a page has. A recolored or re-fonted copy of the same wireframe gets the same fingerprint.
func layoutFingerprint(html string) string {
	props := cssLayoutRe.FindAllString(html, -1)
	norm := make([]string, 0, len(props))
	for _, p := range props {
		norm = append(norm, strings.Join(strings.Fields(strings.ToLower(p)), ""))
	}
	sort.Strings(norm)
	norm = uniqStrings(norm)
	counts := map[string]int{}
	for _, m := range htmlTagRe.FindAllStringSubmatch(html, -1) {
		counts[strings.ToLower(m[1])]++
	}
	var parts []string
	for k, v := range counts {
		parts = append(parts, fmt.Sprintf("%s%d", k, min(v/3, 9)))
	}
	sort.Strings(parts)
	return strings.Join(norm, "|") + "#" + strings.Join(parts, ",")
}

func uniqStrings(s []string) []string {
	var out []string
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}

// variantDirs returns the variant HTML files of a mockup folder (variants/*.html).
func variantFiles(dir string) []string {
	m, _ := filepath.Glob(filepath.Join(dir, "variants", "*.html"))
	sort.Strings(m)
	return m
}

func distinctVariants(files []string) int {
	seen := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		seen[layoutFingerprint(string(b))] = true
	}
	return len(seen)
}

// checkVariants: before the design system is locked, the batch must offer at least two layouts that really
// differ (variants/ in at least one MK folder). Variants present at any time must not be clones of each other.
func checkVariants(gc gateCtx) []string {
	if v := noMockups(gc); v != nil {
		return v
	}
	var issues []string
	offered := false
	for _, dir := range gc.mockups {
		files := variantFiles(dir)
		if len(files) == 0 {
			continue
		}
		offered = true
		if d := distinctVariants(files); d < 2 || d < len(files) {
			issues = append(issues, fmt.Sprintf("%s: %d variants but only %d distinct layouts; change the layout geometry, not only colors and fonts", filepath.Base(dir), len(files), d))
		}
	}
	if !offered && !designSystemLocked(gc.root) {
		issues = append(issues, "no design system is locked yet, so this batch must offer 2 or 3 divergent directions: put them in variants/variant-a.html, variant-b.html (and variant-c.html) of the batch's main MK folder, and build index.html from the one you recommend")
	}
	return issues
}
