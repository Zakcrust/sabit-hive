package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Launching a project to production from the monitor. The steps are the ones `make prod-launch` runs, split so a
// person can see and repeat each one: release (build, migrate, start under pm2), dns, cert (nginx and certbot,
// which need root) and finish (proxy through Cloudflare, check over HTTPS). The state of each step is read from
// the machine (a scan), not from what the hive did earlier.

/* ---------- is it time? ---------- */

type LaunchInfo struct {
	Ready    bool   `json:"ready"` // every backlog item is done and no goal is waiting to be planned
	Done     int    `json:"done"`
	Total    int    `json:"total"`
	Launched bool   `json:"launched"`
	Domain   string `json:"domain,omitempty"`
	At       string `json:"at,omitempty"`
}

type launchFile struct {
	Launched bool   `json:"launched"`
	Domain   string `json:"domain"`
	At       string `json:"at"`
	Proxied  *bool  `json:"proxied,omitempty"`
}

func launchPath(root string) string { return filepath.Join(root, ".swarm", "launch.json") }

func readLaunch(root string) launchFile {
	var f launchFile
	if b, err := os.ReadFile(launchPath(root)); err == nil {
		_ = json.Unmarshal(b, &f)
	}
	return f
}

func writeLaunch(root string, f launchFile) error {
	if err := os.MkdirAll(filepath.Dir(launchPath(root)), 0o755); err != nil {
		return err
	}
	b, _ := json.Marshal(f)
	return writeAtomic(launchPath(root), b)
}

func (f launchFile) proxied() bool { return f.Proxied == nil || *f.Proxied }

// launchInfo says whether the backlog is finished. A "-report" attachment is not a work item.
func launchInfo(root string, items []Item, goals []Goal) LaunchInfo {
	var li LaunchInfo
	for _, it := range items {
		if strings.HasSuffix(it.ID, "-report") {
			continue
		}
		li.Total++
		if it.Status == "done" {
			li.Done++
		}
	}
	pending := false
	for _, g := range goals {
		if g.Status == "new" || g.Status == "stuck" {
			pending = true
		}
	}
	li.Ready = li.Total > 0 && li.Done == li.Total && !pending
	f := readLaunch(root)
	li.Launched, li.Domain, li.At = f.Launched, f.Domain, f.At
	return li
}

/* ---------- the DNS plan ---------- */

type DNSPlanRow struct {
	Host    string `json:"host"`
	Action  string `json:"action"` // create | update | same | conflict
	Current string `json:"current,omitempty"`
	Target  string `json:"target"`
	Zone    string `json:"zone"`
	Note    string `json:"note,omitempty"`
}

type DNSPlan struct {
	ServerIP string       `json:"serverIP"`
	Rows     []DNSPlanRow `json:"rows"`
	SSLMode  string       `json:"sslMode,omitempty"`
	Error    string       `json:"error,omitempty"`
}

// planDNS reads Cloudflare and says what launching would change. It changes nothing.
func planDNS(ctx context.Context, token, ipOverride string, hosts []string, proxied bool) DNSPlan {
	pl := DNSPlan{Rows: []DNSPlanRow{}}
	if token == "" {
		pl.Error = "Set the Cloudflare token first."
		return pl
	}
	ip, err := serverIP(ctx, ipOverride)
	if err != nil {
		pl.Error = err.Error()
		return pl
	}
	pl.ServerIP = ip
	cf := newCF(token)
	zones, err := cf.Zones(ctx)
	if err != nil {
		pl.Error = err.Error()
		return pl
	}
	target := ip + ", DNS only"
	if proxied {
		target = ip + ", proxied"
	}
	for _, h := range hosts {
		z, ok := zoneFor(zones, h)
		if !ok {
			pl.Error = "No Cloudflare zone that this token can see holds " + h + "."
			return pl
		}
		recs, err := cf.Records(ctx, z.ID, h)
		if err != nil {
			pl.Error = err.Error()
			return pl
		}
		row := DNSPlanRow{Host: h, Zone: z.Name, Target: target, Action: "create"}
		for _, r := range recs {
			if r.Type == "CNAME" {
				row.Action, row.Current, row.Note = "conflict", "CNAME "+r.Content, "Remove the CNAME in Cloudflare first."
				break
			}
			if r.Type == "A" {
				cur := r.Content + ", DNS only"
				if r.Proxied {
					cur = r.Content + ", proxied"
				}
				row.Current = cur
				if r.Content == ip {
					row.Action = "same"
				} else {
					row.Action = "update"
				}
				break
			}
		}
		if row.Action == "same" && row.Current != target {
			row.Action = "update"
		}
		pl.Rows = append(pl.Rows, row)
		pl.SSLMode = cf.SSLMode(ctx, z.ID)
	}
	return pl
}

