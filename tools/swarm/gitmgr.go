package main

// The Git tab (REQ-002): read a project's repository, set its origin and keep a GitHub token for it.
//
// Reads never touch the working tree, the index or any branch. Only `origin` in .git/config and the
// remote-tracking refs (fetch) change. The token lives outside the project (hiveConfigDir()/git-tokens/<name>,
// mode 0600), so a run's agents do not find it in the project folder. It reaches git only through the
// environment of one `git fetch`, never in an argument, in .git/config or in an output the API returns.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	gitReadTimeout  = 15 * time.Second
	gitFetchTimeout = 60 * time.Second
	gitMaxOutput    = 1 << 20 // diffs and files over 1 MB are not shown
	gitPageSize     = 50
)

var (
	reSHA     = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	reRefName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/\-]{0,200}$`)
	reToken   = regexp.MustCompile(`^[A-Za-z0-9_\-]{20,255}$`)
	reRemote  = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:)([A-Za-z0-9][A-Za-z0-9\-]{0,38})/([A-Za-z0-9._\-]{1,100}?)(?:\.git)?/?$`)
	// Anything that looks like a GitHub credential, so one that reaches an output by another road is still hidden.
	reSecret = regexp.MustCompile(`(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`)
)

type gitErr struct {
	Code int
	Msg  string
}

func (e *gitErr) Error() string { return e.Msg }

func bad(format string, a ...any) error {
	return &gitErr{http.StatusBadRequest, fmt.Sprintf(format, a...)}
}

/* ---------- running git ---------- */

type capBuf struct {
	b   bytes.Buffer
	max int
	cut bool
}

func (c *capBuf) Write(p []byte) (int, error) {
	if room := c.max - c.b.Len(); len(p) > room {
		if room > 0 {
			c.b.Write(p[:room])
		}
		c.cut = true
		return len(p), nil
	}
	return c.b.Write(p)
}

func gitRedact(s, token string) string {
	if token != "" {
		s = strings.ReplaceAll(s, token, "***")
		s = strings.ReplaceAll(s, base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)), "***")
	}
	return reSecret.ReplaceAllString(s, "***")
}

// git runs one read-only (or, with env, fetch) command. It returns stdout, whether it was cut at max, and the error.
func gitCmd(ctx context.Context, root string, env []string, max int, args ...string) (string, bool, error) {
	full := append([]string{"-c", "core.fsmonitor=false", "-c", "core.quotepath=off", "-c", "protocol.ext.allow=never"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C", "GIT_PAGER=cat", "GIT_EXTERNAL_DIFF=")
	cmd.Env = append(cmd.Env, env...)
	out := &capBuf{max: max}
	var errb capBuf
	errb.max = 8 << 10
	cmd.Stdout, cmd.Stderr = out, &errb
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", false, errors.New("git timed out")
		}
		msg := strings.TrimSpace(errb.b.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.b.String(), out.cut, errors.New(msg)
	}
	return out.b.String(), out.cut, nil
}

func (g *repoGit) run(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitReadTimeout)
	defer cancel()
	out, _, err := gitCmd(ctx, g.root, nil, gitMaxOutput*4, args...)
	if err != nil {
		return out, errors.New(gitRedact(err.Error(), ""))
	}
	return out, nil
}

type repoGit struct{ root string }

func (g *repoGit) isRepo() bool {
	st, err := os.Stat(filepath.Join(g.root, ".git"))
	return err == nil && (st.IsDir() || st.Mode().IsRegular())
}

/* ---------- status ---------- */

type GitCommitRef struct {
	Hash    string `json:"hash"`
	Short   string `json:"short"`
	Author  string `json:"author"`
	Date    string `json:"date"`
	Subject string `json:"subject"`
}

type GitChange struct {
	Path     string `json:"path"`
	OrigPath string `json:"origPath,omitempty"`
	Index    string `json:"index"`    // staged status letter, "" when none
	Worktree string `json:"worktree"` // working-tree status letter, "?" untracked, "" when none
}

type GitStatus struct {
	Repo      bool          `json:"repo"`
	Branch    string        `json:"branch"` // "" when detached
	Detached  bool          `json:"detached"`
	Upstream  string        `json:"upstream"`
	Ahead     int           `json:"ahead"`
	Behind    int           `json:"behind"`
	Staged    int           `json:"staged"`
	Modified  int           `json:"modified"`
	Untracked int           `json:"untracked"`
	Conflicts int           `json:"conflicts"`
	Clean     bool          `json:"clean"`
	Last      *GitCommitRef `json:"last"`
	Origin    string        `json:"origin"`
	Error     string        `json:"error,omitempty"`
}

