package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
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

// A scan answers "what is really running for this project, and on which domain?" from the machine itself: pm2,
// the ports, the nginx sites that point at them, the certificates nginx serves, the DNS records and the health
// endpoints. Nothing in it is read from a record the hive wrote earlier, so it also describes an app that was
// deployed by hand or by another version of the hive.

type ProdProc struct {
	Name     string  `json:"name"`
	Status   string  `json:"status"`
	PID      int     `json:"pid"`
	Port     int     `json:"port,omitempty"`
	Restarts int     `json:"restarts"`
	UpSince  string  `json:"upSince,omitempty"`
	MemMB    float64 `json:"memMB,omitempty"`
	Cwd      string  `json:"cwd"`
	// Other is a process under the project folder that is not this environment's (its name does not start with
	// PM2_NAME): the UAT instance of a project that is being launched to production.
	Other bool `json:"other,omitempty"`
	// Log is the last line the process wrote when it is not online: why it is not running.
	Log string `json:"log,omitempty"`
}

type ProdSite struct {
	File      string   `json:"file"`
	Names     []string `json:"names"`
	TLS       bool     `json:"tls"`
	Upstreams []int    `json:"upstreams"`
	CertFile  string   `json:"certFile,omitempty"`
	Ours      bool     `json:"ours"` // written by prod-launch
}

type ProdCert struct {
	Host     string `json:"host"`
	Subject  string `json:"subject,omitempty"`
	Issuer   string `json:"issuer,omitempty"`
	NotAfter string `json:"notAfter,omitempty"`
	DaysLeft int    `json:"daysLeft"`
	Valid    bool   `json:"valid"`
	Err      string `json:"err,omitempty"`
}

type ProdDNS struct {
	Host     string     `json:"host"`
	Resolved []string   `json:"resolved"`
	Records  []CFRecord `json:"records"`
	Verdict  string     `json:"verdict"` // here | proxied | elsewhere | missing | unverified
	Detail   string     `json:"detail"`
}

type ProdHealth struct {
	URL  string `json:"url"`
	Code int    `json:"code"`
	Err  string `json:"err,omitempty"`
}

type ProdScan struct {
	Project   string       `json:"project"`
	At        string       `json:"at"`
	EnvFile   string       `json:"envFile"`
	Origin    string       `json:"origin"`
	Domain    string       `json:"domain"`
	APIDomain string       `json:"apiDomain,omitempty"`
	PM2Name   string       `json:"pm2Name,omitempty"`
	APIPort   int          `json:"apiPort,omitempty"`
	WebPort   int          `json:"webPort,omitempty"`
	Release   string       `json:"release,omitempty"`
	Listening []int        `json:"listening"`
	Processes []ProdProc   `json:"processes"`
	Sites     []ProdSite   `json:"sites"`
	Certs     []ProdCert   `json:"certs"`
	DNS       []ProdDNS    `json:"dns"`
	Health    []ProdHealth `json:"health"`
	ServerIP  string       `json:"serverIP,omitempty"`
	CF        string       `json:"cf"`      // "", "no token", or an error
	Summary   string       `json:"summary"` // running | partial | none
	Notes     []string     `json:"notes"`
}

// scanEnv is what every project's scan shares, so a scan of all projects asks Cloudflare and pm2 once.
type scanEnv struct {
	cf       *CF
	cfErr    string
	zones    []CFZone
	serverIP string
	ipErr    string
	procs    []pm2Proc
	pm2Err   string
	sites    []ProdSite
	nginxErr string
}

type pm2Proc struct {
	Name     string
	Status   string
	PID      int
	Cwd      string
	Port     int
	Restarts int
	UpSince  time.Time
	Mem      float64
	ErrLog   string
	OutLog   string
}

/* ---------- pm2 ---------- */

var pm2List = func(ctx context.Context) ([]pm2Proc, error) {
	bin := os.Getenv("SWARM_PM2_BIN")
	if bin == "" {
		bin = "pm2"
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "jlist").Output()
	if err != nil {
		return nil, fmt.Errorf("pm2 jlist failed: %v", err)
	}
	return parsePM2(out)
}

