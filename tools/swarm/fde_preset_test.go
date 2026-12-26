package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFDEPreset(t *testing.T) {
	hive, _ := filepath.Abs(hiveRepo)
	base, err := loadPreset(hive, "software-engineering")
	if err != nil {
		t.Fatal(err)
	}
	p, err := loadPreset(hive, "software-engineering-fde")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.defPipeline().Stages, ","); got != "discover,recon,"+strings.Join(base.defPipeline().Stages, ",") {
		t.Fatalf("spec stages %s", got)
	}
	if p.Router != base.Router || p.Executor != base.Executor || !p.Database || p.Template != "." || p.ReviewGate == nil || p.ReviewGate.Stage != "mockup" {
		t.Fatalf("preset must keep the base team, template and gates: %+v", p)
	}
	if !p.answersToRouter("E9: Discovery questions. 1) ...") || p.answersToRouter("E1: deploy") || base.answersToRouter("E9: x") || !base.answersToRouter("E8: Mockup review") {
		t.Fatal("E9 must go to the router in this preset only, E8 in both")
	}
	for _, stage := range []string{"discover", "recon"} {
		if g := p.guidance(Item{Kind: "spec", Stage: stage}, Action{Mode: "work"}); g == "" {
			t.Errorf("no guidance for %s", stage)
		}
	}
	// every agent of the base team exists here, its prompt starts with the base prompt, and the extra write scopes are there
	base_, _ := filepath.Glob(filepath.Join(hive, ".kiro", "agents", "swarm-*.json"))
	if len(base_) != 10 {
		t.Fatalf("base agents %d", len(base_))
	}
	for _, f := range base_ {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		bp := mustRead(t, filepath.Join(hive, ".kiro", "agents", "prompts", name+".md"))
		fp := mustRead(t, filepath.Join(hive, "presets", "software-engineering-fde", "agents", "prompts", name+".md"))
		if !strings.HasPrefix(fp, strings.TrimRight(bp, "\n")) {
			t.Errorf("%s: the FDE prompt does not start with the base prompt (run presets/software-engineering-fde/sync.py)", name)
		}
		var def struct {
			Name      string   `json:"name"`
			Prompt    string   `json:"prompt"`
			Tools     []string `json:"tools"`
			Resources []string `json:"resources"`
		}
		if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(hive, "presets", "software-engineering-fde", "agents", name+".json"))), &def); err != nil || def.Name != name || def.Prompt != "file://./prompts/"+name+".md" {
			t.Errorf("%s definition %+v %v", name, def, err)
		}
		for _, r := range def.Resources {
			rel := strings.TrimPrefix(r, "file://")
			if rel == r {
				continue
			}
			_, e1 := os.Stat(filepath.Join(hive, rel))
			_, e2 := os.Stat(filepath.Join(hive, "presets", "software-engineering-fde", "overlay", rel))
			if e1 != nil && e2 != nil {
				t.Errorf("%s resource %s exists in neither the template nor the overlay", name, r)
			}
		}
	}
	scopes := map[string][]string{"swarm-po": {"docs/discovery/**"}, "swarm-architect": {"docs/recon/**", "docs/integrations/**"}, "swarm-qa": {"docs/verification/**"}, "swarm-tech-writer": {"docs/handoff/**"}}
	for role, want := range scopes {
		var def struct {
			Permissions struct {
				Rules []struct {
					Capability string   `json:"capability"`
					Match      []string `json:"match"`
					Exclude    []string `json:"exclude"`
					Effect     string   `json:"effect"`
				} `json:"rules"`
			} `json:"permissions"`
		}
		json.Unmarshal([]byte(mustRead(t, filepath.Join(hive, "presets", "software-engineering-fde", "agents", role+".json"))), &def)
		allowed, excluded := map[string]bool{}, map[string]bool{}
		for _, r := range def.Permissions.Rules {
			if r.Capability != "fs_write" {
				continue
			}
			for _, m := range r.Match {
				if r.Effect == "allow" {
					allowed[m] = true
				}
			}
			for _, m := range r.Exclude {
				excluded[m] = true
			}
		}
		for _, w := range want {
			if !allowed[w] || !excluded[w] {
				t.Errorf("%s cannot write %s (allow %v, excluded from the deny rule %v)", role, w, allowed[w], excluded[w])
			}
		}
	}
	if b := mustRead(t, filepath.Join(hive, "presets", "software-engineering-fde", "agents", "swarm-qa.json")); !strings.Contains(b, `"make live-verify*"`) {
		t.Error("QA cannot run make live-verify")
	}
	if b := mustRead(t, filepath.Join(hive, "presets", "software-engineering-fde", "agents", "swarm-architect.json")); !strings.Contains(b, `"web_fetch"`) {
		t.Error("the architect cannot read outside documentation for recon")
	}
	tpl := parseItem("t.md", []byte(mustRead(t, filepath.Join(hive, "presets", "software-engineering-fde", "overlay", "docs", "backlog", "_template.md"))))
	if tpl.Kind != "spec" || tpl.Stage != "spec" || len(tpl.Handoffs) != 0 {
		t.Fatalf("backlog template %+v", tpl)
	}
}

func TestFDEPresetIsInSyncWithTheBase(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found")
	}
	hive, _ := filepath.Abs(hiveRepo)
	out, err := exec.Command(py, filepath.Join(hive, "presets", "software-engineering-fde", "sync.py"), "--check").CombinedOutput()
	if err != nil {
		t.Fatalf("generated FDE files are stale; run python3 presets/software-engineering-fde/sync.py\n%s", out)
	}
}

