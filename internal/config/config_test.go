package config

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestParseYAML(t *testing.T) {
	raw := `
max_iterations: 3
phases:
  spec:
    harness: claude
    agent: dxc-spec
    model: claude-sonnet-4-5
    effort: high
  verify:
    enabled: true
    commands: ["golangci-lint run", "go test ./..."]
  coverage:
    enabled: false
  finalize:
    mode: commit
`

	cfg := Default()
	if err := ParseYAML(raw, &cfg); err != nil {
		t.Fatalf("ParseYAML failed: %v", err)
	}

	if cfg.MaxIterations != 3 {
		t.Fatalf("expected max_iterations=3, got %d", cfg.MaxIterations)
	}

	if cfg.Phases[PhaseSpec].Harness != "claude" {
		t.Fatalf("expected spec harness=claude, got %q", cfg.Phases[PhaseSpec].Harness)
	}

	if len(cfg.Phases[PhaseVerify].Commands) != 2 {
		t.Fatalf("expected 2 verify commands, got %v", cfg.Phases[PhaseVerify].Commands)
	}

	if cfg.Phases[PhaseCoverage].IsEnabled(true) {
		t.Fatalf("expected coverage enabled=false")
	}

	if cfg.Phases[PhaseFinalize].Mode != "commit" {
		t.Fatalf("expected finalize mode=commit, got %q", cfg.Phases[PhaseFinalize].Mode)
	}
}

func TestParseYAMLLegacyDeliverAlias(t *testing.T) {
	raw := `
phases:
  deliver:
    mode: pr
`

	cfg := Default()
	if err := ParseYAML(raw, &cfg); err != nil {
		t.Fatalf("ParseYAML failed for legacy deliver alias: %v", err)
	}

	if cfg.Phases[PhaseFinalize].Mode != "pr" {
		t.Fatalf("expected finalize mode=pr from legacy deliver alias, got %q", cfg.Phases[PhaseFinalize].Mode)
	}

	if _, exists := cfg.Phases[PhaseDeliver]; exists {
		t.Fatalf("expected legacy deliver key to be normalized into finalize")
	}
}

