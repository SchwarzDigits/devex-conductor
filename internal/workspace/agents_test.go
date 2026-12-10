package workspace

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDiscoverAgentsMultiSource(t *testing.T) {
	wsDir := t.TempDir()
	projDir := t.TempDir()
	xdgDir := t.TempDir()
	claudeDir := t.TempDir()
	codexDir := t.TempDir()
	piDir := t.TempDir()

	t.Setenv("XDG_CONFIG_HOME", xdgDir)
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	t.Setenv("CODEX_CONFIG_DIR", codexDir)
	t.Setenv("PI_CONFIG_DIR", piDir)

	// OpenCode: .opencode/agents/**/*.md and opencode.jsonc
	if err := os.MkdirAll(filepath.Join(projDir, ".opencode", "agents", "dxc"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(projDir, ".opencode", "agents", "dxc", "spec.md"), []byte("spec"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(wsDir, "opencode.jsonc"), []byte(`{
		// comment
		"agent": {
			"ws-agent": {},
			"dxc/spec": {}
		}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(xdgDir, "opencode", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(xdgDir, "opencode", "agents", "global-oc.md"), []byte("oc"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Claude: .claude/agents/*.md
	if err := os.MkdirAll(filepath.Join(projDir, ".claude", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(projDir, ".claude", "agents", "dxc-implement.md"), []byte("impl"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(claudeDir, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(claudeDir, "agents", "global-claude.md"), []byte("claude"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Codex: [profiles.<name>]
	if err := os.MkdirAll(filepath.Join(wsDir, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(wsDir, ".codex", "config.toml"), []byte("[profiles.dxc-review]\nmodel = \"o3\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte("[profiles.\"global-codex\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pi: .pi/dxc-profiles.json and .pi/prompts/*.md
	if err := os.MkdirAll(filepath.Join(projDir, ".pi", "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(projDir, ".pi", "dxc-profiles.json"), []byte(`{"profiles":{"dxc-spec":{"tools":"read"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(piDir, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(piDir, "prompts", "global-pi.md"), []byte("pi"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := DiscoverAgents(wsDir, projDir)

	if !slices.Equal(got["opencode"], []string{"dxc/spec", "global-oc", "ws-agent"}) {
		t.Fatalf("unexpected opencode agents: %v", got["opencode"])
	}

	if !slices.Equal(got["claude"], []string{"dxc-implement", "global-claude"}) {
		t.Fatalf("unexpected claude agents: %v", got["claude"])
	}

	if !slices.Equal(got["codex"], []string{"dxc-review", "global-codex"}) {
		t.Fatalf("unexpected codex agents: %v", got["codex"])
	}

	if !slices.Equal(got["pi"], []string{"dxc-spec", "global-pi"}) {
		t.Fatalf("unexpected pi agents: %v", got["pi"])
	}
}
