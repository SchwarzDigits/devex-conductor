package workspace

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SchwarzDigits/devex-conductor/internal/engine"
)

// ProjectInfo describes a primary git repository inside a workspace.
type ProjectInfo struct {
	ID             string           `json:"id"`
	Name           string           `json:"name"`
	Path           string           `json:"path"`
	HasConfig      bool             `json:"has_config"`
	ConfigError    string           `json:"config_error,omitempty"`
	HasCommits     bool             `json:"has_commits"`
	IsFavorite     bool             `json:"is_favorite"`
	Worktrees      []WorktreeInfo   `json:"worktrees"`
	ActiveRunCount int              `json:"active_run_count"`
	LatestRun      *engine.RunState `json:"latest_run,omitempty"`
}

// WorktreeInfo describes a linked git worktree belonging to a primary repository.
type WorktreeInfo struct {
	Path           string `json:"path"`
	Branch         string `json:"branch"`
	IsActive       bool   `json:"is_active"`
	InUse          bool   `json:"in_use"`
	ActiveRunID    string `json:"active_run_id,omitempty"`
	ParentRepoPath string `json:"parent_repo_path"`
}

// CheckWorkspaceValidity reports whether root is a valid workspace: either root itself
// is a git repository, or it contains at least one primary git repository as a direct child directory.
func CheckWorkspaceValidity(root string) (bool, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false, fmt.Errorf("resolve workspace root: %w", err)
	}

	gitPath := filepath.Join(absRoot, ".git")
	if _, err := os.Stat(gitPath); err == nil {
		return true, nil
	}

	projects, err := ScanWorkspace(absRoot)
	if err != nil {
		return false, err
	}

	return len(projects) > 0, nil
}

// ScanWorkspace enumerates direct child directories of root, detects primary repositories
// and git worktrees, groups worktrees under their respective primary project, and omits
// worktrees from the top-level project list.
func ScanWorkspace(root string) ([]ProjectInfo, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root: %w", err)
	}

	entries, err := os.ReadDir(absRoot)
	if err != nil {
		return nil, fmt.Errorf("read workspace root: %w", err)
	}

	type candidateDir struct {
		name      string
		path      string
		isGitDir  bool
		isGitFile bool
	}

	var candidates []candidateDir

	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}

		path := filepath.Join(absRoot, name)

		fi, err := os.Stat(path)
		if err != nil || !fi.IsDir() {
			continue
		}

		gitPath := filepath.Join(path, ".git")

		gitInfo, err := os.Stat(gitPath)
		if err != nil {
			// No .git; might still be a worktree by name pattern or unrelated
			candidates = append(candidates, candidateDir{
				name: name,
				path: path,
			})

			continue
		}

		if gitInfo.IsDir() {
			candidates = append(candidates, candidateDir{
				name:     name,
				path:     path,
				isGitDir: true,
			})
		} else {
			candidates = append(candidates, candidateDir{
				name:      name,
				path:      path,
				isGitFile: true,
			})
		}
	}

	// First pass: identify primary projects (directories with .git directory)
	projectsByPath := make(map[string]*ProjectInfo)
	projectsByName := make(map[string]*ProjectInfo)
	knownWorktreePaths := make(map[string]bool)

	for _, c := range candidates {
		if !c.isGitDir {
			continue
		}

		hasConfig := false
		if _, err := os.Stat(filepath.Join(c.path, ".dxc.yaml")); err == nil {
			hasConfig = true
		}

		p := &ProjectInfo{
			ID:         c.name,
			Name:       c.name,
			Path:       c.path,
			HasConfig:  hasConfig,
			HasCommits: HasCommits(c.path),
			Worktrees:  []WorktreeInfo{},
		}
		projectsByPath[c.path] = p
		projectsByName[c.name] = p

		// Query git worktree list --porcelain for active linked worktrees
		if wts, err := listWorktreesPorcelain(c.path); err == nil {
			for _, wt := range wts {
				knownWorktreePaths[wt.Path] = true
				p.Worktrees = append(p.Worktrees, wt)
			}
		}
	}

	// Second pass: handle worktree directories (.git file or <REPO>--<BRANCH> naming)
	for _, c := range candidates {
		if c.isGitDir {
			continue
		}

		cleanPath := filepath.Clean(c.path)
		if knownWorktreePaths[cleanPath] {
			continue
		}

		if c.isGitFile {
			// Resolve parent repository and branch via git metadata
			parentRepo, branch := resolveWorktreeMeta(c.path)
			if parentRepo != "" {
				knownWorktreePaths[cleanPath] = true
				cleanParent := filepath.Clean(parentRepo)

				p, ok := projectsByPath[cleanParent]
				if !ok {
					// Fall back to matching by directory name
					p = projectsByName[filepath.Base(cleanParent)]
				}

				if p != nil {
					p.Worktrees = append(p.Worktrees, WorktreeInfo{
						Path:           cleanPath,
						Branch:         branch,
						IsActive:       true,
						ParentRepoPath: p.Path,
					})

					continue
				}
			}
		}

		// Fallback check: <REPO>--<BRANCH> naming convention
		if strings.Contains(c.name, "--") {
			parts := strings.SplitN(c.name, "--", 2)

			repoName, branchName := parts[0], parts[1]
			if p, ok := projectsByName[repoName]; ok {
				knownWorktreePaths[cleanPath] = true
				p.Worktrees = append(p.Worktrees, WorktreeInfo{
					Path:           cleanPath,
					Branch:         branchName,
					IsActive:       true,
					ParentRepoPath: p.Path,
				})
			}
		}
	}

	var result []ProjectInfo

	for _, p := range projectsByPath {
		// Deduplicate and sort worktrees
		p.Worktrees = deduplicateWorktrees(p.Worktrees)
		result = append(result, *p)
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})

	return result, nil
}

