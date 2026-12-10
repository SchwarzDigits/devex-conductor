package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"
)

type PhaseName string

const (
	PhaseMetadata  PhaseName = "metadata"
	PhaseSpec      PhaseName = "spec"
	PhaseImplement PhaseName = "implement"
	PhaseReview    PhaseName = "review"
	PhaseVerify    PhaseName = "verify"
	PhaseCoverage  PhaseName = "coverage"
	PhaseFinalize  PhaseName = "finalize"
	PhaseDeliver   PhaseName = "deliver" // Deprecated alias for PhaseFinalize
)

// WorkflowPhaseOrder defines the canonical execution and serialization order for phases.
var WorkflowPhaseOrder = []PhaseName{
	PhaseMetadata,
	PhaseSpec,
	PhaseImplement,
	PhaseReview,
	PhaseVerify,
	PhaseCoverage,
	PhaseFinalize,
}

var validPhases = []PhaseName{
	PhaseMetadata,
	PhaseSpec,
	PhaseImplement,
	PhaseReview,
	PhaseVerify,
	PhaseCoverage,
	PhaseFinalize,
}

var (
	validEfforts       = []string{"low", "medium", "high"}
	validFinalizeModes = []string{"message", "commit", "pr", "none"}
	validHarnesses     = []string{"opencode", "claude", "codex", "pi"}
)

type PhaseConfig struct {
	Enabled  *bool    `json:"enabled,omitempty" yaml:"enabled"`
	Harness  string   `json:"harness,omitempty" yaml:"harness"`
	Agent    string   `json:"agent,omitempty" yaml:"agent"`
	Model    string   `json:"model,omitempty" yaml:"model"`
	Effort   string   `json:"effort,omitempty" yaml:"effort"`
	Commands []string `json:"commands,omitempty" yaml:"commands"`
	Mode     string   `json:"mode,omitempty" yaml:"mode"`
}

func (p PhaseConfig) IsEnabled(defaultVal bool) bool {
	if p.Enabled == nil {
		return defaultVal
	}

	return *p.Enabled
}

type Config struct {
	MaxIterations    int                       `json:"max_iterations" yaml:"max_iterations"`
	CleanupArtifacts *bool                     `json:"cleanup_artifacts,omitempty" yaml:"cleanup_artifacts"`
	Phases           map[PhaseName]PhaseConfig `json:"phases" yaml:"phases"`
}

func (c Config) ShouldCleanupArtifacts() bool {
	if c.CleanupArtifacts == nil {
		return true
	}

	return *c.CleanupArtifacts
}

func Default() Config {
	return Config{
		MaxIterations:    5,
		CleanupArtifacts: new(true),
		Phases: map[PhaseName]PhaseConfig{
			PhaseMetadata: {
				Harness: "opencode",
				Effort:  "low",
			},
			PhaseSpec: {
				Enabled: new(true),
				Harness: "opencode",
				Effort:  "high",
			},
			PhaseImplement: {
				Enabled: new(true),
				Harness: "opencode",
				Effort:  "low",
			},
			PhaseReview: {
				Enabled: new(true),
				Harness: "opencode",
				Effort:  "medium",
			},
			PhaseVerify: {
				Enabled: new(true),
			},
			PhaseCoverage: {
				Enabled: new(false),
				Harness: "opencode",
				Effort:  "medium",
			},
			PhaseFinalize: {
				Enabled: new(true),
				Harness: "opencode",
				Effort:  "low",
				Mode:    "message",
			},
		},
	}
}