func TestFDEScripts(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found")
	}
	hive, _ := filepath.Abs(hiveRepo)
	m, _ := filepath.Glob(filepath.Join(hive, "presets", "software-engineering-fde", "test", "*.test.mjs"))
	out, err := exec.Command(node, append([]string{"--test"}, m...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s", out)
	}
}

func TestFDEProjectGetsTheTemplateAndTheOverlay(t *testing.T) {
	m := testManager(t)
	p, err := m.CreateWith("fde-shop", "software-engineering-fde")
	if err != nil {
		t.Fatal(err)
	}
	defer m.stop(p)
	for _, rel := range []string{"backend/cmd/api/main.go", "frontend/package.json", "AGENTS.md", ".agents/docs/autonomy.md", "Makefile",
		"fde.mk", "scripts/live-verify.mjs", "scripts/recon-survey.mjs", "scripts/integration-check.mjs", ".agents/docs/fde.md", ".agents/docs/integrations.md",
		".agents/workflows/00-discover.md", ".agents/workflows/04b-live-verify.md", "docs/discovery/_template.md", "docs/verification/_example.json"} {
		if _, err := os.Stat(filepath.Join(p.Root, rel)); err != nil {
			t.Errorf("missing %s", rel)
		}
	}
	if !strings.Contains(mustRead(t, filepath.Join(p.Root, "docs", "backlog", "_template.md")), "discover | recon | spec") {
		t.Error("the overlay did not replace the backlog template")
	}
	if !strings.Contains(mustRead(t, filepath.Join(p.Root, ".agents", "agents", "swarm-qa", "agent.md")), "make live-verify") {
		t.Error("the agy agent files were not overlaid")
	}
	if !strings.Contains(mustRead(t, filepath.Join(p.Root, "Makefile")), "-include fde.mk") {
		t.Error("the Makefile does not include fde.mk")
	}
	if !strings.Contains(mustRead(t, filepath.Join(p.Root, "README.md")), "Go + SvelteKit") {
		t.Error("README")
	}
	if link, _ := os.Readlink(filepath.Join(p.Root, ".kiro", "agents")); !strings.HasSuffix(link, filepath.Join("presets", "software-engineering-fde", "agents")) {
		t.Fatalf("agents link %q", link)
	}
	if strings.Contains(mustRead(t, filepath.Join(p.Root, "fde.mk")), "example.com/app") {
		t.Error("placeholder")
	}
	// the overlay never brings hive-only folders
	for _, rel := range []string{"presets", "tools/swarm", "sync.py", "test"} {
		if _, err := os.Lstat(filepath.Join(p.Root, rel)); err == nil {
			t.Errorf("%s leaked into the project", rel)
		}
	}
}

func TestE9ReplyGoesToThePOInTheFDEPresetOnly(t *testing.T) {
	hive, _ := filepath.Abs(hiveRepo)
	fde, err := loadPreset(hive, "software-engineering-fde")
	if err != nil {
		t.Fatal(err)
	}
	root := repo(t)
	s := startSched(t, root, defaultConfig(), "happy")
	s.Roles["swarm-master"] = true
	dir := filepath.Join(root, "docs", "backlog")
	os.MkdirAll(dir, 0o755)
	write := func(id, esc string) string {
		p := filepath.Join(dir, id+"-x.md")
		os.WriteFile(p, []byte("---\nid: "+id+"\ntitle: X\nkind: spec\nstage: discover\nowner: swarm-po\nstatus: escalated\nescalation: \""+esc+"\"\n---\n\n## Handoff log\n| Date | From | To | Done | Next agent must know |\n|---|---|---|---|---|\n"), 0o644)
		return p
	}
	owner := func(p string) string { b, _ := os.ReadFile(p); return frontMatter(string(b))["owner"] }

	a := write("BL-961", "E9: Discovery questions. 1) Who uses it?")
	if err := s.Answer("BL-961", "Clinic staff"); err != nil {
		t.Fatal(err)
	}
	if got := owner(a); got != "swarm-master" {
		t.Fatalf("base preset: E9 is an ordinary code and goes to the executor, got %s", got)
	}
	s.P = fde
	b := write("BL-962", "E9: Discovery questions. 1) Who uses it?")
	if err := s.Answer("BL-962", "Clinic staff"); err != nil {
		t.Fatal(err)
	}
	if got := owner(b); got != "swarm-po" {
		t.Fatalf("FDE preset: E9 reply must go to the PO, got %s", got)
	}
	c := write("BL-963", "E1: deploy to production")
	if err := s.Answer("BL-963", "yes"); err != nil {
		t.Fatal(err)
	}
	if got := owner(c); got != "swarm-master" {
		t.Fatalf("FDE preset: E1 still goes to the executor, got %s", got)
	}
}

func TestOverlayAndRouterEscalationValidation(t *testing.T) {
	good := func() *Preset {
		hive, _ := filepath.Abs(hiveRepo)
		p, _ := loadPreset(hive, "software-engineering-fde")
		return p
	}
	for name, mut := range map[string]func(p *Preset){
		"overlay outside": func(p *Preset) { p.Overlay = "../elsewhere" },
		"overlay root":    func(p *Preset) { p.Overlay = "." },
		"overlay abs":     func(p *Preset) { p.Overlay = "/etc" },
		"bad code":        func(p *Preset) { p.RouterEscalations = []string{"nine"} },
	} {
		p := good()
		mut(p)
		if p.validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if err := good().validate(); err != nil {
		t.Fatal(err)
	}
}
