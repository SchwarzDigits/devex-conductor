package pipeline

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/engine"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
)

var (
	verdictPassRe = regexp.MustCompile(`(?im)^\s*(?:[-*#>]+\s*)?VERDICT:\s*PASS\b`)
	verdictFailRe = regexp.MustCompile(`(?im)^\s*(?:[-*#>]+\s*)?VERDICT:\s*FAIL\b`)
)

type ExecuteWorkflowFunc func(ctx context.Context, run engine.RunState, cfg config.Config, emit func(harness.Event)) (engine.RunState, error)

type ExecuteWorkflowUseCase struct {
	store     RunStore
	harnesses HarnessProvider
	verifier  Verifier
	finalizer Finalizer
	worktrees WorktreeResolver
}

func NewExecuteWorkflowUseCase(
	store RunStore,
	harnesses HarnessProvider,
	verifier Verifier,
	finalizer Finalizer,
	worktrees WorktreeResolver,
) *ExecuteWorkflowUseCase {
	return &ExecuteWorkflowUseCase{
		store:     store,
		harnesses: harnesses,
		verifier:  verifier,
		finalizer: finalizer,
		worktrees: worktrees,
	}
}

// ParseVerdict evaluates review/coverage assistant output for an explicit VERDICT: PASS or FAIL.
func ParseVerdict(text string) (passed bool, feedback string) {
	if p, fb, found := parseExplicitVerdict(text); found {
		return p, fb
	}

	trimmed := strings.TrimSpace(text)
	if len(trimmed) > 2000 {
		trimmed = "...(truncated)...\n" + trimmed[len(trimmed)-2000:]
	}

	return false, "missing explicit VERDICT: PASS or VERDICT: FAIL in phase output:\n" + trimmed
}

func parseExplicitVerdict(text string) (passed bool, feedback string, found bool) {
	trimmed := strings.TrimSpace(text)
	if verdictFailRe.MatchString(trimmed) {
		loc := verdictFailRe.FindStringIndex(trimmed)

		return false, strings.TrimSpace(trimmed[loc[0]:]), true
	}

	if verdictPassRe.MatchString(trimmed) {
		return true, "", true
	}

	return false, "", false
}

// DiscoverReviews locates all review markdown files in docs/reviews/ sorted by name.
func DiscoverReviews(workDir string) []string {
	if workDir == "" {
		return nil
	}

	reviewsDir := filepath.Join(workDir, "docs", "reviews")

	entries, err := os.ReadDir(reviewsDir)
	if err != nil {
		return nil
	}

	var paths []string

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}

		paths = append(paths, filepath.ToSlash(filepath.Join("docs", "reviews", e.Name())))
	}

	sort.Strings(paths)

	return paths
}

// SnapshotArtifacts returns the set of .md files currently in docs/plans/ and docs/reviews/.
func SnapshotArtifacts(workDir string) map[string]struct{} {
	out := make(map[string]struct{})
	if workDir == "" {
		return out
	}

	for _, sub := range []string{"plans", "reviews"} {
		dir := filepath.Join(workDir, "docs", sub)

		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}

		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}

			out[filepath.ToSlash(filepath.Join("docs", sub, e.Name()))] = struct{}{}
		}
	}

	return out
}

// DiffNewArtifacts returns sorted artifact paths present in after but not in before.
func DiffNewArtifacts(before, after map[string]struct{}) []string {
	var diff []string

	for p := range after {
		if _, ok := before[p]; !ok {
			diff = append(diff, p)
		}
	}

	sort.Strings(diff)

	return diff
}

