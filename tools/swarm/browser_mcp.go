package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The hive's own headless browser (tools/browser-mcp) is an MCP server over stdio. Each project gets an entry
// "browser" in <root>/.kiro/settings/mcp.json (for kiro-cli) and <root>/.gemini/mcp_config.json, plus the
// user-level Antigravity config (~/.gemini/antigravity/mcp_config.json) for agy.

const browserMarker = "SABIT_HIVE_MANAGED"

// BrowserStatus is what the monitor shows and what a start-up check reports.
type BrowserStatus struct {
	Installed bool   `json:"installed"` // node_modules is present
	Node      string `json:"node,omitempty"`
	OK        bool   `json:"ok"`
	Chromium  string `json:"chromium,omitempty"`
	Source    string `json:"source,omitempty"`
	Error     string `json:"error,omitempty"`
	Hint      string `json:"hint,omitempty"`
	Checked   string `json:"checked,omitempty"`
}

type BrowserMCP struct {
	Hive string

	mu     sync.Mutex
	status BrowserStatus
}

func newBrowserMCP(hive string) *BrowserMCP { return &BrowserMCP{Hive: hive} }

func (b *BrowserMCP) dir() string    { return filepath.Join(b.Hive, "tools", "browser-mcp") }
func (b *BrowserMCP) script() string { return filepath.Join(b.dir(), "server.mjs") }

func (b *BrowserMCP) Installed() bool {
	if _, err := os.Stat(b.script()); err != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(b.dir(), "node_modules", "playwright-core", "package.json"))
	return err == nil
}

func (b *BrowserMCP) Status() BrowserStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.status
	s.Installed = b.Installed()
	if !s.Installed && s.Hint == "" {
		s.Hint = "run `make browser-setup` in the hive repository"
	}
	return s
}

// Check starts the browser, loads a page and takes a screenshot (node server.mjs --check --json).
func (b *BrowserMCP) Check(ctx context.Context) BrowserStatus {
	s := BrowserStatus{Installed: b.Installed(), Checked: time.Now().Format(time.RFC3339)}
	node, err := exec.LookPath("node")
	switch {
	case err != nil:
		s.Error, s.Hint = "node is not installed", "install Node.js 18 or newer"
	case !s.Installed:
		s.Node = node
		s.Error, s.Hint = "the browser's dependencies are not installed", "run `make browser-setup` in the hive repository"
	default:
		s.Node = node
		cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, node, b.script(), "--check", "--json")
		cmd.Dir = b.dir()
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		runErr := cmd.Run()
		var r struct {
			OK       bool   `json:"ok"`
			Chromium string `json:"chromium"`
			Source   string `json:"source"`
			Error    string `json:"error"`
			Hint     string `json:"hint"`
		}
		if json.Unmarshal(bytes.TrimSpace(out.Bytes()), &r) == nil && (r.OK || r.Error != "") {
			s.OK, s.Chromium, s.Source, s.Error, s.Hint = r.OK, r.Chromium, r.Source, r.Error, r.Hint
		} else if runErr != nil {
			msg := strings.TrimSpace(errb.String())
			if cctx.Err() != nil {
				msg = "the check timed out"
			}
			if msg == "" {
				msg = runErr.Error()
			}
			s.Error = clip(msg, 400)
		}
		if !s.OK && s.Hint == "" {
			s.Hint = "set PW_CHROMIUM_PATH or BROWSER_MCP_CHROMIUM to a Chromium binary"
		}
	}
	b.mu.Lock()
	b.status = s
	b.mu.Unlock()
	return s
}

// RegisterResult says what Register did.
type RegisterResult string

const (
	RegAdded     RegisterResult = "added"
	RegUpdated   RegisterResult = "updated"
	RegUnchanged RegisterResult = "unchanged"
	RegCustom    RegisterResult = "custom"  // a "browser" entry the hive did not write is left alone
	RegSkipped   RegisterResult = "skipped" // dependencies not installed
)

