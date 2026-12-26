package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// A preset is a kind of work the hive can run: its pipelines (stage lists), the roles that route and execute,
// the review gate, how a project is created (template, setup, database). The scheduler holds no stage names or
// role names of its own; it reads them from the project's preset. presets/<name>/preset.json is the definition.

const defaultPresetName = "software-engineering"

// legacyPreset is what a project without a "preset" field in swarm.project.json uses.
const legacyPreset = defaultPresetName

var pipelineName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

var presetName = regexp.MustCompile(`^[a-z][a-z0-9-]{1,38}[a-z0-9]$`)

type OwnerRule struct {
	Role     string   `json:"role"`
	Default  bool     `json:"default,omitempty"`
	Keywords []string `json:"keywords,omitempty"`
}

type PipelineStart struct {
	Stage  string      `json:"stage"`
	Size   string      `json:"size"`
	Owners []OwnerRule `json:"owners"`
}

// Pipeline is one way through the work. Plan "router": the router agent plans a goal into items (PlanTask).
// Plan "direct": the scheduler writes one item at Start without running an agent.
type Pipeline struct {
	Name     string            `json:"name"`
	Title    string            `json:"title"`
	Hint     string            `json:"hint,omitempty"`
	Stages   []string          `json:"stages"`
	Plan     string            `json:"plan"`
	PlanTask string            `json:"planTask,omitempty"`
	Start    *PipelineStart    `json:"start,omitempty"`
	Guidance map[string]string `json:"guidance,omitempty"`
}

// ReviewGate holds every finished batch at Stage for the user (E8). Check names an extra gate on the batch;
// "design-research" is the only one and may be left empty.
type ReviewGate struct {
	Stage string `json:"stage"`
	Role  string `json:"role"`
	Check string `json:"check,omitempty"`
}

// ModelTier is one model a run can use. Tiers are listed cheapest first; a run that fails or makes no progress is
// retried one tier up, so a cheap model costs at most a retry, never a worse result.
type ModelTier struct {
	Name   string `json:"name"`
	Model  string `json:"model"`            // kiro-cli --model; "auto" is Kiro's own routing
	Effort string `json:"effort,omitempty"` // kiro-cli --effort; empty leaves the model's default
}

// ModelPolicy picks a tier per run. Use maps "role:mode", "role" or "mode" to a tier name (most specific wins);
// anything else gets Default.
type ModelPolicy struct {
	Tiers   []ModelTier       `json:"tiers"`
	Use     map[string]string `json:"use,omitempty"`
	Default string            `json:"default"`
}

func (m *ModelPolicy) tierIndex(name string) int {
	for i, t := range m.Tiers {
		if t.Name == name {
			return i
		}
	}
	return -1
}

// pick returns the tier for a run of agent in mode after `failures` failed or unchanged runs on the same work.
func (m *ModelPolicy) pick(agent, mode string, failures int) ModelTier {
	if m == nil || len(m.Tiers) == 0 {
		return ModelTier{}
	}
	name := m.Default
	for _, k := range []string{agent + ":" + mode, agent, mode} {
		if v, ok := m.Use[k]; ok {
			name = v
			break
		}
	}
	i := m.tierIndex(name)
	if i < 0 {
		i = len(m.Tiers) - 1
	}
	if failures > 0 {
		i += failures
	}
	if i >= len(m.Tiers) {
		i = len(m.Tiers) - 1
	}
	return m.Tiers[i]
}

func (m *ModelPolicy) validate() error {
	if len(m.Tiers) == 0 {
		return fmt.Errorf("models: at least one tier is required")
	}
	seen := map[string]bool{}
	for _, t := range m.Tiers {
		if t.Name == "" || t.Model == "" {
			return fmt.Errorf("models: every tier needs a name and a model")
		}
		if seen[t.Name] {
			return fmt.Errorf("models: tier %q is declared twice", t.Name)
		}
		seen[t.Name] = true
	}
	if !seen[m.Default] {
		return fmt.Errorf("models: default tier %q is not declared", m.Default)
	}
	for k, v := range m.Use {
		if !seen[v] {
			return fmt.Errorf("models: use[%q] names tier %q, which is not declared", k, v)
		}
	}
	return nil
}

