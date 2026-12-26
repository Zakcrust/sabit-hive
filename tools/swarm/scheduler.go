package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Action struct {
	Kind   string // run | escalate | wait | skip
	Agent  string
	Mode   string // work | route | approve | execute
	Reason string
}

// decide maps an item's front matter to the next step. It is pure so the
// routing rules can be tested without starting anything.
func (p *Preset) decide(it Item, cfg Config, roles map[string]bool) Action {
	switch it.Status {
	case "done":
		return Action{Kind: "skip"}
	case "escalated":
		return Action{Kind: "wait"}
	case "needs-review":
		if cfg.MockupReview && p.ReviewGate != nil && it.Stage == p.ReviewGate.Stage {
			return Action{Kind: "escalate", Reason: mockupReviewReason(it)}
		}
		if cfg.Autonomy == "gated" {
			return Action{Kind: "escalate", Reason: "approval required (autonomy: gated)"}
		}
		return Action{Kind: "run", Agent: p.Router, Mode: "approve"}
	case "blocked":
		return Action{Kind: "run", Agent: p.Router, Mode: "route"}
	case "ready", "in-progress", "":
		if it.Stage == "done" {
			return Action{Kind: "skip"}
		}
		if it.Owner == p.Router {
			return Action{Kind: "run", Agent: p.Router, Mode: "route"}
		}
		if p.Executor != "" && it.Owner == p.Executor && roles[p.Executor] {
			// The executor has full access, so it runs only on the user's own reply: the newest handoff row is from
			// the user. An item handed to it by another agent goes to the router, which escalates if the step needs a yes.
			if !answeredByUser(it) {
				return Action{Kind: "run", Agent: p.Router, Mode: "route", Reason: "executor needs the user's reply"}
			}
			return Action{Kind: "run", Agent: p.Executor, Mode: "execute"}
		}
		if roles[it.Owner] {
			return Action{Kind: "run", Agent: it.Owner, Mode: "work"}
		}
		return Action{Kind: "run", Agent: p.Router, Mode: "route"}
	}
	return Action{Kind: "run", Agent: p.Router, Mode: "route"}
}

// answeredByUser reports whether the newest handoff row is the user's reply.
func answeredByUser(it Item) bool {
	n := len(it.Handoffs)
	return n > 0 && len(it.Handoffs[n-1]) > 1 && it.Handoffs[n-1][1] == "user"
}