func (g *repoGit) status() (GitStatus, []GitChange) {
	st := GitStatus{Repo: g.isRepo()}
	if !st.Repo {
		return st, nil
	}
	out, err := g.run("status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all")
	if err != nil {
		st.Error = err.Error()
		return st, nil
	}
	var changes []GitChange
	parts := strings.Split(out, "\x00")
	for i := 0; i < len(parts); i++ {
		l := parts[i]
		switch {
		case strings.HasPrefix(l, "# branch.head "):
			st.Branch = strings.TrimPrefix(l, "# branch.head ")
			if st.Branch == "(detached)" {
				st.Branch, st.Detached = "", true
			}
		case strings.HasPrefix(l, "# branch.upstream "):
			st.Upstream = strings.TrimPrefix(l, "# branch.upstream ")
		case strings.HasPrefix(l, "# branch.ab "):
			fmt.Sscanf(strings.TrimPrefix(l, "# branch.ab "), "+%d -%d", &st.Ahead, &st.Behind)
		case strings.HasPrefix(l, "1 "):
			f := strings.SplitN(l, " ", 9)
			if len(f) == 9 {
				changes = append(changes, GitChange{Path: f[8], Index: letter(f[1][0]), Worktree: letter(f[1][1])})
			}
		case strings.HasPrefix(l, "2 "):
			f := strings.SplitN(l, " ", 10)
			if len(f) == 10 {
				c := GitChange{Path: f[9], Index: letter(f[1][0]), Worktree: letter(f[1][1])}
				if i+1 < len(parts) {
					i++
					c.OrigPath = parts[i]
				}
				changes = append(changes, c)
			}
		case strings.HasPrefix(l, "u "):
			f := strings.SplitN(l, " ", 11)
			if len(f) == 11 {
				changes = append(changes, GitChange{Path: f[10], Index: "U", Worktree: "U"})
				st.Conflicts++
			}
		case strings.HasPrefix(l, "? "):
			changes = append(changes, GitChange{Path: l[2:], Worktree: "?"})
		}
	}
	for _, c := range changes {
		switch {
		case c.Worktree == "?":
			st.Untracked++
		case c.Index == "U":
		default:
			if c.Index != "" {
				st.Staged++
			}
			if c.Worktree != "" {
				st.Modified++
			}
		}
	}
	st.Clean = len(changes) == 0
	if out, err := g.run("log", "-1", "--format=%H%x1f%h%x1f%an%x1f%aI%x1f%s"); err == nil && strings.TrimSpace(out) != "" {
		st.Last = parseCommitRef(strings.TrimSpace(out))
	}
	if out, err := g.run("remote", "get-url", "origin"); err == nil {
		st.Origin = stripCreds(strings.TrimSpace(out))
	}
	return st, changes
}

func letter(b byte) string {
	if b == '.' {
		return ""
	}
	return string(b)
}

func parseCommitRef(line string) *GitCommitRef {
	f := strings.SplitN(line, "\x1f", 5)
	if len(f) < 5 {
		return nil
	}
	return &GitCommitRef{Hash: f[0], Short: f[1], Author: f[2], Date: f[3], Subject: f[4]}
}

// stripCreds removes user:password from an https URL. An scp-style address has none.
func stripCreds(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.User != nil {
		u.User = nil
		return u.String()
	}
	return raw
}

/* ---------- commits, branches, changes, files ---------- */

type GitCommits struct {
	Commits []GitCommitRef `json:"commits"`
	Page    int            `json:"page"`
	More    bool           `json:"more"`
}

func (g *repoGit) commits(page int, ref string) (GitCommits, error) {
	if page < 1 {
		page = 1
	}
	res := GitCommits{Commits: []GitCommitRef{}, Page: page}
	args := []string{"log", "--format=%H%x1f%h%x1f%an%x1f%aI%x1f%s%x1e", "--skip=" + strconv.Itoa((page-1)*gitPageSize), "-n", strconv.Itoa(gitPageSize + 1)}
	if ref != "" {
		if err := g.checkRef(ref); err != nil {
			return res, err
		}
		args = append(args, ref+"^{commit}", "--")
	}
	out, err := g.run(args...)
	if err != nil {
		if g.noCommits() {
			return res, nil
		}
		return res, err
	}
	for _, rec := range strings.Split(out, "\x1e") {
		if c := parseCommitRef(strings.TrimSpace(rec)); c != nil {
			res.Commits = append(res.Commits, *c)
		}
	}
	if len(res.Commits) > gitPageSize {
		res.Commits, res.More = res.Commits[:gitPageSize], true
	}
	return res, nil
}

