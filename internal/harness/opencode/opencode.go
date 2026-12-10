package opencode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
)

const (
	maxScannerBytes      = 4 * 1024 * 1024
	defaultSSEDrainDelay = 100 * time.Millisecond
)

type sessionState struct {
	req             harness.SessionRequest
	nativeSessionID string
}

type Adapter struct {
	mu            sync.Mutex
	sessions      map[string]*sessionState
	seq           int
	serverURL     string
	standalone    bool
	serverCmd     *exec.Cmd
	httpClient    *http.Client
	sseDrainDelay time.Duration
}

func New() *Adapter {
	a := NewWithServer(os.Getenv("OPENCODE_SERVER_URL"))
	if os.Getenv("OPENCODE_STANDALONE") == "1" && a.serverURL == "" {
		a.standalone = true
	}

	return a
}

func NewStandalone() *Adapter {
	a := NewWithServer("")
	a.standalone = true

	return a
}

func NewWithServer(serverURL string) *Adapter {
	return &Adapter{
		sessions:      make(map[string]*sessionState),
		serverURL:     strings.TrimRight(serverURL, "/"),
		httpClient:    &http.Client{Timeout: 0},
		sseDrainDelay: defaultSSEDrainDelay,
	}
}

func (a *Adapter) Name() string { return "opencode" }

func (a *Adapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.seq++
	id := fmt.Sprintf("oc-%d", a.seq)
	a.sessions[id] = &sessionState{req: req}

	return harness.Session{
		ID:      id,
		Harness: a.Name(),
		Phase:   req.Phase,
		WorkDir: req.WorkDir,
	}, nil
}

func BuildArgs(req harness.SessionRequest, nativeSessionID string) []string {
	agent := req.Agent
	if agent == "" && req.Phase != "" {
		agent = "dxc/" + string(req.Phase)
	}

	args := []string{"run", "--format", "json"}
	if agent != "" {
		args = append(args, "--agent", agent)
	}

	if req.Model != "" {
		model := req.Model
		if req.Effort != "" && !strings.Contains(model, "#") {
			model += "#" + req.Effort
		}

		args = append(args, "--model", model)
	}

	if nativeSessionID != "" {
		args = append(args, "--session", nativeSessionID)
	}

	return args
}

func (a *Adapter) ensureStandaloneServer(ctx context.Context, workDir string) (string, error) {
	a.mu.Lock()
	if a.serverURL != "" {
		u := a.serverURL
		a.mu.Unlock()

		return u, nil
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		a.mu.Unlock()

		return "", fmt.Errorf("allocate port for opencode standalone: %w", err)
	}

	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	cmd := exec.Command("opencode", "serve", "--hostname", "127.0.0.1", "--port", fmt.Sprintf("%d", port))
	if workDir != "" {
		cmd.Dir = workDir
	}

	if err := cmd.Start(); err != nil {
		a.mu.Unlock()

		return "", fmt.Errorf("start opencode standalone server: %w", err)
	}

	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	a.serverCmd = cmd
	a.serverURL = url
	a.mu.Unlock()

	cleanup := func() {
		a.mu.Lock()
		if a.serverCmd == cmd {
			a.serverCmd = nil
			a.serverURL = ""
		}
		a.mu.Unlock()

		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			cleanup()

			return "", ctx.Err()
		}

		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url+"/session", nil)

		resp, err := a.httpClient.Do(req)
		if err == nil {
			resp.Body.Close()

			return url, nil
		}

		time.Sleep(100 * time.Millisecond)
	}

	cleanup()

	return "", fmt.Errorf("opencode standalone server did not become ready at %s", url)
}

