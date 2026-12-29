package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const fakeToken = "cfpat_abcdefghijklmnopqrstuvwxyz0123456789"

// fakeCF stands in for the Cloudflare API: one zone, a token, and records the tests can read back.
type fakeCF struct {
	*httptest.Server
	mu      sync.Mutex
	recs    []CFRecord
	zones   []CFZone
	hits    []string
	sslMode string
}

func newFakeCF(t *testing.T) *fakeCF {
	f := &fakeCF{zones: []CFZone{{ID: "Z1", Name: "example.com"}}, sslMode: "strict"}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.hits = append(f.hits, r.Method+" "+r.URL.RequestURI())
		reply := func(ok bool, result any, msg string) {
			w.Header().Set("Content-Type", "application/json")
			body := map[string]any{"success": ok, "result": result, "errors": []any{}, "result_info": map[string]any{"total_pages": 1}}
			if !ok {
				body["errors"] = []map[string]any{{"code": 1, "message": msg}}
				w.WriteHeader(403)
			}
			_ = json.NewEncoder(w).Encode(body)
		}
		if r.Header.Get("Authorization") != "Bearer "+fakeToken {
			reply(false, nil, "Invalid API Token")
			return
		}
		switch {
		case r.URL.Path == "/user/tokens/verify":
			reply(true, map[string]string{"status": "active"}, "")
		case r.URL.Path == "/zones":
			reply(true, f.zones, "")
		case strings.HasSuffix(r.URL.Path, "/settings/ssl"):
			reply(true, map[string]string{"value": f.sslMode}, "")
		case strings.HasSuffix(r.URL.Path, "/dns_records"):
			var out []CFRecord
			for _, rec := range f.recs {
				if rec.Name == r.URL.Query().Get("name") && rec.Type == r.URL.Query().Get("type") {
					out = append(out, rec)
				}
			}
			reply(true, out, "")
		default:
			reply(false, nil, "not found")
		}
	}))
	t.Cleanup(f.Close)
	t.Setenv("CF_API_BASE", f.URL)
	return f
}

func TestCFStoreKeepsTheTokenPrivate(t *testing.T) {
	s := &CFStore{path: filepath.Join(t.TempDir(), "cfg", "cloudflare.env")}
	if tok, ip := s.Load(); tok != "" || ip != "" {
		t.Fatal("empty store")
	}
	if err := s.Save(fakeToken, "203.0.113.7"); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(s.path)
	di, _ := os.Stat(filepath.Dir(s.path))
	if fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
		t.Fatalf("modes %v %v", fi.Mode().Perm(), di.Mode().Perm())
	}
	if tok, ip := s.Load(); tok != fakeToken || ip != "203.0.113.7" {
		t.Fatalf("%q %q", tok, ip)
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if tok, _ := s.Load(); tok != "" {
		t.Fatal("cleared")
	}
	if tokenHint(fakeToken) != "\u20266789" || tokenHint("short") != "" {
		t.Fatal("hint")
	}
}

func prodServer(t *testing.T) (*Manager, http.Handler, *Project) {
	m := testManager(t)
	p, err := m.Create("shop-app")
	if err != nil {
		t.Fatal(err)
	}
	waitSetup(t, p)
	m.stop(p)
	p.ctx, p.cancel = context.WithCancel(context.Background()) // stop() ended the scheduler's context; jobs need a live one
	t.Cleanup(p.cancel)
	return m, (&Server{M: m, Loopback: true}).Handler(), p
}

func call(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = "localhost:7777"
	r.Header.Set("X-Swarm", "1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestCloudflareAPISavesAVerifiedTokenAndNeverReturnsIt(t *testing.T) {
	f := newFakeCF(t)
	t.Setenv("SERVER_IP", "203.0.113.7")
	m, h, _ := prodServer(t)

	w := call(h, "GET", "/api/cloudflare", "")
	if !strings.Contains(w.Body.String(), `"configured":false`) {
		t.Fatalf("%s", w.Body)
	}
	if w := call(h, "POST", "/api/cloudflare", `{"token":"not a token"}`); w.Code != 400 {
		t.Fatalf("a malformed token is refused: %d", w.Code)
	}
	bad := strings.Repeat("x", 30)
	if w := call(h, "POST", "/api/cloudflare", `{"token":"`+bad+`"}`); w.Code != 400 || !strings.Contains(w.Body.String(), "Invalid API Token") {
		t.Fatalf("Cloudflare's own reason is shown: %d %s", w.Code, w.Body)
	}
	if tok, _ := m.CF.Load(); tok != "" {
		t.Fatal("a token Cloudflare refused must not be saved")
	}
	f.zones = nil
	if w := call(h, "POST", "/api/cloudflare", `{"token":"`+fakeToken+`"}`); w.Code != 400 || !strings.Contains(w.Body.String(), "no zones") {
		t.Fatalf("a token without zones is refused: %d %s", w.Code, w.Body)
	}
	f.zones = []CFZone{{ID: "Z1", Name: "example.com"}}
	if w := call(h, "POST", "/api/cloudflare", `{"token":"`+fakeToken+`","serverIP":"nope"}`); w.Code != 400 {
		t.Fatalf("a bad server address is refused: %d", w.Code)
	}
	w = call(h, "POST", "/api/cloudflare", `{"token":"`+fakeToken+`","serverIP":"198.51.100.4"}`)
	if w.Code != 200 || strings.Contains(w.Body.String(), fakeToken) || !strings.Contains(w.Body.String(), `"hint":"…6789"`) || !strings.Contains(w.Body.String(), "example.com") {
		t.Fatalf("saved: %d %s", w.Code, w.Body)
	}
	if tok, ip := m.CF.Load(); tok != fakeToken || ip != "198.51.100.4" {
		t.Fatalf("stored %q %q", tok, ip)
	}
	// Saving only a new server address keeps the token.
	if w := call(h, "POST", "/api/cloudflare", `{"serverIP":"198.51.100.9"}`); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if tok, ip := m.CF.Load(); tok != fakeToken || ip != "198.51.100.9" {
		t.Fatalf("kept %q %q", tok, ip)
	}
	if w := call(h, "GET", "/api/cloudflare", ""); strings.Contains(w.Body.String(), fakeToken) {
		t.Fatal("GET leaked the token")
	}
	call(h, "POST", "/api/cloudflare/delete", "{}")
	if tok, _ := m.CF.Load(); tok != "" {
		t.Fatal("removed")
	}
}

func TestProdEnvFormHidesSecretsAndKeepsTheFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "frontend", "package.json"), "{}")
	writeFile(t, filepath.Join(root, ".env.prod.example"), "APP_ENV=prod\n# Required. The database.\nDATABASE_URL=\nPM2_NAME=app-prod\nAPI_PORT=8080\nWEB_PORT=3000\nORIGIN=http://localhost:3000\nCERTBOT_EMAIL=\n")
	writeFile(t, filepath.Join(root, ".env.prod"), "APP_ENV=prod\n# keep me\nDATABASE_URL=postgres://u:s3cretpw@db/x\nEXTRA_FLAG=1\nORIGIN=https://app.example.com\n")
	vars := buildEnvVars(root, true, map[string]string{"PM2_NAME": "shop-prod"})
	by := map[string]EnvVar{}
	for _, v := range vars {
		by[v.Name] = v
	}
	if db := by["DATABASE_URL"]; !db.Secret || db.Value != "" || !db.Set || !db.Required || db.Hint != "Required. The database." {
		t.Fatalf("secret: %+v", db)
	}
	if pm := by["PM2_NAME"]; pm.Value != "shop-prod" || !pm.Suggested || pm.Set {
		t.Fatalf("suggested: %+v", pm)
	}
	if by["ORIGIN"].Value != "https://app.example.com" || by["EXTRA_FLAG"].Value != "1" {
		t.Fatalf("file values win and unknown variables are kept: %+v %+v", by["ORIGIN"], by["EXTRA_FLAG"])
	}

	if err := writeProdEnv(root, map[string]string{"PM2_NAME": "shop-prod", "CERTBOT_EMAIL": "ops@example.com", "TRICKY": "a b'c$d"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, ".env.prod"))
	for _, want := range []string{"# keep me", "DATABASE_URL=postgres://u:s3cretpw@db/x", "PM2_NAME=shop-prod", "CERTBOT_EMAIL=ops@example.com", `TRICKY='a b'\''c$d'`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("want %q in\n%s", want, b)
		}
	}
	if fi, _ := os.Stat(filepath.Join(root, ".env.prod")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	// What was written reads back the same, as bash sources it.
	if got := readEnvMap(filepath.Join(root, ".env.prod"))["TRICKY"]; got != "a b'c$d" {
		t.Fatalf("round trip %q", got)
	}
	if err := writeProdEnv(root, map[string]string{"lower": "x"}); err == nil {
		t.Fatal("a bad name is refused")
	}
	if err := writeProdEnv(root, map[string]string{"A": "x\nB=y"}); err == nil {
		t.Fatal("a newline is refused: it would add a variable")
	}
	if miss := strings.Join(missingEnv(root, false), ","); strings.Contains(miss, "ORIGIN") {
		t.Fatalf("a public https origin is accepted: %s", miss) // this file has https://app.example.com
	}
	writeFile(t, filepath.Join(root, ".env.prod"), "ORIGIN=http://localhost:3000\n")
	if miss := missingEnv(root, false); !strings.Contains(strings.Join(miss, ","), "ORIGIN") {
		t.Fatalf("the example's local ORIGIN is not a domain: %v", miss)
	}
	writeFile(t, filepath.Join(root, ".env.prod"), "APP_ENV=prod\n# keep me\nDATABASE_URL=postgres://u:s3cretpw@db/x\nEXTRA_FLAG=1\nORIGIN=https://app.example.com\nTRICKY='a b'\\''c$d'\nPM2_NAME=shop-prod\nCERTBOT_EMAIL=ops@example.com\n")
	if miss := strings.Join(missingEnv(root, false), ","); !strings.Contains(miss, "API_PORT") || strings.Contains(miss, "DATABASE_URL") || strings.Contains(miss, "WEB_PORT") {
		t.Fatalf("missing %q (a project without a web app does not need WEB_PORT)", miss)
	}
	os.Remove(filepath.Join(root, ".env.prod"))
	if err := writeProdEnv(root, map[string]string{"ORIGIN": "https://x.example.com"}); err != nil {
		t.Fatal(err)
	}
	nb, _ := os.ReadFile(filepath.Join(root, ".env.prod"))
	if !strings.Contains(string(nb), "ORIGIN=https://x.example.com") || !strings.Contains(string(nb), "DATABASE_URL=") || strings.Contains(string(nb), "localhost:3000") {
		t.Fatalf("a new file starts from the example:\n%s", nb)
	}
}