func parsePM2(out []byte) ([]pm2Proc, error) {
	i := strings.Index(string(out), "[")
	if i < 0 {
		return nil, fmt.Errorf("pm2 printed no process list")
	}
	var raw []struct {
		Name string `json:"name"`
		PID  int    `json:"pid"`
		Mon  struct {
			Memory float64 `json:"memory"`
		} `json:"monit"`
		Env map[string]any `json:"pm2_env"`
	}
	dec := json.NewDecoder(strings.NewReader(string(out[i:])))
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("pm2 list is not JSON: %v", err)
	}
	num := func(v any) float64 {
		switch x := v.(type) {
		case float64:
			return x
		case string:
			f, _ := strconv.ParseFloat(x, 64)
			return f
		}
		return 0
	}
	var ps []pm2Proc
	for _, r := range raw {
		p := pm2Proc{Name: r.Name, PID: r.PID, Mem: r.Mon.Memory / (1 << 20)}
		p.Status, _ = r.Env["status"].(string)
		p.Cwd, _ = r.Env["pm_cwd"].(string)
		p.Restarts = int(num(r.Env["restart_time"]))
		if ms := num(r.Env["pm_uptime"]); ms > 0 {
			p.UpSince = time.UnixMilli(int64(ms))
		}
		p.ErrLog, _ = r.Env["pm_err_log_path"].(string)
		p.OutLog, _ = r.Env["pm_out_log_path"].(string)
		p.Port = int(num(r.Env["PORT"]))
		if p.Port == 0 {
			if e, ok := r.Env["env"].(map[string]any); ok {
				p.Port = int(num(e["PORT"]))
			}
		}
		ps = append(ps, p)
	}
	return ps, nil
}

/* ---------- nginx ---------- */

var (
	nginxServerRe = regexp.MustCompile(`(?:^|[\s;{}])server\s*\{`)
	nginxNameRe   = regexp.MustCompile(`(?:^|[\s;{}])server_name\s+([^;]+);`)
	nginxListenRe = regexp.MustCompile(`(?:^|[\s;{}])listen\s+([^;]+);`)
	nginxCertRe   = regexp.MustCompile(`(?:^|[\s;{}])ssl_certificate\s+([^;]+);`)
	nginxProxyRe  = regexp.MustCompile(`(?:^|[\s;{}])proxy_pass\s+https?://(?:127\.0\.0\.1|localhost|\[::1\]):(\d+)`)
	commentRe     = regexp.MustCompile(`(?m)#.*$`)
)

// parseNginx finds the server blocks of one file. It is a reader for the common layout, not a full parser.
func parseNginx(file, text string) []ProdSite {
	ours := strings.Contains(text, "SABIT-PROD-LAUNCH")
	text = commentRe.ReplaceAllString(text, "")
	var out []ProdSite
	for _, loc := range nginxServerRe.FindAllStringIndex(text, -1) {
		depth, end := 0, -1
		for i := loc[1] - 1; i < len(text); i++ {
			if text[i] == '{' {
				depth++
			} else if text[i] == '}' {
				depth--
				if depth == 0 {
					end = i
					break
				}
			}
		}
		if end < 0 {
			continue
		}
		block := text[loc[1]:end]
		s := ProdSite{File: file, Ours: ours, Names: []string{}, Upstreams: []int{}}
		for _, m := range nginxNameRe.FindAllStringSubmatch(block, -1) {
			for _, n := range strings.Fields(m[1]) {
				if n != "_" {
					s.Names = append(s.Names, strings.ToLower(n))
				}
			}
		}
		for _, m := range nginxListenRe.FindAllStringSubmatch(block, -1) {
			if strings.Contains(m[1], "ssl") || strings.Contains(m[1], "443") {
				s.TLS = true
			}
		}
		if m := nginxCertRe.FindStringSubmatch(block); m != nil {
			s.CertFile = strings.TrimSpace(m[1])
		}
		seen := map[int]bool{}
		for _, m := range nginxProxyRe.FindAllStringSubmatch(block, -1) {
			if n, _ := strconv.Atoi(m[1]); !seen[n] {
				seen[n] = true
				s.Upstreams = append(s.Upstreams, n)
			}
		}
		sort.Ints(s.Upstreams)
		if len(s.Names) > 0 || len(s.Upstreams) > 0 {
			out = append(out, s)
		}
	}
	return out
}