func (g *repoGit) noCommits() bool {
	_, err := g.run("rev-parse", "--verify", "--quiet", "HEAD")
	return err != nil
}

func (g *repoGit) checkRef(ref string) error {
	if !reRefName.MatchString(ref) || strings.Contains(ref, "..") {
		return bad("not a branch name")
	}
	if _, err := g.run("rev-parse", "--verify", "--quiet", ref+"^{commit}"); err != nil {
		return bad("no such branch")
	}
	return nil
}

type GitCommitFile struct {
	Status string `json:"status"`
	Path   string `json:"path"`
	From   string `json:"from,omitempty"`
}

type GitCommit struct {
	GitCommitRef
	Email     string          `json:"email"`
	Message   string          `json:"message"`
	Parents   []string        `json:"parents"`
	Files     []GitCommitFile `json:"files"`
	Diff      string          `json:"diff"`
	Truncated bool            `json:"truncated"`
}

func (g *repoGit) commit(sha string) (*GitCommit, error) {
	if !reSHA.MatchString(sha) {
		return nil, bad("not a commit hash")
	}
	out, err := g.run("log", "-1", "--format=%H%x1f%h%x1f%an%x1f%aI%x1f%s%x1f%ae%x1f%P%x1f%B", sha)
	if err != nil {
		return nil, &gitErr{http.StatusNotFound, "no such commit"}
	}
	f := strings.SplitN(strings.TrimRight(out, "\n"), "\x1f", 8)
	if len(f) < 8 {
		return nil, &gitErr{http.StatusNotFound, "no such commit"}
	}
	c := &GitCommit{GitCommitRef: GitCommitRef{Hash: f[0], Short: f[1], Author: f[2], Date: f[3], Subject: f[4]},
		Email: f[5], Parents: strings.Fields(f[6]), Message: strings.TrimSpace(f[7]), Files: []GitCommitFile{}}
	names, err := g.run("diff-tree", "--no-commit-id", "--name-status", "-r", "-M", "--root", "-z", c.Hash)
	if err != nil {
		return nil, err
	}
	p := strings.Split(names, "\x00")
	for i := 0; i+1 < len(p); i++ {
		s := p[i]
		if s == "" {
			continue
		}
		if s[0] == 'R' || s[0] == 'C' {
			if i+2 >= len(p) {
				break
			}
			c.Files = append(c.Files, GitCommitFile{Status: s[:1], From: p[i+1], Path: p[i+2]})
			i += 2
			continue
		}
		c.Files = append(c.Files, GitCommitFile{Status: s[:1], Path: p[i+1]})
		i++
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitReadTimeout)
	defer cancel()
	diff, cut, err := gitCmd(ctx, g.root, nil, gitMaxOutput, "show", "--format=", "--no-ext-diff", "--no-textconv", "--root", "-M", c.Hash)
	if err != nil && diff == "" {
		return nil, err
	}
	c.Diff, c.Truncated = diff, cut
	return c, nil
}

type GitBranch struct {
	Name     string `json:"name"`
	Remote   bool   `json:"remote"`
	Current  bool   `json:"current"`
	Upstream string `json:"upstream,omitempty"`
	Hash     string `json:"hash"`
	Date     string `json:"date"`
	Subject  string `json:"subject"`
}

func (g *repoGit) branches() ([]GitBranch, error) {
	out, err := g.run("for-each-ref", "--format=%(refname)%1f%(refname:short)%1f%(HEAD)%1f%(objectname:short)%1f%(committerdate:iso-strict)%1f%(subject)%1f%(upstream:short)", "refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	res := []GitBranch{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Split(l, "\x1f")
		if len(f) < 7 || strings.HasSuffix(f[0], "/HEAD") {
			continue
		}
		res = append(res, GitBranch{Name: f[1], Remote: strings.HasPrefix(f[0], "refs/remotes/"), Current: f[2] == "*",
			Hash: f[3], Date: f[4], Subject: f[5], Upstream: f[6]})
	}
	return res, nil
}