type Preset struct {
	Name            string      `json:"name"`
	Title           string      `json:"title"`
	Description     string      `json:"description"`
	Template        string      `json:"template"`   // folder copied into a new project, relative to the hive; "." is the hive itself
	KiroAgents      string      `json:"kiroAgents"` // folder linked as the project's .kiro/agents, relative to the hive
	Database        bool        `json:"database"`   // the project gets a database in the shared Postgres
	Setup           [][]string  `json:"setup"`      // commands run in a new project, in order
	Router          string      `json:"router"`     // plans goals, answers questions, approves
	Executor        string      `json:"executor"`   // carries out the user's reply to an escalation; may be empty
	ReviewGate      *ReviewGate `json:"reviewGate,omitempty"`
	BlockersFrom    string      `json:"blockersFrom,omitempty"` // blocked_by is enforced from this stage on
	DefaultPipeline string      `json:"defaultPipeline"`
	Pipelines       []*Pipeline `json:"pipelines"`
	// Media lists the folders whose screenshots and other media are kept out of git and listed in
	// docs/media-index.md at every checkpoint commit. The template's .gitignore must ignore them.
	Media []string `json:"media,omitempty"`
	// Uploads are the file slots the monitor offers (a thesis, a formatting guideline). UploadGoal is the goal it
	// suggests once files are in.
	Uploads    []UploadSlot `json:"uploads,omitempty"`
	UploadGoal *UploadGoal  `json:"uploadGoal,omitempty"`
	// Outputs are folders the monitor lists in an Output tab, with a preview and a download for each file.
	Outputs []OutputSlot `json:"outputs,omitempty"`
	// Overlay is a folder copied over the template, relative to the hive: a preset that reuses another template
	// and adds or replaces a few files. Optional.
	Overlay string `json:"overlay,omitempty"`
	// RouterEscalations lists escalation codes (E9, ...) whose reply goes to the router instead of the executor,
	// like the mockup review E8. Optional.
	RouterEscalations []string `json:"routerEscalations,omitempty"`
	// Models chooses the model per run (Kiro runner only). Absent means every run uses the CLI's default.
	Models *ModelPolicy `json:"models,omitempty"`
	// Gates are checks the scheduler runs in Go before an item moves on (gates.go). Optional.
	Gates []StageGate `json:"gates,omitempty"`
}

var escalationCode = regexp.MustCompile(`^E[0-9]{1,2}$`)

// answersToRouter reports whether the user's reply to this escalation goes to the router: the mockup review E8
// always does, and so does any code the preset lists.
func (p *Preset) answersToRouter(escalation string) bool {
	if strings.HasPrefix(escalation, "E8") {
		return true
	}
	for _, c := range p.RouterEscalations {
		if strings.HasPrefix(escalation, c+":") || escalation == c {
			return true
		}
	}
	return false
}

func (p *Preset) pipeline(name string) *Pipeline {
	for _, pl := range p.Pipelines {
		if pl.Name == name {
			return pl
		}
	}
	return nil
}

func (p *Preset) defPipeline() *Pipeline { return p.pipeline(p.DefaultPipeline) }

// pipelineNames lists pipelines in the order the preset declares them.
func (p *Preset) pipelineNames() []string {
	out := make([]string, len(p.Pipelines))
	for i, pl := range p.Pipelines {
		out[i] = pl.Name
	}
	return out
}

// pipelineOf is the pipeline an item runs in. An item without a kind, or with an unknown one, uses the default.
func (p *Preset) pipelineOf(it Item) *Pipeline {
	if pl := p.pipeline(it.Kind); pl != nil {
		return pl
	}
	return p.defPipeline()
}

// allStages is every stage any pipeline uses. The default pipeline sets the order; a stage only another pipeline
// has goes right after the stage before it in that pipeline, so the monitor's rail reads in work order.
func (p *Preset) allStages() []string {
	return mergeStages(p.defPipeline().Stages, p.Pipelines)
}

func mergeStages(base []string, pipelines []*Pipeline) []string {
	out := append([]string{}, base...)
	at := func(s string) int {
		for i, x := range out {
			if x == s {
				return i
			}
		}
		return -1
	}
	for _, pl := range pipelines {
		for i, s := range pl.Stages {
			if at(s) >= 0 {
				continue
			}
			pos := len(out)
			if i > 0 {
				if j := at(pl.Stages[i-1]); j >= 0 {
					pos = j + 1
				}
			}
			out = append(out[:pos], append([]string{s}, out[pos:]...)...)
		}
	}
	return out
}

