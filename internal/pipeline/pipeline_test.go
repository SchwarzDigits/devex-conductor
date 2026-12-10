package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/engine"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
)

func TestParseVerdict(t *testing.T) {
	if passed, _ := ParseVerdict("All good.\nVERDICT: PASS\n"); !passed {
		t.Fatalf("expected PASS")
	}

	passed, fb := ParseVerdict("Gaps found:\nVERDICT: FAIL\n1. Missing test")
	if passed || fb == "" {
		t.Fatalf("expected FAIL with feedback, got passed=%v fb=%q", passed, fb)
	}

	passed2, _ := ParseVerdict("Some text without explicit verdict")
	if passed2 {
		t.Fatalf("expected safe FAIL when verdict is missing")
	}
}

func TestDiscoverArtifacts(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "docs", "plans"), 0o755)
	_ = os.MkdirAll(filepath.Join(dir, "docs", "adr"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "docs", "plans", "2026-11-24-feat.md"), []byte("# Plan"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "docs", "adr", "001-rule.md"), []byte("# ADR"), 0o644)

	plan, adrs := DiscoverArtifacts(dir)
	if plan != "docs/plans/2026-11-24-feat.md" {
		t.Fatalf("unexpected plan: %q", plan)
	}

	if len(adrs) != 1 || adrs[0] != "docs/adr/001-rule.md" {
		t.Fatalf("unexpected adrs: %v", adrs)
	}
}

type fakeRunStore struct {
	runs   []engine.RunState
	steps  []StepRecord
	events []harness.Event
}

func (f *fakeRunStore) SaveRun(run engine.RunState) error {
	f.runs = append(f.runs, run)

	return nil
}

func (f *fakeRunStore) SaveStep(step StepRecord) (int64, error) {
	f.steps = append(f.steps, step)

	return int64(len(f.steps)), nil
}

func (f *fakeRunStore) AppendEvent(_ string, ev harness.Event) error {
	f.events = append(f.events, ev)

	return nil
}

type fakeReviewAdapter struct {
	output string
}

func (f fakeReviewAdapter) Name() string { return "opencode" }
func (f fakeReviewAdapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	return harness.Session{ID: "s1", Harness: "opencode", Phase: req.Phase, WorkDir: req.WorkDir}, nil
}

func (f fakeReviewAdapter) SendMessage(_ context.Context, _, _ string) (<-chan harness.Event, error) {
	ch := make(chan harness.Event, 2)
	ch <- harness.Event{Type: harness.EventTextDelta, Phase: config.PhaseReview, Harness: "opencode", Text: f.output}

	close(ch)

	return ch, nil
}
func (f fakeReviewAdapter) Close(_ context.Context, _ string) error { return nil }

func TestExecuteReviewFailHitsMaxIterations(t *testing.T) {
	st := &fakeRunStore{}

	cfg := config.Default()
	cfg.MaxIterations = 1
	v := cfg.Phases[config.PhaseVerify]
	v.Enabled = new(false)
	cfg.Phases[config.PhaseVerify] = v

	reg := harness.NewRegistry()
	reg.Register(fakeReviewAdapter{output: "VERDICT: FAIL\n1. Missing edge case"})

	run := engine.RunState{
		ID:            "run-rev-fail",
		RepoDir:       "/tmp/repo",
		WorkDir:       "/tmp/repo--feat-rev",
		Phase:         config.PhaseReview,
		Status:        engine.StatusRunning,
		Iteration:     1,
		MaxIterations: 1,
	}

	uc := NewExecuteWorkflowUseCase(st, reg, nil, nil, nil)

	finalRun, err := uc.Execute(context.Background(), run, cfg, nil)
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}

	if finalRun.Status != engine.StatusFailed {
		t.Fatalf("expected StatusFailed on VERDICT: FAIL at max_iterations=1, got %+v", finalRun)
	}

	if len(st.steps) != 1 || st.steps[0].Status != "failed" {
		t.Fatalf("expected 1 failed step recorded, got %+v", st.steps)
	}

	if len(st.runs) != 1 || st.runs[0].Status != engine.StatusFailed {
		t.Fatalf("expected failed run saved, got %+v", st.runs)
	}
}

func TestExecuteRejectsPrimaryRepoRoot(t *testing.T) {
	uc := NewExecuteWorkflowUseCase(nil, harness.NewRegistry(), nil, nil, nil)

	_, err := uc.Execute(context.Background(), engine.RunState{
		ID:      "run-root",
		RepoDir: "/tmp/repo",
		WorkDir: "/tmp/repo",
		Phase:   config.PhaseImplement,
		Status:  engine.StatusRunning,
	}, config.Default(), nil)
	if err == nil {
		t.Fatal("expected error when work_dir equals repo_dir")
	}
}

