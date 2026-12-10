package claude

import (
	"slices"
	"strings"
	"testing"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
)

func TestBuildEnvSetsDXCPhaseAndClaudeConfigDir(t *testing.T) {
	base := []string{"PATH=/usr/bin", "DXC_PHASE=review", "HOME=/home/agent"}
	tmpDir := t.TempDir()
	got := BuildEnv(base, config.PhaseImplement, tmpDir)

	if slices.Contains(got, "DXC_PHASE=review") {
		t.Fatalf("expected old DXC_PHASE to be replaced, got %v", got)
	}

	if !slices.Contains(got, "DXC_PHASE=implement") {
		t.Fatalf("expected DXC_PHASE=implement in env, got %v", got)
	}

	var hasClaudeConfig bool

	for _, e := range got {
		if strings.HasPrefix(e, "CLAUDE_CONFIG_DIR=") {
			hasClaudeConfig = true

			break
		}
	}

	if !hasClaudeConfig {
		t.Fatalf("expected CLAUDE_CONFIG_DIR in env, got %v", got)
	}
}

func TestBuildArgsOmitPrompt(t *testing.T) {
	req := harness.SessionRequest{
		Phase:  config.PhaseSpec,
		Model:  "claude-sonnet-4-5",
		Effort: "high",
	}
	args := BuildArgs(req, "cl-sess-1")
	joined := strings.Join(args, " ")

	if !strings.Contains(joined, "--model claude-sonnet-4-5") {
		t.Fatalf("expected model in args: %s", joined)
	}

	if !strings.Contains(joined, "--effort high") {
		t.Fatalf("expected effort in args: %s", joined)
	}

	if !strings.Contains(joined, "--resume cl-sess-1") {
		t.Fatalf("expected resume in args: %s", joined)
	}
	// Verify prompt is not in args when not passed
	if strings.Contains(joined, "my-prompt") {
		t.Fatalf("expected prompt omitted from args, got %s", joined)
	}
}

func TestParseStreamToolCallIDAndIsError(t *testing.T) {
	input := strings.Join([]string{
		`{"type":"assistant","session_id":"cl-1","message":{"content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"false"}}]}}`,
		`{"type":"user","session_id":"cl-1","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1","is_error":true,"content":"command failed"}]}}`,
		`{"type":"assistant","session_id":"cl-1","message":{"content":[{"type":"tool_use","id":"toolu_2","name":"Read","input":{"path":"a.go"}}]}}`,
		`{"type":"user","session_id":"cl-1","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_2","is_error":false,"content":"ok"}]}}`,
	}, "\n")

	ch := make(chan harness.Event, 8)
	ParseStream(strings.NewReader(input), config.PhaseImplement, ch)
	close(ch)

	var events []harness.Event
	for ev := range ch {
		events = append(events, ev)
	}

	if len(events) != 4 {
		t.Fatalf("expected 4 events, got %d", len(events))
	}

	if events[0].Type != harness.EventToolCall || events[0].ToolCallID != "toolu_1" || events[0].ToolName != "Bash" {
		t.Fatalf("unexpected event 0: %+v", events[0])
	}

	if events[1].Type != harness.EventError || events[1].ToolCallID != "toolu_1" || events[1].ToolName != "Bash" || events[1].Error != "command failed" {
		t.Fatalf("unexpected event 1: %+v", events[1])
	}

	if events[2].Type != harness.EventToolCall || events[2].ToolCallID != "toolu_2" || events[2].ToolName != "Read" {
		t.Fatalf("unexpected event 2: %+v", events[2])
	}

	if events[3].Type != harness.EventToolResult || events[3].ToolCallID != "toolu_2" || events[3].ToolName != "Read" || events[3].ToolOut != "ok" {
		t.Fatalf("unexpected event 3: %+v", events[3])
	}
}
