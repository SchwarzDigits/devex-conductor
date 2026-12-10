package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
)

const maxScannerBytes = 4 * 1024 * 1024

type sessionState struct {
	req             harness.SessionRequest
	nativeSessionID string
}

type Adapter struct {
	mu       sync.Mutex
	sessions map[string]*sessionState
	seq      int
}

func New() *Adapter {
	return &Adapter{sessions: make(map[string]*sessionState)}
}

func (a *Adapter) Name() string { return "codex" }

func (a *Adapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.seq++
	id := fmt.Sprintf("codex-%d", a.seq)
	a.sessions[id] = &sessionState{req: req}

	return harness.Session{ID: id, Harness: a.Name(), Phase: req.Phase, WorkDir: req.WorkDir}, nil
}

func resolveWorkspaceRoot(workDir string) string {
	if env := os.Getenv("DXC_WORKSPACE_ROOT"); env != "" {
		return env
	}

	if workDir != "" {
		cleanWork := filepath.Clean(workDir)

		parent := filepath.Dir(cleanWork)
		for _, marker := range []string{".dxc", ".claude", ".codex", ".pi", ".opencode"} {
			if _, err := os.Stat(filepath.Join(parent, marker)); err == nil {
				return parent
			}
		}

		for _, marker := range []string{".dxc", ".claude", ".codex", ".pi", ".opencode"} {
			if _, err := os.Stat(filepath.Join(cleanWork, marker)); err == nil {
				return cleanWork
			}
		}
	}

	if cwd, err := os.Getwd(); err == nil {
		for _, marker := range []string{".dxc", ".claude", ".codex", ".pi", ".opencode"} {
			if _, err := os.Stat(filepath.Join(cwd, marker)); err == nil {
				return cwd
			}
		}

		return cwd
	}

	return ""
}

// BuildEnv returns a copy of base environment variables with DXC_PHASE and CODEX_CONFIG_DIR set.
func BuildEnv(base []string, phase config.PhaseName, workDir ...string) []string {
	env := make([]string, 0, len(base)+2)
	hasCodexConfig := false

	for _, kv := range base {
		if strings.HasPrefix(kv, "DXC_PHASE=") {
			continue
		}

		if strings.HasPrefix(kv, "CODEX_CONFIG_DIR=") {
			hasCodexConfig = true
		}

		env = append(env, kv)
	}

	if phase != "" {
		env = append(env, "DXC_PHASE="+string(phase))
	}

	if !hasCodexConfig {
		var wd string
		if len(workDir) > 0 {
			wd = workDir[0]
		}

		if wsRoot := resolveWorkspaceRoot(wd); wsRoot != "" {
			env = append(env, "CODEX_CONFIG_DIR="+wsRoot)
		}
	}

	return env
}

func BuildArgs(req harness.SessionRequest, nativeSessionID string) []string {
	profile := req.Agent
	if profile == "" && req.Phase != "" {
		profile = "dxc-" + string(req.Phase)
	}

	var args []string
	if nativeSessionID != "" {
		args = []string{"exec", "resume", nativeSessionID}
	} else {
		args = []string{"exec"}
	}

	if profile != "" {
		args = append(args, "--profile", profile)
	}

	args = append(args, "--json")
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}

	if req.Effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+req.Effort)
	}

	return args
}

func (a *Adapter) SendMessage(ctx context.Context, sessionID, prompt string) (<-chan harness.Event, error) {
	a.mu.Lock()
	st, ok := a.sessions[sessionID]
	a.mu.Unlock()

	if !ok {
		return nil, fmt.Errorf("session %q not found", sessionID)
	}

	a.mu.Lock()
	nativeID := st.nativeSessionID
	a.mu.Unlock()

	tmpFile, cleanup, err := harness.WritePromptTempFile("dxc-cx-prompt-*.txt", []byte(prompt))
	if err != nil {
		return nil, fmt.Errorf("create codex prompt temp file: %w", err)
	}

	args := BuildArgs(st.req, nativeID)
	cmd := exec.CommandContext(ctx, "codex", args...)
	cmd.Dir = st.req.WorkDir
	cmd.Env = BuildEnv(os.Environ(), st.req.Phase, st.req.WorkDir)
	cmd.Stdin = tmpFile

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cleanup()

		return nil, err
	}

	var stderrBuf bytes.Buffer

	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		cleanup()

		return nil, fmt.Errorf("start codex: %w", err)
	}

	ch := make(chan harness.Event, 32)

	go func() {
		defer cleanup()
		defer close(ch)

		ch <- harness.Event{Type: harness.EventStepStarted, Phase: st.req.Phase, Harness: a.Name(), Timestamp: time.Now().UTC()}

		if sid := parseStreamWithSession(stdout, st.req.Phase, ch); sid != "" {
			a.mu.Lock()
			st.nativeSessionID = sid
			a.mu.Unlock()
		}

		if err := cmd.Wait(); err != nil {
			errText := err.Error()
			if s := strings.TrimSpace(stderrBuf.String()); s != "" {
				errText = fmt.Sprintf("%s: %s", errText, s)
			}

			ch <- harness.Event{Type: harness.EventError, Phase: st.req.Phase, Harness: a.Name(), Timestamp: time.Now().UTC(), Error: errText}
		}

		ch <- harness.Event{Type: harness.EventStepCompleted, Phase: st.req.Phase, Harness: a.Name(), Timestamp: time.Now().UTC()}
	}()

	return ch, nil
}

