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
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type RunSpec struct {
	Agent  string
	Item   string
	Mode   string
	Task   string
	Model  string // empty: the CLI's default
	Effort string
	// Idle ends the run when the agent has been silent this long with no tool call in
	// flight (zero: never). The scheduler sets it from idleMinutes for every agent.
	Idle time.Duration
	// ResumeID continues an earlier Kiro session (kiro-cli --resume-id) instead of starting cold.
	ResumeID string
}

type RunResult struct {
	OK      bool
	Credits float64
	Final   string
	Err     string
	// SessionID is the Kiro session the run used, so a later run can resume it.
	SessionID string
	// Limit means the account's usage limit or quota stopped the run. It says nothing about the item, so the
	// scheduler does not count it against the item; it pauses every project instead.
	Limit bool
	// Reported is an error the CLI itself put in its output stream (Kiro displayError, runError).
	Reported string
}

// usageLimit reports whether an error text is the agent CLI refusing work because the account's usage limit or
// quota is used up (Kiro: HTTP 402 ServiceQuotaExceededException, UsageLimitReachedError).
func usageLimit(text string) bool {
	t := strings.ToLower(text)
	for _, k := range []string{"usagelimitreached", "usage limit", "servicequotaexceeded", "monthly_request_count", "quota exceeded", "insufficient credits"} {
		if strings.Contains(t, k) {
			return true
		}
	}
	return false
}

// stderrNoise matches the lines agent CLIs print on stderr that never explain a failure: log chatter, the
// Node.js experimental warning and the certificate notice.
var stderrNoise = regexp.MustCompile(`^(\[(INFO|DEBUG|TRACE)\]|\[ERROR\] \(node:\d+\) ExperimentalWarning|\(Use ` + "`node --trace-warnings" + `|Cannot open directory .* to load OpenSSL certificates)`)

// stderrReason is the last few stderr lines that are not noise.
func stderrReason(s string) string {
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(l); t != "" && !stderrNoise.MatchString(t) {
			keep = append(keep, t)
		}
	}
	return lastLines(strings.Join(keep, "\n"), 6)
}

// Runner starts one headless agent CLI process per run.
type Runner interface {
	Run(ctx context.Context, runID string, spec RunSpec, emit func(Event)) RunResult
}

// CLIStatus reports whether an agent CLI is usable.
type CLIStatus struct {
	OK      bool   `json:"ok"`
	Runner  string `json:"runner,omitempty"`
	Version string `json:"version"`
	Message string `json:"message,omitempty"`
}

// AgyStatus reports whether the installed agy CLI can run the agents.
type AgyStatus = CLIStatus

// KiroStatus reports whether the installed kiro-cli can run the agents.
type KiroStatus = CLIStatus

// RunnerDescriptor defines one supported agent CLI runner.
// To add a new runner, implement Runner + check and append a descriptor to runnerRegistry.
type RunnerDescriptor struct {
	ID         string
	EnvBin     string
	DefaultBin string
	AgentsDir  string
	NewRunner  func(root string) Runner
	Check      func() CLIStatus
}

var runnerRegistry = []RunnerDescriptor{
	{
		ID:         "agy",
		EnvBin:     "SWARM_AGY_BIN",
		DefaultBin: "agy",
		AgentsDir:  filepath.Join(".agents", "agents"),
		NewRunner:  func(root string) Runner { return newAgyRunner(root) },
		Check:      func() CLIStatus { return checkAgy(agyBin()) },
	},
	{
		ID:         "kiro",
		EnvBin:     "SWARM_KIRO_BIN",
		DefaultBin: "kiro-cli",
		AgentsDir:  filepath.Join(".kiro", "agents"),
		NewRunner:  func(root string) Runner { return newKiroRunner(root) },
		Check:      func() CLIStatus { return checkKiro(kiroBin()) },
	},
}

func findRunnerDescriptor(id string) (RunnerDescriptor, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, d := range runnerRegistry {
		if d.ID == id {
			return d, true
		}
	}
	return RunnerDescriptor{}, false
}

func supportedRunners() []string {
	out := make([]string, len(runnerRegistry))
	for i, d := range runnerRegistry {
		out[i] = d.ID
	}
	return out
}