func TestFreePortsSkipReservedAndListening(t *testing.T) {
	old := portListening
	defer func() { portListening = old }()
	portListening = func(p int) bool { return p == 5203 }
	a, w := freePorts(map[int]bool{8100: true, 8101: true, 8102: true})
	if a != 8104 || w != 5204 {
		t.Fatalf("%d %d (8103/5203 is listening)", a, w)
	}
}

func TestLaunchIsReadyOnlyWhenTheWholeBacklogIsDone(t *testing.T) {
	root := t.TempDir()
	done := Item{ID: "BL-001", Status: "done"}
	open := Item{ID: "BL-002", Status: "ready"}
	report := Item{ID: "BL-001-report", Status: "done"}
	for _, c := range []struct {
		name  string
		items []Item
		goals []Goal
		ready bool
	}{
		{"empty backlog", nil, nil, false},
		{"all done", []Item{done, report}, nil, true},
		{"one open", []Item{done, open}, nil, false},
		{"a goal waits to be planned", []Item{done}, []Goal{{Status: "new"}}, false},
		{"a goal could not be planned", []Item{done}, []Goal{{Status: "stuck"}}, false},
		{"planned goals do not count", []Item{done}, []Goal{{Status: "planned"}}, true},
	} {
		if got := launchInfo(root, c.items, c.goals); got.Ready != c.ready {
			t.Errorf("%s: ready %v", c.name, got.Ready)
		}
	}
	if li := launchInfo(root, []Item{done, open}, nil); li.Done != 1 || li.Total != 2 {
		t.Fatalf("%+v", li)
	}
	writeLaunch(root, launchFile{Launched: true, Domain: "a.example.com", At: "2026-01-01T00:00:00Z"})
	if li := launchInfo(root, []Item{done}, nil); !li.Launched || li.Domain != "a.example.com" {
		t.Fatalf("%+v", li)
	}
}

const fakePM2 = `#!/bin/sh
echo "pm2 noise before the list"
cat <<'JSON'
[{"name":"shop-uat-api","pid":11,"monit":{"memory":9437184},"pm2_env":{"status":"online","pm_cwd":"ROOT/dist/current","restart_time":2,"pm_uptime":1700000000000,"PORT":"API"}},
 {"name":"shop-uat-web","pid":12,"monit":{"memory":52428800},"pm2_env":{"status":"online","pm_cwd":"ROOT/dist/current/web","restart_time":0,"pm_uptime":1700000000000,"env":{"PORT":"WEB"}}},
 {"name":"other-api","pid":13,"monit":{"memory":1},"pm2_env":{"status":"online","pm_cwd":"/srv/other","PORT":"9999"}}]
JSON
`

const siteConf = `# SABIT-PROD-LAUNCH
server { listen 80; server_name shop.example.com; location / { return 301 https://$host$request_uri; } }
server {
    listen 443 ssl http2;
    server_name shop.example.com;
    ssl_certificate /etc/letsencrypt/live/shop.example.com/fullchain.pem;
    # proxy_pass http://127.0.0.1:1111;
    location /v1/ { proxy_pass http://127.0.0.1:API; }
    location / { proxy_pass http://127.0.0.1:WEB; }
}
`