// cleanRel validates a path from the request: relative, inside the repository, no tricks.
func cleanRel(p string) (string, error) {
	if p == "" || strings.ContainsRune(p, 0) || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return "", bad("bad path")
	}
	c := path.Clean(p)
	if c == ".." || strings.HasPrefix(c, "../") || c == "." || c == ".git" || strings.HasPrefix(c, ".git/") {
		return "", bad("bad path")
	}
	return c, nil
}

type GitDiff struct {
	Path      string `json:"path"`
	Diff      string `json:"diff"`
	Note      string `json:"note,omitempty"` // set when the content is not shown
	Truncated bool   `json:"truncated"`
}

func (g *repoGit) changeDiff(p string) (*GitDiff, error) {
	rel, err := cleanRel(p)
	if err != nil {
		return nil, err
	}
	_, changes := g.status()
	var ch *GitChange
	for i := range changes {
		if changes[i].Path == rel {
			ch = &changes[i]
		}
	}
	if ch == nil {
		return nil, &gitErr{http.StatusNotFound, "not a changed file"}
	}
	res := &GitDiff{Path: rel}
	ctx, cancel := context.WithTimeout(context.Background(), gitReadTimeout)
	defer cancel()
	if ch.Worktree == "?" {
		abs := filepath.Join(g.root, filepath.FromSlash(rel))
		fi, err := os.Lstat(abs)
		if err != nil || !fi.Mode().IsRegular() {
			res.Note = "not a regular file"
			return res, nil
		}
		if fi.Size() > gitMaxOutput {
			res.Note = "not shown: " + kbStr(fi.Size())
			return res, nil
		}
		// --no-index exits 1 when the files differ.
		out, _, _ := gitCmd(ctx, g.root, nil, gitMaxOutput*2, "diff", "--no-index", "--no-ext-diff", "--no-textconv", "--", "/dev/null", rel)
		res.Diff = out
		if strings.Contains(out, "Binary files") {
			res.Diff, res.Note = "", "binary file, "+kbStr(fi.Size())
		}
		return res, nil
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "-M", "HEAD", "--", rel}
	if g.noCommits() {
		args = []string{"diff", "--no-ext-diff", "--no-textconv", "--cached", "--", rel}
	}
	out, cut, err := gitCmd(ctx, g.root, nil, gitMaxOutput, args...)
	if err != nil && out == "" {
		return nil, err
	}
	if cut {
		res.Note = "not shown in full: over 1 MB"
		res.Truncated = true
	}
	res.Diff = out
	if strings.Contains(out, "Binary files") && !strings.Contains(out, "\n@@") {
		res.Diff, res.Note = "", "binary file"
	}
	return res, nil
}

func kbStr(n int64) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", (n+1023)/1024)
}

type GitTreeEntry struct {
	Name string `json:"name"`
	Type string `json:"type"` // tree | blob | commit
	Size int64  `json:"size"`
}

func (g *repoGit) tree(dir string) ([]GitTreeEntry, error) {
	spec := "HEAD"
	if dir != "" {
		rel, err := cleanRel(dir)
		if err != nil {
			return nil, err
		}
		spec = "HEAD:" + rel
	}
	if g.noCommits() {
		return []GitTreeEntry{}, nil
	}
	out, err := g.run("ls-tree", "-z", "-l", spec)
	if err != nil {
		return nil, &gitErr{http.StatusNotFound, "no such folder"}
	}
	res := []GitTreeEntry{}
	for _, rec := range strings.Split(out, "\x00") {
		tab := strings.IndexByte(rec, '\t')
		if tab < 0 {
			continue
		}
		f := strings.Fields(rec[:tab])
		if len(f) < 4 {
			continue
		}
		size, _ := strconv.ParseInt(f[3], 10, 64)
		res = append(res, GitTreeEntry{Name: rec[tab+1:], Type: f[1], Size: size})
	}
	return res, nil
}

type GitFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Text string `json:"text"`
	Note string `json:"note,omitempty"`
}

