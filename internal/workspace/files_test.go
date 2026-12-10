package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestListProjectFiles_GitRepo(t *testing.T) {
	dir := t.TempDir()

	runGit := func(args ...string) {
		t.Helper()

		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}

	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test")

	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*.log\nignored_dir/\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "tracked.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit("add", ".gitignore", "tracked.go")
	runGit("commit", "-m", "initial")

	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "sub", "untracked.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "debug.log"), []byte("ignored\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(dir, "ignored_dir"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "ignored_dir", "secret.txt"), []byte("ignored\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := ListProjectFiles(dir)
	if err != nil {
		t.Fatalf("ListProjectFiles failed: %v", err)
	}

	want := []string{".gitignore", "sub/untracked.txt", "tracked.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListProjectFiles() = %v, want %v", got, want)
	}
}

func TestListProjectFiles_EmptyGitRepo(t *testing.T) {
	dir := t.TempDir()

	cmd := exec.Command("git", "-C", dir, "init")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %v\n%s", err, string(out))
	}

	got, err := ListProjectFiles(dir)
	if err != nil {
		t.Fatalf("ListProjectFiles failed: %v", err)
	}

	if len(got) != 0 {
		t.Fatalf("expected empty slice, got %v", got)
	}
}

func TestListProjectFiles_NonGitFallback(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "node_modules", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "node_modules", "pkg", "index.js"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(dir, ".dxc"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, ".dxc", "state.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := ListProjectFiles(dir)
	if err != nil {
		t.Fatalf("ListProjectFiles failed: %v", err)
	}

	want := []string{"README.md"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListProjectFiles() = %v, want %v", got, want)
	}
}
