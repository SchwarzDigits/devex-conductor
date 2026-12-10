package engine

import (
	"testing"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
)

func TestAdvanceHappyPath(t *testing.T) {
	cfg := config.Default()
	s := RunState{
		ID:            "run-1",
		Phase:         config.PhaseSpec,
		Status:        StatusRunning,
		MaxIterations: 5,
	}

	var err error

	s, err = Advance(s, StepOutcome{Passed: true}, cfg)
	if err != nil || s.Phase != config.PhaseImplement || s.Iteration != 1 {
		t.Fatalf("expected implement iter 1, got %+v, err=%v", s, err)
	}

	s, err = Advance(s, StepOutcome{Passed: true}, cfg)
	if err != nil || s.Phase != config.PhaseReview {
		t.Fatalf("expected review, got %+v, err=%v", s, err)
	}

	s, err = Advance(s, StepOutcome{Passed: true}, cfg)
	if err != nil || s.Phase != config.PhaseVerify {
		t.Fatalf("expected verify, got %+v, err=%v", s, err)
	}

	s, err = Advance(s, StepOutcome{Passed: true}, cfg)
	if err != nil || s.Phase != config.PhaseFinalize {
		t.Fatalf("expected finalize, got %+v, err=%v", s, err)
	}

	s, err = Advance(s, StepOutcome{Passed: true}, cfg)
	if err != nil || s.Status != StatusCompleted {
		t.Fatalf("expected completed, got %+v, err=%v", s, err)
	}
}

func TestAdvanceLoopBackAndMaxIterations(t *testing.T) {
	cfg := config.Default()
	s := RunState{
		ID:            "run-2",
		Phase:         config.PhaseVerify,
		Status:        StatusRunning,
		Iteration:     1,
		MaxIterations: 2,
	}

	var err error

	s, err = Advance(s, StepOutcome{Passed: false, Feedback: "test failed"}, cfg)
	if err != nil || s.Phase != config.PhaseImplement || s.Iteration != 2 || s.PhaseIteration(config.PhaseVerify) != 1 {
		t.Fatalf("expected loopback to implement iter 2 verify phaseIter 1, got %+v, err=%v", s, err)
	}

	s.Phase = config.PhaseVerify

	s, err = Advance(s, StepOutcome{Passed: false, Feedback: "still failing"}, cfg)
	if err != nil || s.Status != StatusFailed {
		t.Fatalf("expected failed at max_iterations, got %+v, err=%v", s, err)
	}

	resumed := PrepareResume(s, config.PhaseImplement, "fix remaining bug")
	if resumed.Status != StatusRunning || resumed.Iteration != 1 || len(resumed.PhaseIterations) != 0 || resumed.LastError != "" || resumed.Feedback != "fix remaining bug" {
		t.Fatalf("unexpected resumed state: %+v", resumed)
	}
}

