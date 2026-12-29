package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A project is a copy of the application template in <projectsDir>/<name>, with its own
// git repository, backlog, scheduler, event log and ports. All projects share one Postgres
// container (infra/postgres) and each owns one database in it.

var projectName = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}[a-z0-9]$`)

type ProjectMeta struct {
	Name    string `json:"name"`
	Created string `json:"created"`
	APIPort int    `json:"apiPort"`
	WebPort int    `json:"webPort"`
	DB      string `json:"db"`
	// Preset names the folder in presets/. A project without it was made before presets existed and is software-engineering.
	Preset string `json:"preset,omitempty"`
}

type Project struct {
	Name   string
	Root   string
	Meta   ProjectMeta
	S      *Sched
	Preset *Preset

	mu       sync.Mutex
	setup    string // "" | running | ok | failed
	setupMsg string

	prod prodState // the Production dialog's job and last scan

	gitBrief briefCache // the project list's one-line git status

	// ctx stops this project's scheduler, its agent runs and its setup.
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{} // closed when the scheduler loop has returned
}

type ProjectInfo struct {
	Name      string   `json:"name"`
	Path      string   `json:"path"`
	APIPort   int      `json:"apiPort"`
	WebPort   int      `json:"webPort"`
	DB        string   `json:"db"`
	Preset    string   `json:"preset"`
	Paused    bool     `json:"paused"`
	Running   int      `json:"running"`
	Items     int      `json:"items"`
	Escalated int      `json:"escalated"`
	Credits   float64  `json:"credits"`
	Setup     string   `json:"setup"`
	SetupMsg  string   `json:"setupMsg,omitempty"`
	Git       GitBrief `json:"git"`
}

type Manager struct {
	Subs       *SubStore   // the email list; nil in tests that do not need it
	CF         *CFStore    // the Cloudflare token, set once for every project
	Tokens     *tokenStore // each project's GitHub token (Git tab), kept outside the project folders
	Browser    *BrowserMCP // the hive's headless browser; nil in tests that do not need it
	Hive       string      // the Sabit Hive repository (template, agents, infra)
	Dir        string      // projects directory
	PGDir      string      // infra/postgres
	Cfg        Config
	NoRun      bool
	RunnerKind string
	NewRunner  func(root string) Runner
	// Setup prepares a new project (dependencies, shared database). Replaceable in tests.
	Setup func(p *Project) error
	// CheckKiro tests the installed kiro-cli. Replaceable in tests.
	CheckKiro func() KiroStatus
	// CheckAgy tests the installed agy CLI. Replaceable in tests.
	CheckAgy func() AgyStatus
	// DropDB removes the project's database and role. Replaceable in tests.
	DropDB func(p *Project) error
	// ProdDB creates a production role and database in the shared Postgres. Replaceable in tests.
	ProdDB func(ctx context.Context, name, pw string) error

	ctx      context.Context
	mu       sync.Mutex
	rmu      sync.RWMutex // protects RunnerKind and NewRunner
	projects map[string]*Project

	kmu    sync.Mutex
	kiro   KiroStatus
	kiroAt time.Time

	amu   sync.Mutex
	agy   AgyStatus
	agyAt time.Time

	smu    sync.Mutex
	extras map[string]*extraStatusEntry
}

type extraStatusEntry struct {
	status CLIStatus
	at     time.Time
}

func cachedCLIStatus(noRun bool, mu *sync.Mutex, cached *CLIStatus, at *time.Time, check func() CLIStatus, label string) CLIStatus {
	if noRun || check == nil {
		return CLIStatus{OK: true}
	}
	mu.Lock()
	defer mu.Unlock()
	if time.Since(*at) > 30*time.Second {
		was := *cached
		*cached, *at = check(), time.Now()
		if !cached.OK && cached.Message != was.Message {
			log.Printf("%s: %s", label, cached.Message)
		}
	}
	return *cached
}

// Kiro returns the kiro-cli status, re-checked at most every 30 seconds so that
// updating the CLI takes effect without restarting the hive.
func (m *Manager) Kiro() KiroStatus {
	return cachedCLIStatus(m.NoRun, &m.kmu, &m.kiro, &m.kiroAt, m.CheckKiro, "kiro-cli")
}

// Agy returns the agy CLI status, re-checked at most every 30 seconds so that
// updating the CLI takes effect without restarting the hive.
func (m *Manager) Agy() AgyStatus {
	return cachedCLIStatus(m.NoRun, &m.amu, &m.agy, &m.agyAt, m.CheckAgy, "agy")
}

// GetRunnerKind returns the active runner ID safely.
func (m *Manager) GetRunnerKind() string {
	m.rmu.RLock()
	defer m.rmu.RUnlock()
	return m.RunnerKind
}

// CLIStatusFor returns the cached CLI status for any registered runner ID.
func (m *Manager) CLIStatusFor(kind string) CLIStatus {
	d, ok := findRunnerDescriptor(kind)
	if !ok {
		return CLIStatus{Runner: kind, Message: fmt.Sprintf("unknown runner %q", kind)}
	}
	switch d.ID {
	case "kiro":
		return m.Kiro()
	case "agy":
		return m.Agy()
	default:
		if m.NoRun {
			return CLIStatus{OK: true, Runner: d.ID}
		}
		m.smu.Lock()
		if m.extras == nil {
			m.extras = map[string]*extraStatusEntry{}
		}
		ent, exists := m.extras[d.ID]
		if !exists {
			ent = &extraStatusEntry{}
			m.extras[d.ID] = ent
		}
		m.smu.Unlock()
		return cachedCLIStatus(m.NoRun, &m.smu, &ent.status, &ent.at, d.Check, d.ID)
	}
}

func (m *Manager) gate() string {
	if s := m.CLIStatusFor(m.GetRunnerKind()); !s.OK {
		return s.Message
	}
	return ""
}

func (m *Manager) newRunner(root string) Runner {
	m.rmu.RLock()
	fn := m.NewRunner
	kind := m.RunnerKind
	m.rmu.RUnlock()
	if fn != nil {
		return fn(root)
	}
	return newRunnerForKind(kind, root)
}

func newManager(ctx context.Context, hive string, cfg Config, noRun bool) *Manager {
	dir := expandDir(cfg.ProjectsDir, hive)
	kind := resolveRunnerKind(hive, "")
	return &Manager{
		Hive: hive, Dir: filepath.Clean(dir), PGDir: filepath.Join(hive, "infra", "postgres"),
		Cfg: cfg, NoRun: noRun, RunnerKind: kind, ctx: ctx, CF: newCFStore(), Tokens: newTokenStore(),
		NewRunner: func(root string) Runner { return newRunnerForKind(kind, root) },
		Setup:     defaultSetup,
		DropDB:    defaultDropDB,
		ProdDB:    defaultProdDB,
		CheckKiro: func() KiroStatus { return checkKiro(kiroBin()) },
		CheckAgy:  func() AgyStatus { return checkAgy(agyBin()) },
		projects:  map[string]*Project{},
	}
}

// SetRunnerKind switches the active agent CLI runner live across the manager and all loaded projects.
// In-flight runs continue on their current runner; the new runner takes effect on the next run.
func (m *Manager) SetRunnerKind(kind string) error {
	d, ok := findRunnerDescriptor(kind)
	if !ok {
		return fmt.Errorf("unknown runner %q (supported: %s)", kind, strings.Join(supportedRunners(), ", "))
	}
	m.rmu.Lock()
	changed := m.RunnerKind != d.ID
	m.RunnerKind = d.ID
	m.NewRunner = func(root string) Runner { return d.NewRunner(root) }
	newRunnerFn := m.NewRunner
	m.rmu.Unlock()

	m.kmu.Lock()
	m.kiroAt = time.Time{}
	m.kmu.Unlock()
	m.amu.Lock()
	m.agyAt = time.Time{}
	m.amu.Unlock()
	m.smu.Lock()
	m.extras = nil
	m.smu.Unlock()

	for _, p := range m.list() {
		p.S.SetRunner(newRunnerFn(p.Root))
		if changed && p.S.Hub != nil {
			p.S.Hub.Emit(Event{Kind: "system", Text: fmt.Sprintf("Runner switched to %s (applies to next runs)", d.ID)})
		}
	}
	return nil
}

// expandDir resolves the projects directory: "~" and "~/x" are under the home directory,
// other relative paths are under the Sabit Hive repository.
func expandDir(dir, hive string) string {
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(dir, "~"))
		}
	}
	if !filepath.IsAbs(dir) {
		return filepath.Join(hive, dir)
	}
	return dir
}

// Load attaches every project found in the projects directory.
func (m *Manager) Load() error {
	paths, _ := filepath.Glob(filepath.Join(m.Dir, "*", "swarm.project.json"))
	sort.Strings(paths)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mp := range paths {
		p, err := m.build(filepath.Dir(mp))
		var pe *presetError
		if errors.As(err, &pe) {
			log.Printf("project %s is not loaded: %v", filepath.Base(filepath.Dir(mp)), err)
			continue
		}
		if err != nil {
			return fmt.Errorf("%s: %w", mp, err)
		}
		m.projects[p.Name] = p
		if !m.NoRun {
			m.startLoop(p)
		}
	}
	return nil
}

func (m *Manager) startLoop(p *Project) {
	p.ctx, p.cancel = context.WithCancel(m.ctx)
	done := make(chan struct{})
	p.done = done
	go func() {
		p.S.Loop(p.ctx)
		close(done)
	}()
}

// stop ends the project's scheduler and kills its running agents.
func (m *Manager) stop(p *Project) error {
	if p.cancel == nil {
		return nil
	}
	p.cancel()
	select {
	case <-p.done:
		return nil
	case <-time.After(30 * time.Second):
		return fmt.Errorf("the project's agents did not stop within 30 seconds")
	}
}

func (m *Manager) build(root string) (*Project, error) {
	b, err := os.ReadFile(filepath.Join(root, "swarm.project.json"))
	if err != nil {
		return nil, err
	}
	var meta ProjectMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		return nil, err
	}
	if meta.Name == "" {
		meta.Name = filepath.Base(root)
	}
	pr, err := loadPreset(m.Hive, firstNonEmpty(meta.Preset, legacyPreset))
	if err != nil {
		return nil, &presetError{err}
	}
	cfg, err := loadConfig(root)
	if err != nil {
		return nil, err
	}
	hub, err := newHub(root)
	if err != nil {
		return nil, err
	}
	s := newSched(root, cfg, hub, m.newRunner(root))
	s.P = pr
	s.Gate = m.gate
	s.OnLimit = m.limitReached
	return &Project{Name: meta.Name, Root: root, Meta: meta, S: s, Preset: pr}, nil
}

// limitReached pauses every project: the usage limit belongs to the account, so every run would fail the same way
// and count as a failure of whatever item it was on. A project already paused keeps its own reason.
func (m *Manager) limitReached(reason string) {
	for _, p := range m.list() {
		if p.S == nil {
			continue
		}
		p.S.mu.Lock()
		paused := p.S.paused
		p.S.mu.Unlock()
		if !paused {
			p.S.Pause(reason)
		}
	}
}

func (m *Manager) Get(name string) *Project {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.projects[name]
}

func (m *Manager) list() []*Project {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Project, 0, len(m.projects))
	for _, p := range m.projects {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (m *Manager) Info() []ProjectInfo {
	out := []ProjectInfo{}
	for _, p := range m.list() {
		items, _ := loadItems(p.Root)
		esc := 0
		for _, it := range items {
			if it.Status == "escalated" {
				esc++
			}
		}
		s := p.S
		s.mu.Lock()
		info := ProjectInfo{Name: p.Name, Path: p.Root, APIPort: p.Meta.APIPort, WebPort: p.Meta.WebPort, DB: p.Meta.DB, Preset: p.S.P.Name,
			Paused: s.paused, Running: len(s.running), Items: len(items), Escalated: esc, Credits: s.credits}
		s.mu.Unlock()
		p.mu.Lock()
		info.Setup, info.SetupMsg = p.setup, p.setupMsg
		p.mu.Unlock()
		info.Git = p.gitBrief.get(p.Root)
		out = append(out, info)
	}
	return out
}

// Watch enforces the credit cap across all projects.
func (m *Manager) Watch(ctx context.Context) {
	if m.Cfg.MaxCreditsTotal <= 0 {
		return
	}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			var total float64
			ps := m.list()
			for _, p := range ps {
				p.S.mu.Lock()
				total += p.S.credits
				p.S.mu.Unlock()
			}
			if total < m.Cfg.MaxCreditsTotal {
				continue
			}
			for _, p := range ps {
				p.S.mu.Lock()
				paused := p.S.paused
				p.S.mu.Unlock()
				if !paused {
					p.S.Pause(fmt.Sprintf("E6: total credit budget %.1f reached (%.1f used across projects)", m.Cfg.MaxCreditsTotal, total))
				}
			}
		}
	}
}

// presetError marks a project whose preset cannot be loaded. The hive skips that project and keeps going.
type presetError struct{ error }

func (e *presetError) Unwrap() error { return e.error }

// Create scaffolds a project with the default preset.
func (m *Manager) Create(name string) (*Project, error) { return m.CreateWith(name, "") }

// CreateWith scaffolds a project from a preset (empty means the default) and starts its setup in the background.
func (m *Manager) CreateWith(name, preset string) (*Project, error) {
	if !projectName.MatchString(name) {
		return nil, fmt.Errorf("name must be 3-32 characters: lowercase letters, digits and hyphens, starting with a letter")
	}
	pr, err := loadPreset(m.Hive, firstNonEmpty(preset, defaultPresetName))
	if err != nil {
		return nil, fmt.Errorf("unknown or invalid preset %q: %v", firstNonEmpty(preset, defaultPresetName), err)
	}
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("cannot create %s: %v", m.Dir, err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	root := filepath.Join(m.Dir, name)
	if _, taken := m.projects[name]; taken {
		return nil, fmt.Errorf("project %q already exists", name)
	}
	if _, err := os.Lstat(root); err == nil {
		return nil, fmt.Errorf("%s already exists and is not a Sabit Hive project", root)
	}

	pgPort := 0
	if pr.Database {
		if pgPort, err = ensurePgEnv(m.PGDir); err != nil {
			return nil, fmt.Errorf("shared database settings: %w", err)
		}
	}
	used := map[int]bool{}
	for _, p := range m.projects {
		used[p.Meta.APIPort], used[p.Meta.WebPort] = true, true
	}
	api, web := nextPort(8100, used), nextPort(5200, used)
	if api == 0 || web == 0 {
		return nil, fmt.Errorf("no free port for the backend or the web app")
	}
	meta := ProjectMeta{Name: name, Created: time.Now().UTC().Format(time.RFC3339), APIPort: api, WebPort: web, Preset: pr.Name}
	if pr.Database {
		meta.DB = strings.ReplaceAll(name, "-", "_")
		if meta.DB == hiveDB() {
			return nil, fmt.Errorf("the name %q is reserved: its database would be the one that holds the hive's own settings", name)
		}
	}

	fail := func(err error) (*Project, error) {
		os.RemoveAll(root) // it did not exist before this call
		return nil, err
	}
	if err := scaffold(m.Hive, filepath.Join(m.Hive, pr.Template), root, name); err != nil {
		return fail(fmt.Errorf("copying the template: %w", err))
	}
	if pr.Overlay != "" {
		if err := scaffold(m.Hive, filepath.Join(m.Hive, pr.Overlay), root, name); err != nil {
			return fail(fmt.Errorf("copying the overlay: %w", err))
		}
	}
	kiroAgents := filepath.Join(m.Hive, pr.KiroAgents)
	if _, err := os.Stat(kiroAgents); err == nil {
		if err := os.MkdirAll(filepath.Join(root, ".kiro"), 0o755); err != nil {
			return fail(err)
		}
		if err := os.Symlink(kiroAgents, filepath.Join(root, ".kiro", "agents")); err != nil {
			return fail(fmt.Errorf("linking kiro agents: %w", err))
		}
	}
	if pr.Database {
		if err := writeEnv(root, meta, pgPort, m.PGDir); err != nil {
			return fail(err)
		}
	}
	pcfg := m.Cfg
	pcfg.ProjectsDir, pcfg.MaxCreditsTotal = "", 0
	if err := writeJSON0(filepath.Join(root, "swarm.config.json"), pcfg); err != nil {
		return fail(err)
	}
	if err := writeJSON0(filepath.Join(root, "swarm.project.json"), meta); err != nil {
		return fail(err)
	}
	readme := fmt.Sprintf("# %s\n\nBuilt by Sabit Hive from the %s preset. Agents read `AGENTS.md`.\n", name, pr.Title)
	if filepath.Clean(pr.Template) == "." {
		readme = fmt.Sprintf("# %s\n\nBuilt by Sabit Hive from the Go + SvelteKit template. Agents read `AGENTS.md`.\n\n- API: http://localhost:%d (`make dev`)\n- Web: http://localhost:%d\n- Database: `%s` on the shared Sabit Hive Postgres (`make db-up`)\n", name, api, web, meta.DB)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte(readme), 0o644); err != nil {
		return fail(err)
	}
	warns := gitInit(root)

	p, err := m.build(root)
	if err != nil {
		return fail(err)
	}
	for _, w := range warns {
		p.S.Hub.Emit(Event{Kind: "system", Text: "git: " + w})
	}
	p.S.Hub.Emit(Event{Kind: "system", Text: fmt.Sprintf("project %s created in %s (api :%d, web :%d, database %s)", name, root, api, web, meta.DB)})
	m.projects[name] = p
	if !m.NoRun {
		m.RegisterBrowser(p)
		p.S.Pause("setting up the project")
		m.startLoop(p)
		go m.runSetup(p)
	}
	return p, nil
}

// RunSetup retries the setup of a project whose setup failed.
func (m *Manager) RunSetup(p *Project) error {
	p.mu.Lock()
	busy := p.setup == "running"
	p.mu.Unlock()
	if busy {
		return fmt.Errorf("setup is already running")
	}
	p.S.Pause("setting up the project")
	go m.runSetup(p)
	return nil
}

func (m *Manager) runSetup(p *Project) {
	p.mu.Lock()
	if p.setup == "running" {
		p.mu.Unlock()
		return
	}
	p.setup, p.setupMsg = "running", ""
	p.mu.Unlock()

	err := m.Setup(p)

	p.mu.Lock()
	if err != nil {
		p.setup, p.setupMsg = "failed", err.Error()
	} else {
		p.setup = "ok"
	}
	p.mu.Unlock()
	if err != nil {
		p.S.Pause("E7: project setup failed: " + err.Error())
		return
	}
	p.S.Resume()
}

func defaultSetup(p *Project) error {
	for _, step := range p.Preset.Setup {
		name := strings.Join(step, " ")
		parent := p.ctx
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithTimeout(parent, 20*time.Minute)
		cmd := exec.CommandContext(ctx, step[0], step[1:]...)
		cmd.Dir = p.Root
		killTree(cmd)
		out, err := cmd.CombinedOutput()
		cancel()
		text := "setup: " + name + " ok"
		if err != nil {
			text = "setup: " + name + " failed"
		}
		p.S.Hub.Emit(Event{Kind: "system", Text: text, Detail: tailStr(string(out), 1500)})
		if err != nil {
			return fmt.Errorf("%s: %v", name, err)
		}
	}
	return nil
}

func tailStr(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

/* ---------- scaffold ---------- */

var skipAnyDepth = map[string]bool{".git": true, "node_modules": true, ".svelte-kit": true, ".codebase-memory": true, "coverage": true}
var skipTop = map[string]bool{"tools": true, "infra": true, "projects": true, "presets": true, ".swarm": true, ".kiro": true,
	"swarm.config.json": true, "swarm.project.json": true, "README.md": true}

func skipPath(rel string, isDir bool) bool {
	rel = filepath.ToSlash(rel)
	base := filepath.Base(rel)
	if skipAnyDepth[base] || skipTop[rel] {
		return true
	}
	switch {
	case rel == "frontend/build" || rel == "frontend/dist" || rel == "backend/bin":
		return true
	case !isDir && strings.HasPrefix(base, ".env") && base != ".env.example" && base != ".env.prod.example":
		return true
	case rel == "docs/backlog/goals" || strings.HasPrefix(rel, "docs/backlog/goals/"):
		return true
	case !isDir && strings.HasPrefix(rel, "docs/backlog/BL-"):
		return true
	case !isDir && strings.HasPrefix(rel, "docs/backlog/reports/") && base != ".gitkeep":
		return true
	case !isDir && strings.HasPrefix(rel, "docs/decisions/DEC-"):
		return true
	}
	return false
}

// scaffold copies src into dst. When src is the hive itself the hive-only folders and live backlog files are
// left out; any other template folder is copied whole, except version-control and dependency folders.
func scaffold(hive, src, dst, name string) error {
	isHive := filepath.Clean(src) == filepath.Clean(hive)
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		if (isHive && skipPath(rel, d.IsDir())) || (!isHive && skipAnyDepth[filepath.Base(rel)]) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			l, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(l, target)
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case d.Type().IsRegular():
			info, err := d.Info()
			if err != nil {
				return err
			}
			return copyFile(path, target, info.Mode().Perm(), name)
		}
		return nil
	})
}

func copyFile(src, dst string, mode fs.FileMode, name string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	head := b
	if len(head) > 8000 {
		head = head[:8000]
	}
	if len(b) < 4<<20 && !strings.Contains(string(head), "\x00") {
		s := strings.ReplaceAll(string(b), "example.com/app", "example.com/"+name)
		s = strings.ReplaceAll(s, "<PROJECT>", name)
		b = []byte(s)
	}
	return os.WriteFile(dst, b, mode)
}

func gitInit(root string) []string {
	var warns []string
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			warns = append(warns, fmt.Sprintf("git %s: %v %s", args[0], err, tailStr(string(out), 300)))
		}
	}
	if f, err := os.OpenFile(filepath.Join(root, ".gitignore"), os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		f.WriteString("\n# Sabit Hive\n/.kiro/\n/swarm.project.json\n")
		f.Close()
	}
	run("init", "-q")
	run("symbolic-ref", "HEAD", "refs/heads/main")
	run("add", "-A")
	run("-c", "user.name=Sabit Hive", "-c", "user.email=hive@localhost", "commit", "-q", "-m", "Initial project from the Sabit Hive template")
	run("config", "core.hooksPath", ".githooks")
	return warns
}

/* ---------- env, ports, shared database ---------- */

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func portFree(p int) bool {
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

func nextPort(start int, used map[int]bool) int {
	for p := start; p < start+2000; p++ {
		if !used[p] && portFree(p) {
			return p
		}
	}
	return 0
}

// ensurePgEnv creates infra/postgres/.env (admin password, port) on first use.
func ensurePgEnv(dir string) (int, error) {
	p := filepath.Join(dir, ".env")
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return 0, err
		}
		port := nextPort(5433, map[int]bool{})
		if port == 0 {
			return 0, fmt.Errorf("no free port for the shared database")
		}
		body := fmt.Sprintf("HIVE_PG_PASSWORD=%s\nHIVE_PG_PORT=%d\n", randHex(16), port)
		return port, os.WriteFile(p, []byte(body), 0o600)
	}
	if err != nil {
		return 0, err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "HIVE_PG_PORT="); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return n, nil
			}
		}
	}
	return 5433, nil
}

// writeEnv builds the project's .env from .env.example.
func writeEnv(root string, meta ProjectMeta, pgPort int, pgDir string) error {
	pw := randHex(16)
	set := map[string]string{
		"APP_ENV":             "dev",
		"PORT":                strconv.Itoa(meta.APIPort),
		"WEB_PORT":            strconv.Itoa(meta.WebPort),
		"PUBLIC_API_BASE_URL": fmt.Sprintf("http://localhost:%d", meta.APIPort),
		"POSTGRES_USER":       meta.DB,
		"POSTGRES_PASSWORD":   pw,
		"POSTGRES_DB":         meta.DB,
		"DATABASE_URL":        fmt.Sprintf("postgres://%s:%s@localhost:%d/%s?sslmode=disable", meta.DB, pw, pgPort, meta.DB),
		"SHARED_DB":           "1",
		"SHARED_DB_CONTAINER": "sabit-hive-postgres",
		"HIVE_DB_DIR":         pgDir,
	}
	if c := findChromium(); c != "" {
		set["PW_CHROMIUM_PATH"] = c
	}
	b, err := os.ReadFile(filepath.Join(root, ".env.example"))
	if err != nil {
		return err
	}
	var out []string
	done := map[string]bool{}
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		if k, _, ok := strings.Cut(l, "="); ok && !strings.HasPrefix(l, "#") {
			if v, has := set[k]; has {
				out = append(out, k+"="+v)
				done[k] = true
				continue
			}
		}
		out = append(out, l)
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !done[k] {
			out = append(out, k+"="+set[k])
		}
	}
	return os.WriteFile(filepath.Join(root, ".env"), []byte(strings.Join(out, "\n")+"\n"), 0o600)
}

// findChromium returns a Chromium binary on this host for the project's Playwright (PW_CHROMIUM_PATH), or "".
// Playwright cannot download one on some hosts (Ubuntu 20.04). A variable so tests can replace it.
var findChromium = func() string {
	for _, k := range []string{"PW_CHROMIUM_PATH", "BROWSER_MCP_CHROMIUM"} {
		if p := os.Getenv(k); p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	// Full Chrome for Testing, newest revision first: it works with any Playwright version that accepts a path.
	hits, _ := filepath.Glob(filepath.Join(home, ".cache", "ms-playwright", "chromium-*", "chrome-linux64", "chrome"))
	sort.Slice(hits, func(i, j int) bool { return chromiumRev(hits[i]) > chromiumRev(hits[j]) })
	for _, h := range hits {
		if st, err := os.Stat(h); err == nil && !st.IsDir() {
			return h
		}
	}
	return ""
}

func chromiumRev(path string) int {
	dir := filepath.Base(filepath.Dir(filepath.Dir(path)))
	n, _ := strconv.Atoi(strings.TrimPrefix(dir, "chromium-"))
	return n
}

func writeJSON0(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

/* ---------- remove and purge ---------- */

var dbIdent = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
var containerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// Delete stops a project and takes it off the monitor.
// mode "remove": keep the folder and the database (the project can be re-added by hand).
// mode "purge": delete the folder, and drop the database and role.
// confirm must equal the project name.
func (m *Manager) Delete(name, mode, confirm string) error {
	if mode != "remove" && mode != "purge" {
		return fmt.Errorf("mode must be remove or purge")
	}
	m.mu.Lock()
	p := m.projects[name]
	m.mu.Unlock()
	if p == nil {
		return fmt.Errorf("no such project")
	}
	if confirm != name {
		return fmt.Errorf("type the project name to confirm")
	}
	if err := m.safeRoot(p); err != nil {
		return err
	}
	if err := m.stop(p); err != nil {
		return err
	}
	undo := func(err error) error { // leave the project as it was
		if !m.NoRun {
			m.startLoop(p)
		}
		return err
	}
	switch mode {
	case "remove":
		from := filepath.Join(p.Root, "swarm.project.json")
		if err := os.Rename(from, from+".removed"); err != nil {
			return undo(fmt.Errorf("detaching: %w", err))
		}
	case "purge":
		if p.Meta.DB != "" {
			if err := m.DropDB(p); err != nil {
				return undo(fmt.Errorf("dropping the database: %w", err))
			}
		}
		if err := os.RemoveAll(p.Root); err != nil {
			return undo(fmt.Errorf("deleting %s: %w", p.Root, err))
		}
		if m.Tokens != nil {
			m.Tokens.delete(name)
		}
	}
	p.S.Hub.Close()
	m.mu.Lock()
	delete(m.projects, name)
	m.mu.Unlock()
	return nil
}

// safeRoot refuses to delete anything that is not <projectsDir>/<name> holding a project.
func (m *Manager) safeRoot(p *Project) error {
	if !projectName.MatchString(p.Name) || filepath.Clean(p.Root) != filepath.Join(m.Dir, p.Name) {
		return fmt.Errorf("refusing: %s is not a project folder inside %s", p.Root, m.Dir)
	}
	fi, err := os.Lstat(p.Root)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("refusing: %s is not a directory", p.Root)
	}
	if _, err := os.Stat(filepath.Join(p.Root, "swarm.project.json")); err != nil {
		return fmt.Errorf("refusing: %s has no swarm.project.json", p.Root)
	}
	return nil
}

func envValue(root, key string) string {
	b, err := os.ReadFile(filepath.Join(root, ".env"))
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), key+"="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func defaultDropDB(p *Project) error {
	db := p.Meta.DB
	if !dbIdent.MatchString(db) || db != strings.ReplaceAll(p.Name, "-", "_") {
		return fmt.Errorf("unexpected database name %q", db)
	}
	if envValue(p.Root, "SHARED_DB") != "1" {
		// the project had its own compose database: remove it with its volume
		if _, err := os.Stat(filepath.Join(p.Root, "docker-compose.yml")); err == nil {
			cmd := exec.Command("docker", "compose", "down", "-v")
			cmd.Dir = p.Root
			cmd.Run() // best effort: nothing to remove when it never started
		}
		return nil
	}
	c := firstNonEmpty(envValue(p.Root, "SHARED_DB_CONTAINER"), "sabit-hive-postgres")
	if !containerName.MatchString(c) {
		return fmt.Errorf("unexpected container name %q", c)
	}
	out, err := exec.Command("docker", "inspect", "-f", "{{.State.Running}}", c).Output()
	if err != nil {
		return nil // no shared database container, so there is nothing to drop
	}
	if strings.TrimSpace(string(out)) != "true" {
		return fmt.Errorf("the shared database %s is stopped. Run make db-up in any project, or choose Remove", c)
	}
	cmd := exec.Command("docker", dropDBArgs(c, db)...)
	if o, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, tailStr(string(o), 300))
	}
	return nil
}

// dropDBArgs builds the docker exec arguments. Each statement is its own -c: psql runs
// several statements of one -c in a single transaction, and DROP DATABASE cannot.
func dropDBArgs(container, db string) []string {
	return []string{"exec", "-i", container, "psql", "-v", "ON_ERROR_STOP=1", "-q", "-U", "hive", "-d", "postgres",
		"-c", fmt.Sprintf(`DROP DATABASE IF EXISTS "%s" WITH (FORCE)`, db),
		"-c", fmt.Sprintf(`DROP ROLE IF EXISTS "%s"`, db)}
}
