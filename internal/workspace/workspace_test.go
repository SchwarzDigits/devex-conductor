package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchwarzDigits/devex-conductor/internal/config"
)

func runGitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()

	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed in %s: %v\n%s", args, dir, err, string(out))
	}
}

func TestScanWorkspace(t *testing.T) {
	wsRoot := t.TempDir()

	// 1. Create primary repo A with git and .dxc.yaml
	repoA := filepath.Join(wsRoot, "repo-a")
	if err := os.MkdirAll(repoA, 0o755); err != nil {
		t.Fatal(err)
	}

	runGitCmd(t, repoA, "init")
	runGitCmd(t, repoA, "config", "user.email", "test@example.com")
	runGitCmd(t, repoA, "config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(repoA, "README.md"), []byte("# Repo A\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(repoA, ".dxc.yaml"), []byte("max_iterations: 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGitCmd(t, repoA, "add", ".")
	runGitCmd(t, repoA, "commit", "-m", "init repo-a")

	// 2. Create linked worktree for repo A: repo-a--feat-login
	wtA := filepath.Join(wsRoot, "repo-a--feat-login")
	runGitCmd(t, repoA, "worktree", "add", "-b", "feat-login", wtA)

	// 3. Create primary repo B without .dxc.yaml
	repoB := filepath.Join(wsRoot, "repo-b")
	if err := os.MkdirAll(repoB, 0o755); err != nil {
		t.Fatal(err)
	}

	runGitCmd(t, repoB, "init")
	runGitCmd(t, repoB, "config", "user.email", "test@example.com")
	runGitCmd(t, repoB, "config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(repoB, "README.md"), []byte("# Repo B\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGitCmd(t, repoB, "add", ".")
	runGitCmd(t, repoB, "commit", "-m", "init repo-b")

	// 4. Create worktree for repo B: repo-b--fix-1
	wtB := filepath.Join(wsRoot, "repo-b--fix-1")
	runGitCmd(t, repoB, "worktree", "add", "-b", "fix-1", wtB)

	// 5. Create an unrelated directory without .git
	unrelatedDir := filepath.Join(wsRoot, "docs-and-notes")
	if err := os.MkdirAll(unrelatedDir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(unrelatedDir, "todo.txt"), []byte("misc notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 6. Scan workspace
	projects, err := ScanWorkspace(wsRoot)
	if err != nil {
		t.Fatalf("ScanWorkspace failed: %v", err)
	}

	if len(projects) != 2 {
		t.Fatalf("expected 2 primary projects, got %d: %+v", len(projects), projects)
	}

	pA := projects[0]
	if pA.Name != "repo-a" || !pA.HasConfig {
		t.Errorf("expected repo-a with HasConfig=true, got %+v", pA)
	}

	if len(pA.Worktrees) != 1 {
		t.Fatalf("expected 1 worktree in repo-a, got %d", len(pA.Worktrees))
	}

	if pA.Worktrees[0].Branch != "feat-login" || !pA.Worktrees[0].IsActive {
		t.Errorf("expected active feat-login worktree, got %+v", pA.Worktrees[0])
	}

	pB := projects[1]
	if pB.Name != "repo-b" || pB.HasConfig {
		t.Errorf("expected repo-b with HasConfig=false, got %+v", pB)
	}

	if len(pB.Worktrees) != 1 {
		t.Fatalf("expected 1 worktree in repo-b, got %d", len(pB.Worktrees))
	}

	if pB.Worktrees[0].Branch != "fix-1" || !pB.Worktrees[0].IsActive {
		t.Errorf("expected active fix-1 worktree, got %+v", pB.Worktrees[0])
	}
}

func TestParseWorktreesPorcelain(t *testing.T) {
	porcelain := []byte(`worktree /workspace/myrepo
HEAD 1111111111111111111111111111111111111111
branch refs/heads/main

worktree /workspace/myrepo--feat-x
HEAD 2222222222222222222222222222222222222222
branch refs/heads/feat-x

worktree /workspace/myrepo--detached
HEAD 3333333333333333333333333333333333333333
detached
`)

	wts, err := parseWorktreesPorcelain(porcelain, "/workspace/myrepo")
	if err != nil {
		t.Fatalf("parseWorktreesPorcelain failed: %v", err)
	}

	if len(wts) != 2 {
		t.Fatalf("expected 2 linked worktrees, got %d", len(wts))
	}

	if wts[0].Branch != "feat-x" || wts[0].Path != "/workspace/myrepo--feat-x" {
		t.Errorf("unexpected worktree[0]: %+v", wts[0])
	}

	if wts[1].Branch != "HEAD (detached)" || wts[1].Path != "/workspace/myrepo--detached" {
		t.Errorf("unexpected worktree[1]: %+v", wts[1])
	}
}

func TestDefaultDXCYAMLPhaseEfforts(t *testing.T) {
	dir := t.TempDir()

	cfgPath := filepath.Join(dir, ".dxc.yaml")
	if err := os.WriteFile(cfgPath, []byte(DefaultDXCYAML), 0o644); err != nil {
		t.Fatalf("write .dxc.yaml: %v", err)
	}

	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}

	expected := map[config.PhaseName]string{
		config.PhaseSpec:      "high",
		config.PhaseImplement: "low",
		config.PhaseReview:    "medium",
		config.PhaseCoverage:  "medium",
	}
	for phase, want := range expected {
		if got := cfg.Phases[phase].Effort; got != want {
			t.Fatalf("phase %s effort = %q, want %q", phase, got, want)
		}
	}
}

func TestCheckWorkspaceValidity(t *testing.T) {
	// 1. Empty directory (no git, no child repos) -> invalid
	emptyDir := t.TempDir()

	valid, err := CheckWorkspaceValidity(emptyDir)
	if err != nil {
		t.Fatalf("CheckWorkspaceValidity(emptyDir) failed: %v", err)
	}

	if valid {
		t.Errorf("expected empty directory to be invalid workspace, got valid")
	}

	// 2. Directory with unrelated subfolders only -> invalid
	subUnrelated := filepath.Join(emptyDir, "some-folder")
	if err := os.MkdirAll(subUnrelated, 0o755); err != nil {
		t.Fatal(err)
	}

	valid, err = CheckWorkspaceValidity(emptyDir)
	if err != nil {
		t.Fatalf("CheckWorkspaceValidity with unrelated dir failed: %v", err)
	}

	if valid {
		t.Errorf("expected directory with no git repos to be invalid, got valid")
	}

	// 3. Root is a git repository -> valid
	singleRepo := t.TempDir()
	runGitCmd(t, singleRepo, "init")

	valid, err = CheckWorkspaceValidity(singleRepo)
	if err != nil {
		t.Fatalf("CheckWorkspaceValidity(singleRepo) failed: %v", err)
	}

	if !valid {
		t.Errorf("expected single git repo to be valid workspace, got invalid")
	}

	// 4. Multi-project workspace with child git repos -> valid
	multiWs := t.TempDir()

	childRepo := filepath.Join(multiWs, "project-1")
	if err := os.MkdirAll(childRepo, 0o755); err != nil {
		t.Fatal(err)
	}

	runGitCmd(t, childRepo, "init")

	valid, err = CheckWorkspaceValidity(multiWs)
	if err != nil {
		t.Fatalf("CheckWorkspaceValidity(multiWs) failed: %v", err)
	}

	if !valid {
		t.Errorf("expected multi-project workspace to be valid, got invalid")
	}

	// 5. Non-existent directory -> error
	_, err = CheckWorkspaceValidity(filepath.Join(emptyDir, "does-not-exist"))
	if err == nil {
		t.Errorf("expected error for non-existent directory, got nil")
	}
}

func TestHasGlobalConfigAndEnsureGlobalConfig(t *testing.T) {
	dir := t.TempDir()

	if HasGlobalConfig(dir) {
		t.Errorf("expected HasGlobalConfig to be false in fresh dir")
	}

	if err := EnsureGlobalConfig(dir); err != nil {
		t.Fatalf("EnsureGlobalConfig failed: %v", err)
	}

	if !HasGlobalConfig(dir) {
		t.Errorf("expected HasGlobalConfig to be true after EnsureGlobalConfig")
	}

	// Custom content should not be overwritten
	customContent := "max_iterations: 99\n"
	if err := os.WriteFile(filepath.Join(dir, ".dxc.yaml"), []byte(customContent), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := EnsureGlobalConfig(dir); err != nil {
		t.Fatalf("EnsureGlobalConfig failed on existing: %v", err)
	}

	data, _ := os.ReadFile(filepath.Join(dir, ".dxc.yaml"))
	if string(data) != customContent {
		t.Errorf("expected custom content preserved, got %q", string(data))
	}
}

func TestHasHarnessFiles(t *testing.T) {
	dir := t.TempDir()

	if HasHarnessFiles(dir) {
		t.Errorf("expected HasHarnessFiles to be false in empty dir")
	}

	// Initialize workspace harness files
	if err := InitWorkspace(dir, false); err != nil {
		t.Fatalf("InitWorkspace failed: %v", err)
	}

	if !HasHarnessFiles(dir) {
		t.Errorf("expected HasHarnessFiles to be true after InitWorkspace")
	}

	// Removing metadata agent file should cause HasHarnessFiles to return false.
	metaPath := filepath.Join(dir, ".opencode", "agents", "dxc", "metadata.md")
	if err := os.Remove(metaPath); err != nil {
		t.Fatal(err)
	}

	if HasHarnessFiles(dir) {
		t.Errorf("expected HasHarnessFiles to be false when metadata.md is missing")
	}

	if err := InitWorkspace(dir, false); err != nil {
		t.Fatalf("InitWorkspace(false) failed: %v", err)
	}

	if !HasHarnessFiles(dir) {
		t.Errorf("expected HasHarnessFiles to be true after non-forced InitWorkspace")
	}
}

func TestInitWorkspaceNonDestructiveSupplementation(t *testing.T) {
	dir := t.TempDir()

	customYAML := "max_iterations: 9\nphases:\n  spec:\n    harness: claude\n    effort: low\n"
	if err := os.WriteFile(filepath.Join(dir, ".dxc.yaml"), []byte(customYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := InitWorkspace(dir, false); err != nil {
		t.Fatalf("InitWorkspace(false) failed: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, ".dxc.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	content := string(data)
	if !strings.Contains(content, "max_iterations: 9") || !strings.Contains(content, "harness: claude") {
		t.Fatalf("expected existing .dxc.yaml overrides to be preserved, got:\n%s", content)
	}

	if !strings.Contains(content, "metadata:") || !strings.Contains(content, "finalize:") {
		t.Fatalf("expected missing metadata/finalize phases to be supplemented, got:\n%s", content)
	}
}

func TestHasCommitsAndListFreeLocalBranches(t *testing.T) {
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

	if HasCommits(repo) {
		t.Fatalf("expected HasCommits to be false for empty repo")
	}

	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit(repo, "add", "README.md")
	runGit(repo, "commit", "-m", "init")

	if !HasCommits(repo) {
		t.Fatalf("expected HasCommits to be true after initial commit")
	}

	runGit(repo, "branch", "free-a")
	runGit(repo, "branch", "free-b")

	wtPath := filepath.Join(tmp, "repo--busy")
	runGit(repo, "worktree", "add", "-b", "busy-wt", wtPath)

	free, err := ListFreeLocalBranches(repo)
	if err != nil {
		t.Fatalf("ListFreeLocalBranches failed: %v", err)
	}

	if len(free) != 2 || free[0] != "free-a" || free[1] != "free-b" {
		t.Fatalf("expected [free-a free-b], got %v", free)
	}

	all, err := ListLocalBranches(repo)
	if err != nil {
		t.Fatalf("ListLocalBranches failed: %v", err)
	}

	byName := make(map[string]LocalBranchInfo, len(all))
	for _, b := range all {
		byName[b.Name] = b
	}

	if len(byName) < 4 {
		t.Fatalf("expected at least 4 local branches, got %+v", all)
	}

	if byName["free-a"].CheckedOutIn != "" || byName["free-b"].CheckedOutIn != "" {
		t.Errorf("expected free-a and free-b to have empty CheckedOutIn, got %+v", byName)
	}

	if byName["busy-wt"].CheckedOutIn != "worktree" || filepath.Clean(byName["busy-wt"].WorktreePath) != filepath.Clean(wtPath) {
		t.Errorf("expected busy-wt to be checked out in worktree %s, got %+v", wtPath, byName["busy-wt"])
	}

	primaryFound := false

	for _, b := range all {
		if b.CheckedOutIn == "primary" {
			primaryFound = true

			break
		}
	}

	if !primaryFound {
		t.Errorf("expected one branch to have CheckedOutIn=primary, got %+v", all)
	}
}

func TestHarnessManifestSyncAndPreservation(t *testing.T) {
	dir := t.TempDir()
	if err := InitWorkspace(dir, false); err != nil {
		t.Fatalf("InitWorkspace failed: %v", err)
	}

	manifestPath := filepath.Join(dir, ".dxc", "harness-manifest.json")
	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatalf("expected harness-manifest.json to exist: %v", err)
	}

	if !HasHarnessFiles(dir) {
		t.Fatalf("expected HasHarnessFiles to be true after InitWorkspace")
	}

	// Missing manifest -> HasHarnessFiles returns false.
	if err := os.Remove(manifestPath); err != nil {
		t.Fatal(err)
	}

	if HasHarnessFiles(dir) {
		t.Fatalf("expected HasHarnessFiles to be false when manifest is missing")
	}

	// Re-init restores manifest.
	if err := InitWorkspace(dir, false); err != nil {
		t.Fatalf("InitWorkspace re-init failed: %v", err)
	}

	if !HasHarnessFiles(dir) {
		t.Fatalf("expected HasHarnessFiles to be true after re-init")
	}

	// Stale manifest hash -> HasHarnessFiles returns false.
	m, err := readHarnessManifest(dir)
	if err != nil {
		t.Fatalf("readHarnessManifest failed: %v", err)
	}

	m.Files[".opencode/agents/dxc/implement.md"] = "stale-digest"
	if err := writeHarnessManifest(dir, m.Files); err != nil {
		t.Fatalf("writeHarnessManifest failed: %v", err)
	}

	if HasHarnessFiles(dir) {
		t.Fatalf("expected HasHarnessFiles to be false when manifest has stale digest")
	}

	// Create custom user files, custom profiles, and .dxc.yaml override.
	customAgent := filepath.Join(dir, ".opencode", "agents", "custom.md")
	if err := os.WriteFile(customAgent, []byte("custom agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	customSkill := filepath.Join(dir, ".agents", "skills", "my-skill", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(customSkill), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(customSkill, []byte("custom skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Corrupt a dxc system agent file to verify it gets overwritten.
	sysAgent := filepath.Join(dir, ".opencode", "agents", "dxc", "implement.md")
	if err := os.WriteFile(sysAgent, []byte("outdated system agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Add a custom profile to .pi/dxc-profiles.json and corrupt a dxc-* profile.
	piPath := filepath.Join(dir, ".pi", "dxc-profiles.json")
	if err := os.WriteFile(piPath, []byte(`{"profiles":{"dxc-implement":{"model":"old"},"my-pi-profile":{"model":"custom"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Add a custom profile to .codex/config.toml and corrupt a dxc-* profile.
	codexPath := filepath.Join(dir, ".codex", "config.toml")
	if err := os.WriteFile(codexPath, []byte("[features]\ncodex_hooks = true\n\n[profiles.dxc-implement]\ndeveloper_instructions = \"\"\"\nold\n\"\"\"\n\n[profiles.my-agent]\nsandbox_mode = \"read-only\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Override max_iterations in .dxc.yaml.
	dxcYAML := filepath.Join(dir, ".dxc.yaml")
	if err := os.WriteFile(dxcYAML, []byte("max_iterations: 9\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := InitWorkspace(dir, false); err != nil {
		t.Fatalf("InitWorkspace sync failed: %v", err)
	}

	if !HasHarnessFiles(dir) {
		t.Fatalf("expected HasHarnessFiles to be true after sync")
	}

	// System agent should be updated.
	sysBytes, err := os.ReadFile(sysAgent)
	if err != nil {
		t.Fatal(err)
	}

	if string(sysBytes) == "outdated system agent\n" {
		t.Fatalf("expected system agent to be overwritten")
	}

	// Custom files should be preserved.
	if got, err := os.ReadFile(customAgent); err != nil || string(got) != "custom agent\n" {
		t.Fatalf("expected custom agent to be preserved, got %q (%v)", string(got), err)
	}

	if got, err := os.ReadFile(customSkill); err != nil || string(got) != "custom skill\n" {
		t.Fatalf("expected custom skill to be preserved, got %q (%v)", string(got), err)
	}

	// Custom .pi profile should be preserved while dxc-implement is updated.
	piBytes, err := os.ReadFile(piPath)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(piBytes), `"my-pi-profile"`) {
		t.Fatalf("expected custom .pi profile to be preserved, got:\n%s", string(piBytes))
	}

	if strings.Contains(string(piBytes), `"model": "old"`) {
		t.Fatalf("expected dxc-implement .pi profile to be updated, got:\n%s", string(piBytes))
	}

	// Custom .codex profile should be preserved while dxc-implement is updated.
	codexBytes, err := os.ReadFile(codexPath)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(codexBytes), `[profiles.my-agent]`) {
		t.Fatalf("expected custom .codex profile to be preserved, got:\n%s", string(codexBytes))
	}

	if strings.Contains(string(codexBytes), "\nold\n") {
		t.Fatalf("expected dxc-implement .codex profile to be updated, got:\n%s", string(codexBytes))
	}

	// .dxc.yaml override should be preserved.
	yamlBytes, err := os.ReadFile(dxcYAML)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(yamlBytes), "max_iterations: 9") {
		t.Fatalf("expected .dxc.yaml override to be preserved, got:\n%s", string(yamlBytes))
	}
}