/* ---------- steps and the job ---------- */

var launchSteps = []struct{ ID, Label, Help string }{
	{"release", "Release", "Build, migrate and start the app under pm2"},
	{"dns", "DNS", "Point the domain at this server in Cloudflare"},
	{"cert", "nginx and certificate", "Needs root: writes the nginx site and gets the Let's Encrypt certificate"},
	{"finish", "Proxy and check", "Turn the Cloudflare proxy on, then check the site over HTTPS"},
}

type StepView struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Help   string `json:"help"`
	Status string `json:"status"` // done | todo | blocked
	Detail string `json:"detail,omitempty"`
	Root   bool   `json:"root,omitempty"`
}

type launchJob struct {
	ID      int       `json:"id"`
	Step    string    `json:"step"`
	Status  string    `json:"status"` // running | ok | failed | needs-root | cancelled
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended,omitempty"`
	Command string    `json:"command,omitempty"`
	Err     string    `json:"err,omitempty"`
	lines   []string
	base    int // index of lines[0] in the whole log
	cancel  context.CancelFunc
}

type prodState struct {
	mu   sync.Mutex
	job  *launchJob
	seq  int
	scan *ProdScan
}

type JobView struct {
	ID      int       `json:"id"`
	Step    string    `json:"step"`
	Status  string    `json:"status"`
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended,omitempty"`
	Command string    `json:"command,omitempty"`
	Err     string    `json:"err,omitempty"`
	Lines   []string  `json:"lines"`
	Next    int       `json:"next"`
}

const maxJobLines = 2000

func (ps *prodState) view(since int) *JobView {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	j := ps.job
	if j == nil {
		return nil
	}
	v := &JobView{ID: j.ID, Step: j.Step, Status: j.Status, Started: j.Started, Ended: j.Ended, Command: j.Command, Err: j.Err, Next: j.base + len(j.lines), Lines: []string{}}
	from := since - j.base
	if from < 0 {
		from = 0
	}
	if from < len(j.lines) {
		v.Lines = append(v.Lines, j.lines[from:]...)
	}
	return v
}

func (j *launchJob) add(line string) {
	j.lines = append(j.lines, line)
	if len(j.lines) > maxJobLines {
		drop := len(j.lines) - maxJobLines
		j.lines = j.lines[drop:]
		j.base += drop
	}
}

// secretsIn lists the values in .env.prod that must never reach the log.
func secretsIn(root string, extra ...string) []string {
	var out []string
	for k, v := range readEnvMap(filepath.Join(root, prodEnvFile)) {
		if secretEnvRe.MatchString(k) && len(v) >= 6 {
			out = append(out, v)
		}
	}
	for _, e := range extra {
		if len(e) >= 6 {
			out = append(out, e)
		}
	}
	return out
}

func redact(line string, secrets []string) string {
	for _, s := range secrets {
		line = strings.ReplaceAll(line, s, "***")
	}
	return line
}

// jobEnv is the environment of a launch command: the hive's own, without the hive's secrets.
func jobEnv(extra ...string) []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "SWARM_SMTP_") || strings.HasPrefix(k, "TELEGRAM_") || k == "SWARM_TOKEN" || k == "CLOUDFLARE_API_TOKEN" {
			continue
		}
		out = append(out, kv)
	}
	return append(out, append(extra, "NO_COLOR=1")...)
}

// sudoOK reports whether root commands can run without a password prompt.
var sudoOK = func() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "sudo", "-n", "true").Run() == nil
}