func TestDiscoverReviewsAndBuildPhasePrompt(t *testing.T) {
	workDir := t.TempDir()

	reviewsDir := workDir + "/docs/reviews"
	if err := os.MkdirAll(reviewsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(reviewsDir+"/review-iter-1.md", []byte("1. Fix bug"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := DiscoverReviews(workDir)
	if len(got) != 1 || got[0] != "docs/reviews/review-iter-1.md" {
		t.Fatalf("expected [docs/reviews/review-iter-1.md], got %v", got)
	}

	prompt := BuildPhasePrompt(engine.RunState{
		ID:        "run-1",
		WorkDir:   workDir,
		Phase:     config.PhaseImplement,
		PlanPath:  "docs/plans/plan.md",
		Iteration: 2,
	})
	if !strings.Contains(prompt, "Reviews: docs/reviews/review-iter-1.md.") {
		t.Fatalf("expected Reviews in implement prompt, got %q", prompt)
	}
}

type fakeReviewWithToolErrorAdapter struct{}

func (f fakeReviewWithToolErrorAdapter) Name() string { return "opencode" }
func (f fakeReviewWithToolErrorAdapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	return harness.Session{ID: "s-err", Harness: "opencode", Phase: req.Phase, WorkDir: req.WorkDir}, nil
}

func (f fakeReviewWithToolErrorAdapter) SendMessage(_ context.Context, _, _ string) (<-chan harness.Event, error) {
	ch := make(chan harness.Event, 3)
	ch <- harness.Event{Type: harness.EventError, Error: "File not found: foo.go"}

	ch <- harness.Event{Type: harness.EventTextDelta, Text: "All requirements verified.\nVERDICT: PASS\n"}

	close(ch)

	return ch, nil
}
func (f fakeReviewWithToolErrorAdapter) Close(_ context.Context, _ string) error { return nil }

func TestExecuteReviewVerdictOverridesTransientToolError(t *testing.T) {
	st := &fakeRunStore{}

	cfg := config.Default()
	for _, p := range []config.PhaseName{config.PhaseVerify, config.PhaseFinalize} {
		pc := cfg.Phases[p]
		pc.Enabled = new(false)
		cfg.Phases[p] = pc
	}

	reg := harness.NewRegistry()
	reg.Register(fakeReviewWithToolErrorAdapter{})

	run := engine.RunState{
		ID:            "run-rev-err-pass",
		RepoDir:       "/tmp/repo",
		WorkDir:       "/tmp/repo--feat-rev",
		Phase:         config.PhaseReview,
		Status:        engine.StatusRunning,
		Iteration:     1,
		MaxIterations: 3,
	}

	uc := NewExecuteWorkflowUseCase(st, reg, nil, nil, nil)

	finalRun, err := uc.Execute(context.Background(), run, cfg, nil)
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}

	if finalRun.Status != engine.StatusCompleted {
		t.Fatalf("expected StatusCompleted when explicit VERDICT: PASS is present despite tool error, got %+v", finalRun)
	}
}

type fakeImplementAdapter struct {
	toolErr  bool
	fatalErr bool
}

func (f fakeImplementAdapter) Name() string { return "opencode" }
func (f fakeImplementAdapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	return harness.Session{ID: "s-impl", Harness: "opencode", Phase: req.Phase, WorkDir: req.WorkDir}, nil
}

func (f fakeImplementAdapter) SendMessage(_ context.Context, _, _ string) (<-chan harness.Event, error) {
	ch := make(chan harness.Event, 3)
	if f.toolErr {
		ch <- harness.Event{Type: harness.EventError, ToolName: "edit", Error: "Could not find oldString"}
	}

	if f.fatalErr {
		ch <- harness.Event{Type: harness.EventError, Error: "exit status 1"}
	}

	ch <- harness.Event{Type: harness.EventTextDelta, Text: "Implementation complete."}

	close(ch)

	return ch, nil
}
func (f fakeImplementAdapter) Close(_ context.Context, _ string) error { return nil }

func TestExecuteImplementToolErrorVsFatalError(t *testing.T) {
	cfg := config.Default()
	for _, p := range []config.PhaseName{config.PhaseReview, config.PhaseVerify, config.PhaseFinalize} {
		pc := cfg.Phases[p]
		pc.Enabled = new(false)
		cfg.Phases[p] = pc
	}

	t.Run("recoverable tool error does not fail implement", func(t *testing.T) {
		st := &fakeRunStore{}
		reg := harness.NewRegistry()
		reg.Register(fakeImplementAdapter{toolErr: true})
		uc := NewExecuteWorkflowUseCase(st, reg, nil, nil, nil)

		finalRun, err := uc.Execute(context.Background(), engine.RunState{
			ID:        "run-impl-tool-err",
			RepoDir:   "/tmp/repo",
			WorkDir:   "/tmp/repo--feat-impl",
			Phase:     config.PhaseImplement,
			Status:    engine.StatusRunning,
			Iteration: 1,
		}, cfg, nil)
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}

		if finalRun.Status != engine.StatusCompleted {
			t.Fatalf("expected StatusCompleted after recoverable tool error, got %+v", finalRun)
		}
	})

	t.Run("fatal process error fails implement", func(t *testing.T) {
		st := &fakeRunStore{}
		reg := harness.NewRegistry()
		reg.Register(fakeImplementAdapter{fatalErr: true})
		uc := NewExecuteWorkflowUseCase(st, reg, nil, nil, nil)

		finalRun, err := uc.Execute(context.Background(), engine.RunState{
			ID:        "run-impl-fatal-err",
			RepoDir:   "/tmp/repo",
			WorkDir:   "/tmp/repo--feat-impl",
			Phase:     config.PhaseImplement,
			Status:    engine.StatusRunning,
			Iteration: 1,
		}, cfg, nil)
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}

		if finalRun.Status != engine.StatusFailed {
			t.Fatalf("expected StatusFailed on fatal process error, got %+v", finalRun)
		}
	})
}

type fakeFailingAdapter struct {
	startErr error
	cancel   context.CancelFunc
}

func (f fakeFailingAdapter) Name() string { return "opencode" }
func (f fakeFailingAdapter) StartSession(_ context.Context, _ harness.SessionRequest) (harness.Session, error) {
	if f.startErr != nil {
		return harness.Session{}, f.startErr
	}

	return harness.Session{ID: "sess-fail"}, nil
}

func (f fakeFailingAdapter) SendMessage(_ context.Context, _, _ string) (<-chan harness.Event, error) {
	ch := make(chan harness.Event, 2)
	ch <- harness.Event{Type: harness.EventStepStarted, Phase: config.PhaseImplement, Harness: "opencode"}

	if f.cancel != nil {
		f.cancel()
	}

	close(ch)

	return ch, nil
}
func (f fakeFailingAdapter) Close(_ context.Context, _ string) error { return nil }

type fakeFailingVerifier struct {
	err error
}

func (f fakeFailingVerifier) Run(_ context.Context, _, _ string, _ int, _ []string, _ func(VerifyToolEvent)) (VerifyResult, error) {
	return VerifyResult{}, f.err
}