func (a *Adapter) SendMessage(ctx context.Context, sessionID, prompt string) (<-chan harness.Event, error) {
	a.mu.Lock()
	st, ok := a.sessions[sessionID]
	serverURL := a.serverURL
	standalone := a.standalone
	a.mu.Unlock()

	if !ok {
		return nil, fmt.Errorf("session %q not found", sessionID)
	}

	if serverURL == "" && standalone {
		if _, err := a.ensureStandaloneServer(ctx, st.req.WorkDir); err != nil {
			return nil, err
		}

		a.mu.Lock()
		serverURL = a.serverURL
		a.mu.Unlock()
	}

	if serverURL != "" {
		return a.sendHTTP(ctx, st, prompt)
	}

	return a.sendCLI(ctx, st, prompt)
}

func (a *Adapter) sendHTTP(ctx context.Context, st *sessionState, prompt string) (<-chan harness.Event, error) {
	a.mu.Lock()
	nativeID := st.nativeSessionID
	a.mu.Unlock()

	if nativeID == "" {
		reqBody, _ := json.Marshal(map[string]any{"title": "dxc-" + string(st.req.Phase)})

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.serverURL+"/session", bytes.NewReader(reqBody))
		if err != nil {
			return nil, err
		}

		httpReq.Header.Set("Content-Type", "application/json")

		resp, err := a.httpClient.Do(httpReq)
		if err != nil {
			return nil, fmt.Errorf("opencode create session: %w", err)
		}

		var created struct {
			ID string `json:"id"`
		}

		_ = json.NewDecoder(resp.Body).Decode(&created)
		resp.Body.Close()

		if resp.StatusCode >= 300 || created.ID == "" {
			return nil, fmt.Errorf("opencode create session failed: status %d", resp.StatusCode)
		}

		nativeID = created.ID

		a.mu.Lock()
		st.nativeSessionID = nativeID
		a.mu.Unlock()
	}

	sseReq, err := http.NewRequestWithContext(ctx, http.MethodGet, a.serverURL+"/event", nil)
	if err != nil {
		return nil, err
	}

	sseResp, err := a.httpClient.Do(sseReq) //nolint:bodyclose // closed in streaming goroutine
	if err != nil {
		return nil, fmt.Errorf("opencode subscribe sse: %w", err)
	}

	agent := st.req.Agent
	if agent == "" && st.req.Phase != "" {
		agent = "dxc/" + string(st.req.Phase)
	}

	msgPayload := map[string]any{
		"parts": []map[string]any{{"type": "text", "text": prompt}},
	}
	if agent != "" {
		msgPayload["agent"] = agent
	}

	if st.req.Model != "" {
		modelSpec := st.req.Model
		variant := st.req.Effort

		if base, v, ok := strings.Cut(modelSpec, "#"); ok {
			modelSpec = base

			if variant == "" {
				variant = v
			}
		}

		if providerID, modelID, ok := strings.Cut(modelSpec, "/"); ok && providerID != "" && modelID != "" {
			msgPayload["model"] = map[string]string{
				"providerID": providerID,
				"modelID":    modelID,
			}
		} else {
			msgPayload["model"] = modelSpec
		}

		if variant != "" {
			msgPayload["variant"] = variant
		}
	} else if st.req.Effort != "" {
		msgPayload["variant"] = st.req.Effort
	}

	msgBytes, _ := json.Marshal(msgPayload)

	msgReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.serverURL+"/session/"+nativeID+"/message", bytes.NewReader(msgBytes))
	if err != nil {
		sseResp.Body.Close()

		return nil, err
	}

	msgReq.Header.Set("Content-Type", "application/json")

	ch := make(chan harness.Event, 32)
	go func() {
		defer close(ch)
		defer sseResp.Body.Close()

		ch <- harness.Event{Type: harness.EventStepStarted, Phase: st.req.Phase, Harness: a.Name(), Timestamp: time.Now().UTC()}

		msgErrCh := make(chan error, 1)

		go func() {
			resp, err := a.httpClient.Do(msgReq)
			if err != nil {
				msgErrCh <- err

				return
			}
			defer resp.Body.Close()

			if resp.StatusCode >= 300 {
				msgErrCh <- fmt.Errorf("opencode message status %d", resp.StatusCode)

				return
			}

			msgErrCh <- nil
		}()

		streamCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		streamDone := make(chan struct{})
		go func() {
			defer close(streamDone)

			parseStreamWithSession(sseResp.Body, st.req.Phase, nativeID, ch)
		}()

		drainDelay := a.sseDrainDelay
		if drainDelay <= 0 {
			drainDelay = defaultSSEDrainDelay
		}

		select {
		case err := <-msgErrCh:
			if err != nil {
				ch <- harness.Event{Type: harness.EventError, Phase: st.req.Phase, Harness: a.Name(), Timestamp: time.Now().UTC(), Error: err.Error()}

				cancel()

				_ = sseResp.Body.Close()

				<-streamDone
			} else {
				// Wait for session.idle (closing streamDone) or a short drain window for trailing SSE events.
				timer := time.NewTimer(drainDelay)
				select {
				case <-streamDone:
					timer.Stop()
				case <-timer.C:
					cancel()

					_ = sseResp.Body.Close()

					<-streamDone
				case <-ctx.Done():
					timer.Stop()
					cancel()

					_ = sseResp.Body.Close()

					<-streamDone
				}
			}
		case <-streamDone:
			// SSE stream ended (e.g. session.idle or server closed stream); wait for POST to finish.
			if err := <-msgErrCh; err != nil {
				ch <- harness.Event{Type: harness.EventError, Phase: st.req.Phase, Harness: a.Name(), Timestamp: time.Now().UTC(), Error: err.Error()}
			}
		case <-streamCtx.Done():
			_ = sseResp.Body.Close()

			<-streamDone
		}

		ch <- harness.Event{Type: harness.EventStepCompleted, Phase: st.req.Phase, Harness: a.Name(), Timestamp: time.Now().UTC()}
	}()

	return ch, nil
}

