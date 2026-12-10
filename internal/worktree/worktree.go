package worktree

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// FormatName returns "<repo>--<branch>" with slashes in branch replaced by "-".
func FormatName(repoName, branch string) (string, error) {
	repoName = strings.TrimSpace(repoName)
	branch = strings.TrimSpace(branch)

	if repoName == "" {
		return "", fmt.Errorf("repo name cannot be empty")
	}

	if branch == "" {
		return "", fmt.Errorf("branch name cannot be empty")
	}

	if strings.Contains(repoName, "/") || strings.Contains(repoName, "\\") {
		return "", fmt.Errorf("repo name cannot contain slashes: %q", repoName)
	}

	sanitizedBranch := strings.ReplaceAll(branch, "/", "-")

	return repoName + "--" + sanitizedBranch, nil
}

// ValidatePath ensures the worktree directory name follows <REPO>--<BRANCH> with no slashes.
func ValidatePath(path string) error {
	base := filepath.Base(filepath.Clean(path))
	if !strings.Contains(base, "--") {
		return fmt.Errorf("worktree directory %q must follow <REPO>--<BRANCH>", base)
	}

	parts := strings.SplitN(base, "--", 2)
	if parts[0] == "" || parts[1] == "" {
		return fmt.Errorf("worktree directory %q has empty repo or branch", base)
	}

	return nil
}

// ValidateGitWorktree verifies both the <REPO>--<BRANCH> naming convention and that path is an active git worktree.
func ValidateGitWorktree(path string) error {
	if err := ValidatePath(path); err != nil {
		return err
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return err
	}

	revCmd := exec.Command("git", "-C", absPath, "rev-parse", "--is-inside-work-tree")
	if out, err := revCmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "true" {
		return fmt.Errorf("%s is not a valid git worktree: %w", absPath, err)
	}

	listCmd := exec.Command("git", "-C", absPath, "worktree", "list", "--porcelain")

	out, err := listCmd.Output()
	if err != nil {
		return fmt.Errorf("git worktree list failed for %s: %w", absPath, err)
	}

	cleanTarget := filepath.Clean(absPath)

	for line := range strings.SplitSeq(string(out), "\n") {
		if after, ok := strings.CutPrefix(line, "worktree "); ok {
			wtPath := filepath.Clean(strings.TrimSpace(after))
			if wtPath == cleanTarget {
				return nil
			}
		}
	}

	return fmt.Errorf("%s is not registered in git worktree list", absPath)
}

// ValidateLinkedWorktree verifies that workDir is an existing directory distinct from repoDir,
// is inside a git work tree, and is registered in repoDir's git worktree list.
// Unlike ValidateGitWorktree, it allows any directory name (not restricted to <REPO>--<BRANCH>).
func ValidateLinkedWorktree(repoDir, workDir string) error {
	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return err
	}

	absWork, err := filepath.Abs(workDir)
	if err != nil {
		return err
	}

	if filepath.Clean(absRepo) == filepath.Clean(absWork) {
		return fmt.Errorf("worktree %s cannot be the primary repository", absWork)
	}

	info, err := os.Stat(absWork)
	if err != nil {
		return fmt.Errorf("worktree directory %s not accessible: %w", absWork, err)
	}

	if !info.IsDir() {
		return fmt.Errorf("worktree path %s is not a directory", absWork)
	}

	revCmd := exec.Command("git", "-C", absWork, "rev-parse", "--is-inside-work-tree")
	if out, err := revCmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "true" {
		return fmt.Errorf("%s is not a valid git worktree: %w", absWork, err)
	}

	listCmd := exec.Command("git", "-C", absRepo, "worktree", "list", "--porcelain")

	out, err := listCmd.Output()
	if err != nil {
		return fmt.Errorf("git worktree list failed for %s: %w", absRepo, err)
	}

	cleanTarget := filepath.Clean(absWork)

	for line := range strings.SplitSeq(string(out), "\n") {
		if after, ok := strings.CutPrefix(line, "worktree "); ok {
			wtPath := filepath.Clean(strings.TrimSpace(after))
			if wtPath == cleanTarget {
				return nil
			}
		}
	}

	return fmt.Errorf("%s is not a linked worktree of %s", absWork, absRepo)
}

// ResolveBranch returns the checked-out branch name for workDir and whether HEAD is attached.
// On a detached HEAD, it returns ("", false).
func ResolveBranch(workDir string) (string, bool) {
	out, err := exec.Command("git", "-C", workDir, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return "", false
	}

	branch := strings.TrimSpace(string(out))
	if branch == "" || branch == "HEAD" {
		return "", false
	}

	return branch, true
}