func (p *Preset) buildTask(it Item, a Action, cfg Config) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Backlog item: %s (stage: %s, status: %s, owner: %s).\n", it.Path, it.Stage, it.Status, it.Owner)
	fmt.Fprintf(&sb, "Autonomy mode: %s. Read .agents/docs/autonomy.md. The user is not available: decide as the expert in your role, record decisions, escalate only for E1-E7.\n", cfg.Autonomy)
	switch a.Mode {
	case "work":
		fmt.Fprintf(&sb, "Do your role's work for stage %q as your workflow describes. Finish with a handoff row and update stage, owner and status on the item. If an approval is needed from the product owner, set status needs-review.\n", it.Stage)
	case "route":
		if isMockupReviewReply(it) {
			sb.WriteString("The user reviewed the mockup batch (escalation E8). Their reply in the newest handoff row is authoritative. If it approves: set `Status: approved` in the notes.md of every MK id in that row, run `make mockups-index`, record the approval in docs/decisions/ if the reply contains a design decision, then advance stage to the next stage after mockup, set owner to the role that stage needs, status ready. If it asks for changes: copy the requested changes verbatim into the Next column of a new handoff row to swarm-ux, set stage mockup, owner swarm-ux, status ready. If the reply is mixed, approve only what it approves and send the rest back. Do not approve anything the user did not approve.\n")
			break
		}
		if p.Executor != "" && it.Owner == p.Executor && !answeredByUser(it) {
			fmt.Fprintf(&sb, "This item is owned by %s, which has full access and runs only on the user's own reply, and the user has not replied. Do not hand it back to %s. If the step needs the user's approval (a deploy, a migration, anything destructive or external), set status escalated with the exact command or action and your recommendation, so the user can approve it. If it needs no approval, give it to the role that can do it.\n", p.Executor, p.Executor)
		}
		sb.WriteString("You are triaging this item as product owner. Answer or route every open Questions row (write the answer in the row, set State to answered, then set status ready and owner to the asker or the right role). A user reply in the handoff log is authoritative. If it cannot be resolved by an expert decision, escalate with the reason code.\n")
	case "execute":
		sb.WriteString("You are executing the user's reply to an escalation. The newest handoff row from `user` is the instruction; the row's summary holds the escalation it answers. Carry out exactly what the reply authorises, nothing more. If it asks for nothing to be run, change nothing. Record what you ran and the result in a handoff row to swarm-po and set owner swarm-po, status ready. If you cannot do it, or the reply is ambiguous or does not match the escalation, set status escalated with a new E-code and stop.\n")
	case "approve":
		sb.WriteString("You are reviewing this item as product owner, acting for the user. Check the artifacts against the goal and acceptance criteria. Approve (flip the artifact status line, run `make mockups-index` for mockups, record any decision in docs/decisions/) and advance stage and owner, or reject with specific reasons and send it back to the owner with status ready.\n")
	}
	sb.WriteString(p.guidance(it, a))
	if n := len(it.Handoffs); n > 0 {
		fmt.Fprintf(&sb, "Last handoff: %s\n", strings.Join(it.Handoffs[n-1], " | "))
	}
	var open []string
	for _, q := range it.Questions {
		if len(q) >= 6 && !strings.EqualFold(q[5], "answered") && !strings.EqualFold(q[5], "closed") {
			open = append(open, strings.Join(q, " | "))
		}
	}
	if len(open) > 0 {
		fmt.Fprintf(&sb, "Open questions:\n- %s\n", strings.Join(open, "\n- "))
	}
	return sb.String()
}

type RunInfo struct {
	ID      string    `json:"id"`
	Agent   string    `json:"agent"`
	Item    string    `json:"item"`
	Mode    string    `json:"mode"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end,omitempty"`
	Status  string    `json:"status"`
	Model   string    `json:"model,omitempty"`
	Credits float64   `json:"credits"`
	Last    string    `json:"last,omitempty"`
}

type Sched struct {
	Root   string
	Cfg    Config
	Hub    *Hub
	Runner Runner
	Roles  map[string]bool
	// P is the project's preset: its pipelines, roles and review gate.
	P *Preset
	// Gate, when set, returns a reason to hold all runs (for example an unusable agy CLI).
	Gate func() string
	// OnLimit is called when a run stopped because the account's usage limit is reached. The Manager pauses
	// every project; a Sched without one pauses itself.
	OnLimit func(reason string)

	mu          sync.Mutex
	inflight    map[string]bool
	running     map[string]*RunInfo
	history     []RunInfo
	attempts    map[string]int
	seenProblem map[string]bool
	credits     float64
	// Today's spend for MaxCreditsPerDay: day is the local date the total belongs to. dayPaused means the
	// project is paused by the daily cap; dayOverride is the date the user resumed it anyway.
	day         string
	dayCredits  float64
	dayPaused   bool
	dayOverride string
	stageRuns   map[string]int    // "BL-001|build" -> runs started at that stage, for MaxRunsPerStage
	gatePassed  map[string]string // item id -> file hash the item's gate last passed at
	gateFails   map[string]int    // "BL-001|mockup" -> gate failures in a row at that stage
	hops        map[string]int    // "BL-001|api" -> question rounds routed at that stage
	lastErr     map[string]string // item id -> error of the newest failed run, told to the next run
	sessions    map[string]*sessionState
	now         func() time.Time
	paused      bool
	pauseReason string
	runSeq      int
	wg          sync.WaitGroup
}