func Load(repoDir string) (Config, error) {
	cfg := Default()
	path := filepath.Join(repoDir, ".dxc.yaml")

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			if len(cfg.Phases[PhaseVerify].Commands) == 0 {
				v := cfg.Phases[PhaseVerify]
				v.Commands = DetectVerifyCommands(repoDir)
				cfg.Phases[PhaseVerify] = v
			}

			return cfg, nil
		}

		return Config{}, fmt.Errorf("read .dxc.yaml: %w", err)
	}

	if err := ParseYAML(string(data), &cfg); err != nil {
		return Config{}, fmt.Errorf("parse .dxc.yaml: %w", err)
	}

	if cfg.MaxIterations <= 0 {
		cfg.MaxIterations = 5
	}

	if len(cfg.Phases[PhaseVerify].Commands) == 0 {
		v := cfg.Phases[PhaseVerify]
		v.Commands = DetectVerifyCommands(repoDir)
		cfg.Phases[PhaseVerify] = v
	}

	return cfg, nil
}

type rawPhaseConfig struct {
	Enabled  *bool    `yaml:"enabled"`
	Harness  *string  `yaml:"harness"`
	Agent    *string  `yaml:"agent"`
	Model    *string  `yaml:"model"`
	Effort   *string  `yaml:"effort"`
	Commands []string `yaml:"commands"`
	Mode     *string  `yaml:"mode"`
}

type rawConfig struct {
	MaxIterations    *int                         `yaml:"max_iterations"`
	CleanupArtifacts *bool                        `yaml:"cleanup_artifacts"`
	Phases           map[PhaseName]rawPhaseConfig `yaml:"phases"`
}

// ParseYAML parses .dxc.yaml using gopkg.in/yaml.v3 with strict field and schema validation.
func ParseYAML(content string, cfg *Config) error {
	if cfg.Phases == nil {
		cfg.Phases = make(map[PhaseName]PhaseConfig)
	}

	var raw rawConfig

	dec := yaml.NewDecoder(yamlStringReader(content))
	dec.KnownFields(true)

	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return err
	}

	if raw.MaxIterations != nil {
		cfg.MaxIterations = *raw.MaxIterations
	}

	if raw.CleanupArtifacts != nil {
		cfg.CleanupArtifacts = raw.CleanupArtifacts
	}

	for name, rp := range raw.Phases {
		if name == PhaseDeliver {
			name = PhaseFinalize
		}

		if !slices.Contains(validPhases, name) {
			return fmt.Errorf("invalid phase name %q", name)
		}

		pc := cfg.Phases[name]
		if rp.Enabled != nil {
			pc.Enabled = rp.Enabled
		}

		if rp.Harness != nil {
			pc.Harness = *rp.Harness
		}

		if rp.Agent != nil {
			pc.Agent = *rp.Agent
		}

		if rp.Model != nil {
			pc.Model = *rp.Model
		}

		if rp.Effort != nil {
			pc.Effort = *rp.Effort
		}

		if rp.Commands != nil {
			pc.Commands = rp.Commands
		}

		if rp.Mode != nil {
			pc.Mode = *rp.Mode
		}

		cfg.Phases[name] = pc
	}

	return Validate(*cfg)
}

// Validate checks schema constraints for phases, effort levels, harnesses, and finalize mode.
func Validate(cfg Config) error {
	if cfg.MaxIterations < 0 {
		return fmt.Errorf("max_iterations must be >= 0, got %d", cfg.MaxIterations)
	}

	for name, pc := range cfg.Phases {
		if !slices.Contains(validPhases, name) {
			return fmt.Errorf("invalid phase name %q", name)
		}

		if pc.Harness != "" && !slices.Contains(validHarnesses, pc.Harness) {
			return fmt.Errorf("phase %s: unsupported harness %q", name, pc.Harness)
		}

		if pc.Effort != "" && !slices.Contains(validEfforts, pc.Effort) {
			return fmt.Errorf("phase %s: invalid effort %q (expected low|medium|high)", name, pc.Effort)
		}

		if name == PhaseFinalize && pc.Mode != "" && !slices.Contains(validFinalizeModes, pc.Mode) {
			return fmt.Errorf("phase finalize: invalid mode %q (expected message|commit|pr|none)", pc.Mode)
		}
	}

	return nil
}

