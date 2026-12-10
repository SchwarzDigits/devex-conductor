package adapters

import (
	"context"

	"github.com/SchwarzDigits/devex-conductor/internal/engine"
	"github.com/SchwarzDigits/devex-conductor/internal/finalize"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
	"github.com/SchwarzDigits/devex-conductor/internal/pipeline"
	"github.com/SchwarzDigits/devex-conductor/internal/store"
	"github.com/SchwarzDigits/devex-conductor/internal/verify"
	"github.com/SchwarzDigits/devex-conductor/internal/worktree"
)

var (
	_ pipeline.RunStore         = (*StoreAdapter)(nil)
	_ pipeline.Verifier         = (*VerifyAdapter)(nil)
	_ pipeline.Finalizer        = (*FinalizeAdapter)(nil)
	_ pipeline.WorktreeResolver = (*WorktreeAdapter)(nil)
)

type StoreAdapter struct {
	store *store.Store
}

func NewStoreAdapter(st *store.Store) *StoreAdapter {
	return &StoreAdapter{store: st}
}

func (a *StoreAdapter) SaveRun(run engine.RunState) error {
	return a.store.SaveRun(run)
}

func (a *StoreAdapter) SaveStep(step pipeline.StepRecord) (int64, error) {
	return a.store.SaveStep(store.StepRecord{
		RunID:      step.RunID,
		Phase:      step.Phase,
		Harness:    step.Harness,
		Agent:      step.Agent,
		Model:      step.Model,
		Effort:     step.Effort,
		Mode:       step.Mode,
		Commands:   step.Commands,
		Iteration:  step.Iteration,
		Status:     step.Status,
		Feedback:   step.Feedback,
		LogPath:    step.LogPath,
		OutputTail: step.OutputTail,
		StartedAt:  step.StartedAt,
		DurationMs: step.DurationMs,
	})
}

func (a *StoreAdapter) AppendEvent(runID string, ev harness.Event) error {
	return a.store.AppendEvent(runID, ev)
}

type VerifyAdapter struct{}

func NewVerifyAdapter() *VerifyAdapter {
	return &VerifyAdapter{}
}

func (a *VerifyAdapter) Run(ctx context.Context, workDir, runID string, iteration int, cmds []string, onEvent func(pipeline.VerifyToolEvent)) (pipeline.VerifyResult, error) {
	var observer func(verify.ToolEvent)
	if onEvent != nil {
		observer = func(ev verify.ToolEvent) {
			onEvent(pipeline.VerifyToolEvent{
				Kind:       string(ev.Kind),
				Index:      ev.Index,
				Total:      ev.Total,
				Command:    ev.Command,
				ToolName:   ev.ToolName,
				ToolArgs:   ev.ToolArgs,
				Passed:     ev.Passed,
				ExitCode:   ev.ExitCode,
				DurationMS: ev.DurationMS,
			})
		}
	}

	res, err := verify.RunWithObserver(ctx, workDir, runID, iteration, cmds, observer)
	if err != nil {
		return pipeline.VerifyResult{}, err
	}

	return pipeline.VerifyResult{
		Passed:             res.Passed,
		ExitCode:           res.ExitCode,
		LogPath:            res.LogPath,
		OutputTail:         res.OutputTail,
		FailureSummary:     res.FailureSummary(),
		FailureFingerprint: res.FailureFingerprint,
	}, nil
}

type FinalizeAdapter struct{}

func NewFinalizeAdapter() *FinalizeAdapter {
	return &FinalizeAdapter{}
}

func (a *FinalizeAdapter) Run(ctx context.Context, workDir, planPath, mode, commitMessage string, excludePaths ...string) (pipeline.FinalizeResult, error) {
	res, err := finalize.Run(ctx, workDir, planPath, finalize.Mode(mode), commitMessage, excludePaths...)
	if err != nil {
		return pipeline.FinalizeResult{}, err
	}

	return pipeline.FinalizeResult{Output: res.Output}, nil
}

type WorktreeAdapter struct{}

func NewWorktreeAdapter() *WorktreeAdapter {
	return &WorktreeAdapter{}
}

func (a *WorktreeAdapter) Discover(repoDir, branch string) (string, error) {
	return worktree.Discover(repoDir, branch)
}

func (a *WorktreeAdapter) DiscoverAny(repoDir string) (string, string, error) {
	return worktree.DiscoverAny(repoDir)
}

func NewExecuteWorkflowUseCase(st *store.Store, reg *harness.Registry) *pipeline.ExecuteWorkflowUseCase {
	return pipeline.NewExecuteWorkflowUseCase(
		NewStoreAdapter(st),
		reg,
		NewVerifyAdapter(),
		NewFinalizeAdapter(),
		NewWorktreeAdapter(),
	)
}
