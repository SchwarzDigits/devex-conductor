package verify

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const maxTailBytes = 4096

type ToolEventKind string

const (
	ToolEventStarted  ToolEventKind = "started"
	ToolEventFinished ToolEventKind = "finished"
)

type ToolEvent struct {
	Kind       ToolEventKind `json:"kind"`
	Index      int           `json:"index"`
	Total      int           `json:"total"`
	Command    string        `json:"command"`
	ToolName   string        `json:"tool_name"`
	ToolArgs   string        `json:"tool_args"`
	Passed     bool          `json:"passed,omitempty"`
	ExitCode   int           `json:"exit_code,omitempty"`
	DurationMS int64         `json:"duration_ms,omitempty"`
}

func FormatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}

	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}

	return fmt.Sprintf("%.1fs", d.Seconds())
}

func ParseVerifyCommand(cmdStr string) (string, string) {
	tokens := splitShellTokens(cmdStr)
	if len(tokens) == 0 {
		return "", ""
	}

	idx := 0
	if tokens[idx] == "env" {
		idx++
	}

	for idx < len(tokens) && isEnvAssignment(tokens[idx]) {
		idx++
	}

	if idx >= len(tokens) {
		return strings.TrimSpace(cmdStr), ""
	}

	base := filepath.Base(tokens[idx])
	consume := 1

	switch base {
	case "go", "cargo":
		if idx+1 < len(tokens) && !strings.HasPrefix(tokens[idx+1], "-") && !isShellOperator(tokens[idx+1]) {
			base = base + " " + tokens[idx+1]
			consume = 2
		}
	case "npm", "pnpm", "yarn", "bun":
		if idx+1 < len(tokens) && !strings.HasPrefix(tokens[idx+1], "-") && !isShellOperator(tokens[idx+1]) {
			sub := tokens[idx+1]
			if (sub == "run" || sub == "exec") && idx+2 < len(tokens) && !strings.HasPrefix(tokens[idx+2], "-") && !isShellOperator(tokens[idx+2]) {
				base = base + " " + sub + " " + tokens[idx+2]
				consume = 3
			} else {
				base = base + " " + sub
				consume = 2
			}
		}
	case "uv":
		if idx+1 < len(tokens) && !strings.HasPrefix(tokens[idx+1], "-") && !isShellOperator(tokens[idx+1]) {
			sub := tokens[idx+1]
			if sub == "run" && idx+2 < len(tokens) && !strings.HasPrefix(tokens[idx+2], "-") && !isShellOperator(tokens[idx+2]) {
				base = base + " " + sub + " " + tokens[idx+2]
				consume = 3
			} else {
				base = base + " " + sub
				consume = 2
			}
		}
	case "make", "task":
		if idx+1 < len(tokens) && !strings.HasPrefix(tokens[idx+1], "-") && !isShellOperator(tokens[idx+1]) {
			base = base + " " + tokens[idx+1]
			consume = 2
		}
	}

	rest := tokens[idx+consume:]

	return base, strings.Join(rest, " ")
}

func isEnvAssignment(tok string) bool {
	if strings.HasPrefix(tok, "-") {
		return false
	}

	eq := strings.IndexByte(tok, '=')

	return eq > 0
}

func isShellOperator(tok string) bool {
	return tok == "&&" || tok == "||" || tok == ";" || tok == "|"
}

func splitShellTokens(s string) []string {
	var (
		tokens []string
		cur    strings.Builder
	)

	inSingle := false
	inDouble := false
	escaped := false
	hasToken := false

	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			cur.WriteByte(c)

			escaped = false
			hasToken = true

			continue
		}

		if c == '\\' && !inSingle {
			escaped = true
			hasToken = true

			continue
		}

		if c == '\'' && !inDouble {
			inSingle = !inSingle
			hasToken = true

			continue
		}

		if c == '"' && !inSingle {
			inDouble = !inDouble
			hasToken = true

			continue
		}

		if !inSingle && !inDouble && (c == ' ' || c == '\t' || c == '\n' || c == '\r') {
			if hasToken {
				tokens = append(tokens, cur.String())
				cur.Reset()

				hasToken = false
			}

			continue
		}

		cur.WriteByte(c)

		hasToken = true
	}

	if hasToken {
		tokens = append(tokens, cur.String())
	}

	return tokens
}

type Result struct {
	Passed             bool   `json:"passed"`
	FailedCommand      string `json:"failed_command,omitempty"`
	ExitCode           int    `json:"exit_code"`
	OutputTail         string `json:"output_tail,omitempty"`
	LogPath            string `json:"log_path,omitempty"`
	FailureFingerprint string `json:"failure_fingerprint,omitempty"`
}

func (r Result) FailureSummary() string {
	if r.Passed {
		return ""
	}

	return fmt.Sprintf("Verify failed on command %q (exit code %d). Full log: %s\n\nOutput tail:\n%s",
		r.FailedCommand, r.ExitCode, r.LogPath, r.OutputTail)
}

func Run(ctx context.Context, workDir, runID string, iteration int, commands []string) (Result, error) {
	return RunWithObserver(ctx, workDir, runID, iteration, commands, nil)
}