// SetRunner swaps the runner used for future runs while allowing any in-flight runs to finish safely.
func (s *Sched) SetRunner(r Runner) {
	s.mu.Lock()
	s.Runner = r
	s.mu.Unlock()
}

func (s *Sched) getRunner() Runner {
	s.mu.Lock()
	r := s.Runner
	s.mu.Unlock()
	return r
}

func newSched(root string, cfg Config, hub *Hub, r Runner) *Sched {
	roles := map[string]bool{}
	m, _ := filepath.Glob(filepath.Join(root, ".agents", "agents", "swarm-*", "agent.md"))
	for _, p := range m {
		roles[filepath.Base(filepath.Dir(p))] = true
	}
	km, _ := filepath.Glob(filepath.Join(root, ".kiro", "agents", "swarm-*.json"))
	for _, p := range km {
		roles[strings.TrimSuffix(filepath.Base(p), ".json")] = true
	}
	s := &Sched{Root: root, Cfg: cfg, Hub: hub, Runner: r, Roles: roles, P: defaultPreset(), now: time.Now,
		inflight: map[string]bool{}, running: map[string]*RunInfo{}, attempts: map[string]int{}, seenProblem: map[string]bool{}, stageRuns: map[string]int{},
		gatePassed: map[string]string{}, gateFails: map[string]int{}, hops: map[string]int{}, lastErr: map[string]string{}, sessions: map[string]*sessionState{}}
	s.day = s.today()
	for _, e := range hub.Since(0, 0) {
		// Run ids continue after the highest one in the log, so a restart does not reuse r0001.
		if n, err := strconv.Atoi(strings.TrimPrefix(e.Run, "r")); err == nil && strings.HasPrefix(e.Run, "r") && n > s.runSeq {
			s.runSeq = n
		}
		if e.Kind == "run_end" && e.TS.Local().Format("2006-01-02") == s.day {
			s.dayCredits += e.Credits
		}
	}
	return s
}

func (s *Sched) today() string { return s.now().Format("2006-01-02") }

// rollDay starts a new daily total when the date changed. It reports whether the daily cap had paused the project,
// so the caller can resume it. The caller holds s.mu.
func (s *Sched) rollDay() (resume bool) {
	d := s.today()
	if d == s.day {
		return false
	}
	s.day, s.dayCredits = d, 0
	resume = s.dayPaused
	s.dayPaused = false
	return resume
}

// modelFor picks the model for a run. failures is how many runs on the same work failed or changed nothing.
func (s *Sched) modelFor(spec *RunSpec, failures int) {
	t := s.P.Models.pick(spec.Agent, spec.Mode, failures)
	spec.Model, spec.Effort = t.Model, t.Effort
}

func (s *Sched) Pause(reason string) {
	s.mu.Lock()
	s.paused, s.pauseReason = true, reason
	s.mu.Unlock()
	s.Hub.Emit(Event{Kind: "system", Text: "paused: " + reason})
}

func (s *Sched) Resume() {
	s.mu.Lock()
	s.paused, s.pauseReason = false, ""
	if s.dayPaused {
		// The user resumed a project the daily cap paused: let it run for the rest of today.
		s.dayPaused, s.dayOverride = false, s.day
	}
	s.mu.Unlock()
	s.Hub.Emit(Event{Kind: "system", Text: "resumed"})
}

func (s *Sched) Loop(ctx context.Context) {
	t := time.NewTicker(time.Duration(s.Cfg.PollSeconds) * time.Second)
	defer t.Stop()
	s.Tick(ctx)
	for {
		select {
		case <-ctx.Done():
			s.wg.Wait()
			return
		case <-t.C:
			s.Tick(ctx)
		}
	}
}

func (s *Sched) capacity() bool {
	return len(s.running) < s.Cfg.Parallel
}