// stageIndex is the position of a stage in the default pipeline, or -1.
func (p *Preset) stageIndex(stage string) int {
	for i, s := range p.defPipeline().Stages {
		if s == stage {
			return i
		}
	}
	return -1
}

func (p *Preset) validate() error {
	if !presetName.MatchString(p.Name) {
		return fmt.Errorf("name %q must be lowercase letters, digits and hyphens", p.Name)
	}
	if p.Title == "" || p.Template == "" || p.KiroAgents == "" || p.Router == "" {
		return fmt.Errorf("title, template, kiroAgents and router are required")
	}
	if len(p.Pipelines) == 0 {
		return fmt.Errorf("at least one pipeline is required")
	}
	names := map[string]bool{}
	for _, pl := range p.Pipelines {
		if !pipelineName.MatchString(pl.Name) {
			return fmt.Errorf("pipeline name %q is invalid", pl.Name)
		}
		if names[pl.Name] {
			return fmt.Errorf("pipeline %q is declared twice", pl.Name)
		}
		names[pl.Name] = true
		if len(pl.Stages) < 2 || pl.Stages[len(pl.Stages)-1] != "done" {
			return fmt.Errorf("pipeline %q needs at least two stages and must end with done", pl.Name)
		}
		switch pl.Plan {
		case "router":
			if strings.TrimSpace(pl.PlanTask) == "" {
				return fmt.Errorf("pipeline %q: plan router needs planTask", pl.Name)
			}
		case "direct":
			if pl.Start == nil || !contains(pl.Stages, pl.Start.Stage) || len(pl.Start.Owners) == 0 {
				return fmt.Errorf("pipeline %q: plan direct needs start with a stage of the pipeline and owners", pl.Name)
			}
			defaults := 0
			for _, o := range pl.Start.Owners {
				if o.Default {
					defaults++
				}
			}
			if defaults != 1 {
				return fmt.Errorf("pipeline %q: exactly one start owner must be the default", pl.Name)
			}
		default:
			return fmt.Errorf("pipeline %q: plan must be router or direct", pl.Name)
		}
	}
	if p.defPipeline() == nil {
		return fmt.Errorf("defaultPipeline %q is not declared", p.DefaultPipeline)
	}
	if g := p.ReviewGate; g != nil {
		if g.Role == "" || !contains(p.allStages(), g.Stage) {
			return fmt.Errorf("reviewGate needs a role and a stage some pipeline uses")
		}
		if g.Check != "" && g.Check != "design-research" {
			return fmt.Errorf("reviewGate check %q is unknown", g.Check)
		}
	}
	for _, g := range p.Gates {
		if err := g.validate(p); err != nil {
			return err
		}
	}
	if p.Models != nil {
		if err := p.Models.validate(); err != nil {
			return err
		}
	}
	if p.BlockersFrom != "" && p.stageIndex(p.BlockersFrom) < 0 {
		return fmt.Errorf("blockersFrom %q is not a stage of the default pipeline", p.BlockersFrom)
	}
	for _, step := range p.Setup {
		if len(step) == 0 {
			return fmt.Errorf("a setup step is empty")
		}
	}
	if p.Overlay != "" {
		c := filepath.ToSlash(filepath.Clean(p.Overlay))
		if filepath.IsAbs(p.Overlay) || c == "." || c == ".." || strings.HasPrefix(c, "../") {
			return fmt.Errorf("overlay %q must be a folder inside the hive", p.Overlay)
		}
	}
	for _, code := range p.RouterEscalations {
		if !escalationCode.MatchString(code) {
			return fmt.Errorf("routerEscalations: %q is not an escalation code like E9", code)
		}
	}
	seen := map[string]bool{}
	for _, u := range p.Uploads {
		if err := u.validate(); err != nil {
			return err
		}
		if seen[u.Name] {
			return fmt.Errorf("upload slot %q is declared twice", u.Name)
		}
		seen[u.Name] = true
	}
	seenOut := map[string]bool{}
	for _, o := range p.Outputs {
		if err := o.validate(); err != nil {
			return err
		}
		if seenOut[o.Name] {
			return fmt.Errorf("output slot %q is declared twice", o.Name)
		}
		seenOut[o.Name] = true
	}
	if g := p.UploadGoal; g != nil {
		if len(p.Uploads) == 0 || strings.TrimSpace(g.Text) == "" || p.pipeline(g.Mode) == nil {
			return fmt.Errorf("uploadGoal needs upload slots, a text and a pipeline of this preset")
		}
	}
	return nil
}

