package harness

import (
	"context"
	"os"
	"time"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
)

type EventType string

const (
	EventStepStarted     EventType = "step_started"
	EventStepCompleted   EventType = "step_completed"
	EventTextDelta       EventType = "text_delta"
	EventThinking        EventType = "thinking"
	EventMessageComplete EventType = "message_complete"
	EventToolCall        EventType = "tool_call"
	EventToolResult      EventType = "tool_result"
	EventTokenUsage      EventType = "token_usage"
	EventError           EventType = "error"
)

type TokenUsage struct {
	Input      int     `json:"input"`
	Output     int     `json:"output"`
	CacheRead  int     `json:"cache_read"`
	CacheWrite int     `json:"cache_write"`
	CostUSD    float64 `json:"cost_usd"`
}

type StepConfig struct {
	Harness  string   `json:"harness,omitempty"`
	Agent    string   `json:"agent,omitempty"`
	Model    string   `json:"model,omitempty"`
	Effort   string   `json:"effort,omitempty"`
	Mode     string   `json:"mode,omitempty"`
	Commands []string `json:"commands,omitempty"`
}

type Event struct {
	Type       EventType        `json:"type"`
	Phase      config.PhaseName `json:"phase,omitempty"`
	Harness    string           `json:"harness,omitempty"`
	Timestamp  time.Time        `json:"timestamp"`
	Text       string           `json:"text,omitempty"`
	ToolName   string           `json:"tool_name,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	ToolArgs   string           `json:"tool_args,omitempty"`
	ToolOut    string           `json:"tool_out,omitempty"`
	Tokens     *TokenUsage      `json:"tokens,omitempty"`
	Config     *StepConfig      `json:"config,omitempty"`
	Error      string           `json:"error,omitempty"`
}

type SessionRequest struct {
	Phase    config.PhaseName
	Agent    string
	WorkDir  string
	Model    string
	Effort   string
	PlanPath string
}

type Session struct {
	ID      string
	Harness string
	Phase   config.PhaseName
	WorkDir string
}

type Adapter interface {
	Name() string
	StartSession(ctx context.Context, req SessionRequest) (Session, error)
	SendMessage(ctx context.Context, sessionID, prompt string) (<-chan Event, error)
	Close(ctx context.Context, sessionID string) error
}

// WritePromptTempFile writes prompt bytes to a temporary file, rewinds to offset 0, and returns a cleanup function.
func WritePromptTempFile(prefix string, data []byte) (*os.File, func(), error) {
	f, err := os.CreateTemp("", prefix)
	if err != nil {
		return nil, nil, err
	}

	cleanup := func() {
		name := f.Name()
		_ = f.Close()
		_ = os.Remove(name)
	}
	if _, err := f.Write(data); err != nil {
		cleanup()

		return nil, nil, err
	}

	if _, err := f.Seek(0, 0); err != nil {
		cleanup()

		return nil, nil, err
	}

	return f, cleanup, nil
}