// Tick starts as many runs as capacity allows. Escalations are applied inline.
func (s *Sched) Tick(ctx context.Context) {
	s.mu.Lock()
	if s.rollDay() {
		s.mu.Unlock()
		s.Resume()
		s.Hub.Emit(Event{Kind: "system", Text: "new day: the daily credit budget is reset"})
		s.mu.Lock()
	}
	if s.paused {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	if s.Gate != nil && s.Gate() != "" {
		return
	}

	if goals := pendingGoals(s.Root); len(goals) > 0 {
		for _, g := range goals {
			pl := s.P.pipeline(s.goalMode(g))
			if pl.Plan == "direct" {
				s.planDirect(g, pl)
				continue
			}
			key := "goal:" + g
			s.mu.Lock()
			ok := !s.inflight[key] && s.capacity()
			if ok {
				s.inflight[key] = true
			}
			s.mu.Unlock()
			if ok {
				task := strings.NewReplacer("{{goal}}", g, "{{autonomy}}", s.Cfg.Autonomy).Replace(pl.PlanTask)
				spec := RunSpec{Agent: s.P.Router, Item: "", Mode: "goal", Task: task}
				s.mu.Lock()
				failures := s.attempts[key]
				s.mu.Unlock()
				s.modelFor(&spec, failures)
				s.start(ctx, key, spec, nil)
			}
		}
	}

	bad := s.checkDocs(ctx)
	items, err := loadItems(s.Root)
	if err != nil {
		return
	}
	for _, it := range items {
		if bad[it.Path] {
			continue
		}
		if g := s.P.ReviewGate; s.Cfg.MockupReview && g != nil && it.Status == "needs-review" && it.Stage == g.Stage && s.Roles[g.Role] && g.Check == "design-research" {
			if issues := researchIssues(s.Root); len(issues) > 0 {
				s.bounceNoResearch(it, issues)
				continue
			}
		}
		if g := s.P.gateFor(it); g != nil {
			s.mu.Lock()
			passed := s.gatePassed[it.ID] == it.Hash
			busy := s.inflight[it.ID]
			s.mu.Unlock()
			if busy {
				continue
			}
			if !passed {
				s.startGate(ctx, it, g)
				continue
			}
		}
		a := s.P.decide(it, s.Cfg, s.Roles)
		if a.Kind == "run" && it.Status == "blocked" && s.Cfg.MaxQuestionHops > 0 {
			s.mu.Lock()
			hk := it.ID + "|" + it.Stage
			over := !s.inflight[it.ID] && s.hops[hk] >= s.Cfg.MaxQuestionHops
			s.mu.Unlock()
			if over {
				s.escalate(it, fmt.Sprintf("E5: %d question rounds at stage %s and the item is blocked again. Recommended: read the Questions table and answer the open question yourself.", s.Cfg.MaxQuestionHops, it.Stage))
				continue
			}
		}
		switch a.Kind {
		case "escalate":
			s.escalate(it, a.Reason)
		case "run":
			if s.P.blockersOpen(it, items) {
				continue
			}
			s.mu.Lock()
			ok := !s.inflight[it.ID] && s.capacity() && !s.paused
			sk := it.ID + "|" + it.Stage
			capped := ok && s.Cfg.MaxRunsPerStage > 0 && s.stageRuns[sk] >= s.Cfg.MaxRunsPerStage
			if ok && !capped {
				s.inflight[it.ID] = true
				s.stageRuns[sk]++
				if it.Status == "blocked" {
					s.hops[sk]++
				}
			}
			failures := s.attempts[it.ID]
			s.mu.Unlock()
			if capped {
				s.escalate(it, fmt.Sprintf("E5: %d runs at stage %s without leaving it. Recommended: read the last handoff rows, then reply with what to do, or move the item on by hand.", s.Cfg.MaxRunsPerStage, it.Stage))
				continue
			}
			if ok {
				it := it
				spec := RunSpec{Agent: a.Agent, Item: it.ID, Mode: a.Mode, Task: s.P.buildTask(it, a, s.Cfg) + s.runBrief(it, a)}
				s.modelFor(&spec, failures)
				s.resumeFor(&spec, it)
				s.start(ctx, it.ID, spec, &it)
			}
		}
	}
}

func (s *Sched) start(ctx context.Context, key string, spec RunSpec, before *Item) {
	s.mu.Lock()
	s.runSeq++
	id := fmt.Sprintf("r%04d", s.runSeq)
	ri := &RunInfo{ID: id, Agent: spec.Agent, Item: spec.Item, Mode: spec.Mode, Model: spec.Model, Start: time.Now().UTC(), Status: "running"}
	s.running[id] = ri
	s.mu.Unlock()

	startStatus := ""
	if spec.ResumeID != "" {
		startStatus = "resumed"
	}
	s.Hub.Emit(Event{Run: id, Agent: spec.Agent, Item: spec.Item, Kind: "run_start", Text: spec.Mode, Detail: clip(spec.Task, 16000), Model: spec.Model, Status: startStatus})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		rctx, cancel := context.WithTimeout(ctx, time.Duration(s.Cfg.RunTimeoutMinutes)*time.Minute)
		defer cancel()
		emit := func(e Event) {
			s.Hub.Emit(e)
			if e.Kind == "message" {
				s.mu.Lock()
				ri.Last = clip(e.Text, 160)
				s.mu.Unlock()
			}
		}
		if s.Cfg.IdleMinutes > 0 {
			spec.Idle = time.Duration(s.Cfg.IdleMinutes) * time.Minute
		}
		res := s.getRunner().Run(rctx, id, spec, emit)

		status := "ok"
		if !res.OK {
			status = "failed"
		}
		s.mu.Lock()
		ri.End, ri.Status, ri.Credits = time.Now().UTC(), status, res.Credits
		s.credits += res.Credits
		resumeDay := s.rollDay()
		s.dayCredits += res.Credits
		overDay := s.Cfg.MaxCreditsPerDay > 0 && s.dayCredits >= s.Cfg.MaxCreditsPerDay && !s.dayPaused && s.dayOverride != s.day
		if overDay {
			s.dayPaused = true
		}
		dayUsed := s.dayCredits
		s.history = append(s.history, *ri)
		if len(s.history) > 100 {
			s.history = s.history[len(s.history)-100:]
		}
		delete(s.running, id)
		over := s.Cfg.MaxCredits > 0 && s.credits >= s.Cfg.MaxCredits
		s.mu.Unlock()
		s.Hub.Emit(Event{Run: id, Agent: spec.Agent, Item: spec.Item, Kind: "run_end", Status: status, Text: clip(firstNonEmpty(res.Err, res.Final), 600), Credits: res.Credits, Model: spec.Model})

		if res.Limit && !res.OK {
			reason := "E6: the agent CLI's usage limit is reached, so no run can do any work: " + clip(firstNonEmpty(res.Reported, res.Err), 300) +
				". Nothing is counted against the item. Resume when the limit is lifted (a new billing period or more credits)."
			if s.OnLimit != nil {
				s.OnLimit(reason)
			} else {
				s.Pause(reason)
			}
		}
		if before != nil {
			s.noteSession(spec, *before, res)
			s.afterRun(*before, res)
		} else if strings.HasPrefix(key, "goal:") {
			s.afterGoal(strings.TrimPrefix(key, "goal:"), res)
		}
		stage := ""
		if before != nil {
			stage = before.Stage
		}
		s.checkpoint(spec, id, stage, firstNonEmpty(res.Final, res.Err))
		s.mu.Lock()
		delete(s.inflight, key)
		s.mu.Unlock()
		if resumeDay {
			s.Resume()
		}
		if over {
			s.Pause(fmt.Sprintf("E6: credit budget %.1f reached (%.1f used)", s.Cfg.MaxCredits, s.credits))
		} else if overDay {
			s.Pause(fmt.Sprintf("E6: daily credit budget %.0f reached (%.1f used today). Resumes by itself tomorrow; Resume now to keep going today.", s.Cfg.MaxCreditsPerDay, dayUsed))
		}
	}()
}

