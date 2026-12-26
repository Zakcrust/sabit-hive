package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

const designDoc = "# DESIGN.md\n\n- Surface mode: Operate\n- Density: compact\n\nFonts: Fraunces, Public Sans.\n\n| `--color-bg` | #faf7f2 | page |\n| `--color-accent` | #1f4e79 | action |\n"

func TestInspectHTMLCraft(t *testing.T) {
	design := strings.ToLower(designDoc)
	hexes := map[string]bool{"#faf7f2": true, "#1f4e79": true}
	clean := `<style>:root{--bg:#faf7f2;--accent:#1f4e79} body{font-family:"Public Sans",sans-serif} h1{font-family:Fraunces,serif}</style><div class="icon"><svg viewBox="0 0 24 24"></svg></div>`
	if got := inspectHTMLCraft(clean, design, hexes, true); len(got) != 0 {
		t.Fatalf("clean page flagged: %v", got)
	}
	slop := `<style>:root{--bg:#f5f5f5;--ok:#10b981} body{font-family:Inter,sans-serif} .panel{border:1px solid #ddd} .card{border:1px solid #eee}</style>
<div class="panel"><div class="card"><span class="icon-user"></span> 🚀 Launch</div></div>`
	got := strings.Join(inspectHTMLCraft(slop, design, hexes, true), "\n")
	for _, want := range []string{"Inter", "empty icon", "stock palette", "nested bordered", "emoji", "#f5f5f5"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
	if got := inspectHTMLCraft(`<style>body{font-family:Inter}</style>`, "fonts: inter", nil, true); len(got) != 0 {
		t.Errorf("Inter declared in DESIGN.md is allowed: %v", got)
	}
}

func TestLayoutFingerprintCatchesRecoloredClones(t *testing.T) {
	a := `<style>main{display:grid;grid-template-columns:240px 1fr;color:#111}</style><main><nav></nav><section></section><section></section></main>`
	recolored := strings.ReplaceAll(strings.ReplaceAll(a, "#111", "#f0a"), "color", "color")
	other := `<style>main{display:flex;flex-direction:column;max-width:72ch}</style><header></header><main><article></article></main>`
	if layoutFingerprint(a) != layoutFingerprint(recolored) {
		t.Fatal("a recolored copy must have the same fingerprint")
	}
	if layoutFingerprint(a) == layoutFingerprint(other) {
		t.Fatal("different layouts must differ")
	}
}

func TestCritiqueFixesMatchesEveryFail(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "docs", "design", "mockups", "MK-001-list")
	writeFile(t, filepath.Join(dir, "critique.md"), "## Accessibility\n- FAIL: focus ring missing on .nav a\n- PASS: contrast 7.1:1\n## Craft\n- FAIL: tabular numerals missing in .amount column\n")
	writeFile(t, filepath.Join(dir, "notes.md"), "# MK-001\n\n## Critique fixes\n- Added a focus ring to .nav a (2px accent outline).\n")
	gc := gateCtx{root: root, mockups: []string{dir}}
	got := checkCritiqueFixes(gc)
	if len(got) != 1 || !strings.Contains(got[0], "tabular numerals") {
		t.Fatalf("the unanswered FAIL must be named: %v", got)
	}
	writeFile(t, filepath.Join(dir, "notes.md"), "## Critique fixes\n- focus ring on .nav a\n- .amount column uses tabular-nums numerals\n")
	if got := checkCritiqueFixes(gc); len(got) != 0 {
		t.Fatalf("all answered: %v", got)
	}
}

