package opencode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
)

func TestSendHTTPFiltersSessionAndDrainsTrailingSSE(t *testing.T) {
	sseReady := make(chan struct{})
	msgPosted := make(chan struct{})

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/session":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "oc-nat-1"})
		case r.Method == http.MethodGet && r.URL.Path == "/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			flusher.Flush()
			close(sseReady)
			<-msgPosted
			// Event for another session must be filtered out.
			fmt.Fprint(w, "data: {\"type\":\"text_delta\",\"sessionID\":\"other-sess\",\"text\":\"IGNORE\"}\n\n")
			// Event for our session.
			fmt.Fprint(w, "data: {\"type\":\"text_delta\",\"sessionID\":\"oc-nat-1\",\"text\":\"hello \"}\n\n")
			flusher.Flush()
			// Trailing event after POST already returned.
			time.Sleep(20 * time.Millisecond)
			fmt.Fprint(w, "data: {\"type\":\"text_delta\",\"sessionID\":\"oc-nat-1\",\"text\":\"world\"}\n\n")
			fmt.Fprint(w, "data: {\"type\":\"session.idle\",\"sessionID\":\"oc-nat-1\"}\n\n")
			flusher.Flush()
		case r.Method == http.MethodPost && r.URL.Path == "/session/oc-nat-1/message":
			<-sseReady
			close(msgPosted)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	adapter := NewWithServer(ts.URL)

	sess, err := adapter.StartSession(context.Background(), harness.SessionRequest{
		Phase: config.PhaseSpec,
		Agent: "dxc/spec",
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	ch, err := adapter.SendMessage(ctx, sess.ID, "build plan")
	if err != nil {
		t.Fatal(err)
	}

	var (
		texts            []string
		sawStart, sawEnd bool
	)

	for ev := range ch {
		switch ev.Type {
		case harness.EventStepStarted:
			sawStart = true
		case harness.EventStepCompleted:
			sawEnd = true
		case harness.EventTextDelta:
			texts = append(texts, ev.Text)
		case harness.EventError:
			t.Fatalf("unexpected error event: %s", ev.Error)
		case harness.EventThinking, harness.EventMessageComplete, harness.EventToolCall, harness.EventToolResult, harness.EventTokenUsage:
		}
	}

	if !sawStart || !sawEnd {
		t.Fatalf("expected step_started and step_completed, got start=%v end=%v", sawStart, sawEnd)
	}

	joined := strings.Join(texts, "")
	if joined != "hello world" {
		t.Fatalf("expected 'hello world' (filtered & trailing), got %q", joined)
	}
}

func TestSendHTTPMessageError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/session":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "oc-nat-err"})
		case r.Method == http.MethodGet && r.URL.Path == "/event":
			w.Header().Set("Content-Type", "text/event-stream")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case r.Method == http.MethodPost && r.URL.Path == "/session/oc-nat-err/message":
			http.Error(w, "bad request", http.StatusBadRequest)
		}
	}))
	defer ts.Close()

	adapter := NewWithServer(ts.URL)

	sess, err := adapter.StartSession(context.Background(), harness.SessionRequest{Phase: config.PhaseReview})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	ch, err := adapter.SendMessage(ctx, sess.ID, "review")
	if err != nil {
		t.Fatal(err)
	}

	var sawErr bool

	for ev := range ch {
		if ev.Type == harness.EventError && strings.Contains(ev.Error, "400") {
			sawErr = true
		}
	}

	if !sawErr {
		t.Fatalf("expected EventError with status 400")
	}
}