func (g *repoGit) file(p string) (*GitFile, error) {
	rel, err := cleanRel(p)
	if err != nil {
		return nil, err
	}
	spec := "HEAD:" + rel
	if t, err := g.run("cat-file", "-t", spec); err != nil || strings.TrimSpace(t) != "blob" {
		return nil, &gitErr{http.StatusNotFound, "no such file at HEAD"}
	}
	sz, err := g.run("cat-file", "-s", spec)
	if err != nil {
		return nil, err
	}
	size, _ := strconv.ParseInt(strings.TrimSpace(sz), 10, 64)
	res := &GitFile{Path: rel, Size: size}
	if size > gitMaxOutput {
		res.Note = "not shown: " + kbStr(size)
		return res, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitReadTimeout)
	defer cancel()
	out, _, err := gitCmd(ctx, g.root, nil, gitMaxOutput+1, "cat-file", "blob", spec)
	if err != nil {
		return nil, err
	}
	if strings.IndexByte(out, 0) >= 0 {
		res.Note = "binary file, " + kbStr(size)
		return res, nil
	}
	res.Text = out
	return res, nil
}

/* ---------- origin ---------- */

func (g *repoGit) setOrigin(raw string) error {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "https://") && strings.Contains(strings.SplitN(strings.TrimPrefix(raw, "https://"), "/", 2)[0], "@") {
		return bad("The address must not contain a user name or token. Add the token below.")
	}
	if _, repo, ok := githubRepoOf(raw); !ok || repo == "." || repo == ".." {
		return bad("Use https://github.com/<owner>/<repo> or git@github.com:<owner>/<repo>.git")
	}
	if !g.isRepo() {
		return bad("This folder is not a git repository.")
	}
	mu := gitLock(g.root)
	mu.Lock()
	defer mu.Unlock()
	verb := "add"
	if _, err := g.run("remote", "get-url", "origin"); err == nil {
		verb = "set-url"
	}
	if _, err := g.run("remote", verb, "origin", raw); err != nil {
		return err
	}
	return nil
}