func TestCmdGateBlocksDestructiveAndShellSyntax(t *testing.T) {
	for _, bad := range []string{"rm -rf /", "git push --force", "sudo make", "make verify && rm x", "git reset --hard", "echo $HOME"} {
		if cmdAllowed(bad) == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
	for _, ok := range []string{"make verify", "make trace-check", "go vet ./..."} {
		if err := cmdAllowed(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	p := defaultPreset()
	cp := *p
	cp.Gates = []StageGate{{Stage: "verify", Status: "ready", Checks: []string{"cmd:rm -rf docs"}, ReturnTo: "@sender"}}
	if err := cp.validate(); err == nil {
		t.Fatal("a preset with a destructive gate command must not load")
	}
	cp.Gates = []StageGate{{Stage: "verify", Status: "ready", Checks: []string{"nope"}, ReturnTo: "x"}}
	if err := cp.validate(); err == nil {
		t.Fatal("an unknown check must not load")
	}
}

// mockupItem writes a mockup batch handed to the PO for review, and returns the item path.
func mockupItem(t *testing.T, root string) string {
	p := filepath.Join(root, "docs", "backlog", "BL-960-screens.md")
	writeFile(t, p, "---\nid: BL-960\ntitle: Screens\nstage: mockup\nowner: swarm-po\nstatus: needs-review\n---\n\n## Artifacts\n- Mockups: `MK-001`\n\n## Handoff log\n| Date | From | To | Done | Next agent must know |\n|---|---|---|---|---|\n| 2026-01-01 | swarm-ux | swarm-po | MK-001 done | review |\n\n## Questions\n| # | From | To | Question | Answer | State |\n|---|---|---|---|---|---|\n| | | | | | |\n")
	return p
}

func goodMockup(t *testing.T, root string) string {
	dir := filepath.Join(root, "docs", "design", "mockups", "MK-001-list")
	writeFile(t, filepath.Join(dir, "index.html"), `<style>:root{--bg:#faf7f2}</style><main></main>`)
	writeFile(t, filepath.Join(dir, "notes.md"), "Status: draft\n\nCopy inventory:\n\n| Location | Text | Role | Words | Why |\n|---|---|---|---|---|\n| h1 | Orders | title | 1 | names the page |\n\nDelivery Gate: PASS\n")
	for _, f := range []string{"360.png", "768.png", "1280.png"} {
		writeFile(t, filepath.Join(dir, "screenshots", f), "png")
	}
	writeFile(t, filepath.Join(dir, "variants", "variant-a.html"), `<style>main{display:grid;grid-template-columns:1fr 2fr}</style><main><aside></aside></main>`)
	writeFile(t, filepath.Join(dir, "variants", "variant-b.html"), `<style>main{display:flex;flex-direction:column}</style><header></header><main></main>`)
	return dir
}

func gateSched(t *testing.T) (*Sched, string) {
	root := repo(t)
	s := startSched(t, root, defaultConfig(), "happy")
	s.Roles["swarm-ux"] = true
	s.Roles["swarm-critic"] = true
	cp := *s.P
	cp.ReviewGate = &ReviewGate{Stage: "mockup", Role: "swarm-ux"} // E8 without the research check, which has its own tests
	cp.Gates = []StageGate{{Stage: "mockup", Status: "needs-review", Checks: []string{"html-craft", "viewports", "copy-inventory", "variants", "critique@swarm-critic", "critique-fixes"}, ReturnTo: "swarm-ux"}}
	s.P = &cp
	writeFile(t, filepath.Join(root, "DESIGN.md"), designDoc)
	return s, root
}

func TestMockupGateSendsCraftFailureBackToUX(t *testing.T) {
	s, root := gateSched(t)
	p := mockupItem(t, root)
	dir := goodMockup(t, root)
	writeFile(t, filepath.Join(dir, "index.html"), `<style>body{font-family:Inter}</style><span class="avatar"></span>`)
	s.Tick(context.Background())
	s.wg.Wait()
	b, _ := os.ReadFile(p)
	fm := frontMatter(string(b))
	if fm["owner"] != "swarm-ux" || fm["status"] != "ready" || !strings.Contains(string(b), "Gate html-craft failed") || !strings.Contains(string(b), "Inter") {
		t.Fatalf("craft failure must go back to swarm-ux with the reason: %v\n%s", fm, b)
	}
}

func TestMockupGateRoutesToCriticThenToReview(t *testing.T) {
	s, root := gateSched(t)
	p := mockupItem(t, root)
	dir := goodMockup(t, root)
	s.Tick(context.Background())
	s.wg.Wait()
	b, _ := os.ReadFile(p)
	if fm := frontMatter(string(b)); fm["owner"] != "swarm-critic" || fm["status"] != "ready" {
		t.Fatalf("a batch without a critique goes to swarm-critic: %v\n%s", fm, b)
	}

	// The critic found a FAIL that notes.md answers: the batch passes and reaches the user (E8).
	writeFile(t, filepath.Join(dir, "critique.md"), "## Craft\n- FAIL: focus ring missing on buttons\n")
	notes, _ := os.ReadFile(filepath.Join(dir, "notes.md"))
	writeFile(t, filepath.Join(dir, "notes.md"), string(notes)+"\n## Critique fixes\n- Buttons now have a focus ring.\n")
	mockupItem(t, root)
	s.Tick(context.Background()) // gate passes
	s.wg.Wait()
	s.Tick(context.Background()) // decide: E8
	s.wg.Wait()
	b, _ = os.ReadFile(p)
	if fm := frontMatter(string(b)); fm["status"] != "escalated" || !strings.HasPrefix(fm["escalation"], "E8") {
		t.Fatalf("a batch that passes its gate goes to the user: %v\n%s", fm, b)
	}
}

func TestVariantsRequiredUntilTheDesignSystemIsLocked(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "docs", "design", "mockups", "MK-002-x")
	writeFile(t, filepath.Join(dir, "index.html"), "<main></main>")
	gc := gateCtx{root: root, mockups: []string{dir}}
	if got := checkVariants(gc); len(got) == 0 {
		t.Fatal("the first batch must offer variants")
	}
	writeFile(t, filepath.Join(dir, "variants", "variant-a.html"), `<style>main{display:grid}</style><main></main>`)
	writeFile(t, filepath.Join(dir, "variants", "variant-b.html"), `<style>main{display:grid}</style><main style="color:red"></main>`)
	if got := checkVariants(gc); len(got) == 0 || !strings.Contains(got[0], "distinct") {
		t.Fatalf("clones must fail: %v", got)
	}
	os.RemoveAll(filepath.Join(dir, "variants"))
	writeFile(t, filepath.Join(root, designSystemRel), strings.Repeat("locked tokens ", 10))
	if got := checkVariants(gc); len(got) != 0 {
		t.Fatalf("after the lock no variants are needed: %v", got)
	}
}

func TestDesignSystemLockAndTasteMemory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "DESIGN.md"), designDoc)
	dir := filepath.Join(root, "docs", "design", "mockups", "MK-001-list")
	writeFile(t, filepath.Join(dir, "index.html"), `<link href="https://fonts.googleapis.com/css2?family=Fraunces" rel="stylesheet"><style>:root{
  --bg: #faf7f2;
  --accent: #1f4e79;
}</style>`)
	writeFile(t, filepath.Join(dir, "notes.md"), "Status: draft\n")
	if p := lockDesignSystem(root, "BL-1", []string{dir}); p != "" {
		t.Fatal("an unapproved mockup must not be locked")
	}
	writeFile(t, filepath.Join(dir, "notes.md"), "Status: approved\n")
	if p := lockDesignSystem(root, "BL-1", []string{dir}); p != designSystemRel {
		t.Fatalf("lock: %q", p)
	}
	b, _ := os.ReadFile(filepath.Join(root, designSystemRel))
	for _, want := range []string{"--accent: #1f4e79;", "fonts.googleapis.com", "Surface mode: Operate", "density: compact", "MK-001-list"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("want %q in\n%s", want, b)
		}
	}
	if p := lockDesignSystem(root, "BL-2", []string{dir}); p != "" {
		t.Fatal("the lock is written once")
	}

	rememberTaste(root, "BL-1", "MK-001", "Approved.")
	if _, err := os.Stat(filepath.Join(root, tasteRel)); err == nil {
		t.Fatal("a plain approval is not feedback")
	}
	rememberTaste(root, "BL-1", "MK-001", "Less shadow,\nbigger numbers")
	rememberTaste(root, "BL-2", "", "No serif in tables")
	tb, _ := os.ReadFile(filepath.Join(root, tasteRel))
	if !strings.Contains(string(tb), "(BL-1 MK-001): Less shadow, bigger numbers") || !strings.Contains(string(tb), "No serif in tables") {
		t.Fatalf("taste:\n%s", tb)
	}
}