func TestExecuteSavesStepRecordOnErrorsAndCancellation(t *testing.T) {
	cfg := config.Default()

	t.Run("saves failed StepRecord on StartSession error", func(t *testing.T) {
		st := &fakeRunStore{}
		reg := harness.NewRegistry()
		reg.Register(fakeFailingAdapter{startErr: errors.New("boom")})
		uc := NewExecuteWorkflowUseCase(st, reg, nil, nil, nil)

		var events []harness.Event

		_, err := uc.Execute(context.Background(), engine.RunState{
			ID:        "run-start-err",
			RepoDir:   "/tmp/repo",
			WorkDir:   "/tmp/repo--feat-err",
			Phase:     config.PhaseImplement,
			Status:    engine.StatusRunning,
			Iteration: 1,
		}, cfg, func(ev harness.Event) {
			events = append(events, ev)
		})
		if err == nil {
			t.Fatalf("expected error")
		}

		if len(st.steps) != 1 || st.steps[0].Status != "failed" || st.steps[0].DurationMs < 0 {
			t.Fatalf("expected 1 failed step with non-negative duration, got %+v", st.steps)
		}

		if len(events) < 2 || events[0].Type != harness.EventStepStarted || events[len(events)-1].Type != harness.EventStepCompleted {
			t.Fatalf("expected step_started then step_completed, got %+v", events)
		}
	})

	t.Run("saves failed StepRecord on context cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		st := &fakeRunStore{}
		reg := harness.NewRegistry()
		reg.Register(fakeFailingAdapter{cancel: cancel})
		uc := NewExecuteWorkflowUseCase(st, reg, nil, nil, nil)

		var events []harness.Event

		_, err := uc.Execute(ctx, engine.RunState{
			ID:        "run-cancel",
			RepoDir:   "/tmp/repo",
			WorkDir:   "/tmp/repo--feat-cancel",
			Phase:     config.PhaseImplement,
			Status:    engine.StatusRunning,
			Iteration: 1,
		}, cfg, func(ev harness.Event) {
			events = append(events, ev)
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}

		if len(st.steps) != 1 || st.steps[0].Status != "failed" || st.steps[0].DurationMs < 0 {
			t.Fatalf("expected 1 failed step on cancel, got %+v", st.steps)
		}

		if len(events) != 2 || events[0].Type != harness.EventStepStarted || events[1].Type != harness.EventStepCompleted {
			t.Fatalf("expected exactly step_started and step_completed (duplicate suppressed), got %+v", events)
		}
	})

	t.Run("saves failed StepRecord on verifier error", func(t *testing.T) {
		st := &fakeRunStore{}
		uc := NewExecuteWorkflowUseCase(st, nil, fakeFailingVerifier{err: errors.New("verify boom")}, nil, nil)

		var events []harness.Event

		_, err := uc.Execute(context.Background(), engine.RunState{
			ID:        "run-verify-err",
			RepoDir:   "/tmp/repo",
			WorkDir:   "/tmp/repo--feat-verify",
			Phase:     config.PhaseVerify,
			Status:    engine.StatusRunning,
			Iteration: 1,
		}, cfg, func(ev harness.Event) {
			events = append(events, ev)
		})
		if err == nil {
			t.Fatalf("expected error")
		}

		if len(st.steps) != 1 || st.steps[0].Phase != config.PhaseVerify || st.steps[0].Status != "failed" || st.steps[0].DurationMs < 0 {
			t.Fatalf("expected 1 failed verify step, got %+v", st.steps)
		}

		if len(events) == 0 || events[len(events)-1].Type != harness.EventStepCompleted {
			t.Fatalf("expected final event to be step_completed, got %+v", events)
		}
	})
}

type fakeFinalizer struct {
	lastCommitMessage string
	lastMode          string
	lastExcludePaths  []string
}

func (f *fakeFinalizer) Run(_ context.Context, _, _, mode, commitMessage string, excludePaths ...string) (FinalizeResult, error) {
	f.lastMode = mode
	f.lastCommitMessage = commitMessage

	f.lastExcludePaths = append([]string(nil), excludePaths...)

	return FinalizeResult{Output: commitMessage}, nil
}

type fakeSpecHarness struct {
	name string
	text string
	err  error
	reqs *[]harness.SessionRequest
}

func (f fakeSpecHarness) Name() string { return f.name }

func (f fakeSpecHarness) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	if f.reqs != nil {
		*f.reqs = append(*f.reqs, req)
	}

	if f.err != nil {
		return harness.Session{}, f.err
	}

	return harness.Session{
		ID:      "sess-1",
		Harness: f.name,
		Phase:   req.Phase,
		WorkDir: req.WorkDir,
	}, nil
}

func (f fakeSpecHarness) SendMessage(_ context.Context, _, _ string) (<-chan harness.Event, error) {
	ch := make(chan harness.Event, 1)
	if f.text != "" {
		ch <- harness.Event{Type: harness.EventTextDelta, Text: f.text}
	}

	close(ch)

	return ch, nil
}

func (f fakeSpecHarness) Close(_ context.Context, _ string) error {
	return nil
}

