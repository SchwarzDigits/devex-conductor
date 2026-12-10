package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/SchwarzDigits/devex-conductor/internal/adapters"
	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/engine"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
	"github.com/SchwarzDigits/devex-conductor/internal/harness/claude"
	"github.com/SchwarzDigits/devex-conductor/internal/harness/codex"
	"github.com/SchwarzDigits/devex-conductor/internal/harness/opencode"
	"github.com/SchwarzDigits/devex-conductor/internal/harness/pi"
	"github.com/SchwarzDigits/devex-conductor/internal/pipeline"
	"github.com/SchwarzDigits/devex-conductor/internal/server"
	"github.com/SchwarzDigits/devex-conductor/internal/store"
	"github.com/SchwarzDigits/devex-conductor/internal/verify"
	"github.com/SchwarzDigits/devex-conductor/internal/workspace"
	"github.com/SchwarzDigits/devex-conductor/internal/worktree"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	subcmd := os.Args[1]
	args := os.Args[2:]

	var err error

	switch subcmd {
	case "run":
		err = cmdRun(args)
	case "resume":
		err = cmdResume(args)
	case "verify":
		err = cmdVerify(args)
	case "status":
		err = cmdStatus(args)
	case "init":
		err = cmdInit(args)
	case "serve":
		err = cmdServe(args)
	default:
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "dxc %s: %v\n", subcmd, err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, "Usage: dxc <run|resume|verify|status|init|serve> [flags]")
}

func defaultRegistry() *harness.Registry {
	reg := harness.NewRegistry()
	reg.Register(opencode.New())
	reg.Register(claude.New())
	reg.Register(codex.New())
	reg.Register(pi.New())

	return reg
}

