package pi

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
)

func TestResolveToolsMetadataAndFinalize(t *testing.T) {
	if got := resolveTools("", config.PhaseMetadata, ""); got != "" {
		t.Fatalf("expected empty tools for metadata, got %q", got)
	}

	if got := resolveTools("", config.PhaseFinalize, ""); got != "read,grep,find,ls" {
		t.Fatalf("expected read-only tools for finalize, got %q", got)
	}
}

func TestBuildEnvSetsDXCPhase(t *testing.T) {
	base := []string{"PATH=/usr/bin", "DXC_PHASE=review", "HOME=/home/agent"}
	got := BuildEnv(base, config.PhaseSpec)

	if slices.Contains(got, "DXC_PHASE=review") {
		t.Fatalf("expected old DXC_PHASE to be replaced, got %v", got)
	}

	if !slices.Contains(got, "DXC_PHASE=spec") {
		t.Fatalf("expected DXC_PHASE=spec in env, got %v", got)
	}

	if !slices.Contains(got, "PATH=/usr/bin") || !slices.Contains(got, "HOME=/home/agent") {
		t.Fatalf("expected existing env vars preserved, got %v", got)
	}
}

func TestBuildEnvSetsPiConfigDir(t *testing.T) {
	base := []string{"PATH=/usr/bin"}
	tmpDir := t.TempDir()
	got := BuildEnv(base, config.PhaseSpec, tmpDir)

	var hasPiConfig bool

	for _, e := range got {
		if strings.HasPrefix(e, "PI_CONFIG_DIR=") {
			hasPiConfig = true

			break
		}
	}

	if !hasPiConfig {
		t.Fatalf("expected PI_CONFIG_DIR in env, got %v", got)
	}
}

func TestBuildArgsDefaults(t *testing.T) {
	workDir := t.TempDir()

	extDir := filepath.Join(workDir, ".pi", "extensions")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatal(err)
	}

	extPath := filepath.Join(extDir, "dxc-guard.ts")
	if err := os.WriteFile(extPath, []byte("// guard\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	req := harness.SessionRequest{
		Phase:   config.PhaseReview,
		WorkDir: workDir,
		Model:   "claude-sonnet-4-5",
		Effort:  "medium",
	}
	args := BuildArgs(req, "sess-123")
	joined := strings.Join(args, " ")

	for _, want := range []string{
		"--mode rpc",
		"--tools read,grep,find,ls",
		"-e " + extPath,
		"--model claude-sonnet-4-5",
		"--thinking medium",
		"--session sess-123",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in args %v", want, args)
		}
	}
}

func TestBuildRPCPrompt(t *testing.T) {
	b, err := BuildRPCPrompt("hello")
	if err != nil {
		t.Fatalf("BuildRPCPrompt failed: %v", err)
	}

	got := string(b)
	if !strings.HasSuffix(got, "\n") || !strings.Contains(got, `"type":"prompt"`) || !strings.Contains(got, `"message":"hello"`) {
		t.Fatalf("unexpected RPC prompt: %q", got)
	}
}

func TestParseStream(t *testing.T) {
	input := strings.Join([]string{
		`{"type":"text_delta","sessionId":"pi-abc","text":"hi"}`,
		`{"type":"tool_execution_start","toolName":"read","args":{"path":"a.go"}}`,
		`{"type":"tool_execution_end","toolName":"read","result":"ok"}`,
		`{"type":"turn_end","usage":{"input":10,"output":5,"cacheRead":2,"cacheWrite":1,"costUsd":0.01}}`,
		`{"type":"agent_end"}`,
	}, "\n")

	ch := make(chan harness.Event, 16)
	sid := parseStreamWithSession(strings.NewReader(input), config.PhaseSpec, ch)
	close(ch)

	if sid != "pi-abc" {
		t.Fatalf("expected sessionId pi-abc, got %q", sid)
	}

	var events []harness.Event
	for ev := range ch {
		events = append(events, ev)
	}

	if len(events) != 4 {
		t.Fatalf("expected 4 events, got %d", len(events))
	}

	if events[0].Type != harness.EventTextDelta || events[1].Type != harness.EventToolCall || events[2].Type != harness.EventToolResult || events[3].Type != harness.EventTokenUsage {
		t.Fatalf("unexpected event types: %+v", events)
	}
}

func TestParseStreamToolCallIDAndIsError(t *testing.T) {
	input := strings.Join([]string{
		`{"type":"tool_execution_start","toolCallId":"pi-call-1","toolName":"bash","args":{"command":"false"}}`,
		`{"type":"tool_execution_end","toolCallId":"pi-call-1","toolName":"bash","isError":true,"result":"exit 1"}`,
	}, "\n")

	ch := make(chan harness.Event, 8)
	ParseStream(strings.NewReader(input), config.PhaseImplement, ch)
	close(ch)

	var events []harness.Event
	for ev := range ch {
		events = append(events, ev)
	}

	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}

	if events[0].Type != harness.EventToolCall || events[0].ToolCallID != "pi-call-1" || events[0].ToolName != "bash" {
		t.Fatalf("unexpected event 0: %+v", events[0])
	}

	if events[1].Type != harness.EventError || events[1].ToolCallID != "pi-call-1" || events[1].ToolName != "bash" || events[1].Error != `"exit 1"` {
		t.Fatalf("unexpected event 1: %+v", events[1])
	}
}

func TestBuildArgsHonorsCustomAgent(t *testing.T) {
	workDir := t.TempDir()
	piDir := filepath.Join(workDir, ".pi")

	promptsDir := filepath.Join(piDir, "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(piDir, "dxc-profiles.json"), []byte(`{
		"profiles": {
			"custom-reviewer": {"tools": "read,grep", "prompt": "prompts/custom-profile.md"},
			"dxc-review": {"tools": "read,grep,find,ls"}
		}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	customPrompt := filepath.Join(promptsDir, "custom-profile.md")
	if err := os.WriteFile(customPrompt, []byte("custom"), 0o644); err != nil {
		t.Fatal(err)
	}

	args := BuildArgs(harness.SessionRequest{
		WorkDir: workDir,
		Phase:   config.PhaseReview,
		Agent:   "custom-reviewer",
	}, "")

	if !slices.Contains(args, "--tools") || !slices.Contains(args, "read,grep") {
		t.Fatalf("expected custom profile tools in args, got %v", args)
	}

	if !slices.Contains(args, "--system-prompt") || !slices.Contains(args, customPrompt) {
		t.Fatalf("expected custom profile prompt %q in args, got %v", customPrompt, args)
	}
}

func TestBuildArgsFallsBackToPhaseDefault(t *testing.T) {
	workDir := t.TempDir()

	promptsDir := filepath.Join(workDir, ".pi", "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	phasePrompt := filepath.Join(promptsDir, "dxc-implement.md")
	if err := os.WriteFile(phasePrompt, []byte("implement"), 0o644); err != nil {
		t.Fatal(err)
	}

	args := BuildArgs(harness.SessionRequest{
		WorkDir: workDir,
		Phase:   config.PhaseImplement,
		Agent:   "nonexistent-agent",
	}, "")

	if !slices.Contains(args, "--tools") || !slices.Contains(args, "read,grep,find,ls,bash,edit,write") {
		t.Fatalf("expected phase fallback tools in args, got %v", args)
	}

	if !slices.Contains(args, "--system-prompt") || !slices.Contains(args, phasePrompt) {
		t.Fatalf("expected phase fallback prompt %q in args, got %v", phasePrompt, args)
	}
}
