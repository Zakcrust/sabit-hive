package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func sh(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func gitFixture(t *testing.T) *repoGit {
	t.Helper()
	d := t.TempDir()
	sh(t, d, "init", "-q")
	sh(t, d, "symbolic-ref", "HEAD", "refs/heads/main")
	os.WriteFile(filepath.Join(d, "a.txt"), []byte("one\n"), 0o644)
	os.MkdirAll(filepath.Join(d, "sub"), 0o755)
	os.WriteFile(filepath.Join(d, "sub", "b.txt"), []byte("bee\n"), 0o644)
	sh(t, d, "add", ".")
	sh(t, d, "commit", "-q", "-m", "first")
	os.WriteFile(filepath.Join(d, "a.txt"), []byte("one\ntwo\n"), 0o644)
	sh(t, d, "commit", "-q", "-am", "second")
	return &repoGit{d}
}

func TestGitStatusCountsAndOrigin(t *testing.T) {
	g := gitFixture(t)
	st, _ := g.status()
	if !st.Repo || st.Branch != "main" || !st.Clean || st.Last == nil || st.Last.Subject != "second" {
		t.Fatalf("clean status: %+v", st)
	}
	os.WriteFile(filepath.Join(g.root, "a.txt"), []byte("changed\n"), 0o644)
	os.WriteFile(filepath.Join(g.root, "new.txt"), []byte("n\n"), 0o644)
	os.WriteFile(filepath.Join(g.root, "sub", "b.txt"), []byte("staged\n"), 0o644)
	sh(t, g.root, "add", "sub/b.txt")
	st, ch := g.status()
	if st.Clean || st.Modified != 1 || st.Staged != 1 || st.Untracked != 1 || len(ch) != 3 {
		t.Fatalf("dirty status: %+v %+v", st, ch)
	}
	sh(t, g.root, "remote", "add", "origin", "https://user:secret123@github.com/o/r.git")
	st, _ = g.status()
	if strings.Contains(st.Origin, "secret123") || !strings.Contains(st.Origin, "github.com/o/r") {
		t.Fatalf("origin must hide credentials: %q", st.Origin)
	}
}

func TestGitNotARepoAndEmptyRepo(t *testing.T) {
	g := &repoGit{t.TempDir()}
	if st, _ := g.status(); st.Repo {
		t.Fatal("a plain folder is not a repo")
	}
	d := t.TempDir()
	sh(t, d, "init", "-q")
	e := &repoGit{d}
	st, _ := e.status()
	if !st.Repo || st.Last != nil {
		t.Fatalf("empty repo: %+v", st)
	}
	if c, err := e.commits(1, ""); err != nil || len(c.Commits) != 0 {
		t.Fatalf("empty history: %v %+v", err, c)
	}
}

func TestGitCommitsPagingAndDetail(t *testing.T) {
	g := gitFixture(t)
	for i := 0; i < 55; i++ {
		sh(t, g.root, "commit", "-q", "--allow-empty", "-m", "c")
	}
	p1, _ := g.commits(1, "")
	p2, _ := g.commits(2, "")
	if len(p1.Commits) != 50 || !p1.More || len(p2.Commits) != 7 || p2.More {
		t.Fatalf("paging: %d/%v %d/%v", len(p1.Commits), p1.More, len(p2.Commits), p2.More)
	}
	last := p2.Commits[len(p2.Commits)-1]
	c, err := g.commit(last.Hash)
	if err != nil || c.Message != "first" || len(c.Files) != 2 || !strings.Contains(c.Diff, "+bee") {
		t.Fatalf("root commit: %v %+v", err, c)
	}
	for _, bad := range []string{"--output=x", "HEAD", "zz", "../x"} {
		if _, err := g.commit(bad); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
	if _, err := g.commits(1, "--all"); err == nil {
		t.Error("a ref starting with - must be rejected")
	}
}

func TestGitBranches(t *testing.T) {
	g := gitFixture(t)
	sh(t, g.root, "branch", "feature")
	b, err := g.branches()
	if err != nil || len(b) != 2 {
		t.Fatalf("%v %+v", err, b)
	}
	cur := 0
	for _, x := range b {
		if x.Current {
			cur++
			if x.Name != "main" {
				t.Errorf("current %q", x.Name)
			}
		}
	}
	if cur != 1 {
		t.Errorf("one branch is checked out, got %d", cur)
	}
}

func TestGitChangeDiffAndPathGuards(t *testing.T) {
	g := gitFixture(t)
	os.WriteFile(filepath.Join(g.root, "a.txt"), []byte("one\nthree\n"), 0o644)
	os.WriteFile(filepath.Join(g.root, "new.txt"), []byte("fresh\n"), 0o644)
	big := make([]byte, gitMaxOutput+10)
	for i := range big {
		big[i] = 'x'
	}
	os.WriteFile(filepath.Join(g.root, "big.txt"), big, 0o644)
	os.Symlink("/etc/passwd", filepath.Join(g.root, "link"))

	d, err := g.changeDiff("a.txt")
	if err != nil || !strings.Contains(d.Diff, "+three") {
		t.Fatalf("tracked diff: %v %+v", err, d)
	}
	d, _ = g.changeDiff("new.txt")
	if !strings.Contains(d.Diff, "+fresh") {
		t.Fatalf("untracked diff: %+v", d)
	}
	if d, _ = g.changeDiff("big.txt"); d.Diff != "" || d.Note == "" {
		t.Fatalf("a file over 1 MB is not shown: %+v", d)
	}
	if d, _ = g.changeDiff("link"); d.Diff != "" || d.Note == "" {
		t.Fatalf("a symlink must not be followed: %+v", d)
	}
	for _, p := range []string{"../etc/passwd", "/etc/passwd", ".git/config", "sub/../../x", "", "a.txt/.."} {
		if _, err := g.changeDiff(p); err == nil {
			t.Errorf("%q must be rejected", p)
		}
		if _, err := g.file(p); err == nil {
			t.Errorf("file %q must be rejected", p)
		}
	}
	if _, err := g.changeDiff("sub/b.txt"); err == nil {
		t.Error("an unchanged file has no diff")
	}
}

func TestGitFileAndTree(t *testing.T) {
	g := gitFixture(t)
	f, err := g.file("sub/b.txt")
	if err != nil || f.Text != "bee\n" {
		t.Fatalf("%v %+v", err, f)
	}
	os.WriteFile(filepath.Join(g.root, "bin.dat"), []byte{1, 0, 2}, 0o644)
	sh(t, g.root, "add", "bin.dat")
	sh(t, g.root, "commit", "-q", "-m", "bin")
	if f, _ = g.file("bin.dat"); f.Text != "" || f.Note == "" {
		t.Fatalf("binary: %+v", f)
	}
	if _, err := g.file("nope.txt"); err == nil {
		t.Error("missing file")
	}
	root, err := g.tree("")
	if err != nil || len(root) != 3 {
		t.Fatalf("root tree: %v %+v", err, root)
	}
	sub, err := g.tree("sub")
	if err != nil || len(sub) != 1 || sub[0].Name != "b.txt" || sub[0].Type != "blob" {
		t.Fatalf("sub tree: %v %+v", err, sub)
	}
}

func TestGitSetOrigin(t *testing.T) {
	g := gitFixture(t)
	for _, bad := range []string{"https://tok@github.com/o/r.git", "https://user:pw@github.com/o/r", "https://evil.com/o/r", "ext::sh -c id", "/tmp/x", "https://github.com/o/..", "git@github.com:o", "-oProxyCommand=x"} {
		if err := g.setOrigin(bad); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
	if err := g.setOrigin("https://github.com/o/r"); err != nil {
		t.Fatal(err)
	}
	if err := g.setOrigin("git@github.com:o/r2.git"); err != nil {
		t.Fatal(err)
	}
	if st, _ := g.status(); st.Origin != "git@github.com:o/r2.git" {
		t.Fatalf("origin %q", st.Origin)
	}
	cfg, _ := os.ReadFile(filepath.Join(g.root, ".git", "config"))
	if strings.Count(string(cfg), "[remote \"origin\"]") != 1 {
		t.Fatalf("one origin expected:\n%s", cfg)
	}
}

func TestGitFetchUpdatesAheadBehind(t *testing.T) {
	g := gitFixture(t)
	remote := t.TempDir()
	sh(t, remote, "clone", "-q", "--bare", g.root, ".")
	sh(t, g.root, "remote", "add", "origin", remote)
	if err := g.fetch(""); err != nil {
		t.Fatal(err)
	}
	sh(t, g.root, "branch", "--set-upstream-to=origin/main", "main")
	other := t.TempDir()
	sh(t, other, "clone", "-q", remote, ".")
	sh(t, other, "commit", "-q", "--allow-empty", "-m", "remote only")
	sh(t, other, "push", "-q", "origin", "main")
	head := sh(t, g.root, "rev-parse", "HEAD")
	if err := g.fetch(""); err != nil {
		t.Fatal(err)
	}
	st, _ := g.status()
	if st.Behind != 1 || st.Ahead != 0 {
		t.Fatalf("ahead/behind: %+v", st)
	}
	if sh(t, g.root, "rev-parse", "HEAD") != head {
		t.Fatal("fetch moved HEAD")
	}
}

func TestGitFetchAuthKeepsTheTokenOutOfFilesAndArguments(t *testing.T) {
	const tok = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	env, cleanup, err := fetchAuth(tok)
	if err != nil {
		t.Fatal(err)
	}
	var script string
	for _, e := range env {
		if strings.HasPrefix(e, "GIT_ASKPASS=") {
			script = strings.TrimPrefix(e, "GIT_ASKPASS=")
		}
	}
	b, _ := os.ReadFile(script)
	if strings.Contains(string(b), tok) {
		t.Fatal("the token must not be written to the helper")
	}
	run := func(prompt string) string {
		c := exec.Command(script, prompt)
		c.Env = env
		out, err := c.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	if run("Username for 'https://github.com': ") != "x-access-token" || run("Password for 'https://x-access-token@github.com': ") != tok {
		t.Fatal("the helper must answer both prompts")
	}
	cleanup()
	if _, err := os.Stat(script); !os.IsNotExist(err) {
		t.Fatal("the helper must be removed")
	}
	if e, _, _ := fetchAuth(""); e != nil {
		t.Fatal("no token, no helper")
	}
	s := "fatal: bad ghp_abcdefghijklmnopqrstuvwxyz0123456789 and github_pat_11AAAAAAAAAAAAAAAAAAAA_bbbbbbbb"
	if out := gitRedact(s, ""); strings.Contains(out, "ghp_") || strings.Contains(out, "github_pat_") {
		t.Fatalf("not redacted: %s", out)
	}
	if out := gitRedact("custom-token-value-xyz", "custom-token-value-xyz"); strings.Contains(out, "custom") {
		t.Fatalf("exact token not redacted: %s", out)
	}
}

func TestGitTokenAPI(t *testing.T) {
	root := repo(t)
	s := startSched(t, root, defaultConfig(), "happy")
	m := managerFor(root, s)
	m.Tokens = &tokenStore{dir: filepath.Join(t.TempDir(), "tokens")}
	h := (&Server{M: m, Loopback: true}).Handler()
	do := func(method, p string, body string) (int, string) {
		r := httptest.NewRequest(method, p, strings.NewReader(body))
		r.Host = "localhost:7777"
		r.Header.Set("X-Swarm", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	const tok = "github_pat_11ABCDEFG0abcdefghijkl_mnopqrstuvwxyz"
	if c, _ := do("POST", "/api/projects/demo/git/token", `{"token":"short"}`); c != 400 {
		t.Fatalf("a bad token: %d", c)
	}
	if c, _ := do("POST", "/api/projects/demo/git/token/test", `{}`); c != 409 {
		t.Fatalf("testing without a token: %d", c)
	}
	c, body := do("POST", "/api/projects/demo/git/token", `{"token":"`+tok+`"}`)
	if c != 200 || strings.Contains(body, tok) || !strings.Contains(body, `"last4":"wxyz"`) {
		t.Fatalf("set: %d %s", c, body)
	}
	fi, err := os.Stat(filepath.Join(m.Tokens.dir, "demo"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("token file: %v %v", fi, err)
	}
	for _, p := range []string{"/api/projects/demo/git/status", "/api/projects", "/api/projects/demo/state"} {
		if c, body := do("GET", p, ""); c != 200 || strings.Contains(body, tok) {
			t.Fatalf("%s leaks or fails: %d", p, c)
		}
	}
	if c, body := do("GET", "/api/projects/demo/git/status", ""); !strings.Contains(body, `"set":true`) {
		t.Fatalf("status shows the token as set: %d %s", c, body)
	}
	if c, _ := do("POST", "/api/projects/demo/git/token/delete", `{}`); c != 200 {
		t.Fatalf("delete %d", c)
	}
	if _, err := os.Stat(filepath.Join(m.Tokens.dir, "demo")); !os.IsNotExist(err) {
		t.Fatal("the file must be gone")
	}
	if c, _ := do("GET", "/api/projects/demo/git/commits/zz", ""); c != 400 && c != 409 {
		t.Fatalf("bad sha: %d", c)
	}
}

func TestGitTokenTestIsReadOnly(t *testing.T) {
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer good-token-good-token-1" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("github-authentication-token-expiration", "2030-01-01 00:00:00 UTC")
		if r.URL.Path == "/user" {
			json.NewEncoder(w).Encode(map[string]string{"login": "octo"})
			return
		}
		w.WriteHeader(404)
	}))
	defer srv.Close()
	old := githubAPI
	githubAPI = srv.URL
	defer func() { githubAPI = old }()

	ctx := context.Background()
	res := testToken(ctx, "good-token-good-token-1", "https://github.com/o/r.git")
	if !res.Valid || res.Login != "octo" || res.Expires == "" || !res.RepoCheck || res.RepoOK || res.Repo != "o/r" {
		t.Fatalf("%+v", res)
	}
	if bad := testToken(ctx, "wrong-wrong-wrong-wrong", ""); bad.Valid || bad.Error == "" {
		t.Fatalf("%+v", bad)
	}
	for _, m := range methods {
		if !strings.HasPrefix(m, "GET ") {
			t.Fatalf("only GET is allowed, saw %s", m)
		}
	}
}