func validateRunFlags(fromPhase, planPath string) error {
	switch config.PhaseName(fromPhase) {
	case config.PhaseSpec, config.PhaseImplement:
	case config.PhaseMetadata, config.PhaseReview, config.PhaseVerify, config.PhaseCoverage, config.PhaseFinalize, config.PhaseDeliver:
		return fmt.Errorf("invalid --from %q: expected spec or implement", fromPhase)
	default:
		return fmt.Errorf("invalid --from %q: expected spec or implement", fromPhase)
	}

	if config.PhaseName(fromPhase) == config.PhaseImplement {
		if planPath == "" {
			return fmt.Errorf("--plan is required when --from implement")
		}

		if _, err := os.Stat(planPath); err != nil {
			return fmt.Errorf("plan file %q not accessible: %w", planPath, err)
		}
	}

	return nil
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	planPath := fs.String("plan", "", "Path to approved plan in docs/plans/")
	fromPhase := fs.String("from", string(config.PhaseSpec), "Starting phase (spec|implement)")
	branch := fs.String("branch", "", "Branch name for worktree")
	note := fs.String("note", "", "Feedback note for re-entry")

	nonInteractive := fs.Bool("non-interactive", false, "Run Specify without interactive terminal prompt loop")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if err := validateRunFlags(*fromPhase, *planPath); err != nil {
		return err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	cfg, err := config.Load(cwd)
	if err != nil {
		return err
	}

	st, err := store.New(cwd)
	if err != nil {
		return err
	}
	defer st.Close()

	workDir, resolvedBranch, err := resolveRunWorktree(cwd, *branch, config.PhaseName(*fromPhase))
	if err != nil {
		return err
	}

	run := engine.RunState{
		ID:            fmt.Sprintf("run-%d", time.Now().Unix()),
		RepoDir:       cwd,
		WorkDir:       workDir,
		Branch:        resolvedBranch,
		PlanPath:      *planPath,
		Phase:         config.PhaseName(*fromPhase),
		Status:        engine.StatusRunning,
		Iteration:     1,
		MaxIterations: cfg.MaxIterations,
		Feedback:      *note,
	}
	if err := st.SaveRun(run); err != nil {
		return err
	}

	ctx := context.Background()
	reg := defaultRegistry()

	if run.Phase == config.PhaseSpec && !*nonInteractive {
		var approved bool

		run, approved, err = runInteractiveSpec(ctx, run, cfg, st, reg)
		if err != nil {
			return err
		}

		if !approved {
			fmt.Printf("Run %s paused in waiting_approval. Resume with: dxc resume %s --from implement\n", run.ID, run.ID)

			return nil
		}
	}

	execUC := adapters.NewExecuteWorkflowUseCase(st, reg)

	finalRun, err := execUC.Execute(ctx, run, cfg, nil)
	if err != nil {
		return err
	}

	if finalRun.Status == engine.StatusFailed {
		return fmt.Errorf("run %s failed: %s", finalRun.ID, finalRun.LastError)
	}

	fmt.Printf("Run %s completed.\n", finalRun.ID)

	return nil
}

func resolveRunWorktree(cwd, branch string, fromPhase config.PhaseName) (string, string, error) {
	if branch != "" {
		wt, err := worktree.Discover(cwd, branch)
		if err != nil {
			if fromPhase == config.PhaseImplement {
				return "", "", fmt.Errorf("discover worktree for branch %q: %w", branch, err)
			}

			wt, err = worktree.Ensure(cwd, branch)
			if err != nil {
				return "", "", fmt.Errorf("ensure worktree for branch %q: %w", branch, err)
			}
		}

		return wt, branch, nil
	}

	if fromPhase == config.PhaseImplement {
		if wt, br, err := worktree.DiscoverAny(cwd); err == nil && wt != "" {
			return wt, br, nil
		}
	}

	return cwd, "", nil
}

func runInteractiveSpec(ctx context.Context, run engine.RunState, cfg config.Config, st *store.Store, reg *harness.Registry) (engine.RunState, bool, error) {
	pc := cfg.Phases[config.PhaseSpec]

	hName := pc.Harness
	if hName == "" {
		hName = "opencode"
	}

	adapter, err := reg.Get(hName)
	if err != nil {
		return run, false, err
	}

	sess, err := adapter.StartSession(ctx, harness.SessionRequest{
		Phase:   config.PhaseSpec,
		Agent:   pc.Agent,
		WorkDir: run.WorkDir,
		Model:   pc.Model,
		Effort:  pc.Effort,
	})
	if err != nil {
		return run, false, err
	}
	defer adapter.Close(ctx, sess.ID)

	fmt.Println("Interactive Specify session started. Type your requirements, '/approve' to start Implement, or '/quit' to pause.")

	beforeWorkDir := run.WorkDir
	beforeArtifacts := pipeline.SnapshotArtifacts(beforeWorkDir)
	scanner := bufio.NewScanner(os.Stdin)

	for {
		fmt.Print("spec> ")

		if !scanner.Scan() {
			break
		}

		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		if line == "/approve" || line == "approve" {
			break
		}

		if line == "/quit" || line == "/exit" {
			run.AddCreatedArtifacts(pipeline.DiffNewArtifacts(beforeArtifacts, pipeline.SnapshotArtifacts(run.WorkDir))...)

			waiting, err := engine.Advance(run, engine.StepOutcome{Passed: true, WaitForApproval: true}, cfg)
			if err != nil {
				return run, false, err
			}

			_ = st.SaveRun(waiting)

			return waiting, false, nil
		}

		prompt := line
		if run.Feedback != "" {
			prompt = fmt.Sprintf("Feedback from previous phase/review:\n%s\n\nUser request:\n%s", run.Feedback, line)
			run.Feedback = ""
		}

		evCh, err := adapter.SendMessage(ctx, sess.ID, prompt)
		if err != nil {
			return run, false, err
		}

		for ev := range evCh {
			_ = st.AppendEvent(run.ID, ev)
			if ev.Type == harness.EventTextDelta && ev.Text != "" {
				fmt.Print(ev.Text)
			}

			if ev.Type == harness.EventError {
				fmt.Fprintf(os.Stderr, "\n[error] %s\n", ev.Error)
			}
		}

		fmt.Println()
	}

	if run.RepoDir != "" {
		if run.Branch != "" {
			if wt, err := worktree.Discover(run.RepoDir, run.Branch); err == nil {
				run.WorkDir = wt
			}
		} else if wt, br, err := worktree.DiscoverAny(run.RepoDir); err == nil {
			run.WorkDir = wt
			if br != "" {
				run.Branch = br
			}
		}
	}

	plan, adrs := pipeline.DiscoverArtifacts(run.WorkDir)
	if run.PlanPath == "" && plan != "" {
		run.PlanPath = plan
	}

	if len(run.ADRPaths) == 0 && len(adrs) > 0 {
		run.ADRPaths = adrs
	}

	if run.WorkDir != beforeWorkDir {
		run.AddCreatedArtifacts(pipeline.DiscoverUntrackedArtifacts(run.WorkDir)...)
	} else {
		run.AddCreatedArtifacts(pipeline.DiffNewArtifacts(beforeArtifacts, pipeline.SnapshotArtifacts(run.WorkDir))...)
	}

	next, err := engine.Advance(run, engine.StepOutcome{Passed: true}, cfg)
	if err != nil {
		return run, false, err
	}

	if err := st.SaveRun(next); err != nil {
		return next, false, err
	}

	return next, true, nil
}

func cmdResume(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: dxc resume <run-id> [--from phase] [--note text]")
	}

	runID := args[0]
	fs := flag.NewFlagSet("resume", flag.ExitOnError)
	fromPhase := fs.String("from", "", "Override phase to resume from")

	note := fs.String("note", "", "Feedback note")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	cfg, err := config.Load(cwd)
	if err != nil {
		return err
	}

	st, err := store.New(cwd)
	if err != nil {
		return err
	}
	defer st.Close()

	run, err := st.GetRun(runID)
	if err != nil {
		return err
	}

	return resumeRun(context.Background(), cfg, st, defaultRegistry(), run, config.PhaseName(*fromPhase), *note)
}

