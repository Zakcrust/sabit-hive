package main

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var errJobBusy = errors.New("a launch step is already running for this project")

// prodRoutes serves the Cloudflare settings (hive-wide) and the Production dialog (per project).
func (v *Server) prodRoutes(mux *http.ServeMux) {
	m := v.M
	bad := func(w http.ResponseWriter, msg string) { http.Error(w, msg, http.StatusBadRequest) }
	fail := func(w http.ResponseWriter, err error) {
		var in inputError
		switch {
		case errors.As(err, &in):
			bad(w, err.Error())
		case errors.Is(err, errJobBusy):
			http.Error(w, err.Error(), http.StatusConflict)
		default:
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}
	pj := func(h func(p *Project, w http.ResponseWriter, r *http.Request)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			p := m.Get(r.PathValue("p"))
			if p == nil {
				http.Error(w, "no such project", http.StatusNotFound)
				return
			}
			h(p, w, r)
		}
	}

	/* ---- Cloudflare, once for the whole hive ---- */

	cfState := func(ctx context.Context) cfView {
		token, ip := m.CF.Load()
		out := cfView{Configured: token != "", Hint: tokenHint(token), ServerIP: ip, Zones: []CFZone{}, File: m.CF.path}
		if d, err := serverIP(ctx, ip); err == nil {
			out.Detected = d
		}
		if token != "" {
			zones, err := newCF(token).Zones(ctx)
			if err != nil {
				out.Error = err.Error()
			} else if zones != nil {
				out.Zones = zones
			}
		}
		return out
	}
	mux.HandleFunc("GET /api/cloudflare", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		writeJSON(w, cfState(ctx))
	})
	mux.HandleFunc("POST /api/cloudflare", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Token    string `json:"token"`
			ServerIP string `json:"serverIP"`
		}
		if !decode(w, r, &in) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		defer cancel()
		token, ip := m.CF.Load()
		in.Token, in.ServerIP = strings.TrimSpace(in.Token), strings.TrimSpace(in.ServerIP)
		if in.ServerIP != "" && !validIPv4(in.ServerIP) {
			bad(w, "The server address must be an IPv4 address such as 203.0.113.10.")
			return
		}
		ip = in.ServerIP
		if in.Token != "" {
			if !cfTokenRe.MatchString(in.Token) {
				bad(w, "That does not look like a Cloudflare API token (20 to 200 letters, digits, - and _).")
				return
			}
			cf := newCF(in.Token)
			if err := cf.Verify(ctx); err != nil {
				bad(w, err.Error())
				return
			}
			zones, err := cf.Zones(ctx)
			if err != nil {
				bad(w, err.Error())
				return
			}
			if len(zones) == 0 {
				bad(w, "The token works but sees no zones. Give it Zone: Read and DNS: Edit on the zone that holds your domain.")
				return
			}
			token = in.Token
		} else if token == "" {
			bad(w, "Paste the token.")
			return
		}
		if err := m.CF.Save(token, ip); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, cfState(ctx))
	})
	mux.HandleFunc("POST /api/cloudflare/delete", func(w http.ResponseWriter, r *http.Request) {
		if err := m.CF.Clear(); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, cfView{Zones: []CFZone{}, File: m.CF.path})
	})

	/* ---- one project's production ---- */

	type prodView struct {
		Info      LaunchInfo `json:"info"`
		Web       bool       `json:"web"`
		EnvFile   string     `json:"envFile"`
		Env       []EnvVar   `json:"env"`
		Missing   []string   `json:"missing"`
		Domain    string     `json:"domain"`
		APIDomain string     `json:"apiDomain"`
		Proxied   bool       `json:"proxied"`
		Steps     []StepView `json:"steps"`
		Scan      *ProdScan  `json:"scan,omitempty"`
		Job       *JobView   `json:"job,omitempty"`
		Sudo      bool       `json:"sudo"`
		CF        bool       `json:"cf"`
		SharedDB  string     `json:"sharedDB,omitempty"` // the name a created production database would have
	}
	view := func(ctx context.Context, p *Project) prodView {
		web := hasWeb(p.Root)
		env := readEnvMap(filepath.Join(p.Root, prodEnvFile))
		dom := strings.TrimPrefix(env["ORIGIN"], "https://")
		items, _ := loadItems(p.Root)
		token, _ := m.CF.Load()
		sc := m.lastScan(p)
		pv := prodView{
			Info: launchInfo(p.Root, items, loadGoals(p.Root)), Web: web, EnvFile: prodEnvFile,
			Env: buildEnvVars(p.Root, web, m.suggestEnv(p, web)), Missing: missingEnv(p.Root, web),
			Domain: strings.SplitN(dom, "/", 2)[0], APIDomain: env["API_DOMAIN"], Proxied: readLaunch(p.Root).proxied(),
			Steps: m.stepViews(ctx, p, sc), Scan: sc, Job: p.prod.view(0), CF: token != "",
		}
		if n, err := prodDBName(p); err == nil && env["DATABASE_URL"] == "" {
			pv.SharedDB = n
		}
		if pv.Missing == nil {
			pv.Missing = []string{}
		}
		return pv
	}
	mux.HandleFunc("GET /api/projects/{p}/prod", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		pv := view(r.Context(), p)
		pv.Sudo = sudoOK()
		writeJSON(w, pv)
	}))
	// Scanning reads pm2, nginx, certificates, DNS and health. It changes nothing.
	mux.HandleFunc("GET /api/projects/{p}/prod/scan", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		sc := m.scanOne(ctx, p)
		m.noteLaunched(p, *sc)
		writeJSON(w, map[string]any{"scan": sc, "steps": m.stepViews(ctx, p, sc)})
	}))
	mux.HandleFunc("GET /api/prod/scan", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		e := m.scanEnvFor(ctx)
		projects := m.list()
		out := make([]ProdScan, len(projects))
		var wg sync.WaitGroup
		for i, p := range projects {
			wg.Add(1)
			go func(i int, p *Project) {
				defer wg.Done()
				out[i] = scanProject(ctx, e, p.Name, p.Root)
			}(i, p)
		}
		wg.Wait()
		writeJSON(w, map[string]any{"projects": out, "serverIP": e.serverIP, "cf": e.cfErr})
	})
	mux.HandleFunc("POST /api/projects/{p}/prod/env", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		var in struct {
			Values   map[string]string `json:"values"`
			CreateDB bool              `json:"createDB"`
		}
		if !decode(w, r, &in) {
			return
		}
		web := hasWeb(p.Root)
		set := map[string]string{}
		for k, val := range in.Values {
			val = strings.TrimSpace(val)
			if secretEnvRe.MatchString(k) && val == "" {
				continue // an empty secret field means "keep it"
			}
			set[k] = val
		}
		if val, ok := set["API_PORT"]; ok {
			if n, err := strconv.Atoi(val); err != nil || n < 1024 || n > 65535 {
				bad(w, "API_PORT must be a port from 1024 to 65535.")
				return
			}
		}
		if val, ok := set["WEB_PORT"]; ok && web {
			if n, err := strconv.Atoi(val); err != nil || n < 1024 || n > 65535 {
				bad(w, "WEB_PORT must be a port from 1024 to 65535.")
				return
			}
		}
		if val, ok := set["ORIGIN"]; ok && val != "" {
			h := strings.TrimPrefix(val, "https://")
			if h == val || !hostRe.MatchString(h) {
				bad(w, "ORIGIN must be https://<hostname>, for example https://app.example.com.")
				return
			}
		}
		if val, ok := set["CERTBOT_EMAIL"]; ok && val != "" && !strings.Contains(val, "@") {
			bad(w, "CERTBOT_EMAIL must be an email address.")
			return
		}
		if val, ok := set["API_PORT"]; ok && web {
			if _, given := in.Values["API_INTERNAL_URL"]; !given {
				set["API_INTERNAL_URL"] = "http://127.0.0.1:" + val
			}
		}
		// No DATABASE_URL yet: make the project's production database in the shared Postgres, as the other apps have.
		if in.CreateDB && set["DATABASE_URL"] == "" && readEnvMap(filepath.Join(p.Root, prodEnvFile))["DATABASE_URL"] == "" {
			ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
			defer cancel()
			url, err := m.createProdDB(ctx, p)
			if err != nil {
				fail(w, err)
				return
			}
			set["DATABASE_URL"] = url
		}
		if err := writeProdEnv(p.Root, set); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, view(r.Context(), p))
	}))
	// The domain and the proxy choice. Saving writes ORIGIN and API_DOMAIN and returns what launching would change in DNS.
	mux.HandleFunc("POST /api/projects/{p}/prod/domain", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		var in struct {
			Domain    string `json:"domain"`
			APIDomain string `json:"apiDomain"`
			Proxied   bool   `json:"proxied"`
		}
		if !decode(w, r, &in) {
			return
		}
		in.Domain, in.APIDomain = strings.ToLower(strings.TrimSpace(in.Domain)), strings.ToLower(strings.TrimSpace(in.APIDomain))
		if !hostRe.MatchString(in.Domain) {
			bad(w, "Write the domain as a hostname such as app.example.com.")
			return
		}
		if in.APIDomain != "" && (!hostRe.MatchString(in.APIDomain) || in.APIDomain == in.Domain) {
			bad(w, "The API domain must be a different hostname, or empty.")
			return
		}
		for _, other := range m.list() {
			if other.Name == p.Name {
				continue
			}
			if o := readEnvMap(filepath.Join(other.Root, prodEnvFile)); o["ORIGIN"] == "https://"+in.Domain {
				bad(w, in.Domain+" is already the domain of project "+other.Name+".")
				return
			}
		}
		token, ipo := m.CF.Load()
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		defer cancel()
		hosts := []string{in.Domain}
		if in.APIDomain != "" {
			hosts = append(hosts, in.APIDomain)
		}
		plan := planDNS(ctx, token, ipo, hosts, in.Proxied)
		if plan.Error == "" {
			for _, row := range plan.Rows {
				if row.Action == "conflict" {
					plan.Error = row.Host + ": " + row.Note
				}
			}
		}
		if token != "" && plan.Error != "" && strings.HasPrefix(plan.Error, "No Cloudflare zone") {
			bad(w, plan.Error)
			return
		}
		if err := writeProdEnv(p.Root, map[string]string{"ORIGIN": "https://" + in.Domain, "API_DOMAIN": in.APIDomain}); err != nil {
			fail(w, err)
			return
		}
		f := readLaunch(p.Root)
		f.Proxied = &in.Proxied
		_ = writeLaunch(p.Root, f)
		writeJSON(w, map[string]any{"plan": plan, "view": view(ctx, p)})
	}))
	mux.HandleFunc("POST /api/projects/{p}/prod/run", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		var in struct {
			Step    string `json:"step"`
			Confirm string `json:"confirm"`
		}
		if !decode(w, r, &in) {
			return
		}
		env := readEnvMap(filepath.Join(p.Root, prodEnvFile))
		dom := strings.TrimPrefix(env["ORIGIN"], "https://")
		if dom == "" || strings.TrimSpace(in.Confirm) != dom {
			bad(w, "Type the domain ("+dom+") to confirm. Running a step changes the public site.")
			return
		}
		if miss := missingEnv(p.Root, hasWeb(p.Root)); len(miss) > 0 {
			bad(w, "Fill in "+strings.Join(miss, ", ")+" first.")
			return
		}
		if t, _ := m.CF.Load(); t == "" && (in.Step == "dns" || in.Step == "all") {
			bad(w, "Set the Cloudflare token first.")
			return
		}
		if in.Step == "finish" {
			if n, _ := strconv.Atoi(env["API_PORT"]); n > 0 && !listening(n) {
				bad(w, "Run Release first: nothing answers on the API port "+env["API_PORT"]+" yet, so the site would return 502.")
				return
			}
		}
		if in.Step != "all" {
			if _, _, err := m.stepCommands(p, in.Step, readLaunch(p.Root), false); err != nil {
				fail(w, err)
				return
			}
		}
		if _, err := m.runStep(p, in.Step); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, p.prod.view(0))
	}))
	mux.HandleFunc("GET /api/projects/{p}/prod/job", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		since, _ := strconv.Atoi(r.URL.Query().Get("since"))
		jv := p.prod.view(since)
		if jv == nil {
			writeJSON(w, map[string]any{"job": nil})
			return
		}
		writeJSON(w, map[string]any{"job": jv})
	}))
	mux.HandleFunc("POST /api/projects/{p}/prod/cancel", pj(func(p *Project, w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]bool{"cancelled": m.cancelJob(p)})
	}))
}