func TestScanFindsTheRunningInstanceItsSiteCertificateAndDNS(t *testing.T) {
	cf := newFakeCF(t)
	cf.recs = []CFRecord{{ID: "r1", Type: "A", Name: "shop.example.com", Content: "203.0.113.7", Proxied: true}}

	// The instance: an API and a web server answering on loopback, pm2 listing them under the project folder.
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/health" {
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(404)
	}))
	defer apiSrv.Close()
	webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(404)
	}))
	defer webSrv.Close()
	port := func(s *httptest.Server) string { _, p, _ := net.SplitHostPort(s.Listener.Addr().String()); return p }
	// nginx: a TLS server that answers the health check, standing in for 127.0.0.1:443.
	edge := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "shop.example.com" && r.URL.Path == "/v1/health" {
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(502)
	}))
	edge.TLS = &tls.Config{}
	edge.StartTLS()
	defer edge.Close()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".env.uat"), "ORIGIN=https://shop.example.com\nPM2_NAME=shop-uat\nAPI_PORT="+port(apiSrv)+"\nWEB_PORT="+port(webSrv)+"\n")
	os.MkdirAll(filepath.Join(root, "dist", "releases", "abc123"), 0o755)
	os.Symlink("releases/abc123", filepath.Join(root, "dist", "current"))
	nginx := t.TempDir()
	writeFile(t, filepath.Join(nginx, "sites-enabled", "shop.example.com"), strings.NewReplacer("API", port(apiSrv), "WEB", port(webSrv)).Replace(siteConf))
	writeFile(t, filepath.Join(nginx, "sites-enabled", "unrelated"), "server { server_name other.example.org; location / { proxy_pass http://127.0.0.1:9999; } }\n")
	bin := filepath.Join(t.TempDir(), "pm2")
	writeFile(t, bin, strings.NewReplacer("ROOT", root, "API", port(apiSrv), "WEB", port(webSrv)).Replace(fakePM2))
	os.Chmod(bin, 0o755)
	t.Setenv("SWARM_PM2_BIN", bin)
	t.Setenv("SWARM_NGINX_DIR", nginx)
	t.Setenv("SWARM_TLS_ADDR", edge.Listener.Addr().String())
	t.Setenv("SERVER_IP", "203.0.113.7")
	old := lookupHost
	lookupHost = func(context.Context, string) ([]string, error) { return []string{"104.21.0.1"}, nil }
	defer func() { lookupHost = old }()

	e := newScanEnv(context.Background(), fakeToken, "")
	sc := scanProject(context.Background(), e, "shop", root)

	if sc.EnvFile != ".env.uat" || sc.Domain != "shop.example.com" || sc.Release != "abc123" || sc.PM2Name != "shop-uat" {
		t.Fatalf("env %+v", sc)
	}
	if len(sc.Processes) != 2 || sc.Processes[0].Status != "online" || sc.Processes[0].Restarts != 2 || sc.Processes[1].Port == 0 {
		t.Fatalf("only this project's pm2 processes, with their ports: %+v", sc.Processes)
	}
	if len(sc.Listening) != 2 {
		t.Fatalf("listening %v", sc.Listening)
	}
	if len(sc.Sites) != 1 || !sc.Sites[0].Ours || len(sc.Sites[0].Upstreams) != 2 || !sc.Sites[0].TLS {
		t.Fatalf("the project's nginx site and not the unrelated one: %+v", sc.Sites)
	}
	if len(sc.Certs) != 1 || sc.Certs[0].DaysLeft < 1 || sc.Certs[0].Valid || sc.Certs[0].Err == "" {
		t.Fatalf("a certificate nginx serves is read; a self-signed one is not valid: %+v", sc.Certs)
	}
	if len(sc.DNS) != 1 || sc.DNS[0].Verdict != "proxied" || len(sc.DNS[0].Records) != 1 {
		t.Fatalf("dns %+v", sc.DNS)
	}
	healthy := 0
	for _, h := range sc.Health {
		if h.Code == 200 {
			healthy++
		}
	}
	if healthy != 3 {
		t.Fatalf("api, web and the https site answer: %+v", sc.Health)
	}
	if sc.Summary != "partial" || !strings.Contains(strings.Join(sc.Notes, "|"), "shop.example.com") {
		t.Fatalf("a bad certificate makes it partial, and says which host: %s %v", sc.Summary, sc.Notes)
	}

	// With no token, DNS cannot be told apart from another server and says so, without failing the scan.
	e2 := newScanEnv(context.Background(), "", "")
	sc2 := scanProject(context.Background(), e2, "shop", root)
	if sc2.CF != "no token" || sc2.DNS[0].Verdict != "unverified" {
		t.Fatalf("%+v", sc2.DNS)
	}

	// A project the machine knows nothing about.
	empty := scanProject(context.Background(), e, "ghost", t.TempDir())
	if empty.Summary != "none" || len(empty.Processes) != 0 || len(empty.Sites) != 0 {
		t.Fatalf("%+v", empty)
	}
}