func (a *Adapter) sendCLI(ctx context.Context, st *sessionState, prompt string) (<-chan harness.Event, error) {
	a.mu.Lock()
	nativeID := st.nativeSessionID
	a.mu.Unlock()

	tmpFile, cleanup, err := harness.WritePromptTempFile("dxc-oc-prompt-*.txt", []byte(prompt))
	if err != nil {
		return nil, fmt.Errorf("create opencode prompt temp file: %w", err)
	}

	args := BuildArgs(st.req, nativeID)
	cmd := exec.CommandContext(ctx, "opencode", args...)
	cmd.Dir = st.req.WorkDir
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

		return nil, fmt.Errorf("start opencode: %w", err)
	}

	ch := make(chan harness.Event, 32)

	go func() {
		defer cleanup()
		defer close(ch)

		ch <- harness.Event{Type: harness.EventStepStarted, Phase: st.req.Phase, Harness: a.Name(), Timestamp: time.Now().UTC()}

		if sid := parseStreamWithSession(stdout, st.req.Phase, "", ch); sid != "" {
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
	delete(a.sessions, sessionID)
	remaining := len(a.sessions)

	cmd := a.serverCmd
	if remaining == 0 && cmd != nil {
		a.serverCmd = nil
		a.serverURL = ""
	}
	a.mu.Unlock()

	if remaining == 0 && cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}

	return nil
}

// ParseStream normalizes OpenCode JSONL/SSE lines into harness.Event values.
func ParseStream(r io.Reader, phase config.PhaseName, ch chan<- harness.Event) {
	_ = parseStreamWithSession(r, phase, "", ch)
}