func TestSendHTTPModelSchemaAndV2PartUpdated(t *testing.T) {
	sseReady := make(chan struct{})
	msgPosted := make(chan struct{})

	var (
		gotModel   map[string]string
		gotVariant string
	)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/session":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "oc-v2-1"})
		case r.Method == http.MethodGet && r.URL.Path == "/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			flusher.Flush()
			close(sseReady)
			<-msgPosted
			fmt.Fprint(w, `data: {"type":"message.part.updated","properties":{"delta":"hi ","part":{"sessionID":"oc-v2-1","type":"text","text":"hi "}}}`+"\n\n")
			fmt.Fprint(w, `data: {"type":"message.part.updated","properties":{"part":{"sessionID":"oc-v2-1","type":"tool","tool":"read","state":{"status":"running","input":{"path":"go.mod"}}}}}`+"\n\n")
			fmt.Fprint(w, `data: {"type":"message.part.updated","properties":{"part":{"sessionID":"oc-v2-1","type":"tool","tool":"read","state":{"status":"completed","output":"module dxc"}}}}`+"\n\n")
			fmt.Fprint(w, `data: {"type":"message.part.updated","properties":{"part":{"sessionID":"oc-v2-1","type":"step-finish","cost":0.01,"tokens":{"input":10,"output":4,"cache":{"read":2,"write":1}}}}}`+"\n\n")
			fmt.Fprint(w, `data: {"type":"session.idle","sessionID":"oc-v2-1"}`+"\n\n")
			flusher.Flush()
		case r.Method == http.MethodPost && r.URL.Path == "/session/oc-v2-1/message":
			var body struct {
				Model   map[string]string `json:"model"`
				Variant string            `json:"variant"`
			}

			_ = json.NewDecoder(r.Body).Decode(&body)
			gotModel = body.Model
			gotVariant = body.Variant

			<-sseReady
			close(msgPosted)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	adapter := NewWithServer(ts.URL)

	sess, err := adapter.StartSession(context.Background(), harness.SessionRequest{
		Phase:  config.PhaseSpec,
		Model:  "openai/gpt-5",
		Effort: "high",
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	ch, err := adapter.SendMessage(ctx, sess.ID, "hello")
	if err != nil {
		t.Fatal(err)
	}

	var gotText, gotToolCall, gotToolRes, gotTokens bool

	for ev := range ch {
		switch ev.Type {
		case harness.EventTextDelta:
			if ev.Text == "hi " {
				gotText = true
			}
		case harness.EventToolCall:
			if ev.ToolName == "read" && strings.Contains(ev.ToolArgs, "go.mod") {
				gotToolCall = true
			}
		case harness.EventToolResult:
			if ev.ToolName == "read" && ev.ToolOut == "module dxc" {
				gotToolRes = true
			}
		case harness.EventTokenUsage:
			if ev.Tokens != nil && ev.Tokens.Input == 10 && ev.Tokens.CacheRead == 2 && ev.Tokens.CacheWrite == 1 {
				gotTokens = true
			}
		case harness.EventStepStarted, harness.EventStepCompleted, harness.EventThinking, harness.EventMessageComplete, harness.EventError:
		}
	}

	if gotModel["providerID"] != "openai" || gotModel["modelID"] != "gpt-5" || gotVariant != "high" {
		t.Fatalf("unexpected model/variant payload: model=%v variant=%q", gotModel, gotVariant)
	}

	if !gotText || !gotToolCall || !gotToolRes || !gotTokens {
		t.Fatalf("missing v2 events: text=%v call=%v res=%v tokens=%v", gotText, gotToolCall, gotToolRes, gotTokens)
	}
}

func TestParseStreamMessageUpdatedTokens(t *testing.T) {
	fixture := strings.Join([]string{
		`data: {"type":"message.updated","properties":{"info":{"id":"msg-1","tokens":{"input":120,"output":45,"reasoning":10,"cache":{"read":30,"write":15}},"cost":0.0025}}}`,
		`data: {"type":"session.idle"}`,
	}, "\n")

	ch := make(chan harness.Event, 4)
	ParseStream(strings.NewReader(fixture), config.PhaseImplement, ch)
	close(ch)

	var tokEv *harness.Event

	for ev := range ch {
		if ev.Type == harness.EventTokenUsage {
			e := ev
			tokEv = &e
		}
	}

	if tokEv == nil {
		t.Fatalf("expected EventTokenUsage event from message.updated")
	}

	if tokEv.Tokens.Input != 120 || tokEv.Tokens.Output != 45 || tokEv.Tokens.CacheRead != 30 || tokEv.Tokens.CacheWrite != 15 {
		t.Fatalf("unexpected tokens parsed: %+v", tokEv.Tokens)
	}
}

func TestParseStreamCLIStepFinishTokensAndObjectError(t *testing.T) {
	fixture := strings.Join([]string{
		`{"type":"tool_use","sessionID":"ses_1","part":{"tool":"read","state":{"status":"completed","input":{"path":"go.mod"},"output":"module dxc"}}}`,
		`{"type":"step_finish","sessionID":"ses_1","part":{"type":"step-finish","cost":0.0085,"tokens":{"input":4483,"output":68,"reasoning":162,"cache":{"read":100,"write":25}}}}`,
		`{"type":"error","sessionID":"ses_1","error":{"name":"ProviderError","data":{"message":"rate limited"}}}`,
	}, "\n")

	ch := make(chan harness.Event, 8)
	ParseStream(strings.NewReader(fixture), config.PhaseSpec, ch)
	close(ch)

	var gotToolRes, gotTokens, gotErr bool

	for ev := range ch {
		switch ev.Type {
		case harness.EventToolResult:
			if ev.ToolName == "read" && ev.ToolOut == "module dxc" {
				gotToolRes = true
			}
		case harness.EventTokenUsage:
			if ev.Tokens != nil && ev.Tokens.Input == 4483 && ev.Tokens.Output == 68 && ev.Tokens.CacheRead == 100 && ev.Tokens.CacheWrite == 25 {
				gotTokens = true
			}
		case harness.EventError:
			if strings.Contains(ev.Error, "ProviderError: rate limited") {
				gotErr = true
			}
		case harness.EventStepStarted, harness.EventStepCompleted, harness.EventTextDelta, harness.EventThinking, harness.EventMessageComplete, harness.EventToolCall:
		}
	}

	if !gotToolRes || !gotTokens || !gotErr {
		t.Fatalf("expected tool_result=%v, tokens=%v, error=%v", gotToolRes, gotTokens, gotErr)
	}
}

func TestParseStreamToolCallIDAndToolError(t *testing.T) {
	fixture := strings.Join([]string{
		`{"type":"message.part.updated","properties":{"part":{"id":"prt-1","callID":"call-123","type":"tool","tool":"bash","state":{"status":"running","input":{"command":"ls"}}}}}`,
		`{"type":"message.part.updated","properties":{"part":{"id":"prt-1","callID":"call-123","type":"tool","tool":"bash","state":{"status":"error","error":"exit code 1"}}}}`,
	}, "\n")

	ch := make(chan harness.Event, 8)
	ParseStream(strings.NewReader(fixture), config.PhaseImplement, ch)
	close(ch)

	var events []harness.Event
	for ev := range ch {
		events = append(events, ev)
	}

	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}

	if events[0].Type != harness.EventToolCall || events[0].ToolCallID != "call-123" || events[0].ToolName != "bash" {
		t.Fatalf("unexpected tool_call event: %+v", events[0])
	}

	if events[1].Type != harness.EventError || events[1].ToolCallID != "call-123" || events[1].ToolName != "bash" || events[1].Error != "exit code 1" {
		t.Fatalf("unexpected tool error event: %+v", events[1])
	}
}