// checkDocs validates the backlog and decision files. It records the problems for the monitor, reports each new one
// once, and asks the product owner to repair a file (at most maxRepairs times) before leaving it to the user.
// It returns the set of file paths the scheduler must not route.
func (s *Sched) checkDocs(ctx context.Context) map[string]bool {
	probs := s.P.loadProblems(s.Root)
	bad := map[string]bool{}
	live := map[string]bool{}
	for i := range probs {
		p := &probs[i]
		bad[p.Path] = true
		key := "repair:" + p.Path
		live[key] = true
		sig := p.Path + "|" + strings.Join(p.Issues, ";")
		s.mu.Lock()
		p.Repairs = s.attempts[key]
		first := !s.seenProblem[sig]
		s.seenProblem[sig] = true
		s.mu.Unlock()
		if first {
			s.Hub.Emit(Event{Kind: "system", Text: "document check failed: " + p.Path, Detail: strings.Join(p.Issues, "\n")})
		}
		if p.Kind != "backlog" && p.Kind != "decision" || !s.Roles[s.P.Router] {
			continue
		}
		s.mu.Lock()
		ok := !s.inflight[key] && s.capacity() && !s.paused && s.attempts[key] < maxRepairs
		if ok {
			s.inflight[key] = true
			s.attempts[key]++
			p.Repairs = s.attempts[key]
		}
		s.mu.Unlock()
		if ok {
			spec := RunSpec{Agent: s.P.Router, Item: filepath.Base(p.Path), Mode: "repair", Task: s.P.repairTask(*p, s.Cfg)}
			s.modelFor(&spec, p.Repairs-1)
			s.start(ctx, key, spec, nil)
		}
	}
	s.mu.Lock()
	for k := range s.attempts {
		if strings.HasPrefix(k, "repair:") && !live[k] {
			delete(s.attempts, k)
		}
	}
	s.mu.Unlock()
	return bad
}