// DiscoverUntrackedArtifacts returns untracked .md files in docs/plans/ and docs/reviews/.
func DiscoverUntrackedArtifacts(workDir string) []string {
	if workDir == "" {
		return nil
	}

	out, err := exec.Command("git", "-C", workDir, "status", "--porcelain", "-uall", "--", "docs/plans", "docs/reviews").Output()
	if err != nil {
		return nil
	}

	var paths []string

	for line := range strings.SplitSeq(string(out), "\n") {
		if len(line) < 4 || !strings.HasPrefix(line, "?? ") {
			continue
		}

		p := strings.TrimSpace(line[3:])
		p = strings.Trim(p, "\"")

		p = filepath.ToSlash(filepath.Clean(p))
		if !strings.HasSuffix(p, ".md") {
			continue
		}

		if strings.HasPrefix(p, "docs/plans/") || strings.HasPrefix(p, "docs/reviews/") {
			paths = append(paths, p)
		}
	}

	sort.Strings(paths)

	return paths
}

// DiscoverArtifacts locates the newest plan in docs/plans/ and all ADRs in docs/adr/.
func DiscoverArtifacts(workDir string) (planPath string, adrPaths []string) {
	plansDir := filepath.Join(workDir, "docs", "plans")
	if entries, err := os.ReadDir(plansDir); err == nil {
		var newestTime time.Time

		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}

			info, err := e.Info()
			if err != nil {
				continue
			}

			if planPath == "" || info.ModTime().After(newestTime) {
				newestTime = info.ModTime()
				planPath = filepath.ToSlash(filepath.Join("docs", "plans", e.Name()))
			}
		}
	}

	adrDir := filepath.Join(workDir, "docs", "adr")
	if entries, err := os.ReadDir(adrDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}

			adrPaths = append(adrPaths, filepath.ToSlash(filepath.Join("docs", "adr", e.Name())))
		}

		sort.Strings(adrPaths)
	}

	return planPath, adrPaths
}

