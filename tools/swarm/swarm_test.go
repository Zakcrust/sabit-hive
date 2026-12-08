package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestFrontMatterAndTables(t *testing.T) {
	b, err := os.ReadFile("../../docs/backlog/_template.md")
	if err != nil {
		t.Fatal(err)
	}
	it := parseItem("x.md", b)
	if it.Stage != "spec" || it.Owner != "swarm-po" || it.Status != "ready" || it.Size != "M" {
		t.Fatalf("front matter: %+v", it)
	}
	if len(it.Handoffs) != 0 || len(it.Questions) != 0 {
		t.Fatalf("blank template rows must not count: %v %v", it.Handoffs, it.Questions)
	}
	out, err := appendRow(string(b), "Handoff log", "2025-01-01", "swarm-ba", "swarm-po", "REQ | drafted", "approve")
	if err != nil {
		t.Fatal(err)
	}
	out2, _ := appendRow(out, "Handoff log", "2025-01-02", "swarm-po", "swarm-ux", "ok", "go")
	it = parseItem("x.md", []byte(out2))
	if len(it.Handoffs) != 2 || it.Handoffs[0][3] != "REQ / drafted" || it.Handoffs[1][2] != "swarm-ux" {
		t.Fatalf("rows: %v", it.Handoffs)
	}
	if got := frontMatter(setFrontMatter(out2, "status", "blocked"))["status"]; got != "blocked" {
		t.Fatal(got)
	}
	if got := frontMatter(setFrontMatter(out2, "escalation", `"E1: x"`))["escalation"]; got != "E1: x" {
		t.Fatalf("insert key: %q", got)
	}
}

func TestDecide(t *testing.T) {
	roles := map[string]bool{"swarm-ba": true, "swarm-po": true}
	full, gated := Config{Autonomy: "full"}, Config{Autonomy: "gated"}
	cases := []struct {
		it   Item
		cfg  Config
		kind string
		ag   string
		mode string
	}{
		{Item{Status: "ready", Stage: "spec", Owner: "swarm-ba"}, full, "run", "swarm-ba", "work"},
		{Item{Status: "needs-review", Stage: "spec", Owner: "swarm-ba"}, full, "run", "swarm-po", "approve"},
		{Item{Status: "needs-review", Stage: "spec", Owner: "swarm-ba"}, gated, "escalate", "", ""},
		{Item{Status: "blocked", Stage: "api", Owner: "swarm-ba"}, full, "run", "swarm-po", "route"},
		{Item{Status: "escalated"}, full, "wait", "", ""},
		{Item{Status: "done"}, full, "skip", "", ""},
		{Item{Status: "ready", Stage: "done"}, full, "skip", "", ""},
		{Item{Status: "ready", Stage: "api", Owner: "ghost"}, full, "run", "swarm-po", "route"},
		{Item{Status: "weird", Stage: "api", Owner: "swarm-ba"}, full, "run", "swarm-po", "route"},
		{Item{Status: "ready", Stage: "build", Owner: "swarm-master"}, full, "run", "swarm-master", "execute"},
	}
	roles["swarm-master"] = true
	for i, c := range cases {
		a := decide(c.it, c.cfg, roles)
		if a.Kind != c.kind || a.Agent != c.ag || a.Mode != c.mode {
			t.Errorf("case %d: got %+v", i, a)
		}
	}
}

func TestParseStream(t *testing.T) {
	f, err := os.Open("testdata/stream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var evs []Event
	res := parseStream(f, Event{Run: "r1", Agent: "swarm-qa"}, func(e Event) { evs = append(evs, e) })
	if !res.OK || res.Credits != 0.25 || res.Final != "DONE" {
		t.Fatalf("result %+v", res)
	}
	var kinds []string
	for _, e := range evs {
		kinds = append(kinds, e.Kind)
	}
	want := "message,tool,tool_result,message"
	if strings.Join(kinds, ",") != want {
		t.Fatalf("kinds %v want %s", kinds, want)
	}
	if evs[0].Text != "Reading the item first." || evs[1].Detail != "ls docs/backlog" || !strings.Contains(evs[2].Detail, "_template.md") {
		t.Fatalf("events %+v", evs)
	}
}

// repo builds a throwaway repository with the real backlog template and agent names.
func repo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []string{"po", "ba", "ux", "architect", "backend", "frontend", "qa", "tech-writer"} {
		dir := filepath.Join(root, ".agents", "agents", "swarm-"+r)
		must(os.MkdirAll(dir, 0o755))
		must(os.WriteFile(filepath.Join(dir, "agent.md"), []byte("---\nname: swarm-"+r+"\n---\n"), 0o644))
	}
	must(os.MkdirAll(filepath.Join(root, "docs", "backlog"), 0o755))
	b, err := os.ReadFile("../../docs/backlog/_template.md")
	must(err)
	must(os.WriteFile(filepath.Join(root, "docs", "backlog", "_template.md"), b, 0o644))
	return root
}

func startSched(t *testing.T, root string, cfg Config, scenario string) *Sched {
	t.Helper()
	fake, _ := filepath.Abs("testdata/fake-agy.py")
	t.Setenv("SWARM_AGY_BIN", fake)
	t.Setenv("FAKE_SCENARIO", scenario)
	hub, err := newHub(root)
	if err != nil {
		t.Fatal(err)
	}
	return newSched(root, cfg, hub, newAgyRunner(root))
}

func drive(t *testing.T, s *Sched, ticks int) {
	t.Helper()
	for i := 0; i < ticks; i++ {
		s.Tick(context.Background())
		s.wg.Wait()
	}
}

func status(t *testing.T, root string) Item {
	t.Helper()
	items, err := loadItems(root)
	if err != nil || len(items) != 1 {
		t.Fatalf("items %v %v", items, err)
	}
	return items[0]
}

