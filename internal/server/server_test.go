package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/engine"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
	"github.com/SchwarzDigits/devex-conductor/internal/store"
	"github.com/SchwarzDigits/devex-conductor/internal/workspace"
	"github.com/SchwarzDigits/devex-conductor/internal/worktree"
)

type mockSpecAdapter struct{}

func (m mockSpecAdapter) Name() string { return "opencode" }
func (m mockSpecAdapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	return harness.Session{ID: "mock-1", Harness: "opencode", Phase: req.Phase, WorkDir: req.WorkDir}, nil
}

func (m mockSpecAdapter) SendMessage(_ context.Context, _, prompt string) (<-chan harness.Event, error) {
	ch := make(chan harness.Event, 2)
	ch <- harness.Event{Type: harness.EventTextDelta, Phase: config.PhaseSpec, Harness: "opencode", Text: "Reply to: " + prompt}

	close(ch)

	return ch, nil
}
func (m mockSpecAdapter) Close(_ context.Context, _ string) error { return nil }

func initTestGitRepo(t *testing.T) string {
	t.Helper()

	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit := func(args ...string) {
		t.Helper()

		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit("add", "README.md")
	runGit("commit", "-m", "init")

	return repo
}

func TestServerRunsAndApprove(t *testing.T) {
	repo := initTestGitRepo(t)

	st, err := store.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewWithRegistry(st, config.Default(), harness.NewRegistry(), repo)

	body := bytes.NewBufferString(`{"id":"run-api-1","branch":"feat/ui"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/runs", body)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var created map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	workDir, _ := created["work_dir"].(string)
	if workDir == "" {
		t.Fatalf("expected work_dir in created run response")
	}

	// Approving before a plan exists in the worktree must fail with 400 Bad Request.
	reqNoPlan := httptest.NewRequest(http.MethodPost, "/api/runs/run-api-1/approve", nil)
	recNoPlan := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recNoPlan, reqNoPlan)

	if recNoPlan.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when approving without plan, got %d: %s", recNoPlan.Code, recNoPlan.Body.String())
	}

	// Create a plan file in docs/plans/ inside the worktree.
	planDir := filepath.Join(workDir, "docs", "plans")
	if err := os.MkdirAll(planDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(planDir, "2026-11-26-feat-ui.md"), []byte("# Plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/runs/run-api-1/approve", nil)
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec2.Code, rec2.Body.String())
	}

	var out map[string]any
	if err := json.Unmarshal(rec2.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}

	if out["phase"] != "implement" {
		t.Fatalf("expected phase=implement after approve, got %v", out["phase"])
	}

	if out["plan_path"] == "" || out["plan_path"] == nil {
		t.Fatalf("expected plan_path to be set after approve, got %v", out["plan_path"])
	}

	req3 := httptest.NewRequest(http.MethodGet, "/api/runs/run-api-1", nil)
	rec3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec3, req3)

	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/runs/:id, got %d", rec3.Code)
	}
}

func TestServerChatAndLiveSSE(t *testing.T) {
	repo := initTestGitRepo(t)

	st, err := store.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	reg := harness.NewRegistry()
	reg.Register(mockSpecAdapter{})
	srv := NewWithRegistry(st, config.Default(), reg, repo)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/api/runs", "application/json", strings.NewReader(`{"id":"run-sse-1","branch":"feat/sse"}`))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("create run failed: err=%v resp=%v", err, resp)
	}

	resp.Body.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/runs/run-sse-1/events", nil)

	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()

	chatResp, err := http.Post(ts.URL+"/api/runs/run-sse-1/chat", "application/json", strings.NewReader(`{"prompt":"hello spec"}`))
	if err != nil || chatResp.StatusCode != http.StatusAccepted {
		t.Fatalf("chat failed: err=%v resp=%v", err, chatResp)
	}

	chatResp.Body.Close()

	scanner := bufio.NewScanner(sseResp.Body)

	var gotUser, gotReply bool

	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "User: hello spec") {
			gotUser = true
		}

		if strings.Contains(line, "Reply to: hello spec") {
			gotReply = true

			break
		}
	}

	if !gotUser || !gotReply {
		t.Fatalf("expected live SSE user & reply events, gotUser=%v gotReply=%v", gotUser, gotReply)
	}
}

type recordingSpecAdapter struct {
	mu      sync.Mutex
	prompts []string
	closed  []string
	gate    chan struct{}
}

func (r *recordingSpecAdapter) Name() string { return "opencode" }
func (r *recordingSpecAdapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	return harness.Session{ID: "rec-1", Harness: "opencode", Phase: req.Phase, WorkDir: req.WorkDir}, nil
}

func (r *recordingSpecAdapter) SendMessage(_ context.Context, _, prompt string) (<-chan harness.Event, error) {
	r.mu.Lock()
	r.prompts = append(r.prompts, prompt)
	gate := r.gate
	r.mu.Unlock()

	ch := make(chan harness.Event, 2)
	go func() {
		defer close(ch)

		if gate != nil {
			<-gate
		}

		ch <- harness.Event{Type: harness.EventTextDelta, Phase: config.PhaseSpec, Harness: "opencode", Text: "ok"}
	}()

	return ch, nil
}

func (r *recordingSpecAdapter) Close(_ context.Context, id string) error {
	r.mu.Lock()
	r.closed = append(r.closed, id)
	r.mu.Unlock()

	return nil
}

func TestServerDefaultRepoDirAndWorktree(t *testing.T) {
	parent := t.TempDir()

	repo := filepath.Join(parent, "myrepo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit := func(args ...string) {
		t.Helper()

		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit("add", "README.md")
	runGit("commit", "-m", "init")

	st, err := store.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewWithRegistry(st, config.Default(), harness.NewRegistry(), repo)
	req := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(`{"id":"run-wt-1","branch":"feat/webui"}`))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var run engine.RunState
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil {
		t.Fatal(err)
	}

	wantWT, _ := worktree.SiblingPath(repo, "feat/webui")
	if run.RepoDir != repo || run.WorkDir != wantWT {
		t.Fatalf("expected repo_dir=%s work_dir=%s, got repo_dir=%s work_dir=%s", repo, wantWT, run.RepoDir, run.WorkDir)
	}
}

func TestServerChatErrorsAndRefinePlanFeedback(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Empty registry -> handleChat must return 500 rather than 202.
	srvNoAdapter := NewWithRegistry(st, config.Default(), harness.NewRegistry(), "")
	_ = st.SaveRun(engine.RunState{ID: "run-err", Phase: config.PhaseSpec, Status: engine.StatusWaiting})
	errReq := httptest.NewRequest(http.MethodPost, "/api/runs/run-err/chat", strings.NewReader(`{"prompt":"hi"}`))
	errRec := httptest.NewRecorder()
	srvNoAdapter.Handler().ServeHTTP(errRec, errReq)

	if errRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when adapter missing, got %d", errRec.Code)
	}

	// Refine Plan in Specify -> feedback forwarded and cleared, session closed on approve.
	recAdapter := &recordingSpecAdapter{}
	reg := harness.NewRegistry()
	reg.Register(recAdapter)
	srv := NewWithRegistry(st, config.Default(), reg, "")
	_ = st.SaveRun(engine.RunState{ID: "run-ref", Phase: config.PhaseImplement, Status: engine.StatusRunning, PlanPath: "docs/plans/plan.md"})

	// Chat and approve without from=spec must return 409 Conflict when not in spec/waiting_approval.
	conflictChatReq := httptest.NewRequest(http.MethodPost, "/api/runs/run-ref/chat", strings.NewReader(`{"prompt":"hi"}`))
	conflictChatRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(conflictChatRec, conflictChatReq)

	if conflictChatRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on chat outside spec/waiting_approval, got %d", conflictChatRec.Code)
	}

	conflictAppReq := httptest.NewRequest(http.MethodPost, "/api/runs/run-ref/approve", nil)
	conflictAppRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(conflictAppRec, conflictAppReq)

	if conflictAppRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on approve outside spec/waiting_approval, got %d", conflictAppRec.Code)
	}

	reenterReq := httptest.NewRequest(http.MethodPost, "/api/runs/run-ref/approve", strings.NewReader(`{"from":"spec","note":"add oauth"}`))
	reenterRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(reenterRec, reenterReq)

	if reenterRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on reenter, got %d", reenterRec.Code)
	}

	chatReq := httptest.NewRequest(http.MethodPost, "/api/runs/run-ref/chat", strings.NewReader(`{"prompt":"update plan"}`))
	chatRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(chatRec, chatReq)

	if chatRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 on chat, got %d", chatRec.Code)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		r, _ := st.GetRun("run-ref")

		recAdapter.mu.Lock()
		n := len(recAdapter.prompts)
		recAdapter.mu.Unlock()

		if n == 1 && r.Feedback == "" {
			break
		}

		time.Sleep(10 * time.Millisecond)
	}

	recAdapter.mu.Lock()
	if len(recAdapter.prompts) != 1 || !strings.Contains(recAdapter.prompts[0], "add oauth") || !strings.Contains(recAdapter.prompts[0], "update plan") {
		t.Fatalf("expected feedback+prompt forwarded, got %v", recAdapter.prompts)
	}
	recAdapter.mu.Unlock()

	r, _ := st.GetRun("run-ref")
	if r.Feedback != "" {
		t.Fatalf("expected feedback cleared after spec turn, got %q", r.Feedback)
	}

	// Approve should close cached spec session.
	appReq := httptest.NewRequest(http.MethodPost, "/api/runs/run-ref/approve", nil)
	appRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(appRec, appReq)

	if appRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on approve, got %d", appRec.Code)
	}

	recAdapter.mu.Lock()
	closedCount := len(recAdapter.closed)
	recAdapter.mu.Unlock()

	if closedCount == 0 {
		t.Fatalf("expected spec session to be closed on approve")
	}
}

func TestServerProjectEndpointsAndConfigCRUD(t *testing.T) {
	wsRoot := t.TempDir()

	projDir := filepath.Join(wsRoot, "my-service")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("git", "-C", projDir, "init")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, string(out))
	}

	cfgContent := "max_iterations: 7\n"
	if err := os.WriteFile(filepath.Join(projDir, ".dxc.yaml"), []byte(cfgContent), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.New(wsRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), wsRoot, 4)

	// 1. GET /api/projects
	req := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/projects, got %d", rec.Code)
	}

	var projects []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &projects); err != nil {
		t.Fatal(err)
	}

	if len(projects) != 1 || projects[0]["name"] != "my-service" || projects[0]["has_config"] != true {
		t.Fatalf("unexpected projects output: %+v", projects)
	}

	// 2. GET /api/projects/my-service/config
	reqCfg := httptest.NewRequest(http.MethodGet, "/api/projects/my-service/config", nil)
	recCfg := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recCfg, reqCfg)

	if recCfg.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET config, got %d", recCfg.Code)
	}

	var cfgResp map[string]string

	_ = json.Unmarshal(recCfg.Body.Bytes(), &cfgResp)
	if !strings.Contains(cfgResp["config"], "max_iterations: 7") {
		t.Fatalf("unexpected config content: %q", cfgResp["config"])
	}

	// 3. PUT /api/projects/my-service/config with invalid YAML
	badReq := httptest.NewRequest(http.MethodPut, "/api/projects/my-service/config", strings.NewReader("invalid: [yaml"))
	badRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(badRec, badReq)

	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad YAML, got %d", badRec.Code)
	}

	// 4. PUT /api/projects/my-service/config with valid YAML
	goodYAML := "max_iterations: 10\n"
	goodReq := httptest.NewRequest(http.MethodPut, "/api/projects/my-service/config", strings.NewReader(goodYAML))
	goodRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(goodRec, goodReq)

	if goodRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for good YAML, got %d: %s", goodRec.Code, goodRec.Body.String())
	}

	data, _ := os.ReadFile(filepath.Join(projDir, ".dxc.yaml"))
	if string(data) != goodYAML {
		t.Fatalf("expected updated file content %q, got %q", goodYAML, string(data))
	}

	// 5. GET /api/projects/my-service/runs
	runsReq := httptest.NewRequest(http.MethodGet, "/api/projects/my-service/runs", nil)
	runsRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(runsRec, runsReq)

	if runsRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on project runs, got %d", runsRec.Code)
	}
}

func TestServerWorktreeLockConflict(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), "", 4)

	started := make(chan struct{})
	blocker := make(chan struct{})
	srv.executeWorkflow = func(ctx context.Context, state engine.RunState, cfg config.Config, onEvent func(harness.Event)) (engine.RunState, error) {
		close(started)
		<-blocker

		state.Status = engine.StatusCompleted

		return state, nil
	}

	repo := initTestGitRepo(t)
	srv = NewServer(st, config.Default(), harness.NewRegistry(), repo, 4)
	srv.executeWorkflow = func(ctx context.Context, state engine.RunState, cfg config.Config, onEvent func(harness.Event)) (engine.RunState, error) {
		close(started)
		<-blocker

		return state, nil
	}

	wtPath, err := worktree.Ensure(repo, "feat/dup")
	if err != nil {
		t.Fatal(err)
	}

	run1 := engine.RunState{
		ID:        "run-1",
		RepoDir:   repo,
		WorkDir:   wtPath,
		Branch:    "feat/dup",
		Phase:     config.PhaseImplement,
		Status:    engine.StatusRunning,
		Iteration: 1,
	}
	_ = st.SaveRun(run1)

	// Launch run 1 in background
	srv.launchPipeline(run1)
	<-started

	// Now try to create or approve a second run on the exact same worktree
	req := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(`{"id":"run-2","branch":"feat/dup"}`))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when worktree is locked, got %d: %s", rec.Code, rec.Body.String())
	}

	close(blocker)
}

func TestServerConcurrencyThrottling(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Max concurrency: 2
	srv := NewServer(st, config.Default(), harness.NewRegistry(), "", 2)

	var mu sync.Mutex

	activeCount := 0
	maxObserved := 0
	releaseCh := make(chan struct{})

	srv.executeWorkflow = func(ctx context.Context, state engine.RunState, cfg config.Config, onEvent func(harness.Event)) (engine.RunState, error) {
		mu.Lock()

		activeCount++
		if activeCount > maxObserved {
			maxObserved = activeCount
		}
		mu.Unlock()

		<-releaseCh

		mu.Lock()
		activeCount--
		mu.Unlock()

		state.Status = engine.StatusCompleted

		return state, nil
	}

	// Launch 3 runs on 3 separate worktrees
	for i := 1; i <= 3; i++ {
		r := engine.RunState{
			ID:        fmt.Sprintf("conc-run-%d", i),
			WorkDir:   filepath.Join(t.TempDir(), fmt.Sprintf("wt-%d", i)),
			Phase:     config.PhaseImplement,
			Status:    engine.StatusRunning,
			Iteration: 1,
		}
		_ = st.SaveRun(r)
		srv.launchPipeline(r)
	}

	// Give goroutines time to acquire semaphore
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	if activeCount != 2 {
		t.Fatalf("expected exactly 2 concurrent runs running, got %d", activeCount)
	}
	mu.Unlock()

	// Release runs
	close(releaseCh)

	// Wait for 3rd run to finish
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	if maxObserved > 2 {
		t.Fatalf("expected concurrency not to exceed 2, but max was %d", maxObserved)
	}
	mu.Unlock()
}

func TestServerPipelineEventPersistence(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), "", 4)

	done := make(chan struct{})
	srv.executeWorkflow = func(ctx context.Context, state engine.RunState, cfg config.Config, onEvent func(harness.Event)) (engine.RunState, error) {
		defer close(done)

		ev := harness.Event{
			Type:      harness.EventTokenUsage,
			Phase:     config.PhaseImplement,
			Harness:   "codex",
			Timestamp: time.Now().UTC(),
			Tokens: &harness.TokenUsage{
				Input:      500,
				Output:     120,
				CacheRead:  60,
				CacheWrite: 20,
			},
		}
		_ = st.AppendEvent(state.ID, ev)
		onEvent(ev)

		state.Status = engine.StatusCompleted

		return state, nil
	}

	run := engine.RunState{
		ID:        "run-persist-ev",
		WorkDir:   t.TempDir(),
		Phase:     config.PhaseImplement,
		Status:    engine.StatusRunning,
		Iteration: 1,
	}
	_ = st.SaveRun(run)

	srv.launchPipeline(run)
	<-done

	// Verify token summary in store
	summary, err := st.GetTokenSummary("run-persist-ev")
	if err != nil {
		t.Fatal(err)
	}

	if summary.Total.Input != 500 || summary.Total.Output != 120 || summary.Total.CacheRead != 60 || summary.Total.CacheWrite != 20 {
		t.Fatalf("expected persisted token usage without double counting, got %+v", summary.Total)
	}
}

func TestServerActivityPreservedOnError(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), "", 4)
	srv.emitAndBroadcast("run-err-act", harness.Event{
		Type:  harness.EventStepStarted,
		Phase: config.PhaseSpec,
	})

	if srv.getActivity("run-err-act") == nil {
		t.Fatal("expected activity after EventStepStarted")
	}

	srv.emitAndBroadcast("run-err-act", harness.Event{
		Type:  harness.EventError,
		Phase: config.PhaseSpec,
		Error: "Permission denied: shell",
	})

	if srv.getActivity("run-err-act") == nil {
		t.Fatal("expected activity to remain active after non-fatal EventError")
	}

	srv.emitAndBroadcast("run-err-act", harness.Event{
		Type:  harness.EventStepCompleted,
		Phase: config.PhaseSpec,
	})

	if srv.getActivity("run-err-act") != nil {
		t.Fatal("expected activity to clear after EventStepCompleted")
	}
}

func TestServerWorkspaceInit(t *testing.T) {
	tmpDir := t.TempDir()

	st, err := store.New(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), tmpDir, 4)

	req := httptest.NewRequest(http.MethodPost, "/api/workspace/init", strings.NewReader(`{"force":true}`))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/workspace/init, got %d: %s", rec.Code, rec.Body.String())
	}

	if _, err := os.Stat(filepath.Join(tmpDir, ".dxc.yaml")); err != nil {
		t.Fatalf("expected .dxc.yaml to be created: %v", err)
	}
}

func TestServerMandatoryWorktree(t *testing.T) {
	repo := initTestGitRepo(t)

	st, err := store.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	reg := harness.NewRegistry()
	reg.Register(&mockBranchAdapter{
		name:     "opencode",
		response: `{"branch":"feat/add-user-profile-settings","title":"Add user profile settings"}`,
	})
	srv := NewServer(st, config.Default(), reg, repo, 4)

	// 1. Direct primary repo run (work_dir == repo_dir) must be rejected with 400.
	reqRoot := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(`{"id":"run-root","repo_dir":"`+repo+`","work_dir":"`+repo+`","branch":"main"}`))
	recRoot := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recRoot, reqRoot)

	if recRoot.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when work_dir == repo_dir, got %d: %s", recRoot.Code, recRoot.Body.String())
	}

	// 2. Non-worktree directory must be rejected with 400.
	plainDir := filepath.Join(t.TempDir(), "repo--fake")
	_ = os.MkdirAll(plainDir, 0o755)
	reqPlain := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(`{"id":"run-plain","repo_dir":"`+repo+`","work_dir":"`+plainDir+`"}`))
	recPlain := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recPlain, reqPlain)

	if recPlain.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-git worktree dir, got %d: %s", recPlain.Code, recPlain.Body.String())
	}

	// 3. Task prompt without explicit branch auto-derives branch, title, and creates isolated worktree.
	reqTask := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(`{"id":"run-task","prompt":"Add user profile settings"}`))
	recTask := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recTask, reqTask)

	if recTask.Code != http.StatusCreated {
		t.Fatalf("expected 201 for task prompt run, got %d: %s", recTask.Code, recTask.Body.String())
	}

	var created engine.RunState
	if err := json.Unmarshal(recTask.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	if created.Branch != "feat/add-user-profile-settings" {
		t.Fatalf("expected derived branch feat/add-user-profile-settings, got %q", created.Branch)
	}

	if created.Title != "Add user profile settings" {
		t.Fatalf("expected derived title 'Add user profile settings', got %q", created.Title)
	}

	if created.WorkDir == created.RepoDir || created.WorkDir == "" {
		t.Fatalf("expected isolated work_dir != repo_dir, got work_dir=%q repo_dir=%q", created.WorkDir, created.RepoDir)
	}
}

func TestServerActivityTracking(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), "", 4)
	_ = st.SaveRun(engine.RunState{
		ID:        "run-act-1",
		Title:     "Activity Test",
		WorkDir:   t.TempDir(),
		Phase:     config.PhaseImplement,
		Status:    engine.StatusRunning,
		Iteration: 1,
	})

	srv.emitAndStore("run-act-1", harness.Event{
		Type:     harness.EventToolCall,
		Phase:    config.PhaseImplement,
		ToolName: "edit",
	})

	req := httptest.NewRequest(http.MethodGet, "/api/runs/run-act-1", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var detail map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}

	act, ok := detail["current_activity"].(map[string]any)
	if !ok || act["kind"] != "tool" || act["tool_name"] != "edit" {
		t.Fatalf("expected current_activity tool=edit, got %#v", detail["current_activity"])
	}

	srv.emitAndStore("run-act-1", harness.Event{
		Type:  harness.EventThinking,
		Phase: config.PhaseImplement,
	})

	listReq := httptest.NewRequest(http.MethodGet, "/api/runs", nil)
	listRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(listRec, listReq)

	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/runs, got %d", listRec.Code)
	}

	var list []map[string]any
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}

	if len(list) != 1 {
		t.Fatalf("expected 1 run, got %d", len(list))
	}

	listAct, ok := list[0]["current_activity"].(map[string]any)
	if !ok || listAct["kind"] != "thinking" {
		t.Fatalf("expected thinking activity in /api/runs, got %#v", list[0]["current_activity"])
	}

	srv.emitAndStore("run-act-1", harness.Event{
		Type:  harness.EventStepCompleted,
		Phase: config.PhaseImplement,
	})

	if got := srv.getActivity("run-act-1"); got != nil {
		t.Fatalf("expected activity cleared after step_completed, got %+v", got)
	}
}

type mockBranchAdapter struct {
	name      string
	response  string
	startErr  error
	streamErr string
	reqs      []harness.SessionRequest
}

func (m *mockBranchAdapter) Name() string { return m.name }
func (m *mockBranchAdapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	m.reqs = append(m.reqs, req)
	if m.startErr != nil {
		return harness.Session{}, m.startErr
	}

	return harness.Session{ID: "mock-branch-1", Harness: m.name, WorkDir: req.WorkDir}, nil
}

func (m *mockBranchAdapter) SendMessage(_ context.Context, _, _ string) (<-chan harness.Event, error) {
	ch := make(chan harness.Event, 2)
	if m.streamErr != "" {
		ch <- harness.Event{Type: harness.EventError, Text: m.streamErr}
	} else {
		ch <- harness.Event{Type: harness.EventTextDelta, Text: m.response}

		ch <- harness.Event{Type: harness.EventStepCompleted}
	}

	close(ch)

	return ch, nil
}
func (m *mockBranchAdapter) Close(_ context.Context, _ string) error { return nil }

func TestServerLLMBranchAndTitleDerivation(t *testing.T) {
	repo := initTestGitRepo(t)

	st, err := store.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	adapter := &mockBranchAdapter{
		name:     "opencode",
		response: `{"branch":"feat/shrink-dialog-arrow","title":"Shrink Dialog Arrow"}`,
	}
	reg := harness.NewRegistry()
	reg.Register(adapter)

	cfg := config.Default()
	cfg.Phases[config.PhaseMetadata] = config.PhaseConfig{
		Harness: "opencode",
		Agent:   "dxc/spec",
		Model:   "test-model",
		Effort:  "low",
	}
	srv := NewServer(st, cfg, reg, repo, 4)

	body := `{"id":"run-llm-1","prompt":"Make the down arrow in the dialog smaller","repo_dir":` + fmt.Sprintf("%q", repo) + `}`
	req := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(body))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var created engine.RunState
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	if created.Branch != "feat/shrink-dialog-arrow" {
		t.Fatalf("expected LLM branch feat/shrink-dialog-arrow, got %q", created.Branch)
	}

	if created.Title != "Shrink Dialog Arrow" {
		t.Fatalf("expected LLM title 'Shrink Dialog Arrow', got %q", created.Title)
	}

	if len(adapter.reqs) != 1 {
		t.Fatalf("expected 1 StartSession call, got %d", len(adapter.reqs))
	}

	if adapter.reqs[0].Phase != config.PhaseMetadata || adapter.reqs[0].Agent != "dxc/spec" || adapter.reqs[0].Model != "test-model" || adapter.reqs[0].Effort != "low" {
		t.Fatalf("unexpected SessionRequest: %+v", adapter.reqs[0])
	}

	// Duplicate derived branch receives -2 suffix.
	bodyDup := `{"id":"run-llm-dup","prompt":"Make the down arrow in the dialog smaller","repo_dir":` + fmt.Sprintf("%q", repo) + `}`
	reqDup := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(bodyDup))
	recDup := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDup, reqDup)

	if recDup.Code != http.StatusCreated {
		t.Fatalf("expected 201 for duplicate derived branch, got %d: %s", recDup.Code, recDup.Body.String())
	}

	var createdDup engine.RunState
	if err := json.Unmarshal(recDup.Body.Bytes(), &createdDup); err != nil {
		t.Fatal(err)
	}

	if createdDup.Branch != "feat/shrink-dialog-arrow-2" {
		t.Fatalf("expected deduplicated branch feat/shrink-dialog-arrow-2, got %q", createdDup.Branch)
	}

	// Explicit branch is preserved unchanged (never suffixed).
	bodyExplicit := `{"id":"run-llm-explicit","prompt":"Explicit branch test","branch":"feat/explicit-keep","repo_dir":` + fmt.Sprintf("%q", repo) + `}`
	reqExplicit := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(bodyExplicit))
	recExplicit := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recExplicit, reqExplicit)

	if recExplicit.Code != http.StatusCreated {
		t.Fatalf("expected 201 for explicit branch, got %d: %s", recExplicit.Code, recExplicit.Body.String())
	}

	var createdExplicit engine.RunState
	if err := json.Unmarshal(recExplicit.Body.Bytes(), &createdExplicit); err != nil {
		t.Fatal(err)
	}

	if createdExplicit.Branch != "feat/explicit-keep" {
		t.Fatalf("expected explicit branch feat/explicit-keep, got %q", createdExplicit.Branch)
	}

	// Failure cases must return 502 Bad Gateway with zero runs or worktrees created.
	failCases := []struct {
		name string
		reg  *harness.Registry
		cfg  config.Config
	}{
		{
			name: "invalid json",
			reg: func() *harness.Registry {
				r := harness.NewRegistry()
				r.Register(&mockBranchAdapter{name: "opencode", response: "not valid json"})

				return r
			}(),
			cfg: cfg,
		},
		{
			name: "stream EventError",
			reg: func() *harness.Registry {
				r := harness.NewRegistry()
				r.Register(&mockBranchAdapter{name: "opencode", streamErr: "model rate limited"})

				return r
			}(),
			cfg: cfg,
		},
		{
			name: "StartSession error",
			reg: func() *harness.Registry {
				r := harness.NewRegistry()
				r.Register(&mockBranchAdapter{name: "opencode", startErr: fmt.Errorf("binary not found")})

				return r
			}(),
			cfg: cfg,
		},
		{
			name: "missing adapter",
			reg:  harness.NewRegistry(),
			cfg:  cfg,
		},
	}

	for i, tc := range failCases {
		t.Run(tc.name, func(t *testing.T) {
			failRepo := initTestGitRepo(t)

			failStore, err := store.New(failRepo)
			if err != nil {
				t.Fatal(err)
			}
			defer failStore.Close()

			failSrv := NewServer(failStore, tc.cfg, tc.reg, failRepo, 4)
			runID := fmt.Sprintf("run-fail-%d", i)
			reqFail := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(`{"id":"`+runID+`","prompt":"Should abort cleanly","repo_dir":`+fmt.Sprintf("%q", failRepo)+`}`))
			recFail := httptest.NewRecorder()
			failSrv.Handler().ServeHTTP(recFail, reqFail)

			if recFail.Code != http.StatusBadGateway {
				t.Fatalf("expected 502 Bad Gateway for %s, got %d: %s", tc.name, recFail.Code, recFail.Body.String())
			}

			runs, err := failStore.ListRuns()
			if err != nil {
				t.Fatal(err)
			}

			if len(runs) != 0 {
				t.Fatalf("expected 0 runs persisted on 502, got %d", len(runs))
			}
		})
	}
}

func TestServerApproveFromSpecReturnsWaiting(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), "", 4)
	_ = st.SaveRun(engine.RunState{
		ID:        "run-spec-resume",
		Title:     "Spec Resume",
		WorkDir:   t.TempDir(),
		Phase:     config.PhaseImplement,
		Status:    engine.StatusCompleted,
		Iteration: 1,
	})

	req := httptest.NewRequest(http.MethodPost, "/api/runs/run-spec-resume/approve", strings.NewReader(`{"from":"spec","note":"refine"}`))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var updated engine.RunState
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}

	if updated.Phase != config.PhaseSpec {
		t.Fatalf("expected phase spec, got %q", updated.Phase)
	}

	if updated.Status != engine.StatusWaiting {
		t.Fatalf("expected status waiting_approval, got %q", updated.Status)
	}
}

func TestServerRunCancel(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), "", 4)

	blockCh := make(chan struct{})
	startedCh := make(chan struct{})
	cancelledCh := make(chan struct{})

	srv.executeWorkflow = func(ctx context.Context, state engine.RunState, cfg config.Config, onEvent func(harness.Event)) (engine.RunState, error) {
		close(startedCh)

		select {
		case <-blockCh:
			state.Status = engine.StatusCompleted

			return state, nil
		case <-ctx.Done():
			close(cancelledCh)

			return state, ctx.Err()
		}
	}

	run := engine.RunState{
		ID:        "run-to-cancel",
		WorkDir:   t.TempDir(),
		Phase:     config.PhaseImplement,
		Status:    engine.StatusRunning,
		Iteration: 1,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	srv.launchPipeline(run)
	<-startedCh

	// Send POST /api/runs/run-to-cancel/cancel
	req := httptest.NewRequest(http.MethodPost, "/api/runs/run-to-cancel/cancel", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on cancel, got %d: %s", rec.Code, rec.Body.String())
	}

	// Verify cancellation context unblocked
	select {
	case <-cancelledCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for execution context cancellation")
	}

	// Verify status in store
	saved, err := st.GetRun("run-to-cancel")
	if err != nil {
		t.Fatal(err)
	}

	if saved.Status != engine.StatusFailed || saved.LastError != "Cancelled by user" {
		t.Fatalf("expected failed status with 'Cancelled by user', got status=%q last_error=%q", saved.Status, saved.LastError)
	}
}

func TestServerRunDeleteWithWorktree(t *testing.T) {
	repo := initTestGitRepo(t)

	st, err := store.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), repo, 4)

	wtPath, err := worktree.Ensure(repo, "feat/to-delete")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(wtPath); err != nil {
		t.Fatalf("worktree directory does not exist: %v", err)
	}

	run := engine.RunState{
		ID:        "run-delete-me",
		RepoDir:   repo,
		WorkDir:   wtPath,
		Branch:    "feat/to-delete",
		Phase:     config.PhaseImplement,
		Status:    engine.StatusRunning,
		Iteration: 1,
	}
	_ = st.SaveRun(run)
	_ = st.AppendEvent("run-delete-me", harness.Event{
		Type:      harness.EventTextDelta,
		Phase:     config.PhaseImplement,
		Timestamp: time.Now().UTC(),
		Text:      "running step",
	})

	// DELETE /api/runs/run-delete-me
	req := httptest.NewRequest(http.MethodDelete, "/api/runs/run-delete-me", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on DELETE, got %d: %s", rec.Code, rec.Body.String())
	}

	// Verify run is gone from DB
	if _, err := st.GetRun("run-delete-me"); err == nil {
		t.Fatalf("expected run to be deleted from store")
	}

	// Verify worktree directory is removed from disk
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("expected worktree %s to be removed from disk", wtPath)
	}

	// GET /api/runs/run-delete-me should return 404
	getReq := httptest.NewRequest(http.MethodGet, "/api/runs/run-delete-me", nil)
	getRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(getRec, getReq)

	if getRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for deleted run, got %d", getRec.Code)
	}
}

func TestServerActivePhasesProjectOverride(t *testing.T) {
	wsRoot := t.TempDir()

	projDir := filepath.Join(wsRoot, "service-x")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("git", "-C", projDir, "init")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, string(out))
	}

	cmd2 := exec.Command("git", "-C", projDir, "config", "user.email", "test@example.com")
	_ = cmd2.Run()
	cmd3 := exec.Command("git", "-C", projDir, "config", "user.name", "Test")
	_ = cmd3.Run()
	_ = os.WriteFile(filepath.Join(projDir, "README.md"), []byte("hello\n"), 0o644)
	_ = exec.Command("git", "-C", projDir, "add", "README.md").Run()
	_ = exec.Command("git", "-C", projDir, "commit", "-m", "init").Run()

	// Project disables review, enables coverage
	customConfig := `
max_iterations: 8
phases:
  review:
    enabled: false
  coverage:
    enabled: true
`
	if err := os.WriteFile(filepath.Join(projDir, ".dxc.yaml"), []byte(customConfig), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.New(wsRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	reg := harness.NewRegistry()
	reg.Register(&mockBranchAdapter{
		name:     "opencode",
		response: `{"branch":"feat/add-analytics-tracking","title":"Add Analytics Tracking"}`,
	})
	srv := NewServer(st, config.Default(), reg, wsRoot, 4)

	// Create run using prompt only
	body := `{"project_id":"service-x","prompt":"Add analytics tracking"}`
	createReq := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(body))
	createRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(createRec, createReq)

	if createRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on run creation, got %d: %s", createRec.Code, createRec.Body.String())
	}

	var created engine.RunState
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	if created.MaxIterations != 8 {
		t.Fatalf("expected max_iterations=8 from project .dxc.yaml, got %d", created.MaxIterations)
	}

	if created.Branch != "feat/add-analytics-tracking" {
		t.Fatalf("expected derived branch feat/add-analytics-tracking, got %q", created.Branch)
	}

	// Query GET /api/runs/{id} and check active_phases
	getReq := httptest.NewRequest(http.MethodGet, "/api/runs/"+created.ID, nil)
	getRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(getRec, getReq)

	if getRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", getRec.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(getRec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}

	rawPhases, ok := resp["active_phases"].([]any)
	if !ok {
		t.Fatalf("expected active_phases in response, got %+v", resp["active_phases"])
	}

	phases := make([]string, len(rawPhases))
	for i, v := range rawPhases {
		phases[i] = v.(string)
	}

	// Expect spec, implement, verify, coverage, finalize (review disabled)
	expected := []string{"spec", "implement", "verify", "coverage", "finalize"}
	if fmt.Sprintf("%v", phases) != fmt.Sprintf("%v", expected) {
		t.Fatalf("expected active_phases %v, got %v", expected, phases)
	}
}

func TestServerConfigValidationAndWorkflowOrderedYAML(t *testing.T) {
	wsRoot := t.TempDir()

	projDir := filepath.Join(wsRoot, "proj-a")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if out, err := exec.Command("git", "-C", projDir, "init").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, string(out))
	}

	st, err := store.New(wsRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), wsRoot, 4)

	// PUT /api/workspace/config rejects unsupported harness
	for _, phase := range []string{"metadata", "finalize"} {
		body := fmt.Sprintf(`{"phases":{%q:{"harness":"unknown-harness"}}}`, phase)
		req := httptest.NewRequest(http.MethodPut, "/api/workspace/config", strings.NewReader(body))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for unsupported harness on %s in workspace config, got %d: %s", phase, rec.Code, rec.Body.String())
		}
	}

	// PUT /api/projects/{id}/config rejects unsupported harness
	for _, phase := range []string{"metadata", "finalize"} {
		body := fmt.Sprintf(`{"phases":{%q:{"harness":"unknown-harness"}}}`, phase)
		req := httptest.NewRequest(http.MethodPut, "/api/projects/proj-a/config", strings.NewReader(body))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for unsupported harness on %s in project config, got %d: %s", phase, rec.Code, rec.Body.String())
		}
	}

	// PUT /api/projects/{id}/config writes phases in workflow order
	body := `{"phases":{"finalize":{"harness":"opencode","effort":"low"},"metadata":{"harness":"opencode","effort":"low"},"implement":{"harness":"opencode","effort":"medium"}}}`
	req := httptest.NewRequest(http.MethodPut, "/api/projects/proj-a/config", strings.NewReader(body))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid project config, got %d: %s", rec.Code, rec.Body.String())
	}

	raw, err := os.ReadFile(filepath.Join(projDir, ".dxc.yaml"))
	if err != nil {
		t.Fatalf("failed to read .dxc.yaml: %v", err)
	}

	yamlStr := string(raw)
	metaIdx := strings.Index(yamlStr, "metadata:")
	implIdx := strings.Index(yamlStr, "implement:")

	finIdx := strings.Index(yamlStr, "finalize:")
	if metaIdx == -1 || implIdx == -1 || finIdx == -1 || (metaIdx >= implIdx || implIdx >= finIdx) {
		t.Fatalf("expected workflow-ordered phases (metadata < implement < finalize), got:\n%s", yamlStr)
	}
}

func TestServerProjectFavoritesAndSorting(t *testing.T) {
	wsRoot := t.TempDir()

	for _, name := range []string{"zeta-service", "alpha-service"} {
		dir := filepath.Join(wsRoot, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}

		if out, err := exec.Command("git", "-C", dir, "init").CombinedOutput(); err != nil {
			t.Fatalf("git init %s: %v\n%s", name, err, string(out))
		}

		_ = exec.Command("git", "-C", dir, "config", "user.email", "test@example.com").Run()
		_ = exec.Command("git", "-C", dir, "config", "user.name", "Test").Run()
		_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte(name), 0o644)
		_ = exec.Command("git", "-C", dir, "add", "README.md").Run()
		_ = exec.Command("git", "-C", dir, "commit", "-m", "init").Run()
	}

	st, err := store.New(wsRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), wsRoot, 4)

	// 1. Initial GET /api/projects -> alphabetical: alpha-service, zeta-service (neither favorite)
	req1 := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	rec1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/projects, got %d", rec1.Code)
	}

	var projects []workspace.ProjectInfo
	if err := json.Unmarshal(rec1.Body.Bytes(), &projects); err != nil {
		t.Fatal(err)
	}

	if len(projects) != 2 || projects[0].Name != "alpha-service" || projects[1].Name != "zeta-service" {
		t.Fatalf("expected initial order alpha-service, zeta-service; got %+v", projects)
	}

	if projects[0].IsFavorite || projects[1].IsFavorite {
		t.Fatalf("expected neither project to be favorite initially")
	}

	// 2. PUT /api/projects/zeta-service/favorite with explicit {"favorite": true}
	req2 := httptest.NewRequest(http.MethodPut, "/api/projects/zeta-service/favorite", strings.NewReader(`{"favorite": true}`))
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on favorite PUT, got %d: %s", rec2.Code, rec2.Body.String())
	}

	var favResp map[string]any
	if err := json.Unmarshal(rec2.Body.Bytes(), &favResp); err != nil {
		t.Fatal(err)
	}

	if favResp["project_id"] != "zeta-service" || favResp["is_favorite"] != true {
		t.Fatalf("unexpected favorite response: %+v", favResp)
	}

	// 3. GET /api/projects -> zeta-service first because it's favorited!
	req3 := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	rec3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec3, req3)

	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec3.Code)
	}

	var projects2 []workspace.ProjectInfo
	if err := json.Unmarshal(rec3.Body.Bytes(), &projects2); err != nil {
		t.Fatal(err)
	}

	if len(projects2) != 2 || projects2[0].Name != "zeta-service" || !projects2[0].IsFavorite {
		t.Fatalf("expected zeta-service first and favorite=true, got %+v", projects2)
	}

	if projects2[1].Name != "alpha-service" || projects2[1].IsFavorite {
		t.Fatalf("expected alpha-service second and favorite=false, got %+v", projects2)
	}

	// 4. PUT /api/projects/zeta-service/favorite with empty body (toggle to false)
	req4 := httptest.NewRequest(http.MethodPut, "/api/projects/zeta-service/favorite", nil)
	rec4 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec4, req4)

	if rec4.Code != http.StatusOK {
		t.Fatalf("expected 200 on toggle PUT, got %d", rec4.Code)
	}

	var toggleResp map[string]any

	_ = json.Unmarshal(rec4.Body.Bytes(), &toggleResp)
	if toggleResp["is_favorite"] != false {
		t.Fatalf("expected toggled favorite=false, got %+v", toggleResp)
	}

	// 5. GET /api/projects -> reverts to alpha-service first
	req5 := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	rec5 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec5, req5)

	var projects3 []workspace.ProjectInfo

	_ = json.Unmarshal(rec5.Body.Bytes(), &projects3)
	if projects3[0].Name != "alpha-service" || projects3[1].Name != "zeta-service" {
		t.Fatalf("expected order back to alpha-service, zeta-service; got %+v", projects3)
	}
}

func TestServerDeleteRunWhileSSEConnected(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), "", 4)

	run := engine.RunState{
		ID:        "run-sse-delete",
		WorkDir:   t.TempDir(),
		Phase:     config.PhaseImplement,
		Status:    engine.StatusRunning,
		Iteration: 1,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	sseDone := make(chan error, 1)
	sseConnected := make(chan struct{})

	go func() {
		resp, err := http.Get(ts.URL + "/api/runs/run-sse-delete/events")
		if err != nil {
			sseDone <- err

			return
		}
		defer resp.Body.Close()

		close(sseConnected)

		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
		}

		sseDone <- scanner.Err()
	}()

	select {
	case <-sseConnected:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE connection")
	}

	// Wait briefly to ensure handleEvents has subscribed and entered its select loop.
	deadline := time.Now().Add(2 * time.Second)

	for {
		srv.mu.Lock()
		n := len(srv.subscribers["run-sse-delete"])
		srv.mu.Unlock()

		if n > 0 {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for SSE subscriber registration")
		}

		time.Sleep(5 * time.Millisecond)
	}

	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/runs/run-sse-delete", nil)

	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE failed: %v", err)
	}

	delResp.Body.Close()

	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on DELETE, got %d", delResp.StatusCode)
	}

	select {
	case err := <-sseDone:
		if err != nil {
			t.Fatalf("SSE reader error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE stream to close after delete")
	}
}

func TestServerSpecHistoryReconstructedAfterRestart(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	run := engine.RunState{
		ID:        "run-spec-restart",
		WorkDir:   t.TempDir(),
		Phase:     config.PhaseSpec,
		Status:    engine.StatusWaiting,
		Iteration: 1,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	recAdapter1 := &recordingSpecAdapter{}
	reg1 := harness.NewRegistry()
	reg1.Register(recAdapter1)
	srv1 := NewWithRegistry(st, config.Default(), reg1, "")

	sendChat := func(srv *Server, adapter *recordingSpecAdapter, prompt string, expectedPrompts int) string {
		req := httptest.NewRequest(http.MethodPost, "/api/runs/run-spec-restart/chat", strings.NewReader(fmt.Sprintf(`{"prompt":%q}`, prompt)))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusAccepted {
			t.Fatalf("expected 202 on chat %q, got %d: %s", prompt, rec.Code, rec.Body.String())
		}

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			adapter.mu.Lock()
			n := len(adapter.prompts)
			adapter.mu.Unlock()
			srv.mu.Lock()
			_, running := srv.running[run.ID]
			srv.mu.Unlock()

			if n == expectedPrompts && !running {
				break
			}

			time.Sleep(10 * time.Millisecond)
		}

		adapter.mu.Lock()
		defer adapter.mu.Unlock()

		if len(adapter.prompts) != expectedPrompts {
			t.Fatalf("expected %d prompts, got %d", expectedPrompts, len(adapter.prompts))
		}

		return adapter.prompts[expectedPrompts-1]
	}

	// Turn 1: fresh session, no history prefix.
	p1 := sendChat(srv1, recAdapter1, "Build an auth service", 1)
	if strings.Contains(p1, "Previous conversation history") {
		t.Fatalf("did not expect history prefix on turn 1, got %q", p1)
	}

	// Turn 2: same server, active in-memory session, no history prefix.
	p2 := sendChat(srv1, recAdapter1, "Use JWT tokens", 2)
	if strings.Contains(p2, "Previous conversation history") {
		t.Fatalf("did not expect history prefix on turn 2 with live session, got %q", p2)
	}

	// Simulate server restart: new Server + new Registry sharing the same SQLite store.
	recAdapter2 := &recordingSpecAdapter{}
	reg2 := harness.NewRegistry()
	reg2.Register(recAdapter2)
	srv2 := NewWithRegistry(st, config.Default(), reg2, "")

	// Turn 3: after restart, session is empty so prior dialogue must be reconstructed.
	p3 := sendChat(srv2, recAdapter2, "Add refresh tokens too", 1)
	for _, want := range []string{
		"Previous conversation history",
		"Build an auth service",
		"Use JWT tokens",
		"Assistant:\nok",
		"Add refresh tokens too",
	} {
		if !strings.Contains(p3, want) {
			t.Fatalf("expected reconstructed prompt to contain %q, got:\n%s", want, p3)
		}
	}

	if strings.Count(p3, "Add refresh tokens too") != 1 {
		t.Fatalf("expected current prompt to appear exactly once, got:\n%s", p3)
	}

	// Turn 4: live session on srv2 again, no duplicate history prefix.
	p4 := sendChat(srv2, recAdapter2, "Looks good, write the plan", 2)
	if strings.Contains(p4, "Previous conversation history") {
		t.Fatalf("did not expect history prefix on turn 4 with live session, got %q", p4)
	}
}

func TestServerBroadcastUnsubscribeRace(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), "", 4)

	const runID = "run-race"

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			ch := srv.subscribe(runID)
			srv.broadcast(runID, harness.Event{Type: harness.EventTextDelta, Text: "hi"})
			srv.unsubscribe(runID, ch)
			// Calling unsubscribe twice must also be safe.
			srv.unsubscribe(runID, ch)
		})
	}

	wg.Wait()
}

type blockingSpecAdapter struct {
	started chan struct{}
	release chan struct{}
}

func (b *blockingSpecAdapter) Name() string { return "opencode" }
func (b *blockingSpecAdapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	return harness.Session{ID: "block-1", Harness: "opencode", Phase: req.Phase, WorkDir: req.WorkDir}, nil
}

func (b *blockingSpecAdapter) SendMessage(_ context.Context, _, _ string) (<-chan harness.Event, error) {
	ch := make(chan harness.Event, 2)

	go func() {
		select {
		case b.started <- struct{}{}:
		default:
		}

		<-b.release

		ch <- harness.Event{Type: harness.EventTextDelta, Phase: config.PhaseSpec, Harness: "opencode", Text: "done"}

		close(ch)
	}()

	return ch, nil
}
func (b *blockingSpecAdapter) Close(_ context.Context, _ string) error { return nil }

func TestSpecStepRecordingAndActiveStepExposure(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	adapter := &blockingSpecAdapter{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	reg := harness.NewRegistry()
	reg.Register(adapter)
	srv := NewWithRegistry(st, config.Default(), reg, "")

	run := engine.RunState{
		ID:        "run-spec-timer",
		RepoDir:   t.TempDir(),
		WorkDir:   t.TempDir(),
		Phase:     config.PhaseSpec,
		Status:    engine.StatusWaiting,
		Iteration: 1,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatalf("SaveRun: %v", err)
	}

	done := make(chan struct{})

	go func() {
		srv.runSpecTurn(run, adapter, config.Default().Phases[config.PhaseSpec], "first prompt")
		close(done)
	}()

	<-adapter.started

	req := httptest.NewRequest(http.MethodGet, "/api/runs/"+run.ID, nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/runs status=%d body=%s", rec.Code, rec.Body.String())
	}

	var payload struct {
		ActiveStep *ActiveStepState   `json:"active_step"`
		Steps      []store.StepRecord `json:"steps"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if payload.ActiveStep == nil || payload.ActiveStep.Phase != string(config.PhaseSpec) {
		t.Fatalf("expected active_step for spec while running, got %+v", payload.ActiveStep)
	}

	close(adapter.release)
	<-done

	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/runs/"+run.ID, nil))

	var payload2 struct {
		ActiveStep *ActiveStepState   `json:"active_step"`
		Steps      []store.StepRecord `json:"steps"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &payload2); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if payload2.ActiveStep != nil {
		t.Fatalf("expected active_step to be nil after step_completed, got %+v", payload2.ActiveStep)
	}

	if len(payload2.Steps) != 1 || payload2.Steps[0].Phase != config.PhaseSpec || payload2.Steps[0].Status != "passed" {
		t.Fatalf("expected 1 passed spec StepRecord, got %+v", payload2.Steps)
	}

	// Second turn accumulates a second StepRecord.
	srv.runSpecTurn(run, mockSpecAdapter{}, config.Default().Phases[config.PhaseSpec], "second prompt")

	steps, err := st.ListSteps(run.ID)
	if err != nil {
		t.Fatalf("ListSteps: %v", err)
	}

	if len(steps) != 2 {
		t.Fatalf("expected 2 spec StepRecords across 2 turns, got %d", len(steps))
	}

	// Cancel clears active_step.
	srv.updateActivity(run.ID, harness.Event{Type: harness.EventStepStarted, Phase: config.PhaseImplement, Timestamp: time.Now().UTC()})

	if srv.getActiveStep(run.ID) == nil {
		t.Fatalf("expected active_step to be set")
	}

	cancelRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(cancelRec, httptest.NewRequest(http.MethodPost, "/api/runs/"+run.ID+"/cancel", nil))

	if cancelRec.Code != http.StatusOK {
		t.Fatalf("cancel status=%d", cancelRec.Code)
	}

	if srv.getActiveStep(run.ID) != nil {
		t.Fatalf("expected active_step to be cleared on cancel")
	}
}

type capturingSpecAdapter struct {
	mu          sync.Mutex
	lastMessage string
	messages    []string
	done        chan struct{}
}

func (c *capturingSpecAdapter) Name() string { return "opencode" }
func (c *capturingSpecAdapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	return harness.Session{ID: "cap-1", Harness: "opencode", Phase: req.Phase, WorkDir: req.WorkDir}, nil
}

func (c *capturingSpecAdapter) SendMessage(_ context.Context, _, msg string) (<-chan harness.Event, error) {
	c.mu.Lock()
	c.lastMessage = msg
	c.messages = append(c.messages, msg)
	c.mu.Unlock()

	ch := make(chan harness.Event, 1)
	ch <- harness.Event{Type: harness.EventStepCompleted, Phase: config.PhaseSpec, Timestamp: time.Now().UTC()}

	close(ch)

	if c.done != nil {
		select {
		case <-c.done:
		default:
			close(c.done)
		}
	}

	return ch, nil
}
func (c *capturingSpecAdapter) Close(_ context.Context, _ string) error { return nil }

func TestServerContextFileAttachments(t *testing.T) {
	repo := initTestGitRepo(t)

	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	capAdapter := &capturingSpecAdapter{done: make(chan struct{})}
	reg := harness.NewRegistry()
	reg.Register(capAdapter)
	srv := NewServer(st, config.Default(), reg, repo, 4)

	t.Run("invalid multipart upload returns 400 without creating run", func(t *testing.T) {
		var body bytes.Buffer

		mw := multipart.NewWriter(&body)
		_ = mw.WriteField("repo_dir", repo)
		_ = mw.WriteField("branch", "feat/bad-upload")
		_ = mw.WriteField("prompt", "test bad upload")
		fw, _ := mw.CreateFormFile("files", "archive.zip")
		_, _ = fw.Write([]byte("not-allowed"))
		_ = mw.Close()

		req := httptest.NewRequest(http.MethodPost, "/api/runs", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())

		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
		}

		runs, err := st.ListRuns()
		if err != nil {
			t.Fatal(err)
		}

		if len(runs) != 0 {
			t.Fatalf("expected 0 runs after failed upload, got %d", len(runs))
		}
	})

	t.Run("multipart upload persists files, injects prompt, lists, and serves safely", func(t *testing.T) {
		var body bytes.Buffer

		mw := multipart.NewWriter(&body)
		_ = mw.WriteField("repo_dir", repo)
		_ = mw.WriteField("branch", "feat/ctx-upload")
		_ = mw.WriteField("title", "Inspect Attached Screenshot")
		_ = mw.WriteField("prompt", "inspect attached screenshot and log")
		fw1, _ := mw.CreateFormFile("files", "image.png")
		_, _ = fw1.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'})
		fw2, _ := mw.CreateFormFile("files", "error.log")
		_, _ = fw2.Write([]byte("panic: nil pointer"))
		_ = mw.Close()

		req := httptest.NewRequest(http.MethodPost, "/api/runs", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())

		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
		}

		var created engine.RunState
		if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
			t.Fatalf("unmarshal created run: %v", err)
		}

		var sentPrompt string

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			capAdapter.mu.Lock()
			for _, m := range capAdapter.messages {
				if strings.Contains(m, "Attached Context Files (.dxc/context/):") {
					sentPrompt = m

					break
				}
			}
			capAdapter.mu.Unlock()

			if sentPrompt != "" {
				break
			}

			time.Sleep(10 * time.Millisecond)
		}

		if !strings.Contains(sentPrompt, ".dxc/context/error.log") || !strings.Contains(sentPrompt, "Attached Context Files (.dxc/context/):") {
			capAdapter.mu.Lock()
			allMsgs := append([]string(nil), capAdapter.messages...)
			capAdapter.mu.Unlock()
			t.Errorf("expected Specify prompt to reference .dxc/context/ files, got messages: %v", allMsgs)
		}

		// GET /api/runs/{id} includes context_files
		getRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/api/runs/"+created.ID, nil))

		if getRec.Code != http.StatusOK {
			t.Fatalf("GET run status=%d", getRec.Code)
		}

		var runDetail struct {
			ContextFiles []workspace.ContextFileInfo `json:"context_files"`
		}
		if err := json.Unmarshal(getRec.Body.Bytes(), &runDetail); err != nil {
			t.Fatalf("unmarshal run detail: %v", err)
		}

		if len(runDetail.ContextFiles) != 2 {
			t.Fatalf("expected 2 context_files, got %d", len(runDetail.ContextFiles))
		}

		// GET /api/runs/{id}/context/{filename} serves valid file with nosniff
		fileRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(fileRec, httptest.NewRequest(http.MethodGet, "/api/runs/"+created.ID+"/context/error.log", nil))

		if fileRec.Code != http.StatusOK {
			t.Fatalf("GET context file status=%d", fileRec.Code)
		}

		if fileRec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("expected X-Content-Type-Options: nosniff, got %q", fileRec.Header().Get("X-Content-Type-Options"))
		}

		if fileRec.Body.String() != "panic: nil pointer" {
			t.Errorf("unexpected file body: %q", fileRec.Body.String())
		}

		// Traversal attempt rejected
		travRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(travRec, httptest.NewRequest(http.MethodGet, "/api/runs/"+created.ID+"/context/..%2Fsecret.txt", nil))

		if travRec.Code != http.StatusBadRequest {
			t.Errorf("expected 400 for traversal attempt, got %d", travRec.Code)
		}
	})
}

func TestGlobalEventsSSENotifications(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), "", 4)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	evCh := make(chan GlobalNotificationEvent, 16)
	ctx := t.Context()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := http.DefaultClient.Do(req) //nolint:bodyclose // closed via defer below
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream, got %q", ct)
	}

	go func() {
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}

			var ev GlobalNotificationEvent
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err == nil {
				evCh <- ev
			}
		}
	}()

	deadline := time.Now().Add(2 * time.Second)

	for {
		srv.mu.Lock()
		n := len(srv.globalSubscribers)
		srv.mu.Unlock()

		if n == 1 {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for global SSE subscriber")
		}

		time.Sleep(10 * time.Millisecond)
	}

	readEvent := func(expectedKind string) GlobalNotificationEvent {
		t.Helper()

		select {
		case ev := <-evCh:
			if ev.Kind != expectedKind {
				t.Fatalf("expected kind %q, got %q (%+v)", expectedKind, ev.Kind, ev)
			}

			return ev
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for %q notification", expectedKind)

			return GlobalNotificationEvent{}
		}
	}

	// 1. No replay on connect
	select {
	case ev := <-evCh:
		t.Fatalf("unexpected replayed event on connect: %+v", ev)
	case <-time.After(30 * time.Millisecond):
	}

	// 2. Spec turn without plan -> spec_question
	specAdapter := &blockingSpecAdapter{
		started: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	close(specAdapter.release)

	runNoPlan := engine.RunState{
		ID:        "run-spec-question",
		Title:     "Question Run",
		WorkDir:   t.TempDir(),
		Phase:     config.PhaseSpec,
		Status:    engine.StatusWaiting,
		Iteration: 1,
	}
	if err := st.SaveRun(runNoPlan); err != nil {
		t.Fatal(err)
	}

	srv.runSpecTurn(runNoPlan, specAdapter, config.PhaseConfig{Harness: "opencode"}, "Clarify?")

	evQ := readEvent("spec_question")
	if evQ.RunID != runNoPlan.ID {
		t.Fatalf("expected run_id %q, got %q", runNoPlan.ID, evQ.RunID)
	}

	// 3. Spec turn with plan in docs/plans/ -> plan_ready
	planDir := t.TempDir()
	if out, err := exec.Command("git", "-C", planDir, "init").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, string(out))
	}

	if err := os.MkdirAll(filepath.Join(planDir, "docs", "plans"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(planDir, "docs", "plans", "2026-11-26-test.md"), []byte("# Plan"), 0o644); err != nil {
		t.Fatal(err)
	}

	runWithPlan := engine.RunState{
		ID:        "run-plan-ready",
		Title:     "Plan Run",
		WorkDir:   planDir,
		Phase:     config.PhaseSpec,
		Status:    engine.StatusWaiting,
		Iteration: 1,
	}
	if err := st.SaveRun(runWithPlan); err != nil {
		t.Fatal(err)
	}

	srv.runSpecTurn(runWithPlan, specAdapter, config.PhaseConfig{Harness: "opencode"}, "Make plan")

	evP := readEvent("plan_ready")
	if evP.RunID != runWithPlan.ID || evP.PlanPath != "docs/plans/2026-11-26-test.md" {
		t.Fatalf("unexpected plan_ready event: %+v", evP)
	}

	// 4. launchPipeline completing (even after intermediate harness.EventError) -> only run_completed
	srv.executeWorkflow = func(_ context.Context, r engine.RunState, _ config.Config, emit func(harness.Event)) (engine.RunState, error) {
		emit(harness.Event{Type: harness.EventError, Phase: config.PhaseVerify, Error: "recoverable test failure"})

		r.Status = engine.StatusCompleted
		r.Phase = config.PhaseFinalize
		_ = st.SaveRun(r)

		return r, nil
	}
	runComplete := engine.RunState{
		ID:        "run-complete",
		Title:     "Complete Run",
		WorkDir:   t.TempDir(),
		Phase:     config.PhaseImplement,
		Status:    engine.StatusRunning,
		Iteration: 1,
	}
	_ = st.SaveRun(runComplete)
	srv.launchPipeline(runComplete)

	evC := readEvent("run_completed")
	if evC.RunID != runComplete.ID {
		t.Fatalf("expected run_id %q, got %q", runComplete.ID, evC.RunID)
	}

	// 5. launchPipeline failing with non-cancelled error -> persists StatusFailed and emits run_failed
	srv.executeWorkflow = func(_ context.Context, r engine.RunState, _ config.Config, _ func(harness.Event)) (engine.RunState, error) {
		return r, fmt.Errorf("boom pipeline error")
	}
	runFailErr := engine.RunState{
		ID:        "run-fail-err",
		Title:     "Fail Err Run",
		WorkDir:   t.TempDir(),
		Phase:     config.PhaseImplement,
		Status:    engine.StatusRunning,
		Iteration: 1,
	}
	_ = st.SaveRun(runFailErr)
	srv.launchPipeline(runFailErr)

	evF := readEvent("run_failed")
	if evF.RunID != runFailErr.ID || evF.Message != "boom pipeline error" {
		t.Fatalf("unexpected run_failed event: %+v", evF)
	}

	savedFail, err := st.GetRun(runFailErr.ID)
	if err != nil || savedFail.Status != engine.StatusFailed {
		t.Fatalf("expected persisted StatusFailed, got %+v (err=%v)", savedFail, err)
	}

	// 6. Manual cancel -> no run_failed notification
	cancelledStarted := make(chan struct{})
	srv.executeWorkflow = func(wctx context.Context, r engine.RunState, _ config.Config, _ func(harness.Event)) (engine.RunState, error) {
		close(cancelledStarted)
		<-wctx.Done()

		return r, wctx.Err()
	}
	runCancel := engine.RunState{
		ID:        "run-cancel-no-notify",
		Title:     "Cancel Run",
		WorkDir:   t.TempDir(),
		Phase:     config.PhaseImplement,
		Status:    engine.StatusRunning,
		Iteration: 1,
	}
	_ = st.SaveRun(runCancel)
	srv.launchPipeline(runCancel)
	<-cancelledStarted

	cancelReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/runs/"+runCancel.ID+"/cancel", nil)

	cancelResp, err := http.DefaultClient.Do(cancelReq)
	if err != nil {
		t.Fatal(err)
	}

	cancelResp.Body.Close()

	select {
	case ev := <-evCh:
		t.Fatalf("expected no notification on manual cancel, got %+v", ev)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestWorkspaceStatusEndpoint(t *testing.T) {
	// 1. Invalid empty workspace
	emptyDir := t.TempDir()

	stEmpty, err := store.New(emptyDir)
	if err != nil {
		t.Fatal(err)
	}
	defer stEmpty.Close()

	srvEmpty := NewServer(stEmpty, config.Default(), harness.NewRegistry(), emptyDir, 4)
	req1 := httptest.NewRequest(http.MethodGet, "/api/workspace/status", nil)
	rec1 := httptest.NewRecorder()
	srvEmpty.Handler().ServeHTTP(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/workspace/status, got %d", rec1.Code)
	}

	var status1 WorkspaceStatusResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &status1); err != nil {
		t.Fatal(err)
	}

	if status1.IsValid {
		t.Errorf("expected is_valid=false in empty dir, got true")
	}

	if status1.IsGitRepo {
		t.Errorf("expected is_git_repo=false, got true")
	}

	if status1.ProjectCount != 0 {
		t.Errorf("expected project_count=0, got %d", status1.ProjectCount)
	}

	if !status1.NeedsSetup {
		t.Errorf("expected needs_setup=true, got false")
	}

	// 2. Valid single repo workspace with init
	repo := initTestGitRepo(t)
	if err := workspace.InitWorkspace(repo, false); err != nil {
		t.Fatal(err)
	}

	stRepo, err := store.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer stRepo.Close()

	srvRepo := NewServer(stRepo, config.Default(), harness.NewRegistry(), repo, 4)
	req2 := httptest.NewRequest(http.MethodGet, "/api/workspace/status", nil)
	rec2 := httptest.NewRecorder()
	srvRepo.Handler().ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/workspace/status, got %d", rec2.Code)
	}

	var status2 WorkspaceStatusResponse
	if err := json.Unmarshal(rec2.Body.Bytes(), &status2); err != nil {
		t.Fatal(err)
	}

	if !status2.IsValid {
		t.Errorf("expected is_valid=true for repo, got false")
	}

	if !status2.IsGitRepo {
		t.Errorf("expected is_git_repo=true, got false")
	}

	if status2.ProjectCount != 1 {
		t.Errorf("expected project_count=1, got %d", status2.ProjectCount)
	}

	if !status2.HasGlobalConfig {
		t.Errorf("expected has_global_config=true, got false")
	}

	if !status2.HasHarnessFiles {
		t.Errorf("expected has_harness_files=true, got false")
	}

	if status2.NeedsSetup {
		t.Errorf("expected needs_setup=false after InitWorkspace, got true")
	}
}

func TestWorkspaceConfigEndpoint(t *testing.T) {
	wsDir := t.TempDir()

	st, err := store.New(wsDir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), wsDir, 4)

	// 1. Initial GET /api/workspace/config
	req1 := httptest.NewRequest(http.MethodGet, "/api/workspace/config", nil)
	rec1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/workspace/config, got %d: %s", rec1.Code, rec1.Body.String())
	}

	var cfgResp1 ConfigResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &cfgResp1); err != nil {
		t.Fatal(err)
	}

	if cfgResp1.Defaults.MaxIterations != 5 {
		t.Errorf("expected defaults.max_iterations=5, got %d", cfgResp1.Defaults.MaxIterations)
	}

	// 2. PUT /api/workspace/config with structured JSON
	effort := "high"
	maxIter := 9
	putBody, _ := json.Marshal(StructuredConfigDTO{
		MaxIterations: &maxIter,
		Phases: map[config.PhaseName]*PhaseOverrideConfig{
			config.PhaseReview: {
				Enabled: new(false),
				Effort:  &effort,
			},
		},
	})
	putReq := httptest.NewRequest(http.MethodPut, "/api/workspace/config", bytes.NewReader(putBody))
	putRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(putRec, putReq)

	if putRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PUT /api/workspace/config, got %d: %s", putRec.Code, putRec.Body.String())
	}

	// 3. GET /api/workspace/config after PUT
	req3 := httptest.NewRequest(http.MethodGet, "/api/workspace/config", nil)
	rec3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec3, req3)

	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/workspace/config, got %d", rec3.Code)
	}

	var cfgResp3 ConfigResponse
	if err := json.Unmarshal(rec3.Body.Bytes(), &cfgResp3); err != nil {
		t.Fatal(err)
	}

	if cfgResp3.Effective.MaxIterations != 9 {
		t.Errorf("expected effective.max_iterations=9, got %d", cfgResp3.Effective.MaxIterations)
	}

	if cfgResp3.Effective.Phases[config.PhaseReview].IsEnabled(true) != false {
		t.Errorf("expected effective review.enabled=false")
	}

	if cfgResp3.Effective.Phases[config.PhaseReview].Effort != "high" {
		t.Errorf("expected effective review.effort=high, got %q", cfgResp3.Effective.Phases[config.PhaseReview].Effort)
	}

	// 4. PUT with invalid configuration (invalid effort)
	badEffort := "super-high"
	badBody, _ := json.Marshal(StructuredConfigDTO{
		Phases: map[config.PhaseName]*PhaseOverrideConfig{
			config.PhaseReview: {
				Effort: &badEffort,
			},
		},
	})
	badReq := httptest.NewRequest(http.MethodPut, "/api/workspace/config", bytes.NewReader(badBody))
	badRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(badRec, badReq)

	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad effort level, got %d", badRec.Code)
	}
}

func TestProjectConfigInheritanceAndSparseYAML(t *testing.T) {
	wsDir := t.TempDir()

	// Central workspace config: max_iterations=8, spec.effort=high
	wsCfgContent := "max_iterations: 8\nphases:\n  spec:\n    effort: high\n"
	if err := os.WriteFile(filepath.Join(wsDir, ".dxc.yaml"), []byte(wsCfgContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// Child project without its own .dxc.yaml
	projDir := filepath.Join(wsDir, "child-svc")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("git", "-C", projDir, "init")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, string(out))
	}

	st, err := store.New(wsDir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), wsDir, 4)

	// 1. Initial GET project config (should inherit workspace defaults)
	req1 := httptest.NewRequest(http.MethodGet, "/api/projects/child-svc/config", nil)
	rec1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET project config, got %d", rec1.Code)
	}

	var resp1 ConfigResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &resp1); err != nil {
		t.Fatal(err)
	}

	if resp1.Defaults.MaxIterations != 8 {
		t.Errorf("expected inherited defaults.max_iterations=8, got %d", resp1.Defaults.MaxIterations)
	}

	if resp1.Effective.MaxIterations != 8 {
		t.Errorf("expected effective.max_iterations=8, got %d", resp1.Effective.MaxIterations)
	}

	if resp1.Effective.Phases[config.PhaseSpec].Effort != "high" {
		t.Errorf("expected effective spec.effort=high, got %q", resp1.Effective.Phases[config.PhaseSpec].Effort)
	}

	if resp1.Overrides != nil && len(resp1.Overrides.Phases) > 0 {
		t.Errorf("expected no overrides initially, got %+v", resp1.Overrides)
	}

	// 2. PUT sparse project override: enable coverage with medium effort
	covEffort := "medium"
	sparseDTO := StructuredConfigDTO{
		Phases: map[config.PhaseName]*PhaseOverrideConfig{
			config.PhaseCoverage: {
				Enabled: new(true),
				Effort:  &covEffort,
			},
		},
	}
	putBytes, _ := json.Marshal(sparseDTO)
	putReq := httptest.NewRequest(http.MethodPut, "/api/projects/child-svc/config", bytes.NewReader(putBytes))
	putRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(putRec, putReq)

	if putRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PUT project config, got %d: %s", putRec.Code, putRec.Body.String())
	}

	// Verify project's .dxc.yaml is sparse: does NOT pin max_iterations or spec effort
	projYAML, err := os.ReadFile(filepath.Join(projDir, ".dxc.yaml"))
	if err != nil {
		t.Fatalf("read project .dxc.yaml: %v", err)
	}

	if strings.Contains(string(projYAML), "max_iterations") {
		t.Errorf("sparse YAML should not contain max_iterations, got:\n%s", string(projYAML))
	}

	if strings.Contains(string(projYAML), "spec:") {
		t.Errorf("sparse YAML should not contain spec phase, got:\n%s", string(projYAML))
	}

	if !strings.Contains(string(projYAML), "coverage:") {
		t.Errorf("sparse YAML must contain overridden coverage phase, got:\n%s", string(projYAML))
	}

	// 3. GET project config after PUT: inherits workspace max_iterations and spec, overrides coverage
	req3 := httptest.NewRequest(http.MethodGet, "/api/projects/child-svc/config", nil)
	rec3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec3, req3)

	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET, got %d", rec3.Code)
	}

	var resp3 ConfigResponse
	if err := json.Unmarshal(rec3.Body.Bytes(), &resp3); err != nil {
		t.Fatal(err)
	}

	if resp3.Effective.MaxIterations != 8 {
		t.Errorf("expected inherited max_iterations=8, got %d", resp3.Effective.MaxIterations)
	}

	if resp3.Effective.Phases[config.PhaseCoverage].IsEnabled(false) != true {
		t.Errorf("expected effective coverage.enabled=true")
	}

	// 4. Reset all overrides to default (empty phases map)
	resetReq := httptest.NewRequest(http.MethodPut, "/api/projects/child-svc/config", strings.NewReader(`{"phases":{}}`))
	resetRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(resetRec, resetReq)

	if resetRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on reset PUT, got %d: %s", resetRec.Code, resetRec.Body.String())
	}

	// Verify project YAML is now empty or minimal
	resetYAML, _ := os.ReadFile(filepath.Join(projDir, ".dxc.yaml"))
	if strings.Contains(string(resetYAML), "coverage:") {
		t.Errorf("expected coverage override removed after reset, got:\n%s", string(resetYAML))
	}

	// 5. GET after reset: coverage defaults back to false
	req5 := httptest.NewRequest(http.MethodGet, "/api/projects/child-svc/config", nil)
	rec5 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec5, req5)

	var resp5 ConfigResponse

	_ = json.Unmarshal(rec5.Body.Bytes(), &resp5)
	if resp5.Effective.Phases[config.PhaseCoverage].IsEnabled(false) != false {
		t.Errorf("expected coverage to revert to false after reset")
	}
}

func TestCommitGuardGitOptionsWorktreeAdoptionAndMissingWorktree(t *testing.T) {
	wsDir := t.TempDir()

	emptyProj := filepath.Join(wsDir, "empty-repo")
	if err := os.MkdirAll(emptyProj, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit := func(dir string, args ...string) {
		t.Helper()

		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	runGit(emptyProj, "init")
	runGit(emptyProj, "config", "user.email", "test@example.com")
	runGit(emptyProj, "config", "user.name", "Test")

	readyProj := filepath.Join(wsDir, "ready-repo")
	if err := os.MkdirAll(readyProj, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit(readyProj, "init")
	runGit(readyProj, "config", "user.email", "test@example.com")
	runGit(readyProj, "config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(readyProj, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit(readyProj, "add", "README.md")
	runGit(readyProj, "commit", "-m", "init")
	runGit(readyProj, "branch", "free-feat")

	customWT := filepath.Join(wsDir, "custom-adopted-wt")
	runGit(readyProj, "worktree", "add", "-b", "adopted-branch", customWT)

	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := New(st, config.Default())
	srv.workspaceDir = wsDir

	// 1. /api/projects reports has_commits accurately
	projReq := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	projRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(projRec, projReq)

	if projRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/projects, got %d", projRec.Code)
	}

	var projects []workspace.ProjectInfo
	if err := json.Unmarshal(projRec.Body.Bytes(), &projects); err != nil {
		t.Fatal(err)
	}

	byID := map[string]workspace.ProjectInfo{}
	for _, p := range projects {
		byID[p.ID] = p
	}

	if byID["empty-repo"].HasCommits {
		t.Errorf("expected empty-repo has_commits=false")
	}

	if !byID["ready-repo"].HasCommits {
		t.Errorf("expected ready-repo has_commits=true")
	}

	// 2. POST /api/runs on zero-commit repo is rejected with 400
	badRunBody := `{"project_id":"empty-repo","branch":"feat/x","title":"Empty"}`
	badReq := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(badRunBody))
	badRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(badRec, badReq)

	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on zero-commit repo run creation, got %d: %s", badRec.Code, badRec.Body.String())
	}

	// 3. GET /api/projects/ready-repo/git-options returns worktrees and free branches
	optReq := httptest.NewRequest(http.MethodGet, "/api/projects/ready-repo/git-options", nil)
	optRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(optRec, optReq)

	if optRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on git-options, got %d: %s", optRec.Code, optRec.Body.String())
	}

	var opts ProjectGitOptionsResponse
	if err := json.Unmarshal(optRec.Body.Bytes(), &opts); err != nil {
		t.Fatal(err)
	}

	if !opts.HasCommits || len(opts.FreeBranches) != 1 || opts.FreeBranches[0] != "free-feat" {
		t.Errorf("unexpected git-options: %+v", opts)
	}

	if len(opts.Worktrees) != 1 || filepath.Clean(opts.Worktrees[0].Path) != filepath.Clean(customWT) {
		t.Errorf("expected custom-adopted-wt in git-options, got %+v", opts.Worktrees)
	}

	// 4. Adopt arbitrary linked worktree in POST /api/runs
	adoptBody, _ := json.Marshal(map[string]string{
		"id":         "run-adopt",
		"project_id": "ready-repo",
		"work_dir":   customWT,
		"title":      "Adopted WT",
	})
	adoptReq := httptest.NewRequest(http.MethodPost, "/api/runs", bytes.NewReader(adoptBody))
	adoptRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(adoptRec, adoptReq)

	if adoptRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 adopting linked worktree, got %d: %s", adoptRec.Code, adoptRec.Body.String())
	}

	var adoptedRun engine.RunState

	_ = json.Unmarshal(adoptRec.Body.Bytes(), &adoptedRun)
	if adoptedRun.Branch != "adopted-branch" {
		t.Errorf("expected resolved branch 'adopted-branch', got %q", adoptedRun.Branch)
	}

	// 5. Launch run on free local branch creates <REPO>--<BRANCH>
	freeBody := `{"id":"run-free","project_id":"ready-repo","branch":"free-feat","title":"Free Branch"}`
	freeReq := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(freeBody))
	freeRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(freeRec, freeReq)

	if freeRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on free local branch, got %d: %s", freeRec.Code, freeRec.Body.String())
	}

	var freeRun engine.RunState

	_ = json.Unmarshal(freeRec.Body.Bytes(), &freeRun)
	if filepath.Base(freeRun.WorkDir) != "ready-repo--free-feat" {
		t.Errorf("expected ready-repo--free-feat, got %s", freeRun.WorkDir)
	}

	// 6. worktree_exists is true before removal and false after removal
	getReq1 := httptest.NewRequest(http.MethodGet, "/api/runs/run-adopt", nil)
	getRec1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(getRec1, getReq1)

	var detail1 map[string]any

	_ = json.Unmarshal(getRec1.Body.Bytes(), &detail1)
	if detail1["worktree_exists"] != true {
		t.Errorf("expected worktree_exists=true, got %v", detail1["worktree_exists"])
	}

	runGit(readyProj, "worktree", "remove", "--force", customWT)

	getReq2 := httptest.NewRequest(http.MethodGet, "/api/runs/run-adopt", nil)
	getRec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(getRec2, getReq2)

	var detail2 map[string]any

	_ = json.Unmarshal(getRec2.Body.Bytes(), &detail2)
	if detail2["worktree_exists"] != false {
		t.Errorf("expected worktree_exists=false after removal, got %v", detail2["worktree_exists"])
	}
}

func TestConfigAgentDiscoveryValidationAndInheritance(t *testing.T) {
	wsDir := t.TempDir()

	projDir := filepath.Join(wsDir, "my-proj")
	if err := os.MkdirAll(filepath.Join(projDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(wsDir, ".opencode", "agents", "dxc"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(wsDir, ".opencode", "agents", "dxc", "spec.md"), []byte("spec"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(wsDir, ".dxc.yaml"), []byte("phases:\n  spec:\n    harness: opencode\n    agent: dxc/spec\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Project overrides harness to claude without setting agent -> should clear inherited dxc/spec
	if err := os.WriteFile(filepath.Join(projDir, ".dxc.yaml"), []byte("phases:\n  spec:\n    harness: claude\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := New(st, config.Default())
	srv.workspaceDir = wsDir

	eff := srv.effectiveProjectConfig(projDir)
	if eff.Phases[config.PhaseSpec].Harness != "claude" {
		t.Fatalf("expected claude harness, got %q", eff.Phases[config.PhaseSpec].Harness)
	}

	if eff.Phases[config.PhaseSpec].Agent != "" {
		t.Fatalf("expected inherited agent cleared on harness change, got %q", eff.Phases[config.PhaseSpec].Agent)
	}

	// PUT invalid agent -> 400 Bad Request
	badPut := httptest.NewRequest(http.MethodPut, "/api/projects/my-proj/config", strings.NewReader(`{"overrides":{"phases":{"spec":{"harness":"claude","agent":"missing-agent"}}}}`))
	badRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(badRec, badPut)

	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid agent, got %d: %s", badRec.Code, badRec.Body.String())
	}

	// Broken .dxc.yaml on disk -> GET status/config still 200 with config_error
	if err := os.WriteFile(filepath.Join(wsDir, ".dxc.yaml"), []byte("phases:\n  spec:\n    agent: missing-ws-agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	wsReq := httptest.NewRequest(http.MethodGet, "/api/workspace/status", nil)
	wsRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(wsRec, wsReq)

	if wsRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from workspace status, got %d", wsRec.Code)
	}

	var wsResp WorkspaceStatusResponse

	_ = json.Unmarshal(wsRec.Body.Bytes(), &wsResp)
	if wsResp.ConfigError == "" {
		t.Fatalf("expected config_error on workspace status, got empty")
	}
}

func TestSpecRefiningLifecycle(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	workDir := t.TempDir()

	plansDir := filepath.Join(workDir, "docs", "plans")
	if err := os.MkdirAll(plansDir, 0o755); err != nil {
		t.Fatal(err)
	}

	planFile := filepath.Join(plansDir, "2026-11-30-test.md")
	if err := os.WriteFile(planFile, []byte("# Initial Plan"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := New(st, config.Default())

	run := engine.RunState{
		ID:       "run-refine",
		Phase:    config.PhaseImplement,
		Status:   engine.StatusFailed,
		WorkDir:  workDir,
		PlanPath: "docs/plans/2026-11-30-test.md",
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	// Refine Plan in Specify (from: "spec")
	req := httptest.NewRequest(http.MethodPost, "/api/runs/run-refine/approve", strings.NewReader(`{"from":"spec"}`))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	got, err := st.GetRun("run-refine")
	if err != nil {
		t.Fatal(err)
	}

	if !got.SpecRefining || got.Phase != config.PhaseSpec || got.Status != engine.StatusWaiting {
		t.Fatalf("expected spec_refining=true in spec waiting_approval, got %+v", got)
	}

	if got.PlanPath != "docs/plans/2026-11-30-test.md" {
		t.Fatalf("expected preserved plan_path, got %q", got.PlanPath)
	}
}

type toolErrorSpecAdapter struct {
	planFile string
}

func (a *toolErrorSpecAdapter) Name() string { return "opencode" }
func (a *toolErrorSpecAdapter) StartSession(_ context.Context, _ harness.SessionRequest) (harness.Session, error) {
	return harness.Session{ID: "sess-tool-err", Harness: "opencode"}, nil
}

func (a *toolErrorSpecAdapter) SendMessage(_ context.Context, _, _ string) (<-chan harness.Event, error) {
	ch := make(chan harness.Event, 3)
	go func() {
		defer close(ch)

		ch <- harness.Event{
			Type:     harness.EventError,
			Phase:    config.PhaseSpec,
			ToolName: "read",
			Error:    "File not found: Taskfile.yml",
		}

		_ = os.WriteFile(a.planFile, []byte("# Updated Plan\n"), 0o644)
		future := time.Now().Add(2 * time.Second)
		_ = os.Chtimes(a.planFile, future, future)

		ch <- harness.Event{
			Type:  harness.EventStepCompleted,
			Phase: config.PhaseSpec,
		}
	}()

	return ch, nil
}
func (a *toolErrorSpecAdapter) Close(_ context.Context, _ string) error { return nil }

func TestSpecRefiningClearsOnPlanUpdateAfterToolError(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	workDir := t.TempDir()

	plansDir := filepath.Join(workDir, "docs", "plans")
	if err := os.MkdirAll(plansDir, 0o755); err != nil {
		t.Fatal(err)
	}

	planFile := filepath.Join(plansDir, "2026-12-02-test.md")
	if err := os.WriteFile(planFile, []byte("# Initial Plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	adapter := &toolErrorSpecAdapter{planFile: planFile}
	reg := harness.NewRegistry()
	reg.Register(adapter)
	srv := NewWithRegistry(st, config.Default(), reg, "")

	run := engine.RunState{
		ID:           "run-refine-tool-err",
		WorkDir:      workDir,
		PlanPath:     "docs/plans/2026-12-02-test.md",
		Phase:        config.PhaseSpec,
		Status:       engine.StatusWaiting,
		Iteration:    1,
		SpecRefining: true,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	srv.runSpecTurn(run, adapter, config.Default().Phases[config.PhaseSpec], "update plan")

	got, err := st.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}

	if got.SpecRefining {
		t.Fatalf("expected spec_refining=false after plan update with recoverable tool error")
	}

	steps, err := st.ListSteps(run.ID)
	if err != nil {
		t.Fatal(err)
	}

	if len(steps) == 0 || steps[len(steps)-1].Status != "passed" {
		t.Fatalf("expected spec step status=passed, got %+v", steps)
	}
}

func TestGetRunIncludesEffectivePhasesAndActiveStepConfig(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "go.mod"), []byte("module example.com/test\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := New(st, config.Default())

	run := engine.RunState{
		ID:      "run-eff",
		Phase:   config.PhaseImplement,
		Status:  engine.StatusRunning,
		WorkDir: workDir,
		RepoDir: workDir,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	srv.updateActivity(run.ID, harness.Event{
		Type:      harness.EventStepStarted,
		Phase:     config.PhaseImplement,
		Harness:   "opencode",
		Timestamp: time.Now().UTC(),
		Config: &harness.StepConfig{
			Harness: "opencode",
			Agent:   "dxc/implement",
			Model:   "gpt-5",
			Effort:  "high",
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/api/runs/run-eff", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		ActiveStep      *ActiveStepState                        `json:"active_step"`
		EffectivePhases map[config.PhaseName]config.PhaseConfig `json:"effective_phases"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if resp.ActiveStep == nil || resp.ActiveStep.Config == nil {
		t.Fatalf("expected active_step.config, got %+v", resp.ActiveStep)
	}

	if resp.ActiveStep.Config.Agent != "dxc/implement" || resp.ActiveStep.Config.Model != "gpt-5" {
		t.Fatalf("unexpected active_step.config: %+v", resp.ActiveStep.Config)
	}

	verifyCfg, ok := resp.EffectivePhases[config.PhaseVerify]
	if !ok || len(verifyCfg.Commands) == 0 {
		t.Fatalf("expected detected verify commands in effective_phases, got %+v", verifyCfg)
	}
}

type cancelBlockingSpecAdapter struct {
	started chan struct{}
	ctxDone chan struct{}
}

func (a *cancelBlockingSpecAdapter) Name() string { return "opencode" }
func (a *cancelBlockingSpecAdapter) StartSession(_ context.Context, _ harness.SessionRequest) (harness.Session, error) {
	return harness.Session{ID: "sess-block", Harness: "opencode", Phase: config.PhaseSpec}, nil
}

func (a *cancelBlockingSpecAdapter) SendMessage(ctx context.Context, _, _ string) (<-chan harness.Event, error) {
	ch := make(chan harness.Event)

	close(a.started)

	go func() {
		<-ctx.Done()
		close(a.ctxDone)
		close(ch)
	}()

	return ch, nil
}
func (a *cancelBlockingSpecAdapter) Close(_ context.Context, _ string) error { return nil }

func TestCancelNonTerminalAndActiveSpecTurn(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := New(st, config.Default())

	// 1. Active Specify turn cancellation
	specRun := engine.RunState{
		ID:        "run-spec-cancel",
		Phase:     config.PhaseSpec,
		Status:    engine.StatusWaiting,
		Iteration: 1,
		WorkDir:   t.TempDir(),
	}
	if err := st.SaveRun(specRun); err != nil {
		t.Fatal(err)
	}

	adapter := &cancelBlockingSpecAdapter{
		started: make(chan struct{}),
		ctxDone: make(chan struct{}),
	}
	pc := config.PhaseConfig{Enabled: new(true), Harness: "opencode", Agent: "dxc/spec", Model: "gpt-5", Effort: "medium"}

	done := make(chan struct{})
	go func() {
		defer close(done)

		srv.runSpecTurn(specRun, adapter, pc, "hello")
	}()

	<-adapter.started

	req := httptest.NewRequest(http.MethodPost, "/api/runs/run-spec-cancel/cancel", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on cancel, got %d: %s", rec.Code, rec.Body.String())
	}

	select {
	case <-adapter.ctxDone:
	case <-time.After(2 * time.Second):
		t.Fatal("expected active spec turn context to be cancelled")
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("expected runSpecTurn to finish after cancel")
	}

	gotSpec, err := st.GetRun(specRun.ID)
	if err != nil {
		t.Fatal(err)
	}

	if gotSpec.Status != engine.StatusFailed || gotSpec.LastError != "Cancelled by user" {
		t.Fatalf("expected failed with Cancelled by user, got %+v", gotSpec)
	}

	events, err := st.ListEvents(specRun.ID)
	if err != nil {
		t.Fatal(err)
	}

	var foundStepCfg bool

	for _, ev := range events {
		if ev.Type == harness.EventStepStarted && ev.Config != nil && ev.Config.Agent == "dxc/spec" && ev.Config.Model == "gpt-5" {
			foundStepCfg = true
		}
	}

	if !foundStepCfg {
		t.Fatalf("expected EventStepStarted.Config to be persisted")
	}

	// 2. Pending run cancellation
	pendingRun := engine.RunState{ID: "run-pending-cancel", Phase: config.PhaseSpec, Status: engine.StatusPending}
	if err := st.SaveRun(pendingRun); err != nil {
		t.Fatal(err)
	}

	recPending := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recPending, httptest.NewRequest(http.MethodPost, "/api/runs/run-pending-cancel/cancel", nil))

	if recPending.Code != http.StatusOK {
		t.Fatalf("expected 200 for pending cancel, got %d", recPending.Code)
	}

	// 3. Completed run cancel rejected with 409 Conflict
	completedRun := engine.RunState{ID: "run-done", Phase: config.PhaseFinalize, Status: engine.StatusCompleted}
	if err := st.SaveRun(completedRun); err != nil {
		t.Fatal(err)
	}

	recDone := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDone, httptest.NewRequest(http.MethodPost, "/api/runs/run-done/cancel", nil))

	if recDone.Code != http.StatusConflict {
		t.Fatalf("expected 409 for completed cancel, got %d", recDone.Code)
	}
}

func TestPWAAssetsServed(t *testing.T) {
	repo := initTestGitRepo(t)

	st, err := store.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewWithRegistry(st, config.Default(), harness.NewRegistry(), repo)

	t.Run("manifest.webmanifest", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}

		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/manifest+json") {
			t.Fatalf("expected application/manifest+json Content-Type, got %q", ct)
		}

		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Fatalf("expected Cache-Control: no-cache, got %q", cc)
		}

		if !strings.Contains(rec.Body.String(), `"display": "standalone"`) {
			t.Fatalf("expected standalone manifest JSON, got %s", rec.Body.String())
		}
	})

	t.Run("sw.js", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/sw.js", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}

		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
			t.Fatalf("expected javascript Content-Type, got %q", ct)
		}

		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Fatalf("expected Cache-Control: no-cache, got %q", cc)
		}

		if swa := rec.Header().Get("Service-Worker-Allowed"); swa != "/" {
			t.Fatalf("expected Service-Worker-Allowed: /, got %q", swa)
		}

		if !strings.Contains(rec.Body.String(), "dxc-shell-v1") {
			t.Fatalf("expected sw.js content, got %s", rec.Body.String())
		}
	})

	t.Run("dxc-logo.svg", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/icons/dxc-logo.svg", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}

		if !strings.Contains(rec.Body.String(), "<svg") {
			t.Fatalf("expected SVG payload, got %s", rec.Body.String())
		}
	})

	pngPaths := []string{
		"/icons/icon-192.png",
		"/icons/icon-512.png",
		"/icons/icon-maskable-512.png",
		"/icons/apple-touch-icon.png",
	}
	for _, p := range pngPaths {
		t.Run(p, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, p, nil)
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d", rec.Code)
			}

			body := rec.Body.Bytes()
			if len(body) < 8 || string(body[:4]) != "\x89PNG" {
				t.Fatalf("expected PNG binary header for %s, got %q", p, string(body[:min(16, len(body))]))
			}
		})
	}
}