// agyMCPConfigPath returns the user-level Antigravity MCP config path. Overridden in tests.
var agyMCPConfigPath = func() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity", "mcp_config.json")
}

// Register writes the "browser" entry into <root>/.kiro/settings/mcp.json and <root>/.gemini/mcp_config.json,
// keeping every other server and field intact. saveDirs are the project folders the browser may save screenshots in.
func (b *BrowserMCP) Register(root string, saveDirs []string) (RegisterResult, error) {
	node, script, err := b.resolvedCommand()
	if err != nil || node == "" {
		return RegSkipped, err
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return RegSkipped, err
	}
	envVars := map[string]string{
		"BROWSER_MCP_ROOT":      rootAbs,
		"BROWSER_MCP_SAVE_DIRS": strings.Join(saveDirs, ","),
		browserMarker:           "1",
	}
	res, err := registerBrowserAt(filepath.Join(rootAbs, ".kiro", "settings", "mcp.json"), node, script, envVars)
	if err != nil {
		return res, err
	}
	// Best-effort workspace config for agy; keep kiro result as primary return value.
	_, _ = registerBrowserAt(filepath.Join(rootAbs, ".gemini", "mcp_config.json"), node, script, envVars)
	return res, nil
}

// RegisterAgyGlobal registers the "browser" entry in ~/.gemini/antigravity/mcp_config.json without
// hardcoding BROWSER_MCP_ROOT so server.mjs resolves each project's root from process.cwd().
func (b *BrowserMCP) RegisterAgyGlobal(saveDirs []string) (RegisterResult, error) {
	cfgPath := agyMCPConfigPath()
	if cfgPath == "" {
		return RegSkipped, nil
	}
	node, script, err := b.resolvedCommand()
	if err != nil || node == "" {
		return RegSkipped, err
	}
	envVars := map[string]string{
		"BROWSER_MCP_SAVE_DIRS": strings.Join(saveDirs, ","),
		browserMarker:           "1",
	}
	return registerBrowserAt(cfgPath, node, script, envVars)
}

func (b *BrowserMCP) resolvedCommand() (node, script string, err error) {
	if !b.Installed() {
		return "", "", nil
	}
	node, err = exec.LookPath("node")
	if err != nil {
		return "", "", fmt.Errorf("node is not installed")
	}
	if abs, absErr := filepath.Abs(node); absErr == nil {
		node = abs
	}
	script, err = filepath.Abs(b.script())
	if err != nil {
		return "", "", err
	}
	return node, script, nil
}

func registerBrowserAt(path, node, script string, envVars map[string]string) (RegisterResult, error) {
	top := map[string]json.RawMessage{}
	if data, err := os.ReadFile(path); err == nil {
		if len(bytes.TrimSpace(data)) > 0 {
			if err := json.Unmarshal(data, &top); err != nil {
				return RegSkipped, fmt.Errorf("%s is not valid JSON, left untouched: %v", path, err)
			}
		}
	} else if !os.IsNotExist(err) {
		return RegSkipped, err
	}
	servers := map[string]json.RawMessage{}
	if raw, ok := top["mcpServers"]; ok {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return RegSkipped, fmt.Errorf("%s: mcpServers is not an object, left untouched", path)
		}
	}

	entry := map[string]any{}
	existed := false
	if raw, ok := servers["browser"]; ok {
		existed = true
		var old map[string]any
		if json.Unmarshal(raw, &old) != nil {
			return RegCustom, nil
		}
		env, _ := old["env"].(map[string]any)
		if env == nil || env[browserMarker] != "1" {
			return RegCustom, nil
		}
		entry = old // keeps "disabled" and anything else the user added
	}
	entry["command"] = node
	entry["args"] = []string{script}
	env, _ := entry["env"].(map[string]any)
	if env == nil {
		env = map[string]any{}
	}
	for k, v := range envVars {
		env[k] = v
	}
	entry["env"] = env

	enc, err := json.Marshal(entry)
	if err != nil {
		return RegSkipped, err
	}
	if existed {
		var a, c any
		if json.Unmarshal(servers["browser"], &a) == nil && json.Unmarshal(enc, &c) == nil {
			ab, _ := json.Marshal(a)
			cb, _ := json.Marshal(c)
			if bytes.Equal(ab, cb) {
				return RegUnchanged, nil
			}
		}
	}
	servers["browser"] = enc
	sb, err := json.Marshal(servers)
	if err != nil {
		return RegSkipped, err
	}
	top["mcpServers"] = sb
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return RegSkipped, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return RegSkipped, err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o644); err != nil {
		return RegSkipped, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return RegSkipped, err
	}
	if existed {
		return RegUpdated, nil
	}
	return RegAdded, nil
}

