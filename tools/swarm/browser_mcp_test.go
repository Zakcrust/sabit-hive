package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeHive makes a hive directory whose browser server is the given script.
func fakeHive(t *testing.T, script string, installed bool) *BrowserMCP {
	t.Helper()
	hive := t.TempDir()
	d := filepath.Join(hive, "tools", "browser-mcp")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "server.mjs"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	if installed {
		pc := filepath.Join(d, "node_modules", "playwright-core")
		os.MkdirAll(pc, 0o755)
		os.WriteFile(filepath.Join(pc, "package.json"), []byte("{}"), 0o644)
	}
	return newBrowserMCP(hive)
}

func readMCP(t *testing.T, root string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, ".kiro", "settings", "mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestBrowserRegisterWritesEntry(t *testing.T) {
	b := fakeHive(t, "", true)
	root := t.TempDir()
	res, err := b.Register(root, []string{"docs/backlog/reports", "media"})
	if err != nil || res != RegAdded {
		t.Fatalf("got %v %v", res, err)
	}
	e := readMCP(t, root)["mcpServers"].(map[string]any)["browser"].(map[string]any)
	if !filepath.IsAbs(e["command"].(string)) {
		t.Fatalf("command is not absolute: %v", e["command"])
	}
	if args := e["args"].([]any); len(args) != 1 || args[0] != b.script() {
		t.Fatalf("args %v", args)
	}
	env := e["env"].(map[string]any)
	if env["BROWSER_MCP_ROOT"] != root || env["BROWSER_MCP_SAVE_DIRS"] != "docs/backlog/reports,media" || env[browserMarker] != "1" {
		t.Fatalf("env %v", env)
	}
	if res, _ := b.Register(root, []string{"docs/backlog/reports", "media"}); res != RegUnchanged {
		t.Fatalf("second run: %v", res)
	}
	if res, _ := b.Register(root, []string{"docs/backlog/reports"}); res != RegUpdated {
		t.Fatalf("changed dirs: %v", res)
	}
}

func TestBrowserRegisterKeepsOtherServersAndFields(t *testing.T) {
	b := fakeHive(t, "", true)
	root := t.TempDir()
	p := filepath.Join(root, ".kiro", "settings", "mcp.json")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(`{"other":{"x":1},"mcpServers":{"figcraft":{"url":"http://x"}}}`), 0o644)
	if _, err := b.Register(root, nil); err != nil {
		t.Fatal(err)
	}
	v := readMCP(t, root)
	if !reflect.DeepEqual(v["other"], map[string]any{"x": float64(1)}) {
		t.Fatalf("other field lost: %v", v)
	}
	s := v["mcpServers"].(map[string]any)
	if s["figcraft"] == nil || s["browser"] == nil {
		t.Fatalf("servers %v", s)
	}
}

func TestBrowserRegisterKeepsDisabled(t *testing.T) {
	b := fakeHive(t, "", true)
	root := t.TempDir()
	b.Register(root, []string{"a"})
	p := filepath.Join(root, ".kiro", "settings", "mcp.json")
	v := readMCP(t, root)
	v["mcpServers"].(map[string]any)["browser"].(map[string]any)["disabled"] = true
	raw, _ := json.Marshal(v)
	os.WriteFile(p, raw, 0o644)
	if res, _ := b.Register(root, []string{"a", "b"}); res != RegUpdated {
		t.Fatalf("got %v", res)
	}
	if readMCP(t, root)["mcpServers"].(map[string]any)["browser"].(map[string]any)["disabled"] != true {
		t.Fatal("disabled flag was dropped")
	}
}

func TestBrowserRegisterLeavesCustomAndBrokenFiles(t *testing.T) {
	b := fakeHive(t, "", true)
	root := t.TempDir()
	p := filepath.Join(root, ".kiro", "settings", "mcp.json")
	os.MkdirAll(filepath.Dir(p), 0o755)

	custom := `{"mcpServers":{"browser":{"command":"mine"}}}`
	os.WriteFile(p, []byte(custom), 0o644)
	if res, err := b.Register(root, nil); res != RegCustom || err != nil {
		t.Fatalf("custom: %v %v", res, err)
	}
	if got, _ := os.ReadFile(p); string(got) != custom {
		t.Fatal("a custom entry was overwritten")
	}

	broken := `{"mcpServers": `
	os.WriteFile(p, []byte(broken), 0o644)
	if _, err := b.Register(root, nil); err == nil {
		t.Fatal("expected an error for invalid JSON")
	}
	if got, _ := os.ReadFile(p); string(got) != broken {
		t.Fatal("an unreadable file was overwritten")
	}
}