func DetectVerifyCommands(repoDir string) []string {
	if _, err := os.Stat(filepath.Join(repoDir, "go.mod")); err == nil {
		var cmds []string

		if hasGolangciConfig(repoDir) {
			if _, err := exec.LookPath("golangci-lint"); err == nil {
				cmds = append(cmds, "golangci-lint run")
			}
		}

		if _, err := exec.LookPath("govulncheck"); err == nil {
			cmds = append(cmds, "govulncheck ./...")
		}

		cmds = append(cmds, "go vet ./...", "go test ./...")

		return cmds
	}

	if data, err := os.ReadFile(filepath.Join(repoDir, "package.json")); err == nil {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}

		_ = json.Unmarshal(data, &pkg)

		var cmds []string
		if _, ok := pkg.Scripts["lint"]; ok {
			cmds = append(cmds, "npm run lint")
		}

		cmds = append(cmds, "npm audit --audit-level=high", "npm test")

		return cmds
	}

	if _, err := os.Stat(filepath.Join(repoDir, "Cargo.toml")); err == nil {
		return []string{"cargo clippy", "cargo test"}
	}

	return nil
}

func hasGolangciConfig(repoDir string) bool {
	for _, name := range []string{".golangci.yml", ".golangci.yaml", ".golangci.toml", ".golangci.json"} {
		if _, err := os.Stat(filepath.Join(repoDir, name)); err == nil {
			return true
		}
	}

	return false
}

type stringReader struct {
	s string
	i int
}

func yamlStringReader(s string) io.Reader {
	return &stringReader{s: s}
}

func (r *stringReader) Read(p []byte) (int, error) {
	if r.i >= len(r.s) {
		return 0, io.EOF
	}

	n := copy(p, r.s[r.i:])
	r.i += n

	return n, nil
}

// PhaseFieldOrder defines the canonical attribute order within a phase mapping.
var PhaseFieldOrder = []string{
	"enabled",
	"mode",
	"harness",
	"agent",
	"model",
	"effort",
	"commands",
}

// OrderMappingKeys reorders a YAML MappingNode's key-value pairs according to the
// provided key order, appending any remaining keys in their original relative order.
func OrderMappingKeys(node *yaml.Node, order []string) {
	if node == nil || node.Kind != yaml.MappingNode || len(node.Content) < 2 {
		return
	}

	rank := make(map[string]int, len(order))
	for i, k := range order {
		rank[k] = i
	}

	type kvPair struct {
		key *yaml.Node
		val *yaml.Node
		pos int
	}

	pairs := make([]kvPair, 0, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		pairs = append(pairs, kvPair{
			key: node.Content[i],
			val: node.Content[i+1],
			pos: i / 2,
		})
	}

	slices.SortStableFunc(pairs, func(a, b kvPair) int {
		ra, oka := rank[a.key.Value]

		rb, okb := rank[b.key.Value]
		if oka && okb {
			return ra - rb
		}

		if oka {
			return -1
		}

		if okb {
			return 1
		}

		return a.pos - b.pos
	})

	reordered := make([]*yaml.Node, 0, len(node.Content))
	for _, p := range pairs {
		reordered = append(reordered, p.key, p.val)
	}

	node.Content = reordered
}

// OrderPhasesMappingNode reorders a YAML MappingNode representing `phases` into
// WorkflowPhaseOrder and orders each phase's attributes into PhaseFieldOrder.
func OrderPhasesMappingNode(phasesNode *yaml.Node) {
	if phasesNode == nil || phasesNode.Kind != yaml.MappingNode {
		return
	}

	phaseOrder := make([]string, len(WorkflowPhaseOrder))
	for i, p := range WorkflowPhaseOrder {
		phaseOrder[i] = string(p)
	}

	OrderMappingKeys(phasesNode, phaseOrder)

	for i := 1; i < len(phasesNode.Content); i += 2 {
		OrderMappingKeys(phasesNode.Content[i], PhaseFieldOrder)
	}
}
