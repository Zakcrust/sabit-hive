package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

type figcraftInfo struct {
	Configured bool
	ConfigPath string
	AppPath    string
	RelayUp    bool
}

func mcpConfigPath(runnerKind string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	if runnerKind == "kiro" {
		return filepath.Join(home, ".kiro", "settings", "mcp.json")
	}
	return filepath.Join(home, ".gemini", "config", "mcp_config.json")
}

func hasFigCraftMCP(path string) bool {
	if path == "" {
		return false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var cfg struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
			URL     string   `json:"url"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(b, &cfg) != nil {
		return false
	}
	fc, ok := cfg.MCPServers["figcraft"]
	if !ok {
		return false
	}
	if fc.URL != "" {
		return true
	}
	if fc.Command == "" {
		return false
	}
	if fc.Command == "node" && len(fc.Args) > 0 {
		if _, err := os.Stat(fc.Args[0]); err != nil {
			return false
		}
		return true
	}
	if filepath.IsAbs(fc.Command) {
		_, err := os.Stat(fc.Command)
		return err == nil
	}
	_, err = exec.LookPath(fc.Command)
	return err == nil
}

func findFigCraftApp() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	var candidates []string
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, "Applications", "FigCraft.app"))
	}
	candidates = append(candidates, "/Applications/FigCraft.app")
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func figcraftAppAgentConnectionPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "FigCraft", "agent-connection.json")
	}
	return filepath.Join(home, ".config", "figcraft", "agent-connection.json")
}

func figcraftRelayUp() bool {
	if p := figcraftAppAgentConnectionPath(); p != "" {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	for port := 3055; port <= 3060; port++ {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 150*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return true
		}
	}
	return false
}

func detectFigCraft(runnerKind string) figcraftInfo {
	cfgPath := mcpConfigPath(runnerKind)
	return figcraftInfo{
		Configured: hasFigCraftMCP(cfgPath),
		ConfigPath: cfgPath,
		AppPath:    findFigCraftApp(),
		RelayUp:    figcraftRelayUp(),
	}
}

func logFigCraftStartup(runnerKind string) {
	info := detectFigCraft(runnerKind)
	if !info.Configured && info.AppPath == "" {
		return
	}
	conn := "disconnected"
	if info.RelayUp {
		conn = "ready"
	}
	app := "not-found"
	if info.AppPath != "" {
		app = info.AppPath
	}
	log.Printf("figcraft: mcp=%v (%s), app=%s, link=%s", info.Configured, info.ConfigPath, app, conn)
}

// openFigCraftForAgent launches the standalone FigCraft app on macOS when swarm-ux starts
// so the user can watch the design process. Skipped during `go test`.
func openFigCraftForAgent(agent string) {
	if agent != "swarm-ux" || testing.Testing() || runtime.GOOS != "darwin" {
		return
	}
	app := findFigCraftApp()
	if app == "" {
		return
	}
	if err := exec.Command("open", "-a", app).Start(); err != nil {
		log.Printf("figcraft: failed to open %s: %v", app, err)
	}
}
