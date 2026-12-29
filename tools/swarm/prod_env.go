package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The production environment file of a project (.env.prod). The monitor fills it in from a form: the variable
// names and hints come from the project's .env.prod.example, so a project that adds a variable gets a field for
// it. Secret values are written but never read back to the browser.

const prodEnvFile = ".env.prod"

var (
	envNameRe   = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	secretEnvRe = regexp.MustCompile(`(?i)(PASSWORD|SECRET|TOKEN|PRIVATE|DATABASE_URL|API_KEY|_KEY$|^KEY$)`)
	hostRe      = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)
	safeValueRe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]*$`)
)

// requiredEnv are the variables the launch cannot go on without.
func requiredEnv(web bool) []string {
	r := []string{"DATABASE_URL", "PM2_NAME", "API_PORT", "ORIGIN", "CERTBOT_EMAIL"}
	if web {
		r = append(r, "WEB_PORT", "API_INTERNAL_URL")
	}
	return r
}

type EnvVar struct {
	Name      string `json:"name"`
	Value     string `json:"value"` // empty for a secret
	Secret    bool   `json:"secret"`
	Set       bool   `json:"set"` // the file has a non-empty value
	Suggested bool   `json:"suggested,omitempty"`
	Required  bool   `json:"required"`
	Hint      string `json:"hint,omitempty"`
}

type exampleVar struct{ Name, Default, Hint string }

// devOnlyEnv are the variables of .env.example that belong to development or to the hive, not to the app.
var devOnlyEnv = regexp.MustCompile(`^(PORT|APP_ENV|POSTGRES_.*|SHARED_DB.*|HIVE_.*|SWARM_.*|TELEGRAM_.*|PW_.*|VITE_.*)$`)

// coreEnv are the variables the launch reads. A project made before they were in .env.prod.example still gets a
// field for each, in the order they matter.
var coreEnv = []exampleVar{
	{"APP_ENV", "prod", "Always prod; UAT also runs as prod."},
	{"DATABASE_URL", "", "The production database. Percent-encode special characters in the password; use sslmode=require for a remote database."},
	{"PM2_NAME", "", "Name prefix of the pm2 processes. Unique per app on this server."},
	{"API_PORT", "", "Port of the API on this server. Pick one nothing else uses."},
	{"WEB_PORT", "", "Port of the web server on this server."},
	{"WEB_BIND", "127.0.0.1", "Address the web server listens on."},
	{"API_INTERNAL_URL", "", "How the web server reaches the API, http://127.0.0.1:<API_PORT>."},
	{"PUBLIC_API_BASE_URL", "", "Leave empty: the site serves /v1/ on its own domain."},
	{"CERTBOT_EMAIL", "", "Let's Encrypt sends certificate expiry warnings here."},
	{"MAX_BODY", "10m", "Largest request nginx accepts, for example 10m. An app that takes uploads needs more than its largest file."},
	{"PROXY_TIMEOUT", "60s", "How long nginx waits for the API to answer or take a request, for example 60s. Raise it for large uploads."},
}

// parseExample reads NAME=default lines with the comment block above each as its hint.
func parseExample(text string) []exampleVar {
	var out []exampleVar
	var hint []string
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case t == "":
			hint = nil
		case strings.HasPrefix(t, "#"):
			hint = append(hint, strings.TrimSpace(strings.TrimPrefix(t, "#")))
		default:
			k, v, ok := strings.Cut(t, "=")
			if ok && envNameRe.MatchString(k) {
				out = append(out, exampleVar{Name: k, Default: unquoteEnv(v), Hint: clip(strings.Join(hint, " "), 260)})
			}
			hint = nil
		}
	}
	return out
}

func unquoteEnv(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 {
		if v[0] == '\'' && v[len(v)-1] == '\'' {
			return strings.ReplaceAll(v[1:len(v)-1], `'\''`, `'`)
		}
		if v[0] == '"' && v[len(v)-1] == '"' {
			return v[1 : len(v)-1]
		}
	}
	return v
}

// quoteEnv writes a value so `. file` in bash reads it back unchanged (scripts/prod-run.sh sources the file).
func quoteEnv(v string) string {
	if safeValueRe.MatchString(v) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// placeholderEnv are the variables whose value in .env.prod.example is a stand-in that must be replaced:
// another app on the server may already use port 8080, and every app needs its own pm2 name. A file seeded from the
// example keeps them, so a value equal to the example's is treated as not set.
var placeholderEnv = map[string]bool{"PM2_NAME": true, "API_PORT": true, "WEB_PORT": true, "API_INTERNAL_URL": true}

// readProdEnv reads an env file of a project without the example's placeholders.
func readProdEnv(root, file string) map[string]string {
	have := readEnvMap(filepath.Join(root, file))
	ex, _ := os.ReadFile(filepath.Join(root, ".env.prod.example"))
	for _, v := range parseExample(string(ex)) {
		if placeholderEnv[v.Name] && have[v.Name] == v.Default {
			delete(have, v.Name)
		}
	}
	return have
}

func readEnvMap(path string) map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, l := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if k, v, ok := strings.Cut(t, "="); ok && envNameRe.MatchString(k) {
			out[k] = unquoteEnv(v)
		}
	}
	return out
}

