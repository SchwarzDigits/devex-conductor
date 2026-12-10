package store

import (
	"strings"
	"testing"
	"time"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/engine"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
)

func TestStoreSaveAndEvents(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	run := engine.RunState{
		ID:       "run-100",
		Title:    "Test Title",
		Phase:    config.PhaseSpec,
		Status:   engine.StatusRunning,
		ADRPaths: []string{"docs/adr/001-arch.md"},
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	got, err := st.GetRun("run-100")
	if err != nil || got.ID != "run-100" || got.Title != "Test Title" || len(got.ADRPaths) != 1 {
		t.Fatalf("GetRun failed: %+v, err=%v", got, err)
	}

	largePayload := strings.Repeat("x", 128*1024)

	ev := harness.Event{
		Type:      harness.EventTextDelta,
		Phase:     config.PhaseSpec,
		Harness:   "opencode",
		Timestamp: time.Now().UTC(),
		Text:      largePayload,
	}
	if err := st.AppendEvent("run-100", ev); err != nil {
		t.Fatal(err)
	}

	tokEv := harness.Event{
		Type:      harness.EventTokenUsage,
		Phase:     config.PhaseImplement,
		Harness:   "claude",
		Timestamp: time.Now().UTC(),
		Tokens: &harness.TokenUsage{
			Input:      100,
			Output:     50,
			CacheRead:  20,
			CacheWrite: 10,
			CostUSD:    0.05,
		},
	}
	if err := st.AppendEvent("run-100", tokEv); err != nil {
		t.Fatal(err)
	}

	events, err := st.ListEvents("run-100")
	if err != nil || len(events) != 2 || len(events[0].Text) != 128*1024 {
		t.Fatalf("ListEvents failed: len=%d, err=%v", len(events), err)
	}

	summary, err := st.GetTokenSummary("run-100")
	if err != nil {
		t.Fatal(err)
	}

	if summary.Total.Input != 100 || summary.Total.Output != 50 || summary.Total.CacheWrite != 10 {
		t.Fatalf("unexpected token summary: %+v", summary)
	}

	if summary.ByPhase["implement"].Input != 100 || summary.ByHarness["claude"].Output != 50 {
		t.Fatalf("unexpected token breakdown: %+v", summary)
	}

	if _, err := st.SaveStep(StepRecord{
		RunID:      "run-100",
		Phase:      config.PhaseVerify,
		Iteration:  1,
		Status:     "passed",
		LogPath:    "/tmp/verify.log",
		DurationMs: 42,
	}); err != nil {
		t.Fatal(err)
	}

	steps, err := st.ListSteps("run-100")
	if err != nil || len(steps) != 1 || steps[0].LogPath != "/tmp/verify.log" {
		t.Fatalf("ListSteps failed: %+v, err=%v", steps, err)
	}
}

func TestStoreMultiProjectRunsAndTokenAggregation(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	run1 := engine.RunState{
		ID:          "run-p1-1",
		ProjectID:   "proj-alpha",
		ProjectName: "proj-alpha",
		RepoDir:     "/workspaces/proj-alpha",
		WorkDir:     "/workspaces/proj-alpha--feat-1",
		Branch:      "feat-1",
		Phase:       config.PhaseSpec,
		Status:      engine.StatusRunning,
	}
	run2 := engine.RunState{
		ID:          "run-p1-2",
		ProjectID:   "proj-alpha",
		ProjectName: "proj-alpha",
		RepoDir:     "/workspaces/proj-alpha",
		WorkDir:     "/workspaces/proj-alpha",
		Branch:      "main",
		Phase:       config.PhaseImplement,
		Status:      engine.StatusCompleted,
	}
	run3 := engine.RunState{
		ID:          "run-p2-1",
		ProjectID:   "proj-beta",
		ProjectName: "proj-beta",
		RepoDir:     "/workspaces/proj-beta",
		WorkDir:     "/workspaces/proj-beta",
		Branch:      "main",
		Phase:       config.PhaseSpec,
		Status:      engine.StatusWaiting,
	}

	for _, r := range []engine.RunState{run1, run2, run3} {
		if err := st.SaveRun(r); err != nil {
			t.Fatalf("SaveRun %s failed: %v", r.ID, err)
		}
	}

	alphaRuns, err := st.ListRunsByProject("proj-alpha")
	if err != nil {
		t.Fatalf("ListRunsByProject failed: %v", err)
	}

	if len(alphaRuns) != 2 {
		t.Fatalf("expected 2 runs for proj-alpha, got %d", len(alphaRuns))
	}

	betaRuns, err := st.ListRunsByProject("proj-beta")
	if err != nil {
		t.Fatalf("ListRunsByProject failed: %v", err)
	}

	if len(betaRuns) != 1 {
		t.Fatalf("expected 1 run for proj-beta, got %d", len(betaRuns))
	}

	if betaRuns[0].ProjectID != "proj-beta" || betaRuns[0].ProjectName != "proj-beta" {
		t.Fatalf("unexpected beta run fields: %+v", betaRuns[0])
	}

	// Token aggregation test across multiple phases and harnesses
	tok1 := harness.Event{
		Type:    harness.EventTokenUsage,
		Phase:   config.PhaseSpec,
		Harness: "opencode",
		Tokens: &harness.TokenUsage{
			Input:      150,
			Output:     40,
			CacheRead:  25,
			CacheWrite: 10,
		},
	}
	tok2 := harness.Event{
		Type:    harness.EventTokenUsage,
		Phase:   config.PhaseImplement,
		Harness: "codex",
		Tokens: &harness.TokenUsage{
			Input:      250,
			Output:     80,
			CacheRead:  50,
			CacheWrite: 20,
		},
	}
	tok3 := harness.Event{
		Type:    harness.EventTokenUsage,
		Phase:   config.PhaseReview,
		Harness: "claude",
		Tokens: &harness.TokenUsage{
			Input:      100,
			Output:     30,
			CacheRead:  15,
			CacheWrite: 5,
		},
	}

	if err := st.AppendEvent("run-p1-1", tok1); err != nil {
		t.Fatal(err)
	}

	if err := st.AppendEvent("run-p1-1", tok2); err != nil {
		t.Fatal(err)
	}

	if err := st.AppendEvent("run-p1-1", tok3); err != nil {
		t.Fatal(err)
	}

	summary, err := st.GetTokenSummary("run-p1-1")
	if err != nil {
		t.Fatal(err)
	}

	if summary.Total.Input != 500 {
		t.Errorf("expected 500 total input tokens, got %d", summary.Total.Input)
	}

	if summary.Total.Output != 150 {
		t.Errorf("expected 150 total output tokens, got %d", summary.Total.Output)
	}

	if summary.Total.CacheRead != 90 {
		t.Errorf("expected 90 total cache read tokens, got %d", summary.Total.CacheRead)
	}

	if summary.Total.CacheWrite != 35 {
		t.Errorf("expected 35 total cache write tokens, got %d", summary.Total.CacheWrite)
	}

	if summary.ByPhase["spec"].Input != 150 || summary.ByPhase["implement"].Output != 80 {
		t.Errorf("unexpected phase summary: %+v", summary.ByPhase)
	}

	if summary.ByHarness["codex"].CacheRead != 50 || summary.ByHarness["claude"].CacheWrite != 5 {
		t.Errorf("unexpected harness summary: %+v", summary.ByHarness)
	}
}

func TestSpecRefiningPersistence(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	run := engine.RunState{
		ID:           "run-refine-1",
		ProjectID:    "p1",
		Phase:        config.PhaseSpec,
		Status:       engine.StatusWaiting,
		PlanPath:     "docs/plans/2026-11-30-plan.md",
		SpecRefining: true,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	got, err := st.GetRun("run-refine-1")
	if err != nil {
		t.Fatal(err)
	}

	if !got.SpecRefining {
		t.Fatalf("expected SpecRefining=true from GetRun")
	}

	runs, err := st.ListRuns()
	if err != nil || len(runs) != 1 || !runs[0].SpecRefining {
		t.Fatalf("expected SpecRefining=true from ListRuns, got %+v (err=%v)", runs, err)
	}

	byProj, err := st.ListRunsByProject("p1")
	if err != nil || len(byProj) != 1 || !byProj[0].SpecRefining {
		t.Fatalf("expected SpecRefining=true from ListRunsByProject, got %+v (err=%v)", byProj, err)
	}

	run.SpecRefining = false
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	got, err = st.GetRun("run-refine-1")
	if err != nil {
		t.Fatal(err)
	}

	if got.SpecRefining {
		t.Fatalf("expected SpecRefining=false after update")
	}
}

func TestStoreLastVerifyFingerprintRoundTrip(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	defer st.Close()

	run := engine.RunState{
		ID:                    "run-fp-1",
		ProjectID:             "p1",
		RepoDir:               "/tmp/repo",
		WorkDir:               "/tmp/repo",
		Branch:                "feat/fp",
		Phase:                 config.PhaseVerify,
		Status:                engine.StatusRunning,
		LastVerifyFingerprint: "abc123fingerprint",
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatalf("SaveRun failed: %v", err)
	}

	got, err := st.GetRun("run-fp-1")
	if err != nil {
		t.Fatalf("GetRun failed: %v", err)
	}

	if got.LastVerifyFingerprint != "abc123fingerprint" {
		t.Fatalf("expected LastVerifyFingerprint=abc123fingerprint from GetRun, got %q", got.LastVerifyFingerprint)
	}

	runs, err := st.ListRuns()
	if err != nil || len(runs) != 1 || runs[0].LastVerifyFingerprint != "abc123fingerprint" {
		t.Fatalf("expected LastVerifyFingerprint from ListRuns, got %+v (err=%v)", runs, err)
	}

	byProj, err := st.ListRunsByProject("p1")
	if err != nil || len(byProj) != 1 || byProj[0].LastVerifyFingerprint != "abc123fingerprint" {
		t.Fatalf("expected LastVerifyFingerprint from ListRunsByProject, got %+v (err=%v)", byProj, err)
	}
}

func TestStoreCreatedArtifactsRoundTrip(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	defer st.Close()

	run := engine.RunState{
		ID:               "run-artifacts",
		ProjectID:        "p1",
		RepoDir:          "/tmp/repo",
		WorkDir:          "/tmp/repo",
		Branch:           "feat/artifacts",
		Phase:            config.PhaseImplement,
		Status:           engine.StatusRunning,
		CreatedArtifacts: []string{"docs/plans/p.md", "docs/reviews/r1.md"},
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatalf("SaveRun failed: %v", err)
	}

	got, err := st.GetRun("run-artifacts")
	if err != nil {
		t.Fatalf("GetRun failed: %v", err)
	}

	if len(got.CreatedArtifacts) != 2 || got.CreatedArtifacts[0] != "docs/plans/p.md" || got.CreatedArtifacts[1] != "docs/reviews/r1.md" {
		t.Fatalf("unexpected CreatedArtifacts from GetRun: %v", got.CreatedArtifacts)
	}

	runs, err := st.ListRuns()
	if err != nil || len(runs) != 1 || len(runs[0].CreatedArtifacts) != 2 {
		t.Fatalf("unexpected CreatedArtifacts from ListRuns: %+v (err=%v)", runs, err)
	}

	byProj, err := st.ListRunsByProject("p1")
	if err != nil || len(byProj) != 1 || len(byProj[0].CreatedArtifacts) != 2 {
		t.Fatalf("unexpected CreatedArtifacts from ListRunsByProject: %+v (err=%v)", byProj, err)
	}
}

func TestDeleteRunCascading(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	run := engine.RunState{
		ID:              "run-to-delete",
		Title:           "Run To Delete",
		Phase:           config.PhaseVerify,
		Status:          engine.StatusRunning,
		Iteration:       3,
		PhaseIterations: map[config.PhaseName]int{config.PhaseVerify: 2},
		MaxIterations:   5,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	// Verify PhaseIterations was persisted
	saved, err := st.GetRun("run-to-delete")
	if err != nil || saved.PhaseIteration(config.PhaseVerify) != 2 || saved.Iteration != 3 {
		t.Fatalf("expected verify phase_iteration 2 and iteration 3, got %+v, err=%v", saved, err)
	}

	// Add steps, events, tokens
	if _, err := st.SaveStep(StepRecord{
		RunID:      "run-to-delete",
		Phase:      config.PhaseVerify,
		Iteration:  1,
		Status:     "failed",
		StartedAt:  time.Now().UTC(),
		DurationMs: 100,
	}); err != nil {
		t.Fatal(err)
	}

	if err := st.AppendEvent("run-to-delete", harness.Event{
		Type:      harness.EventTextDelta,
		Phase:     config.PhaseVerify,
		Timestamp: time.Now().UTC(),
		Text:      "failing step log",
	}); err != nil {
		t.Fatal(err)
	}

	if err := st.AppendEvent("run-to-delete", harness.Event{
		Type:      harness.EventTokenUsage,
		Phase:     config.PhaseVerify,
		Harness:   "claude",
		Timestamp: time.Now().UTC(),
		Tokens: &harness.TokenUsage{
			Input:  50,
			Output: 10,
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Also add a second run that must NOT be deleted
	otherRun := engine.RunState{
		ID:     "run-to-keep",
		Title:  "Keep this",
		Phase:  config.PhaseSpec,
		Status: engine.StatusRunning,
	}
	if err := st.SaveRun(otherRun); err != nil {
		t.Fatal(err)
	}

	if err := st.AppendEvent("run-to-keep", harness.Event{
		Type:      harness.EventTextDelta,
		Timestamp: time.Now().UTC(),
		Text:      "keep this event",
	}); err != nil {
		t.Fatal(err)
	}

	// Now delete "run-to-delete"
	if err := st.DeleteRun("run-to-delete"); err != nil {
		t.Fatalf("DeleteRun failed: %v", err)
	}

	// Check run is gone
	if _, err := st.GetRun("run-to-delete"); err == nil {
		t.Fatalf("expected run-to-delete to be gone from runs table")
	}

	// Check steps are gone
	steps, err := st.ListSteps("run-to-delete")
	if err != nil || len(steps) != 0 {
		t.Fatalf("expected 0 steps for deleted run, got %d, err=%v", len(steps), err)
	}

	// Check events are gone
	events, err := st.ListEvents("run-to-delete")
	if err != nil || len(events) != 0 {
		t.Fatalf("expected 0 events for deleted run, got %d, err=%v", len(events), err)
	}

	// Check tokens are 0
	tokSummary, err := st.GetTokenSummary("run-to-delete")
	if err != nil || tokSummary.Total.Input != 0 {
		t.Fatalf("expected 0 tokens for deleted run, got %+v, err=%v", tokSummary, err)
	}

	// Verify "run-to-keep" is completely intact
	kept, err := st.GetRun("run-to-keep")
	if err != nil || kept.ID != "run-to-keep" {
		t.Fatalf("run-to-keep was affected: %+v, err=%v", kept, err)
	}

	keptEvents, err := st.ListEvents("run-to-keep")
	if err != nil || len(keptEvents) != 1 {
		t.Fatalf("run-to-keep events affected: %+v, err=%v", keptEvents, err)
	}
}

func TestSaveAndListStepsConfigSnapshot(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	run := engine.RunState{
		ID:            "run-step-cfg",
		Title:         "Step Config",
		Phase:         config.PhaseImplement,
		Status:        engine.StatusRunning,
		Iteration:     1,
		MaxIterations: 5,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	if _, err := st.SaveStep(StepRecord{
		RunID:      run.ID,
		Phase:      config.PhaseImplement,
		Harness:    "opencode",
		Agent:      "dxc/implement",
		Model:      "gpt-5",
		Effort:     "high",
		Iteration:  1,
		Status:     "passed",
		DurationMs: 1200,
	}); err != nil {
		t.Fatalf("SaveStep implement failed: %v", err)
	}

	if _, err := st.SaveStep(StepRecord{
		RunID:      run.ID,
		Phase:      config.PhaseVerify,
		Harness:    "go",
		Commands:   []string{"go test ./...", "go vet ./..."},
		Iteration:  1,
		Status:     "passed",
		DurationMs: 500,
	}); err != nil {
		t.Fatalf("SaveStep verify failed: %v", err)
	}

	if _, err := st.SaveStep(StepRecord{
		RunID:      run.ID,
		Phase:      config.PhaseFinalize,
		Harness:    "opencode",
		Agent:      "dxc/finalize",
		Model:      "gpt-5-mini",
		Effort:     "low",
		Mode:       "message",
		Iteration:  1,
		Status:     "passed",
		DurationMs: 300,
	}); err != nil {
		t.Fatalf("SaveStep finalize failed: %v", err)
	}

	steps, err := st.ListSteps(run.ID)
	if err != nil {
		t.Fatalf("ListSteps failed: %v", err)
	}

	if len(steps) != 3 {
		t.Fatalf("expected 3 steps, got %d", len(steps))
	}

	if steps[0].Agent != "dxc/implement" || steps[0].Model != "gpt-5" || steps[0].Effort != "high" {
		t.Fatalf("unexpected implement step config: %+v", steps[0])
	}

	if len(steps[1].Commands) != 2 || steps[1].Commands[0] != "go test ./..." || steps[1].Commands[1] != "go vet ./..." {
		t.Fatalf("unexpected verify step commands: %+v", steps[1].Commands)
	}

	if steps[2].Mode != "message" || steps[2].Agent != "dxc/finalize" || steps[2].Model != "gpt-5-mini" || steps[2].Effort != "low" {
		t.Fatalf("unexpected finalize step config: %+v", steps[2])
	}
}

func TestProjectFavoritesPersistence(t *testing.T) {
	st, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// 1. Initially no favorites
	favs, err := st.ListProjectFavorites()
	if err != nil {
		t.Fatalf("ListProjectFavorites failed: %v", err)
	}

	if len(favs) != 0 {
		t.Fatalf("expected 0 initial favorites, got %d", len(favs))
	}

	isFav, err := st.IsProjectFavorite("proj-1")
	if err != nil || isFav {
		t.Fatalf("expected proj-1 not favorite, got %v, err=%v", isFav, err)
	}

	// 2. Set proj-1 and proj-2 as favorite
	if err := st.SetProjectFavorite("proj-1", true); err != nil {
		t.Fatalf("SetProjectFavorite proj-1 failed: %v", err)
	}

	if err := st.SetProjectFavorite("proj-2", true); err != nil {
		t.Fatalf("SetProjectFavorite proj-2 failed: %v", err)
	}

	favs, err = st.ListProjectFavorites()
	if err != nil {
		t.Fatalf("ListProjectFavorites failed: %v", err)
	}

	if len(favs) != 2 || !favs["proj-1"] || !favs["proj-2"] {
		t.Fatalf("expected proj-1 and proj-2 in favorites, got %+v", favs)
	}

	isFav1, err := st.IsProjectFavorite("proj-1")
	if err != nil || !isFav1 {
		t.Fatalf("expected proj-1 to be favorite, got %v, err=%v", isFav1, err)
	}

	isFav3, err := st.IsProjectFavorite("proj-3")
	if err != nil || isFav3 {
		t.Fatalf("expected proj-3 to not be favorite, got %v, err=%v", isFav3, err)
	}

	// 3. Duplicate set (idempotent)
	if err := st.SetProjectFavorite("proj-1", true); err != nil {
		t.Fatalf("re-setting proj-1 favorite failed: %v", err)
	}

	// 4. Unfavorite proj-1
	if err := st.SetProjectFavorite("proj-1", false); err != nil {
		t.Fatalf("unfavoriting proj-1 failed: %v", err)
	}

	isFav1After, err := st.IsProjectFavorite("proj-1")
	if err != nil || isFav1After {
		t.Fatalf("expected proj-1 to not be favorite after removal, got %v, err=%v", isFav1After, err)
	}

	favsAfter, err := st.ListProjectFavorites()
	if err != nil {
		t.Fatalf("ListProjectFavorites failed: %v", err)
	}

	if len(favsAfter) != 1 || !favsAfter["proj-2"] {
		t.Fatalf("expected only proj-2 in favorites, got %+v", favsAfter)
	}
}