func TestQuestionHopsEscalate(t *testing.T) {
	root := repo(t)
	cfg := defaultConfig()
	cfg.MaxQuestionHops = 1
	s := startSched(t, root, cfg, "stuck")
	p := filepath.Join(root, "docs", "backlog", "BL-970-q.md")
	writeFile(t, p, "---\nid: BL-970\ntitle: Q\nstage: api\nowner: swarm-architect\nstatus: blocked\n---\n\n## Handoff log\n| Date | From | To | Done | Next agent must know |\n|---|---|---|---|---|\n| | | | | |\n\n## Questions\n| # | From | To | Question | Answer | State |\n|---|---|---|---|---|---|\n| Q1 | swarm-architect | swarm-ba | ? | | open |\n")
	drive(t, s, 2)
	if fm := frontMatter(mustRead(t, p)); fm["status"] != "escalated" || !strings.Contains(fm["escalation"], "question rounds") {
		t.Fatalf("a second question round must escalate: %v", fm)
	}
}

func TestRunBriefStatesScopeDesignAndLastError(t *testing.T) {
	root := repo(t)
	s := startSched(t, root, defaultConfig(), "happy")
	writeFile(t, filepath.Join(root, ".kiro", "agents", "swarm-ux.json"), `{"permissions":{"rules":[{"capability":"fs_write","match":["DESIGN.md","docs/design/**"],"effect":"allow"},{"capability":"fs_write","match":["**"],"effect":"deny"}]}}`)
	p := mockupItem(t, root)
	it, _ := readItem(root, strings.TrimPrefix(p, root+"/"))
	it.Stage = "mockup"
	s.lastErr[it.ID] = "run timed out"
	got := s.runBrief(it, Action{Agent: "swarm-ux", Mode: "work"})
	for _, want := range []string{"You may write only: DESIGN.md, docs/design/**", "MK-001", "No design system is locked", "previous run on this item failed: run timed out"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in\n%s", want, got)
		}
	}
	writeFile(t, filepath.Join(root, tasteRel), "## Learned feedback\n- x\n")
	writeFile(t, filepath.Join(root, designSystemRel), strings.Repeat("locked ", 20))
	got = s.runBrief(it, Action{Agent: "swarm-ux", Mode: "work"})
	if !strings.Contains(got, "design system is locked") || !strings.Contains(got, "TASTE.md") {
		t.Errorf("brief after lock:\n%s", got)
	}
}