// resolveRunnerKind picks a registered runner from an explicit setting (flag or SWARM_RUNNER),
// environment variables, PATH lookup, and available agent definitions under hiveRoot.
func resolveRunnerKind(hiveRoot, explicit string) string {
	v := strings.ToLower(strings.TrimSpace(explicit))
	if v == "" {
		v = strings.ToLower(strings.TrimSpace(os.Getenv("SWARM_RUNNER")))
	}
	if d, ok := findRunnerDescriptor(v); ok {
		return d.ID
	}
	for _, d := range runnerRegistry {
		if d.EnvBin != "" && os.Getenv(d.EnvBin) != "" {
			return d.ID
		}
	}
	for _, d := range runnerRegistry {
		if d.DefaultBin != "" {
			if _, err := exec.LookPath(d.DefaultBin); err == nil {
				return d.ID
			}
		}
	}
	for _, d := range runnerRegistry {
		if d.AgentsDir != "" {
			if _, err := os.Stat(filepath.Join(hiveRoot, d.AgentsDir)); err == nil {
				return d.ID
			}
		}
	}
	return runnerRegistry[0].ID
}

func newRunnerForKind(kind, root string) Runner {
	if d, ok := findRunnerDescriptor(kind); ok {
		return d.NewRunner(root)
	}
	return runnerRegistry[0].NewRunner(root)
}

func checkCLIForKind(kind string) CLIStatus {
	if d, ok := findRunnerDescriptor(kind); ok {
		return d.Check()
	}
	return runnerRegistry[0].Check()
}

type AgyRunner struct {
	Bin  string
	Root string
}

func agyBin() string {
	if bin := os.Getenv("SWARM_AGY_BIN"); bin != "" {
		return bin
	}
	return "agy"
}

func newAgyRunner(root string) *AgyRunner {
	return &AgyRunner{Bin: agyBin(), Root: root}
}

type KiroRunner struct {
	Bin  string
	Root string
}

func kiroBin() string {
	if bin := os.Getenv("SWARM_KIRO_BIN"); bin != "" {
		return bin
	}
	return "kiro-cli"
}

func newKiroRunner(root string) *KiroRunner {
	return &KiroRunner{Bin: kiroBin(), Root: root}
}

func checkCLIFlags(runner, bin string, helpArgs []string, required []string, missingBinMsg, outdatedFmt string) AgyStatus {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	vb, _ := exec.CommandContext(ctx, bin, "--version").Output()
	st := AgyStatus{Runner: runner, Version: strings.TrimSpace(string(vb))}
	help, err := exec.CommandContext(ctx, bin, helpArgs...).CombinedOutput()
	if err != nil && len(help) == 0 {
		st.Message = fmt.Sprintf(missingBinMsg, bin, err)
		return st
	}
	var missing []string
	for _, f := range required {
		if !strings.Contains(string(help), f) {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		v := firstNonEmpty(st.Version, bin)
		st.Message = fmt.Sprintf(outdatedFmt, v, strings.Join(missing, " and "))
		return st
	}
	st.OK = true
	return st
}

// checkAgy runs the binary's --version and --help to verify headless flags.
func checkAgy(bin string) AgyStatus {
	return checkCLIFlags(
		"agy",
		bin,
		[]string{"--help"},
		[]string{"--output-format", "--print"},
		"cannot run %s: %v. Install Antigravity CLI (agy) and authenticate",
		"%s does not support %s, which Sabit Hive needs. Update Antigravity CLI; agents resume by themselves once it is updated",
	)
}

// checkKiro runs the binary's --version and chat --help. The runner needs the flags
// --output-format and --trust-workspace, which older versions (2.x) do not have.
func checkKiro(bin string) AgyStatus {
	return checkCLIFlags(
		"kiro",
		bin,
		[]string{"chat", "--help"},
		[]string{"--output-format", "--trust-workspace"},
		"cannot run %s: %v. Install Kiro CLI and log in with kiro-cli login",
		"%s does not support %s, which Sabit Hive needs (Kiro CLI 3.x). Update it with: kiro-cli update. Agents resume by themselves once it is updated",
	)
}

// A headless Kiro session stays open while a background job (a dev server the agent
// started, for example) is still running, and wakes the agent every ten minutes. An
// agent without a way to stop that job would sit there until the run timeout, so a run
// that is silent with no tool in flight is treated as over (RunSpec.Idle).

// idleTick is how often the watchdog looks at the run.
var idleTick = 15 * time.Second

// idleWatch cancels the run when it has been silent for idle with no tool call in flight.
// It reports through fired whether it was the one that ended the run.
func idleWatch(ctx context.Context, idle, tick time.Duration, last, inflight *atomic.Int64, fired *atomic.Bool, stop context.CancelFunc) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if inflight.Load() <= 0 && time.Since(time.Unix(0, last.Load())) >= idle {
				fired.Store(true)
				stop()
				return
			}
		}
	}
}