func nginxDir() string {
	if v := os.Getenv("SWARM_NGINX_DIR"); v != "" {
		return v
	}
	return "/etc/nginx"
}

func readNginxSites() ([]ProdSite, string) {
	dir := nginxDir()
	var files []string
	for _, pat := range []string{"sites-enabled/*", "conf.d/*.conf"} {
		m, _ := filepath.Glob(filepath.Join(dir, pat))
		files = append(files, m...)
	}
	if len(files) == 0 {
		if _, err := os.Stat(dir); err != nil {
			return nil, "nginx is not installed here (" + dir + " is missing)"
		}
	}
	var out []ProdSite
	unreadable := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			unreadable++
			continue
		}
		out = append(out, parseNginx(f, string(b))...)
	}
	msg := ""
	if unreadable > 0 {
		msg = fmt.Sprintf("%d nginx files could not be read", unreadable)
	}
	return out, msg
}

/* ---------- certificates, DNS, health ---------- */

var tlsAddr = func() string {
	if v := os.Getenv("SWARM_TLS_ADDR"); v != "" {
		return v
	}
	return "127.0.0.1:443"
}

// certFor reads the certificate nginx serves for host on this machine, whatever DNS says.
func certFor(ctx context.Context, host string) ProdCert {
	c := ProdCert{Host: host}
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 4 * time.Second}, Config: &tls.Config{ServerName: host, InsecureSkipVerify: true}}
	conn, err := d.DialContext(ctx, "tcp", tlsAddr())
	if err != nil {
		c.Err = "nothing answers TLS on " + tlsAddr()
		return c
	}
	defer conn.Close()
	st := conn.(*tls.Conn).ConnectionState()
	if len(st.PeerCertificates) == 0 {
		c.Err = "no certificate was presented"
		return c
	}
	leaf := st.PeerCertificates[0]
	c.Subject, c.Issuer = leaf.Subject.CommonName, leaf.Issuer.CommonName
	c.NotAfter = leaf.NotAfter.UTC().Format(time.RFC3339)
	c.DaysLeft = int(time.Until(leaf.NotAfter).Hours() / 24)
	pool := x509.NewCertPool()
	for _, ic := range st.PeerCertificates[1:] {
		pool.AddCert(ic)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: host, Intermediates: pool}); err != nil {
		c.Err = err.Error()
		return c
	}
	c.Valid = true
	return c
}

var lookupHost = func(ctx context.Context, host string) ([]string, error) {
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "udp", "1.1.1.1:53")
	}}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return r.LookupHost(ctx, host)
}

// dnsVerdict compares what Cloudflare holds and what a public resolver returns with this server's address.
func dnsVerdict(ip string, recs []CFRecord, resolved []string, haveCF bool) (string, string) {
	if haveCF {
		var as []CFRecord
		for _, r := range recs {
			if r.Type == "CNAME" {
				return "elsewhere", "a CNAME to " + r.Content + " is set"
			}
			if r.Type == "A" {
				as = append(as, r)
			}
		}
		if len(as) == 0 {
			return "missing", "no A record in Cloudflare"
		}
		for _, r := range as {
			if r.Content == ip {
				if r.Proxied {
					return "proxied", "A " + r.Content + ", proxied by Cloudflare"
				}
				return "here", "A " + r.Content + ", DNS only"
			}
		}
		return "elsewhere", "A " + as[0].Content + ", this server is " + ip
	}
	for _, r := range resolved {
		if r == ip {
			return "here", "resolves to " + ip
		}
	}
	if len(resolved) == 0 {
		return "missing", "does not resolve"
	}
	return "unverified", "resolves to " + strings.Join(resolved, ", ") + ". With a Cloudflare token the hive can tell a proxied record from another server"
}