func TestKiroSessionIsParsedAndResumed(t *testing.T) {
	f, err := os.Open("testdata/kiro-stream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	res := parseKiroStream(f, Event{}, func(Event) {})
	if res.SessionID != "s" {
		t.Fatalf("session id %q", res.SessionID)
	}
	s := &Sched{Cfg: Config{ResumeSessions: true}, sessions: map[string]*sessionState{}}
	it := Item{ID: "BL-1", Stage: "build"}
	spec := RunSpec{Agent: "swarm-frontend"}
	for i := 0; i < maxSessionTurns; i++ {
		s.resumeFor(&spec, it)
		if (i == 0) != (spec.ResumeID == "") {
			t.Fatalf("run %d resume %q", i, spec.ResumeID)
		}
		s.noteSession(spec, it, RunResult{OK: true, SessionID: "abc"})
		spec.ResumeID = ""
	}
	s.resumeFor(&spec, it)
	if spec.ResumeID != "" {
		t.Fatal("a session is rotated after maxSessionTurns runs")
	}
	s.noteSession(spec, it, RunResult{OK: true, SessionID: "abc"})
	it.Stage = "verify"
	s.resumeFor(&spec, it)
	if spec.ResumeID != "" {
		t.Fatal("a new stage starts cold")
	}
	if a := kiroArgs(RunSpec{Agent: "a", Task: "t", ResumeID: "abc"}); strings.Join(a, " ") != "chat --agent a --output-format stream-json --trust-workspace --resume-id abc t" {
		t.Fatalf("args %v", a)
	}
}

func TestEfficiencyFold(t *testing.T) {
	e := efficiency([]Event{
		{Kind: "run_start", Detail: strings.Repeat("x", 2048), Status: "resumed"},
		{Kind: "run_end", Credits: 1.5},
		{Kind: "run_end", Status: "failed", Credits: 0.5},
		{Kind: "gate", Status: "passed"},
		{Kind: "gate", Status: "failed"},
		{Kind: "handoff", From: "swarm-scheduler"},
		{Kind: "handoff", From: "swarm-ux"},
	})
	if e.Runs != 2 || e.FailedRuns != 1 || e.ResumedRuns != 1 || e.Credits != 2 || e.GatesPassed != 1 || e.GatesFailed != 1 || e.CodeDecisions != 2 || e.MedianTaskKB != 2 {
		t.Fatalf("%+v", e)
	}
}

func TestVerifyGateSendsFailureToTheDeveloper(t *testing.T) {
	root := repo(t)
	s := startSched(t, root, defaultConfig(), "happy")
	s.Roles["swarm-qa"] = true
	cp := *s.P
	cp.Gates = []StageGate{{Stage: "verify", Status: "ready", Owner: "swarm-qa", Checks: []string{"cmd:make verify"}, ReturnTo: "@sender"}}
	s.P = &cp
	writeFile(t, filepath.Join(root, "Makefile"), "verify:\n\t@echo lint failed: frontend/src/x.ts; exit 1\n")
	p := filepath.Join(root, "docs", "backlog", "BL-980-v.md")
	writeFile(t, p, "---\nid: BL-980\ntitle: V\nstage: verify\nowner: swarm-qa\nstatus: ready\n---\n\n## Handoff log\n| Date | From | To | Done | Next agent must know |\n|---|---|---|---|---|\n| 2026-01-01 | swarm-frontend | swarm-qa | built | verify |\n")
	s.Tick(context.Background())
	s.wg.Wait()
	b := mustRead(t, p)
	if fm := frontMatter(b); fm["owner"] != "swarm-frontend" || fm["status"] != "ready" || !strings.Contains(b, "lint failed: frontend/src/x.ts") {
		t.Fatalf("a failing verify goes back to the developer before QA runs: %v\n%s", fm, b)
	}
	logs, _ := filepath.Glob(filepath.Join(root, ".swarm", "gates", "BL-980-*.log"))
	if len(logs) != 1 {
		t.Fatalf("the full output is kept: %v", logs)
	}
	// Passing: QA runs, and the gate is not run again for the same file content.
	writeFile(t, filepath.Join(root, "Makefile"), "verify:\n\t@true\n")
	writeFile(t, p, strings.Replace(b, "owner: swarm-frontend", "owner: swarm-qa", 1))
	s.Tick(context.Background())
	s.wg.Wait()
	it, _ := readItem(root, "docs/backlog/BL-980-v.md")
	if s.gatePassed["BL-980"] != it.Hash {
		t.Fatal("the pass is remembered for this content")
	}
}

func TestApprovedFirstBatchLocksTheDesignSystem(t *testing.T) {
	root := repo(t)
	s := startSched(t, root, defaultConfig(), "happy")
	dir := filepath.Join(root, "docs", "design", "mockups", "MK-001-list")
	writeFile(t, filepath.Join(dir, "index.html"), "<style>:root{--bg:#faf7f2}</style>")
	writeFile(t, filepath.Join(dir, "notes.md"), "Status: approved\n")
	before := Item{ID: "BL-990", Stage: "mockup", Path: "docs/backlog/BL-990-x.md",
		Handoffs: []Row{{"2026-01-01", "user", "swarm-po", "Answered escalation: E8: Mockup review. MK-001 ready", "approved"}}}
	writeFile(t, filepath.Join(root, before.Path), "---\nid: BL-990\ntitle: X\nstage: api\nowner: swarm-architect\nstatus: ready\n---\n")
	s.afterRun(before, RunResult{OK: true})
	if !designSystemLocked(root) || !strings.Contains(mustRead(t, filepath.Join(root, designSystemRel)), "--bg:#faf7f2") {
		t.Fatal("approving the first batch must lock the design system")
	}
}

func TestStderrReasonDropsLogChatter(t *testing.T) {
	in := "Cannot open directory /x/ssl/certs to load OpenSSL certificates.\n[ERROR] (node:2943333) ExperimentalWarning: SQLite is an experimental feature\n(Use `node --trace-warnings ...` to show where the warning was created)\n[INFO] fs.workflow.recipes.readDir.ok {}\nError: auth token expired\n[INFO] more\n"
	if got := stderrReason(in); got != "Error: auth token expired" {
		t.Fatalf("got %q", got)
	}
}

func TestUsageLimitPausesEveryProjectAndCountsNothing(t *testing.T) {
	m := testManager(t)
	fake, _ := filepath.Abs("testdata/fake-kiro.py")
	t.Setenv("SWARM_KIRO_BIN", fake)
	t.Setenv("FAKE_SCENARIO", "limit")
	m.NewRunner = func(root string) Runner { return newKiroRunner(root) }
	a, err := m.Create("quota-a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Create("quota-b")
	if err != nil {
		t.Fatal(err)
	}
	waitSetup(t, a)
	waitSetup(t, b)
	m.stop(a)
	m.stop(b)
	p := filepath.Join(a.Root, "docs", "backlog", "BL-001-x.md")
	writeFile(t, p, "---\nid: BL-001\ntitle: X\nstage: userdocs\nowner: swarm-tech-writer\nstatus: ready\n---\n\n## Handoff log\n| Date | From | To | Done | Next agent must know |\n|---|---|---|---|---|\n| | | | | |\n")
	drive(t, a.S, 5)
	runs := 0
	var end Event
	for _, e := range a.S.Hub.Since(0, 0) {
		if e.Kind == "run_start" {
			runs++
		}
		if e.Kind == "run_end" {
			end = e
		}
	}
	if runs != 1 {
		t.Fatalf("after the limit no further run may start: %d runs", runs)
	}
	if !strings.Contains(end.Text, "monthly usage limit") || strings.Contains(end.Text, "ExperimentalWarning") || strings.Contains(end.Text, "MCP server") {
		t.Fatalf("the run must report Kiro's own reason: %q", end.Text)
	}
	if fm := frontMatter(mustRead(t, p)); fm["status"] != "ready" || a.S.attempts["BL-001"] != 0 {
		t.Fatalf("the item must not be blamed: %v attempts %d", fm, a.S.attempts["BL-001"])
	}
	for _, pr := range []*Project{a, b} {
		pr.S.mu.Lock()
		paused, why := pr.S.paused, pr.S.pauseReason
		pr.S.mu.Unlock()
		if !paused || !strings.HasPrefix(why, "E6: the agent CLI's usage limit") {
			t.Fatalf("%s must be paused with E6: %v %q", pr.Name, paused, why)
		}
	}
}