func listWorktreesPorcelain(repoPath string) ([]WorktreeInfo, error) {
	cmd := exec.Command("git", "-C", repoPath, "worktree", "list", "--porcelain")

	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	return parseWorktreesPorcelain(out, repoPath)
}

func parseWorktreesPorcelain(data []byte, repoPath string) ([]WorktreeInfo, error) {
	cleanRepo := filepath.Clean(repoPath)
	scanner := bufio.NewScanner(bytes.NewReader(data))

	var (
		worktrees []WorktreeInfo
		curPath   string
		curBranch string
	)

	flush := func() {
		if curPath != "" {
			cleanPath := filepath.Clean(curPath)
			if cleanPath != cleanRepo {
				isActive := false
				if fi, err := os.Stat(cleanPath); err == nil && fi.IsDir() {
					isActive = true
				}

				worktrees = append(worktrees, WorktreeInfo{
					Path:           cleanPath,
					Branch:         curBranch,
					IsActive:       isActive,
					ParentRepoPath: cleanRepo,
				})
			}

			curPath = ""
			curBranch = ""
		}
	}

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			flush()

			continue
		}

		if strings.HasPrefix(line, "worktree ") {
			flush()

			curPath = strings.TrimSpace(strings.TrimPrefix(line, "worktree "))
		} else if after, ok := strings.CutPrefix(line, "branch "); ok {
			b := strings.TrimSpace(after)
			curBranch = strings.TrimPrefix(b, "refs/heads/")
		} else if line == "detached" {
			if curBranch == "" {
				curBranch = "HEAD (detached)"
			}
		}
	}

	flush()

	return worktrees, nil
}