func TestGoalToDoneWithoutTheUser(t *testing.T) {
	root := repo(t)
	cfg := defaultConfig()
	s := startSched(t, root, cfg, "happy")
	if _, err := s.AddGoal("Build a thing"); err != nil {
		t.Fatal(err)
	}
	drive(t, s, 12)
	it := status(t, root)
	if it.Status != "done" || it.Stage != "done" {
		t.Fatalf("not finished: %+v", it)
	}
	var handoffs, esc int
	agents := map[string]bool{}
	for _, e := range s.Hub.Since(0, 0) {
		switch e.Kind {
		case "handoff":
			handoffs++
		case "escalation":
			esc++
		case "run_start":
			agents[e.Agent] = true
		}
	}
	if esc != 0 {
		t.Fatalf("user was bothered %d times", esc)
	}
	if handoffs < 5 {
		t.Fatalf("expected handoff events, got %d", handoffs)
	}
	for _, a := range []string{"swarm-po", "swarm-ba", "swarm-architect", "swarm-qa", "swarm-tech-writer"} {
		if !agents[a] {
			t.Errorf("%s never ran", a)
		}
	}
	if s.credits <= 0 {
		t.Fatal("credits not counted")
	}
}

func TestGatedModeStopsAtApproval(t *testing.T) {
	root := repo(t)
	cfg := defaultConfig()
	cfg.Autonomy = "gated"
	s := startSched(t, root, cfg, "happy")
	s.AddGoal("Build a thing")
	drive(t, s, 6)
	it := status(t, root)
	if it.Status != "escalated" || !strings.Contains(it.Escalation, "gated") {
		t.Fatalf("expected escalation, got %+v", it)
	}
	if err := s.Answer(it.ID, "approved, carry on"); err != nil {
		t.Fatal(err)
	}
	it = status(t, root)
	if it.Status != "ready" || it.Owner != "swarm-po" || len(it.Handoffs) == 0 || it.Handoffs[len(it.Handoffs)-1][1] != "user" {
		t.Fatalf("answer not recorded: %+v", it)
	}
}