// Execute runs the workflow loop from run.Phase until completion, waiting_approval, or failure.
func (uc *ExecuteWorkflowUseCase) Execute(ctx context.Context, run engine.RunState, cfg config.Config, emit func(harness.Event)) (engine.RunState, error) {
	if err := run.Validate(); err != nil {
		return run, err
	}

	if run.RepoDir != "" && filepath.Clean(run.WorkDir) == filepath.Clean(run.RepoDir) {
		return run, fmt.Errorf("work_dir %q cannot equal primary repo_dir %q; isolated worktree required", run.WorkDir, run.RepoDir)
	}

	record := func(ev harness.Event) {
		if ev.Timestamp.IsZero() {
			ev.Timestamp = time.Now().UTC()
		}

		if uc.store != nil {
			_ = uc.store.AppendEvent(run.ID, ev)
		}

		if emit != nil {
			emit(ev)
		}
	}

	for run.Status == engine.StatusRunning {
		if ctx.Err() != nil {
			return run, ctx.Err()
		}

		stepStart := time.Now().UTC()

		var outcome engine.StepOutcome

		switch run.Phase {
		case config.PhaseVerify:
			if uc.verifier == nil {
				return run, fmt.Errorf("verifier port is not configured")
			}

			cmds := cfg.Phases[config.PhaseVerify].Commands
			stepCfg := &harness.StepConfig{
				Harness:  "go",
				Commands: slices.Clone(cmds),
			}
			record(harness.Event{Type: harness.EventStepStarted, Phase: config.PhaseVerify, Harness: "go", Timestamp: stepStart, Config: stepCfg})

			res, err := uc.verifier.Run(ctx, run.WorkDir, run.ID, run.Iteration, cmds, func(ev VerifyToolEvent) {
				switch ev.Kind {
				case "started":
					record(harness.Event{
						Type:      harness.EventToolCall,
						Phase:     config.PhaseVerify,
						Harness:   "go",
						Timestamp: time.Now().UTC(),
						ToolName:  ev.ToolName,
						ToolArgs:  ev.ToolArgs,
					})
				case "finished":
					durStr := formatVerifyDurationMS(ev.DurationMS)

					toolOut := fmt.Sprintf("passed (%s)", durStr)
					if !ev.Passed {
						toolOut = fmt.Sprintf("failed (exit %d, %s)", ev.ExitCode, durStr)
					}

					record(harness.Event{
						Type:      harness.EventToolResult,
						Phase:     config.PhaseVerify,
						Harness:   "go",
						Timestamp: time.Now().UTC(),
						ToolName:  ev.ToolName,
						ToolOut:   toolOut,
					})
				}
			})
			dur := time.Since(stepStart).Milliseconds()

			if err != nil {
				record(harness.Event{Type: harness.EventError, Phase: config.PhaseVerify, Harness: "go", Timestamp: time.Now().UTC(), Error: err.Error()})

				if uc.store != nil {
					_, _ = uc.store.SaveStep(StepRecord{
						RunID:      run.ID,
						Phase:      config.PhaseVerify,
						Harness:    "go",
						Commands:   slices.Clone(cmds),
						Iteration:  run.Iteration,
						Status:     "failed",
						Feedback:   err.Error(),
						StartedAt:  stepStart,
						DurationMs: dur,
					})
				}

				record(harness.Event{Type: harness.EventStepCompleted, Phase: config.PhaseVerify, Harness: "go", Timestamp: time.Now().UTC()})

				return run, err
			}

			if ctxErr := ctx.Err(); ctxErr != nil {
				record(harness.Event{Type: harness.EventStepCompleted, Phase: config.PhaseVerify, Harness: "go", Timestamp: time.Now().UTC()})

				return run, ctxErr
			}

			status := "passed"
			if !res.Passed {
				status = "failed"

				record(harness.Event{Type: harness.EventError, Phase: config.PhaseVerify, Harness: "go", Timestamp: time.Now().UTC(), Error: res.FailureSummary})
			}

			if uc.store != nil {
				_, _ = uc.store.SaveStep(StepRecord{
					RunID:      run.ID,
					Phase:      config.PhaseVerify,
					Harness:    "go",
					Commands:   slices.Clone(cmds),
					Iteration:  run.Iteration,
					Status:     status,
					Feedback:   res.FailureSummary,
					LogPath:    res.LogPath,
					OutputTail: res.OutputTail,
					StartedAt:  stepStart,
					DurationMs: dur,
				})
			}

			record(harness.Event{Type: harness.EventStepCompleted, Phase: config.PhaseVerify, Harness: "go", Timestamp: time.Now().UTC()})

			outcome = engine.StepOutcome{
				Passed:            res.Passed,
				Feedback:          res.FailureSummary,
				Fatal:             !res.Passed && (res.ExitCode == 126 || res.ExitCode == 127),
				VerifyFingerprint: res.FailureFingerprint,
			}

		case config.PhaseFinalize, config.PhaseDeliver:
			if uc.finalizer == nil {
				return run, fmt.Errorf("finalizer port is not configured")
			}

			finPC := cfg.Phases[config.PhaseFinalize]
			mode := finPC.Mode

			finHarness := finPC.Harness
			if mode != "none" && finHarness == "" {
				finHarness = "opencode"
			}

			stepCfg := &harness.StepConfig{
				Harness: finHarness,
				Agent:   finPC.Agent,
				Model:   finPC.Model,
				Effort:  finPC.Effort,
				Mode:    mode,
			}
			record(harness.Event{Type: harness.EventStepStarted, Phase: config.PhaseFinalize, Harness: "go", Timestamp: stepStart, Config: stepCfg})
			record(harness.Event{Type: harness.EventToolCall, Phase: config.PhaseFinalize, Harness: "go", Timestamp: stepStart, ToolName: "finalize", ToolArgs: mode})

			commitMsg := ""
			if mode != "none" && uc.harnesses != nil {
				commitMsg = uc.synthesizeCommitMessage(ctx, run, cfg)
			}

			var excludePaths []string
			if cfg.ShouldCleanupArtifacts() {
				excludePaths = run.CreatedArtifacts
			}

			res, err := uc.finalizer.Run(ctx, run.WorkDir, run.PlanPath, mode, commitMsg, excludePaths...)
			dur := time.Since(stepStart).Milliseconds()

			if err != nil {
				record(harness.Event{Type: harness.EventError, Phase: config.PhaseFinalize, Harness: "go", Timestamp: time.Now().UTC(), Error: err.Error()})
				record(harness.Event{Type: harness.EventStepCompleted, Phase: config.PhaseFinalize, Harness: "go", Timestamp: time.Now().UTC()})

				if uc.store != nil {
					_, _ = uc.store.SaveStep(StepRecord{
						RunID:      run.ID,
						Phase:      config.PhaseFinalize,
						Harness:    finHarness,
						Agent:      finPC.Agent,
						Model:      finPC.Model,
						Effort:     finPC.Effort,
						Mode:       mode,
						Iteration:  run.Iteration,
						Status:     "failed",
						Feedback:   err.Error(),
						StartedAt:  stepStart,
						DurationMs: dur,
					})
				}

				outcome = engine.StepOutcome{Passed: false, Feedback: err.Error()}
			} else {
				record(harness.Event{Type: harness.EventToolResult, Phase: config.PhaseFinalize, Harness: "go", Timestamp: time.Now().UTC(), ToolName: "finalize", ToolOut: res.Output})

				if res.Output != "" {
					record(harness.Event{Type: harness.EventTextDelta, Phase: config.PhaseFinalize, Harness: "go", Timestamp: time.Now().UTC(), Text: res.Output + "\n"})
				}

				record(harness.Event{Type: harness.EventStepCompleted, Phase: config.PhaseFinalize, Harness: "go", Timestamp: time.Now().UTC()})

				if uc.store != nil {
					_, _ = uc.store.SaveStep(StepRecord{
						RunID:      run.ID,
						Phase:      config.PhaseFinalize,
						Harness:    finHarness,
						Agent:      finPC.Agent,
						Model:      finPC.Model,
						Effort:     finPC.Effort,
						Mode:       mode,
						Iteration:  run.Iteration,
						Status:     "passed",
						OutputTail: res.Output,
						StartedAt:  stepStart,
						DurationMs: dur,
					})
				}

				outcome = engine.StepOutcome{Passed: true}
			}

		case config.PhaseMetadata, config.PhaseSpec, config.PhaseImplement, config.PhaseReview, config.PhaseCoverage:
			if uc.harnesses == nil {
				return run, fmt.Errorf("harness provider port is not configured")
			}

			beforeWorkDir := run.WorkDir
			beforeArtifacts := SnapshotArtifacts(beforeWorkDir)
			pc := cfg.Phases[run.Phase]

			hName := pc.Harness
			if hName == "" {
				hName = "opencode"
			}

			stepCfg := &harness.StepConfig{
				Harness: hName,
				Agent:   pc.Agent,
				Model:   pc.Model,
				Effort:  pc.Effort,
			}
			record(harness.Event{Type: harness.EventStepStarted, Phase: run.Phase, Harness: hName, Timestamp: stepStart, Config: stepCfg})

			saveFailedStep := func(feedback string) {
				if uc.store != nil {
					_, _ = uc.store.SaveStep(StepRecord{
						RunID:      run.ID,
						Phase:      run.Phase,
						Harness:    hName,
						Agent:      pc.Agent,
						Model:      pc.Model,
						Effort:     pc.Effort,
						Iteration:  run.Iteration,
						Status:     "failed",
						Feedback:   feedback,
						StartedAt:  stepStart,
						DurationMs: time.Since(stepStart).Milliseconds(),
					})
				}

				record(harness.Event{Type: harness.EventStepCompleted, Phase: run.Phase, Harness: hName, Timestamp: time.Now().UTC()})
			}

			adapter, err := uc.harnesses.Get(hName)
			if err != nil {
				saveFailedStep(err.Error())

				return run, err
			}

			sess, err := adapter.StartSession(ctx, harness.SessionRequest{
				Phase:    run.Phase,
				Agent:    pc.Agent,
				WorkDir:  run.WorkDir,
				Model:    pc.Model,
				Effort:   pc.Effort,
				PlanPath: run.PlanPath,
			})
			if err != nil {
				saveFailedStep(err.Error())

				return run, err
			}

			prompt := BuildPhasePrompt(run)

			evCh, err := adapter.SendMessage(ctx, sess.ID, prompt)
			if err != nil {
				_ = adapter.Close(ctx, sess.ID)

				saveFailedStep(err.Error())

				return run, err
			}

			passed := true

			var (
				errMsg  string
				textBuf strings.Builder
			)

			for ev := range evCh {
				if ev.Type == harness.EventStepStarted || ev.Type == harness.EventStepCompleted {
					continue
				}

				record(ev)

				if ev.Type == harness.EventTextDelta && ev.Text != "" {
					textBuf.WriteString(ev.Text)
				}

				if ev.Type == harness.EventError && ev.ToolName == "" {
					passed = false
					errMsg = ev.Error
				}
			}

			_ = adapter.Close(ctx, sess.ID)

			if ctxErr := ctx.Err(); ctxErr != nil {
				saveFailedStep(ctxErr.Error())

				return run, ctxErr
			}

			if run.Phase == config.PhaseReview || run.Phase == config.PhaseCoverage {
				if vPassed, vFeedback, found := parseExplicitVerdict(textBuf.String()); found {
					passed = vPassed
					errMsg = vFeedback
				} else if passed {
					passed, errMsg = ParseVerdict(textBuf.String())
				}
			}

			if run.Phase == config.PhaseSpec && passed {
				if run.RepoDir != "" && uc.worktrees != nil {
					if run.Branch != "" {
						if wt, err := uc.worktrees.Discover(run.RepoDir, run.Branch); err == nil {
							run.WorkDir = wt
						}
					} else if wt, br, err := uc.worktrees.DiscoverAny(run.RepoDir); err == nil {
						run.WorkDir = wt
						if br != "" {
							run.Branch = br
						}
					}
				}

				if run.PlanPath == "" || len(run.ADRPaths) == 0 {
					plan, adrs := DiscoverArtifacts(run.WorkDir)
					if run.PlanPath == "" && plan != "" {
						run.PlanPath = plan
					}

					if len(run.ADRPaths) == 0 && len(adrs) > 0 {
						run.ADRPaths = adrs
					}
				}
			}

			status := "passed"
			if !passed {
				status = "failed"
			}

			if uc.store != nil {
				_, _ = uc.store.SaveStep(StepRecord{
					RunID:      run.ID,
					Phase:      run.Phase,
					Harness:    hName,
					Agent:      pc.Agent,
					Model:      pc.Model,
					Effort:     pc.Effort,
					Iteration:  run.Iteration,
					Status:     status,
					Feedback:   errMsg,
					StartedAt:  stepStart,
					DurationMs: time.Since(stepStart).Milliseconds(),
				})
			}

			record(harness.Event{Type: harness.EventStepCompleted, Phase: run.Phase, Harness: hName, Timestamp: time.Now().UTC()})

			if run.WorkDir != beforeWorkDir {
				run.AddCreatedArtifacts(DiscoverUntrackedArtifacts(run.WorkDir)...)
			} else {
				run.AddCreatedArtifacts(DiffNewArtifacts(beforeArtifacts, SnapshotArtifacts(run.WorkDir))...)
			}

			outcome = engine.StepOutcome{Passed: passed, Feedback: errMsg}
		}

		next, err := engine.Advance(run, outcome, cfg)
		if err != nil {
			return run, err
		}

		if run.Phase == config.PhaseVerify && next.Status == engine.StatusFailed && (outcome.Fatal || (outcome.VerifyFingerprint != "" && outcome.VerifyFingerprint == run.LastVerifyFingerprint)) {
			record(harness.Event{
				Type:      harness.EventError,
				Phase:     config.PhaseVerify,
				Harness:   "go",
				Timestamp: time.Now().UTC(),
				Error:     next.LastError,
			})
		}

		run = next
		if uc.store != nil {
			if err := uc.store.SaveRun(run); err != nil {
				return run, err
			}
		}

		if run.Status == engine.StatusCompleted && cfg.ShouldCleanupArtifacts() {
			cleanupRunArtifacts(run, record)
		}
	}

	return run, nil
}