func runCLI(ctx context.Context, bin string, args []string, root, runID string, spec RunSpec, idle time.Duration, emit func(Event), parse func(io.Reader, Event, func(Event)) RunResult) RunResult {
	cctx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	// Run ids restart at r0001 with each swarm process, so the swarm's pid keeps tags unique.
	tag := fmt.Sprintf("%d-%s", os.Getpid(), runID)
	tagRun(cmd, tag)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return RunResult{Err: err.Error()}
	}
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, max: 4000}
	if err := cmd.Start(); err != nil {
		return RunResult{Err: err.Error()}
	}
	base := Event{Run: runID, Agent: spec.Agent, Item: spec.Item}
	var last, inflight atomic.Int64
	var idled atomic.Bool
	last.Store(time.Now().UnixNano())
	if idle > 0 {
		inner := emit
		emit = func(e Event) {
			switch e.Kind {
			case "tool":
				inflight.Add(1)
			case "tool_result":
				inflight.Add(-1)
			}
			last.Store(time.Now().UnixNano())
			inner(e)
		}
		go idleWatch(cctx, idle, idleTick, &last, &inflight, &idled, stop) // idleTick is read here, not in the goroutine
	}
	res := parse(stdout, base, emit)
	werr := cmd.Wait()
	// Servers or daemons the agent started and left behind end with the run.
	reapTag(tag)
	if idled.Load() && ctx.Err() == nil {
		// The agent's turn was over and only a leftover job kept the process alive. What
		// the agent changed is judged by the scheduler from the item, as for any run.
		res.OK, res.Err = true, ""
		e := base
		e.Kind, e.Text = "system", fmt.Sprintf("run ended by the idle watchdog: no activity for %s and no tool running", idle)
		emit(e)
	} else if ctx.Err() != nil {
		res.OK = false
		res.Err = "run timed out or was cancelled"
	} else if werr != nil {
		res.OK = false
		// An error the CLI reported in its own stream is the real reason. Otherwise what it said on stderr,
		// without log chatter; "stream ended" only describes the symptom.
		switch detail := stderrReason(stderr.String()); {
		case res.Reported != "":
			res.Err = fmt.Sprintf("%v: %s", werr, res.Reported)
		case detail != "":
			res.Err = fmt.Sprintf("%v: %s", werr, detail)
		case res.Err == "":
			res.Err = werr.Error()
		}
	}
	if !res.OK && usageLimit(res.Err+"\n"+res.Reported) {
		res.Limit = true
	}
	return res
}

func (a *AgyRunner) Run(ctx context.Context, runID string, spec RunSpec, emit func(Event)) RunResult {
	args := []string{"-p", spec.Task, "--agent", spec.Agent, "--output-format", "stream-json", "--dangerously-skip-permissions"}
	return runCLI(ctx, a.Bin, args, a.Root, runID, spec, spec.Idle, emit, parseStream)
}

func (k *KiroRunner) Run(ctx context.Context, runID string, spec RunSpec, emit func(Event)) RunResult {
	return runCLI(ctx, k.Bin, kiroArgs(spec), k.Root, runID, spec, spec.Idle, emit, parseKiroStream)
}

func kiroArgs(spec RunSpec) []string {
	args := []string{"chat", "--agent", spec.Agent, "--output-format", "stream-json", "--trust-workspace"}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.Effort != "" {
		args = append(args, "--effort", spec.Effort)
	}
	if spec.ResumeID != "" {
		args = append(args, "--resume-id", spec.ResumeID)
	}
	return append(args, spec.Task)
}

type limitedWriter struct {
	w   *strings.Builder
	max int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.w.Len() < l.max {
		l.w.Write(p)
	}
	return len(p), nil
}