// loadPreset reads presets/<name>/preset.json from the hive.
func loadPreset(hive, name string) (*Preset, error) {
	if !presetName.MatchString(name) {
		return nil, fmt.Errorf("bad preset name %q", name)
	}
	b, err := os.ReadFile(filepath.Join(hive, "presets", name, "preset.json"))
	if err != nil {
		return nil, err
	}
	var p Preset
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("presets/%s/preset.json: %w", name, err)
	}
	// A field this build does not know is a warning, not an error: preset files are read live, so a newer
	// preset must not break a hive that is still running the older binary. A typo still shows in the log.
	strict := json.NewDecoder(bytes.NewReader(b))
	strict.DisallowUnknownFields()
	if err := strict.Decode(&Preset{}); err != nil {
		warnOnce("preset:"+name+":"+err.Error(), fmt.Sprintf("presets/%s/preset.json: %v (ignored)", name, err))
	}
	if p.Name != name {
		return nil, fmt.Errorf("presets/%s/preset.json: name is %q, the folder is %q", name, p.Name, name)
	}
	if err := p.validate(); err != nil {
		return nil, fmt.Errorf("presets/%s/preset.json: %w", name, err)
	}
	return &p, nil
}

// listPresets returns every valid preset in the hive, sorted by name. Invalid ones are returned as errors by name.
func listPresets(hive string) ([]*Preset, map[string]error) {
	ents, _ := os.ReadDir(filepath.Join(hive, "presets"))
	var out []*Preset
	bad := map[string]error{}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		p, err := loadPreset(hive, e.Name())
		if err != nil {
			bad[e.Name()] = err
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, bad
}

var warned sync.Map

func warnOnce(key, msg string) {
	if _, seen := warned.LoadOrStore(key, true); !seen {
		log.Print(msg)
	}
}

// hiveDir is where defaultPreset reads the built-in preset. main sets it to the repository root.
var hiveDir = "../.."

var (
	defaultOnce   sync.Once
	defaultLoaded *Preset
)

// defaultPreset is the software-engineering preset. A Sched starts with it until the Manager gives it the
// project's own, so a Sched built without a Manager (tests, older callers) behaves as it always did.
func defaultPreset() *Preset {
	defaultOnce.Do(func() {
		p, err := loadPreset(hiveDir, defaultPresetName)
		if err != nil {
			panic(fmt.Sprintf("the built-in preset cannot be loaded from %s: %v", hiveDir, err))
		}
		defaultLoaded = p
	})
	return defaultLoaded
}

// pickOwner chooses who starts a directly planned item. The rule with the most keyword matches wins, a tie goes to
// the default rule. A role that does not exist falls back to the default, then to any existing owner, then to the router.
func (p *Preset) pickOwner(text string, rules []OwnerRule, roles map[string]bool) string {
	var best *OwnerRule
	bestScore := -1
	for i := range rules {
		r := &rules[i]
		score := 0
		if len(r.Keywords) > 0 {
			q := make([]string, len(r.Keywords))
			for j, k := range r.Keywords {
				q[j] = regexp.QuoteMeta(k)
			}
			score = len(regexp.MustCompile(`(?i)\b(`+strings.Join(q, "|")+`)\b`).FindAllString(text, -1))
		}
		if score > bestScore || (score == bestScore && r.Default) {
			best, bestScore = r, score
		}
	}
	if best != nil && roles[best.Role] {
		return best.Role
	}
	for _, r := range rules {
		if r.Default && roles[r.Role] {
			return r.Role
		}
	}
	for _, r := range rules {
		if roles[r.Role] {
			return r.Role
		}
	}
	return p.Router
}