func cleanupRunArtifacts(run engine.RunState, record func(harness.Event)) {
	if len(run.CreatedArtifacts) == 0 || run.WorkDir == "" {
		return
	}

	plansDir := filepath.Clean(filepath.Join(run.WorkDir, "docs", "plans"))
	reviewsDir := filepath.Clean(filepath.Join(run.WorkDir, "docs", "reviews"))

	var (
		deleted  []string
		warnings []string
	)

	for _, rel := range run.CreatedArtifacts {
		target := filepath.Clean(filepath.Join(run.WorkDir, filepath.FromSlash(rel)))
		if !strings.HasPrefix(target, plansDir+string(filepath.Separator)) &&
			!strings.HasPrefix(target, reviewsDir+string(filepath.Separator)) {
			continue
		}

		if err := os.Remove(target); err != nil {
			if !os.IsNotExist(err) {
				warnings = append(warnings, fmt.Sprintf("%s: %v", rel, err))
			}

			continue
		}

		deleted = append(deleted, rel)
	}

	_ = os.Remove(reviewsDir)
	_ = os.Remove(plansDir)
	_ = os.Remove(filepath.Join(run.WorkDir, "docs"))

	if len(deleted) > 0 || len(warnings) > 0 {
		ts := time.Now().UTC()
		record(harness.Event{
			Type:      harness.EventToolCall,
			Phase:     run.Phase,
			Harness:   "go",
			Timestamp: ts,
			ToolName:  "cleanup",
			ToolArgs:  strings.Join(deleted, ", "),
		})

		out := fmt.Sprintf("deleted %d artifact(s): %s", len(deleted), strings.Join(deleted, ", "))
		if len(warnings) > 0 {
			out += "; warnings: " + strings.Join(warnings, "; ")
		}

		record(harness.Event{
			Type:      harness.EventToolResult,
			Phase:     run.Phase,
			Harness:   "go",
			Timestamp: time.Now().UTC(),
			ToolName:  "cleanup",
			ToolOut:   out,
		})
		record(harness.Event{
			Type:      harness.EventStepCompleted,
			Phase:     run.Phase,
			Harness:   "go",
			Timestamp: time.Now().UTC(),
		})
	}
}