// buildEnvVars merges the example, the current file and the suggestions into the form's rows.
func buildEnvVars(root string, web bool, suggest map[string]string) []EnvVar {
	ex, _ := os.ReadFile(filepath.Join(root, ".env.prod.example"))
	have := readProdEnv(root, prodEnvFile)
	vars := parseExample(string(ex))
	known := map[string]bool{}
	for _, v := range vars {
		known[v.Name] = true
	}
	for _, c := range coreEnv {
		if !known[c.Name] {
			vars, known[c.Name] = append(vars, c), true
		}
	}
	// A variable the app reads in development but nobody added to .env.prod.example (MEDIA_DIR of a project that
	// stores uploads) would only show up as a crash after release. List it, and let the person decide.
	devEx, _ := os.ReadFile(filepath.Join(root, ".env.example"))
	for _, d := range parseExample(string(devEx)) {
		if !known[d.Name] && !devOnlyEnv.MatchString(d.Name) {
			d.Hint = "In .env.example but not in .env.prod.example. Set it if the app needs it in production. " + d.Hint
			vars, known[d.Name] = append(vars, exampleVar{d.Name, "", strings.TrimSpace(d.Hint)}), true
		}
	}
	var extra []string
	for k := range have {
		if !known[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		vars = append(vars, exampleVar{Name: k})
	}
	req := map[string]bool{}
	for _, n := range requiredEnv(web) {
		req[n] = true
	}
	var out []EnvVar
	for _, v := range vars {
		// Variables only the web server needs are hidden for a project without one.
		if !web && (v.Name == "WEB_PORT" || v.Name == "WEB_BIND" || v.Name == "API_INTERNAL_URL" || v.Name == "PUBLIC_API_BASE_URL") {
			continue
		}
		e := EnvVar{Name: v.Name, Secret: secretEnvRe.MatchString(v.Name), Required: req[v.Name], Hint: v.Hint}
		cur, inFile := have[v.Name]
		val := cur
		if !inFile || cur == "" {
			if s, ok := suggest[v.Name]; ok && s != "" {
				val, e.Suggested = s, true
			} else if !inFile {
				val = v.Default
			}
		}
		e.Set = val != "" && !e.Suggested
		if !e.Secret {
			e.Value = val
		}
		out = append(out, e)
	}
	return out
}

// writeEnv sets the given variables in .env.prod, keeping every other line. A new file starts from the example.
func writeProdEnv(root string, set map[string]string) error {
	for k, v := range set {
		if !envNameRe.MatchString(k) {
			return inputError(fmt.Sprintf("%q is not a variable name", k))
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return inputError(k + " must be one line")
		}
	}
	path := filepath.Join(root, prodEnvFile)
	b, err := os.ReadFile(path)
	if err != nil {
		b, _ = os.ReadFile(filepath.Join(root, ".env.prod.example"))
		// A new file starts from the example without its stand-in values (see placeholderEnv).
		var seeded []string
		for _, l := range strings.Split(string(b), "\n") {
			if k, _, ok := strings.Cut(l, "="); ok && placeholderEnv[strings.TrimSpace(k)] && !strings.HasPrefix(strings.TrimSpace(l), "#") {
				l = strings.TrimSpace(k) + "="
			}
			seeded = append(seeded, l)
		}
		b = []byte(strings.Join(seeded, "\n"))
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(b) == 0 {
		lines = nil
	}
	done := map[string]bool{}
	for i, l := range lines {
		k, _, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok || strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		if v, want := set[k]; want && !done[k] {
			lines[i] = k + "=" + quoteEnv(v)
			done[k] = true
		}
	}
	var names []string
	for k := range set {
		if !done[k] {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	for _, k := range names {
		lines = append(lines, k+"="+quoteEnv(set[k]))
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// missingEnv names the required variables that have no value.
func missingEnv(root string, web bool) []string {
	have := readProdEnv(root, prodEnvFile)
	var out []string
	for _, n := range requiredEnv(web) {
		if have[n] == "" {
			out = append(out, n)
		}
	}
	// The example's ORIGIN is http://localhost:3000: that is not a public domain.
	if h, ok := strings.CutPrefix(have["ORIGIN"], "https://"); have["ORIGIN"] != "" && (!ok || !hostRe.MatchString(h)) {
		out = append(out, "ORIGIN")
	}
	return out
}

/* ---------- ports ---------- */

var portListening = func(port int) bool {
	l, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return true
	}
	l.Close()
	return false
}

// reservedPorts are the ports every project of the hive uses or has written in an env file.
func (m *Manager) reservedPorts() map[int]bool {
	used := map[int]bool{}
	for _, p := range m.list() {
		used[p.Meta.APIPort], used[p.Meta.WebPort] = true, true
		for _, f := range []string{".env", ".env.uat", ".env.prod"} {
			env := readEnvMap(filepath.Join(p.Root, f))
			for _, k := range []string{"API_PORT", "WEB_PORT", "PORT"} {
				if n, err := strconv.Atoi(env[k]); err == nil {
					used[n] = true
				}
			}
		}
	}
	return used
}

// freePorts returns an API and a web port that nothing listens on and no project has reserved. They follow the
// hive's own pattern: the web port is the API port minus 2900 (8111 and 5211).
func freePorts(reserved map[int]bool) (api, web int) {
	for n := 0; n < 400; n++ {
		a, w := 8100+n, 5200+n
		if !reserved[a] && !reserved[w] && !portListening(a) && !portListening(w) {
			return a, w
		}
	}
	return 0, 0
}

// suggestEnv are the values the form offers for a project that has no .env.prod yet.
func (m *Manager) suggestEnv(p *Project, web bool) map[string]string {
	s := map[string]string{"APP_ENV": "prod", "PM2_NAME": p.Name + "-prod"}
	have := readProdEnv(p.Root, prodEnvFile)
	api, wb := 0, 0
	if n, err := strconv.Atoi(have["API_PORT"]); err == nil {
		api = n
	}
	if n, err := strconv.Atoi(have["WEB_PORT"]); err == nil {
		wb = n
	}
	if api == 0 || (web && wb == 0) {
		fa, fw := freePorts(m.reservedPorts())
		if api == 0 {
			api = fa
		}
		if wb == 0 {
			wb = fw
		}
	}
	if api > 0 {
		s["API_PORT"] = strconv.Itoa(api)
		s["API_INTERNAL_URL"] = "http://127.0.0.1:" + strconv.Itoa(api)
	}
	if wb > 0 && web {
		s["WEB_PORT"] = strconv.Itoa(wb)
	}
	if web {
		s["WEB_BIND"] = "127.0.0.1"
	}
	if e := m.certbotEmail(p); e != "" {
		s["CERTBOT_EMAIL"] = e
	}
	return s
}

/* ---------- the production database ---------- */

// The apps already in production (guard, gather) each have a role and a database named <db>_prod in the hive's
// shared Postgres, next to the development one. The Production view does the same, so DATABASE_URL does not have
// to be typed: the hive creates the role with a random password and writes the URL into .env.prod. The URL never
// goes to the browser.

func prodDBName(p *Project) (string, error) {
	name := p.Meta.DB + "_prod"
	if !dbIdent.MatchString(p.Meta.DB) || len(name) > 60 {
		return "", inputError("this project's database name cannot be used for a production database")
	}
	return name, nil
}

// createProdDB creates (or re-keys) the project's production role and database and returns the URL.
func (m *Manager) createProdDB(ctx context.Context, p *Project) (string, error) {
	name, err := prodDBName(p)
	if err != nil {
		return "", err
	}
	port, err := ensurePgEnv(m.PGDir)
	if err != nil {
		return "", err
	}
	pw := randHex(16)
	if err := m.ProdDB(ctx, name, pw); err != nil {
		return "", fmt.Errorf("could not create the database %s in the shared Postgres: %v", name, err)
	}
	return fmt.Sprintf("postgres://%s:%s@localhost:%d/%s?sslmode=disable", name, pw, port, name), nil
}

// defaultProdDB runs the SQL inside the shared Postgres container. name is checked against dbIdent and pw is hex,
// so both are safe to put in the text; nothing secret goes on a command line.
func defaultProdDB(ctx context.Context, name, pw string) error {
	if !dbIdent.MatchString(name) || !regexp.MustCompile(`^[0-9a-f]{16,64}$`).MatchString(pw) {
		return fmt.Errorf("unexpected database name or password")
	}
	sql := fmt.Sprintf(`SELECT format('CREATE ROLE %%I LOGIN PASSWORD %%L', '%[1]s', '%[2]s') WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '%[1]s') \gexec
SELECT format('ALTER ROLE %%I PASSWORD %%L', '%[1]s', '%[2]s') \gexec
SELECT format('CREATE DATABASE %%I OWNER %%I', '%[1]s', '%[1]s') WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = '%[1]s') \gexec
SELECT format('REVOKE CONNECT ON DATABASE %%I FROM PUBLIC', '%[1]s') \gexec
`, name, pw)
	_, err := dockerPsql(sharedPgContainer)(ctx, "postgres", sql, nil)
	return err
}

// certbotEmail suggests an address for Let's Encrypt: the one another project of this hive already uses, else the
// first address that gets the hive's notification emails.
func (m *Manager) certbotEmail(p *Project) string {
	for _, o := range m.list() {
		if o.Name != p.Name {
			if e := readEnvMap(filepath.Join(o.Root, prodEnvFile))["CERTBOT_EMAIL"]; e != "" {
				return e
			}
		}
	}
	if m.Subs != nil {
		for _, s := range m.Subs.List() {
			if s.Enabled {
				return s.Email
			}
		}
	}
	return ""
}
