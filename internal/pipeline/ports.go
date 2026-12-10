package pipeline

import (
	"context"
	"time"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/engine"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
)

type StepRecord struct {
	RunID      string
	Phase      config.PhaseName
	Harness    string
	Agent      string
	Model      string
	Effort     string
	Mode       string
	Commands   []string
	Iteration  int
	Status     string
	Feedback   string
	LogPath    string
	OutputTail string
	StartedAt  time.Time
	DurationMs int64
}

type VerifyResult struct {
	Passed             bool
	ExitCode           int
	LogPath            string
	OutputTail         string
	FailureSummary     string
	FailureFingerprint string
}

type FinalizeResult struct {
	Output string
}

type RunStore interface {
	SaveRun(run engine.RunState) error
	SaveStep(step StepRecord) (int64, error)
	AppendEvent(runID string, ev harness.Event) error
}

type HarnessProvider interface {
	Get(name string) (harness.Adapter, error)
}

type VerifyToolEvent struct {
	Kind       string
	Index      int
	Total      int
	Command    string
	ToolName   string
	ToolArgs   string
	Passed     bool
	ExitCode   int
	DurationMS int64
}

type Verifier interface {
	Run(ctx context.Context, workDir, runID string, iteration int, cmds []string, onEvent func(VerifyToolEvent)) (VerifyResult, error)
}

type Finalizer interface {
	Run(ctx context.Context, workDir, planPath, mode, commitMessage string, excludePaths ...string) (FinalizeResult, error)
}

type WorktreeResolver interface {
	Discover(repoDir, branch string) (string, error)
	DiscoverAny(repoDir string) (workDir, branch string, err error)
}