func TestPhaseFinalizeSynthesizesCommitMessage(t *testing.T) {
	t.Run("uses finalize phase config when available", func(t *testing.T) {
		var reqs []harness.SessionRequest

		reg := harness.NewRegistry()
		reg.Register(fakeSpecHarness{
			name: "opencode",
			text: "feat: add installable PWA shell\n\nServe manifest and service worker from embedded assets.",
			reqs: &reqs,
		})

		fin := &fakeFinalizer{}
		uc := NewExecuteWorkflowUseCase(&fakeRunStore{}, reg, nil, fin, nil)

		cfg := config.Default()
		cfg.Phases[config.PhaseFinalize] = config.PhaseConfig{
			Harness: "opencode",
			Agent:   "dxc/finalize",
			Model:   "test-model",
			Effort:  "low",
			Mode:    "message",
		}

		_, err := uc.Execute(context.Background(), engine.RunState{
			ID:      "run-fin-1",
			RepoDir: "/tmp/repo",
			WorkDir: "/tmp/repo--feat-pwa",
			Phase:   config.PhaseFinalize,
			Status:  engine.StatusRunning,
		}, cfg, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if fin.lastCommitMessage != "feat: add installable PWA shell\n\nServe manifest and service worker from embedded assets." {
			t.Fatalf("unexpected synthesized commit message: %q", fin.lastCommitMessage)
		}

		if len(reqs) != 1 {
			t.Fatalf("expected 1 StartSession call, got %d", len(reqs))
		}

		if reqs[0].Phase != config.PhaseFinalize || reqs[0].Agent != "dxc/finalize" || reqs[0].Model != "test-model" || reqs[0].Effort != "low" {
			t.Fatalf("unexpected SessionRequest: %+v", reqs[0])
		}
	})

	t.Run("skips unregistered harness and falls back to empty", func(t *testing.T) {
		reg := harness.NewRegistry()
		fin := &fakeFinalizer{}
		uc := NewExecuteWorkflowUseCase(&fakeRunStore{}, reg, nil, fin, nil)

		cfg := config.Default()
		cfg.Phases[config.PhaseFinalize] = config.PhaseConfig{Harness: "unregistered", Mode: "message"}

		_, err := uc.Execute(context.Background(), engine.RunState{
			ID:      "run-fin-2",
			RepoDir: "/tmp/repo",
			WorkDir: "/tmp/repo--feat-pwa",
			Phase:   config.PhaseFinalize,
			Status:  engine.StatusRunning,
		}, cfg, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if fin.lastCommitMessage != "" {
			t.Fatalf("expected empty fallback when harness is unregistered, got %q", fin.lastCommitMessage)
		}
	})

	t.Run("falls back to empty on harness error", func(t *testing.T) {
		reg := harness.NewRegistry()
		reg.Register(fakeSpecHarness{name: "opencode", err: errors.New("boom")})

		fin := &fakeFinalizer{}
		uc := NewExecuteWorkflowUseCase(&fakeRunStore{}, reg, nil, fin, nil)

		cfg := config.Default()
		cfg.Phases[config.PhaseFinalize] = config.PhaseConfig{Harness: "opencode", Mode: "message"}

		_, err := uc.Execute(context.Background(), engine.RunState{
			ID:      "run-fin-3",
			RepoDir: "/tmp/repo",
			WorkDir: "/tmp/repo--feat-pwa",
			Phase:   config.PhaseFinalize,
			Status:  engine.StatusRunning,
		}, cfg, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if fin.lastCommitMessage != "" {
			t.Fatalf("expected empty fallback on error, got %q", fin.lastCommitMessage)
		}
	})

	t.Run("discards pre-tool narration across tool call and result", func(t *testing.T) {
		reg := harness.NewRegistry()
		reg.Register(&fakeEventSequenceHarness{
			name: "opencode",
			events: []harness.Event{
				{Type: harness.EventTextDelta, Text: "Let me inspect the plan first.\n"},
				{Type: harness.EventToolCall, ToolName: "read"},
				{Type: harness.EventToolResult, ToolName: "read"},
				{Type: harness.EventTextDelta, Text: "feat: isolate finalize output\n\nDiscard pre-tool narration."},
				{Type: harness.EventStepCompleted},
			},
		})

		fin := &fakeFinalizer{}
		uc := NewExecuteWorkflowUseCase(&fakeRunStore{}, reg, nil, fin, nil)

		cfg := config.Default()
		cfg.Phases[config.PhaseFinalize] = config.PhaseConfig{Harness: "opencode", Mode: "message"}

		_, err := uc.Execute(context.Background(), engine.RunState{
			ID:      "run-fin-4",
			RepoDir: "/tmp/repo",
			WorkDir: "/tmp/repo--feat-pwa",
			Phase:   config.PhaseFinalize,
			Status:  engine.StatusRunning,
		}, cfg, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		expected := "feat: isolate finalize output\n\nDiscard pre-tool narration."
		if fin.lastCommitMessage != expected {
			t.Fatalf("expected %q, got %q", expected, fin.lastCommitMessage)
		}
	})
}

type fakeEventSequenceHarness struct {
	name   string
	events []harness.Event
}

func (f *fakeEventSequenceHarness) Name() string { return f.name }
func (f *fakeEventSequenceHarness) StartSession(ctx context.Context, req harness.SessionRequest) (harness.Session, error) {
	return harness.Session{ID: "sess-seq"}, nil
}

func (f *fakeEventSequenceHarness) SendMessage(ctx context.Context, sessionID, prompt string) (<-chan harness.Event, error) {
	ch := make(chan harness.Event, len(f.events))
	for _, ev := range f.events {
		ch <- ev
	}

	close(ch)

	return ch, nil
}
func (f *fakeEventSequenceHarness) Close(ctx context.Context, sessionID string) error { return nil }

func TestDiscoverContextFilesAndBuildPhasePrompt(t *testing.T) {
	workDir := t.TempDir()

	ctxDir := filepath.Join(workDir, ".dxc", "context")
	if err := os.MkdirAll(ctxDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(ctxDir, "b.log"), []byte("log"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(ctxDir, "a.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(ctxDir, ".hidden"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := DiscoverContextFiles(workDir)
	if len(got) != 2 || got[0] != ".dxc/context/a.png" || got[1] != ".dxc/context/b.log" {
		t.Fatalf("unexpected discovered context files: %v", got)
	}

	specPrompt := BuildPhasePrompt(engine.RunState{
		WorkDir: workDir,
		Phase:   config.PhaseSpec,
	})
	if !strings.Contains(specPrompt, ".dxc/context/a.png") || !strings.Contains(specPrompt, ".dxc/context/b.log") {
		t.Errorf("expected PhaseSpec prompt to include context files, got: %s", specPrompt)
	}

	implPrompt := BuildPhasePrompt(engine.RunState{
		WorkDir: workDir,
		Phase:   config.PhaseImplement,
	})
	if strings.Contains(implPrompt, ".dxc/context/") {
		t.Errorf("expected PhaseImplement prompt to omit .dxc/context/, got: %s", implPrompt)
	}

	reviewPrompt := BuildPhasePrompt(engine.RunState{
		WorkDir: workDir,
		Phase:   config.PhaseReview,
	})
	if strings.Contains(reviewPrompt, ".dxc/context/") {
		t.Errorf("expected PhaseReview prompt to omit .dxc/context/, got: %s", reviewPrompt)
	}
}

func TestPostRunArtifactCleanup(t *testing.T) {
	setupDir := func(t *testing.T) string {
		t.Helper()

		dir := t.TempDir()
		for _, sub := range []string{
			filepath.Join("docs", "plans"),
			filepath.Join("docs", "reviews"),
			filepath.Join("docs", "adr"),
			filepath.Join(".dxc", "context"),
		} {
			if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
				t.Fatal(err)
			}
		}

		if err := os.WriteFile(filepath.Join(dir, "docs", "plans", "preexisting.md"), []byte("old plan"), 0o644); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, "docs", "reviews", "preexisting-rev.md"), []byte("old rev"), 0o644); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, "docs", "adr", "001.md"), []byte("adr"), 0o644); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(dir, ".dxc", "context", "note.txt"), []byte("ctx"), 0o644); err != nil {
			t.Fatal(err)
		}

		return dir
	}

	t.Run("deletes run-created artifacts on completion even with finalize disabled", func(t *testing.T) {
		dir := setupDir(t)
		// Also create run-created files on disk
		runPlan := filepath.Join(dir, "docs", "plans", "run-plan.md")
		runRev := filepath.Join(dir, "docs", "reviews", "run-rev.md")

		if err := os.WriteFile(runPlan, []byte("new plan"), 0o644); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(runRev, []byte("new rev"), 0o644); err != nil {
			t.Fatal(err)
		}

		reg := harness.NewRegistry()
		reg.Register(fakeSpecHarness{name: "opencode", text: "done"})

		fin := &fakeFinalizer{}
		uc := NewExecuteWorkflowUseCase(&fakeRunStore{}, reg, nil, fin, nil)

		cfg := config.Default()
		cfg.Phases[config.PhaseReview] = config.PhaseConfig{Enabled: new(false)}
		cfg.Phases[config.PhaseVerify] = config.PhaseConfig{Enabled: new(false)}
		cfg.Phases[config.PhaseCoverage] = config.PhaseConfig{Enabled: new(false)}
		cfg.Phases[config.PhaseFinalize] = config.PhaseConfig{Enabled: new(false)}

		res, err := uc.Execute(context.Background(), engine.RunState{
			ID:               "run-1",
			WorkDir:          dir,
			Phase:            config.PhaseImplement,
			Status:           engine.StatusRunning,
			CreatedArtifacts: []string{"docs/plans/run-plan.md", "docs/reviews/run-rev.md"},
		}, cfg, nil)
		if err != nil {
			t.Fatalf("Execute failed: %v", err)
		}

		if res.Status != engine.StatusCompleted {
			t.Fatalf("expected StatusCompleted, got %s", res.Status)
		}

		if _, err := os.Stat(runPlan); !os.IsNotExist(err) {
			t.Fatalf("expected run-plan.md to be deleted")
		}

		if _, err := os.Stat(runRev); !os.IsNotExist(err) {
			t.Fatalf("expected run-rev.md to be deleted")
		}
		// Pre-existing files, ADR, and context must remain
		for _, keep := range []string{
			filepath.Join(dir, "docs", "plans", "preexisting.md"),
			filepath.Join(dir, "docs", "reviews", "preexisting-rev.md"),
			filepath.Join(dir, "docs", "adr", "001.md"),
			filepath.Join(dir, ".dxc", "context", "note.txt"),
		} {
			if _, err := os.Stat(keep); err != nil {
				t.Fatalf("expected %s to remain: %v", keep, err)
			}
		}
	})

	t.Run("preserves artifacts when cleanup_artifacts is false", func(t *testing.T) {
		dir := setupDir(t)

		runPlan := filepath.Join(dir, "docs", "plans", "run-plan.md")
		if err := os.WriteFile(runPlan, []byte("new plan"), 0o644); err != nil {
			t.Fatal(err)
		}

		reg := harness.NewRegistry()
		reg.Register(fakeSpecHarness{name: "opencode", text: "done"})

		fin := &fakeFinalizer{}
		uc := NewExecuteWorkflowUseCase(&fakeRunStore{}, reg, nil, fin, nil)

		cfg := config.Default()
		cfg.CleanupArtifacts = new(false)
		cfg.Phases[config.PhaseReview] = config.PhaseConfig{Enabled: new(false)}
		cfg.Phases[config.PhaseVerify] = config.PhaseConfig{Enabled: new(false)}
		cfg.Phases[config.PhaseCoverage] = config.PhaseConfig{Enabled: new(false)}
		cfg.Phases[config.PhaseFinalize] = config.PhaseConfig{Enabled: new(false)}

		res, err := uc.Execute(context.Background(), engine.RunState{
			ID:               "run-2",
			WorkDir:          dir,
			Phase:            config.PhaseImplement,
			Status:           engine.StatusRunning,
			CreatedArtifacts: []string{"docs/plans/run-plan.md"},
		}, cfg, nil)
		if err != nil {
			t.Fatalf("Execute failed: %v", err)
		}

		if res.Status != engine.StatusCompleted {
			t.Fatalf("expected StatusCompleted, got %s", res.Status)
		}

		if _, err := os.Stat(runPlan); err != nil {
			t.Fatalf("expected run-plan.md to be preserved when cleanup_artifacts=false: %v", err)
		}
	})

	t.Run("passes CreatedArtifacts to finalize in ModeMessage and ModeCommit and cleans up", func(t *testing.T) {
		for _, mode := range []string{"message", "commit"} {
			t.Run(mode, func(t *testing.T) {
				dir := setupDir(t)
				runPlan := filepath.Join(dir, "docs", "plans", "run-plan.md")
				runRev := filepath.Join(dir, "docs", "reviews", "run-rev.md")

				if err := os.WriteFile(runPlan, []byte("new plan"), 0o644); err != nil {
					t.Fatal(err)
				}

				if err := os.WriteFile(runRev, []byte("new rev"), 0o644); err != nil {
					t.Fatal(err)
				}

				reg := harness.NewRegistry()
				reg.Register(fakeSpecHarness{name: "opencode", text: "done"})

				fin := &fakeFinalizer{}
				uc := NewExecuteWorkflowUseCase(&fakeRunStore{}, reg, nil, fin, nil)

				cfg := config.Default()
				cfg.Phases[config.PhaseReview] = config.PhaseConfig{Enabled: new(false)}
				cfg.Phases[config.PhaseVerify] = config.PhaseConfig{Enabled: new(false)}
				cfg.Phases[config.PhaseCoverage] = config.PhaseConfig{Enabled: new(false)}
				cfg.Phases[config.PhaseFinalize] = config.PhaseConfig{Enabled: new(true), Mode: mode}

				var events []harness.Event

				res, err := uc.Execute(context.Background(), engine.RunState{
					ID:               "run-fin-" + mode,
					WorkDir:          dir,
					Phase:            config.PhaseImplement,
					Status:           engine.StatusRunning,
					CreatedArtifacts: []string{"docs/plans/run-plan.md", "docs/reviews/run-rev.md"},
				}, cfg, func(ev harness.Event) {
					events = append(events, ev)
				})
				if err != nil {
					t.Fatalf("Execute failed: %v", err)
				}

				if res.Status != engine.StatusCompleted {
					t.Fatalf("expected StatusCompleted, got %s", res.Status)
				}

				if len(events) == 0 || events[len(events)-1].Type != harness.EventStepCompleted {
					t.Fatalf("expected final event after cleanup to be step_completed, got %+v", events[len(events)-1])
				}

				if fin.lastMode != mode {
					t.Fatalf("expected finalizer to be called with mode %q, got %q", mode, fin.lastMode)
				}

				if len(fin.lastExcludePaths) != 2 {
					t.Fatalf("expected 2 excludePaths passed to finalizer, got %v", fin.lastExcludePaths)
				}

				if _, err := os.Stat(runPlan); !os.IsNotExist(err) {
					t.Fatalf("expected run-plan.md to be deleted")
				}

				if _, err := os.Stat(runRev); !os.IsNotExist(err) {
					t.Fatalf("expected run-rev.md to be deleted")
				}
			})
		}
	})

	t.Run("preserves artifacts when run fails", func(t *testing.T) {
		dir := setupDir(t)

		runPlan := filepath.Join(dir, "docs", "plans", "run-plan.md")
		if err := os.WriteFile(runPlan, []byte("new plan"), 0o644); err != nil {
			t.Fatal(err)
		}

		reg := harness.NewRegistry()
		reg.Register(fakeImplementAdapter{fatalErr: true})

		fin := &fakeFinalizer{}
		uc := NewExecuteWorkflowUseCase(&fakeRunStore{}, reg, nil, fin, nil)

		cfg := config.Default()
		cfg.Phases[config.PhaseReview] = config.PhaseConfig{Enabled: new(false)}
		cfg.Phases[config.PhaseVerify] = config.PhaseConfig{Enabled: new(false)}
		cfg.Phases[config.PhaseCoverage] = config.PhaseConfig{Enabled: new(false)}
		cfg.Phases[config.PhaseFinalize] = config.PhaseConfig{Enabled: new(false)}

		res, err := uc.Execute(context.Background(), engine.RunState{
			ID:               "run-fail",
			WorkDir:          dir,
			Phase:            config.PhaseImplement,
			Status:           engine.StatusRunning,
			Iteration:        1,
			CreatedArtifacts: []string{"docs/plans/run-plan.md"},
		}, cfg, nil)
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}

		if res.Status != engine.StatusFailed {
			t.Fatalf("expected StatusFailed, got %s", res.Status)
		}

		if _, err := os.Stat(runPlan); err != nil {
			t.Fatalf("expected run-plan.md to be preserved on failed run: %v", err)
		}
	})

	t.Run("removes empty docs/plans and docs/reviews without removing non-empty docs", func(t *testing.T) {
		dir := t.TempDir()
		for _, sub := range []string{
			filepath.Join("docs", "plans"),
			filepath.Join("docs", "reviews"),
			filepath.Join("docs", "adr"),
		} {
			if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
				t.Fatal(err)
			}
		}

		runPlan := filepath.Join(dir, "docs", "plans", "run-plan.md")
		runRev := filepath.Join(dir, "docs", "reviews", "run-rev.md")
		adrFile := filepath.Join(dir, "docs", "adr", "001.md")

		if err := os.WriteFile(runPlan, []byte("plan"), 0o644); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(runRev, []byte("rev"), 0o644); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(adrFile, []byte("adr"), 0o644); err != nil {
			t.Fatal(err)
		}

		reg := harness.NewRegistry()
		reg.Register(fakeSpecHarness{name: "opencode", text: "done"})

		fin := &fakeFinalizer{}
		uc := NewExecuteWorkflowUseCase(&fakeRunStore{}, reg, nil, fin, nil)

		cfg := config.Default()
		cfg.Phases[config.PhaseReview] = config.PhaseConfig{Enabled: new(false)}
		cfg.Phases[config.PhaseVerify] = config.PhaseConfig{Enabled: new(false)}
		cfg.Phases[config.PhaseCoverage] = config.PhaseConfig{Enabled: new(false)}
		cfg.Phases[config.PhaseFinalize] = config.PhaseConfig{Enabled: new(false)}

		res, err := uc.Execute(context.Background(), engine.RunState{
			ID:               "run-empty-dirs",
			WorkDir:          dir,
			Phase:            config.PhaseImplement,
			Status:           engine.StatusRunning,
			CreatedArtifacts: []string{"docs/plans/run-plan.md", "docs/reviews/run-rev.md"},
		}, cfg, nil)
		if err != nil {
			t.Fatalf("Execute failed: %v", err)
		}

		if res.Status != engine.StatusCompleted {
			t.Fatalf("expected StatusCompleted, got %s", res.Status)
		}

		if _, err := os.Stat(filepath.Join(dir, "docs", "plans")); !os.IsNotExist(err) {
			t.Fatalf("expected empty docs/plans directory to be removed")
		}

		if _, err := os.Stat(filepath.Join(dir, "docs", "reviews")); !os.IsNotExist(err) {
			t.Fatalf("expected empty docs/reviews directory to be removed")
		}

		if _, err := os.Stat(adrFile); err != nil {
			t.Fatalf("expected docs/adr/001.md and docs/ to remain: %v", err)
		}
	})
}