func TestAdvancePhaseScopedIterationReset(t *testing.T) {
	cfg := config.Default()
	s := RunState{
		ID:            "run-scoped",
		Phase:         config.PhaseReview,
		Status:        StatusRunning,
		Iteration:     1,
		MaxIterations: 2,
	}

	// 1. Review fails once -> loopback to Implement (Iteration=2, review=1)
	var err error

	s, err = Advance(s, StepOutcome{Passed: false, Feedback: "review finding"}, cfg)
	if err != nil || s.Phase != config.PhaseImplement || s.Iteration != 2 || s.PhaseIteration(config.PhaseReview) != 1 {
		t.Fatalf("expected loopback to implement (iter 2, review=1), got %+v, err=%v", s, err)
	}

	// 2. Implement passes -> advances to Review
	s, err = Advance(s, StepOutcome{Passed: true}, cfg)
	if err != nil || s.Phase != config.PhaseReview {
		t.Fatalf("expected advance to review, got %+v, err=%v", s, err)
	}

	// 3. Review passes -> advances to Verify and review counter resets to 0 while Iteration stays 2
	s, err = Advance(s, StepOutcome{Passed: true}, cfg)
	if err != nil || s.Phase != config.PhaseVerify || s.PhaseIteration(config.PhaseReview) != 0 || s.Iteration != 2 {
		t.Fatalf("expected verify with review=0 and iteration=2, got %+v, err=%v", s, err)
	}

	// 4. Verify fails 1st time -> loopback to Implement (Iteration=3, verify=1)
	s, err = Advance(s, StepOutcome{Passed: false, Feedback: "unit test failed"}, cfg)
	if err != nil || s.Phase != config.PhaseImplement || s.Iteration != 3 || s.PhaseIteration(config.PhaseVerify) != 1 {
		t.Fatalf("expected loopback to implement (iter 3, verify=1), got %+v, err=%v", s, err)
	}

	// 5. Implement -> Review passes -> Verify counter MUST remain 1!
	s, err = Advance(s, StepOutcome{Passed: true}, cfg)
	if err != nil || s.Phase != config.PhaseReview {
		t.Fatalf("expected advance to review, got %+v, err=%v", s, err)
	}

	s, err = Advance(s, StepOutcome{Passed: true}, cfg)
	if err != nil || s.Phase != config.PhaseVerify || s.PhaseIteration(config.PhaseVerify) != 1 || s.PhaseIteration(config.PhaseReview) != 0 {
		t.Fatalf("expected verify with verify=1 and review=0, got %+v, err=%v", s, err)
	}

	// 6. Verify fails 2nd time in its phase budget -> should fail because verify reaches MaxIterations (2)
	s, err = Advance(s, StepOutcome{Passed: false, Feedback: "unit test failed again"}, cfg)
	if err != nil || s.Status != StatusFailed || s.PhaseIteration(config.PhaseVerify) != 2 {
		t.Fatalf("expected failed status when verify reaches max_iterations, got %+v, err=%v", s, err)
	}

	if s.Iteration != 3 {
		t.Fatalf("expected iteration to remain 3 on terminal failure, got %d", s.Iteration)
	}
}

func TestAdvanceSpecWaitForApproval(t *testing.T) {
	cfg := config.Default()
	s := RunState{
		ID:            "run-3",
		Phase:         config.PhaseSpec,
		Status:        StatusRunning,
		MaxIterations: 5,
	}

	waiting, err := Advance(s, StepOutcome{Passed: true, WaitForApproval: true}, cfg)
	if err != nil || waiting.Status != StatusWaiting || waiting.Phase != config.PhaseSpec {
		t.Fatalf("expected waiting_approval in spec, got %+v, err=%v", waiting, err)
	}

	approved, err := Advance(waiting, StepOutcome{Passed: true}, cfg)
	if err != nil || approved.Status != StatusRunning || approved.Phase != config.PhaseImplement {
		t.Fatalf("expected implement after approval, got %+v, err=%v", approved, err)
	}
}

func TestRunStateValidateAndTerminal(t *testing.T) {
	valid := RunState{ID: "run-1", WorkDir: "/tmp/repo", Phase: config.PhaseSpec, Status: StatusRunning}
	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid run state, got %v", err)
	}

	if valid.IsTerminal() {
		t.Fatalf("expected running state not to be terminal")
	}

	if err := (RunState{WorkDir: "/tmp/repo", Phase: config.PhaseSpec}).Validate(); err == nil {
		t.Fatalf("expected error for missing id")
	}

	if err := (RunState{ID: "run-1", Phase: config.PhaseSpec}).Validate(); err == nil {
		t.Fatalf("expected error for missing work_dir")
	}

	if err := (RunState{ID: "run-1", WorkDir: "/tmp/repo", Phase: "invalid"}).Validate(); err == nil {
		t.Fatalf("expected error for invalid phase")
	}

	if !(RunState{Status: StatusCompleted}).IsTerminal() {
		t.Fatalf("expected completed state to be terminal")
	}

	if !(RunState{Status: StatusFailed}).IsTerminal() {
		t.Fatalf("expected failed state to be terminal")
	}
}

