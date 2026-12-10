package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
)

type Status string

const (
	StatusPending   Status = "pending"
	StatusRunning   Status = "running"
	StatusWaiting   Status = "waiting_approval"
	StatusCompleted Status = "completed"
	StatusFailed    Status = "failed"
)

type RunState struct {
	ID                    string                   `json:"id"`
	Title                 string                   `json:"title,omitempty"`
	ProjectID             string                   `json:"project_id,omitempty"`
	ProjectName           string                   `json:"project_name,omitempty"`
	RepoDir               string                   `json:"repo_dir"`
	WorkDir               string                   `json:"work_dir"`
	Branch                string                   `json:"branch"`
	PlanPath              string                   `json:"plan_path,omitempty"`
	SpecRefining          bool                     `json:"spec_refining,omitempty"`
	ADRPaths              []string                 `json:"adr_paths,omitempty"`
	CreatedArtifacts      []string                 `json:"created_artifacts,omitempty"`
	Phase                 config.PhaseName         `json:"phase"`
	Status                Status                   `json:"status"`
	Iteration             int                      `json:"iteration"`
	PhaseIterations       map[config.PhaseName]int `json:"phase_iterations,omitempty"`
	MaxIterations         int                      `json:"max_iterations"`
	Feedback              string                   `json:"feedback,omitempty"`
	LastError             string                   `json:"last_error,omitempty"`
	LastVerifyFingerprint string                   `json:"last_verify_fingerprint,omitempty"`
	UserPromptSample      string                   `json:"user_prompt_sample,omitempty"`
}

func SummarizePromptSample(prompt string) string {
	fields := strings.Fields(prompt)
	if len(fields) == 0 {
		return ""
	}

	joined := strings.Join(fields, " ")

	runes := []rune(joined)
	if len(runes) > 200 {
		return string(runes[:200])
	}

	return joined
}

func (r RunState) PhaseIteration(phase config.PhaseName) int {
	if r.PhaseIterations == nil {
		return 0
	}

	return r.PhaseIterations[phase]
}

func clonePhaseIterations(m map[config.PhaseName]int) map[config.PhaseName]int {
	if len(m) == 0 {
		return nil
	}

	cp := make(map[config.PhaseName]int, len(m))
	for k, v := range m {
		if v > 0 {
			cp[k] = v
		}
	}

	if len(cp) == 0 {
		return nil
	}

	return cp
}

func (r RunState) Validate() error {
	if r.ID == "" {
		return fmt.Errorf("run id is required")
	}

	if r.WorkDir == "" {
		return fmt.Errorf("work_dir is required")
	}

	switch r.Phase {
	case config.PhaseSpec, config.PhaseImplement, config.PhaseReview, config.PhaseVerify, config.PhaseCoverage, config.PhaseFinalize, config.PhaseDeliver:
	case config.PhaseMetadata:
		return fmt.Errorf("unknown phase %q", r.Phase)
	default:
		return fmt.Errorf("unknown phase %q", r.Phase)
	}

	return nil
}

func (r RunState) IsTerminal() bool {
	return r.Status == StatusCompleted || r.Status == StatusFailed
}

type StepOutcome struct {
	Passed            bool
	Feedback          string
	WaitForApproval   bool
	Fatal             bool
	VerifyFingerprint string
}

// Advance computes the next RunState deterministically from the current state and step outcome.
func Advance(state RunState, outcome StepOutcome, cfg config.Config) (RunState, error) {
	next := state

	maxIter := state.MaxIterations
	if maxIter <= 0 {
		maxIter = cfg.MaxIterations
	}

	if maxIter <= 0 {
		maxIter = 5
	}

	switch state.Phase {
	case config.PhaseSpec:
		if !outcome.Passed {
			next.Status = StatusFailed
			next.LastError = outcome.Feedback

			return next, nil
		}

		if outcome.WaitForApproval {
			next.Status = StatusWaiting

			return next, nil
		}

		next.Phase = config.PhaseImplement
		next.Status = StatusRunning
		next.Iteration = 1
		next.PhaseIterations = nil
		next.Feedback = ""
		next.LastVerifyFingerprint = ""
		next.SpecRefining = false

		return next, nil

	case config.PhaseImplement:
		if !outcome.Passed {
			next.Status = StatusFailed
			next.LastError = outcome.Feedback

			return next, nil
		}

		next.Feedback = ""

		next.Phase = nextEnabledAfterImplement(cfg)
		if next.Phase == "" {
			next.Status = StatusCompleted
		} else {
			next.Status = StatusRunning
		}

		return next, nil

	case config.PhaseReview:
		if outcome.Passed {
			next.Feedback = ""
			next.Phase = nextEnabledAfterReview(cfg)

			next.PhaseIterations = resetPhaseIteration(next.PhaseIterations, config.PhaseReview)
			if next.Phase == "" {
				next.Status = StatusCompleted
			} else {
				next.Status = StatusRunning
			}

			return next, nil
		}

		return loopBackToImplement(next, outcome.Feedback, maxIter), nil

	case config.PhaseVerify:
		if outcome.Passed {
			next.Feedback = ""
			next.LastVerifyFingerprint = ""
			next.Phase = nextEnabledAfterVerify(cfg)

			next.PhaseIterations = resetPhaseIteration(next.PhaseIterations, config.PhaseVerify)
			if next.Phase == "" {
				next.Status = StatusCompleted
			} else {
				next.Status = StatusRunning
			}

			return next, nil
		}

		if outcome.Fatal {
			next.Status = StatusFailed
			next.LastError = outcome.Feedback

			return next, nil
		}

		if outcome.VerifyFingerprint != "" && state.LastVerifyFingerprint != "" && outcome.VerifyFingerprint == state.LastVerifyFingerprint {
			next.Status = StatusFailed
			next.LastError = fmt.Sprintf("verify failed consecutively with identical output (possible tool or config misconfiguration): %s", outcome.Feedback)

			return next, nil
		}

		next.LastVerifyFingerprint = outcome.VerifyFingerprint

		return loopBackToImplement(next, outcome.Feedback, maxIter), nil

	case config.PhaseCoverage:
		if outcome.Passed {
			next.Feedback = ""
			next.Phase = nextEnabledAfterCoverage(cfg)

			next.PhaseIterations = resetPhaseIteration(next.PhaseIterations, config.PhaseCoverage)
			if next.Phase == "" {
				next.Status = StatusCompleted
			} else {
				next.Status = StatusRunning
			}

			return next, nil
		}

		return loopBackToImplement(next, outcome.Feedback, maxIter), nil

	case config.PhaseFinalize, config.PhaseDeliver:
		if !outcome.Passed {
			next.Status = StatusFailed
			next.LastError = outcome.Feedback

			return next, nil
		}

		next.Status = StatusCompleted

		return next, nil

	case config.PhaseMetadata:
		return state, fmt.Errorf("unknown phase %q", state.Phase)

	default:
		return state, fmt.Errorf("unknown phase %q", state.Phase)
	}
}