// afterRun diffs the item against its pre-run state, emits interaction events,
// and escalates when the same item keeps failing to move.
func (s *Sched) afterRun(before Item, res RunResult) {
	after, err := readItem(s.Root, before.Path)
	if err != nil {
		return
	}
	s.emitInteractions(before, after)
	s.mu.Lock()
	if res.OK {
		delete(s.lastErr, before.ID)
	} else {
		s.lastErr[before.ID] = firstNonEmpty(res.Err, "run failed")
	}
	s.mu.Unlock()
	if isMockupReviewReply(before) && before.Stage == s.reviewStage() && after.Stage != before.Stage {
		if p := lockDesignSystem(s.Root, before.ID, batchMockups(s.Root, before)); p != "" {
			s.Hub.Emit(Event{Item: before.ID, Kind: "system", Text: "design system locked: " + p, Detail: "Later mockup batches inherit it and skip variants and project research."})
		}
	}
	if after.Status == "escalated" && before.Status != "escalated" {
		s.Hub.Emit(Event{Item: after.ID, Kind: "escalation", Text: after.Escalation, Agent: after.Owner})
	}
	if res.Limit && !res.OK {
		return // the account is out of quota: the item did nothing wrong
	}
	s.mu.Lock()
	if !res.OK || after.Hash == before.Hash {
		s.attempts[before.ID]++
	} else {
		s.attempts[before.ID] = 0
	}
	n := s.attempts[before.ID]
	s.mu.Unlock()
	if n >= s.Cfg.MaxAttempts && after.Status != "escalated" && after.Status != "done" {
		s.escalate(after, fmt.Sprintf("E5: %d runs in a row made no progress. Last error: %s", n, firstNonEmpty(res.Err, "item unchanged")))
	}
}