func newTestServer(t *testing.T) *Server {
	t.Helper()
	repo := t.TempDir()

	st, err := store.New(repo)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		_ = st.Close()
	})

	return NewWithRegistry(st, config.Default(), harness.NewRegistry(), repo)
}

func TestCleanupArtifactsConfigInheritanceAndOverrides(t *testing.T) {
	wsDir := t.TempDir()

	projDir := filepath.Join(wsDir, "my-svc")
	if err := os.MkdirAll(filepath.Join(projDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.New(wsDir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewWithRegistry(st, config.Default(), harness.NewRegistry(), wsDir)

	// 1. Default workspace config has cleanup_artifacts=true
	req1 := httptest.NewRequest(http.MethodGet, "/api/workspace/config", nil)
	rec1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/workspace/config, got %d: %s", rec1.Code, rec1.Body.String())
	}

	var wsResp struct {
		Effective config.Config `json:"effective"`
	}
	if err := json.Unmarshal(rec1.Body.Bytes(), &wsResp); err != nil {
		t.Fatal(err)
	}

	if !wsResp.Effective.ShouldCleanupArtifacts() {
		t.Fatalf("expected default effective cleanup_artifacts=true")
	}

	// 2. PUT /api/workspace/config with cleanup_artifacts=false
	putWS := httptest.NewRequest(http.MethodPut, "/api/workspace/config", strings.NewReader(`{"cleanup_artifacts":false}`))
	putWSRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(putWSRec, putWS)

	if putWSRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PUT /api/workspace/config, got %d: %s", putWSRec.Code, putWSRec.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/workspace/config", nil)
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/workspace/config after PUT, got %d: %s", rec2.Code, rec2.Body.String())
	}

	var wsRespAfterPut struct {
		Effective config.Config `json:"effective"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &wsRespAfterPut); err != nil {
		t.Fatal(err)
	}

	if wsRespAfterPut.Effective.ShouldCleanupArtifacts() {
		t.Fatalf("expected workspace effective cleanup_artifacts=false after PUT")
	}

	// 3. Project inherits cleanup_artifacts=false from workspace
	reqProj1 := httptest.NewRequest(http.MethodGet, "/api/projects/my-svc/config", nil)
	recProj1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recProj1, reqProj1)

	if recProj1.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/projects/my-svc/config, got %d: %s", recProj1.Code, recProj1.Body.String())
	}

	var projResp struct {
		Overrides config.Config `json:"overrides"`
		Effective config.Config `json:"effective"`
	}
	if err := json.Unmarshal(recProj1.Body.Bytes(), &projResp); err != nil {
		t.Fatal(err)
	}

	if projResp.Overrides.CleanupArtifacts != nil {
		t.Fatalf("expected nil project override for cleanup_artifacts, got %v", *projResp.Overrides.CleanupArtifacts)
	}

	if projResp.Effective.ShouldCleanupArtifacts() {
		t.Fatalf("expected project effective cleanup_artifacts=false inherited from workspace")
	}

	// 4. Project overrides cleanup_artifacts=true
	putProj := httptest.NewRequest(http.MethodPut, "/api/projects/my-svc/config", strings.NewReader(`{"overrides":{"cleanup_artifacts":true}}`))
	putProjRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(putProjRec, putProj)

	if putProjRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PUT /api/projects/my-svc/config, got %d: %s", putProjRec.Code, putProjRec.Body.String())
	}

	reqProj2 := httptest.NewRequest(http.MethodGet, "/api/projects/my-svc/config", nil)
	recProj2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recProj2, reqProj2)

	if recProj2.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/projects/my-svc/config, got %d: %s", recProj2.Code, recProj2.Body.String())
	}

	if err := json.Unmarshal(recProj2.Body.Bytes(), &projResp); err != nil {
		t.Fatal(err)
	}

	if projResp.Overrides.CleanupArtifacts == nil || !*projResp.Overrides.CleanupArtifacts {
		t.Fatalf("expected project override cleanup_artifacts=true")
	}

	if !projResp.Effective.ShouldCleanupArtifacts() {
		t.Fatalf("expected project effective cleanup_artifacts=true")
	}

	// 5. Clearing project overrides reverts to workspace inheritance (false)
	clearProj := httptest.NewRequest(http.MethodPut, "/api/projects/my-svc/config", strings.NewReader(`{"overrides":{}}`))
	clearProjRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(clearProjRec, clearProj)

	if clearProjRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PUT /api/projects/my-svc/config clear, got %d: %s", clearProjRec.Code, clearProjRec.Body.String())
	}

	reqProj3 := httptest.NewRequest(http.MethodGet, "/api/projects/my-svc/config", nil)
	recProj3 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recProj3, reqProj3)

	if recProj3.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/projects/my-svc/config, got %d: %s", recProj3.Code, recProj3.Body.String())
	}

	var projResp3 ConfigResponse
	if err := json.Unmarshal(recProj3.Body.Bytes(), &projResp3); err != nil {
		t.Fatal(err)
	}

	if projResp3.Overrides.CleanupArtifacts != nil {
		t.Fatalf("expected nil project override after clear")
	}

	if projResp3.Effective.ShouldCleanupArtifacts() {
		t.Fatalf("expected project effective cleanup_artifacts=false after clearing override")
	}
}

type planWritingSpecAdapter struct {
	workDir string
	planRel string
}

func (p planWritingSpecAdapter) Name() string { return "opencode" }
func (p planWritingSpecAdapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	return harness.Session{ID: "mock-plan-1", Harness: "opencode", Phase: req.Phase, WorkDir: req.WorkDir}, nil
}

func (p planWritingSpecAdapter) SendMessage(_ context.Context, _, prompt string) (<-chan harness.Event, error) {
	if err := os.WriteFile(filepath.Join(p.workDir, p.planRel), []byte("# New Plan\n"), 0o644); err != nil {
		return nil, err
	}

	ch := make(chan harness.Event, 2)
	ch <- harness.Event{Type: harness.EventTextDelta, Phase: config.PhaseSpec, Harness: "opencode", Text: "Reply to: " + prompt}

	close(ch)

	return ch, nil
}
func (p planWritingSpecAdapter) Close(_ context.Context, _ string) error { return nil }

func TestRunSpecTurnRecordsCreatedArtifacts(t *testing.T) {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	workDir := initTestGitRepo(t)

	plansDir := filepath.Join(workDir, "docs", "plans")
	if err := os.MkdirAll(plansDir, 0o755); err != nil {
		t.Fatal(err)
	}

	planRel := "docs/plans/2026-12-03-new-plan.md"
	adapter := planWritingSpecAdapter{workDir: workDir, planRel: planRel}

	reg := harness.NewRegistry()
	reg.Register(adapter)
	srv := NewWithRegistry(st, config.Default(), reg, "")

	run := engine.RunState{
		ID:        "run-spec-artifacts",
		Title:     "Spec Artifacts",
		WorkDir:   workDir,
		Phase:     config.PhaseSpec,
		Status:    engine.StatusWaiting,
		Iteration: 1,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	srv.runSpecTurn(run, adapter, config.Default().Phases[config.PhaseSpec], "write plan")

	got, err := st.GetRun(run.ID)
	if err != nil {
		t.Fatal(err)
	}

	if got.PlanPath != planRel {
		t.Fatalf("expected PlanPath %q, got %q", planRel, got.PlanPath)
	}

	found := slices.Contains(got.CreatedArtifacts, planRel)
	if !found {
		t.Fatalf("expected CreatedArtifacts to contain %q, got %v", planRel, got.CreatedArtifacts)
	}
}

func TestUpdateActivity_VerifyToolLabel(t *testing.T) {
	srv := newTestServer(t)

	srv.updateActivity("run-act", harness.Event{
		Type:     harness.EventToolCall,
		Phase:    config.PhaseVerify,
		ToolName: "go test",
		ToolArgs: "-race ./internal/...",
	})

	srv.mu.Lock()
	act := srv.activities["run-act"]
	srv.mu.Unlock()

	if act == nil {
		t.Fatalf("expected activity to be recorded")
	}

	if act.Label != "go test -race ./internal/..." {
		t.Fatalf("expected label %q, got %q", "go test -race ./internal/...", act.Label)
	}

	if act.ToolName != "go test" {
		t.Fatalf("expected ToolName %q, got %q", "go test", act.ToolName)
	}
}

func TestHandleGetVerifyLog(t *testing.T) {
	srv := newTestServer(t)
	workDir := t.TempDir()
	runID := "run-vlog"

	if err := srv.store.SaveRun(engine.RunState{
		ID:      runID,
		WorkDir: workDir,
		Phase:   config.PhaseVerify,
		Status:  engine.StatusRunning,
	}); err != nil {
		t.Fatalf("SaveRun: %v", err)
	}

	t.Run("serves full log file when present", func(t *testing.T) {
		logDir := filepath.Join(workDir, ".dxc", "runs", runID)
		if err := os.MkdirAll(logDir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}

		logPath := filepath.Join(logDir, "verify-iter-1.log")

		wantBody := "=== [verify 1/1] tool=go test ===\nok\n"
		if err := os.WriteFile(logPath, []byte(wantBody), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		if _, err := srv.store.SaveStep(store.StepRecord{
			RunID:      runID,
			Phase:      config.PhaseVerify,
			Iteration:  1,
			Status:     "passed",
			LogPath:    logPath,
			OutputTail: "tail-only",
		}); err != nil {
			t.Fatalf("SaveStep: %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/runs/"+runID+"/verify-log", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}

		if rec.Body.String() != wantBody {
			t.Fatalf("expected %q, got %q", wantBody, rec.Body.String())
		}
	})

	t.Run("falls back to output_tail when log file is missing", func(t *testing.T) {
		missingPath := filepath.Join(workDir, ".dxc", "runs", runID, "verify-iter-2.log")
		if _, err := srv.store.SaveStep(store.StepRecord{
			RunID:      runID,
			Phase:      config.PhaseVerify,
			Iteration:  2,
			Status:     "failed",
			LogPath:    missingPath,
			OutputTail: "fallback-tail-output",
		}); err != nil {
			t.Fatalf("SaveStep: %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/runs/"+runID+"/verify-log?iteration=2", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}

		if rec.Body.String() != "fallback-tail-output" {
			t.Fatalf("expected fallback-tail-output, got %q", rec.Body.String())
		}
	})

	t.Run("rejects path traversal outside .dxc/runs", func(t *testing.T) {
		outsidePath := filepath.Join(workDir, "secret.txt")
		if _, err := srv.store.SaveStep(store.StepRecord{
			RunID:     runID,
			Phase:     config.PhaseVerify,
			Iteration: 3,
			Status:    "failed",
			LogPath:   outsidePath,
		}); err != nil {
			t.Fatalf("SaveStep: %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/runs/"+runID+"/verify-log?iteration=3", nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", rec.Code)
		}
	})
}

func TestServerProjectAndRunFilesEndpoints(t *testing.T) {
	wsRoot := t.TempDir()

	projDir := filepath.Join(wsRoot, "repo-a")
	if err := os.MkdirAll(filepath.Join(projDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(projDir, "src", "app.go"), []byte("package src\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServer(st, config.Default(), harness.NewRegistry(), wsRoot, 4)

	// 1. GET /api/projects/repo-a/files -> 200
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/repo-a/files", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var projResp struct {
		Files []string `json:"files"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &projResp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if len(projResp.Files) != 1 || projResp.Files[0] != "src/app.go" {
		t.Fatalf("unexpected files: %v", projResp.Files)
	}

	// 2. GET /api/projects/repo-a/files?work_dir=/invalid/path -> 400
	recBadWT := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recBadWT, httptest.NewRequest(http.MethodGet, "/api/projects/repo-a/files?work_dir=/nonexistent/wt", nil))

	if recBadWT.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid work_dir, got %d", recBadWT.Code)
	}

	// 3. GET /api/projects/missing/files -> 404
	recMissing := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recMissing, httptest.NewRequest(http.MethodGet, "/api/projects/missing/files", nil))

	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing project, got %d", recMissing.Code)
	}

	// 4. GET /api/runs/{id}/files -> 200
	run := engine.RunState{
		ID:        "run-files-1",
		ProjectID: "repo-a",
		RepoDir:   projDir,
		WorkDir:   projDir,
		Phase:     config.PhaseSpec,
		Status:    engine.StatusWaiting,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	recRun := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recRun, httptest.NewRequest(http.MethodGet, "/api/runs/run-files-1/files", nil))

	if recRun.Code != http.StatusOK {
		t.Fatalf("expected 200 for run files, got %d: %s", recRun.Code, recRun.Body.String())
	}

	var runResp struct {
		Files []string `json:"files"`
	}
	if err := json.Unmarshal(recRun.Body.Bytes(), &runResp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if len(runResp.Files) != 1 || runResp.Files[0] != "src/app.go" {
		t.Fatalf("unexpected run files: %v", runResp.Files)
	}
}