func BuildPhasePrompt(run engine.RunState) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Execute phase %s.", run.Phase)

	if run.PlanPath != "" {
		fmt.Fprintf(&b, " Plan: %s.", run.PlanPath)
	}

	if len(run.ADRPaths) > 0 {
		fmt.Fprintf(&b, " ADRs: %s.", strings.Join(run.ADRPaths, ", "))
	}

	if reviews := DiscoverReviews(run.WorkDir); len(reviews) > 0 && (run.Phase == config.PhaseImplement || run.Phase == config.PhaseReview) {
		fmt.Fprintf(&b, " Reviews: %s.", strings.Join(reviews, ", "))
	}

	if run.Phase == config.PhaseSpec {
		if ctxFiles := DiscoverContextFiles(run.WorkDir); len(ctxFiles) > 0 {
			fmt.Fprintf(&b, " Context files: %s. Inspect relevant files in `.dxc/context/` with file-reading tools.", strings.Join(ctxFiles, ", "))
		}
	}

	if run.Feedback != "" {
		fmt.Fprintf(&b, "\n\nFeedback from previous step:\n%s", run.Feedback)
	}

	if run.Phase != config.PhaseSpec && strings.TrimSpace(run.UserPromptSample) != "" {
		fmt.Fprintf(&b, "\n\nWrite any user-facing summaries or messages in the same language as the user's request (sample: %q), while keeping code, comments, plans, ADRs, reviews, commit messages, PR descriptions, and VERDICT lines in American English.", run.UserPromptSample)
	}

	switch run.Phase {
	case config.PhaseReview:
		fmt.Fprintf(&b, "\n\nWrite detailed review findings to `docs/reviews/review-iter-%d.md` (if issues are found) and end your response with an explicit line: `VERDICT: PASS` or `VERDICT: FAIL` followed by a numbered list of findings.", max(run.Iteration, 1))
	case config.PhaseCoverage:
		b.WriteString("\n\nEnd your response with an explicit line: `VERDICT: PASS` or `VERDICT: FAIL` followed by a numbered list of findings.")
	case config.PhaseMetadata, config.PhaseSpec, config.PhaseImplement, config.PhaseVerify, config.PhaseFinalize, config.PhaseDeliver:
	}

	return b.String()
}

