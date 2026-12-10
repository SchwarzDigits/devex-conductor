package pi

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

func (a *Adapter) Name() string { return "pi" }

func (a *Adapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.seq++
	id := fmt.Sprintf("pi-%d", a.seq)
	a.sessions[id] = &sessionState{req: req}

	return harness.Session{ID: id, Harness: a.Name(), Phase: req.Phase, WorkDir: req.WorkDir}, nil
}

type profileEntry struct {
	Tools  string `json:"tools"`
	Prompt string `json:"prompt"`
}

func piProfileDirs(workDir string) []string {
	var dirs []string
	if workDir != "" {
		dirs = append(dirs, filepath.Join(workDir, ".pi"))
	}

	if piDir := os.Getenv("PI_CONFIG_DIR"); piDir != "" {
		dirs = append(dirs, piDir)
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, ".pi", "agent"))
	}

	return dirs
}

func readPiProfiles(path string) map[string]profileEntry {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	var raw struct {
		Profiles map[string]profileEntry `json:"profiles"`
	}
	if err := json.Unmarshal(data, &raw); err == nil && len(raw.Profiles) > 0 {
		return raw.Profiles
	}

	var profiles map[string]profileEntry
	if err := json.Unmarshal(data, &profiles); err == nil && len(profiles) > 0 {
		return profiles
	}

	return nil
}

func resolveTools(workDir string, phase config.PhaseName, agent string) string {
	var profileNames []string
	if agent != "" {
		profileNames = append(profileNames, agent)
	}

	if phase != "" {
		fallback := "dxc-" + string(phase)
		if fallback != agent {
			profileNames = append(profileNames, fallback)
		}
	}

	dirs := piProfileDirs(workDir)
	for _, profileName := range profileNames {
		for _, dir := range dirs {
			profiles := readPiProfiles(filepath.Join(dir, "dxc-profiles.json"))
			if entry, ok := profiles[profileName]; ok && entry.Tools != "" {
				return entry.Tools
			}
		}
	}

	switch phase {
	case config.PhaseMetadata:
		return ""
	case config.PhaseFinalize:
		return "read,grep,find,ls"
	case config.PhaseReview:
		return "read,grep,find,ls"
	case config.PhaseCoverage:
		return "read,grep,find,ls,bash"
	case config.PhaseSpec, config.PhaseImplement:
		return "read,grep,find,ls,bash,edit,write"
	case config.PhaseVerify, config.PhaseDeliver:
		return ""
	default:
		return ""
	}
}

func resolveSystemPrompt(workDir string, phase config.PhaseName, agent string) string {
	dirs := piProfileDirs(workDir)

	if agent != "" {
		for _, dir := range dirs {
			profiles := readPiProfiles(filepath.Join(dir, "dxc-profiles.json"))
			if entry, ok := profiles[agent]; ok && entry.Prompt != "" {
				p := entry.Prompt
				if !filepath.IsAbs(p) {
					p = filepath.Join(dir, p)
				}

				if _, err := os.Stat(p); err == nil {
					return p
				}
			}
		}

		filename := agent + ".md"
		for _, dir := range dirs {
			p := filepath.Join(dir, "prompts", filename)
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}

	if phase != "" {
		filename := "dxc-" + string(phase) + ".md"
		for _, dir := range dirs {
			p := filepath.Join(dir, "prompts", filename)
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}

	return ""
}

func resolveGuardExtension(workDir string) string {
	candidates := []string{
		filepath.Join(workDir, ".pi", "extensions", "dxc-guard.ts"),
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".pi", "agent", "extensions", "dxc-guard.ts"))
	}

	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}

	return ""
}

func BuildArgs(req harness.SessionRequest, nativeSessionID string) []string {
	args := []string{"--mode", "rpc"}

	if req.Phase != "" || req.Agent != "" {
		if tools := resolveTools(req.WorkDir, req.Phase, req.Agent); tools != "" {
			args = append(args, "--tools", tools)
		}

		if sp := resolveSystemPrompt(req.WorkDir, req.Phase, req.Agent); sp != "" {
			args = append(args, "--system-prompt", sp)
		}

		if ext := resolveGuardExtension(req.WorkDir); ext != "" {
			args = append(args, "-e", ext)
		}
	}

	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}

	if req.Effort != "" {
		args = append(args, "--thinking", req.Effort)
	}

	if nativeSessionID != "" {
		args = append(args, "--session", nativeSessionID)
	}

	return args
}

// BuildRPCPrompt encodes a prompt command for `pi --mode rpc` stdin.
func BuildRPCPrompt(prompt string) ([]byte, error) {
	b, err := json.Marshal(struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}{
		Type:    "prompt",
		Message: prompt,
	})
	if err != nil {
		return nil, err
	}

	return append(b, '\n'), nil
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

