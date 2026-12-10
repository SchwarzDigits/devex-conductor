package verify

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRunPass(t *testing.T) {
	dir := t.TempDir()

	res, err := Run(context.Background(), dir, "run-1", 1, []string{"true", "echo ok"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !res.Passed || res.ExitCode != 0 {
		t.Fatalf("expected pass, got %+v", res)
	}
}

func TestRunFail(t *testing.T) {
	dir := t.TempDir()

	res, err := Run(context.Background(), dir, "run-2", 1, []string{"echo boom >&2 && exit 2"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.Passed {
		t.Fatalf("expected failure")
	}

	if res.ExitCode != 2 {
		t.Fatalf("expected exit code 2, got %d", res.ExitCode)
	}

	if res.LogPath == "" {
		t.Fatalf("expected log path to be set")
	}

	if _, err := os.Stat(res.LogPath); err != nil {
		t.Fatalf("expected log file at %s: %v", res.LogPath, err)
	}
}

func TestParseVerifyCommand(t *testing.T) {
	tests := []struct {
		cmd      string
		wantTool string
		wantArgs string
	}{
		{"", "", ""},
		{"golangci-lint run ./...", "golangci-lint", "run ./..."},
		{"govulncheck ./...", "govulncheck", "./..."},
		{"go vet ./...", "go vet", "./..."},
		{"go test -race ./internal/...", "go test", "-race ./internal/..."},
		{"cargo clippy --all-targets", "cargo clippy", "--all-targets"},
		{"npm test", "npm test", ""},
		{"npm run lint -- --fix", "npm run lint", "-- --fix"},
		{"uv run pytest -q", "uv run pytest", "-q"},
		{"make lint", "make lint", ""},
		{"task build-ui", "task build-ui", ""},
		{"CGO_ENABLED=0 GOOS=linux go test ./...", "go test", "./..."},
		{"env FOO=bar golangci-lint run", "golangci-lint", "run"},
		{`sh -c "echo hello world"`, "sh", "-c echo hello world"},
		{"golangci-lint run && go test ./...", "golangci-lint", "run && go test ./..."},
	}

	for _, tc := range tests {
		tool, args := ParseVerifyCommand(tc.cmd)
		if tool != tc.wantTool || args != tc.wantArgs {
			t.Errorf("ParseVerifyCommand(%q) = (%q, %q), want (%q, %q)", tc.cmd, tool, args, tc.wantTool, tc.wantArgs)
		}
	}
}

func TestFormatDuration(t *testing.T) {
	if got := FormatDuration(250 * time.Millisecond); got != "250ms" {
		t.Fatalf("expected 250ms, got %s", got)
	}

	if got := FormatDuration(1250 * time.Millisecond); got != "1.2s" && got != "1.3s" {
		t.Fatalf("expected ~1.2s, got %s", got)
	}
}

func TestRunWithObserver_DelimitersAndPreservation(t *testing.T) {
	dir := t.TempDir()

	var events []ToolEvent

	cmds := []string{
		"echo first-command-output",
		"echo second-command-failure >&2 && exit 3",
		"echo should-not-run",
	}

	res, err := RunWithObserver(context.Background(), dir, "run-obs", 1, cmds, func(ev ToolEvent) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.Passed {
		t.Fatalf("expected failure")
	}

	if res.ExitCode != 3 {
		t.Fatalf("expected exit code 3, got %d", res.ExitCode)
	}

	if len(events) != 4 {
		t.Fatalf("expected 4 events (2 started, 2 finished), got %d: %+v", len(events), events)
	}

	if events[0].Kind != ToolEventStarted || events[0].Index != 1 || events[0].Total != 3 || events[0].ToolName != "echo" {
		t.Fatalf("unexpected event[0]: %+v", events[0])
	}

	if events[1].Kind != ToolEventFinished || !events[1].Passed || events[1].ExitCode != 0 {
		t.Fatalf("unexpected event[1]: %+v", events[1])
	}

	if events[2].Kind != ToolEventStarted || events[2].Index != 2 || events[2].Total != 3 {
		t.Fatalf("unexpected event[2]: %+v", events[2])
	}

	if events[3].Kind != ToolEventFinished || events[3].Passed || events[3].ExitCode != 3 {
		t.Fatalf("unexpected event[3]: %+v", events[3])
	}

	logBytes, err := os.ReadFile(res.LogPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}

	logStr := string(logBytes)

	for _, want := range []string{
		"[verify 1/3] tool=echo ===",
		"first-command-output",
		"[verify 1/3] tool=echo status=passed exit_code=0 duration=",
		"[verify 2/3] tool=echo ===",
		"second-command-failure",
		"[verify 2/3] tool=echo status=failed exit_code=3 duration=",
	} {
		if !strings.Contains(logStr, want) {
			t.Errorf("log missing %q\nlog:\n%s", want, logStr)
		}

		if !strings.Contains(res.OutputTail, want) {
			t.Errorf("OutputTail missing %q\nOutputTail:\n%s", want, res.OutputTail)
		}
	}

	if strings.Contains(logStr, "should-not-run") {
		t.Errorf("third command should not have run")
	}
}

func TestNormalizeCommandOutputAndFailureFingerprint(t *testing.T) {
	rawA := "\x1b[31mFAIL\x1b[0m pkg/foo 0.412s\r\n2026-12-03T10:15:30Z error: assertion failed   \r\n\r\n\r\ntook 150ms\r\n"
	rawB := "FAIL pkg/foo 1.987s\n2026-12-03T11:22:33.123456+02:00 error: assertion failed\n\ntook 22ms\n"

	normA := NormalizeCommandOutput(rawA)

	normB := NormalizeCommandOutput(rawB)
	if normA != normB {
		t.Fatalf("expected normalized outputs to match:\nA: %q\nB: %q", normA, normB)
	}

	fpA := FailureFingerprint("go test ./...", 1, rawA)

	fpB := FailureFingerprint("go test ./...", 1, rawB)
	if fpA == "" || fpA != fpB {
		t.Fatalf("expected identical non-empty fingerprints, got %q and %q", fpA, fpB)
	}

	if fpDiffCmd := FailureFingerprint("npm test", 1, rawA); fpDiffCmd == fpA {
		t.Errorf("expected different command to produce different fingerprint")
	}

	if fpDiffExit := FailureFingerprint("go test ./...", 2, rawA); fpDiffExit == fpA {
		t.Errorf("expected different exit code to produce different fingerprint")
	}

	if fpDiffErr := FailureFingerprint("go test ./...", 1, "different error"); fpDiffErr == fpA {
		t.Errorf("expected different output to produce different fingerprint")
	}
}

func TestRunPopulatesFailureFingerprintOnFailure(t *testing.T) {
	dir := t.TempDir()

	resPass, err := Run(t.Context(), dir, "run-pass", 1, []string{"echo ok"})
	if err != nil {
		t.Fatalf("Run pass: %v", err)
	}

	if !resPass.Passed || resPass.FailureFingerprint != "" {
		t.Fatalf("expected passed result with empty fingerprint, got %+v", resPass)
	}

	resFail, err := Run(t.Context(), dir, "run-fail", 1, []string{"echo boom && exit 2"})
	if err != nil {
		t.Fatalf("Run fail: %v", err)
	}

	if resFail.Passed || resFail.FailureFingerprint == "" {
		t.Fatalf("expected failed result with non-empty fingerprint, got %+v", resFail)
	}
}