func TestAdvanceVerifyFatalAbort(t *testing.T) {
	cfg := config.Default()
	state := RunState{
		ID:            "run-fatal",
		WorkDir:       "/tmp/repo",
		Phase:         config.PhaseVerify,
		Status:        StatusRunning,
		Iteration:     1,
		MaxIterations: 5,
	}

	next, err := Advance(state, StepOutcome{
		Passed:   false,
		Feedback: "command not found (exit code 127)",
		Fatal:    true,
	}, cfg)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}

	if next.Status != StatusFailed {
		t.Fatalf("expected StatusFailed, got %s", next.Status)
	}

	if next.Iteration != 1 {
		t.Fatalf("expected Iteration to remain 1, got %d", next.Iteration)
	}

	if next.LastError != "command not found (exit code 127)" {
		t.Fatalf("unexpected LastError: %q", next.LastError)
	}
}

func TestAdvanceVerifyDuplicateFingerprintAbortAndReset(t *testing.T) {
	cfg := config.Default()
	state := RunState{
		ID:            "run-dup",
		WorkDir:       "/tmp/repo",
		Phase:         config.PhaseVerify,
		Status:        StatusRunning,
		Iteration:     1,
		MaxIterations: 5,
	}

	// First failure records fingerprint and loops back to implement.
	next, err := Advance(state, StepOutcome{
		Passed:            false,
		Feedback:          "test A failed",
		VerifyFingerprint: "fp-1",
	}, cfg)
	if err != nil {
		t.Fatalf("Advance 1: %v", err)
	}

	if next.Status != StatusRunning || next.Phase != config.PhaseImplement {
		t.Fatalf("expected loop back to implement, got status=%s phase=%s", next.Status, next.Phase)
	}

	if next.LastVerifyFingerprint != "fp-1" {
		t.Fatalf("expected LastVerifyFingerprint=fp-1, got %q", next.LastVerifyFingerprint)
	}

	// Different fingerprint replaces LastVerifyFingerprint and continues looping.
	next.Phase = config.PhaseVerify

	next, err = Advance(next, StepOutcome{
		Passed:            false,
		Feedback:          "test B failed",
		VerifyFingerprint: "fp-2",
	}, cfg)
	if err != nil {
		t.Fatalf("Advance 2: %v", err)
	}

	if next.Status != StatusRunning || next.Phase != config.PhaseImplement {
		t.Fatalf("expected loop back to implement on new fingerprint, got status=%s phase=%s", next.Status, next.Phase)
	}

	if next.LastVerifyFingerprint != "fp-2" {
		t.Fatalf("expected LastVerifyFingerprint=fp-2, got %q", next.LastVerifyFingerprint)
	}

	// Consecutive identical fingerprint aborts immediately.
	next.Phase = config.PhaseVerify

	aborted, err := Advance(next, StepOutcome{
		Passed:            false,
		Feedback:          "test B failed again",
		VerifyFingerprint: "fp-2",
	}, cfg)
	if err != nil {
		t.Fatalf("Advance 3: %v", err)
	}

	if aborted.Status != StatusFailed {
		t.Fatalf("expected StatusFailed on consecutive duplicate fingerprint, got %s", aborted.Status)
	}

	if aborted.LastError == "" {
		t.Fatalf("expected diagnostic LastError on duplicate abort")
	}

	// PrepareResume clears LastVerifyFingerprint.
	resumed := PrepareResume(aborted, config.PhaseVerify, "")
	if resumed.LastVerifyFingerprint != "" {
		t.Fatalf("expected PrepareResume to clear LastVerifyFingerprint, got %q", resumed.LastVerifyFingerprint)
	}

	// Passing verify clears LastVerifyFingerprint.
	next.LastVerifyFingerprint = "fp-2"
	next.Phase = config.PhaseVerify

	passed, err := Advance(next, StepOutcome{Passed: true}, cfg)
	if err != nil {
		t.Fatalf("Advance pass: %v", err)
	}

	if passed.LastVerifyFingerprint != "" {
		t.Fatalf("expected passing verify to clear LastVerifyFingerprint, got %q", passed.LastVerifyFingerprint)
	}
}