// githubRepoOf returns owner and repo when the origin is on github.com.
func githubRepoOf(origin string) (owner, repo string, ok bool) {
	m := reRemote.FindStringSubmatch(origin)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

/* ---------- token store ---------- */

type tokenStore struct {
	dir string
	mu  sync.Mutex
}

func newTokenStore() *tokenStore {
	return &tokenStore{dir: filepath.Join(hiveConfigDir(), "git-tokens")}
}

func (t *tokenStore) file(project string) string { return filepath.Join(t.dir, project) }

func (t *tokenStore) get(project string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	b, err := os.ReadFile(t.file(project))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (t *tokenStore) set(project, tok string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := os.MkdirAll(t.dir, 0o700); err != nil {
		return err
	}
	tmp := t.file(project) + ".tmp"
	if err := os.WriteFile(tmp, []byte(tok+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, t.file(project))
}

func (t *tokenStore) delete(project string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := os.Remove(t.file(project)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

type GitTokenInfo struct {
	Set   bool   `json:"set"`
	Last4 string `json:"last4,omitempty"`
}

func tokenInfo(tok string) GitTokenInfo {
	if tok == "" {
		return GitTokenInfo{}
	}
	return GitTokenInfo{Set: true, Last4: tok[len(tok)-4:]}
}

/* ---------- GitHub: test and fetch ---------- */

var githubAPI = "https://api.github.com"

type GitTokenTest struct {
	Valid     bool   `json:"valid"`
	Login     string `json:"login,omitempty"`
	Expires   string `json:"expires,omitempty"`
	RepoCheck bool   `json:"repoChecked"`
	RepoOK    bool   `json:"repoReachable"`
	Repo      string `json:"repo,omitempty"`
	Error     string `json:"error,omitempty"`
}

// testToken makes two GET requests (the user, and the origin's repository). It never writes anything on GitHub.
func testToken(ctx context.Context, tok, origin string) GitTokenTest {
	res := GitTokenTest{}
	cl := &http.Client{Timeout: 10 * time.Second}
	get := func(p string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubAPI+p, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("User-Agent", "sabit-hive")
		return cl.Do(req)
	}
	resp, err := get("/user")
	if err != nil {
		res.Error = gitRedact("Could not reach GitHub: "+err.Error(), tok)
		return res
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		res.Error = "GitHub refused the token (expired, revoked or mistyped)."
		return res
	case resp.StatusCode != http.StatusOK:
		res.Error = fmt.Sprintf("GitHub answered HTTP %d.", resp.StatusCode)
		return res
	}
	var u struct {
		Login string `json:"login"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&u)
	res.Valid, res.Login = true, u.Login
	res.Expires = resp.Header.Get("github-authentication-token-expiration")
	if owner, repo, ok := githubRepoOf(origin); ok {
		res.RepoCheck, res.Repo = true, owner+"/"+repo
		if r2, err := get("/repos/" + owner + "/" + repo); err == nil {
			r2.Body.Close()
			res.RepoOK = r2.StatusCode == http.StatusOK
		}
	}
	return res
}

// askpassScript answers git's two prompts for one fetch: the user name is fixed, the password comes from the
// environment. The token is never in the file, in an argument or in .git/config. (GIT_CONFIG_COUNT would avoid
// the file, but needs git 2.31.)
const askpassScript = "#!/bin/sh\ncase \"$1\" in\n*sername*) echo x-access-token ;;\n*) printf '%s\\n' \"$HIVE_GIT_TOKEN\" ;;\nesac\n"

// fetchAuth writes the helper to a private temp folder and returns the environment for one git process.
func fetchAuth(tok string) (env []string, cleanup func(), err error) {
	if tok == "" {
		return nil, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "hive-askpass-")
	if err != nil {
		return nil, nil, err
	}
	cleanup = func() { os.RemoveAll(dir) }
	script := filepath.Join(dir, "askpass.sh")
	if err := os.WriteFile(script, []byte(askpassScript), 0o700); err != nil {
		cleanup()
		return nil, nil, err
	}
	return []string{"GIT_ASKPASS=" + script, "HIVE_GIT_TOKEN=" + tok, "GIT_TERMINAL_PROMPT=0"}, cleanup, nil
}

func (g *repoGit) fetch(tok string) error {
	if !g.isRepo() {
		return bad("This folder is not a git repository.")
	}
	origin, err := g.run("remote", "get-url", "origin")
	if err != nil {
		return bad("There is no origin to fetch from.")
	}
	var env []string
	if strings.HasPrefix(strings.TrimSpace(origin), "https://github.com/") {
		e, cleanup, err := fetchAuth(tok)
		if err != nil {
			return errors.New("could not prepare the credentials")
		}
		defer cleanup()
		env = e
	}
	mu := gitLock(g.root)
	mu.Lock()
	defer mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), gitFetchTimeout)
	defer cancel()
	// No --prune and no --tags: a refresh adds remote-tracking refs, it removes nothing.
	_, _, err = gitCmd(ctx, g.root, env, 64<<10, "-c", "credential.helper=", "fetch", "--no-tags", "--no-recurse-submodules", "origin")
	if err != nil {
		return errors.New(gitRedact(err.Error(), tok))
	}
	return nil
}

/* ---------- the list's one-line status ---------- */

// GitBrief is what the project list shows. It is refreshed in the background, never on the request.
type GitBrief struct {
	Checked   bool   `json:"checked"` // false until the first background scan has finished
	Repo      bool   `json:"repo"`
	Branch    string `json:"branch,omitempty"`
	Dirty     bool   `json:"dirty"`
	Ahead     int    `json:"ahead"`
	Behind    int    `json:"behind"`
	HasOrigin bool   `json:"hasOrigin"`
}

type briefCache struct {
	mu      sync.Mutex
	val     GitBrief
	at      time.Time
	running bool
}

const briefTTL = 10 * time.Second

func (b *briefCache) get(root string) GitBrief {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.running && time.Since(b.at) > briefTTL {
		b.running = true
		go func() {
			st, _ := (&repoGit{root}).status()
			v := GitBrief{Checked: true, Repo: st.Repo, Branch: st.Branch, Dirty: !st.Clean && st.Repo, Ahead: st.Ahead, Behind: st.Behind, HasOrigin: st.Origin != ""}
			if st.Detached {
				v.Branch = "detached"
			}
			b.mu.Lock()
			b.val, b.at, b.running = v, time.Now(), false
			b.mu.Unlock()
		}()
	}
	return b.val
}

/* ---------- HTTP ---------- */

func gitFail(w http.ResponseWriter, err error) {
	code, msg := http.StatusInternalServerError, err.Error()
	var ge *gitErr
	if errors.As(err, &ge) {
		code = ge.Code
	}
	http.Error(w, gitRedact(msg, ""), code)
}

func (v *Server) gitRoutes(mux *http.ServeMux, pj func(func(*Project, http.ResponseWriter, *http.Request)) http.HandlerFunc) {
	repo := func(p *Project) *repoGit { return &repoGit{p.Root} }
	route := func(pattern string, h func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, pj(func(p *Project, w http.ResponseWriter, r *http.Request) { h(repo(p), p, w, r) }))
	}
	needRepo := func(g *repoGit, w http.ResponseWriter) bool {
		if !g.isRepo() {
			http.Error(w, "This folder is not a git repository.", http.StatusConflict)
			return false
		}
		return true
	}
	tokens := v.M.Tokens
	if tokens == nil {
		tokens = newTokenStore()
	}

	statusJSON := func(g *repoGit, p *Project) map[string]any {
		st, _ := g.status()
		return map[string]any{"status": st, "token": tokenInfo(tokens.get(p.Name))}
	}
	route("GET /api/projects/{p}/git/status", func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request) {
		writeJSON(w, statusJSON(g, p))
	})
	route("GET /api/projects/{p}/git/commits", func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request) {
		if !needRepo(g, w) {
			return
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		res, err := g.commits(page, r.URL.Query().Get("ref"))
		if err != nil {
			gitFail(w, err)
			return
		}
		writeJSON(w, res)
	})
	route("GET /api/projects/{p}/git/commits/{sha}", func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request) {
		if !needRepo(g, w) {
			return
		}
		c, err := g.commit(r.PathValue("sha"))
		if err != nil {
			gitFail(w, err)
			return
		}
		writeJSON(w, c)
	})
	route("GET /api/projects/{p}/git/branches", func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request) {
		if !needRepo(g, w) {
			return
		}
		b, err := g.branches()
		if err != nil {
			gitFail(w, err)
			return
		}
		writeJSON(w, map[string]any{"branches": b})
	})
	route("GET /api/projects/{p}/git/changes", func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request) {
		if !needRepo(g, w) {
			return
		}
		_, ch := g.status()
		if ch == nil {
			ch = []GitChange{}
		}
		writeJSON(w, map[string]any{"changes": ch})
	})
	route("GET /api/projects/{p}/git/changes/diff", func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request) {
		if !needRepo(g, w) {
			return
		}
		d, err := g.changeDiff(r.URL.Query().Get("path"))
		if err != nil {
			gitFail(w, err)
			return
		}
		writeJSON(w, d)
	})
	route("GET /api/projects/{p}/git/tree", func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request) {
		if !needRepo(g, w) {
			return
		}
		t, err := g.tree(r.URL.Query().Get("path"))
		if err != nil {
			gitFail(w, err)
			return
		}
		writeJSON(w, map[string]any{"entries": t})
	})
	route("GET /api/projects/{p}/git/file", func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request) {
		if !needRepo(g, w) {
			return
		}
		f, err := g.file(r.URL.Query().Get("path"))
		if err != nil {
			gitFail(w, err)
			return
		}
		writeJSON(w, f)
	})
	route("POST /api/projects/{p}/git/remote", func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request) {
		var in struct{ URL string }
		if !decode(w, r, &in) {
			return
		}
		if err := g.setOrigin(in.URL); err != nil {
			gitFail(w, err)
			return
		}
		writeJSON(w, statusJSON(g, p))
	})
	route("POST /api/projects/{p}/git/token", func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request) {
		var in struct{ Token string }
		if !decode(w, r, &in) {
			return
		}
		tok := strings.TrimSpace(in.Token)
		if !reToken.MatchString(tok) {
			http.Error(w, "That does not look like a GitHub token (20 to 255 letters, digits, - and _).", http.StatusBadRequest)
			return
		}
		if err := tokens.set(p.Name, tok); err != nil {
			http.Error(w, "could not store the token", http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"token": tokenInfo(tok)})
	})
	route("POST /api/projects/{p}/git/token/delete", func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request) {
		if err := tokens.delete(p.Name); err != nil {
			http.Error(w, "could not remove the token", http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"token": GitTokenInfo{}})
	})
	route("POST /api/projects/{p}/git/token/test", func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request) {
		tok := tokens.get(p.Name)
		if tok == "" {
			http.Error(w, "There is no token to test.", http.StatusConflict)
			return
		}
		origin := ""
		if out, err := g.run("remote", "get-url", "origin"); err == nil {
			origin = stripCreds(strings.TrimSpace(out))
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		writeJSON(w, testToken(ctx, tok, origin))
	})
	route("POST /api/projects/{p}/git/fetch", func(g *repoGit, p *Project, w http.ResponseWriter, r *http.Request) {
		if err := g.fetch(tokens.get(p.Name)); err != nil {
			gitFail(w, err)
			return
		}
		writeJSON(w, statusJSON(g, p))
	})
}