func TestServerRunSpecTurnResolvesMentions(t *testing.T) {
	wsRoot := t.TempDir()
	repoA := filepath.Join(wsRoot, "repo-a")
	repoB := filepath.Join(wsRoot, "repo-b")

	workDir := filepath.Join(wsRoot, "repo-a--feat-mentions")
	if err := os.MkdirAll(filepath.Join(repoA, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(repoB, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(workDir, "internal"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(workDir, "internal", "main.go"), []byte("package internal\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	adapter := &capturingSpecAdapter{done: make(chan struct{})}
	reg := harness.NewRegistry()
	reg.Register(adapter)

	srv := NewServer(st, config.Default(), reg, wsRoot, 4)

	run := engine.RunState{
		ID:        "run-mentions-1",
		ProjectID: "repo-a",
		RepoDir:   repoA,
		WorkDir:   workDir,
		Phase:     config.PhaseSpec,
		Status:    engine.StatusWaiting,
		Iteration: 1,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	rawPrompt := "Check #repo-b and @internal/main.go"
	srv.runSpecTurn(run, adapter, config.Default().Phases[config.PhaseSpec], rawPrompt)

	adapter.mu.Lock()
	gotMsg := adapter.lastMessage
	adapter.mu.Unlock()

	wantMsg := "Check ../repo-b and internal/main.go"
	if gotMsg != wantMsg {
		t.Fatalf("adapter.SendMessage received %q, want %q", gotMsg, wantMsg)
	}
}
