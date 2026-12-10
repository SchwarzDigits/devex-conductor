package harness_test

import (
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
	"github.com/SchwarzDigits/devex-conductor/internal/harness/claude"
	"github.com/SchwarzDigits/devex-conductor/internal/harness/codex"
	"github.com/SchwarzDigits/devex-conductor/internal/harness/opencode"
	"github.com/SchwarzDigits/devex-conductor/internal/harness/pi"
)

func collect(fn func(chan<- harness.Event)) []harness.Event {
	ch := make(chan harness.Event, 32)
	go func() {
		defer close(ch)

		fn(ch)
	}()

	var out []harness.Event
	for ev := range ch {
		out = append(out, ev)
	}

	return out
}

func TestReplayOpenCode(t *testing.T) {
	fixture := `
data: {"type":"text_delta","text":"hello "}
{"type":"tool_call","part":{"tool":"read","input":"go.mod"}}
{"type":"tool_call","part":{"tool":"grep","input":{"pattern":"main"}}}
{"type":"tool_result","part":{"tool":"read","output":"module dxc"}}
{"type":"step_finish","tokens":{"input":10,"output":5,"cost_usd":0.001}}
{"type":"error","error":"rate limit"}
`

	evs := collect(func(ch chan<- harness.Event) {
		opencode.ParseStream(strings.NewReader(fixture), config.PhaseSpec, ch)
	})
	if len(evs) != 6 {
		t.Fatalf("expected 6 events, got %d: %+v", len(evs), evs)
	}

	for _, ev := range evs {
		if ev.Phase != config.PhaseSpec {
			t.Fatalf("expected phase spec, got %q", ev.Phase)
		}
	}

	if evs[2].ToolArgs != `{"pattern":"main"}` {
		t.Fatalf("expected JSON object tool args, got %q", evs[2].ToolArgs)
	}

	if evs[3].Type != harness.EventToolResult || evs[5].Type != harness.EventError {
		t.Fatalf("expected tool_result and error events, got %+v", evs)
	}

	args := opencode.BuildArgs(harness.SessionRequest{Phase: config.PhaseReview, Effort: "medium", Model: "anthropic/claude-sonnet-4"}, "oc-nat-1")
	if slices.Contains(args, "--variant") || !slices.Contains(args, "anthropic/claude-sonnet-4#medium") || !slices.Contains(args, "--session") {
		t.Fatalf("unexpected opencode args: %v", args)
	}
}

func TestReplayClaude(t *testing.T) {
	fixture := strings.Join([]string{
		`{"type":"assistant","session_id":"cl-1","message":{"content":[{"type":"text","text":"ok"},{"type":"tool_use","name":"Read","input":{"path":"a.go"}}],"usage":{"input_tokens":12,"output_tokens":4,"cache_read_input_tokens":3,"cache_creation_input_tokens":7}},"total_cost_usd":0.002}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","name":"Read","content":"package main"}]}}`,
		`{"type":"error","error":"boom"}`,
	}, "\n")

	evs := collect(func(ch chan<- harness.Event) {
		claude.ParseStream(strings.NewReader(fixture), config.PhaseImplement, ch)
	})
	if len(evs) != 5 {
		t.Fatalf("expected 5 events, got %d: %+v", len(evs), evs)
	}

	if evs[0].Phase != config.PhaseImplement {
		t.Fatalf("expected phase implement, got %q", evs[0].Phase)
	}

	if evs[2].Tokens == nil || evs[2].Tokens.CacheWrite != 7 {
		t.Fatalf("expected CacheWrite=7, got %+v", evs[2].Tokens)
	}

	if evs[3].Type != harness.EventToolResult || evs[4].Type != harness.EventError {
		t.Fatalf("unexpected trailing events: %+v", evs[3:])
	}

	args := claude.BuildArgs(harness.SessionRequest{Phase: config.PhaseSpec, Effort: "high"}, "cl-1")
	if !slices.Contains(args, "--strict-mcp-config") || !slices.Contains(args, "--effort") || !slices.Contains(args, "--resume") {
		t.Fatalf("unexpected claude args: %v", args)
	}
}