func (a *Adapter) Close(_ context.Context, sessionID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	delete(a.sessions, sessionID)

	return nil
}

// ParseStream normalizes Codex `exec --json` JSONL lines into harness.Event values.
func ParseStream(r io.Reader, phase config.PhaseName, ch chan<- harness.Event) {
	_ = parseStreamWithSession(r, phase, ch)
}

func parseStreamWithSession(r io.Reader, phase config.PhaseName, ch chan<- harness.Event) string {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), maxScannerBytes)

	var threadID string

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var raw struct {
			Type     string `json:"type"`
			ThreadID string `json:"thread_id"`
			Message  string `json:"message"`
			Item     struct {
				ID               string `json:"id"`
				Type             string `json:"type"`
				Text             string `json:"text"`
				Command          string `json:"command"`
				AggregatedOutput string `json:"aggregated_output"`
				ExitCode         *int   `json:"exit_code"`
			} `json:"item"`
			Usage *struct {
				InputTokens       int     `json:"input_tokens"`
				CachedInputTokens int     `json:"cached_input_tokens"`
				OutputTokens      int     `json:"output_tokens"`
				CostUSD           float64 `json:"cost_usd"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}

		if raw.ThreadID != "" {
			threadID = raw.ThreadID
		}

		switch raw.Type {
		case "error", "turn.failed":
			errMsg := raw.Message
			if errMsg == "" {
				errMsg = raw.Item.Text
			}

			if errMsg != "" {
				ch <- harness.Event{Type: harness.EventError, Phase: phase, Harness: "codex", Timestamp: time.Now().UTC(), Error: errMsg}
			}
		case "item.started":
			if raw.Item.Type == "command_execution" && raw.Item.Command != "" {
				ch <- harness.Event{Type: harness.EventToolCall, Phase: phase, Harness: "codex", Timestamp: time.Now().UTC(), ToolName: "shell", ToolCallID: raw.Item.ID, ToolArgs: raw.Item.Command}
			}
		case "item.completed":
			if raw.Item.Type == "agent_message" && raw.Item.Text != "" {
				ch <- harness.Event{Type: harness.EventTextDelta, Phase: phase, Harness: "codex", Timestamp: time.Now().UTC(), Text: raw.Item.Text}
			} else if raw.Item.Type == "command_execution" {
				if raw.Item.Command != "" {
					ch <- harness.Event{Type: harness.EventToolCall, Phase: phase, Harness: "codex", Timestamp: time.Now().UTC(), ToolName: "shell", ToolCallID: raw.Item.ID, ToolArgs: raw.Item.Command}
				}

				if raw.Item.AggregatedOutput != "" || raw.Item.ExitCode != nil {
					out := raw.Item.AggregatedOutput
					if raw.Item.ExitCode != nil {
						out = fmt.Sprintf("exit=%d %s", *raw.Item.ExitCode, strings.TrimSpace(out))
					}

					ch <- harness.Event{Type: harness.EventToolResult, Phase: phase, Harness: "codex", Timestamp: time.Now().UTC(), ToolName: "shell", ToolCallID: raw.Item.ID, ToolOut: strings.TrimSpace(out)}
				}
			}
		case "turn.completed":
			if raw.Usage != nil {
				ch <- harness.Event{
					Type:      harness.EventTokenUsage,
					Phase:     phase,
					Harness:   "codex",
					Timestamp: time.Now().UTC(),
					Tokens: &harness.TokenUsage{
						Input:     raw.Usage.InputTokens,
						Output:    raw.Usage.OutputTokens,
						CacheRead: raw.Usage.CachedInputTokens,
						CostUSD:   raw.Usage.CostUSD,
					},
				}
			}
		}
	}

	return threadID
}