func TestDNSVerdict(t *testing.T) {
	ip := "203.0.113.7"
	rec := func(typ, content string, px bool) []CFRecord {
		return []CFRecord{{Type: typ, Content: content, Proxied: px}}
	}
	for _, c := range []struct {
		name     string
		recs     []CFRecord
		resolved []string
		cf       bool
		want     string
	}{
		{"dns only here", rec("A", ip, false), nil, true, "here"},
		{"proxied here", rec("A", ip, true), nil, true, "proxied"},
		{"another server", rec("A", "198.51.100.1", false), nil, true, "elsewhere"},
		{"a cname", rec("CNAME", "other.example.net", false), nil, true, "elsewhere"},
		{"no record", nil, nil, true, "missing"},
		{"no token, resolves here", nil, []string{ip}, false, "here"},
		{"no token, resolves elsewhere", nil, []string{"104.21.0.1"}, false, "unverified"},
		{"no token, does not resolve", nil, nil, false, "missing"},
	} {
		if got, _ := dnsVerdict(ip, c.recs, c.resolved, c.cf); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestParseNginxReadsServerBlocksNotComments(t *testing.T) {
	sites := parseNginx("f", siteConf)
	if len(sites) != 2 || sites[0].TLS || !sites[1].TLS || sites[1].CertFile == "" {
		t.Fatalf("%+v", sites)
	}
	for _, u := range sites[1].Upstreams {
		if u == 1111 {
			t.Fatal("a commented proxy_pass is not an upstream")
		}
	}
}

func TestPlanDNSSaysWhatLaunchWouldChange(t *testing.T) {
	cf := newFakeCF(t)
	cf.recs = []CFRecord{
		{Type: "A", Name: "same.example.com", Content: "203.0.113.7", Proxied: true},
		{Type: "A", Name: "old.example.com", Content: "198.51.100.1"},
		{Type: "CNAME", Name: "cn.example.com", Content: "x.example.net"},
	}
	pl := planDNS(context.Background(), fakeToken, "203.0.113.7", []string{"new.example.com", "same.example.com", "old.example.com", "cn.example.com"}, true)
	if pl.Error != "" || pl.ServerIP != "203.0.113.7" {
		t.Fatalf("%+v", pl)
	}
	got := map[string]string{}
	for _, r := range pl.Rows {
		got[r.Host] = r.Action
	}
	want := map[string]string{"new.example.com": "create", "same.example.com": "same", "old.example.com": "update", "cn.example.com": "conflict"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %s, want %s", k, got[k], v)
		}
	}
	if pl.SSLMode != "strict" {
		t.Fatalf("ssl mode %q", pl.SSLMode)
	}
	// DNS-only is a change for a proxied record.
	pl = planDNS(context.Background(), fakeToken, "203.0.113.7", []string{"same.example.com"}, false)
	if pl.Rows[0].Action != "update" {
		t.Fatalf("%+v", pl.Rows[0])
	}
	if pl := planDNS(context.Background(), fakeToken, "203.0.113.7", []string{"x.nowhere.org"}, true); !strings.Contains(pl.Error, "No Cloudflare zone") {
		t.Fatalf("%+v", pl)
	}
	if pl := planDNS(context.Background(), "", "", []string{"a.example.com"}, true); pl.Error == "" {
		t.Fatal("no token")
	}
}

func TestZoneForPicksTheLongestMatch(t *testing.T) {
	zones := []CFZone{{ID: "1", Name: "example.com"}, {ID: "2", Name: "dev.example.com"}, {ID: "3", Name: "ample.com"}}
	for host, want := range map[string]string{"app.example.com": "1", "x.dev.example.com": "2", "example.com": "1", "badexample.com": ""} {
		if z, ok := zoneFor(zones, host); z.ID != want || ok != (want != "") {
			t.Errorf("%s: %+v", host, z)
		}
	}
}

func TestProdAPIChecksInputAndNeverReturnsSecrets(t *testing.T) {
	f := newFakeCF(t)
	_ = f
	t.Setenv("SERVER_IP", "203.0.113.7")
	m, h, p := prodServer(t)
	m.CF.Save(fakeToken, "")
	base := "/api/projects/shop-app/prod"

	w := call(h, "POST", base+"/env", `{"values":{"API_PORT":"80"}}`)
	if w.Code != 400 {
		t.Fatalf("a privileged port: %d", w.Code)
	}
	if w := call(h, "POST", base+"/env", `{"values":{"ORIGIN":"http://x.example.com"}}`); w.Code != 400 {
		t.Fatalf("ORIGIN must be https: %d", w.Code)
	}
	w = call(h, "POST", base+"/env", `{"values":{"DATABASE_URL":"postgres://u:topsecretpw@db/x","PM2_NAME":"shop-prod","API_PORT":"8190","WEB_PORT":"5290","CERTBOT_EMAIL":"ops@example.com"}}`)
	if w.Code != 200 || strings.Contains(w.Body.String(), "topsecretpw") {
		t.Fatalf("saved without echoing the secret: %d %s", w.Code, w.Body)
	}
	w = call(h, "POST", base+"/env", `{"values":{"DATABASE_URL":"","PM2_NAME":"shop-prod2"}}`)
	if env := readEnvMap(filepath.Join(p.Root, ".env.prod")); env["DATABASE_URL"] != "postgres://u:topsecretpw@db/x" || env["PM2_NAME"] != "shop-prod2" {
		t.Fatalf("an empty secret keeps the stored one: %v", env)
	}
	if w := call(h, "GET", base, ""); strings.Contains(w.Body.String(), "topsecretpw") {
		t.Fatal("GET leaked a secret")
	}

	if w := call(h, "POST", base+"/domain", `{"domain":"Not A Host"}`); w.Code != 400 {
		t.Fatalf("%d", w.Code)
	}
	if w := call(h, "POST", base+"/domain", `{"domain":"shop.other.org"}`); w.Code != 400 || !strings.Contains(w.Body.String(), "No Cloudflare zone") {
		t.Fatalf("a domain outside every zone: %d %s", w.Code, w.Body)
	}
	w = call(h, "POST", base+"/domain", `{"domain":"shop.example.com","apiDomain":"shop-api.example.com","proxied":false}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"action":"create"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	env := readEnvMap(filepath.Join(p.Root, ".env.prod"))
	if env["ORIGIN"] != "https://shop.example.com" || env["API_DOMAIN"] != "shop-api.example.com" || readLaunch(p.Root).proxied() {
		t.Fatalf("%v", env)
	}
	// A second project cannot take the same domain.
	q, err := m.Create("other-app")
	if err != nil {
		t.Fatal(err)
	}
	waitSetup(t, q)
	m.stop(q)
	if w := call(h, "POST", "/api/projects/other-app/prod/domain", `{"domain":"shop.example.com"}`); w.Code != 400 || !strings.Contains(w.Body.String(), "shop-app") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}

	// Running a step needs the domain typed, the required variables, and a free slot.
	if w := call(h, "POST", base+"/run", `{"step":"dns","confirm":"wrong.example.com"}`); w.Code != 400 || !strings.Contains(w.Body.String(), "Type the domain") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", base+"/run", `{"step":"dns","confirm":"shop.example.com"}`); w.Code != 200 {
		t.Fatalf("required variables are all set now, so the step starts: %d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", base+"/cancel", "{}"); !strings.Contains(w.Body.String(), "true") {
		t.Fatalf("the real script waits for DNS; stop it: %s", w.Body)
	}
	if v := waitJob(t, p); v.Status != "cancelled" {
		t.Fatalf("a cancelled job stays cancelled: %s", v.Status)
	}
}

func waitJob(t *testing.T, p *Project) *JobView {
	t.Helper()
	for i := 0; i < 200; i++ {
		if v := p.prod.view(0); v != nil && v.Status != "running" {
			return v
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("the job did not finish")
	return nil
}

func TestLaunchJobStreamsRedactsAndStopsWhereRootIsNeeded(t *testing.T) {
	newFakeCF(t)
	m, h, p := prodServer(t)
	m.CF.Save(fakeToken, "")
	writeProdEnv(p.Root, map[string]string{"DATABASE_URL": "postgres://u:topsecretpw@db/x", "PM2_NAME": "shop-prod", "API_PORT": "8190", "WEB_PORT": "5290", "API_INTERNAL_URL": "http://127.0.0.1:8190", "ORIGIN": "https://shop.example.com", "CERTBOT_EMAIL": "ops@example.com"})

	// A hive whose prod-launch.sh prints what it was given, including a secret it must not be allowed to leak.
	hive := t.TempDir()
	m.Hive = hive
	script := filepath.Join(hive, "scripts", "prod-launch.sh")
	writeFile(t, script, "#!/bin/sh\necho \"step=$1 root=$PROD_ROOT proxied=$CF_PROXIED web=$WITH_WEB\"\necho \"db=postgres://u:topsecretpw@db/x\"\n[ \"$1\" = fail ] && exit 3\nexit 0\n")
	os.Chmod(script, 0o755)

	sudoOK = func() bool { return false }
	defer func() { sudoOK = func() bool { return true } }()

	body := `{"step":"dns","confirm":"shop.example.com"}`
	if w := call(h, "POST", "/api/projects/shop-app/prod/run", body); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	v := waitJob(t, p)
	log := strings.Join(v.Lines, "\n")
	if v.Status != "ok" || !strings.Contains(log, "step=dns root="+p.Root+" proxied=false") {
		t.Fatalf("dns runs DNS-only before there is a certificate: %s %s\n%s", v.Status, v.Err, log)
	}
	if strings.Contains(log, "topsecretpw") || !strings.Contains(log, "db=***") {
		t.Fatalf("the secret must be redacted:\n%s", log)
	}
	// A project with a web app tells the script so.
	if !strings.Contains(log, "web=") {
		t.Fatal(log)
	}

	// The root step stops with the command to run, because the hive cannot sudo.
	if w := call(h, "POST", "/api/projects/shop-app/prod/run", `{"step":"cert","confirm":"shop.example.com"}`); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	v = waitJob(t, p)
	if v.Status != "needs-root" || !strings.Contains(v.Command, "PROD_ROOT="+p.Root) || !strings.HasSuffix(v.Command, "prod-launch.sh cert") || !strings.HasPrefix(v.Command, "cd "+hive) {
		t.Fatalf("%s %q", v.Status, v.Command)
	}
	// Reading the log from a position returns only what is new.
	if tail := p.prod.view(v.Next); len(tail.Lines) != 0 {
		t.Fatalf("%v", tail.Lines)
	}

	// One job at a time.
	p.prod.mu.Lock()
	p.prod.job.Status = "running"
	p.prod.job.cancel = func() {}
	p.prod.mu.Unlock()
	if w := call(h, "POST", "/api/projects/shop-app/prod/run", body); w.Code != 409 {
		t.Fatalf("a second job while one runs: %d", w.Code)
	}
	if w := call(h, "POST", "/api/projects/shop-app/prod/cancel", "{}"); !strings.Contains(w.Body.String(), "true") {
		t.Fatalf("%s", w.Body)
	}
	if p.prod.view(0).Status != "cancelled" {
		t.Fatal("cancelled")
	}

	// The proxy is never turned off on a site that already has a certificate.
	cmds, _, _ := m.stepCommands(p, "dns", launchFile{}, true)
	if !strings.Contains(strings.Join(cmds[0].env, " "), "CF_PROXIED=true") {
		t.Fatalf("%v", cmds[0].env)
	}
	if cmds, _, err := m.stepCommands(p, "release", launchFile{}, false); err != nil || len(cmds) != 3 || !strings.Contains(strings.Join(cmds[0].argv, " "), "prod-build ENV_FILE=.env.prod") {
		t.Fatalf("the template's Makefile has the three targets: %v %v", cmds, err)
	}
	writeFile(t, filepath.Join(p.Root, "Makefile"), "all:\n\ttrue\n")
	if _, _, err := m.stepCommands(p, "release", launchFile{}, false); err == nil || !strings.Contains(err.Error(), "prod-build") {
		t.Fatalf("a project without prod-build in its Makefile cannot release: %v", err)
	}
}

func TestJobEnvironmentDropsTheHivesSecrets(t *testing.T) {
	t.Setenv("SWARM_SMTP_PASS", "mailpw123")
	t.Setenv("TELEGRAM_BOT_TOKEN", "tg123456")
	t.Setenv("SWARM_TOKEN", "tok123456")
	t.Setenv("CLOUDFLARE_API_TOKEN", fakeToken)
	env := strings.Join(jobEnv("PROD_ROOT=/x"), "\n")
	for _, bad := range []string{"mailpw123", "tg123456", "tok123456", fakeToken} {
		if strings.Contains(env, bad) {
			t.Errorf("%s leaked into the job environment", bad)
		}
	}
	if !strings.Contains(env, "PROD_ROOT=/x") || !strings.Contains(env, "PATH=") {
		t.Fatal("the rest is kept")
	}
}

// The monitor calls .map on these lists: a Go nil slice would arrive as null and break the dialog.
func TestScanJSONHasNoNullLists(t *testing.T) {
	cf := newFakeCF(t)
	_ = cf
	t.Setenv("SWARM_PM2_BIN", "/bin/false")
	t.Setenv("SWARM_NGINX_DIR", t.TempDir())
	t.Setenv("SERVER_IP", "203.0.113.7")
	old := lookupHost
	lookupHost = func(context.Context, string) ([]string, error) { return nil, fmt.Errorf("no") }
	defer func() { lookupHost = old }()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".env.prod"), "ORIGIN=https://nothing.example.com\n")
	sc := scanProject(context.Background(), newScanEnv(context.Background(), fakeToken, ""), "x", root)
	b, _ := json.Marshal(sc)
	if strings.Contains(string(b), "null") {
		t.Fatalf("a list is null: %s", b)
	}
	pl, _ := json.Marshal(planDNS(context.Background(), fakeToken, "203.0.113.7", []string{"a.example.com"}, true))
	if strings.Contains(string(pl), "null") {
		t.Fatalf("%s", pl)
	}
}

func TestEnvFormHasTheLaunchVariablesEvenForAnOldProject(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".env.prod.example"), "APP_ENV=prod\nDATABASE_URL=\nPM2_NAME=app\nAPI_PORT=8080\nORIGIN=http://localhost\n")
	names := map[string]bool{}
	for _, v := range buildEnvVars(root, false, nil) {
		names[v.Name] = true
	}
	for _, n := range []string{"CERTBOT_EMAIL", "MAX_BODY", "DATABASE_URL", "ORIGIN"} {
		if !names[n] {
			t.Errorf("no field for %s", n)
		}
	}
	if names["WEB_PORT"] || names["API_INTERNAL_URL"] {
		t.Error("a project without a web app has no web fields")
	}
	// No example at all: the core list is used.
	if got := buildEnvVars(t.TempDir(), true, nil); len(got) < 8 {
		t.Fatalf("%d fields", len(got))
	}
}

func TestProductionDatabaseIsCreatedInTheSharedPostgresAndNeverShown(t *testing.T) {
	m, h, p := prodServer(t)
	var gotName, gotPW string
	calls := 0
	m.ProdDB = func(_ context.Context, name, pw string) error { calls++; gotName, gotPW = name, pw; return nil }
	base := "/api/projects/shop-app/prod"

	if w := call(h, "GET", base, ""); !strings.Contains(w.Body.String(), `"sharedDB":"shop_app_prod"`) {
		t.Fatalf("the view offers the shared database: %s", w.Body)
	}
	w := call(h, "POST", base+"/env", `{"createDB":true,"values":{"PM2_NAME":"shop-prod"}}`)
	if w.Code != 200 || calls != 1 || gotName != "shop_app_prod" || len(gotPW) != 32 {
		t.Fatalf("%d calls %d name %q pw %q\n%s", w.Code, calls, gotName, gotPW, w.Body)
	}
	if strings.Contains(w.Body.String(), gotPW) || strings.Contains(w.Body.String(), "postgres://") {
		t.Fatalf("the URL went to the browser: %s", w.Body)
	}
	url := readEnvMap(filepath.Join(p.Root, ".env.prod"))["DATABASE_URL"]
	port, _ := ensurePgEnv(m.PGDir)
	want := fmt.Sprintf("postgres://shop_app_prod:%s@localhost:%d/shop_app_prod?sslmode=disable", gotPW, port)
	if url != want {
		t.Fatalf("%q, want %q", url, want)
	}
	if strings.Contains(string(mustReadBytes(t, filepath.Join(p.Root, ".env.prod"))), "createDB") {
		t.Fatal("the flag is not a variable")
	}
	// Saving again must not create another one or change the password.
	call(h, "POST", base+"/env", `{"createDB":true,"values":{"PM2_NAME":"shop-prod2"}}`)
	if calls != 1 || readEnvMap(filepath.Join(p.Root, ".env.prod"))["DATABASE_URL"] != want {
		t.Fatalf("a database that is set is left alone: calls %d", calls)
	}
	if w := call(h, "GET", base, ""); strings.Contains(w.Body.String(), "sharedDB") {
		t.Fatalf("no offer once it is set: %s", w.Body)
	}

	// A failure writes nothing and says why.
	os.Remove(filepath.Join(p.Root, ".env.prod"))
	m.ProdDB = func(context.Context, string, string) error { return fmt.Errorf("the container is not running") }
	w = call(h, "POST", base+"/env", `{"createDB":true,"values":{"PM2_NAME":"x"}}`)
	if w.Code == 200 || !strings.Contains(w.Body.String(), "the container is not running") || !strings.Contains(w.Body.String(), "shop_app_prod") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(p.Root, ".env.prod")); err == nil {
		t.Fatal("nothing is written when the database could not be created")
	}
	// A URL the person typed wins over the shared database.
	m.ProdDB = func(context.Context, string, string) error { t.Fatal("must not be called"); return nil }
	call(h, "POST", base+"/env", `{"createDB":true,"values":{"DATABASE_URL":"postgres://me:pw@db.example.com/x"}}`)
	if readEnvMap(filepath.Join(p.Root, ".env.prod"))["DATABASE_URL"] != "postgres://me:pw@db.example.com/x" {
		t.Fatal("typed URL kept")
	}
	// The SQL helper refuses names and passwords it would have to quote.
	for _, c := range [][2]string{{"x; drop database y", strings.Repeat("a", 32)}, {"ok_prod", "not hex!"}, {"ok_prod", "abc"}} {
		if err := defaultProdDB(context.Background(), c[0], c[1]); err == nil || !strings.Contains(err.Error(), "unexpected") {
			t.Errorf("%v: %v", c, err)
		}
	}
}

func mustReadBytes(t *testing.T, p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCertbotEmailIsSuggestedFromTheHive(t *testing.T) {
	m, _, p := prodServer(t)
	if got := m.certbotEmail(p); got != "" {
		t.Fatalf("nothing to suggest: %q", got)
	}
	q, err := m.Create("other-app")
	if err != nil {
		t.Fatal(err)
	}
	waitSetup(t, q)
	m.stop(q)
	writeProdEnv(q.Root, map[string]string{"CERTBOT_EMAIL": "ops@example.com"})
	if got := m.certbotEmail(p); got != "ops@example.com" {
		t.Fatalf("the address another project uses: %q", got)
	}
	if got := m.suggestEnv(p, false)["CERTBOT_EMAIL"]; got != "ops@example.com" {
		t.Fatalf("%q", got)
	}
	if got := m.certbotEmail(q); got != "" {
		t.Fatalf("a project does not borrow its own: %q", got)
	}
}

func TestExamplePlaceholdersAreNotTakenForRealValues(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".env.prod.example"), "PM2_NAME=app-prod\nAPI_PORT=8080\nWEB_PORT=3000\nAPI_INTERNAL_URL=http://127.0.0.1:8080\nORIGIN=http://localhost:3000\nDATABASE_URL=\nCERTBOT_EMAIL=\n")
	writeFile(t, filepath.Join(root, "frontend", "package.json"), "{}")

	// A new file is not seeded with the stand-ins.
	if err := writeProdEnv(root, map[string]string{"ORIGIN": "https://a.example.com"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, ".env.prod"))
	for _, bad := range []string{"app-prod", "8080", "3000"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("the seeded file still has %q:\n%s", bad, b)
		}
	}

	// A file that already has them (made by an earlier version) is read as not set, so the form suggests real values.
	writeFile(t, filepath.Join(root, ".env.prod"), "PM2_NAME=app-prod\nAPI_PORT=8080\nWEB_PORT=3000\nAPI_INTERNAL_URL=http://127.0.0.1:8080\nORIGIN=https://a.example.com\n")
	miss := strings.Join(missingEnv(root, true), ",")
	for _, want := range []string{"PM2_NAME", "API_PORT", "WEB_PORT", "API_INTERNAL_URL"} {
		if !strings.Contains(miss, want) {
			t.Errorf("%s must be missing: %s", want, miss)
		}
	}
	by := map[string]EnvVar{}
	for _, v := range buildEnvVars(root, true, map[string]string{"PM2_NAME": "shop-prod", "API_PORT": "8190"}) {
		by[v.Name] = v
	}
	if v := by["API_PORT"]; v.Value != "8190" || !v.Suggested || v.Set {
		t.Fatalf("%+v", v)
	}
	// A value the person chose is kept, and the scan does not map the instance by a stand-in port.
	writeFile(t, filepath.Join(root, ".env.prod"), "PM2_NAME=shop-prod\nAPI_PORT=8190\nWEB_PORT=3000\nORIGIN=https://a.example.com\n")
	if env := readProdEnv(root, ".env.prod"); env["PM2_NAME"] != "shop-prod" || env["API_PORT"] != "8190" || env["WEB_PORT"] != "" {
		t.Fatalf("%v", env)
	}
	t.Setenv("SWARM_PM2_BIN", "/bin/false")
	t.Setenv("SWARM_NGINX_DIR", t.TempDir())
	t.Setenv("SERVER_IP", "203.0.113.7")
	sc := scanProject(context.Background(), &scanEnv{serverIP: "203.0.113.7", cfErr: "no token"}, "x", root)
	if sc.WebPort != 0 || sc.APIPort != 8190 {
		t.Fatalf("ports %d %d", sc.APIPort, sc.WebPort)
	}
}

// Some servers include everything in sites-available (include /etc/nginx/sites-available/*). The launch used to
// leave a copy of the old site next to the new one there, so the second install declared limit_req_zone twice and
// nginx -t refused it. The sandbox below has that layout and a stand-in nginx that makes the same complaint.
func TestLaunchScriptInstallsTheSiteTwiceOnAServerThatIncludesSitesAvailable(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is needed to render the site")
	}
	sandbox := t.TempDir()
	nginx := filepath.Join(sandbox, "nginx")
	le := filepath.Join(sandbox, "le")
	for _, d := range []string{"sites-available", "sites-enabled", "conf.d"} {
		os.MkdirAll(filepath.Join(nginx, d), 0o755)
	}
	fake := filepath.Join(sandbox, "fake-nginx")
	writeFile(t, fake, `#!/bin/sh
[ -n "$FAKE_NGINX_FAIL" ] && { echo "nginx: [emerg] pretend failure"; exit 1; }
# fails only while a site carries the text: the new site is at fault, not the server
[ -n "$FAKE_NGINX_FAIL_ON" ] && grep -qs "$FAKE_NGINX_FAIL_ON" "$NGINX_DIR"/sites-available/* && { echo "nginx: [emerg] pretend failure in the site"; exit 1; }
# every zone name declared in the files nginx includes; a name twice is an error
names=$(cat "$NGINX_DIR"/sites-available/* "$NGINX_DIR"/conf.d/*.conf 2>/dev/null | sed -n 's/.*limit_req_zone .*zone=\([a-z0-9_]*\):.*/\1/p' | sort)
dup=$(echo "$names" | uniq -d | head -1)
[ -z "$dup" ] || { echo "nginx: [emerg] limit_req_zone \"$dup\" is already bound to key \"\$binary_remote_addr\""; exit 1; }
echo ok
`)
	os.Chmod(fake, 0o755)
	envFile := filepath.Join(sandbox, "env")
	writeFile(t, envFile, "ORIGIN=https://rph.example.com\nAPI_PORT=8190\nWEB_PORT=5290\nAPI_DOMAIN=rph-api.example.com\nCERTBOT_EMAIL=ops@example.com\n")
	script, _ := filepath.Abs("../../scripts/prod-launch.sh")
	run := func(extra ...string) (string, error) {
		cmd := exec.Command("bash", script, "nginx")
		cmd.Env = append(os.Environ(), "PROD_ROOT="+sandbox, "ENV_FILE="+envFile, "WITH_WEB=1", "SUDO=", "NGINX_DIR="+nginx, "NGINX_BIN="+fake,
			"NGINX_RELOAD=true", "LE_DIR="+le, "WEBROOT="+filepath.Join(sandbox, "www"), "PROD_TMPL="+filepath.Join(filepath.Dir(script), "..", "infra", "nginx", "app.conf.tmpl"))
		cmd.Env = append(cmd.Env, extra...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	site := filepath.Join(nginx, "sites-available", "rph.example.com")
	list := func() string {
		es, _ := os.ReadDir(filepath.Join(nginx, "sites-available"))
		var n []string
		for _, e := range es {
			n = append(n, e.Name())
		}
		return strings.Join(n, ",")
	}

	// An older version of the script left a copy next to the site: it goes away.
	writeFile(t, site+".bak", "# SABIT-PROD-LAUNCH\nlimit_req_zone $binary_remote_addr zone=rph_example_com_per_ip:10m rate=20r/s;\n")
	if out, err := run(); err != nil {
		t.Fatalf("first install (port 80 only): %v\n%s", err, out)
	}
	if got := list(); got != "rph.example.com" {
		t.Fatalf("only the site may be in sites-available, found %q", got)
	}
	if b, _ := os.ReadFile(site); strings.Contains(string(b), "listen 443") {
		t.Fatal("before a certificate only port 80 is written")
	}

	// The certificate exists: the second install replaces the file with the TLS one.
	writeFile(t, filepath.Join(le, "live", "rph.example.com", "fullchain.pem"), "x")
	if out, err := run(); err != nil {
		t.Fatalf("second install (TLS): %v\n%s", err, out)
	}
	b, _ := os.ReadFile(site)
	if !strings.Contains(string(b), "listen 443") || !strings.Contains(string(b), "proxy_pass http://127.0.0.1:5290") {
		t.Fatalf("the TLS site:\n%s", b)
	}
	if got := list(); got != "rph.example.com" {
		t.Fatalf("a backup must not sit in sites-available: %q", got)
	}
	if _, err := os.Stat(filepath.Join(nginx, "sabit-launch-backup", "rph.example.com")); err != nil {
		t.Fatalf("the backup is kept outside the include paths: %v", err)
	}

	// A refusal from nginx -t puts the old file back and says the new site is at fault...
	before, _ := os.ReadFile(site)
	writeFile(t, envFile, "ORIGIN=https://rph.example.com\nAPI_PORT=9999\nWEB_PORT=5290\nMAX_BODY=201m\nCERTBOT_EMAIL=ops@example.com\n")
	out, err := run("FAKE_NGINX_FAIL_ON=proxy_request_buffering")
	after, _ := os.ReadFile(site)
	if err == nil || !strings.Contains(out, "nginx -t failed with the new site; the previous file is restored") || strings.Contains(out, "other nginx files") || string(before) != string(after) {
		t.Fatalf("restore: err %v\n%s", err, out)
	}
	// ...and when nginx fails with the old file too, it says the fault is elsewhere.
	out, err = run("FAKE_NGINX_FAIL=1")
	after, _ = os.ReadFile(site)
	if err == nil || !strings.Contains(out, "fault is in the server's other nginx files") || !strings.Contains(out, "previous file is restored") || string(before) != string(after) {
		t.Fatalf("elsewhere: err %v\n%s", err, out)
	}
	if got := list(); got != "rph.example.com" {
		t.Fatalf("%q", got)
	}

	// A site the script did not write is never touched.
	writeFile(t, site, "server { listen 80; server_name rph.example.com; }\n")
	if out, err := run(); err == nil || !strings.Contains(out, "was not written by this script") {
		t.Fatalf("%v\n%s", err, out)
	}
	if b, _ := os.ReadFile(site); !strings.HasPrefix(string(b), "server {") {
		t.Fatal("a hand-written site was replaced")
	}
}

// A project with a running UAT instance and a production environment that has not been released yet: the UAT
// processes must not make the Release step look done, and the Proxy step must wait for it (the site returned 502).
func TestAnotherInstanceDoesNotCountAsTheProductionRelease(t *testing.T) {
	newFakeCF(t)
	uat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/health" {
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(404)
	}))
	defer uat.Close()
	_, uatPort, _ := net.SplitHostPort(uat.Listener.Addr().String())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".env.prod"), "ORIGIN=https://rph.example.com\nPM2_NAME=rph-prod\nAPI_PORT=59108\nWEB_PORT=59208\nDATABASE_URL=postgres://u:pw1234567@db/x\nCERTBOT_EMAIL=ops@example.com\n")
	os.MkdirAll(filepath.Join(root, "dist", "releases", "abc"), 0o755)
	os.Symlink("releases/abc", filepath.Join(root, "dist", "current"))
	nginx := t.TempDir()
	writeFile(t, filepath.Join(nginx, "sites-enabled", "rph"), `server { listen 80; server_name rph.example.com rph-api.example.com; location / { return 301 https://$host$request_uri; } }
server { listen 443 ssl; server_name rph.example.com; location /v1/ { proxy_pass http://127.0.0.1:59108; } location / { proxy_pass http://127.0.0.1:59208; } }
server { listen 443 ssl; server_name rph-api.example.com; location / { proxy_pass http://127.0.0.1:59108; } }
`)
	bin := filepath.Join(t.TempDir(), "pm2")
	writeFile(t, bin, `#!/bin/sh
cat <<JSON
[{"name":"rph-uat-api","pid":1,"monit":{"memory":1},"pm2_env":{"status":"online","pm_cwd":"`+root+`/dist/current","PORT":"`+uatPort+`"}},
 {"name":"rph-uat-web","pid":2,"monit":{"memory":1},"pm2_env":{"status":"online","pm_cwd":"`+root+`/dist/current/web","PORT":"`+uatPort+`"}}]
JSON
`)
	os.Chmod(bin, 0o755)
	t.Setenv("SWARM_PM2_BIN", bin)
	t.Setenv("SWARM_NGINX_DIR", nginx)
	t.Setenv("SWARM_TLS_ADDR", "127.0.0.1:1")
	t.Setenv("SERVER_IP", "203.0.113.7")
	old := lookupHost
	lookupHost = func(context.Context, string) ([]string, error) { return []string{"104.21.0.1"}, nil }
	defer func() { lookupHost = old }()
	m := testManager(t)
	p := &Project{Name: "rph", Root: root}
	m.CF.Save(fakeToken, "")

	sc := scanProject(context.Background(), newScanEnv(context.Background(), fakeToken, ""), "rph", root)
	for _, pr := range sc.Processes {
		if !pr.Other {
			t.Errorf("%s belongs to the UAT instance, not to rph-prod", pr.Name)
		}
	}
	if len(sc.Listening) != 0 {
		t.Fatalf("the UAT port is not this environment's: %v", sc.Listening)
	}
	for _, h := range sc.Health {
		if strings.Contains(h.URL, uatPort) {
			t.Fatalf("the UAT instance must not be health-checked as production: %+v", h)
		}
	}
	if len(sc.Sites) != 2 {
		t.Fatalf("the port 80 block is dropped, the two proxying blocks stay: %+v", sc.Sites)
	}
	if !strings.Contains(strings.Join(sc.Notes, "|"), "Other instances of this project are running") {
		t.Fatalf("%v", sc.Notes)
	}
	steps := m.stepViews(context.Background(), p, &sc)
	by := map[string]StepView{}
	for _, s := range steps {
		by[s.ID] = s
	}
	if by["release"].Status == "done" || !strings.Contains(by["release"].Detail, "rph-uat-api") {
		t.Fatalf("release: %+v", by["release"])
	}
	if by["finish"].Status != "blocked" || !strings.Contains(by["finish"].Detail, "Release first") {
		t.Fatalf("finish: %+v", by["finish"])
	}

	// Once this environment's own process answers on the API port, the release is done and the proxy step opens.
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer api.Close()
	_, apiPort, _ := net.SplitHostPort(api.Listener.Addr().String())
	writeFile(t, filepath.Join(root, ".env.prod"), "ORIGIN=https://rph.example.com\nPM2_NAME=rph-prod\nAPI_PORT="+apiPort+"\nWEB_PORT=59208\nDATABASE_URL=postgres://u:pw1234567@db/x\nCERTBOT_EMAIL=ops@example.com\n")
	writeFile(t, bin, `#!/bin/sh
cat <<JSON
[{"name":"rph-prod-api","pid":3,"monit":{"memory":1},"pm2_env":{"status":"online","pm_cwd":"`+root+`/dist/current","PORT":"`+apiPort+`"}}]
JSON
`)
	sc = scanProject(context.Background(), newScanEnv(context.Background(), fakeToken, ""), "rph", root)
	for _, s := range m.stepViews(context.Background(), p, &sc) {
		by[s.ID] = s
	}
	if by["release"].Status != "done" || by["finish"].Status == "blocked" {
		t.Fatalf("release %+v finish %+v", by["release"], by["finish"])
	}
}

func TestProxyStepRefusesToRunBeforeTheAppIsUp(t *testing.T) {
	newFakeCF(t)
	m, h, p := prodServer(t)
	m.CF.Save(fakeToken, "")
	writeProdEnv(p.Root, map[string]string{"DATABASE_URL": "postgres://u:topsecretpw@db/x", "PM2_NAME": "shop-prod", "API_PORT": "59333", "WEB_PORT": "59334", "API_INTERNAL_URL": "http://127.0.0.1:59333", "ORIGIN": "https://shop.example.com", "CERTBOT_EMAIL": "ops@example.com"})
	w := call(h, "POST", "/api/projects/shop-app/prod/run", `{"step":"finish","confirm":"shop.example.com"}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "Run Release first") || p.prod.view(0) != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestFormListsVariablesTheAppReadsInDevelopmentButProdExampleLacks(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".env.prod.example"), "APP_ENV=prod\nDATABASE_URL=\nPM2_NAME=app\nAPI_PORT=8080\nORIGIN=http://localhost\n")
	writeFile(t, filepath.Join(root, ".env.example"), "APP_ENV=dev\nPORT=8080\nPOSTGRES_USER=x\nSHARED_DB=1\nSWARM_RUNNER=\nTELEGRAM_BOT_TOKEN=\nPW_CHROMIUM_PATH=\n# Absolute path of uploaded files.\nMEDIA_DIR=\nPAYMENT_API_KEY=\nDATABASE_URL=\n")
	by := map[string]EnvVar{}
	for _, v := range buildEnvVars(root, false, nil) {
		by[v.Name] = v
	}
	m := by["MEDIA_DIR"]
	if m.Name == "" || !strings.Contains(m.Hint, "In .env.example but not in .env.prod.example") || !strings.Contains(m.Hint, "Absolute path of uploaded files") || m.Required {
		t.Fatalf("MEDIA_DIR: %+v", m)
	}
	if !by["PAYMENT_API_KEY"].Secret {
		t.Fatalf("a secret found this way is masked too: %+v", by["PAYMENT_API_KEY"])
	}
	for _, n := range []string{"PORT", "POSTGRES_USER", "SHARED_DB", "SWARM_RUNNER", "TELEGRAM_BOT_TOKEN", "PW_CHROMIUM_PATH"} {
		if _, ok := by[n]; ok {
			t.Errorf("%s is for development or the hive, not the app", n)
		}
	}
}

func TestScanSaysWhyAProcessIsNotRunning(t *testing.T) {
	dir := t.TempDir()
	errLog := filepath.Join(dir, "api-error.log")
	outLog := filepath.Join(dir, "api-out.log")
	writeFile(t, errLog, "")
	writeFile(t, outLog, `{"time":"t","level":"INFO","msg":"starting"}`+"\n"+`{"time":"t","level":"ERROR","msg":"MEDIA_DIR must name a writable directory","err":null}`+"\n")
	if got := lastLogLine(errLog, outLog); got != "ERROR: MEDIA_DIR must name a writable directory" {
		t.Fatalf("%q", got)
	}
	if got := lastLogLine(filepath.Join(dir, "missing")); got != "" {
		t.Fatalf("%q", got)
	}
	big := strings.Repeat("old line\n", 2000) + "panic: bad config\n"
	writeFile(t, errLog, big)
	if got := lastLogLine(errLog); got != "panic: bad config" {
		t.Fatalf("only the end of a large file is read: %q", got)
	}

	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".env.prod"), "ORIGIN=https://x.example.com\nPM2_NAME=x-prod\nAPI_PORT=59111\n")
	bin := filepath.Join(t.TempDir(), "pm2")
	writeFile(t, bin, `#!/bin/sh
cat <<JSON
[{"name":"x-prod-api","pid":0,"monit":{"memory":0},"pm2_env":{"status":"errored","restart_time":9,"pm_cwd":"`+root+`/dist/current","PORT":"59111","pm_err_log_path":"`+errLog+`","pm_out_log_path":"`+outLog+`"}}]
JSON
`)
	os.Chmod(bin, 0o755)
	writeFile(t, errLog, "")
	t.Setenv("SWARM_PM2_BIN", bin)
	t.Setenv("SWARM_NGINX_DIR", t.TempDir())
	t.Setenv("SERVER_IP", "203.0.113.7")
	sc := scanProject(context.Background(), &scanEnv{serverIP: "203.0.113.7", cfErr: "no token", procs: mustPM2(t, bin)}, "x", root)
	if len(sc.Processes) != 1 || !strings.Contains(sc.Processes[0].Log, "MEDIA_DIR must name") || !strings.Contains(strings.Join(sc.Notes, "|"), "x-prod-api is errored: ERROR: MEDIA_DIR must name") {
		t.Fatalf("%+v %v", sc.Processes, sc.Notes)
	}

	// The release job must not say "ok" while the API is crash-looping.
	m := testManager(t)
	p := &Project{Name: "x", Root: root}
	var msg string
	old := pm2List
	pm2List = func(context.Context) ([]pm2Proc, error) { return mustPM2(t, bin), nil }
	defer func() { pm2List = old }()
	oldWait := apiWait
	apiWait = 1200 * time.Millisecond
	defer func() { apiWait = oldWait }()
	msg = m.awaitAPI(context.Background(), p, func(string) {})
	if !strings.Contains(msg, "did not start listening on port 59111") || !strings.Contains(msg, "x-prod-api is errored: ERROR: MEDIA_DIR must name a writable directory") {
		t.Fatalf("the failure says why: %q", msg)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer api.Close()
	_, port, _ := net.SplitHostPort(api.Listener.Addr().String())
	writeFile(t, filepath.Join(root, ".env.prod"), "ORIGIN=https://x.example.com\nPM2_NAME=x-prod\nAPI_PORT="+port+"\n")
	if got := m.awaitAPI(context.Background(), p, func(string) {}); got != "" {
		t.Fatalf("a listening API is fine: %q", got)
	}
}

func mustPM2(t *testing.T, bin string) []pm2Proc {
	out, err := exec.Command(bin).Output()
	if err != nil {
		t.Fatal(err)
	}
	ps, err := parsePM2(out)
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

func TestNginxSiteScalesForUploads(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3")
	}
	script, _ := filepath.Abs("../../scripts/prod-launch.sh")
	render := func(env string) string {
		d := t.TempDir()
		ef := filepath.Join(d, "env")
		writeFile(t, ef, "ORIGIN=https://up.example.com\nAPI_PORT=8190\nWEB_PORT=5290\n"+env)
		cmd := exec.Command("bash", script, "render", "tls")
		cmd.Env = append(os.Environ(), "PROD_ROOT="+d, "ENV_FILE="+ef, "WITH_WEB=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return string(out)
	}
	plain := render("")
	if !strings.Contains(plain, "client_max_body_size 10m;") || !strings.Contains(plain, "proxy_read_timeout 60s;") || strings.Contains(plain, "proxy_request_buffering") {
		t.Fatalf("defaults:\n%s", plain)
	}
	up := render("MAX_BODY=201m\nPROXY_TIMEOUT=10m\n")
	if !strings.Contains(up, "client_max_body_size 201m;") || strings.Count(up, "proxy_read_timeout 10m;") < 1 || !strings.Contains(up, "client_body_timeout 10m;") || !strings.Contains(up, "proxy_request_buffering off;") {
		t.Fatalf("uploads:\n%s", up)
	}
	cmd := exec.Command("bash", script, "render", "tls")
	d := t.TempDir()
	writeFile(t, filepath.Join(d, "env"), "ORIGIN=https://up.example.com\nPROXY_TIMEOUT=forever\n")
	cmd.Env = append(os.Environ(), "PROD_ROOT="+d, "ENV_FILE="+filepath.Join(d, "env"))
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "PROXY_TIMEOUT") {
		t.Fatalf("a bad timeout is refused: %v %s", err, out)
	}
}

// nginx refuses a variable name over 46 characters. The site used to name its websocket map after the whole domain,
// so a long domain made the server's config invalid ("could not build variables_hash").
func TestSiteVariableNamesStayShortForLongDomains(t *testing.T) {
	nginx, err := exec.LookPath("nginx")
	if err != nil {
		t.Skip("nginx is not installed")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3")
	}
	script, _ := filepath.Abs("../../scripts/prod-launch.sh")
	long := "pengurusan-qurban.staging.sabitcommunity.org" // 44 characters: its old variable name was 63, the limit is 46
	d := t.TempDir()
	ef := filepath.Join(d, "env")
	writeFile(t, ef, "ORIGIN=https://"+long+"\nAPI_PORT=8190\nWEB_PORT=5290\nAPI_DOMAIN=api.sabitcommunity.org\n")
	cmd := exec.Command("bash", script, "render", "tls")
	cmd.Env = append(os.Environ(), "PROD_ROOT="+d, "ENV_FILE="+ef, "WITH_WEB=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, m := range regexp.MustCompile(`\$([A-Za-z0-9_]+)`).FindAllStringSubmatch(string(out), -1) {
		if len(m[1]) > 46 {
			t.Errorf("variable %s is %d characters: nginx refuses names over 46", m[1], len(m[1]))
		}
	}
	// And the real nginx accepts it (high ports and a throwaway certificate, so no root is needed).
	sb := t.TempDir()
	os.MkdirAll(filepath.Join(sb, "sites"), 0o755)
	if o, err := exec.Command("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=x", "-keyout", filepath.Join(sb, "k.pem"), "-out", filepath.Join(sb, "c.pem"), "-days", "1").CombinedOutput(); err != nil {
		t.Skipf("openssl: %v %s", err, o)
	}
	site := regexp.MustCompile(`/etc/letsencrypt/live/[^/]+/fullchain.pem`).ReplaceAllString(string(out), filepath.Join(sb, "c.pem"))
	site = regexp.MustCompile(`/etc/letsencrypt/live/[^/]+/privkey.pem`).ReplaceAllString(site, filepath.Join(sb, "k.pem"))
	site = regexp.MustCompile(`listen (\[::\]:)?80;`).ReplaceAllString(site, "listen ${1}18080;")
	site = regexp.MustCompile(`listen (\[::\]:)?443 `).ReplaceAllString(site, "listen ${1}18443 ")
	writeFile(t, filepath.Join(sb, "sites", "a"), site)
	conf := fmt.Sprintf("pid %[1]s/n.pid; error_log %[1]s/e.log; events {}\nhttp { access_log off; client_body_temp_path %[1]s; proxy_temp_path %[1]s; fastcgi_temp_path %[1]s; uwsgi_temp_path %[1]s; scgi_temp_path %[1]s; include %[1]s/sites/*; }\n", sb)
	writeFile(t, filepath.Join(sb, "nginx.conf"), conf)
	if o, err := exec.Command(nginx, "-t", "-p", sb, "-c", filepath.Join(sb, "nginx.conf")).CombinedOutput(); err != nil {
		t.Fatalf("nginx -t: %v\n%s", err, o)
	}
}