func DiscoverContextFiles(workDir string) []string {
	if strings.TrimSpace(workDir) == "" {
		return nil
	}

	contextDir := filepath.Join(workDir, ".dxc", "context")

	entries, err := os.ReadDir(contextDir)
	if err != nil {
		return nil
	}

	var files []string

	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}

		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}

		files = append(files, ".dxc/context/"+entry.Name())
	}

	sort.Strings(files)

	return files
}

func (uc *ExecuteWorkflowUseCase) synthesizeCommitMessage(ctx context.Context, run engine.RunState, cfg config.Config) string {
	finCfg := cfg.Phases[config.PhaseFinalize]

	harnessName := finCfg.Harness
	if harnessName == "" {
		harnessName = "opencode"
	}

	effort := finCfg.Effort
	if effort == "" {
		effort = "low"
	}

	h, err := uc.harnesses.Get(harnessName)
	if err != nil {
		return ""
	}

	var prompt strings.Builder
	prompt.WriteString("Synthesize a concise Git commit message in American English for the changes in this repository.\n")

	if run.PlanPath != "" {
		fmt.Fprintf(&prompt, "Read the approved plan at %s and inspect relevant workspace files in read-only mode.\n", run.PlanPath)
	} else {
		prompt.WriteString("Inspect relevant workspace files in read-only mode.\n")
	}

	prompt.WriteString("Do NOT narrate intermediate steps or tool calls.\n")
	prompt.WriteString("Rules:\n")
	prompt.WriteString("1. Use the Conventional Commits specification (e.g., feat:, fix:, refactor:) in the present tense.\n")
	prompt.WriteString("2. Do NOT use Markdown formatting (no backticks, bold, headings, or code fences).\n")
	prompt.WriteString("3. Keep the subject on one line within 72 characters.\n")
	prompt.WriteString("4. Wrap body paragraphs at 72 characters on word boundaries, separated by single blank lines.\n")
	prompt.WriteString("5. Do NOT include implementation checklist items or enumerate changed files.\n")
	prompt.WriteString("6. Return ONLY the plain-text commit message and nothing else.")

	sess, err := h.StartSession(ctx, harness.SessionRequest{
		Phase:    config.PhaseFinalize,
		WorkDir:  run.WorkDir,
		PlanPath: run.PlanPath,
		Model:    finCfg.Model,
		Agent:    finCfg.Agent,
		Effort:   effort,
	})
	if err != nil {
		return ""
	}
	defer func() { _ = h.Close(ctx, sess.ID) }()

	events, err := h.SendMessage(ctx, sess.ID, prompt.String())
	if err != nil {
		return ""
	}

	var out strings.Builder

	for ev := range events {
		switch ev.Type {
		case harness.EventToolCall, harness.EventToolResult:
			out.Reset()
		case harness.EventTextDelta:
			out.WriteString(ev.Text)
		case harness.EventError:
			return ""
		case harness.EventStepStarted, harness.EventStepCompleted, harness.EventThinking, harness.EventMessageComplete, harness.EventTokenUsage:
		}
	}

	return strings.TrimSpace(out.String())
}

func formatVerifyDurationMS(ms int64) string {
	if ms < 0 {
		ms = 0
	}

	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}

	return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
}
