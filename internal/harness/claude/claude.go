package claude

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

func (a *Adapter) Name() string { return "claude" }

func (a *Adapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.seq++
	id := fmt.Sprintf("claude-%d", a.seq)
	a.sessions[id] = &sessionState{req: req}

	return harness.Session{ID: id, Harness: a.Name(), Phase: req.Phase, WorkDir: req.WorkDir}, nil
}

func resolveMCPConfig(workDir string, phase config.PhaseName) string {
	candidates := []string{
		filepath.Join(workDir, ".claude", "mcp", string(phase)+".json"),
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".claude", "mcp", string(phase)+".json"))
	}

	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}

	return ""
}

func BuildArgs(req harness.SessionRequest, nativeSessionID string) []string {
	agent := req.Agent
	if agent == "" && req.Phase != "" {
		agent = "dxc-" + string(req.Phase)
	}

	args := []string{"-p", "--output-format", "stream-json", "--verbose"}
	if agent != "" {
		args = append(args, "--agent", agent)
	}

	if req.Phase != "" || req.Agent != "" {
		args = append(args, "--strict-mcp-config")
		if mcpCfg := resolveMCPConfig(req.WorkDir, req.Phase); mcpCfg != "" {
			args = append(args, "--mcp-config", mcpCfg)
		}
	}

	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}

	if req.Effort != "" {
		args = append(args, "--effort", req.Effort)
	}

	if nativeSessionID != "" {
		args = append(args, "--resume", nativeSessionID)
	}

	return args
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

// BuildEnv returns a copy of base environment variables with DXC_PHASE and CLAUDE_CONFIG_DIR set.
func BuildEnv(base []string, phase config.PhaseName, workDir ...string) []string {
	env := make([]string, 0, len(base)+2)
	hasClaudeConfig := false

	for _, entry := range base {
		if strings.HasPrefix(entry, "DXC_PHASE=") {
			continue
		}

		if strings.HasPrefix(entry, "CLAUDE_CONFIG_DIR=") {
			hasClaudeConfig = true
		}

		env = append(env, entry)
	}

	if phase != "" {
		env = append(env, "DXC_PHASE="+string(phase))
	}

	if !hasClaudeConfig {
		var wd string
		if len(workDir) > 0 {
			wd = workDir[0]
		}

		if wsRoot := resolveWorkspaceRoot(wd); wsRoot != "" {
			env = append(env, "CLAUDE_CONFIG_DIR="+wsRoot)
		}
	}

	return env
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

	tmpFile, cleanup, err := harness.WritePromptTempFile("dxc-cl-prompt-*.txt", []byte(prompt))
	if err != nil {
		return nil, fmt.Errorf("create claude prompt temp file: %w", err)
	}

	args := BuildArgs(st.req, nativeID)
	cmd := exec.CommandContext(ctx, "claude", args...)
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

		return nil, fmt.Errorf("start claude: %w", err)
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

// ParseStream normalizes Claude stream-json JSONL lines into harness.Event values.
func ParseStream(r io.Reader, phase config.PhaseName, ch chan<- harness.Event) {
	_ = parseStreamWithSession(r, phase, ch)
}

func parseStreamWithSession(r io.Reader, phase config.PhaseName, ch chan<- harness.Event) string {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), maxScannerBytes)

	var sessionID string

	toolNames := make(map[string]string)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var raw struct {
			Type      string `json:"type"`
			SessionID string `json:"session_id"`
			Error     string `json:"error"`
			Message   struct {
				Content []struct {
					Type      string          `json:"type"`
					ID        string          `json:"id"`
					Text      string          `json:"text"`
					Thinking  string          `json:"thinking"`
					Name      string          `json:"name"`
					Input     any             `json:"input"`
					ToolUseID string          `json:"tool_use_id"`
					IsError   bool            `json:"is_error"`
					Content   json.RawMessage `json:"content"`
				} `json:"content"`
				Usage *struct {
					InputTokens  int `json:"input_tokens"`
					OutputTokens int `json:"output_tokens"`
					CacheRead    int `json:"cache_read_input_tokens"`
					CacheWrite   int `json:"cache_creation_input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			TotalCostUSD float64 `json:"total_cost_usd"`
		}
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}

		if raw.SessionID != "" {
			sessionID = raw.SessionID
		}

		if raw.Type == "error" && raw.Error != "" {
			ch <- harness.Event{
				Type:      harness.EventError,
				Phase:     phase,
				Harness:   "claude",
				Timestamp: time.Now().UTC(),
				Error:     raw.Error,
			}

			continue
		}

		for _, c := range raw.Message.Content {
			switch c.Type {
			case "thinking", "reasoning":
				text := c.Thinking
				if text == "" {
					text = c.Text
				}

				ch <- harness.Event{
					Type:      harness.EventThinking,
					Phase:     phase,
					Harness:   "claude",
					Timestamp: time.Now().UTC(),
					Text:      text,
				}
			case "text":
				ch <- harness.Event{
					Type:      harness.EventTextDelta,
					Phase:     phase,
					Harness:   "claude",
					Timestamp: time.Now().UTC(),
					Text:      c.Text,
				}
			case "tool_use":
				if c.ID != "" && c.Name != "" {
					toolNames[c.ID] = c.Name
				}

				argsBytes, _ := json.Marshal(c.Input)
				ch <- harness.Event{
					Type:       harness.EventToolCall,
					Phase:      phase,
					Harness:    "claude",
					Timestamp:  time.Now().UTC(),
					ToolName:   c.Name,
					ToolCallID: c.ID,
					ToolArgs:   string(argsBytes),
				}
			case "tool_result":
				outText := string(bytes.TrimSpace(c.Content))
				if len(outText) >= 2 && outText[0] == '"' {
					var s string
					if err := json.Unmarshal(c.Content, &s); err == nil {
						outText = s
					}
				}

				toolName := c.Name
				if toolName == "" && c.ToolUseID != "" {
					toolName = toolNames[c.ToolUseID]
				}

				if c.IsError {
					errMsg := outText
					if errMsg == "" {
						if toolName != "" {
							errMsg = toolName + " failed"
						} else {
							errMsg = "tool failed"
						}
					}

					ch <- harness.Event{
						Type:       harness.EventError,
						Phase:      phase,
						Harness:    "claude",
						Timestamp:  time.Now().UTC(),
						ToolName:   toolName,
						ToolCallID: c.ToolUseID,
						Error:      errMsg,
					}
				} else {
					ch <- harness.Event{
						Type:       harness.EventToolResult,
						Phase:      phase,
						Harness:    "claude",
						Timestamp:  time.Now().UTC(),
						ToolName:   toolName,
						ToolCallID: c.ToolUseID,
						ToolOut:    outText,
					}
				}
			}
		}

		if raw.Message.Usage != nil {
			ch <- harness.Event{
				Type:      harness.EventTokenUsage,
				Phase:     phase,
				Harness:   "claude",
				Timestamp: time.Now().UTC(),
				Tokens: &harness.TokenUsage{
					Input:      raw.Message.Usage.InputTokens,
					Output:     raw.Message.Usage.OutputTokens,
					CacheRead:  raw.Message.Usage.CacheRead,
					CacheWrite: raw.Message.Usage.CacheWrite,
					CostUSD:    raw.TotalCostUSD,
				},
			}
		}
	}

	return sessionID
}