// SiblingPath returns the expected sibling worktree path next to repoDir.
func SiblingPath(repoDir, branch string) (string, error) {
	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return "", err
	}

	name, err := FormatName(filepath.Base(absRepo), branch)
	if err != nil {
		return "", err
	}

	return filepath.Join(filepath.Dir(absRepo), name), nil
}

// Discover finds an existing sibling worktree for branch or validates repoDir itself if it is already a worktree.
func Discover(repoDir, branch string) (string, error) {
	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return "", err
	}

	if err := ValidatePath(absRepo); err == nil {
		if err := ValidateGitWorktree(absRepo); err == nil {
			return absRepo, nil
		}
	}

	if branch == "" {
		return "", fmt.Errorf("branch is required when discovering worktree from main repo %q", absRepo)
	}

	candidate, err := SiblingPath(absRepo, branch)
	if err != nil {
		return "", err
	}

	info, err := os.Stat(candidate)
	if err != nil {
		return "", fmt.Errorf("worktree not found at %s: %w", candidate, err)
	}

	if !info.IsDir() {
		return "", fmt.Errorf("worktree path %s is not a directory", candidate)
	}

	if _, err := os.Stat(filepath.Join(absRepo, ".git")); err == nil {
		if err := ValidateGitWorktree(candidate); err != nil {
			return "", err
		}
	}

	return candidate, nil
}

// DiscoverAny finds an active sibling <REPO>--<BRANCH> worktree when branch is not explicitly specified.
func DiscoverAny(repoDir string) (string, string, error) {
	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return "", "", err
	}

	if err := ValidatePath(absRepo); err == nil {
		if err := ValidateGitWorktree(absRepo); err == nil {
			out, _ := exec.Command("git", "-C", absRepo, "rev-parse", "--abbrev-ref", "HEAD").Output()

			return absRepo, strings.TrimSpace(string(out)), nil
		}
	}

	prefix := filepath.Base(absRepo) + "--"
	cleanRepo := filepath.Clean(absRepo)

	listCmd := exec.Command("git", "-C", absRepo, "worktree", "list", "--porcelain")
	if out, err := listCmd.Output(); err == nil {
		type wtEntry struct {
			path   string
			branch string
		}

		var (
			entries []wtEntry
			cur     wtEntry
		)

		flush := func() {
			if cur.path == "" {
				return
			}

			cleanPath := filepath.Clean(cur.path)
			if cleanPath != cleanRepo && strings.HasPrefix(filepath.Base(cleanPath), prefix) && ValidatePath(cleanPath) == nil {
				if info, statErr := os.Stat(cleanPath); statErr == nil && info.IsDir() {
					entries = append(entries, wtEntry{path: cleanPath, branch: cur.branch})
				}
			}

			cur = wtEntry{}
		}

		for line := range strings.SplitSeq(string(out), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				flush()

				continue
			}

			if strings.HasPrefix(line, "worktree ") {
				flush()

				cur.path = strings.TrimSpace(strings.TrimPrefix(line, "worktree "))
			} else if after, ok := strings.CutPrefix(line, "branch "); ok {
				b := strings.TrimSpace(after)
				b = strings.TrimPrefix(b, "refs/heads/")
				cur.branch = b
			}
		}

		flush()

		if len(entries) > 0 {
			last := entries[len(entries)-1]

			return last.path, last.branch, nil
		}
	}

	parent := filepath.Dir(absRepo)

	dirEntries, err := os.ReadDir(parent)
	if err != nil {
		return "", "", err
	}

	var (
		bestPath string
		bestMod  int64
	)

	for _, e := range dirEntries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}

		cand := filepath.Join(parent, e.Name())
		if ValidatePath(cand) != nil {
			continue
		}

		info, err := e.Info()
		if err != nil {
			continue
		}

		if bestPath == "" || info.ModTime().UnixNano() > bestMod {
			bestPath = cand
			bestMod = info.ModTime().UnixNano()
		}
	}

	if bestPath != "" {
		return bestPath, "", nil
	}

	return "", "", fmt.Errorf("no sibling worktree found for %s", absRepo)
}

