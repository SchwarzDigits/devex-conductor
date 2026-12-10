package finalize

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunMessageAndNone(t *testing.T) {
	dir := t.TempDir()

	resNone, err := Run(context.Background(), dir, "", ModeNone, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if resNone.Mode != ModeNone {
		t.Fatalf("expected none mode, got %s", resNone.Mode)
	}

	resMsg, err := Run(context.Background(), dir, "docs/plans/2026-11-24-auth-flow.md", ModeMessage, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if resMsg.CommitMessage == "" {
		t.Fatalf("expected non-empty commit message")
	}
}

func TestRunCommitExcludesDxcDir(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()

		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)

		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}

		return string(out)
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("init\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit("add", "README.md")
	runGit("commit", "-m", "init")

	if err := os.MkdirAll(filepath.Join(dir, ".dxc", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, ".dxc", "dxc.db"), []byte("sqlite"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Run(context.Background(), dir, "docs/plans/2026-11-24-feat.md", ModeCommit, ""); err != nil {
		t.Fatalf("finalize commit failed: %v", err)
	}

	files := runGit("show", "--name-only", "--format=", "HEAD")
	if strings.Contains(files, ".dxc") {
		t.Fatalf("expected .dxc to be excluded from commit, got files:\n%s", files)
	}

	if !strings.Contains(files, "app.go") {
		t.Fatalf("expected app.go in commit, got files:\n%s", files)
	}
}

func TestRunCommitExcludesArtifacts(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()

		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)

		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}

		return string(out)
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("init\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit("add", "README.md")
	runGit("commit", "-m", "init")

	if err := os.MkdirAll(filepath.Join(dir, "docs", "plans"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(dir, "docs", "reviews"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "docs", "plans", "run-plan.md"), []byte("# Plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "docs", "reviews", "review-1.md"), []byte("VERDICT: PASS\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "feature.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(context.Background(), dir, "docs/plans/run-plan.md", ModeCommit, "", "docs/plans/run-plan.md", "docs/reviews/review-1.md")
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	if res.CommitMessage == "" {
		t.Fatal("expected non-empty commit message")
	}

	files := runGit("show", "--name-only", "--format=", "HEAD")
	if strings.Contains(files, "docs/plans/run-plan.md") || strings.Contains(files, "docs/reviews/review-1.md") {
		t.Fatalf("expected excluded artifacts not to be committed, got:\n%s", files)
	}

	if !strings.Contains(files, "feature.go") {
		t.Fatalf("expected feature.go to be committed, got:\n%s", files)
	}
}

func TestRunPRExcludesArtifacts(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()

		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)

		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}

		return string(out)
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("init\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit("add", "README.md")
	runGit("commit", "-m", "init")
	initHead := strings.TrimSpace(runGit("rev-parse", "HEAD"))

	if err := os.MkdirAll(filepath.Join(dir, "docs", "plans"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(dir, "docs", "reviews"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "docs", "plans", "run-plan.md"), []byte("# Plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "docs", "reviews", "review-1.md"), []byte("VERDICT: PASS\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Only excluded artifacts are untracked: ModePR must not fail on git commit
	// and must not commit the excluded files (HEAD remains at initHead).
	_, _ = Run(context.Background(), dir, "docs/plans/run-plan.md", ModePR, "", "docs/plans/run-plan.md", "docs/reviews/review-1.md")

	afterHead := strings.TrimSpace(runGit("rev-parse", "HEAD"))
	if afterHead != initHead {
		files := runGit("show", "--name-only", "--format=", "HEAD")
		t.Fatalf("expected no commit when only excluded artifacts are untracked, but HEAD advanced with:\n%s", files)
	}
}

func TestBuildCommitMessageFromPlanNoDiffStat(t *testing.T) {
	dir := t.TempDir()

	planDir := filepath.Join(dir, "docs", "plans")
	if err := os.MkdirAll(planDir, 0o755); err != nil {
		t.Fatal(err)
	}

	planContent := `# Implementation Plan: Preselect Active Run Project in New Run Modal

## Objective & Scope

When the user has a run actively open in ` + "`RunDetailsView`" + ` and clicks **+ New Run**, preselect that run's project in the modal selector.

## Implementation Steps

- [x] **1. Resolve Active Run Project in ` + "`web/src/App.vue`" + `**
- [x] **2. Guard and Synchronize Default Selection in ` + "`web/src/components/NewRunModal.vue`" + `**
- [ ] **3. Ignored Unchecked Step**
`

	planRel := "docs/plans/2026-11-26-preselect-open-run-project.md"
	if err := os.WriteFile(filepath.Join(dir, planRel), []byte(planContent), 0o644); err != nil {
		t.Fatal(err)
	}

	msg := buildCommitMessage(dir, planRel)

	lines := strings.Split(msg, "\n")
	if len(lines) < 3 {
		t.Fatalf("expected subject and wrapped body, got:\n%s", msg)
	}

	if lines[0] != "feat: preselect active run project in new run modal" {
		t.Fatalf("unexpected subject: %q", lines[0])
	}

	if strings.Contains(msg, "Changes:") || strings.Contains(msg, "`") || strings.Contains(msg, "**") {
		t.Fatalf("expected no diff stat or markdown in commit message, got:\n%s", msg)
	}

	if strings.Contains(msg, "Resolve Active Run Project") || strings.Contains(msg, "Ignored Unchecked Step") {
		t.Fatalf("expected implementation steps to be excluded, got:\n%s", msg)
	}

	for i, line := range lines {
		if len(line) > 72 {
			t.Fatalf("line %d exceeds 72 chars (%d): %q", i+1, len(line), line)
		}
	}
}

func TestNormalizeCommitMessage(t *testing.T) {
	raw := "```text\nfeat: add **installable** PWA shell and `DXC` logo across the web interface and mobile devices\n\nAdd a dark-steel squircle logo, web app manifest, and UI-shell-only service worker so users can install `dxc` as a standalone application.\n```"

	got := NormalizeCommitMessage(raw)
	if strings.Contains(got, "```") || strings.Contains(got, "**") || strings.Contains(got, "`") {
		t.Fatalf("expected markdown to be stripped, got:\n%s", got)
	}

	lines := strings.Split(got, "\n")
	if len(lines) < 3 {
		t.Fatalf("expected subject and wrapped body, got:\n%s", got)
	}

	for i, line := range lines {
		if len(line) > 72 {
			t.Fatalf("line %d exceeds 72 chars (%d): %q", i+1, len(line), line)
		}
	}
}

func TestRunUsesProvidedCommitMessage(t *testing.T) {
	dir := t.TempDir()

	res, err := Run(context.Background(), dir, "", ModeMessage, "feat: synthesize commit message\n\nUse the spec agent to summarize changes concisely.")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := "feat: synthesize commit message\n\nUse the spec agent to summarize changes concisely."
	if res.CommitMessage != expected {
		t.Fatalf("expected %q, got %q", expected, res.CommitMessage)
	}
}

func TestNormalizeCommitMessageStripsThinkTags(t *testing.T) {
	t.Run("strips closed think block", func(t *testing.T) {
		raw := "<think>Let me inspect the plan and summarize.</think>\n\nfeat: refine agent prompts\n\nSuppress intermediate narration in autonomous phases."
		got := NormalizeCommitMessage(raw)

		expected := "feat: refine agent prompts\n\nSuppress intermediate narration in autonomous phases."
		if got != expected {
			t.Fatalf("expected %q, got %q", expected, got)
		}
	})

	t.Run("strips unclosed trailing think block", func(t *testing.T) {
		raw := "fix: handle truncated output\n\nStrip trailing reasoning.<think>unfinished reasoning"
		got := NormalizeCommitMessage(raw)

		expected := "fix: handle truncated output\n\nStrip trailing reasoning."
		if got != expected {
			t.Fatalf("expected %q, got %q", expected, got)
		}
	})
}