func resolveWorktreeMeta(worktreePath string) (parentRepo, branch string) {
	// Try git command first
	out, err := exec.Command("git", "-C", worktreePath, "rev-parse", "--git-common-dir").Output()
	if err == nil {
		gitCommonDir := strings.TrimSpace(string(out))
		if !filepath.IsAbs(gitCommonDir) {
			gitCommonDir = filepath.Clean(filepath.Join(worktreePath, gitCommonDir))
		}
		// gitCommonDir is usually /path/to/repo/.git
		parentRepo = filepath.Dir(gitCommonDir)
	}

	bOut, err := exec.Command("git", "-C", worktreePath, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err == nil {
		branch = strings.TrimSpace(string(bOut))
	}

	// Fallback to reading .git file directly
	if parentRepo == "" {
		gitData, err := os.ReadFile(filepath.Join(worktreePath, ".git"))
		if err == nil {
			line := strings.TrimSpace(string(gitData))
			if after, ok := strings.CutPrefix(line, "gitdir:"); ok {
				target := strings.TrimSpace(after)
				if !filepath.IsAbs(target) {
					target = filepath.Join(worktreePath, target)
				}

				target = filepath.Clean(target)
				// e.g. /path/to/repo/.git/worktrees/<name>
				if strings.Contains(target, filepath.Join(".git", "worktrees")) {
					parentRepo = filepath.Dir(filepath.Dir(filepath.Dir(target)))
				}
			}
		}
	}

	return parentRepo, branch
}

func deduplicateWorktrees(wts []WorktreeInfo) []WorktreeInfo {
	seen := make(map[string]bool)

	var deduped []WorktreeInfo

	for _, wt := range wts {
		clean := filepath.Clean(wt.Path)
		if seen[clean] {
			continue
		}

		seen[clean] = true

		deduped = append(deduped, wt)
	}

	sort.Slice(deduped, func(i, j int) bool {
		return deduped[i].Path < deduped[j].Path
	})

	return deduped
}

// HasCommits reports whether repoPath has at least one commit (HEAD resolves).
func HasCommits(repoPath string) bool {
	cmd := exec.Command("git", "-C", repoPath, "rev-parse", "--verify", "HEAD")

	return cmd.Run() == nil
}

// InspectRepoWorktrees returns all linked worktrees for a single repository.
func InspectRepoWorktrees(repoPath string) ([]WorktreeInfo, error) {
	wts, err := listWorktreesPorcelain(repoPath)
	if err != nil {
		return nil, err
	}

	return deduplicateWorktrees(wts), nil
}

// LocalBranchInfo describes a local git branch and whether it is checked out.
type LocalBranchInfo struct {
	Name         string `json:"name"`
	CheckedOutIn string `json:"checked_out_in,omitempty"`
	WorktreePath string `json:"worktree_path,omitempty"`
	InUse        bool   `json:"in_use,omitempty"`
	ActiveRunID  string `json:"active_run_id,omitempty"`
}

// ListLocalBranches returns all local branches in refs/heads/ annotated with whether
// each branch is currently checked out in the primary repository or a linked worktree.
func ListLocalBranches(repoPath string) ([]LocalBranchInfo, error) {
	out, err := exec.Command("git", "-C", repoPath, "for-each-ref", "--format=%(refname:short)", "refs/heads/").Output()
	if err != nil {
		return nil, fmt.Errorf("list local branches: %w", err)
	}

	absRepo, err := filepath.Abs(repoPath)
	if err != nil {
		absRepo = repoPath
	}

	cleanRepo := filepath.Clean(absRepo)

	checkedOutPaths := make(map[string]string)

	wtOut, err := exec.Command("git", "-C", repoPath, "worktree", "list", "--porcelain").Output()
	if err == nil {
		var curPath string

		for line := range strings.SplitSeq(string(wtOut), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				curPath = ""

				continue
			}

			if after, ok := strings.CutPrefix(line, "worktree "); ok {
				p := strings.TrimSpace(after)
				if p != "" {
					curPath = filepath.Clean(p)
				}
			} else if after, ok := strings.CutPrefix(line, "branch "); ok {
				b := strings.TrimSpace(after)

				b = strings.TrimPrefix(b, "refs/heads/")
				if b != "" && curPath != "" {
					checkedOutPaths[b] = curPath
				}
			}
		}
	}

	var branches []LocalBranchInfo

	for line := range strings.SplitSeq(string(out), "\n") {
		b := strings.TrimSpace(line)
		if b == "" {
			continue
		}

		info := LocalBranchInfo{Name: b}
		if wtPath, ok := checkedOutPaths[b]; ok {
			if wtPath == cleanRepo {
				info.CheckedOutIn = "primary"
			} else {
				info.CheckedOutIn = "worktree"
				info.WorktreePath = wtPath
			}
		}

		branches = append(branches, info)
	}

	sort.Slice(branches, func(i, j int) bool {
		return branches[i].Name < branches[j].Name
	})

	return branches, nil
}

// ListFreeLocalBranches returns local branches in refs/heads/ that are not checked out
// in the primary repository or any linked worktree.
func ListFreeLocalBranches(repoPath string) ([]string, error) {
	all, err := ListLocalBranches(repoPath)
	if err != nil {
		return nil, err
	}

	var free []string

	for _, b := range all {
		if b.CheckedOutIn == "" {
			free = append(free, b.Name)
		}
	}

	return free, nil
}
