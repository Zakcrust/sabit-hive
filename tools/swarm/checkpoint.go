package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Checkpoint commits: after every run that changed files, the scheduler commits the working tree itself, so the
// agents' work is in git without anyone asking for it and each commit names the item, stage, agent and run.
// Screenshots and other media stay out of git (the project's .gitignore). docs/media-index.md, which is tracked,
// lists every media file so QA and the other agents can find them with grep, even through tools that skip
// git-ignored files.

const mediaIndexPath = "docs/media-index.md"

var mediaExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true, ".avif": true,
	".mp4": true, ".webm": true, ".mov": true, ".mp3": true, ".wav": true}

// gitLocks serialises git in one working tree: parallel runs of one project finish at different times.
var gitLocks sync.Map

func gitLock(root string) *sync.Mutex {
	m, _ := gitLocks.LoadOrStore(root, &sync.Mutex{})
	return m.(*sync.Mutex)
}

// mediaIndex lists the media files under the preset's media folders, grouped by folder, one path per line.
func mediaIndex(root string, dirs []string) string {
	groups := map[string][]string{}
	for _, d := range dirs {
		filepath.WalkDir(filepath.Join(root, d), func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || !mediaExt[strings.ToLower(filepath.Ext(p))] {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			groups[filepath.ToSlash(filepath.Dir(rel))] = append(groups[filepath.ToSlash(filepath.Dir(rel))], rel)
			return nil
		})
	}
	var keys []string
	total := 0
	for k, v := range groups {
		keys = append(keys, k)
		sort.Strings(v)
		total += len(v)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("# Media index\n\n")
	b.WriteString("Written by Sabit Hive at every checkpoint commit. Do not edit. Screenshots and other media are on disk but not in git (see `.gitignore`); this list is how to find them. Paths are from the project root: `grep BL-024 " + mediaIndexPath + "` lists one item's files.\n\n")
	if total == 0 {
		b.WriteString("No media files yet.\n")
		return b.String()
	}
	fmt.Fprintf(&b, "%d files in %d folders.\n", total, len(keys))
	for _, k := range keys {
		fmt.Fprintf(&b, "\n## %s (%d)\n", k, len(groups[k]))
		for _, p := range groups[k] {
			b.WriteString(p + "\n")
		}
	}
	return b.String()
}

func runGit(ctx context.Context, root string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// checkpoint commits whatever the run changed. It never fails the run: a problem is reported in the feed.
func (s *Sched) checkpoint(spec RunSpec, runID, stage, summary string) {
	if !s.Cfg.AutoCommit {
		return
	}
	if _, err := os.Stat(filepath.Join(s.Root, ".git")); err != nil {
		return
	}
	for _, busy := range []string{"MERGE_HEAD", "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD"} {
		if _, err := os.Stat(filepath.Join(s.Root, ".git", busy)); err == nil {
			s.Hub.Emit(Event{Kind: "system", Item: spec.Item, Run: runID, Text: "checkpoint skipped: a git " + strings.ToLower(busy) + " is in progress"})
			return
		}
	}
	mu := gitLock(s.Root)
	mu.Lock()
	defer mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if len(s.P.Media) > 0 {
		idx := mediaIndex(s.Root, s.P.Media)
		p := filepath.Join(s.Root, mediaIndexPath)
		if old, _ := os.ReadFile(p); string(old) != idx {
			os.MkdirAll(filepath.Dir(p), 0o755)
			writeAtomic(p, []byte(idx))
		}
	}
	if out, err := runGit(ctx, s.Root, "add", "-A"); err != nil {
		s.Hub.Emit(Event{Kind: "system", Item: spec.Item, Run: runID, Text: "checkpoint failed: git add", Detail: tailStr(out, 800)})
		return
	}
	if _, err := runGit(ctx, s.Root, "diff", "--cached", "--quiet"); err == nil {
		return // nothing changed
	}
	what := firstNonEmpty(spec.Item, spec.Mode)
	subject := fmt.Sprintf("%s %s: %s %s (%s)", what, firstNonEmpty(stage, spec.Mode), short(spec.Agent), spec.Mode, runID)
	body := clip(strings.TrimSpace(firstLine(summary)), 400)
	args := []string{"-c", "user.name=Sabit Hive", "-c", "user.email=hive@localhost", "commit", "--no-verify", "-q", "-m", subject}
	if body != "" {
		args = append(args, "-m", body)
	}
	if out, err := runGit(ctx, s.Root, args...); err != nil {
		s.Hub.Emit(Event{Kind: "system", Item: spec.Item, Run: runID, Text: "checkpoint failed: git commit", Detail: tailStr(out, 800)})
		return
	}
	sha, _ := runGit(ctx, s.Root, "rev-parse", "--short", "HEAD")
	s.Hub.Emit(Event{Kind: "system", Item: spec.Item, Run: runID, Agent: spec.Agent, Text: "committed " + sha + " " + subject})
}

// short is an agent name without the swarm- prefix, as the monitor shows it.
func short(agent string) string { return strings.TrimPrefix(agent, "swarm-") }
