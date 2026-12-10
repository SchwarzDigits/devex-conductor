package worktree

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormatName(t *testing.T) {
	got, err := FormatName("myrepo", "feat/login")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got != "myrepo--feat-login" {
		t.Fatalf("expected myrepo--feat-login, got %q", got)
	}
}

func TestValidatePath(t *testing.T) {
	if err := ValidatePath("/tmp/myrepo--feat-login"); err != nil {
		t.Fatalf("expected valid path, got %v", err)
	}

	if err := ValidatePath("/tmp/myrepo"); err == nil {
		t.Fatalf("expected error for non-worktree path")
	}
}

func TestDiscoverSibling(t *testing.T) {
	parent := t.TempDir()
	repo := filepath.Join(parent, "myrepo")
	wt := filepath.Join(parent, "myrepo--feat-auth")

	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := Discover(repo, "feat/auth")
	if err != nil {
		t.Fatalf("Discover failed: %v", err)
	}

	if got != wt {
		t.Fatalf("expected %s, got %s", wt, got)
	}
}

func TestDiscoverRejectsNonGitDirWithDashes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "myrepo--notgit")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := Discover(dir, ""); err == nil {
		t.Fatalf("expected error when discovering non-git dir %s without branch", dir)
	}
}

func TestDiscoverAnyGitWorktree(t *testing.T) {
	parent := t.TempDir()

	repo := filepath.Join(parent, "app")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit := func(args ...string) {
		t.Helper()

		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit("add", "README.md")
	runGit("commit", "-m", "init")

	wt, err := Ensure(repo, "feat/implicit")
	if err != nil {
		t.Fatalf("Ensure failed: %v", err)
	}

	gotWT, gotBranch, err := DiscoverAny(repo)
	if err != nil {
		t.Fatalf("DiscoverAny failed: %v", err)
	}

	if gotWT != wt {
		t.Fatalf("expected worktree %s, got %s", wt, gotWT)
	}

	if gotBranch != "feat/implicit" {
		t.Fatalf("expected branch feat/implicit, got %q", gotBranch)
	}
}

func TestRemoveWorktree(t *testing.T) {
	parent := t.TempDir()

	repo := filepath.Join(parent, "app")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit := func(args ...string) {
		t.Helper()

		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit("add", "README.md")
	runGit("commit", "-m", "init")

	wt, err := Ensure(repo, "feat/to-remove")
	if err != nil {
		t.Fatalf("Ensure failed: %v", err)
	}

	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("worktree directory was not created: %v", err)
	}

	// Remove existing worktree
	if err := Remove(repo, wt); err != nil {
		t.Fatalf("Remove failed: %v", err)
	}

	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatalf("worktree directory should not exist after Remove")
	}

	// Removing again (non-existent) should not error
	if err := Remove(repo, wt); err != nil {
		t.Fatalf("subsequent Remove on non-existent worktree should succeed: %v", err)
	}

	// Removing repo itself as worktree should return error
	if err := Remove(repo, repo); err == nil {
		t.Fatalf("expected error when attempting to remove main repo as worktree")
	}
}

func TestValidateLinkedWorktreeAndResolveBranch(t *testing.T) {
	tmp := t.TempDir()

	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit := func(dir string, args ...string) {
		t.Helper()

		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	runGit(repo, "init")
	runGit(repo, "config", "user.email", "test@example.com")
	runGit(repo, "config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit(repo, "add", "README.md")
	runGit(repo, "commit", "-m", "init")

	customWT := filepath.Join(tmp, "custom-wt-dir")
	runGit(repo, "worktree", "add", "-b", "feat/custom", customWT)

	if err := ValidateLinkedWorktree(repo, customWT); err != nil {
		t.Fatalf("expected custom linked worktree to be valid, got: %v", err)
	}

	if err := ValidateLinkedWorktree(repo, repo); err == nil {
		t.Fatalf("expected primary repo to be rejected as linked worktree")
	}

	unregistered := filepath.Join(tmp, "unregistered")
	if err := os.MkdirAll(unregistered, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := ValidateLinkedWorktree(repo, unregistered); err == nil {
		t.Fatalf("expected unregistered directory to be rejected")
	}

	br, attached := ResolveBranch(customWT)
	if !attached || br != "feat/custom" {
		t.Fatalf("expected attached branch feat/custom, got (%q, %v)", br, attached)
	}

	runGit(customWT, "checkout", "--detach")

	br, attached = ResolveBranch(customWT)
	if attached || br != "" {
		t.Fatalf("expected detached HEAD ('', false), got (%q, %v)", br, attached)
	}
}

func TestEnsureExistingFreeBranchAndCheckedOutBranch(t *testing.T) {
	tmp := t.TempDir()

	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit := func(dir string, args ...string) {
		t.Helper()

		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	runGit(repo, "init")
	runGit(repo, "config", "user.email", "test@example.com")
	runGit(repo, "config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit(repo, "add", "README.md")
	runGit(repo, "commit", "-m", "init")
	runGit(repo, "branch", "free-branch")

	wt, err := Ensure(repo, "free-branch")
	if err != nil {
		t.Fatalf("expected Ensure on free local branch to succeed, got: %v", err)
	}

	if filepath.Base(wt) != "repo--free-branch" {
		t.Fatalf("expected sibling worktree repo--free-branch, got %s", wt)
	}

	// Primary repo's current branch cannot be checked out into another worktree.
	out, err := exec.Command("git", "-C", repo, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}

	mainBranch := strings.TrimSpace(string(out))
	if _, err := Ensure(repo, mainBranch); err == nil {
		t.Fatalf("expected Ensure on already checked-out branch %q to fail", mainBranch)
	}
}

func TestResolveUniqueBranch(t *testing.T) {
	tmp := t.TempDir()

	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit := func(dir string, args ...string) {
		t.Helper()

		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}
	runGit(repo, "init")
	runGit(repo, "config", "user.email", "test@example.com")
	runGit(repo, "config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit(repo, "add", "README.md")
	runGit(repo, "commit", "-m", "init")

	if _, err := ResolveUniqueBranch(repo, "   "); err == nil {
		t.Fatalf("expected error for empty base branch")
	}

	got, err := ResolveUniqueBranch(repo, "feat/new-feature")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got != "feat/new-feature" {
		t.Fatalf("expected feat/new-feature, got %q", got)
	}

	// Collide on refs/heads/feat/new-feature -> should return -2.
	runGit(repo, "branch", "feat/new-feature")

	got, err = ResolveUniqueBranch(repo, "feat/new-feature")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got != "feat/new-feature-2" {
		t.Fatalf("expected feat/new-feature-2, got %q", got)
	}

	// Collide on sibling directory for -2 -> should return -3.
	sib2, err := SiblingPath(repo, "feat/new-feature-2")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(sib2, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err = ResolveUniqueBranch(repo, "feat/new-feature")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got != "feat/new-feature-3" {
		t.Fatalf("expected feat/new-feature-3, got %q", got)
	}
}