func TestBrowserRegisterSkippedWithoutDependencies(t *testing.T) {
	b := fakeHive(t, "", false)
	root := t.TempDir()
	if res, err := b.Register(root, nil); res != RegSkipped || err != nil {
		t.Fatalf("%v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(root, ".kiro")); err == nil {
		t.Fatal("wrote files although the browser is not installed")
	}
}

func TestBrowserCheck(t *testing.T) {
	ctx := context.Background()
	ok := fakeHive(t, `console.log(JSON.stringify({ok:true,chromium:"1.2.3",source:"stub"}))`, true)
	if s := ok.Check(ctx); !s.OK || s.Chromium != "1.2.3" || ok.Status().Chromium != "1.2.3" {
		t.Fatalf("%+v", s)
	}
	bad := fakeHive(t, `console.log(JSON.stringify({ok:false,error:"no chromium",hint:"install one"}))`, true)
	if s := bad.Check(ctx); s.OK || s.Error != "no chromium" || s.Hint != "install one" {
		t.Fatalf("%+v", s)
	}
	crash := fakeHive(t, `console.error("boom"); process.exit(1)`, true)
	if s := crash.Check(ctx); s.OK || !strings.Contains(s.Error, "boom") || s.Hint == "" {
		t.Fatalf("%+v", s)
	}
	none := fakeHive(t, ``, false)
	if s := none.Check(ctx); s.OK || s.Installed || s.Hint == "" {
		t.Fatalf("%+v", s)
	}
}

func TestBrowserSaveDirs(t *testing.T) {
	p := &Project{Preset: &Preset{Media: []string{"media", "./media/", "../x", "docs/backlog/reports", "a,b"}}}
	got := browserSaveDirs(p)
	if !reflect.DeepEqual(got, []string{"docs/backlog/reports", "media"}) {
		t.Fatalf("%v", got)
	}
	if got := browserSaveDirs(nil); !reflect.DeepEqual(got, []string{"docs/backlog/reports"}) {
		t.Fatalf("%v", got)
	}
}

func TestWriteEnvFillsChromiumPath(t *testing.T) {
	old := findChromium
	defer func() { findChromium = old }()
	write := func() string {
		root := t.TempDir()
		os.WriteFile(filepath.Join(root, ".env.example"), []byte("PORT=1\n# Playwright\nPW_CHROMIUM_PATH=\nOTHER=x\n"), 0o644)
		if err := writeEnv(root, ProjectMeta{DB: "d", APIPort: 1, WebPort: 2}, 5433, "/x"); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(root, ".env"))
		return string(b)
	}
	findChromium = func() string { return "/opt/chrome" }
	if got := write(); !strings.Contains(got, "\nPW_CHROMIUM_PATH=/opt/chrome\n") || strings.Count(got, "PW_CHROMIUM_PATH") != 1 {
		t.Fatalf("not filled:\n%s", got)
	}
	findChromium = func() string { return "" }
	if got := write(); !strings.Contains(got, "\nPW_CHROMIUM_PATH=\n") {
		t.Fatalf("should stay empty:\n%s", got)
	}
}

func TestFindChromiumPrefersNewestCachedRevision(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PW_CHROMIUM_PATH", "")
	t.Setenv("BROWSER_MCP_CHROMIUM", "")
	for _, r := range []string{"900", "1228"} {
		d := filepath.Join(home, ".cache", "ms-playwright", "chromium-"+r, "chrome-linux64")
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "chrome"), []byte("x"), 0o755)
	}
	if got := findChromium(); !strings.Contains(got, "chromium-1228") {
		t.Fatalf("got %s", got)
	}
	t.Setenv("PW_CHROMIUM_PATH", filepath.Join(home, "mine"))
	os.WriteFile(filepath.Join(home, "mine"), []byte("x"), 0o755)
	if got := findChromium(); got != filepath.Join(home, "mine") {
		t.Fatalf("env should win, got %s", got)
	}
}

func TestBrowserRegisterWritesAgyConfigs(t *testing.T) {
	b := fakeHive(t, "", true)
	root := t.TempDir()
	if res, err := b.Register(root, []string{"docs/backlog/reports", "media"}); err != nil || res != RegAdded {
		t.Fatalf("Register: %v %v", res, err)
	}
	rawWS, err := os.ReadFile(filepath.Join(root, ".gemini", "mcp_config.json"))
	if err != nil {
		t.Fatalf("read workspace .gemini/mcp_config.json: %v", err)
	}
	var ws map[string]any
	if err := json.Unmarshal(rawWS, &ws); err != nil {
		t.Fatalf("unmarshal workspace mcp_config.json: %v", err)
	}
	wsBrowser := ws["mcpServers"].(map[string]any)["browser"].(map[string]any)
	wsEnv := wsBrowser["env"].(map[string]any)
	if wsEnv["BROWSER_MCP_ROOT"] != root || wsEnv["BROWSER_MCP_SAVE_DIRS"] != "docs/backlog/reports,media" || wsEnv[browserMarker] != "1" {
		t.Fatalf("workspace env %v", wsEnv)
	}

	globalPath := filepath.Join(t.TempDir(), "mcp_config.json")
	os.WriteFile(globalPath, []byte(`{"mcpServers":{"figcraft":{"command":"figcraft-cli"}}}`), 0o644)
	origPath := agyMCPConfigPath
	agyMCPConfigPath = func() string { return globalPath }
	t.Cleanup(func() { agyMCPConfigPath = origPath })

	if res, err := b.RegisterAgyGlobal([]string{"docs/backlog/reports", "media"}); err != nil || res != RegAdded {
		t.Fatalf("RegisterAgyGlobal: %v %v", res, err)
	}
	rawGlobal, err := os.ReadFile(globalPath)
	if err != nil {
		t.Fatalf("read global mcp_config.json: %v", err)
	}
	var gl map[string]any
	if err := json.Unmarshal(rawGlobal, &gl); err != nil {
		t.Fatalf("unmarshal global mcp_config.json: %v", err)
	}
	servers := gl["mcpServers"].(map[string]any)
	if servers["figcraft"] == nil || servers["browser"] == nil {
		t.Fatalf("expected figcraft and browser in global config: %v", servers)
	}
	glEnv := servers["browser"].(map[string]any)["env"].(map[string]any)
	if _, hasRoot := glEnv["BROWSER_MCP_ROOT"]; hasRoot {
		t.Fatalf("global agy config should not hardcode BROWSER_MCP_ROOT: %v", glEnv)
	}
	if glEnv["BROWSER_MCP_SAVE_DIRS"] != "docs/backlog/reports,media" || glEnv[browserMarker] != "1" {
		t.Fatalf("global env %v", glEnv)
	}
}