func TestParseYAMLValidation(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{"unknown top field", "unknown_key: true\n"},
		{"unknown phase field", "phases:\n  spec:\n    bogus: 1\n"},
		{"invalid phase", "phases:\n  bogus:\n    harness: opencode\n"},
		{"invalid effort", "phases:\n  spec:\n    effort: extreme\n"},
		{"invalid harness", "phases:\n  spec:\n    harness: unknown\n"},
		{"invalid finalize mode", "phases:\n  finalize:\n    mode: push\n"},
		{"invalid legacy deliver mode", "phases:\n  deliver:\n    mode: push\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			if err := ParseYAML(tc.yaml, &cfg); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestDetectVerifyCommands(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cmds := DetectVerifyCommands(dir)
	if len(cmds) != 2 || cmds[0] != "go vet ./..." {
		t.Fatalf("unexpected detected commands: %v", cmds)
	}

	nodeDir := t.TempDir()

	pkg := `{"name":"app","scripts":{"lint":"eslint .","test":"vitest"}}`
	if err := os.WriteFile(filepath.Join(nodeDir, "package.json"), []byte(pkg), 0o644); err != nil {
		t.Fatal(err)
	}

	nodeCmds := DetectVerifyCommands(nodeDir)
	if len(nodeCmds) != 3 || nodeCmds[0] != "npm run lint" || nodeCmds[1] != "npm audit --audit-level=high" || nodeCmds[2] != "npm test" {
		t.Fatalf("unexpected node commands: %v", nodeCmds)
	}
}

func TestDetectVerifyCommandsWithGovulncheck(t *testing.T) {
	binDir := t.TempDir()

	vulnPath := filepath.Join(binDir, "govulncheck")
	if err := os.WriteFile(vulnPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cmds := DetectVerifyCommands(dir)
	if len(cmds) != 3 || cmds[0] != "govulncheck ./..." || cmds[1] != "go vet ./..." || cmds[2] != "go test ./..." {
		t.Fatalf("expected govulncheck + go vet + go test, got %v", cmds)
	}
}

func TestDefaultPhaseEfforts(t *testing.T) {
	cfg := Default()

	expected := map[PhaseName]string{
		PhaseSpec:      "high",
		PhaseImplement: "low",
		PhaseReview:    "medium",
		PhaseCoverage:  "medium",
	}
	for phase, want := range expected {
		if got := cfg.Phases[phase].Effort; got != want {
			t.Fatalf("phase %s effort = %q, want %q", phase, got, want)
		}
	}
}

func TestCleanupArtifactsConfig(t *testing.T) {
	cfg := Default()
	if !cfg.ShouldCleanupArtifacts() {
		t.Fatal("expected ShouldCleanupArtifacts() to default to true")
	}

	if err := ParseYAML("cleanup_artifacts: false\n", &cfg); err != nil {
		t.Fatalf("ParseYAML failed: %v", err)
	}

	if cfg.ShouldCleanupArtifacts() {
		t.Fatal("expected ShouldCleanupArtifacts() to be false after override")
	}

	if err := ParseYAML("cleanup_artifacts: true\n", &cfg); err != nil {
		t.Fatalf("ParseYAML failed: %v", err)
	}

	if !cfg.ShouldCleanupArtifacts() {
		t.Fatal("expected ShouldCleanupArtifacts() to be true after override")
	}
}

func TestMetadataAndFinalizeDefaultsAndValidation(t *testing.T) {
	cfg := Default()

	meta := cfg.Phases[PhaseMetadata]
	if meta.Harness != "opencode" || meta.Effort != "low" || meta.Agent != "" {
		t.Fatalf("unexpected PhaseMetadata defaults: %+v", meta)
	}

	fin := cfg.Phases[PhaseFinalize]
	if fin.Harness != "opencode" || fin.Effort != "low" || fin.Agent != "" || fin.Mode != "message" || !fin.IsEnabled(false) {
		t.Fatalf("unexpected PhaseFinalize defaults: %+v", fin)
	}

	for _, phase := range []PhaseName{PhaseMetadata, PhaseFinalize} {
		bad := Default()
		pc := bad.Phases[phase]
		pc.Harness = "unknown-harness"

		bad.Phases[phase] = pc
		if err := Validate(bad); err == nil {
			t.Fatalf("expected Validate to reject unsupported harness on %s", phase)
		}
	}
}

func TestOrderPhasesMappingNode(t *testing.T) {
	input := `
phases:
  finalize:
    effort: low
    harness: opencode
  implement:
    model: m1
    harness: opencode
    agent: dxc/implement
  metadata:
    effort: low
    harness: opencode
  spec:
    harness: opencode
  review:
    harness: opencode
  verify:
    command: go test ./...
  coverage:
    command: go test -cover ./...
`

	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(input), &doc); err != nil {
		t.Fatalf("yaml.Unmarshal failed: %v", err)
	}

	if len(doc.Content) == 0 {
		t.Fatal("expected document content")
	}

	root := doc.Content[0]

	var phasesNode *yaml.Node

	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "phases" {
			phasesNode = root.Content[i+1]

			break
		}
	}

	if phasesNode == nil {
		t.Fatal("phases node not found")
	}

	OrderPhasesMappingNode(phasesNode)

	wantPhases := []string{"metadata", "spec", "implement", "review", "verify", "coverage", "finalize"}

	var (
		gotPhases []string
		implNode  *yaml.Node
	)

	for i := 0; i+1 < len(phasesNode.Content); i += 2 {
		key := phasesNode.Content[i].Value

		gotPhases = append(gotPhases, key)
		if key == "implement" {
			implNode = phasesNode.Content[i+1]
		}
	}

	if len(gotPhases) != len(wantPhases) {
		t.Fatalf("expected %d phases, got %v", len(wantPhases), gotPhases)
	}

	for i, w := range wantPhases {
		if gotPhases[i] != w {
			t.Fatalf("phase order mismatch at %d: got %v, want %v", i, gotPhases, wantPhases)
		}
	}

	if implNode == nil {
		t.Fatal("implement node not found")
	}

	wantFields := []string{"harness", "agent", "model"}

	var gotFields []string
	for i := 0; i+1 < len(implNode.Content); i += 2 {
		gotFields = append(gotFields, implNode.Content[i].Value)
	}

	for i, w := range wantFields {
		if gotFields[i] != w {
			t.Fatalf("implement field order mismatch at %d: got %v, want %v", i, gotFields, wantFields)
		}
	}
}