func TestReplayCodex(t *testing.T) {
	fixture := strings.Join([]string{
		`{"type":"thread.started","thread_id":"th-1"}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"done"}}`,
		`{"type":"item.completed","item":{"type":"command_execution","command":"git diff","aggregated_output":"diff --git","exit_code":0}}`,
		`{"type":"turn.completed","usage":{"input_tokens":8,"cached_input_tokens":2,"output_tokens":3,"cost_usd":0.01}}`,
		`{"type":"error","message":"codex failed"}`,
	}, "\n")

	evs := collect(func(ch chan<- harness.Event) {
		codex.ParseStream(strings.NewReader(fixture), config.PhaseReview, ch)
	})
	if len(evs) != 5 {
		t.Fatalf("expected 5 events, got %d: %+v", len(evs), evs)
	}

	if evs[2].Type != harness.EventToolResult || evs[3].Tokens.CacheRead != 2 || evs[4].Type != harness.EventError {
		t.Fatalf("unexpected codex events: %+v", evs)
	}

	args := codex.BuildArgs(harness.SessionRequest{Phase: config.PhaseReview, Effort: "medium"}, "th-1")
	if !slices.Contains(args, "resume") || !slices.Contains(args, "model_reasoning_effort=medium") {
		t.Fatalf("unexpected codex args: %v", args)
	}
}

func TestReplayPi(t *testing.T) {
	fixture := strings.Join([]string{
		`{"type":"text_delta","text":"hi"}`,
		`{"type":"tool_execution_start","toolName":"read","args":{"path":"README.md"}}`,
		`{"type":"tool_execution_end","toolName":"read","result":{"ok":true}}`,
		`{"type":"token_usage","usage":{"input":20,"output":10,"cacheRead":5,"cacheWrite":1,"costUsd":0.003}}`,
		`{"type":"error","error":"pi error"}`,
	}, "\n")

	evs := collect(func(ch chan<- harness.Event) {
		pi.ParseStream(strings.NewReader(fixture), config.PhaseCoverage, ch)
	})
	if len(evs) != 5 {
		t.Fatalf("expected 5 events, got %d: %+v", len(evs), evs)
	}

	if evs[2].Type != harness.EventToolResult || evs[3].Type != harness.EventTokenUsage || evs[4].Type != harness.EventError {
		t.Fatalf("unexpected pi events: %+v", evs)
	}

	if evs[3].Phase != config.PhaseCoverage || evs[3].Tokens.CacheWrite != 1 {
		t.Fatalf("unexpected pi token event: %+v", evs[3])
	}

	args := pi.BuildArgs(harness.SessionRequest{Phase: config.PhaseSpec, Effort: "high"}, "pi-1")
	if !slices.Contains(args, "rpc") || !slices.Contains(args, "--tools") || !slices.Contains(args, "--thinking") || slices.Contains(args, "-p") {
		t.Fatalf("unexpected pi args: %v", args)
	}

	rpcLine, err := pi.BuildRPCPrompt("hello rpc")
	if err != nil || !strings.Contains(string(rpcLine), `"type":"prompt"`) || !strings.Contains(string(rpcLine), `"message":"hello rpc"`) {
		t.Fatalf("unexpected pi rpc prompt: %q err=%v", string(rpcLine), err)
	}
}

func TestWritePromptTempFileAndThinkingEvents(t *testing.T) {
	f, cleanup, err := harness.WritePromptTempFile("dxc-test-prompt-*.txt", []byte("hello stdin"))
	if err != nil {
		t.Fatalf("WritePromptTempFile failed: %v", err)
	}

	name := f.Name()

	data, err := io.ReadAll(f)
	if err != nil || string(data) != "hello stdin" {
		t.Fatalf("expected 'hello stdin' from temp file, got %q err=%v", string(data), err)
	}

	cleanup()

	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatalf("expected temp file %s to be removed on cleanup", name)
	}

	ocEvs := collect(func(ch chan<- harness.Event) {
		opencode.ParseStream(strings.NewReader(`{"type":"message.part.updated","properties":{"part":{"type":"reasoning"},"delta":"analyzing..."}}`), config.PhaseSpec, ch)
	})
	if len(ocEvs) != 1 || ocEvs[0].Type != harness.EventThinking || ocEvs[0].Text != "analyzing..." {
		t.Fatalf("expected opencode EventThinking, got %+v", ocEvs)
	}

	clEvs := collect(func(ch chan<- harness.Event) {
		claude.ParseStream(strings.NewReader(`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"planning..."}]}}`), config.PhaseSpec, ch)
	})
	if len(clEvs) != 1 || clEvs[0].Type != harness.EventThinking || clEvs[0].Text != "planning..." {
		t.Fatalf("expected claude EventThinking, got %+v", clEvs)
	}
}