func RunWithObserver(ctx context.Context, workDir, runID string, iteration int, commands []string, onEvent func(ToolEvent)) (Result, error) {
	if len(commands) == 0 {
		return Result{Passed: true, ExitCode: 0}, nil
	}

	total := len(commands)

	var fullLog bytes.Buffer

	for i, cmdStr := range commands {
		index := i + 1

		toolName, toolArgs := ParseVerifyCommand(cmdStr)
		if toolName == "" {
			toolName = "verify"
		}

		if onEvent != nil {
			onEvent(ToolEvent{
				Kind:     ToolEventStarted,
				Index:    index,
				Total:    total,
				Command:  cmdStr,
				ToolName: toolName,
				ToolArgs: toolArgs,
			})
		}

		start := time.Now()
		fmt.Fprintf(&fullLog, "=== [%s] [verify %d/%d] tool=%s ===\n$ %s\n",
			start.UTC().Format(time.RFC3339), index, total, toolName, cmdStr)

		cmd := exec.CommandContext(ctx, "sh", "-c", cmdStr)
		cmd.Dir = workDir

		var outBuf bytes.Buffer

		cmd.Stdout = &outBuf
		cmd.Stderr = &outBuf

		err := cmd.Run()
		elapsed := time.Since(start)
		endTime := start.Add(elapsed)

		if outBuf.Len() > 0 {
			fullLog.Write(outBuf.Bytes())

			if outBuf.Bytes()[outBuf.Len()-1] != '\n' {
				fullLog.WriteByte('\n')
			}
		}

		passed := err == nil

		exitCode := 0
		if err != nil {
			exitCode = 1
			if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
				exitCode = exitErr.ExitCode()
			}
		}

		statusStr := "passed"
		if !passed {
			statusStr = "failed"
		}

		fmt.Fprintf(&fullLog, "--- [%s] [verify %d/%d] tool=%s status=%s exit_code=%d duration=%s ---\n\n",
			endTime.UTC().Format(time.RFC3339), index, total, toolName, statusStr, exitCode, FormatDuration(elapsed))

		if onEvent != nil {
			onEvent(ToolEvent{
				Kind:       ToolEventFinished,
				Index:      index,
				Total:      total,
				Command:    cmdStr,
				ToolName:   toolName,
				ToolArgs:   toolArgs,
				Passed:     passed,
				ExitCode:   exitCode,
				DurationMS: elapsed.Milliseconds(),
			})
		}

		if !passed {
			logPath, writeErr := writeLog(workDir, runID, iteration, fullLog.Bytes())
			if writeErr != nil {
				return Result{}, fmt.Errorf("write verify log: %w", writeErr)
			}

			return Result{
				Passed:             false,
				FailedCommand:      cmdStr,
				ExitCode:           exitCode,
				OutputTail:         tailString(fullLog.String(), maxTailBytes),
				LogPath:            logPath,
				FailureFingerprint: FailureFingerprint(cmdStr, exitCode, outBuf.String()),
			}, nil
		}
	}

	logPath, writeErr := writeLog(workDir, runID, iteration, fullLog.Bytes())
	if writeErr != nil {
		return Result{}, fmt.Errorf("write verify log: %w", writeErr)
	}

	return Result{
		Passed:     true,
		ExitCode:   0,
		OutputTail: tailString(fullLog.String(), maxTailBytes),
		LogPath:    logPath,
	}, nil
}

var (
	ansiCSIPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	ansiOSCPattern = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	timestampRegex = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\b`)
	durationRegex  = regexp.MustCompile(`\b\d+(?:\.\d+)?(?:ms|us|µs|ns)\b|\b\d+\.\d+s\b`)
)

func NormalizeCommandOutput(raw string) string {
	s := ansiOSCPattern.ReplaceAllString(raw, "")
	s = ansiCSIPattern.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = timestampRegex.ReplaceAllString(s, "<TIMESTAMP>")
	s = durationRegex.ReplaceAllString(s, "<DURATION>")

	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	prevEmpty := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if len(out) > 0 && !prevEmpty {
				out = append(out, "")
				prevEmpty = true
			}

			continue
		}

		out = append(out, trimmed)
		prevEmpty = false
	}

	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}

	return strings.Join(out, "\n")
}

func FailureFingerprint(failedCmd string, exitCode int, rawOutput string) string {
	normalized := NormalizeCommandOutput(rawOutput)
	payload := fmt.Sprintf("cmd=%s\nexit=%d\noutput=\n%s", failedCmd, exitCode, normalized)
	sum := sha256.Sum256([]byte(payload))

	return hex.EncodeToString(sum[:])
}

func writeLog(workDir, runID string, iteration int, data []byte) (string, error) {
	if runID == "" {
		runID = "standalone"
	}

	dir := filepath.Join(workDir, ".dxc", "runs", runID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	path := filepath.Join(dir, fmt.Sprintf("verify-iter-%d.log", iteration))
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}

	return path, nil
}

func tailString(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxBytes {
		return s
	}

	return "...(truncated)...\n" + s[len(s)-maxBytes:]
}
