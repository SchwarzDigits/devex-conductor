package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
	"github.com/SchwarzDigits/devex-conductor/internal/engine"
	"github.com/SchwarzDigits/devex-conductor/internal/harness"
	"github.com/SchwarzDigits/devex-conductor/internal/store"
)

func TestInitRepoScaffoldsAllHarnesses(t *testing.T) {
	dir := t.TempDir()
	if err := initRepo(dir, false); err != nil {
		t.Fatalf("initRepo failed: %v", err)
	}

	expected := []string{
		".dxc.yaml",
		".opencode/agents/dxc/spec.md",
		".claude/agents/dxc-spec.md",
		".claude/commands/dxc-spec.md",
		".claude/hooks/dxc-guard.sh",
		".claude/mcp/spec.json",
		".codex/config.toml",
		".pi/dxc-profiles.json",
		".pi/dxc-run-phase.sh",
		".pi/extensions/dxc-guard.ts",
		".agents/skills/dxc-worktree-setup/SKILL.md",
	}
	for _, rel := range expected {
		info, err := os.Stat(filepath.Join(dir, rel))
		if err != nil {
			t.Fatalf("expected scaffolded file %s: %v", rel, err)
		}

		if filepath.Ext(rel) == ".sh" && info.Mode()&0o111 == 0 {
			t.Fatalf("expected %s to be executable, got mode %v", rel, info.Mode())
		}
	}

	gi, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatalf("expected .gitignore: %v", err)
	}

	if string(gi) != ".dxc/\n" {
		t.Fatalf("expected .gitignore to contain .dxc/, got %q", string(gi))
	}
}

func TestValidateRunFlags(t *testing.T) {
	if err := validateRunFlags("review", ""); err == nil {
		t.Fatalf("expected error for --from review")
	}

	if err := validateRunFlags("implement", ""); err == nil {
		t.Fatalf("expected error when --plan missing for --from implement")
	}

	if err := validateRunFlags("implement", "/nonexistent/plan.md"); err == nil {
		t.Fatalf("expected error for nonexistent --plan")
	}

	if err := validateRunFlags("spec", ""); err != nil {
		t.Fatalf("unexpected error for --from spec: %v", err)
	}
}

type mockCLIAdapter struct {
	prompts []string
}

func (m *mockCLIAdapter) Name() string { return "opencode" }
func (m *mockCLIAdapter) StartSession(_ context.Context, req harness.SessionRequest) (harness.Session, error) {
	return harness.Session{ID: "cli-1", Harness: "opencode", Phase: req.Phase, WorkDir: req.WorkDir}, nil
}

func (m *mockCLIAdapter) SendMessage(_ context.Context, _, prompt string) (<-chan harness.Event, error) {
	m.prompts = append(m.prompts, prompt)

	ch := make(chan harness.Event, 1)
	ch <- harness.Event{Type: harness.EventTextDelta, Phase: config.PhaseSpec, Harness: "opencode", Text: "ok"}

	close(ch)

	return ch, nil
}
func (m *mockCLIAdapter) Close(_ context.Context, _ string) error { return nil }

func TestResumeWaitingSpecRoutesInteractive(t *testing.T) {
	dir := t.TempDir()

	st, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	run := engine.RunState{
		ID:            "run-wait-1",
		RepoDir:       dir,
		WorkDir:       dir,
		Phase:         config.PhaseSpec,
		Status:        engine.StatusWaiting,
		Iteration:     1,
		MaxIterations: 5,
	}
	if err := st.SaveRun(run); err != nil {
		t.Fatal(err)
	}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	oldStdin := os.Stdin

	os.Stdin = r
	defer func() { os.Stdin = oldStdin }()

	_, _ = w.WriteString("hello\n/quit\n")
	_ = w.Close()

	adapter := &mockCLIAdapter{}
	reg := harness.NewRegistry()
	reg.Register(adapter)

	cfg := config.Default()
	if err := resumeRun(context.Background(), cfg, st, reg, run, "", ""); err != nil {
		t.Fatalf("resumeRun failed: %v", err)
	}

	if len(adapter.prompts) != 1 || adapter.prompts[0] != "hello" {
		t.Fatalf("expected interactive spec turn with 'hello', got %v", adapter.prompts)
	}

	got, err := st.GetRun("run-wait-1")
	if err != nil {
		t.Fatal(err)
	}

	if got.Phase != config.PhaseSpec || got.Status != engine.StatusWaiting {
		t.Fatalf("expected phase=spec status=waiting_approval, got phase=%s status=%s", got.Phase, got.Status)
	}
}

func TestResolveRunWorktreeDiscoverAnyForImplement(t *testing.T) {
	parent := t.TempDir()

	repoDir := filepath.Join(parent, "myrepo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit := func(dir string, args ...string) {
		t.Helper()

		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	runGit(repoDir, "init")
	runGit(repoDir, "config", "user.email", "test@example.com")
	runGit(repoDir, "config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("init\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit(repoDir, "add", "README.md")
	runGit(repoDir, "commit", "-m", "init")

	wtDir := filepath.Join(parent, "myrepo--feat-x")
	runGit(repoDir, "worktree", "add", "-b", "feat-x", wtDir)

	gotDir, gotBranch, err := resolveRunWorktree(repoDir, "", config.PhaseImplement)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotDir != wtDir || gotBranch != "feat-x" {
		t.Fatalf("expected (%s, feat-x), got (%s, %s)", wtDir, gotDir, gotBranch)
	}
}

func TestInitRepoForceReinstall(t *testing.T) {
	dir := t.TempDir()
	if err := initRepo(dir, false); err != nil {
		t.Fatal(err)
	}

	// Create a dummy stale file in .claude/agents/
	staleFile := filepath.Join(dir, ".claude", "agents", "stale.md")
	if err := os.WriteFile(staleFile, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Force reinstall
	if err := initRepo(dir, true); err != nil {
		t.Fatalf("force initRepo failed: %v", err)
	}

	// Stale file should be gone
	if _, err := os.Stat(staleFile); err == nil {
		t.Fatalf("expected stale file to be wiped upon forced init")
	}

	// Legitimate dxc file should exist
	if _, err := os.Stat(filepath.Join(dir, ".claude", "agents", "dxc-spec.md")); err != nil {
		t.Fatalf("expected dxc-spec.md to be recreated: %v", err)
	}
}