func TestBuildPhasePromptIncludesUserLanguageSample(t *testing.T) {
	sample := "Bitte erstelle einen Login-Endpunkt"
	for _, phase := range []config.PhaseName{config.PhaseImplement, config.PhaseReview, config.PhaseCoverage, config.PhaseFinalize} {
		prompt := BuildPhasePrompt(engine.RunState{
			WorkDir:          t.TempDir(),
			Phase:            phase,
			UserPromptSample: sample,
		})
		if !strings.Contains(prompt, sample) || !strings.Contains(prompt, "same language as the user's request") {
			t.Fatalf("expected phase %s prompt to include user language instruction, got: %s", phase, prompt)
		}
	}

	specPrompt := BuildPhasePrompt(engine.RunState{
		WorkDir:          t.TempDir(),
		Phase:            config.PhaseSpec,
		UserPromptSample: sample,
	})
	if strings.Contains(specPrompt, "same language as the user's request") {
		t.Fatalf("did not expect spec prompt to include downstream language instruction, got: %s", specPrompt)
	}
}

type fakeObserverVerifier struct {
	events []VerifyToolEvent
	res    VerifyResult
	err    error
}

func (f fakeObserverVerifier) Run(_ context.Context, _, _ string, _ int, _ []string, onEvent func(VerifyToolEvent)) (VerifyResult, error) {
	if onEvent != nil {
		for _, ev := range f.events {
			onEvent(ev)
		}
	}

	return f.res, f.err
}