func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`!&|;<>()*?[]{}#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

type stepCmd struct {
	argv []string
	env  []string
	dir  string
}

// stepCommands are the commands of a step, and the one line a person can paste in a terminal for it.
func (m *Manager) stepCommands(p *Project, step string, o launchFile, certExists bool) ([]stepCmd, string, error) {
	web := hasWeb(p.Root)
	script := filepath.Join(m.Hive, "scripts", "prod-launch.sh")
	envFile := filepath.Join(p.Root, prodEnvFile)
	withWeb := ""
	if web {
		withWeb = "1"
	}
	launchEnv := []string{"PROD_ROOT=" + p.Root, "ENV_FILE=" + envFile, "WITH_WEB=" + withWeb}
	script1 := func(name string, extra ...string) stepCmd {
		return stepCmd{argv: []string{script, name}, env: append(append([]string{}, launchEnv...), extra...), dir: p.Root}
	}
	oneLine := func(name string, extra ...string) string {
		parts := []string{"PROD_ROOT=" + shellQuote(p.Root), "ENV_FILE=" + shellQuote(envFile)}
		if web {
			parts = append(parts, "WITH_WEB=1")
		}
		for _, e := range extra {
			parts = append(parts, shellQuote(e))
		}
		return strings.Join(parts, " ") + " " + shellQuote(script) + " " + name
	}
	mk := func(target string) stepCmd {
		a := []string{"make", target, "ENV_FILE=" + prodEnvFile}
		if web {
			a = append(a, "WITH_WEB=1")
		}
		return stepCmd{argv: a, dir: p.Root}
	}
	switch step {
	case "release":
		mf, _ := os.ReadFile(filepath.Join(p.Root, "Makefile"))
		for _, t := range []string{"prod-build", "prod-migrate", "prod-up"} {
			if !strings.Contains(string(mf), "\n"+t+":") && !strings.HasPrefix(string(mf), t+":") {
				return nil, "", inputError("this project's Makefile has no " + t + " target")
			}
		}
		return []stepCmd{mk("prod-build"), mk("prod-migrate"), mk("prod-up")}, "", nil
	case "dns":
		prox := "false"
		if certExists && o.proxied() {
			prox = "true" // never turn the proxy off on a live site
		}
		return []stepCmd{script1("dns", "CF_PROXIED="+prox)}, "", nil
	case "cert":
		return []stepCmd{script1("cert")}, "cd " + shellQuote(m.Hive) + " && " + oneLine("cert"), nil
	case "finish":
		cmds := []stepCmd{}
		if o.proxied() {
			cmds = append(cmds, script1("proxy"))
		}
		return append(cmds, script1("check")), "", nil
	}
	return nil, "", inputError("unknown step " + step)
}

func hasWeb(root string) bool {
	fi, err := os.Stat(filepath.Join(root, "frontend", "package.json"))
	return err == nil && !fi.IsDir()
}

// runStep starts a job for one step, or for "all": every step the machine does not already show as done, in
// order, stopping at the first failure or at a step that needs root the hive does not have.
func (m *Manager) runStep(p *Project, step string) (*launchJob, error) {
	ps := &p.prod
	ps.mu.Lock()
	if ps.job != nil && ps.job.Status == "running" {
		ps.mu.Unlock()
		return nil, errJobBusy
	}
	ps.seq++
	ctx, cancel := context.WithTimeout(p.ctx, 45*time.Minute)
	job := &launchJob{ID: ps.seq, Step: step, Status: "running", Started: time.Now().UTC(), cancel: cancel}
	ps.job = job
	ps.mu.Unlock()

	fail := func(msg string) {
		ps.mu.Lock()
		if job.Status == "running" {
			job.Status, job.Err, job.Ended = "failed", msg, time.Now().UTC()
		}
		ps.mu.Unlock()
	}
	go func() {
		defer cancel()
		token, _ := m.CF.Load()
		secrets := secretsIn(p.Root, token)
		say := func(s string) {
			ps.mu.Lock()
			job.add(redact(s, secrets))
			ps.mu.Unlock()
		}
		steps := []string{step}
		if step == "all" {
			steps = nil
			for _, st := range launchSteps {
				steps = append(steps, st.ID)
			}
		}
		for _, id := range steps {
			if step == "all" {
				if sv := m.stepViews(ctx, p, m.scanOne(ctx, p)); stepStatus(sv, id) == "done" {
					say("== " + id + ": already done")
					continue
				}
			}
			say("== " + id)
			opts := readLaunch(p.Root)
			cert := false
			if sc := m.lastScan(p); sc != nil {
				cert = anyValidCert(sc)
			}
			cmds, manual, err := m.stepCommands(p, id, opts, cert)
			if err != nil {
				fail(err.Error())
				return
			}
			if manual != "" && !sudoOK() {
				ps.mu.Lock()
				if job.Status == "running" {
					job.Status, job.Command, job.Ended = "needs-root", manual, time.Now().UTC()
				}
				ps.mu.Unlock()
				say("This step needs root (nginx and certbot) and the hive cannot sudo without a password. Run the command below in a terminal, then check again.")
				return
			}
			for _, c := range cmds {
				if err := runCmd(ctx, c, say); err != nil {
					fail(fmt.Sprintf("%s failed: %v", id, err))
					return
				}
			}
			if id == "release" {
				if msg := m.awaitAPI(ctx, p, say); msg != "" {
					fail(msg)
					return
				}
			}
		}
		if sc := m.scanOne(ctx, p); sc != nil {
			m.noteLaunched(p, *sc)
		}
		ps.mu.Lock()
		if job.Status == "running" {
			job.Status, job.Ended = "ok", time.Now().UTC()
		}
		ps.mu.Unlock()
	}()
	return job, nil
}

func stepStatus(sv []StepView, id string) string {
	for _, s := range sv {
		if s.ID == id {
			return s.Status
		}
	}
	return ""
}

func anyValidCert(sc *ProdScan) bool {
	for _, c := range sc.Certs {
		if c.Valid {
			return true
		}
	}
	return false
}

func runCmd(ctx context.Context, c stepCmd, say func(string)) error {
	cmd := exec.CommandContext(ctx, c.argv[0], c.argv[1:]...)
	cmd.Dir = c.dir
	cmd.Env = jobEnv(c.env...)
	killTree(cmd)
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	say("$ " + strings.Join(c.argv, " "))
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			say(clip(sc.Text(), 2000))
		}
		close(done)
	}()
	err := cmd.Wait()
	pw.Close()
	<-done
	if ctx.Err() != nil {
		return fmt.Errorf("stopped")
	}
	return err
}

func (m *Manager) cancelJob(p *Project) bool {
	p.prod.mu.Lock()
	defer p.prod.mu.Unlock()
	if j := p.prod.job; j != nil && j.Status == "running" {
		j.cancel()
		j.Status, j.Err, j.Ended = "cancelled", "stopped by you", time.Now().UTC()
		return true
	}
	return false
}

/* ---------- scans and the state of the steps ---------- */

func (m *Manager) scanEnvFor(ctx context.Context) *scanEnv {
	token, ip := m.CF.Load()
	return newScanEnv(ctx, token, ip)
}

func (m *Manager) lastScan(p *Project) *ProdScan {
	p.prod.mu.Lock()
	defer p.prod.mu.Unlock()
	return p.prod.scan
}

// scanOne scans a project and keeps the result.
func (m *Manager) scanOne(ctx context.Context, p *Project) *ProdScan {
	e := m.scanEnvFor(ctx)
	sc := scanProject(ctx, e, p.Name, p.Root)
	p.prod.mu.Lock()
	p.prod.scan = &sc
	p.prod.mu.Unlock()
	return &sc
}

// noteLaunched records that the project is live, so the monitor stops suggesting a launch.
func (m *Manager) noteLaunched(p *Project, sc ProdScan) {
	if sc.Summary != "running" || sc.Domain == "" {
		return
	}
	f := readLaunch(p.Root)
	if f.Launched && f.Domain == sc.Domain {
		return
	}
	f.Launched, f.Domain, f.At = true, sc.Domain, time.Now().UTC().Format(time.RFC3339)
	_ = writeLaunch(p.Root, f)
}

// stepViews reads each step's state off a scan.
func (m *Manager) stepViews(ctx context.Context, p *Project, sc *ProdScan) []StepView {
	token, _ := m.CF.Load()
	web := hasWeb(p.Root)
	missing := missingEnv(p.Root, web)
	opts := readLaunch(p.Root)
	var out []StepView
	for _, st := range launchSteps {
		v := StepView{ID: st.ID, Label: st.Label, Help: st.Help, Status: "todo", Root: st.ID == "cert"}
		if sc == nil {
			out = append(out, v)
			continue
		}
		online := 0
		for _, pr := range sc.Processes {
			if pr.Status == "online" && !pr.Other {
				online++
			}
		}
		apiUp := sc.APIPort == 0
		for _, l := range sc.Listening {
			apiUp = apiUp || l == sc.APIPort
		}
		releaseDone := sc.EnvFile == prodEnvFile && online > 0 && apiUp && sc.Release != ""
		switch st.ID {
		case "release":
			switch {
			case len(missing) > 0:
				v.Status, v.Detail = "blocked", "Fill in "+strings.Join(missing, ", ")
			case releaseDone:
				v.Status, v.Detail = "done", fmt.Sprintf("%d online, release %s", online, sc.Release)
			default:
				for _, pr := range sc.Processes {
					if pr.Other && pr.Status == "online" {
						v.Detail = "Another instance (" + pr.Name + ") is running; this builds a separate production one"
						break
					}
				}
			}
		case "dns":
			switch {
			case token == "":
				v.Status, v.Detail = "blocked", "Set the Cloudflare token"
			case sc.Domain == "":
				v.Status, v.Detail = "blocked", "Choose a domain"
			default:
				ok := len(sc.DNS) > 0
				for _, d := range sc.DNS {
					if d.Verdict != "here" && d.Verdict != "proxied" {
						ok = false
						v.Detail = d.Host + ": " + d.Detail
					}
				}
				if ok {
					v.Status, v.Detail = "done", "Records point at "+sc.ServerIP
				}
			}
		case "cert":
			ok, any := len(sc.Certs) > 0, false
			for _, c := range sc.Certs {
				any = true
				if !c.Valid {
					ok = false
					v.Detail = c.Host + ": " + firstNonEmpty(c.Err, "not valid")
				}
			}
			if ok && any && len(sc.Sites) > 0 {
				v.Status, v.Detail = "done", fmt.Sprintf("Valid for %s, %d days left", sc.Certs[0].Host, sc.Certs[0].DaysLeft)
			}
		case "finish":
			if !releaseDone {
				v.Status, v.Detail = "blocked", "Run Release first: nothing answers on the API port yet"
				break
			}
			proxied := true
			for _, d := range sc.DNS {
				if d.Verdict != "proxied" && opts.proxied() {
					proxied = false
				}
			}
			healthy := len(sc.Health) > 0
			for _, h := range sc.Health {
				if strings.HasPrefix(h.URL, "https://") && h.Code != 200 {
					healthy = false
				}
			}
			hasHTTPS := false
			for _, h := range sc.Health {
				hasHTTPS = hasHTTPS || strings.HasPrefix(h.URL, "https://")
			}
			if sc.Summary == "running" && proxied && healthy && hasHTTPS {
				v.Status, v.Detail = "done", "Answering on https"
			}
		}
		out = append(out, v)
	}
	return out
}

func portStr(n int) string { return strconv.Itoa(n) }

// awaitAPI waits for the API to listen after pm2 started it. pm2 reports success for a process that then crashes
// (a missing variable, a bad database URL), so the job would say "ok" over a 502. On failure it returns why.
var apiWait = 30 * time.Second

func (m *Manager) awaitAPI(ctx context.Context, p *Project, say func(string)) string {
	env := readProdEnv(p.Root, prodEnvFile)
	port, _ := strconv.Atoi(env["API_PORT"])
	if port == 0 {
		return ""
	}
	say(fmt.Sprintf("== waiting for the API on port %d", port))
	deadline := time.Now().Add(apiWait)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if listening(port) {
			say("the API is listening")
			return ""
		}
		time.Sleep(time.Second)
	}
	why := ""
	if procs, err := pm2List(ctx); err == nil {
		for _, pr := range procs {
			if strings.HasPrefix(pr.Name, env["PM2_NAME"]+"-") && strings.HasPrefix(pr.Cwd+"/", filepath.Clean(p.Root)+"/") && pr.Status != "online" {
				if l := lastLogLine(pr.ErrLog, pr.OutLog); l != "" {
					why = fmt.Sprintf(" %s is %s: %s", pr.Name, pr.Status, l)
				}
			}
		}
	}
	return fmt.Sprintf("the API did not start listening on port %d within %s.%s Fix it in the environment form and run Release again; the full output is in pm2 logs.", port, apiWait, why)
}