// afterGoal counts goal-planning runs that left the goal file at status new.
func (s *Sched) afterGoal(rel string, res RunResult) {
	b, err := os.ReadFile(filepath.Join(s.Root, rel))
	if err != nil {
		return
	}
	key := "goal:" + rel
	s.mu.Lock()
	defer s.mu.Unlock()
	if frontMatter(string(b))["status"] != "new" {
		s.attempts[key] = 0
		return
	}
	if res.Limit && !res.OK {
		return
	}
	s.attempts[key]++
	if s.attempts[key] < s.Cfg.MaxAttempts {
		return
	}
	s.attempts[key] = 0
	t := setFrontMatter(string(b), "status", "stuck")
	if writeAtomic(filepath.Join(s.Root, rel), []byte(t)) == nil {
		s.Hub.Emit(Event{Kind: "escalation", Agent: s.P.Router, From: rel,
			Text: fmt.Sprintf("E5: goal %s could not be planned after %d runs. Last error: %s", filepath.Base(rel), s.Cfg.MaxAttempts, firstNonEmpty(res.Err, "goal file unchanged"))})
	}
}

var goalName = regexp.MustCompile(`^GOAL-[0-9-]+\.md$`)

// RetryGoal puts a stuck goal back in the queue.
func (s *Sched) RetryGoal(name string) error {
	if !goalName.MatchString(name) {
		return fmt.Errorf("bad goal name")
	}
	p := filepath.Join(s.Root, "docs", "backlog", "goals", name)
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	if frontMatter(string(b))["status"] != "stuck" {
		return fmt.Errorf("goal is not stuck")
	}
	return writeAtomic(p, []byte(setFrontMatter(string(b), "status", "new")))
}

func readItem(root, rel string) (Item, error) {
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return Item{}, err
	}
	return parseItem(rel, b), nil
}

func (s *Sched) normRole(c string) string {
	c = strings.ToLower(strings.Trim(strings.TrimSpace(c), "`*"))
	if c == "user" || c == "you" {
		return "user"
	}
	if s.Roles[c] {
		return c
	}
	if s.Roles["swarm-"+c] {
		return "swarm-" + c
	}
	return c
}

func rowSet(rows []Row) map[string]bool {
	m := map[string]bool{}
	for _, r := range rows {
		m[strings.Join(r, "|")] = true
	}
	return m
}

func (s *Sched) emitInteractions(before, after Item) {
	seen := rowSet(before.Handoffs)
	for _, r := range after.Handoffs {
		if seen[strings.Join(r, "|")] || len(r) < 5 {
			continue
		}
		s.Hub.Emit(Event{Item: after.ID, Kind: "handoff", From: s.normRole(r[1]), To: s.normRole(r[2]), Text: r[3], Detail: r[4]})
	}
	prev := map[string]Row{}
	for _, q := range before.Questions {
		if len(q) > 0 {
			prev[q[0]] = q
		}
	}
	for _, q := range after.Questions {
		if len(q) < 6 {
			continue
		}
		old, existed := prev[q[0]]
		if !existed {
			s.Hub.Emit(Event{Item: after.ID, Kind: "question", From: s.normRole(q[1]), To: s.normRole(q[2]), Text: q[3]})
		} else if len(old) >= 5 && old[4] == "" && q[4] != "" {
			s.Hub.Emit(Event{Item: after.ID, Kind: "answer", From: s.normRole(q[2]), To: s.normRole(q[1]), Text: q[4]})
		}
	}
}

// escalate parks an item until the user answers it.
func (s *Sched) escalate(it Item, reason string) {
	p := filepath.Join(s.Root, it.Path)
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	t := setFrontMatter(string(b), "status", "escalated")
	t = setFrontMatter(t, "escalation", `"`+strings.ReplaceAll(cell(reason), `"`, "'")+`"`)
	if writeAtomic(p, []byte(t)) != nil {
		return
	}
	s.mu.Lock()
	s.attempts[it.ID] = 0
	s.mu.Unlock()
	s.Hub.Emit(Event{Item: it.ID, Kind: "escalation", Text: reason, Agent: it.Owner})
}

