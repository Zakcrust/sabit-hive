package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// The Cloudflare token belongs to the hive, not to a project: one token, set in the monitor, used by every
// project's launch. It lives in <config dir>/cloudflare.env (mode 0600, KEY=value lines, so scripts/prod-launch.sh
// reads the same file). The token is never sent back to the browser: the API shows only its last four characters.

const cfFileName = "cloudflare.env"

type CFStore struct {
	mu   sync.Mutex
	path string
}

func newCFStore() *CFStore { return &CFStore{path: filepath.Join(hiveConfigDir(), cfFileName)} }

// Load returns the token and the server address override. Missing file: both empty.
func (s *CFStore) Load() (token, serverIP string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := os.ReadFile(s.path)
	if err != nil {
		return "", ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok {
			continue
		}
		switch k {
		case "CLOUDFLARE_API_TOKEN":
			token = strings.Trim(v, `"'`)
		case "SERVER_IP":
			serverIP = strings.Trim(v, `"'`)
		}
	}
	return token, serverIP
}

func (s *CFStore) Save(token, serverIP string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	body := "# Written by the Sabit Hive monitor. Read by scripts/prod-launch.sh. Keep this file private.\nCLOUDFLARE_API_TOKEN=" + token + "\n"
	if serverIP != "" {
		body += "SERVER_IP=" + serverIP + "\n"
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, []byte(body), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *CFStore) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

var cfTokenRe = regexp.MustCompile(`^[A-Za-z0-9_\-]{20,200}$`)

func tokenHint(t string) string {
	if len(t) < 8 {
		return ""
	}
	return "\u2026" + t[len(t)-4:]
}

type CFZone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type CFRecord struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
}

// CF is a small client for the parts of the Cloudflare API the launch uses.
type CF struct {
	Base   string
	Token  string
	Client *http.Client
}

func newCF(token string) *CF {
	base := os.Getenv("CF_API_BASE")
	if base == "" {
		base = "https://api.cloudflare.com/client/v4"
	}
	return &CF{Base: base, Token: token, Client: &http.Client{Timeout: 20 * time.Second}}
}

type cfEnvelope struct {
	Success bool            `json:"success"`
	Errors  []cfError       `json:"errors"`
	Result  json.RawMessage `json:"result"`
	Info    struct {
		TotalPages int `json:"total_pages"`
	} `json:"result_info"`
}

type cfError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (c *CF) do(ctx context.Context, method, path string, in any) (*cfEnvelope, error) {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Cloudflare is not reachable: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var env cfEnvelope
	if json.Unmarshal(raw, &env) != nil {
		return nil, fmt.Errorf("Cloudflare answered HTTP %d with something that is not JSON", resp.StatusCode)
	}
	if !env.Success {
		var msgs []string
		for _, e := range env.Errors {
			msgs = append(msgs, e.Message)
		}
		if len(msgs) == 0 {
			msgs = []string{fmt.Sprintf("HTTP %d", resp.StatusCode)}
		}
		return &env, fmt.Errorf("Cloudflare: %s", strings.Join(msgs, "; "))
	}
	return &env, nil
}

// Verify reports whether the token is active.
func (c *CF) Verify(ctx context.Context) error {
	env, err := c.do(ctx, "GET", "/user/tokens/verify", nil)
	if err != nil {
		return err
	}
	var r struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(env.Result, &r)
	if r.Status != "active" {
		return fmt.Errorf("the token is %q, not active", r.Status)
	}
	return nil
}

// Zones lists every zone the token can see.
func (c *CF) Zones(ctx context.Context) ([]CFZone, error) {
	var out []CFZone
	for page := 1; page <= 10; page++ {
		env, err := c.do(ctx, "GET", fmt.Sprintf("/zones?per_page=50&page=%d", page), nil)
		if err != nil {
			return nil, err
		}
		var z []CFZone
		_ = json.Unmarshal(env.Result, &z)
		out = append(out, z...)
		if page >= env.Info.TotalPages || len(z) == 0 {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// zoneFor picks the zone whose name is the longest suffix of host.
func zoneFor(zones []CFZone, host string) (CFZone, bool) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	var best CFZone
	for _, z := range zones {
		n := strings.ToLower(z.Name)
		if (host == n || strings.HasSuffix(host, "."+n)) && len(n) > len(best.Name) {
			best = z
		}
	}
	return best, best.ID != ""
}

// Records lists the A, AAAA and CNAME records of a name.
func (c *CF) Records(ctx context.Context, zone, name string) ([]CFRecord, error) {
	out := []CFRecord{}
	for _, t := range []string{"A", "AAAA", "CNAME"} {
		env, err := c.do(ctx, "GET", fmt.Sprintf("/zones/%s/dns_records?type=%s&name=%s", zone, t, name), nil)
		if err != nil {
			return nil, err
		}
		var rs []CFRecord
		_ = json.Unmarshal(env.Result, &rs)
		out = append(out, rs...)
	}
	return out, nil
}

// SSLMode is the zone's SSL setting ("strict" is Full (strict)). Empty when the token cannot read it.
func (c *CF) SSLMode(ctx context.Context, zone string) string {
	env, err := c.do(ctx, "GET", "/zones/"+zone+"/settings/ssl", nil)
	if err != nil {
		return ""
	}
	var r struct {
		Value string `json:"value"`
	}
	_ = json.Unmarshal(env.Result, &r)
	return r.Value
}

/* ---------- the address of this server ---------- */

var (
	ipMu     sync.Mutex
	ipCache  string
	ipCached time.Time
)

// detectServerIP asks Cloudflare which public IPv4 address this machine reaches the internet with.
var detectServerIP = func(ctx context.Context) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://1.1.1.1/cdn-cgi/trace", nil)
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	for _, l := range strings.Split(string(b), "\n") {
		if ip, ok := strings.CutPrefix(l, "ip="); ok {
			if p := net.ParseIP(strings.TrimSpace(ip)); p != nil && p.To4() != nil {
				return p.String(), nil
			}
		}
	}
	return "", fmt.Errorf("the answer had no IPv4 address")
}

// serverIP is the address records must point at: the override set in the monitor, SERVER_IP, or the detected one.
func serverIP(ctx context.Context, override string) (string, error) {
	if override != "" {
		return override, nil
	}
	if v := os.Getenv("SERVER_IP"); v != "" {
		return v, nil
	}
	ipMu.Lock()
	defer ipMu.Unlock()
	if ipCache != "" && time.Since(ipCached) < 10*time.Minute {
		return ipCache, nil
	}
	ip, err := detectServerIP(ctx)
	if err != nil {
		return "", fmt.Errorf("cannot find this server's public IPv4 address (%v): set it in the Cloudflare settings", err)
	}
	ipCache, ipCached = ip, time.Now()
	return ip, nil
}

func validIPv4(s string) bool {
	p := net.ParseIP(s)
	return p != nil && p.To4() != nil
}

/* ---------- API ---------- */

type cfView struct {
	Configured bool     `json:"configured"`
	Hint       string   `json:"hint,omitempty"`
	ServerIP   string   `json:"serverIP,omitempty"` // the override, if any
	Detected   string   `json:"detected,omitempty"` // what the server's address is
	Zones      []CFZone `json:"zones"`
	Error      string   `json:"error,omitempty"`
	File       string   `json:"file"`
}