func resumeRun(ctx context.Context, cfg config.Config, st *store.Store, reg *harness.Registry, run engine.RunState, fromPhase config.PhaseName, note string) error {
	run = engine.PrepareResume(run, fromPhase, note)
	if err := st.SaveRun(run); err != nil {
		return err
	}

	if run.Phase == config.PhaseSpec {
		var (
			approved bool
			err      error
		)

		run, approved, err = runInteractiveSpec(ctx, run, cfg, st, reg)
		if err != nil {
			return err
		}

		if !approved {
			fmt.Printf("Run %s paused in waiting_approval. Resume with: dxc resume %s --from implement\n", run.ID, run.ID)

			return nil
		}
	}

	execUC := adapters.NewExecuteWorkflowUseCase(st, reg)

	finalRun, err := execUC.Execute(ctx, run, cfg, nil)
	if err != nil {
		return err
	}

	if finalRun.Status == engine.StatusFailed {
		return fmt.Errorf("run %s failed: %s", finalRun.ID, finalRun.LastError)
	}

	fmt.Printf("Run %s completed.\n", finalRun.ID)

	return nil
}

func cmdVerify(_ []string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	cfg, err := config.Load(cwd)
	if err != nil {
		return err
	}

	res, err := verify.Run(context.Background(), cwd, "standalone", 1, cfg.Phases[config.PhaseVerify].Commands)
	if err != nil {
		return err
	}

	if !res.Passed {
		return fmt.Errorf("%s", res.FailureSummary())
	}

	fmt.Println("Verify passed.")

	return nil
}

func cmdStatus(_ []string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	st, err := store.New(cwd)
	if err != nil {
		return err
	}
	defer st.Close()

	runs, err := st.ListRuns()
	if err != nil {
		return err
	}

	for _, r := range runs {
		toks, _ := st.GetTokenSummary(r.ID)

		phaseLabel := string(r.Phase)
		if pi := r.PhaseIteration(r.Phase); pi > 0 {
			phaseLabel = fmt.Sprintf("%s(%d/%d)", r.Phase, pi, r.MaxIterations)
		}

		fmt.Printf("%s\tphase=%s\tstatus=%s\titer=%d\tbranch=%s\tworktree=%s\tplan=%s\ttokens=%d/%d\tcost=$%.4f",
			r.ID, phaseLabel, r.Status, r.Iteration,
			emptyDash(r.Branch), emptyDash(r.WorkDir), emptyDash(r.PlanPath),
			toks.Total.Input, toks.Total.Output, toks.Total.CostUSD)

		if r.LastError != "" {
			fmt.Printf("\terror=%q", r.LastError)
		}

		fmt.Println()
	}

	return nil
}

func emptyDash(s string) string {
	if s == "" {
		return "-"
	}

	return s
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)

	force := fs.Bool("force", false, "Overwrite existing .dxc.yaml and harness files")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	return initRepo(cwd, *force)
}

func initRepo(repoDir string, force bool) error {
	if err := workspace.InitWorkspace(repoDir, force); err != nil {
		return err
	}

	fmt.Println("Initialized .dxc.yaml and native harness configs")

	return nil
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", ":17480", "Listen address")

	concurrency := fs.Int("concurrency", 4, "Maximum concurrent workflow executions")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	valid, valErr := workspace.CheckWorkspaceValidity(cwd)
	if valErr != nil || !valid {
		fmt.Fprintf(os.Stderr, "\n[WARNING] DevEx Conductor started in an invalid workspace directory %q.\nA workspace must either be a Git repository or a parent directory containing Git repositories.\nWorkflow operations and run executions will be disabled until dxc is started in a valid workspace.\n\n", cwd)
	}

	if err := workspace.EnsureGlobalConfig(cwd); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not ensure global .dxc.yaml: %v\n", err)
	}

	cfg, err := config.Load(cwd)
	if err != nil {
		return err
	}

	st, err := store.New(cwd)
	if err != nil {
		return err
	}
	defer st.Close()

	srv := server.NewServer(st, cfg, defaultRegistry(), cwd, *concurrency)
	fmt.Printf("dxc central workspace server listening on %s (concurrency: %d)\n", *addr, *concurrency)

	return http.ListenAndServe(*addr, srv.Handler())
}