// browserSaveDirs are the folders a project's browser may save screenshots in: the preset's media folders
// and the backlog's report folder.
func browserSaveDirs(p *Project) []string {
	dirs := []string{"docs/backlog/reports"}
	if p != nil && p.Preset != nil {
		for _, m := range p.Preset.Media {
			m = strings.Trim(filepath.ToSlash(filepath.Clean(m)), "/")
			if m == "" || m == "." || strings.HasPrefix(m, "..") || strings.Contains(m, ",") {
				continue
			}
			dup := false
			for _, d := range dirs {
				dup = dup || d == m
			}
			if !dup {
				dirs = append(dirs, m)
			}
		}
	}
	return dirs
}

// RegisterProject registers the browser for one project and reports the outcome in its event log.
func (m *Manager) RegisterBrowser(p *Project) {
	if m.Browser == nil || p == nil {
		return
	}
	dirs := browserSaveDirs(p)
	res, err := m.Browser.Register(p.Root, dirs)
	switch {
	case err != nil:
		p.S.Hub.Emit(Event{Kind: "system", Text: "browser MCP: " + err.Error()})
	case res == RegAdded || res == RegUpdated:
		p.S.Hub.Emit(Event{Kind: "system", Text: "browser MCP registered in .kiro/settings/mcp.json and .gemini/mcp_config.json"})
	}
	if ares, aerr := m.Browser.RegisterAgyGlobal(dirs); aerr != nil {
		p.S.Hub.Emit(Event{Kind: "system", Text: "browser MCP (agy): " + aerr.Error()})
	} else if ares == RegAdded || ares == RegUpdated {
		p.S.Hub.Emit(Event{Kind: "system", Text: "browser MCP registered for agy in ~/.gemini/antigravity/mcp_config.json"})
	}
}

// RegisterAllBrowsers registers the browser in every loaded project and runs one check.
func (m *Manager) RegisterAllBrowsers(ctx context.Context, logf func(string, ...any)) {
	if m.Browser == nil {
		return
	}
	if !m.Browser.Installed() {
		logf("browser MCP: not installed; run `make browser-setup` to give agents a headless browser")
		return
	}
	for _, p := range m.list() {
		m.RegisterBrowser(p)
	}
	s := m.Browser.Check(ctx)
	if s.OK {
		logf("browser MCP: ready (Chromium %s)", s.Chromium)
	} else {
		logf("browser MCP: registered but the browser does not start: %s (%s)", s.Error, s.Hint)
	}
}

func (v *Server) browserRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/browser", func(w http.ResponseWriter, r *http.Request) {
		if v.M.Browser == nil {
			writeJSON(w, BrowserStatus{})
			return
		}
		writeJSON(w, v.M.Browser.Status())
	})
	mux.HandleFunc("POST /api/browser/check", func(w http.ResponseWriter, r *http.Request) {
		if v.M.Browser == nil || v.NoRun {
			http.Error(w, "the browser check is not available in monitor-only mode", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, v.M.Browser.Check(r.Context()))
	})
}