func TestExecutePhaseVerify_EmitsPerCommandToolEvents(t *testing.T) {
	cfg := config.Default()
	cfg.Phases = map[config.PhaseName]config.PhaseConfig{
		config.PhaseVerify: {
			Enabled:  new(true),
			Commands: []string{"golangci-lint run ./...", "go test ./..."},
		},
		config.PhaseFinalize: {
			Enabled: new(false),
		},
	}

	t.Run("pass emits sequential tool_call and compact tool_result", func(t *testing.T) {
		st := &fakeRunStore{}
		v := fakeObserverVerifier{
			events: []VerifyToolEvent{
				{Kind: "started", Index: 1, Total: 2, ToolName: "golangci-lint", ToolArgs: "run ./..."},
				{Kind: "finished", Index: 1, Total: 2, ToolName: "golangci-lint", ToolArgs: "run ./...", Passed: true, ExitCode: 0, DurationMS: 450},
				{Kind: "started", Index: 2, Total: 2, ToolName: "go test", ToolArgs: "./..."},
				{Kind: "finished", Index: 2, Total: 2, ToolName: "go test", ToolArgs: "./...", Passed: true, ExitCode: 0, DurationMS: 1200},
			},
			res: VerifyResult{Passed: true},
		}
		uc := NewExecuteWorkflowUseCase(st, nil, v, nil, nil)

		var recorded []harness.Event

		run := engine.RunState{
			ID:        "run-verify-pass",
			Phase:     config.PhaseVerify,
			Status:    engine.StatusRunning,
			Iteration: 1,
			WorkDir:   t.TempDir(),
		}

		_, err := uc.Execute(context.Background(), run, cfg, func(ev harness.Event) {
			recorded = append(recorded, ev)
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		var toolCalls, toolResults []harness.Event

		for _, ev := range recorded {
			if ev.Type == harness.EventToolCall {
				toolCalls = append(toolCalls, ev)
			}

			if ev.Type == harness.EventToolResult {
				toolResults = append(toolResults, ev)
			}
		}

		if len(toolCalls) != 2 || len(toolResults) != 2 {
			t.Fatalf("expected 2 tool_call and 2 tool_result events, got %d calls and %d results", len(toolCalls), len(toolResults))
		}

		if toolCalls[0].ToolName != "golangci-lint" || toolCalls[0].ToolArgs != "run ./..." {
			t.Errorf("unexpected toolCalls[0]: %+v", toolCalls[0])
		}

		if toolResults[0].ToolName != "golangci-lint" || toolResults[0].ToolOut != "passed (450ms)" {
			t.Errorf("unexpected toolResults[0]: %+v", toolResults[0])
		}

		if toolCalls[1].ToolName != "go test" || toolCalls[1].ToolArgs != "./..." {
			t.Errorf("unexpected toolCalls[1]: %+v", toolCalls[1])
		}

		if toolResults[1].ToolName != "go test" || toolResults[1].ToolOut != "passed (1.2s)" {
			t.Errorf("unexpected toolResults[1]: %+v", toolResults[1])
		}
	})

	t.Run("fail emits compact failure tool_result", func(t *testing.T) {
		st := &fakeRunStore{}
		v := fakeObserverVerifier{
			events: []VerifyToolEvent{
				{Kind: "started", Index: 1, Total: 2, ToolName: "golangci-lint", ToolArgs: "run ./..."},
				{Kind: "finished", Index: 1, Total: 2, ToolName: "golangci-lint", ToolArgs: "run ./...", Passed: false, ExitCode: 1, DurationMS: 800},
			},
			res: VerifyResult{Passed: false, FailureSummary: "lint failed"},
		}
		uc := NewExecuteWorkflowUseCase(st, nil, v, nil, nil)

		var recorded []harness.Event

		run := engine.RunState{
			ID:            "run-verify-fail",
			Phase:         config.PhaseVerify,
			Status:        engine.StatusRunning,
			Iteration:     1,
			MaxIterations: 1,
			WorkDir:       t.TempDir(),
		}

		_, err := uc.Execute(context.Background(), run, cfg, func(ev harness.Event) {
			recorded = append(recorded, ev)
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		var toolResults []harness.Event

		for _, ev := range recorded {
			if ev.Type == harness.EventToolResult {
				toolResults = append(toolResults, ev)
			}
		}

		if len(toolResults) != 1 {
			t.Fatalf("expected 1 tool_result event, got %d", len(toolResults))
		}

		if toolResults[0].ToolOut != "failed (exit 1, 800ms)" {
			t.Errorf("unexpected toolResults[0].ToolOut: %q", toolResults[0].ToolOut)
		}
	})
}

type sequenceVerifier struct {
	results []VerifyResult
	calls   int
}

func (s *sequenceVerifier) Run(_ context.Context, _, _ string, _ int, _ []string, _ func(VerifyToolEvent)) (VerifyResult, error) {
	idx := s.calls

	s.calls++
	if idx >= len(s.results) {
		return s.results[len(s.results)-1], nil
	}

	return s.results[idx], nil
}

type countingImplementAdapter struct {
	calls int
}

func (c *countingImplementAdapter) Name() string { return "counting" }
func (c *countingImplementAdapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	c.calls++

	return harness.Session{ID: "s-counting", Harness: "counting", Phase: req.Phase, WorkDir: req.WorkDir}, nil
}

func (c *countingImplementAdapter) SendMessage(_ context.Context, _, _ string) (<-chan harness.Event, error) {
	ch := make(chan harness.Event, 1)
	ch <- harness.Event{Type: harness.EventTextDelta, Text: "done"}

	close(ch)

	return ch, nil
}
func (c *countingImplementAdapter) Close(_ context.Context, _ string) error { return nil }

func TestExecuteVerifyFailFastExitCodes(t *testing.T) {
	for _, code := range []int{126, 127} {
		t.Run(fmt.Sprintf("exit_%d", code), func(t *testing.T) {
			cfg := config.Default()
			cfg.Phases = map[config.PhaseName]config.PhaseConfig{
				config.PhaseImplement: {Enabled: new(true), Harness: "counting"},
				config.PhaseReview:    {Enabled: new(false)},
				config.PhaseVerify:    {Enabled: new(true), Commands: []string{"missing-tool"}},
				config.PhaseFinalize:  {Enabled: new(false)},
			}

			st := &fakeRunStore{}
			impl := &countingImplementAdapter{}
			reg := harness.NewRegistry()
			reg.Register(impl)

			v := &sequenceVerifier{
				results: []VerifyResult{
					{Passed: false, ExitCode: code, FailureSummary: "not found", FailureFingerprint: "fp-missing"},
				},
			}
			uc := NewExecuteWorkflowUseCase(st, reg, v, nil, nil)

			var recorded []harness.Event

			run := engine.RunState{
				ID:            "run-fail-fast",
				Phase:         config.PhaseVerify,
				Status:        engine.StatusRunning,
				Iteration:     1,
				MaxIterations: 5,
				WorkDir:       t.TempDir(),
			}

			finalRun, err := uc.Execute(context.Background(), run, cfg, func(ev harness.Event) {
				recorded = append(recorded, ev)
			})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}

			if finalRun.Status != engine.StatusFailed {
				t.Fatalf("expected StatusFailed, got %s", finalRun.Status)
			}

			if impl.calls != 0 {
				t.Fatalf("expected PhaseImplement not to run, got %d calls", impl.calls)
			}

			if v.calls != 1 {
				t.Fatalf("expected 1 verify call, got %d", v.calls)
			}
		})
	}
}

func TestExecuteVerifyDuplicateAbortAndChangedFailureContinuation(t *testing.T) {
	cfg := config.Default()
	cfg.Phases = map[config.PhaseName]config.PhaseConfig{
		config.PhaseImplement: {Enabled: new(true), Harness: "counting"},
		config.PhaseReview:    {Enabled: new(false)},
		config.PhaseVerify:    {Enabled: new(true), Commands: []string{"go test ./..."}},
		config.PhaseFinalize:  {Enabled: new(false)},
	}

	t.Run("consecutive identical fingerprint aborts on second verify failure", func(t *testing.T) {
		st := &fakeRunStore{}
		impl := &countingImplementAdapter{}
		reg := harness.NewRegistry()
		reg.Register(impl)

		v := &sequenceVerifier{
			results: []VerifyResult{
				{Passed: false, ExitCode: 1, FailureSummary: "same error", FailureFingerprint: "fp-same"},
				{Passed: false, ExitCode: 1, FailureSummary: "same error", FailureFingerprint: "fp-same"},
			},
		}
		uc := NewExecuteWorkflowUseCase(st, reg, v, nil, nil)

		run := engine.RunState{
			ID:            "run-dup-abort",
			Phase:         config.PhaseVerify,
			Status:        engine.StatusRunning,
			Iteration:     1,
			MaxIterations: 5,
			WorkDir:       t.TempDir(),
		}

		finalRun, err := uc.Execute(context.Background(), run, cfg, nil)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}

		if finalRun.Status != engine.StatusFailed {
			t.Fatalf("expected StatusFailed, got %s", finalRun.Status)
		}

		if impl.calls != 1 {
			t.Fatalf("expected PhaseImplement to run once between verify 1 and 2, got %d", impl.calls)
		}

		if v.calls != 2 {
			t.Fatalf("expected 2 verify calls, got %d", v.calls)
		}
	})

	t.Run("distinct fingerprints continue loop and pass", func(t *testing.T) {
		st := &fakeRunStore{}
		impl := &countingImplementAdapter{}
		reg := harness.NewRegistry()
		reg.Register(impl)

		v := &sequenceVerifier{
			results: []VerifyResult{
				{Passed: false, ExitCode: 1, FailureSummary: "error 1", FailureFingerprint: "fp-1"},
				{Passed: false, ExitCode: 1, FailureSummary: "error 2", FailureFingerprint: "fp-2"},
				{Passed: true, ExitCode: 0},
			},
		}
		uc := NewExecuteWorkflowUseCase(st, reg, v, nil, nil)

		run := engine.RunState{
			ID:            "run-dup-pass",
			Phase:         config.PhaseVerify,
			Status:        engine.StatusRunning,
			Iteration:     1,
			MaxIterations: 5,
			WorkDir:       t.TempDir(),
		}

		finalRun, err := uc.Execute(context.Background(), run, cfg, nil)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}

		if finalRun.Status != engine.StatusCompleted {
			t.Fatalf("expected StatusCompleted, got %s", finalRun.Status)
		}

		if impl.calls != 2 {
			t.Fatalf("expected 2 implement calls, got %d", impl.calls)
		}

		if v.calls != 3 {
			t.Fatalf("expected 3 verify calls, got %d", v.calls)
		}
	})
}

func TestExecuteWorkflowEmitsStepConfigAndSavesStepRecord(t *testing.T) {
	st := &fakeRunStore{}
	impl := &fakeImplementAdapter{}
	reg := harness.NewRegistry()
	reg.Register(impl)

	v := &fakeObserverVerifier{res: VerifyResult{Passed: true, ExitCode: 0}}
	fin := &fakeFinalizer{}
	uc := NewExecuteWorkflowUseCase(st, reg, v, fin, nil)

	cfg := config.Config{
		Phases: map[config.PhaseName]config.PhaseConfig{
			config.PhaseImplement: {Enabled: new(true), Agent: "dxc/implement", Model: "gpt-5", Effort: "high"},
			config.PhaseReview:    {Enabled: new(false)},
			config.PhaseVerify:    {Enabled: new(true), Commands: []string{"go test ./..."}},
			config.PhaseFinalize:  {Enabled: new(true), Mode: "message", Agent: "dxc/finalize", Model: "gpt-5-mini", Effort: "low"},
		},
	}
	run := engine.RunState{
		ID:            "run-step-cfg",
		Phase:         config.PhaseImplement,
		Status:        engine.StatusRunning,
		Iteration:     1,
		MaxIterations: 3,
		WorkDir:       t.TempDir(),
	}

	var events []harness.Event

	finalRun, err := uc.Execute(context.Background(), run, cfg, func(ev harness.Event) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if finalRun.Status != engine.StatusCompleted {
		t.Fatalf("expected completed, got %s", finalRun.Status)
	}

	var startedConfigs []*harness.StepConfig

	for _, ev := range events {
		if ev.Type == harness.EventStepStarted {
			startedConfigs = append(startedConfigs, ev.Config)
		}
	}

	if len(startedConfigs) != 3 {
		t.Fatalf("expected 3 step_started events, got %d", len(startedConfigs))
	}

	if startedConfigs[0] == nil || startedConfigs[0].Harness != "opencode" || startedConfigs[0].Agent != "dxc/implement" || startedConfigs[0].Model != "gpt-5" || startedConfigs[0].Effort != "high" {
		t.Fatalf("unexpected implement step_started config: %+v", startedConfigs[0])
	}

	if startedConfigs[1] == nil || len(startedConfigs[1].Commands) != 1 || startedConfigs[1].Commands[0] != "go test ./..." {
		t.Fatalf("unexpected verify step_started config: %+v", startedConfigs[1])
	}

	if startedConfigs[2] == nil || startedConfigs[2].Mode != "message" || startedConfigs[2].Harness != "opencode" || startedConfigs[2].Agent != "dxc/finalize" {
		t.Fatalf("unexpected finalize step_started config: %+v", startedConfigs[2])
	}

	if len(st.steps) != 3 {
		t.Fatalf("expected 3 saved steps, got %d", len(st.steps))
	}

	if st.steps[0].Agent != "dxc/implement" || st.steps[0].Model != "gpt-5" || st.steps[0].Effort != "high" {
		t.Fatalf("unexpected implement saved step: %+v", st.steps[0])
	}

	if len(st.steps[1].Commands) != 1 || st.steps[1].Commands[0] != "go test ./..." {
		t.Fatalf("unexpected verify saved step commands: %+v", st.steps[1].Commands)
	}

	if st.steps[2].Mode != "message" || st.steps[2].Agent != "dxc/finalize" {
		t.Fatalf("unexpected finalize saved step: %+v", st.steps[2])
	}
}