func TestReplyIsExecutedByMaster(t *testing.T) {
	root := repo(t)
	masterDir := filepath.Join(root, ".agents", "agents", "swarm-master")
	if err := os.MkdirAll(masterDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(masterDir, "agent.md"), []byte("---\nname: swarm-master\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := defaultConfig()
	cfg.Autonomy = "gated"
	s := startSched(t, root, cfg, "happy")
	s.AddGoal("Build a thing")
	drive(t, s, 6)
	it := status(t, root)
	if it.Status != "escalated" {
		t.Fatalf("expected escalation, got %+v", it)
	}
	if err := s.Answer(it.ID, "approved, carry on"); err != nil {
		t.Fatal(err)
	}
	it = status(t, root)
	last := it.Handoffs[len(it.Handoffs)-1]
	if it.Owner != "swarm-master" || it.Status != "ready" || last[2] != "swarm-master" || !strings.Contains(last[3], "gated") {
		t.Fatalf("reply not handed to master with its escalation: %+v", it)
	}
	drive(t, s, 1)
	it = status(t, root)
	last = it.Handoffs[len(it.Handoffs)-1]
	if it.Owner != "swarm-po" || it.Status != "ready" || last[1] != "swarm-master" {
		t.Fatalf("master did not hand back to the PO: %+v", it)
	}
	ran := false
	for _, e := range s.Hub.Since(0, 0) {
		if e.Kind == "run_start" && e.Agent == "swarm-master" && e.Text == "execute" {
			ran = true
		}
	}
	if !ran {
		t.Fatal("swarm-master never ran in execute mode")
	}
}

func TestQuestionIsRoutedByPO(t *testing.T) {
	root := repo(t)
	s := startSched(t, root, defaultConfig(), "question")
	s.AddGoal("Build a thing")
	drive(t, s, 14)
	it := status(t, root)
	if it.Status != "done" {
		t.Fatalf("item %+v", it)
	}
	var q, a int
	for _, e := range s.Hub.Since(0, 0) {
		if e.Kind == "question" {
			q++
		}
		if e.Kind == "answer" {
			a++
		}
	}
	if q != 1 || a != 1 {
		t.Fatalf("question/answer events %d/%d", q, a)
	}
}

func TestAgentEscalationAndStuckItem(t *testing.T) {
	root := repo(t)
	s := startSched(t, root, defaultConfig(), "escalate")
	s.AddGoal("x")
	drive(t, s, 3)
	it := status(t, root)
	if it.Status != "escalated" || !strings.HasPrefix(it.Escalation, "E2") {
		t.Fatalf("%+v", it)
	}

	root = repo(t)
	s = startSched(t, root, defaultConfig(), "stuck")
	s.AddGoal("x")
	drive(t, s, 8)
	it = status(t, root)
	if it.Status != "escalated" || !strings.HasPrefix(it.Escalation, "E5") {
		t.Fatalf("stuck item should escalate with E5: %+v", it)
	}
}

func TestBudgetPausesTheSwarm(t *testing.T) {
	root := repo(t)
	cfg := defaultConfig()
	cfg.MaxCredits = 1
	s := startSched(t, root, cfg, "happy")
	s.AddGoal("x")
	drive(t, s, 10)
	if !s.paused || !strings.HasPrefix(s.pauseReason, "E6") {
		t.Fatalf("paused=%v reason=%q", s.paused, s.pauseReason)
	}
}

func managerFor(root string, s *Sched) *Manager {
	return &Manager{Hive: root, Dir: filepath.Dir(root), Cfg: defaultConfig(),
		projects: map[string]*Project{"demo": {Name: "demo", Root: root, S: s}}}
}

func TestHTTPGuards(t *testing.T) {
	root := repo(t)
	s := startSched(t, root, defaultConfig(), "happy")
	srv := &Server{M: managerFor(root, s), Loopback: true}
	h := srv.Handler()
	do := func(method, path, host string, hdr map[string]string) int {
		r := httptest.NewRequest(method, path, strings.NewReader(`{"text":"hello"}`))
		r.Host = host
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := do("GET", "/api/projects/demo/state", "localhost:7777", nil); c != http.StatusOK {
		t.Errorf("state %d", c)
	}
	if c := do("GET", "/", "localhost:7777", nil); c != http.StatusOK {
		t.Errorf("index %d", c)
	}
	if c := do("GET", "/api/projects/demo/state", "evil.example:7777", nil); c != http.StatusForbidden {
		t.Errorf("rebinding host must be refused, got %d", c)
	}
	if c := do("POST", "/api/projects/demo/goals", "localhost:7777", nil); c != http.StatusForbidden {
		t.Errorf("POST without header must be refused, got %d", c)
	}
	if c := do("POST", "/api/projects/demo/goals", "localhost:7777", map[string]string{"X-Swarm": "1"}); c != http.StatusOK {
		t.Errorf("POST with header %d", c)
	}
	srv.Token = "secret"
	if c := do("GET", "/api/projects/demo/state", "localhost:7777", nil); c != http.StatusUnauthorized {
		t.Errorf("token required, got %d", c)
	}
	if c := do("GET", "/api/projects/demo/state", "localhost:7777", map[string]string{"Cookie": "swarm_token=secret"}); c != http.StatusOK {
		t.Errorf("cookie accepted, got %d", c)
	}
	srv.Token, srv.NoRun = "", true
	if c := do("POST", "/api/projects/demo/pause", "localhost:7777", map[string]string{"X-Swarm": "1"}); c != http.StatusForbidden {
		t.Errorf("monitor-only must refuse writes, got %d", c)
	}
}

func TestStateJSONHasNoNulls(t *testing.T) {
	root := repo(t)
	s := startSched(t, root, defaultConfig(), "happy")
	srv := &Server{M: managerFor(root, s), Loopback: true}
	r := httptest.NewRequest("GET", "/api/projects/demo/state", nil)
	r.Host = "localhost:1"
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	for _, k := range []string{`"items":null`, `"runs":null`, `"decisions":null`, `"goals":null`, `"handoffs":null`, `"questions":null`} {
		if strings.Contains(w.Body.String(), k) {
			t.Errorf("state contains %s", k)
		}
	}
}

func TestUnplannableGoalStopsAndCanBeRetried(t *testing.T) {
	root := repo(t)
	s := startSched(t, root, defaultConfig(), "nogoal")
	name, _ := s.AddGoal("x")
	drive(t, s, 6)
	runs := 0
	for _, e := range s.Hub.Since(0, 0) {
		if e.Kind == "run_start" {
			runs++
		}
	}
	if runs != 3 {
		t.Fatalf("goal run must stop after maxAttempts, got %d runs", runs)
	}
	g := loadGoals(root)
	if len(g) != 1 || g[0].Status != "stuck" {
		t.Fatalf("goal state %+v", g)
	}
	if err := s.RetryGoal("../x.md"); err == nil {
		t.Fatal("path traversal accepted")
	}
	if err := s.RetryGoal(name); err != nil {
		t.Fatal(err)
	}
	if loadGoals(root)[0].Status != "new" {
		t.Fatal("retry did not requeue")
	}
}

// hiveRepo is the real repository, used as the template source for scaffolding.
const hiveRepo = "../.."

func testManager(t *testing.T) *Manager {
	t.Helper()
	fake, _ := filepath.Abs("testdata/fake-agy.py")
	t.Setenv("SWARM_AGY_BIN", fake)
	t.Setenv("FAKE_SCENARIO", "happy")
	hive, _ := filepath.Abs(hiveRepo)
	cfg := defaultConfig()
	cfg.ProjectsDir = filepath.Join(t.TempDir(), "projects")
	m := newManager(context.Background(), hive, cfg, false)
	m.PGDir = filepath.Join(t.TempDir(), "pg")
	m.Setup = func(*Project) error { return nil }
	return m
}

func TestCreateProject(t *testing.T) {
	m := testManager(t)
	for _, bad := range []string{"", "a", "Demo", "../x", "x/y", "-ab", "ab-", "has space"} {
		if _, err := m.Create(bad); err == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
	p, err := m.Create("shop-app")
	if err != nil {
		t.Fatal(err)
	}
	if p.Root != filepath.Join(m.Dir, "shop-app") {
		t.Fatalf("root %s", p.Root)
	}
	must := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(p.Root, rel))
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		return string(b)
	}
	env := must(".env")
	for _, want := range []string{"SHARED_DB=1", "POSTGRES_DB=shop_app", "POSTGRES_USER=shop_app", "WEB_PORT=" + strconv.Itoa(p.Meta.WebPort), "PORT=" + strconv.Itoa(p.Meta.APIPort), "HIVE_DB_DIR=" + m.PGDir} {
		if !strings.Contains(env, want) {
			t.Errorf(".env lacks %s:\n%s", want, env)
		}
	}
	if !strings.Contains(env, "@localhost:5") || strings.Contains(env, "change-me-locally") {
		t.Errorf("DATABASE_URL not rewritten:\n%s", env)
	}
	if strings.Contains(must("AGENTS.md"), "<PROJECT>") || strings.Contains(must("backend/go.mod"), "example.com/app") {
		t.Error("placeholders left")
	}
	if !strings.Contains(must("backend/go.mod"), "example.com/shop-app") {
		t.Error("module not renamed")
	}
	if _, err := os.Stat(filepath.Join(p.Root, "docs", "backlog", "_template.md")); err != nil {
		t.Error("backlog template missing")
	}
	for _, rel := range []string{"tools", "infra", "projects", ".swarm/x"} {
		if _, err := os.Stat(filepath.Join(p.Root, rel)); err == nil && rel != ".swarm/x" {
			t.Errorf("%s was copied", rel)
		}
	}
	if _, err := os.Stat(filepath.Join(p.Root, ".agents", "agents", "swarm-po", "agent.md")); err != nil {
		t.Errorf("agents missing: %v", err)
	}
	if !p.S.Roles["swarm-master"] || !p.S.Roles["swarm-po"] {
		t.Errorf("roles %v", p.S.Roles)
	}
	if _, err := os.Stat(filepath.Join(p.Root, ".git")); err != nil {
		t.Error("no git repository")
	}
	pg, _ := os.ReadFile(filepath.Join(m.PGDir, ".env"))
	if !strings.Contains(string(pg), "HIVE_PG_PASSWORD=") || !strings.Contains(string(pg), "HIVE_PG_PORT=") {
		t.Errorf("shared database env: %s", pg)
	}
	if _, err := m.Create("shop-app"); err == nil {
		t.Error("duplicate project accepted")
	}

	q, err := m.Create("blog")
	if err != nil {
		t.Fatal(err)
	}
	if q.Meta.APIPort == p.Meta.APIPort || q.Meta.WebPort == p.Meta.WebPort {
		t.Errorf("projects share ports: %+v %+v", p.Meta, q.Meta)
	}
	qenv, _ := os.ReadFile(filepath.Join(q.Root, ".env"))
	if !strings.Contains(string(qenv), "POSTGRES_DB=blog") {
		t.Errorf("second project database: %s", qenv)
	}
	// both use the one shared server (same port in DATABASE_URL), each its own database
	port := func(e string) string { i := strings.Index(e, "@localhost:"); return e[i : i+16] }
	if port(env) != port(string(qenv)) {
		t.Error("projects do not share one Postgres")
	}
	if len(m.Info()) != 2 {
		t.Errorf("info %+v", m.Info())
	}
}

func TestGoalsAreSeparatedByProject(t *testing.T) {
	m := testManager(t)
	a, err := m.Create("alpha")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Create("beta")
	if err != nil {
		t.Fatal(err)
	}
	// setup finishes in the background and resumes the project
	for i := 0; i < 100; i++ {
		a.S.mu.Lock()
		pa := a.S.paused
		a.S.mu.Unlock()
		b.S.mu.Lock()
		pb := b.S.paused
		b.S.mu.Unlock()
		if !pa && !pb {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := a.S.AddGoal("Build the alpha thing"); err != nil {
		t.Fatal(err)
	}
	drive(t, a.S, 3)
	ia, _ := loadItems(a.Root)
	ib, _ := loadItems(b.Root)
	if len(ia) != 1 || len(ib) != 0 {
		t.Fatalf("items alpha=%d beta=%d", len(ia), len(ib))
	}
	for _, e := range b.S.Hub.Since(0, 0) {
		if e.Kind != "system" {
			t.Errorf("beta saw alpha's event: %+v", e)
		}
	}
	if len(a.S.Hub.Since(0, 0)) < 5 {
		t.Error("alpha recorded no run events")
	}
	if g := loadGoals(b.Root); len(g) != 0 {
		t.Errorf("goal leaked into beta: %v", g)
	}
	if _, err := os.Stat(filepath.Join(a.Root, "docs", "backlog", "BL-001-planned.md")); err != nil {
		t.Errorf("item written outside the project root: %v", err)
	}
}

func TestProjectAPI(t *testing.T) {
	m := testManager(t)
	srv := &Server{M: m, Loopback: true}
	h := srv.Handler()
	do := func(method, path, body string) (int, string) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = "localhost:1"
		r.Header.Set("X-Swarm", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	if c, b := do("GET", "/api/projects", ""); c != 200 || !strings.Contains(b, `"projects":[]`) {
		t.Fatalf("empty list: %d %s", c, b)
	}
	if c, _ := do("GET", "/api/projects/nope/state", ""); c != http.StatusNotFound {
		t.Errorf("unknown project %d", c)
	}
	if c, _ := do("POST", "/api/projects", `{"name":"../etc"}`); c != http.StatusBadRequest {
		t.Errorf("bad name %d", c)
	}
	if c, b := do("POST", "/api/projects", `{"name":"gamma"}`); c != 200 {
		t.Fatalf("create %d %s", c, b)
	}
	if c, b := do("GET", "/api/projects/gamma/state", ""); c != 200 || strings.Contains(b, `"items":null`) {
		t.Errorf("state %d %s", c, b)
	}
	if c, _ := do("POST", "/api/projects/gamma/goals", `{"text":"x"}`); c != 200 {
		t.Errorf("goal %d", c)
	}
	if c, b := do("GET", "/api/projects", ""); c != 200 || !strings.Contains(b, `"name":"gamma"`) {
		t.Errorf("list %d %s", c, b)
	}
}

func waitSetup(t *testing.T, p *Project) {
	t.Helper()
	for i := 0; i < 200; i++ {
		p.mu.Lock()
		s := p.setup
		p.mu.Unlock()
		if s == "ok" || s == "failed" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("setup did not finish")
}

func TestRemoveProjectKeepsFiles(t *testing.T) {
	m := testManager(t)
	dropped := 0
	m.DropDB = func(*Project) error { dropped++; return nil }
	p, err := m.Create("keepme")
	if err != nil {
		t.Fatal(err)
	}
	waitSetup(t, p)
	if err := m.Delete("keepme", "remove", "wrong"); err == nil {
		t.Fatal("deleted without the right confirmation")
	}
	if err := m.Delete("keepme", "explode", "keepme"); err == nil {
		t.Fatal("unknown mode accepted")
	}
	if m.Get("keepme") == nil {
		t.Fatal("project vanished after a refused delete")
	}
	if err := m.Delete("keepme", "remove", "keepme"); err != nil {
		t.Fatal(err)
	}
	if m.Get("keepme") != nil || len(m.Info()) != 0 {
		t.Fatal("still registered")
	}
	if dropped != 0 {
		t.Fatal("remove must not touch the database")
	}
	if _, err := os.Stat(filepath.Join(p.Root, "docs", "backlog", "_template.md")); err != nil {
		t.Fatalf("files were deleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(p.Root, "swarm.project.json.removed")); err != nil {
		t.Fatalf("not detached: %v", err)
	}
	select {
	case <-p.done:
	default:
		t.Fatal("scheduler still running")
	}
	m2 := newManager(context.Background(), m.Hive, m.Cfg, true)
	m2.Load()
	if len(m2.list()) != 0 {
		t.Fatal("removed project came back after a restart")
	}
	if _, err := m.Create("keepme"); err == nil {
		t.Fatal("name reused while its folder still exists")
	}
}

func TestPurgeProjectDeletesEverythingOfTheProjectOnly(t *testing.T) {
	m := testManager(t)
	var dropped []string
	m.DropDB = func(p *Project) error { dropped = append(dropped, p.Meta.DB); return nil }
	a, _ := m.Create("doomed-app")
	b, _ := m.Create("survivor")
	waitSetup(t, a)
	waitSetup(t, b)
	if err := m.Delete("doomed-app", "purge", "doomed-app"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.Root); !os.IsNotExist(err) {
		t.Fatalf("folder still there: %v", err)
	}
	if len(dropped) != 1 || dropped[0] != "doomed_app" {
		t.Fatalf("dropped %v", dropped)
	}
	// the agents link pointed into the hive: deleting the project must not follow it
	if _, err := os.Stat(filepath.Join(m.Hive, ".agents", "agents", "swarm-po", "agent.md")); err != nil {
		t.Fatalf("the hive's agents were damaged: %v", err)
	}
	if _, err := os.Stat(filepath.Join(b.Root, "swarm.project.json")); err != nil {
		t.Fatal("another project was touched")
	}
	if m.Get("survivor") == nil || m.Get("doomed-app") != nil {
		t.Fatal("registry wrong")
	}
	if _, err := m.Create("doomed-app"); err != nil {
		t.Fatalf("name not reusable after a purge: %v", err)
	}
}

func TestDeleteRefusesFoldersOutsideProjectsDir(t *testing.T) {
	m := testManager(t)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "swarm.project.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(outside, "precious.txt"), []byte("x"), 0o644)
	m.projects["evil"] = &Project{Name: "evil", Root: outside, S: startSched(t, repo(t), defaultConfig(), "happy")}
	m.DropDB = func(*Project) error { t.Fatal("dropped a database for a foreign folder"); return nil }
	if err := m.Delete("evil", "purge", "evil"); err == nil {
		t.Fatal("purged a folder outside the projects directory")
	}
	if _, err := os.Stat(filepath.Join(outside, "precious.txt")); err != nil {
		t.Fatal("foreign files deleted")
	}
}

func TestFailedDropLeavesTheProjectIntact(t *testing.T) {
	m := testManager(t)
	m.DropDB = func(*Project) error { return fmt.Errorf("database is stopped") }
	p, _ := m.Create("stays")
	waitSetup(t, p)
	err := m.Delete("stays", "purge", "stays")
	if err == nil || !strings.Contains(err.Error(), "database is stopped") {
		t.Fatalf("err %v", err)
	}
	if _, e := os.Stat(filepath.Join(p.Root, "swarm.project.json")); e != nil {
		t.Fatal("folder deleted although the drop failed")
	}
	if m.Get("stays") == nil {
		t.Fatal("project unregistered")
	}
	select {
	case <-p.done:
		t.Fatal("scheduler was not restarted after the failure")
	default:
	}
}

func TestDeleteAPI(t *testing.T) {
	m := testManager(t)
	m.DropDB = func(*Project) error { return nil }
	h := (&Server{M: m, Loopback: true}).Handler()
	do := func(path, body string) int {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Host = "localhost:1"
		r.Header.Set("X-Swarm", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := do("/api/projects", `{"name":"apidel"}`); c != 200 {
		t.Fatal(c)
	}
	waitSetup(t, m.Get("apidel"))
	if c := do("/api/projects/apidel/delete", `{"mode":"purge","confirm":"nope"}`); c != http.StatusBadRequest {
		t.Errorf("wrong confirmation %d", c)
	}
	if c := do("/api/projects/apidel/delete", `{"mode":"purge","confirm":"apidel"}`); c != 200 {
		t.Errorf("purge %d", c)
	}
	if c := do("/api/projects/apidel/delete", `{"mode":"purge","confirm":"apidel"}`); c != http.StatusNotFound {
		t.Errorf("second delete %d", c)
	}
}

func TestDropDBRunsEachStatementSeparately(t *testing.T) {
	args := dropDBArgs("c1", "my_app")
	var stmts []string
	for i, a := range args {
		if a == "-c" {
			stmts = append(stmts, args[i+1])
		}
	}
	if len(stmts) != 2 || !strings.HasPrefix(stmts[0], "DROP DATABASE") || !strings.HasPrefix(stmts[1], "DROP ROLE") {
		t.Fatalf("statements %q", stmts)
	}
	for _, s := range stmts {
		if strings.Contains(s, ";") {
			t.Errorf("two statements in one -c: %q", s)
		}
	}
}

func TestProjectsDirResolution(t *testing.T) {
	hive, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	cases := map[string]string{
		"":                     filepath.Join(home, "sabit-hive-project"),
		"~/sabit-hive-project": filepath.Join(home, "sabit-hive-project"),
		"~/work/apps":          filepath.Join(home, "work", "apps"),
		"~":                    home,
		"projects":             filepath.Join(hive, "projects"),
		"/var/lib/hive-prj":    "/var/lib/hive-prj",
	}
	for in, want := range cases {
		cfg := defaultConfig()
		if in != "" {
			cfg.ProjectsDir = in
		}
		if got := newManager(context.Background(), hive, cfg, true).Dir; got != want {
			t.Errorf("projectsDir %q: got %s want %s", in, got, want)
		}
	}
	if d := defaultConfig().ProjectsDir; d != "~/sabit-hive-project" {
		t.Errorf("default %q", d)
	}
}

func writeScript(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "kiro")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckAgyDetectsAnOldCLI(t *testing.T) {
	old := writeScript(t, `case "$1" in --version) echo "agy 0.9.0";; --help) echo "Usage: agy [OPTIONS]"; echo "  --agent <AGENT>";; esac`)
	st := checkAgy(old)
	if st.OK || st.Version != "agy 0.9.0" || !strings.Contains(st.Message, "--output-format") || !strings.Contains(st.Message, "Update Antigravity CLI") {
		t.Fatalf("old cli: %+v", st)
	}
	fake, _ := filepath.Abs("testdata/fake-agy.py")
	if st := checkAgy(fake); !st.OK {
		t.Fatalf("supported cli rejected: %+v", st)
	}
	if st := checkAgy("/nonexistent/agy"); st.OK || !strings.Contains(st.Message, "cannot run") {
		t.Fatalf("missing binary: %+v", st)
	}
}

func TestRunErrorCarriesStderr(t *testing.T) {
	bin := writeScript(t, `echo "error: unexpected argument '--output-format' found" >&2; exit 2`)
	r := &AgyRunner{Bin: bin, Root: t.TempDir()}
	res := r.Run(context.Background(), "r1", RunSpec{Agent: "swarm-po", Task: "x"}, func(Event) {})
	if res.OK || !strings.Contains(res.Err, "unexpected argument '--output-format'") {
		t.Fatalf("the real reason was lost: %+v", res)
	}
}

func TestUnusableAgyHoldsRunsInsteadOfBurningAttempts(t *testing.T) {
	m := testManager(t)
	bad := AgyStatus{Message: "agy 0.9.0 does not support --output-format"}
	m.CheckAgy = func() AgyStatus { return bad }
	p, err := m.Create("held")
	if err != nil {
		t.Fatal(err)
	}
	waitSetup(t, p)
	p.S.AddGoal("Build it")
	drive(t, p.S, 5)
	for _, e := range p.S.Hub.Since(0, 0) {
		if e.Kind == "run_start" {
			t.Fatal("an agent run started although agy is unusable")
		}
	}
	if g := loadGoals(p.Root); len(g) != 1 || g[0].Status != "new" {
		t.Fatalf("goal must stay queued, not stuck: %+v", g)
	}
	h := (&Server{M: m, Loopback: true}).Handler()
	r := httptest.NewRequest("GET", "/api/projects", nil)
	r.Host = "localhost:1"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `"agy":{"ok":false`) || !strings.Contains(w.Body.String(), "--output-format") {
		t.Fatalf("api does not report it: %s", w.Body.String())
	}

	// after the CLI is updated the queued goal is planned without a retry
	m.amu.Lock()
	m.CheckAgy = func() AgyStatus { return AgyStatus{OK: true} }
	m.agyAt = time.Time{}
	m.amu.Unlock()
	drive(t, p.S, 3)
	if items, _ := loadItems(p.Root); len(items) != 1 {
		t.Fatalf("goal was not planned after the CLI became usable: %d items", len(items))
	}
}

func TestTelegramBotPromptingAndReporting(t *testing.T) {
	m := testManager(t)
	p, err := m.Create("tg-app")
	if err != nil {
		t.Fatal(err)
	}
	waitSetup(t, p)

	type sentMsg struct {
		Thread int64
		Text   string
	}
	var sent []sentMsg
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/createForumTopic") {
			w.Write([]byte(`{"ok":true,"result":{"message_thread_id":77}}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			var body struct {
				Thread int64  `json:"message_thread_id"`
				Text   string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			sent = append(sent, sentMsg{Thread: body.Thread, Text: body.Text})
			w.Write([]byte(`{"ok":true,"result":{}}`))
			return
		}
		w.Write([]byte(`{"ok":true,"result":[]}`))
	}))
	defer srv.Close()

	bot := &TelegramBot{
		Token:         "test-token",
		Allowed:       map[int64]bool{-100123: true},
		M:             m,
		BaseURL:       srv.URL,
		Client:        srv.Client(),
		selected:      map[topicTarget]string{},
		projectTopics: map[string]topicTarget{},
		reportTopics:  map[string]topicTarget{},
		watched:       map[string]bool{},
	}

	// Unauthorized chat must be ignored
	bot.handleMessage(context.Background(), &tgMessage{Text: "/projects", Chat: struct{ ID int64 `json:"id"` }{ID: 9999}})
	if len(sent) != 0 {
		t.Fatalf("unauthorized chat received reply: %v", sent)
	}

	// Authorized group topic 10: /use tg-app and plain text goal
	bot.handleMessage(context.Background(), &tgMessage{MessageThreadID: 10, Text: "/use tg-app", Chat: struct{ ID int64 `json:"id"` }{ID: -100123}})
	bot.handleMessage(context.Background(), &tgMessage{MessageThreadID: 10, Text: "Bangun fitur login", Chat: struct{ ID int64 `json:"id"` }{ID: -100123}})
	if len(sent) != 2 || sent[0].Thread != 10 || sent[1].Thread != 10 || !strings.Contains(sent[1].Text, "GOAL-") {
		t.Fatalf("unexpected topic replies: %+v", sent)
	}
	if g := loadGoals(p.Root); len(g) != 1 || g[0].Status != "new" {
		t.Fatalf("goal not created from telegram: %+v", g)
	}

	// Topic 20 dedicated to escalations globally
	bot.handleMessage(context.Background(), &tgMessage{MessageThreadID: 20, Text: "/settopic escalations global", Chat: struct{ ID int64 `json:"id"` }{ID: -100123}})
	escTargets := bot.targetsForEvent("tg-app", Event{Kind: "escalation", Item: "BL-001", Text: "E2: API key needed"})
	if len(escTargets) != 1 || escTargets[0].ThreadID != 20 {
		t.Fatalf("expected escalation target thread 20, got %+v", escTargets)
	}
	runTargets := bot.targetsForEvent("tg-app", Event{Kind: "run_end", Agent: "swarm-qa", Item: "BL-001", Status: "ok"})
	if len(runTargets) != 1 || runTargets[0].ThreadID != 10 {
		t.Fatalf("expected run_end target thread 10, got %+v", runTargets)
	}

	// Auto-create forum topic when /newproject is run in a group
	sent = nil
	bot.handleMessage(context.Background(), &tgMessage{MessageThreadID: 1, Text: "/newproject auto-app", Chat: struct{ ID int64 `json:"id"` }{ID: -100123}})
	if len(sent) != 2 || sent[0].Thread != 77 || sent[1].Thread != 1 {
		t.Fatalf("expected welcome in thread 77 and confirmation in thread 1, got %+v", sent)
	}
	autoTargets := bot.targetsForEvent("auto-app", Event{Kind: "run_end", Agent: "swarm-po", Status: "ok"})
	if len(autoTargets) != 1 || autoTargets[0].ThreadID != 77 {
		t.Fatalf("expected auto-app reports routed to thread 77, got %+v", autoTargets)
	}
}

func TestDualRunnerSelectionAndKiroRunner(t *testing.T) {
	t.Setenv("SWARM_RUNNER", "")
	t.Setenv("SWARM_AGY_BIN", "")
	t.Setenv("SWARM_KIRO_BIN", "")

	if got := resolveRunnerKind(t.TempDir(), "kiro"); got != "kiro" {
		t.Fatalf("explicit kiro: got %q", got)
	}
	if got := resolveRunnerKind(t.TempDir(), "agy"); got != "agy" {
		t.Fatalf("explicit agy: got %q", got)
	}
	t.Setenv("SWARM_KIRO_BIN", "/tmp/kiro-cli")
	if got := resolveRunnerKind(t.TempDir(), ""); got != "kiro" {
		t.Fatalf("SWARM_KIRO_BIN fallback: got %q", got)
	}
	t.Setenv("SWARM_RUNNER", "agy")
	if got := resolveRunnerKind(t.TempDir(), ""); got != "agy" {
		t.Fatalf("SWARM_RUNNER=agy: got %q", got)
	}

	fake, _ := filepath.Abs("testdata/fake-kiro.py")
	st := checkKiro(fake)
	if !st.OK || st.Runner != "kiro" {
		t.Fatalf("checkKiro failed on fake-kiro.py: %+v", st)
	}
}

func TestDocsListAndServe(t *testing.T) {
	root := repo(t)
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("docs/user/handbook/intro.md", "# Intro\n\nhello")
	write("docs/design/mockups/MK-001/index.html", "<p>x</p>")
	write("docs/design/shot.png", "png")
	secret := filepath.Join(t.TempDir(), "secret.md")
	os.WriteFile(secret, []byte("secret"), 0o644)
	os.Symlink(secret, filepath.Join(root, "docs", "leak.md"))
	write("backend/main.go", "package main")
	write("DESIGN.md", "# Design")

	var titles = map[string]string{}
	for _, d := range listDocs(root) {
		titles[d.Path] = d.Title
	}
	if titles["docs/user/handbook/intro.md"] != "Intro" || titles["DESIGN.md"] != "Design" {
		t.Fatalf("list: %v", titles)
	}
	if _, ok := titles["docs/design/shot.png"]; ok {
		t.Error("images are served but not listed")
	}
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		serveDoc(root, w, httptest.NewRequest("GET", "/x?path="+path, nil))
		return w
	}
	if w := get("docs/user/handbook/intro.md"); w.Code != 200 || !strings.Contains(w.Body.String(), "hello") {
		t.Fatalf("serve md: %d", w.Code)
	}
	if w := get("docs/design/mockups/MK-001/index.html"); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("html must be sandboxed: %d %q", w.Code, w.Header().Get("Content-Security-Policy"))
	}
	for _, bad := range []string{"../etc/passwd", "docs/../backend/main.go", "backend/main.go", "/etc/passwd", "docs/leak.md", "docs/missing.md", "docs/user", ".env"} {
		if w := get(bad); w.Code == 200 {
			t.Errorf("%q must not be served", bad)
		}
	}
}

func TestLoadItemsIgnoresFilesWithoutFrontMatter(t *testing.T) {
	root := repo(t)
	dir := filepath.Join(root, "docs", "backlog")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "BL-900-frontend-report.md"), []byte("# report\n\nno front matter"), 0o644)
	items, err := loadItems(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if strings.Contains(it.Path, "BL-900") {
			t.Fatalf("attachment without front matter became an item: %+v", it)
		}
	}
}

func TestValidateBacklog(t *testing.T) {
	ok := "---\nid: BL-001\nstage: spec\nowner: swarm-ba\nstatus: ready\n---\n"
	if got := validateBacklog("BL-001-x.md", ok); len(got) != 0 {
		t.Fatalf("valid item flagged: %v", got)
	}
	att := "---\nid: BL-008-report\nstage: done\nowner: swarm-po\nstatus: done\n---\n"
	if got := validateBacklog("BL-008-frontend-report.md", att); len(got) != 0 {
		t.Fatalf("valid attachment flagged: %v", got)
	}
	cases := map[string]string{
		"# no front matter": "no front matter",
		"---\nid: BL-001\nstage: spec\nowner: x\nstatus: ready\n":                            "no front matter", // never closed
		"---\nstage: spec\nowner: x\nstatus: ready\n---\n":                                   "id is missing",
		"---\nid: BL-002\nstage: spec\nowner: x\nstatus: ready\n---\n":                       "does not start with BL-001",
		"---\nid: BL-001\nstage: build-ish\nowner: x\nstatus: ready\n---\n":                  "stage",
		"---\nid: BL-001\nstage: spec\nowner: x\nstatus: wip\n---\n":                         "status",
		"---\nid: BL-001\nstage: spec\nowner:\nstatus: ready\n---\n":                         "owner is missing",
		"---\nid: BL-001\nstage: spec\nowner: x\nstatus: escalated\nescalation: \"\"\n---\n": "escalation is empty",
	}
	for text, want := range cases {
		got := strings.Join(validateBacklog("BL-001-x.md", text), "; ")
		if !strings.Contains(got, want) {
			t.Errorf("%q: got %q, want it to mention %q", text, got, want)
		}
	}
	if got := validateDecision("---\nid: DEC-001\ntitle: t\nby: swarm-po\ndate: 2026-01-01\n---\n"); len(got) != 0 {
		t.Errorf("valid decision flagged: %v", got)
	}
	if got := validateDecision("---\nid: DEC-001\n---\n"); len(got) != 3 {
		t.Errorf("decision issues: %v", got)
	}
}

func TestInvalidItemIsRepairedNotRouted(t *testing.T) {
	root := repo(t)
	s := startSched(t, root, defaultConfig(), "happy")
	dir := filepath.Join(root, "docs", "backlog")
	os.MkdirAll(dir, 0o755)
	bad := filepath.Join(dir, "BL-901-frontend-report.md")
	os.WriteFile(bad, []byte("# report without front matter"), 0o644)
	bad2 := filepath.Join(dir, "BL-902-x.md")
	os.WriteFile(bad2, []byte("---\nid: BL-902\nstage: bogus\nowner: swarm-ba\nstatus: ready\n---\n"), 0o644)
	got := s.checkDocs(context.Background())
	if !got["docs/backlog/BL-901-frontend-report.md"] || !got["docs/backlog/BL-902-x.md"] {
		t.Fatalf("both must be held back: %v", got)
	}
	s.wg.Wait()
	for i := 0; i < 5; i++ {
		s.checkDocs(context.Background())
		s.wg.Wait()
	}
	repairs := 0
	for _, e := range s.Hub.Since(0, 0) {
		if e.Kind == "run_start" && e.Text == "repair" {
			repairs++
		}
	}
	if repairs != 2*maxRepairs {
		t.Fatalf("each bad file gets %d repair runs and no more, got %d in total", maxRepairs, repairs)
	}
	srv := &Server{M: managerFor(root, s), Loopback: true}
	r := httptest.NewRequest("GET", "/api/projects/demo/state", nil)
	r.Host = "localhost:1"
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `"problems":[{"path":"docs/backlog/BL-901`) || !strings.Contains(w.Body.String(), `"repairs":2`) {
		t.Fatalf("state must list the problems: %s", w.Body.String())
	}
}

func TestMockupReviewEscalatesInEveryAutonomyMode(t *testing.T) {
	roles := map[string]bool{"swarm-po": true, "swarm-ux": true}
	it := Item{Status: "needs-review", Stage: "mockup", Owner: "swarm-po",
		Handoffs: []Row{{"2026-01-01", "swarm-ux", "swarm-po", "MK-040 and MK-041 done, research linked", "review"}}}
	for _, mode := range []string{"full", "gated"} {
		cfg := Config{Autonomy: mode, MockupReview: true}
		a := decide(it, cfg, roles)
		if a.Kind != "escalate" || !strings.HasPrefix(a.Reason, "E8:") || !strings.Contains(a.Reason, "MK-040, MK-041") {
			t.Fatalf("%s: %+v", mode, a)
		}
	}
	if a := decide(it, Config{Autonomy: "full", MockupReview: false}, roles); a.Kind != "run" || a.Mode != "approve" {
		t.Fatalf("with the review off the PO approves: %+v", a)
	}
	other := it
	other.Stage = "api"
	if a := decide(other, Config{Autonomy: "full", MockupReview: true}, roles); a.Kind != "run" {
		t.Fatalf("only the mockup stage is held: %+v", a)
	}
}

func TestResearchValidation(t *testing.T) {
	var sb strings.Builder
	for _, h := range researchHeadings {
		sb.WriteString("## " + h + "\n" + strings.Repeat("evidence from https://example.org read 2026-01-01. ", 12) + "\n\n")
	}
	if got := validateResearch(sb.String()); len(got) != 0 {
		t.Fatalf("complete research flagged: %v", got)
	}
	thin := "## Product direction\nshort https://x.org\n"
	got := strings.Join(validateResearch(thin), "; ")
	for _, want := range []string{"missing section: ## Audience", "missing section: ## Theme options", "too thin"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in %q", want, got)
		}
	}
	if got := strings.Join(validateResearch(strings.ReplaceAll(sb.String(), "https://", "")), "; "); !strings.Contains(got, "no sources") {
		t.Errorf("sources not required: %q", got)
	}
}

func TestMockupBatchWithoutResearchGoesBackToUX(t *testing.T) {
	root := repo(t)
	cfg := defaultConfig()
	s := startSched(t, root, cfg, "happy")
	s.Roles["swarm-ux"] = true
	dir := filepath.Join(root, "docs", "backlog")
	os.MkdirAll(dir, 0o755)
	p := filepath.Join(dir, "BL-950-screens.md")
	os.WriteFile(p, []byte("---\nid: BL-950\ntitle: Screens\nstage: mockup\nowner: swarm-po\nstatus: needs-review\n---\n\n## Handoff log\n| Date | From | To | Done | Next agent must know |\n|---|---|---|---|---|\n| 2026-01-01 | swarm-ux | swarm-po | MK-050 done | review |\n"), 0o644)
	s.Tick(context.Background())
	s.wg.Wait()
	b, _ := os.ReadFile(p)
	fm := frontMatter(string(b))
	if fm["status"] != "ready" || fm["owner"] != "swarm-ux" || !strings.Contains(string(b), "design research is not complete") {
		t.Fatalf("batch must return to swarm-ux: %v\n%s", fm, b)
	}
}

func TestE8ReplyGoesToPOAndRoutesAsReview(t *testing.T) {
	root := repo(t)
	s := startSched(t, root, defaultConfig(), "happy")
	s.Roles["swarm-master"] = true
	dir := filepath.Join(root, "docs", "backlog")
	os.MkdirAll(dir, 0o755)
	p := filepath.Join(dir, "BL-951-screens.md")
	os.WriteFile(p, []byte("---\nid: BL-951\ntitle: Screens\nstage: mockup\nowner: swarm-po\nstatus: escalated\nescalation: \"E8: Mockup review. MK-060 ready\"\n---\n\n## Handoff log\n| Date | From | To | Done | Next agent must know |\n|---|---|---|---|---|\n"), 0o644)
	if err := s.Answer("BL-951", "Approved."); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if fm := frontMatter(string(b)); fm["owner"] != "swarm-po" || fm["status"] != "ready" {
		t.Fatalf("E8 reply must go to the PO even when swarm-master exists: %v", fm)
	}
	it, _ := readItem(root, "docs/backlog/BL-951-screens.md")
	if !isMockupReviewReply(it) {
		t.Fatalf("reply not recognised: %v", it.Handoffs)
	}
	if task := buildTask(it, decide(it, defaultConfig(), s.Roles), defaultConfig()); !strings.Contains(task, "escalation E8") {
		t.Fatalf("PO task lacks the E8 instructions: %s", task)
	}
}

func TestBlockedByHoldsMockupAndLaterStages(t *testing.T) {
	design := Item{ID: "BL-016", Stage: "mockup", Status: "ready"}
	spec := Item{ID: "BL-018", Stage: "spec", BlockedBy: []string{"BL-016"}}
	mock := Item{ID: "BL-017", Stage: "mockup", BlockedBy: []string{"BL-016"}}
	all := []Item{design, spec, mock}
	if blockersOpen(spec, all) {
		t.Error("spec work is never held")
	}
	if !blockersOpen(mock, all) {
		t.Error("mockup work waits while the blocker is still in the mockup stage")
	}
	all[0].Stage = "api"
	if blockersOpen(mock, all) {
		t.Error("released once the blocker's mockups were approved")
	}
	all[0].Stage, all[0].Status = "mockup", "done"
	if blockersOpen(mock, all) {
		t.Error("released when the blocker is done")
	}
	if blockersOpen(Item{ID: "BL-030", Stage: "build", BlockedBy: []string{"BL-999"}}, all) {
		t.Error("a missing blocker holds nothing back")
	}
	if got := parseItem("x.md", []byte("---\nid: BL-017\nblocked_by: [BL-016, BL-015]\n---\n")).BlockedBy; len(got) != 2 {
		t.Errorf("blocked_by parse: %v", got)
	}
}