var healthClient = func(local bool) *http.Client {
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	if local {
		tr.DialContext = func(ctx context.Context, n, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, n, tlsAddr())
		}
	}
	return &http.Client{Timeout: 8 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func probe(ctx context.Context, url string, local bool) ProdHealth {
	h := ProdHealth{URL: url}
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	resp, err := healthClient(local).Do(req)
	if err != nil {
		h.Err = "no answer"
		return h
	}
	resp.Body.Close()
	h.Code = resp.StatusCode
	return h
}

func listening(port int) bool {
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 600*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

/* ---------- the scan ---------- */

func newScanEnv(ctx context.Context, cfToken, ipOverride string) *scanEnv {
	e := &scanEnv{}
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		var err error
		if e.procs, err = pm2List(ctx); err != nil {
			e.pm2Err = err.Error()
		}
	}()
	go func() {
		defer wg.Done()
		var msg string
		e.sites, msg = readNginxSites()
		e.nginxErr = msg
	}()
	go func() {
		defer wg.Done()
		if cfToken == "" {
			e.cfErr = "no token"
			return
		}
		e.cf = newCF(cfToken)
		zones, err := e.cf.Zones(ctx)
		if err != nil {
			e.cfErr = err.Error()
			e.cf = nil
			return
		}
		e.zones = zones
	}()
	wg.Wait()
	ip, err := serverIP(ctx, ipOverride)
	if err != nil {
		e.ipErr = err.Error()
	}
	e.serverIP = ip
	return e
}

func scanProject(ctx context.Context, e *scanEnv, name, root string) ProdScan {
	s := ProdScan{Project: name, At: time.Now().UTC().Format(time.RFC3339), CF: e.cfErr, ServerIP: e.serverIP,
		Listening: []int{}, Processes: []ProdProc{}, Sites: []ProdSite{}, Certs: []ProdCert{}, DNS: []ProdDNS{}, Health: []ProdHealth{}, Notes: []string{}}
	note := func(f string, a ...any) { s.Notes = append(s.Notes, fmt.Sprintf(f, a...)) }

	env := map[string]string{}
	for _, f := range []string{".env.prod", ".env.uat"} {
		if _, err := os.Stat(filepath.Join(root, f)); err == nil {
			s.EnvFile, env = f, readProdEnv(root, f)
			break
		}
	}
	s.Origin, s.PM2Name = env["ORIGIN"], env["PM2_NAME"]
	for _, scheme := range []string{"https://", "http://"} {
		if h, ok := strings.CutPrefix(s.Origin, scheme); ok {
			if h = strings.ToLower(strings.SplitN(h, "/", 2)[0]); hostRe.MatchString(h) {
				s.Domain = h
			} else if s.Origin != "" {
				note("ORIGIN %s is a local address, not a public domain", s.Origin)
			}
			break
		}
	}
	s.APIDomain = strings.ToLower(env["API_DOMAIN"])
	s.APIPort, _ = strconv.Atoi(env["API_PORT"])
	s.WebPort, _ = strconv.Atoi(env["WEB_PORT"])
	if t, err := os.Readlink(filepath.Join(root, "dist", "current")); err == nil {
		s.Release = filepath.Base(t)
	}

	ports := map[int]bool{}
	for _, p := range []int{s.APIPort, s.WebPort} {
		if p > 0 {
			ports[p] = true
		}
	}
	if e.pm2Err != "" {
		note("pm2 could not be read: %s", e.pm2Err)
	}
	prefix := filepath.Clean(root) + string(filepath.Separator)
	mine := func(name string) bool {
		return s.PM2Name == "" || name == s.PM2Name || strings.HasPrefix(name, s.PM2Name+"-")
	}
	var others []string
	for _, p := range e.procs {
		if strings.HasPrefix(p.Cwd+string(filepath.Separator), prefix) {
			pp := ProdProc{Name: p.Name, Status: p.Status, PID: p.PID, Port: p.Port, Restarts: p.Restarts, MemMB: float64(int(p.Mem*10)) / 10, Cwd: p.Cwd, Other: !mine(p.Name)}
			if !p.UpSince.IsZero() {
				pp.UpSince = p.UpSince.UTC().Format(time.RFC3339)
			}
			if p.Status != "online" {
				pp.Log = lastLogLine(p.ErrLog, p.OutLog)
			}
			s.Processes = append(s.Processes, pp)
			if pp.Other {
				others = append(others, p.Name)
			} else if p.Port > 0 {
				ports[p.Port] = true
			}
		}
	}
	if len(others) > 0 {
		note("Other instances of this project are running, not this environment (%s): %s", s.PM2Name, strings.Join(others, ", "))
	}
	var plist []int
	for p := range ports {
		plist = append(plist, p)
	}
	sort.Ints(plist)
	for _, p := range plist {
		if listening(p) {
			s.Listening = append(s.Listening, p)
		}
	}

	hosts := map[string]bool{}
	if s.Domain != "" {
		hosts[s.Domain] = true
	}
	if s.APIDomain != "" {
		hosts[s.APIDomain] = true
	}
	if e.nginxErr != "" {
		note("%s", e.nginxErr)
	}
	for _, site := range e.sites {
		match := false
		for _, u := range site.Upstreams {
			if ports[u] {
				match = true
			}
		}
		for _, n := range site.Names {
			if n == s.Domain || (s.APIDomain != "" && n == s.APIDomain) {
				match = true
			}
		}
		if !match {
			continue
		}
		s.Sites = append(s.Sites, site)
		for _, n := range site.Names {
			hosts[n] = true
		}
	}
	s.Sites = dropRedirectBlocks(s.Sites)
	var hl []string
	for h := range hosts {
		hl = append(hl, h)
	}
	sort.Strings(hl)

	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, h := range hl {
		h := h
		wg.Add(2)
		go func() {
			defer wg.Done()
			c := certFor(ctx, h)
			mu.Lock()
			s.Certs = append(s.Certs, c)
			mu.Unlock()
		}()
		go func() {
			defer wg.Done()
			d := ProdDNS{Host: h, Records: []CFRecord{}}
			d.Resolved, _ = lookupHost(ctx, h)
			if d.Resolved == nil {
				d.Resolved = []string{}
			}
			haveCF := false
			if e.cf != nil {
				if z, ok := zoneFor(e.zones, h); ok {
					if recs, err := e.cf.Records(ctx, z.ID, h); err == nil {
						d.Records, haveCF = recs, true
					}
				}
			}
			if e.serverIP != "" {
				d.Verdict, d.Detail = dnsVerdict(e.serverIP, d.Records, d.Resolved, haveCF)
			} else {
				d.Verdict, d.Detail = "unverified", "this server's address is unknown: "+e.ipErr
			}
			mu.Lock()
			s.DNS = append(s.DNS, d)
			mu.Unlock()
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := probe(ctx, "https://"+h+"/v1/health", true)
			mu.Lock()
			s.Health = append(s.Health, r)
			mu.Unlock()
		}()
	}
	for _, p := range s.Listening {
		p := p
		wg.Add(1)
		go func() {
			defer wg.Done()
			// The API answers /v1/health and the web server /healthz. A port whose role is not known tries both.
			paths := []string{"/v1/health", "/healthz"}
			switch {
			case p == s.APIPort || isRoleProc(s.Processes, p, "-api"):
				paths = paths[:1]
			case p == s.WebPort || isRoleProc(s.Processes, p, "-web"):
				paths = paths[1:]
			}
			var r ProdHealth
			for _, path := range paths {
				if r = probe(ctx, "http://127.0.0.1:"+strconv.Itoa(p)+path, false); r.Code == 200 {
					break
				}
			}
			mu.Lock()
			s.Health = append(s.Health, r)
			mu.Unlock()
		}()
	}
	wg.Wait()
	sort.Slice(s.Certs, func(i, j int) bool { return s.Certs[i].Host < s.Certs[j].Host })
	sort.Slice(s.DNS, func(i, j int) bool { return s.DNS[i].Host < s.DNS[j].Host })
	sort.Slice(s.Health, func(i, j int) bool { return s.Health[i].URL < s.Health[j].URL })
	s.Summary = summarizeScan(&s, note)
	return s
}

func isRoleProc(ps []ProdProc, port int, suffix string) bool {
	for _, p := range ps {
		if p.Port == port && !p.Other && strings.HasSuffix(p.Name, suffix) {
			return true
		}
	}
	return false
}

// summarizeScan is "running" when something online is reachable on a domain with a valid certificate and DNS
// that points here, "none" when nothing was found, and "partial" otherwise, with the missing pieces in the notes.
func summarizeScan(s *ProdScan, note func(string, ...any)) string {
	online := 0
	for _, p := range s.Processes {
		switch {
		case p.Other:
		case p.Status == "online":
			online++
		case p.Log != "":
			note("%s is %s: %s", p.Name, p.Status, p.Log)
		default:
			note("%s is %s", p.Name, p.Status)
		}
	}
	up := online > 0 || len(s.Listening) > 0
	if !up && len(s.Sites) == 0 && s.Domain == "" {
		return "none"
	}
	ok := up
	if !up {
		note("nothing is listening on the project's ports")
	}
	if len(s.Sites) == 0 {
		note("no nginx site points at this project")
		ok = false
	}
	certOK := len(s.Certs) > 0
	for _, c := range s.Certs {
		switch {
		case !c.Valid:
			note("%s: %s", c.Host, firstNonEmpty(c.Err, "certificate not valid"))
			certOK = false
		case c.DaysLeft < 14:
			note("%s: the certificate expires in %d days", c.Host, c.DaysLeft)
		}
	}
	if !certOK {
		ok = false
	}
	dnsOK := len(s.DNS) > 0
	for _, d := range s.DNS {
		switch d.Verdict {
		case "here", "proxied":
		case "unverified":
			note("%s: DNS %s", d.Host, d.Detail)
		default:
			note("%s: DNS %s (%s)", d.Host, d.Verdict, d.Detail)
			dnsOK = false
		}
	}
	if !dnsOK {
		ok = false
	}
	for _, h := range s.Health {
		if h.Code != 200 {
			note("%s answered %s", h.URL, firstNonEmpty(h.Err, strconv.Itoa(h.Code)))
			ok = false
		}
	}
	if ok {
		return "running"
	}
	return "partial"
}

// dropRedirectBlocks removes the port 80 block of a file when the same names also have a block that proxies.
func dropRedirectBlocks(in []ProdSite) []ProdSite {
	covered := map[string]bool{} // file|name of every name a proxying block of the file serves
	for _, s := range in {
		if len(s.Upstreams) > 0 {
			for _, n := range s.Names {
				covered[s.File+"|"+n] = true
			}
		}
	}
	out := []ProdSite{}
	for _, s := range in {
		if len(s.Upstreams) == 0 && len(s.Names) > 0 {
			all := true
			for _, n := range s.Names {
				all = all && covered[s.File+"|"+n]
			}
			if all {
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

// lastLogLine is the last non-empty line of the first log file that has one, read from the end of the file. A line
// of JSON logs ({"level":"ERROR","msg":"..."}) is reduced to its message.
func lastLogLine(paths ...string) string {
	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		fi, _ := f.Stat()
		size := fi.Size()
		off := int64(0)
		if size > 4096 {
			off = size - 4096
		}
		buf := make([]byte, size-off)
		n, _ := f.ReadAt(buf, off)
		f.Close()
		lines := strings.Split(strings.TrimSpace(string(buf[:n])), "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			l := strings.TrimSpace(lines[i])
			if l == "" {
				continue
			}
			var j struct {
				Msg   string `json:"msg"`
				Err   string `json:"err"`
				Level string `json:"level"`
			}
			if json.Unmarshal([]byte(l), &j) == nil && j.Msg != "" {
				l = j.Level + ": " + j.Msg
				if j.Err != "" {
					l += " (" + j.Err + ")"
				}
			}
			return clip(l, 240)
		}
	}
	return ""
}