var ErrBusy = fmt.Errorf("item has a run in progress")

// Answer records the user's reply on an escalated item and hands it to the
// executor (swarm-master) when that agent exists, otherwise to the PO.
func (s *Sched) Answer(id, text string) error {
	items, err := loadItems(s.Root)
	if err != nil {
		return err
	}
	for _, it := range items {
		if it.ID != id {
			continue
		}
		s.mu.Lock()
		busy := s.inflight[id]
		s.mu.Unlock()
		if busy {
			return ErrBusy
		}
		if it.Status != "escalated" {
			return fmt.Errorf("item %s is not escalated", id)
		}
		p := filepath.Join(s.Root, it.Path)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		next := s.P.Router
		if s.P.Executor != "" && s.Roles[s.P.Executor] && !s.P.answersToRouter(it.Escalation) {
			next = s.P.Executor
		}
		summary := "Answered escalation"
		if it.Escalation != "" {
			summary += ": " + it.Escalation
		}
		t, err := appendRow(string(b), "Handoff log", time.Now().Format("2006-01-02"), "user", next, summary, text)
		if err != nil {
			return err
		}
		t = setFrontMatter(t, "status", "ready")
		t = setFrontMatter(t, "owner", next)
		t = setFrontMatter(t, "escalation", `""`)
		if err := writeAtomic(p, []byte(t)); err != nil {
			return err
		}
		if strings.HasPrefix(it.Escalation, "E8") {
			rememberTaste(s.Root, id, strings.Join(mockupID.FindAllString(it.Escalation, -1), ", "), text)
		}
		s.mu.Lock()
		s.attempts[id] = 0
		for _, m := range []map[string]int{s.stageRuns, s.hops, s.gateFails} { // the user's reply gives the item a fresh budget
			for k := range m {
				if strings.HasPrefix(k, id+"|") {
					delete(m, k)
				}
			}
		}
		s.mu.Unlock()
		s.Hub.Emit(Event{Item: id, Kind: "answer", From: "user", To: next, Text: text})
		return nil
	}
	return fmt.Errorf("no item %s", id)
}

func pendingGoals(root string) []string {
	m, _ := filepath.Glob(filepath.Join(root, "docs", "backlog", "goals", "GOAL-*.md"))
	sort.Strings(m)
	var out []string
	for _, p := range m {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if frontMatter(string(b))["status"] == "new" {
			rel, _ := filepath.Rel(root, p)
			out = append(out, rel)
		}
	}
	return out
}

// AddGoal stores a goal in the preset's default pipeline.
func (s *Sched) AddGoal(text string) (string, error) { return s.AddGoalMode(text, "") }

// AddGoalMode stores a goal. mode names one of the preset's pipelines; empty means the default one. A router
// pipeline has the router plan the goal into items. A direct pipeline becomes one item without an agent run.
func (s *Sched) AddGoalMode(text, mode string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 20000 {
		return "", fmt.Errorf("goal must be 1-20000 characters")
	}
	if mode == "" {
		mode = s.P.DefaultPipeline
	}
	if s.P.pipeline(mode) == nil {
		return "", fmt.Errorf("mode must be %s", strings.Join(s.P.pipelineNames(), " or "))
	}
	dir := filepath.Join(s.Root, "docs", "backlog", "goals")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := "GOAL-" + time.Now().UTC().Format("20060102-150405") + ".md"
	body := "---\nstatus: new            # new | planned\nmode: " + mode + "\nitems: []\n---\n\n" + text + "\n"
	if err := writeAtomic(filepath.Join(dir, name), []byte(body)); err != nil {
		return "", err
	}
	s.Hub.Emit(Event{Kind: "system", Text: "goal added (" + mode + "): " + name, Detail: clip(text, 600), From: "user", To: s.P.Router})
	return name, nil
}