// Ensure creates a sibling git worktree if it does not already exist.
func Ensure(repoDir, branch string) (string, error) {
	if existing, err := Discover(repoDir, branch); err == nil {
		return existing, nil
	}

	target, err := SiblingPath(repoDir, branch)
	if err != nil {
		return "", err
	}

	refCmd := exec.Command("git", "-C", repoDir, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	if refCmd.Run() == nil {
		if wtPath, checkedOut := branchCheckedOutAt(repoDir, branch); checkedOut {
			return "", fmt.Errorf("branch %q is already checked out at %s", branch, wtPath)
		}

		cmd := exec.Command("git", "-C", repoDir, "worktree", "add", target, branch)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("git worktree add failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}

		return target, nil
	}

	cmd := exec.Command("git", "-C", repoDir, "worktree", "add", "-b", branch, target)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("git worktree add failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	return target, nil
}

// ResolveUniqueBranch returns baseBranch if available, or appends -2..-99 to avoid colliding
// with existing local refs, active worktrees, or sibling directories.
func ResolveUniqueBranch(repoDir, baseBranch string) (string, error) {
	baseBranch = strings.TrimSpace(baseBranch)
	if baseBranch == "" {
		return "", fmt.Errorf("base branch is required")
	}

	if _, err := SiblingPath(repoDir, baseBranch); err != nil {
		return "", err
	}

	for i := 1; i <= 99; i++ {
		cand := baseBranch
		if i > 1 {
			cand = fmt.Sprintf("%s-%d", baseBranch, i)
		}

		refErr := exec.Command("git", "-C", repoDir, "show-ref", "--verify", "--quiet", "refs/heads/"+cand).Run()
		if refErr == nil {
			continue
		}

		var exitErr *exec.ExitError
		if !errors.As(refErr, &exitErr) || exitErr.ExitCode() != 1 {
			return "", fmt.Errorf("failed to check git ref %q: %w", cand, refErr)
		}

		if _, ok := FindBranchWorktree(repoDir, cand); ok {
			continue
		}

		sibPath, err := SiblingPath(repoDir, cand)
		if err != nil {
			return "", err
		}

		_, statErr := os.Stat(sibPath)
		if statErr == nil {
			continue
		}

		if !os.IsNotExist(statErr) {
			return "", fmt.Errorf("failed to inspect sibling path %s: %w", sibPath, statErr)
		}

		return cand, nil
	}

	return "", fmt.Errorf("no unique branch name available for %q (exhausted -2..-99)", baseBranch)
}

// FindBranchWorktree returns the path of an existing linked worktree where branch is checked out,
// if any, excluding the primary repository itself.
func FindBranchWorktree(repoDir, branch string) (string, bool) {
	wtPath, ok := branchCheckedOutAt(repoDir, branch)
	if !ok {
		return "", false
	}

	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		absRepo = repoDir
	}

	if filepath.Clean(wtPath) == filepath.Clean(absRepo) {
		return "", false
	}

	return wtPath, true
}

func branchCheckedOutAt(repoDir, branch string) (string, bool) {
	out, err := exec.Command("git", "-C", repoDir, "worktree", "list", "--porcelain").Output()
	if err != nil {
		return "", false
	}

	wantRef := "refs/heads/" + branch

	var curPath string

	for line := range strings.SplitSeq(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			curPath = ""

			continue
		}

		if after, ok := strings.CutPrefix(line, "worktree "); ok {
			curPath = filepath.Clean(strings.TrimSpace(after))
		} else if after0, ok0 := strings.CutPrefix(line, "branch "); ok0 {
			b := strings.TrimSpace(after0)
			if b == wantRef && curPath != "" {
				return curPath, true
			}
		}
	}

	return "", false
}

// Remove removes a git worktree from repoDir and deletes its directory.
// It gracefully handles cases where workDir does not exist or is not a git worktree.
func Remove(repoDir, workDir string) error {
	repoDir = strings.TrimSpace(repoDir)

	workDir = strings.TrimSpace(workDir)
	if repoDir == "" || workDir == "" {
		return nil
	}

	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return err
	}

	absWork, err := filepath.Abs(workDir)
	if err != nil {
		return err
	}

	if filepath.Clean(absRepo) == filepath.Clean(absWork) {
		return fmt.Errorf("cannot remove main repo as worktree: %s", absRepo)
	}

	cmd := exec.Command("git", "-C", absRepo, "worktree", "remove", "--force", absWork)
	_ = cmd.Run()

	pruneCmd := exec.Command("git", "-C", absRepo, "worktree", "prune")
	_ = pruneCmd.Run()

	if info, statErr := os.Stat(absWork); statErr == nil && info.IsDir() {
		if rmErr := os.RemoveAll(absWork); rmErr != nil && !os.IsNotExist(rmErr) {
			return fmt.Errorf("failed to remove worktree directory %s: %w", absWork, rmErr)
		}
	}

	return nil
}