func lastLines(s string, n int) string {
	ls := strings.Split(strings.TrimSpace(s), "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return strings.Join(ls, "\n")
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

type agyStreamLine struct {
	Event      string          `json:"event"`
	StepUpdate *agyStepUpdate  `json:"step_update,omitempty"`
	Result     *agyResultEvent `json:"result,omitempty"`
}

type agyStepUpdate struct {
	StepIndex int    `json:"step_index"`
	State     string `json:"state"`
	StepType  string `json:"step_type"`
	ToolName  string `json:"tool_name"`
	TextDelta string `json:"text_delta"`
	ToolInfo  *struct {
		Name       string         `json:"name"`
		Parameters map[string]any `json:"parameters"`
		Output     string         `json:"output"`
		Error      *struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	} `json:"tool_info,omitempty"`
}

type agyResultEvent struct {
	Status   string `json:"status"`
	Response string `json:"response"`
	Error    string `json:"error"`
	Usage    struct {
		TotalTokens int `json:"total_tokens"`
	} `json:"usage"`
}

func toolDetail(params map[string]any) string {
	for _, k := range []string{"CommandLine", "command", "Path", "path", "TargetFile", "description"} {
		if v, ok := params[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// parseStream turns agy's stream-json NDJSON output into normalized events.
func parseStream(r io.Reader, base Event, emit func(Event)) RunResult {
	br := bufio.NewReaderSize(r, 1<<20)
	var msg strings.Builder
	var res RunResult
	seenTool := map[int]bool{}
	flush := func() {
		if t := strings.TrimSpace(msg.String()); t != "" {
			e := base
			e.Kind, e.Text = "message", t
			emit(e)
		}
		msg.Reset()
	}
	finished := false
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			var sl agyStreamLine
			if json.Unmarshal(line, &sl) == nil {
				switch sl.Event {
				case "step_update":
					if sl.StepUpdate == nil {
						break
					}
					up := sl.StepUpdate
					switch up.StepType {
					case "agent_response":
						if up.TextDelta != "" {
							msg.WriteString(up.TextDelta)
						}
					case "tool":
						name := up.ToolName
						var detail, out string
						var errMsg string
						if up.ToolInfo != nil {
							name = firstNonEmpty(up.ToolInfo.Name, name)
							detail = toolDetail(up.ToolInfo.Parameters)
							out = up.ToolInfo.Output
							if up.ToolInfo.Error != nil {
								errMsg = up.ToolInfo.Error.Message
							}
						}
						callID := strconv.Itoa(up.StepIndex)
						if !seenTool[up.StepIndex] {
							flush()
							seenTool[up.StepIndex] = true
							e := base
							e.Kind, e.Text, e.Status = "tool", name, "tool"
							e.Detail = clip(detail, 400)
							e.From = callID
							emit(e)
						}
						if up.State == "DONE" {
							e := base
							e.Kind, e.Text, e.From = "tool_result", name, callID
							if errMsg != "" {
								e.Status = "failed"
								e.Detail = clip(errMsg, 1500)
							} else {
								e.Status = "completed"
								e.Detail = clip(out, 1500)
							}
							emit(e)
						}
					}
				case "result":
					if sl.Result != nil {
						flush()
						res.Final = sl.Result.Response
						res.OK = sl.Result.Status == "SUCCESS"
						if !res.OK {
							res.Err = firstNonEmpty(sl.Result.Error, "run finished with status "+sl.Result.Status)
						}
						if sl.Result.Usage.TotalTokens > 0 {
							res.Credits = float64(sl.Result.Usage.TotalTokens) / 1000.0
						}
						finished = true
					}
				}
			}
		}
		if err != nil {
			break
		}
	}
	flush()
	if !finished && res.Err == "" {
		res.Err = "stream ended without result"
	}
	return res
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

type kiroStreamLine struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

type kiroSessionRef struct {
	SessionID string `json:"sessionId"`
}

// kiroDisplayError is the error Kiro shows the user, sent as a session_info_update (a usage limit, an MCP server
// that failed to connect). ErrorType names it.
type kiroDisplayError struct {
	Update struct {
		Meta struct {
			Kiro struct {
				DisplayError *struct {
					Message   string `json:"message"`
					ErrorType string `json:"errorType"`
				} `json:"displayError"`
			} `json:"kiro"`
		} `json:"_meta"`
	} `json:"update"`
}

type kiroUpdateData struct {
	Update struct {
		Kind       string `json:"sessionUpdate"`
		ToolCallID string `json:"toolCallId"`
		Title      string `json:"title"`
		ToolKind   string `json:"kind"`
		Status     string `json:"status"`
		RawInput   struct {
			Command string `json:"command"`
			Path    string `json:"path"`
			Desc    string `json:"description"`
		} `json:"rawInput"`
		Content json.RawMessage `json:"content"`
	} `json:"update"`
}

type kiroMetaData struct {
	Metering []struct {
		Value float64 `json:"value"`
	} `json:"meteringUsage"`
}

type kiroFinishData struct {
	Status    string `json:"status"`
	FinalText string `json:"finalText"`
}

func kiroToolText(raw json.RawMessage) string {
	var arr []struct {
		Content struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &arr) != nil {
		return ""
	}
	var sb strings.Builder
	for _, a := range arr {
		sb.WriteString(a.Content.Text)
	}
	return sb.String()
}

// parseKiroStream turns kiro-cli's stream-json output into normalized events.
func parseKiroStream(r io.Reader, base Event, emit func(Event)) RunResult {
	br := bufio.NewReaderSize(r, 1<<20)
	var msg strings.Builder
	var res RunResult
	flush := func() {
		if t := strings.TrimSpace(msg.String()); t != "" {
			e := base
			e.Kind, e.Text = "message", t
			emit(e)
		}
		msg.Reset()
	}
	finished := false
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			var sl kiroStreamLine
			if json.Unmarshal(line, &sl) == nil {
				if res.SessionID == "" {
					var ref kiroSessionRef
					if json.Unmarshal(sl.Data, &ref) == nil && ref.SessionID != "" {
						res.SessionID = ref.SessionID
					}
				}
				switch sl.Type {
				case "sessionUpdate":
					var u kiroUpdateData
					if json.Unmarshal(sl.Data, &u) != nil {
						break
					}
					up := u.Update
					switch up.Kind {
					case "session_info_update":
						var de kiroDisplayError
						if json.Unmarshal(sl.Data, &de) == nil && de.Update.Meta.Kiro.DisplayError != nil {
							d := de.Update.Meta.Kiro.DisplayError
							// An MCP server that fails to connect is shown too, but the run goes on without it.
							if d.ErrorType != "mcp_connection_error" && d.Message != "" {
								res.Reported = d.Message
								if d.ErrorType == "UsageLimitReachedError" {
									res.Limit = true
								}
							}
						}
					case "agent_message_chunk":
						var c struct {
							Update struct {
								Content struct {
									Text string `json:"text"`
								} `json:"content"`
							} `json:"update"`
						}
						if json.Unmarshal(sl.Data, &c) == nil {
							msg.WriteString(c.Update.Content.Text)
						}
					case "tool_call":
						flush()
						e := base
						e.Kind, e.Text, e.Status = "tool", up.Title, up.ToolKind
						e.Detail = clip(firstNonEmpty(up.RawInput.Command, up.RawInput.Path, up.RawInput.Desc), 400)
						e.From = up.ToolCallID
						emit(e)
					case "tool_call_update":
						if up.Status == "completed" || up.Status == "failed" {
							e := base
							e.Kind, e.Status, e.From = "tool_result", up.Status, up.ToolCallID
							e.Text = up.Title
							e.Detail = clip(kiroToolText(up.Content), 1500)
							emit(e)
						}
					}
				case "metadata":
					var m kiroMetaData
					if json.Unmarshal(sl.Data, &m) == nil {
						for _, v := range m.Metering {
							res.Credits += v.Value
						}
					}
				case "runFinished":
					var f kiroFinishData
					if json.Unmarshal(sl.Data, &f) == nil {
						flush()
						res.Final = f.FinalText
						res.OK = f.Status == "success"
						if !res.OK {
							res.Err = "run finished with status " + f.Status
						}
						finished = true
					}
				case "runError":
					var re struct {
						Message string `json:"message"`
					}
					if json.Unmarshal(sl.Data, &re) == nil && re.Message != "" {
						flush()
						res.OK = false
						res.Err = re.Message
						res.Reported = re.Message
						finished = true
					}
				}
			}
		}
		if err != nil {
			break
		}
	}
	flush()
	if !finished && res.Err == "" {
		res.Err = "stream ended without runFinished"
	}
	return res
}
