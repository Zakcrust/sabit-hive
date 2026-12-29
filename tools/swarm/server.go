package main

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed web
var webFS embed.FS

//go:embed vendor/diagram.html vendor/mermaid.min.js vendor/docxview.html vendor/docx-preview.min.js vendor/jszip.min.js
var vendorFS embed.FS

type Server struct {
	M        *Manager
	Subs     *SubStore    // the email list
	Email    *EmailConfig // the SMTP settings, nil when email is not set up
	Token    string
	Loopback bool
	NoRun    bool
}

type AgentState struct {
	Name   string `json:"name"`
	Status string `json:"status"` // running | idle
	Item   string `json:"item,omitempty"`
	Run    string `json:"run,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Since  string `json:"since,omitempty"`
	Last   string `json:"last,omitempty"`
}

type Decision struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	By         string `json:"by"`
	Date       string `json:"date"`
	Assumption bool   `json:"assumption"`
	Path       string `json:"path"`
}

type Goal struct {
	File   string `json:"file"`
	Status string `json:"status"`
	Mode   string `json:"mode"`
}

type State struct {
	Autonomy    string       `json:"autonomy"`
	Parallel    int          `json:"parallel"`
	Paused      bool         `json:"paused"`
	PauseReason string       `json:"pauseReason"`
	Monitor     bool         `json:"monitorOnly"`
	Credits     float64      `json:"credits"`
	MaxCredits  float64      `json:"maxCredits"`
	DayCredits  float64      `json:"dayCredits"`
	MaxPerDay   float64      `json:"maxCreditsPerDay"`
	LastSeq     int64        `json:"lastSeq"`
	Agents      []AgentState `json:"agents"`
	Items       []Item       `json:"items"`
	Runs        []RunInfo    `json:"runs"`
	Decisions   []Decision   `json:"decisions"`
	Goals       []Goal       `json:"goals"`
	Problems    []Problem    `json:"problems"`
	Preset      *Preset      `json:"preset"`
	Efficiency  Efficiency   `json:"efficiency"`
	Launch      LaunchInfo   `json:"launch"`
}

func (v *Server) state(s *Sched) State {
	items, _ := loadItems(s.Root)
	s.mu.Lock()
	st := State{Autonomy: s.Cfg.Autonomy, Parallel: s.Cfg.Parallel, Paused: s.paused, PauseReason: s.pauseReason,
		Monitor: v.NoRun, Credits: s.credits, MaxCredits: s.Cfg.MaxCredits, Items: items,
		DayCredits: s.dayCredits, MaxPerDay: s.Cfg.MaxCreditsPerDay}
	byAgent := map[string]*RunInfo{}
	for _, r := range s.running {
		byAgent[r.Agent] = r
	}
	runs := append([]RunInfo{}, s.history...)
	for _, r := range s.running {
		runs = append(runs, *r)
	}
	var names []string
	for n := range s.Roles {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		a := AgentState{Name: n, Status: "idle"}
		if r := byAgent[n]; r != nil {
			a = AgentState{Name: n, Status: "running", Item: r.Item, Run: r.ID, Mode: r.Mode, Since: r.Start.Format(time.RFC3339), Last: r.Last}
		}
		st.Agents = append(st.Agents, a)
	}
	s.mu.Unlock()
	sort.Slice(runs, func(i, j int) bool { return runs[i].Start.After(runs[j].Start) })
	if len(runs) > 60 {
		runs = runs[:60]
	}
	st.Runs = append([]RunInfo{}, runs...)
	st.LastSeq = s.Hub.LastSeq()
	st.Efficiency = efficiency(s.Hub.Since(0, 0))
	if st.Items == nil {
		st.Items = []Item{}
	}
	for i := range st.Items {
		if st.Items[i].Handoffs == nil {
			st.Items[i].Handoffs = []Row{}
		}
		if st.Items[i].Questions == nil {
			st.Items[i].Questions = []Row{}
		}
	}
	st.Problems = append([]Problem{}, s.P.loadProblems(s.Root)...)
	st.Preset = s.P
	s.mu.Lock()
	for i := range st.Problems {
		st.Problems[i].Repairs = s.attempts["repair:"+st.Problems[i].Path]
	}
	s.mu.Unlock()
	st.Decisions = append([]Decision{}, loadDecisions(s.Root)...)
	st.Goals = append([]Goal{}, loadGoals(s.Root)...)
	st.Launch = launchInfo(s.Root, st.Items, st.Goals)
	for i := range st.Goals {
		if s.P.pipeline(st.Goals[i].Mode) == nil {
			st.Goals[i].Mode = s.P.DefaultPipeline
		}
	}
	return st
}

func loadDecisions(root string) []Decision {
	m, _ := filepath.Glob(filepath.Join(root, "docs", "decisions", "DEC-*.md"))
	sort.Strings(m)
	var out []Decision
	for _, p := range m {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		fm := frontMatter(string(b))
		rel, _ := filepath.Rel(root, p)
		out = append(out, Decision{ID: fm["id"], Title: fm["title"], By: fm["by"], Date: fm["date"],
			Assumption: strings.EqualFold(fm["assumption"], "true"), Path: rel})
	}
	return out
}

func loadGoals(root string) []Goal {
	m, _ := filepath.Glob(filepath.Join(root, "docs", "backlog", "goals", "GOAL-*.md"))
	sort.Strings(m)
	var out []Goal
	for _, p := range m {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		fm := frontMatter(string(b))
		out = append(out, Goal{File: filepath.Base(p), Status: fm["status"], Mode: fm["mode"]})
	}
	return out
}

func isLoopbackHost(h string) bool {
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.Trim(h, "[]")
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func (v *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFS, "web")
	mux.Handle("/", http.FileServer(http.FS(sub)))

	mux.HandleFunc("GET /api/projects", func(w http.ResponseWriter, r *http.Request) {
		_, err := os.Stat(v.M.Dir)
		kind := v.M.GetRunnerKind()
		activeSt := v.M.CLIStatusFor(kind)
		kiroSt, agySt := KiroStatus{OK: true}, AgyStatus{OK: true}
		switch kind {
		case "kiro":
			kiroSt = activeSt
		case "agy":
			agySt = activeSt
		}
		writeJSON(w, map[string]any{
			"dir": v.M.Dir, "dirExists": err == nil, "monitorOnly": v.NoRun,
			"runner": kind, "runners": supportedRunners(), "cli": activeSt,
			"kiro": kiroSt, "agy": agySt, "projects": v.M.Info(),
		})
	})
	mux.HandleFunc("POST /api/runner", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Runner string }
		if !decode(w, r, &in) {
			return
		}
		if err := v.M.SetRunnerKind(in.Runner); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		kind := v.M.GetRunnerKind()
		writeJSON(w, map[string]any{"ok": true, "runner": kind, "cli": v.M.CLIStatusFor(kind)})
	})
	mux.HandleFunc("GET /api/presets", func(w http.ResponseWriter, r *http.Request) {
		list, _ := listPresets(v.M.Hive)
		if list == nil {
			list = []*Preset{}
		}
		writeJSON(w, map[string]any{"default": defaultPresetName, "presets": list})
	})
	mux.HandleFunc("POST /api/projects", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name, Preset string }
		if !decode(w, r, &in) {
			return
		}
		p, err := v.M.CreateWith(strings.TrimSpace(in.Name), strings.TrimSpace(in.Preset))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]string{"name": p.Name})
	})

	pj := func(h func(p *Project, w http.ResponseWriter, r *http.Request)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			p := v.M.Get(r.PathValue("p"))
			if p == nil {
				http.Error(w, "no such project", http.StatusNotFound)
				return
			}
			h(p, w, r)
		}
	}
	v.gitRoutes(mux, pj)
	mux.HandleFunc("GET /api/projects/{p}/state", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		writeJSON(w, v.state(p.S))
	}))
	mux.HandleFunc("GET /api/projects/{p}/events", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 5000 {
			limit = 1000
		}
		writeJSON(w, p.S.Hub.Since(since, limit))
	}))
	mux.HandleFunc("GET /diagram", serveDiagram)
	mux.HandleFunc("GET /docxview", serveDocxView)
	mux.HandleFunc("GET /api/projects/{p}/docs", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		writeJSON(w, listDocs(p.Root))
	}))
	mux.HandleFunc("GET /api/projects/{p}/docs/file", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		serveDoc(p.Root, w, r)
	}))
	mux.HandleFunc("GET /api/projects/{p}/runs/{id}", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		writeJSON(w, p.S.Hub.Run(r.PathValue("id")))
	}))
	mux.HandleFunc("GET /api/projects/{p}/stream", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		v.sse(p.S, w, r)
	}))
	mux.HandleFunc("POST /api/projects/{p}/delete", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		var in struct{ Mode, Confirm string }
		if !decode(w, r, &in) {
			return
		}
		if err := v.M.Delete(p.Name, in.Mode, in.Confirm); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if v.Subs != nil && in.Mode == "purge" {
			go v.Subs.ForgetProject(p.Name) // a purged project is gone; a removed one can come back with its choices
		}
		writeJSON(w, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/projects/{p}/pause", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		p.S.Pause("paused from the web interface")
		writeJSON(w, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/projects/{p}/resume", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		p.S.Resume()
		writeJSON(w, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/projects/{p}/setup", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		if err := v.M.RunSetup(p); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	}))
	v.uploadRoutes(mux, pj)
	v.notifyRoutes(mux)
	v.prodRoutes(mux)
	v.browserRoutes(mux)
	v.outputRoutes(mux, pj)
	mux.HandleFunc("POST /api/projects/{p}/goals", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		var in struct{ Text, Mode string }
		if !decode(w, r, &in) {
			return
		}
		name, err := p.S.AddGoalMode(in.Text, in.Mode)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]string{"file": name})
	}))
	mux.HandleFunc("POST /api/projects/{p}/goals/{file}/retry", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		if err := p.S.RetryGoal(r.PathValue("file")); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/projects/{p}/escalations/{id}/answer", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		var in struct{ Text string }
		if !decode(w, r, &in) {
			return
		}
		if strings.TrimSpace(in.Text) == "" {
			http.Error(w, "answer is empty", http.StatusBadRequest)
			return
		}
		if err := p.S.Answer(r.PathValue("id"), in.Text); err != nil {
			code := http.StatusBadRequest
			if err == ErrBusy {
				code = http.StatusConflict
			}
			http.Error(w, err.Error(), code)
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	}))
	return v.guard(mux)
}

// guard enforces: Host check against DNS rebinding on loopback binds, a token
// when configured, and a custom header on every write (blocks cross-site forms).
func (v *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if v.Loopback && !isLoopbackHost(r.Host) {
			http.Error(w, "bad host", http.StatusForbidden)
			return
		}
		if v.Token != "" {
			if t := r.URL.Query().Get("token"); t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(v.Token)) == 1 {
				http.SetCookie(w, &http.Cookie{Name: "swarm_token", Value: t, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
				http.Redirect(w, r, r.URL.Path, http.StatusSeeOther)
				return
			}
			c, err := r.Cookie("swarm_token")
			if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(v.Token)) != 1 {
				http.Error(w, "token required: open /?token=...", http.StatusUnauthorized)
				return
			}
		}
		if r.Method == http.MethodPost {
			if r.Header.Get("X-Swarm") != "1" {
				http.Error(w, "missing X-Swarm header", http.StatusForbidden)
				return
			}
			if v.NoRun {
				http.Error(w, "monitor-only mode", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func (v *Server) sse(s *Sched, w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Connection", "keep-alive")
	since, _ := strconv.ParseInt(firstNonEmpty(r.Header.Get("Last-Event-ID"), r.URL.Query().Get("since")), 10, 64)
	ch, cancel := s.Hub.Subscribe()
	defer cancel()
	send := func(e Event) bool {
		b, _ := json.Marshal(e)
		_, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", e.Seq, b)
		fl.Flush()
		return err == nil
	}
	last := since
	for _, e := range s.Hub.Since(since, 2000) {
		if !send(e) {
			return
		}
		last = e.Seq
	}
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case e := <-ch:
			if e.Seq <= last {
				continue
			}
			if !send(e) {
				return
			}
			last = e.Seq
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
