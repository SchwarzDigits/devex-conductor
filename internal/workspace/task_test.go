package workspace

import (
	"strings"
	"testing"
)

func TestBuildBranchAndTitlePrompt(t *testing.T) {
	p := BuildBranchAndTitlePrompt("Shrink dialog arrow")
	for _, want := range []string{
		"Shrink dialog arrow",
		"single-turn, metadata-only classification",
		"Do NOT invoke any tools",
		"feat/",
		"fix/",
		"American English",
		"NEVER copy or translate the prompt word-for-word",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("expected prompt to contain %q, got %q", want, p)
		}
	}
}

func TestParseBranchAndTitleJSON(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		wantBranch string
		wantTitle  string
		wantErr    bool
	}{
		{
			name:       "valid json",
			raw:        `{"branch":"feat/shrink-dialog-arrow","title":"Shrink Dialog Arrow"}`,
			wantBranch: "feat/shrink-dialog-arrow",
			wantTitle:  "Shrink Dialog Arrow",
		},
		{
			name:       "markdown fenced json with trailing punctuation and fix-fix",
			raw:        "```json\n{\"branch\": \"fix/fix-sse-reconnect-loop\", \"title\": \"Fix SSE Reconnect Loop.\"}\n```",
			wantBranch: "fix/sse-reconnect-loop",
			wantTitle:  "Fix SSE Reconnect Loop",
		},
		{
			name:       "feat-feat prefix stripped and whitespace collapsed",
			raw:        `{"branch": "feat/feat-verify-tool-logs", "title": "  Show   Tool   Logs!  "}`,
			wantBranch: "feat/verify-tool-logs",
			wantTitle:  "Show Tool Logs",
		},
		{
			name:       "long title trimmed at word boundary without ellipsis",
			raw:        `{"branch": "feat/add-telemetry-logs", "title": "Add Granular Verify Tool Telemetry and Execution Logs"}`,
			wantBranch: "feat/add-telemetry-logs",
			wantTitle:  "Add Granular Verify Tool Telemetry and",
		},
		{
			name:    "missing json object",
			raw:     "Sorry, I cannot help with that.",
			wantErr: true,
		},
		{
			name:    "malformed json",
			raw:     `{"branch": "feat/test", "title": }`,
			wantErr: true,
		},
		{
			name:    "invalid branch prefix",
			raw:     `{"branch": "chore/update-deps", "title": "Update Dependencies"}`,
			wantErr: true,
		},
		{
			name:    "empty branch slug",
			raw:     `{"branch": "feat/---", "title": "Valid Title"}`,
			wantErr: true,
		},
		{
			name:    "empty title",
			raw:     `{"branch": "feat/valid-branch", "title": "   ... "} `,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			branch, title, err := ParseBranchAndTitleJSON(tt.raw)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got branch=%q title=%q", branch, title)
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if branch != tt.wantBranch {
				t.Errorf("branch = %q, want %q", branch, tt.wantBranch)
			}

			if title != tt.wantTitle {
				t.Errorf("title = %q, want %q", title, tt.wantTitle)
			}

			if len([]rune(title)) > 48 {
				t.Errorf("title exceeds 48 runes: %q", title)
			}

			if strings.HasSuffix(title, "...") {
				t.Errorf("title must not end with ellipsis: %q", title)
			}
		})
	}
}