// BuildEnv returns a copy of base environment variables with DXC_PHASE and PI_CONFIG_DIR set.
func BuildEnv(base []string, phase config.PhaseName, workDir ...string) []string {
	env := make([]string, 0, len(base)+2)
	hasPiConfig := false

	for _, entry := range base {
		if strings.HasPrefix(entry, "DXC_PHASE=") {
			continue
		}

		if strings.HasPrefix(entry, "PI_CONFIG_DIR=") {
			hasPiConfig = true
		}

		env = append(env, entry)
	}

	if phase != "" {
		env = append(env, "DXC_PHASE="+string(phase))
	}

	if !hasPiConfig {
		var wd string
		if len(workDir) > 0 {
			wd = workDir[0]
		}

		if wsRoot := resolveWorkspaceRoot(wd); wsRoot != "" {
			env = append(env, "PI_CONFIG_DIR="+wsRoot)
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

	rpcPayload, err := BuildRPCPrompt(prompt)
	if err != nil {
		return nil, err
	}

	tmpFile, cleanup, err := harness.WritePromptTempFile("dxc-pi-prompt-*.jsonl", rpcPayload)
	if err != nil {
		return nil, fmt.Errorf("create pi prompt temp file: %w", err)
	}

	args := BuildArgs(st.req, nativeID)
	cmd := exec.CommandContext(ctx, "pi", args...)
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

		return nil, fmt.Errorf("start pi: %w", err)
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

// ParseStream normalizes pi RPC/JSONL lines into harness.Event values.
func ParseStream(r io.Reader, phase config.PhaseName, ch chan<- harness.Event) {
	_ = parseStreamWithSession(r, phase, ch)
}

func parseStreamWithSession(r io.Reader, phase config.PhaseName, ch chan<- harness.Event) string {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), maxScannerBytes)

	var sessionID string

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var raw struct {
			Type       string `json:"type"`
			SessionID  string `json:"sessionId"`
			Text       string `json:"text"`
			Error      string `json:"error"`
			Success    *bool  `json:"success"`
			ToolName   string `json:"toolName"`
			ToolCallID string `json:"toolCallId"`
			Args       any    `json:"args"`
			Result     any    `json:"result"`
			IsError    bool   `json:"isError"`
			Usage      *struct {
				Input      int     `json:"input"`
				Output     int     `json:"output"`
				CacheRead  int     `json:"cacheRead"`
				CacheWrite int     `json:"cacheWrite"`
				CostUSD    float64 `json:"costUsd"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}

		if raw.SessionID != "" {
			sessionID = raw.SessionID
		}

		switch raw.Type {
		case "text_delta":
			ch <- harness.Event{Type: harness.EventTextDelta, Phase: phase, Harness: "pi", Timestamp: time.Now().UTC(), Text: raw.Text}
		case "tool_execution_start":
			b, _ := json.Marshal(raw.Args)
			ch <- harness.Event{Type: harness.EventToolCall, Phase: phase, Harness: "pi", Timestamp: time.Now().UTC(), ToolName: raw.ToolName, ToolCallID: raw.ToolCallID, ToolArgs: string(b)}
		case "tool_execution_end":
			b, _ := json.Marshal(raw.Result)

			out := string(b)
			if raw.IsError {
				errMsg := out
				if errMsg == "" || errMsg == "null" {
					if raw.ToolName != "" {
						errMsg = raw.ToolName + " failed"
					} else {
						errMsg = "tool failed"
					}
				}

				ch <- harness.Event{Type: harness.EventError, Phase: phase, Harness: "pi", Timestamp: time.Now().UTC(), ToolName: raw.ToolName, ToolCallID: raw.ToolCallID, Error: errMsg}
			} else {
				ch <- harness.Event{Type: harness.EventToolResult, Phase: phase, Harness: "pi", Timestamp: time.Now().UTC(), ToolName: raw.ToolName, ToolCallID: raw.ToolCallID, ToolOut: out}
			}
		case "token_usage", "message_end", "turn_end":
			if raw.Usage != nil {
				ch <- harness.Event{
					Type:      harness.EventTokenUsage,
					Phase:     phase,
					Harness:   "pi",
					Timestamp: time.Now().UTC(),
					Tokens: &harness.TokenUsage{
						Input:      raw.Usage.Input,
						Output:     raw.Usage.Output,
						CacheRead:  raw.Usage.CacheRead,
						CacheWrite: raw.Usage.CacheWrite,
						CostUSD:    raw.Usage.CostUSD,
					},
				}
			}
		case "response":
			if raw.Success != nil && !*raw.Success && raw.Error != "" {
				ch <- harness.Event{Type: harness.EventError, Phase: phase, Harness: "pi", Timestamp: time.Now().UTC(), Error: raw.Error}
			}
		case "agent_end":
			return sessionID
		case "error":
			if raw.Error != "" {
				ch <- harness.Event{Type: harness.EventError, Phase: phase, Harness: "pi", Timestamp: time.Now().UTC(), Error: raw.Error}
			}
		}
	}

	return sessionID
}