func resetPhaseIteration(m map[config.PhaseName]int, phase config.PhaseName) map[config.PhaseName]int {
	cp := clonePhaseIterations(m)
	if cp == nil {
		return nil
	}

	delete(cp, phase)

	if len(cp) == 0 {
		return nil
	}

	return cp
}

func loopBackToImplement(state RunState, feedback string, maxIter int) RunState {
	cp := clonePhaseIterations(state.PhaseIterations)
	if cp == nil {
		cp = make(map[config.PhaseName]int)
	}

	count := cp[state.Phase] + 1
	cp[state.Phase] = count

	state.PhaseIterations = cp
	if count >= maxIter {
		state.Status = StatusFailed
		state.LastError = fmt.Sprintf("max_iterations (%d) reached for phase %s: %s", maxIter, state.Phase, feedback)

		return state
	}

	if state.Iteration <= 0 {
		state.Iteration = 1
	}

	state.Iteration++
	state.Phase = config.PhaseImplement
	state.Status = StatusRunning
	state.Feedback = feedback

	return state
}

func nextEnabledAfterImplement(cfg config.Config) config.PhaseName {
	if cfg.Phases[config.PhaseReview].IsEnabled(true) {
		return config.PhaseReview
	}

	return nextEnabledAfterReview(cfg)
}

func nextEnabledAfterReview(cfg config.Config) config.PhaseName {
	if cfg.Phases[config.PhaseVerify].IsEnabled(true) {
		return config.PhaseVerify
	}

	return nextEnabledAfterVerify(cfg)
}

func nextEnabledAfterVerify(cfg config.Config) config.PhaseName {
	if cfg.Phases[config.PhaseCoverage].IsEnabled(false) {
		return config.PhaseCoverage
	}

	return nextEnabledAfterCoverage(cfg)
}

func nextEnabledAfterCoverage(cfg config.Config) config.PhaseName {
	finalizeCfg := cfg.Phases[config.PhaseFinalize]
	if finalizeCfg.IsEnabled(true) && finalizeCfg.Mode != "none" {
		return config.PhaseFinalize
	}

	return ""
}

// PrepareResume resets failure state and iteration budget when resuming a run.
func PrepareResume(state RunState, from config.PhaseName, note string) RunState {
	if from != "" {
		state.Phase = from
	}

	if note != "" {
		state.Feedback = note
	}

	if state.Status == StatusFailed || (state.MaxIterations > 0 && state.PhaseIteration(state.Phase) >= state.MaxIterations) {
		state.Iteration = 1
	}

	state.PhaseIterations = nil
	state.LastError = ""
	state.LastVerifyFingerprint = ""
	state.SpecRefining = false
	state.Status = StatusRunning

	return state
}

// AddCreatedArtifacts normalizes, filters, and appends newly created plan/review paths.
func (r *RunState) AddCreatedArtifacts(paths ...string) {
	for _, p := range paths {
		norm := filepath.ToSlash(filepath.Clean(strings.TrimSpace(p)))
		if !strings.HasSuffix(norm, ".md") {
			continue
		}

		if !strings.HasPrefix(norm, "docs/plans/") && !strings.HasPrefix(norm, "docs/reviews/") {
			continue
		}

		if !slices.Contains(r.CreatedArtifacts, norm) {
			r.CreatedArtifacts = append(r.CreatedArtifacts, norm)
		}
	}
}
