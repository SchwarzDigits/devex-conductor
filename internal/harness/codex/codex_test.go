package codex

import (
	"slices"
	"strings"
	"testing"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
)

func TestBuildEnvSetsDXCPhase(t *testing.T) {
	base := []string{"PATH=/usr/bin", "DXC_PHASE=review", "HOME=/home/agent"}
	got := BuildEnv(base, config.PhaseImplement)

	if slices.Contains(got, "DXC_PHASE=review") {
		t.Fatalf("expected old DXC_PHASE to be replaced, got %v", got)
	}

	if !slices.Contains(got, "DXC_PHASE=implement") {
		t.Fatalf("expected DXC_PHASE=implement in env, got %v", got)
	}

	if !slices.Contains(got, "PATH=/usr/bin") || !slices.Contains(got, "HOME=/home/agent") {
		t.Fatalf("expected existing env vars preserved, got %v", got)
	}
}

func TestBuildArgsDefaults(t *testing.T) {
	req := harness.SessionRequest{
		Phase:  config.PhaseImplement,
		Model:  "gpt-5.3-codex",
		Effort: "high",
	}
	args := BuildArgs(req, "thread-123")
	joined := strings.Join(args, " ")

	for _, want := range []string{
		"exec resume thread-123",
		"--profile dxc-implement",
		"--json",
		"--model gpt-5.3-codex",
		"-c model_reasoning_effort=high",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in args %v", want, args)
		}
	}
}

func TestBuildEnvSetsCodexConfigDir(t *testing.T) {
	base := []string{"PATH=/usr/bin"}
	tmpDir := t.TempDir()
	got := BuildEnv(base, config.PhaseSpec, tmpDir)

	var hasCodexConfig bool

	for _, e := range got {
		if strings.HasPrefix(e, "CODEX_CONFIG_DIR=") {
			hasCodexConfig = true

			break
		}
	}

	if !hasCodexConfig {
		t.Fatalf("expected CODEX_CONFIG_DIR in env, got %v", got)
	}
}

func TestBuildArgsOmitPrompt(t *testing.T) {
	req := harness.SessionRequest{
		Phase:  config.PhaseReview,
		Model:  "gpt-5.3-codex",
		Effort: "medium",
	}
	args := BuildArgs(req, "th-99")

	joined := strings.Join(args, " ")
	if strings.Contains(joined, "do work") {
		t.Fatalf("expected prompt omitted when not provided, got %s", joined)
	}

	if !strings.Contains(joined, "--profile dxc-review") {
		t.Fatalf("expected --profile dxc-review in args: %s", joined)
	}
}