func parseStreamWithSession(r io.Reader, phase config.PhaseName, filterSessionID string, ch chan<- harness.Event) string {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), maxScannerBytes)

	var sessionID string

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}

		line = strings.TrimPrefix(line, "data: ")

		var raw struct {
			Type      string          `json:"type"`
			SessionID string          `json:"sessionID"`
			Text      string          `json:"text"`
			Error     json.RawMessage `json:"error"`
			Part      struct {
				ID        string          `json:"id"`
				CallID    string          `json:"callID"`
				SessionID string          `json:"sessionID"`
				Type      string          `json:"type"`
				Text      string          `json:"text"`
				Tool      string          `json:"tool"`
				Input     json.RawMessage `json:"input"`
				Output    string          `json:"output"`
				Cost      float64         `json:"cost"`
				Tokens    *struct {
					Input     int `json:"input"`
					Output    int `json:"output"`
					Reasoning int `json:"reasoning"`
					Cache     struct {
						Read  int `json:"read"`
						Write int `json:"write"`
					} `json:"cache"`
				} `json:"tokens"`
				State struct {
					Status string          `json:"status"`
					Input  json.RawMessage `json:"input"`
					Output string          `json:"output"`
					Error  string          `json:"error"`
				} `json:"state"`
			} `json:"part"`
			Properties struct {
				SessionID string `json:"sessionID"`
				Delta     string `json:"delta"`
				Info      *struct {
					ID     string `json:"id"`
					Tokens *struct {
						Input     int `json:"input"`
						Output    int `json:"output"`
						Reasoning int `json:"reasoning"`
						Cache     struct {
							Read  int `json:"read"`
							Write int `json:"write"`
						} `json:"cache"`
					} `json:"tokens"`
					Cost float64 `json:"cost"`
				} `json:"info"`
				Message *struct {
					Tokens *struct {
						Input     int `json:"input"`
						Output    int `json:"output"`
						Reasoning int `json:"reasoning"`
						Cache     struct {
							Read  int `json:"read"`
							Write int `json:"write"`
						} `json:"cache"`
					} `json:"tokens"`
					Cost float64 `json:"cost"`
				} `json:"message"`
				Part struct {
					ID        string          `json:"id"`
					CallID    string          `json:"callID"`
					SessionID string          `json:"sessionID"`
					Type      string          `json:"type"`
					Text      string          `json:"text"`
					Tool      string          `json:"tool"`
					Input     json.RawMessage `json:"input"`
					Output    string          `json:"output"`
					Cost      float64         `json:"cost"`
					Tokens    *struct {
						Input     int `json:"input"`
						Output    int `json:"output"`
						Reasoning int `json:"reasoning"`
						Cache     struct {
							Read  int `json:"read"`
							Write int `json:"write"`
						} `json:"cache"`
					} `json:"tokens"`
					State struct {
						Status string          `json:"status"`
						Input  json.RawMessage `json:"input"`
						Output string          `json:"output"`
						Error  string          `json:"error"`
					} `json:"state"`
				} `json:"part"`
			} `json:"properties"`
			Tokens *harness.TokenUsage `json:"tokens"`
		}
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}

		evSessionID := raw.SessionID
		if evSessionID == "" {
			evSessionID = raw.Part.SessionID
		}

		if evSessionID == "" {
			evSessionID = raw.Properties.SessionID
		}

		if evSessionID == "" {
			evSessionID = raw.Properties.Part.SessionID
		}

		if filterSessionID != "" && evSessionID != "" && evSessionID != filterSessionID {
			continue
		}

		if evSessionID != "" {
			sessionID = evSessionID
		}

		if raw.Type == "session.idle" {
			return sessionID
		}

		ev := harness.Event{
			Phase:     phase,
			Harness:   "opencode",
			Timestamp: time.Now().UTC(),
		}

		switch raw.Type {
		case "message.updated":
			var tokUsage *harness.TokenUsage

			switch {
			case raw.Properties.Info != nil && raw.Properties.Info.Tokens != nil:
				t := raw.Properties.Info.Tokens
				tokUsage = &harness.TokenUsage{
					Input:      t.Input,
					Output:     t.Output,
					CacheRead:  t.Cache.Read,
					CacheWrite: t.Cache.Write,
					CostUSD:    raw.Properties.Info.Cost,
				}
			case raw.Properties.Message != nil && raw.Properties.Message.Tokens != nil:
				t := raw.Properties.Message.Tokens
				tokUsage = &harness.TokenUsage{
					Input:      t.Input,
					Output:     t.Output,
					CacheRead:  t.Cache.Read,
					CacheWrite: t.Cache.Write,
					CostUSD:    raw.Properties.Message.Cost,
				}
			case raw.Tokens != nil:
				tokUsage = raw.Tokens
			}

			if tokUsage != nil && (tokUsage.Input > 0 || tokUsage.Output > 0 || tokUsage.CacheRead > 0 || tokUsage.CacheWrite > 0) {
				ev.Type = harness.EventTokenUsage
				ev.Tokens = tokUsage
			} else {
				continue
			}
		case "message.part.updated":
			part := raw.Properties.Part
			switch part.Type {
			case "text":
				text := raw.Properties.Delta
				if text == "" {
					text = part.Text
				}

				if text == "" {
					continue
				}

				ev.Type = harness.EventTextDelta
				ev.Text = text
			case "reasoning", "thinking":
				text := raw.Properties.Delta
				if text == "" {
					text = part.Text
				}

				ev.Type = harness.EventThinking
				ev.Text = text
			case "tool", "tool-invocation", "tool_call":
				callID := part.CallID
				if callID == "" {
					callID = part.ID
				}

				ev.ToolCallID = callID

				switch {
				case part.State.Status == "completed" || (part.State.Status == "" && (part.State.Output != "" || part.Output != "")):
					ev.Type = harness.EventToolResult
					ev.ToolName = part.Tool

					ev.ToolOut = part.State.Output
					if ev.ToolOut == "" {
						ev.ToolOut = part.Output
					}
				case part.State.Status == "error":
					ev.Type = harness.EventError
					ev.ToolName = part.Tool

					ev.Error = part.State.Error
					if ev.Error == "" {
						ev.Error = part.Output
					}
				default:
					ev.Type = harness.EventToolCall
					ev.ToolName = part.Tool

					inRaw := part.State.Input
					if len(inRaw) == 0 {
						inRaw = part.Input
					}

					ev.ToolArgs = decodeRawJSON(inRaw)
				}
			case "step-finish", "step_finish":
				switch {
				case part.Tokens != nil:
					ev.Type = harness.EventTokenUsage
					ev.Tokens = &harness.TokenUsage{
						Input:      part.Tokens.Input,
						Output:     part.Tokens.Output,
						CacheRead:  part.Tokens.Cache.Read,
						CacheWrite: part.Tokens.Cache.Write,
						CostUSD:    part.Cost,
					}
				case raw.Tokens != nil:
					ev.Type = harness.EventTokenUsage
					ev.Tokens = raw.Tokens
				default:
					continue
				}
			default:
				continue
			}
		case "text", "text_delta":
			ev.Type = harness.EventTextDelta

			ev.Text = raw.Text
			if ev.Text == "" {
				ev.Text = raw.Part.Text
			}

			if ev.Text == "" {
				ev.Text = raw.Properties.Part.Text
			}
		case "tool_call", "tool-invocation", "tool_use":
			part := raw.Part
			if part.Tool == "" {
				part.Tool = raw.Properties.Part.Tool
			}

			callID := part.CallID
			if callID == "" {
				callID = raw.Properties.Part.CallID
			}

			if callID == "" {
				callID = part.ID
			}

			if callID == "" {
				callID = raw.Properties.Part.ID
			}

			ev.ToolCallID = callID

			status := part.State.Status
			if status == "" {
				status = raw.Properties.Part.State.Status
			}

			switch status {
			case "completed":
				ev.Type = harness.EventToolResult
				ev.ToolName = part.Tool

				ev.ToolOut = part.State.Output
				if ev.ToolOut == "" {
					ev.ToolOut = part.Output
				}

				if ev.ToolOut == "" {
					ev.ToolOut = raw.Properties.Part.State.Output
				}
			case "error":
				ev.Type = harness.EventError
				ev.ToolName = part.Tool

				ev.Error = part.State.Error
				if ev.Error == "" {
					ev.Error = raw.Properties.Part.State.Error
				}

				if ev.Error == "" {
					ev.Error = part.Tool + " failed"
				}
			default:
				ev.Type = harness.EventToolCall
				ev.ToolName = part.Tool

				inRaw := part.State.Input
				if len(inRaw) == 0 {
					inRaw = part.Input
				}

				if len(inRaw) == 0 {
					inRaw = raw.Properties.Part.State.Input
				}

				if len(inRaw) == 0 {
					inRaw = raw.Properties.Part.Input
				}

				ev.ToolArgs = decodeRawJSON(inRaw)
			}
		case "tool_result":
			ev.Type = harness.EventToolResult

			callID := raw.Part.CallID
			if callID == "" {
				callID = raw.Properties.Part.CallID
			}

			if callID == "" {
				callID = raw.Part.ID
			}

			if callID == "" {
				callID = raw.Properties.Part.ID
			}

			ev.ToolCallID = callID

			ev.ToolName = raw.Part.Tool
			if ev.ToolName == "" {
				ev.ToolName = raw.Properties.Part.Tool
			}

			ev.ToolOut = raw.Part.Output
			if ev.ToolOut == "" {
				ev.ToolOut = raw.Properties.Part.Output
			}
		case "step_finish", "step-finish", "token_usage":
			switch {
			case raw.Tokens != nil:
				ev.Type = harness.EventTokenUsage
				ev.Tokens = raw.Tokens
			case raw.Part.Tokens != nil:
				t := raw.Part.Tokens
				ev.Type = harness.EventTokenUsage
				ev.Tokens = &harness.TokenUsage{
					Input:      t.Input,
					Output:     t.Output,
					CacheRead:  t.Cache.Read,
					CacheWrite: t.Cache.Write,
					CostUSD:    raw.Part.Cost,
				}
			case raw.Properties.Part.Tokens != nil:
				t := raw.Properties.Part.Tokens
				ev.Type = harness.EventTokenUsage
				ev.Tokens = &harness.TokenUsage{
					Input:      t.Input,
					Output:     t.Output,
					CacheRead:  t.Cache.Read,
					CacheWrite: t.Cache.Write,
					CostUSD:    raw.Properties.Part.Cost,
				}
			case raw.Properties.Info != nil && raw.Properties.Info.Tokens != nil:
				t := raw.Properties.Info.Tokens
				ev.Type = harness.EventTokenUsage
				ev.Tokens = &harness.TokenUsage{
					Input:      t.Input,
					Output:     t.Output,
					CacheRead:  t.Cache.Read,
					CacheWrite: t.Cache.Write,
					CostUSD:    raw.Properties.Info.Cost,
				}
			default:
				continue
			}
		case "error", "session.error":
			ev.Type = harness.EventError

			ev.Error = extractErrorText(raw.Error)
			if ev.Error == "" {
				ev.Error = raw.Text
			}
		default:
			continue
		}

		ch <- ev
	}

	return sessionID
}

func extractErrorText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}

	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return s
		}
	}

	var obj struct {
		Name    string `json:"name"`
		Message string `json:"message"`
		Data    struct {
			Message string `json:"message"`
		} `json:"data"`
	}
	if err := json.Unmarshal(trimmed, &obj); err == nil {
		if obj.Data.Message != "" {
			if obj.Name != "" {
				return obj.Name + ": " + obj.Data.Message
			}

			return obj.Data.Message
		}

		if obj.Message != "" {
			return obj.Message
		}
	}

	return string(trimmed)
}

func decodeRawJSON(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}

	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return s
		}
	}

	return string(trimmed)
}
