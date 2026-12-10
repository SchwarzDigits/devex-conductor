package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolvePromptMentions(t *testing.T) {
	wsRoot := t.TempDir()
	workDir := filepath.Join(wsRoot, "repo-a--feat-x")
	otherRepo := filepath.Join(wsRoot, "repo-b")
	otherRepoLong := filepath.Join(wsRoot, "repo-b-api")

	if err := os.MkdirAll(filepath.Join(workDir, "internal", "app"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(otherRepo, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(otherRepoLong, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(workDir, "internal", "app", "main.go"), []byte("package app\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(workDir, "README.md"), []byte("# Readme\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	otherProjects := map[string]string{
		"repo-b":     otherRepo,
		"repo-b-api": otherRepoLong,
	}

	tests := []struct {
		name   string
		prompt string
		want   string
	}{
		{
			name:   "resolves project and file mentions",
			prompt: "Compare #repo-b with @internal/app/main.go and @README.md.",
			want:   "Compare ../repo-b with internal/app/main.go and README.md.",
		},
		{
			name:   "longest project id wins",
			prompt: "Check #repo-b-api and (#repo-b).",
			want:   "Check ../repo-b-api and (../repo-b).",
		},
		{
			name:   "preserves markdown headings emails decorators and unknown tokens",
			prompt: "## Heading\nContact user@example.com or @Override and #unknown-proj and @missing.go",
			want:   "## Heading\nContact user@example.com or @Override and #unknown-proj and @missing.go",
		},
		{
			name:   "rejects path traversal and directories",
			prompt: "Bad @../repo-b/file.go and @/etc/passwd and @internal/app",
			want:   "Bad @../repo-b/file.go and @/etc/passwd and @internal/app",
		},
		{
			name:   "does not match mid-word",
			prompt: "foo#repo-b bar@README.md",
			want:   "foo#repo-b bar@README.md",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolvePromptMentions(tc.prompt, workDir, otherProjects)
			if got != tc.want {
				t.Fatalf("ResolvePromptMentions() = %q, want %q", got, tc.want)
			}
		})
	}
}
