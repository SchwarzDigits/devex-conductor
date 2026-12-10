package workspace

import (
	"bufio"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DiscoverAgents scans project, workspace, and user-global configuration
// locations to return sorted, deduplicated agent names per supported harness.
func DiscoverAgents(workspaceDir, projectDir string) map[string][]string {
	result := map[string][]string{
		"opencode": discoverOpenCodeAgents(workspaceDir, projectDir),
		"claude":   discoverClaudeAgents(workspaceDir, projectDir),
		"codex":    discoverCodexAgents(workspaceDir, projectDir),
		"pi":       discoverPiAgents(workspaceDir, projectDir),
	}

	return result
}

func discoverOpenCodeAgents(workspaceDir, projectDir string) []string {
	seen := make(map[string]struct{})

	var (
		configDirs []string
		rootDirs   []string
	)
	if projectDir != "" {
		rootDirs = append(rootDirs, projectDir)
		configDirs = append(configDirs, filepath.Join(projectDir, ".opencode"))
	}

	if workspaceDir != "" && workspaceDir != projectDir {
		rootDirs = append(rootDirs, workspaceDir)
		configDirs = append(configDirs, filepath.Join(workspaceDir, ".opencode"))
	}

	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		d := filepath.Join(xdg, "opencode")
		rootDirs = append(rootDirs, d)
		configDirs = append(configDirs, d)
	} else if home, err := os.UserHomeDir(); err == nil && home != "" {
		d := filepath.Join(home, ".config", "opencode")
		rootDirs = append(rootDirs, d)
		configDirs = append(configDirs, d)
	}

	for _, dir := range configDirs {
		agentsDir := filepath.Join(dir, "agents")
		_ = filepath.WalkDir(agentsDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return filepath.SkipDir
			}

			if d.IsDir() {
				return nil
			}

			if strings.HasSuffix(d.Name(), ".md") {
				rel, relErr := filepath.Rel(agentsDir, path)
				if relErr == nil {
					name := strings.TrimSuffix(filepath.ToSlash(rel), ".md")
					if name != "" {
						seen[name] = struct{}{}
					}
				}
			}

			return nil
		})
	}

	for _, root := range rootDirs {
		for _, fname := range []string{"opencode.json", "opencode.jsonc"} {
			p := filepath.Join(root, fname)

			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}

			cleaned := stripJSONComments(data)

			var parsed struct {
				Agent map[string]any `json:"agent"`
			}
			if err := json.Unmarshal(cleaned, &parsed); err == nil {
				for k := range parsed.Agent {
					if k != "" {
						seen[k] = struct{}{}
					}
				}
			}
		}
	}

	return sortedKeys(seen)
}

func discoverClaudeAgents(workspaceDir, projectDir string) []string {
	seen := make(map[string]struct{})

	var dirs []string
	if projectDir != "" {
		dirs = append(dirs, filepath.Join(projectDir, ".claude", "agents"))
	}

	if workspaceDir != "" && workspaceDir != projectDir {
		dirs = append(dirs, filepath.Join(workspaceDir, ".claude", "agents"))
	}

	if claudeDir := os.Getenv("CLAUDE_CONFIG_DIR"); claudeDir != "" {
		dirs = append(dirs, filepath.Join(claudeDir, "agents"))
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, ".claude", "agents"))
	}

	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}

		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
				continue
			}

			name := strings.TrimSuffix(entry.Name(), ".md")
			if name != "" {
				seen[name] = struct{}{}
			}
		}
	}

	return sortedKeys(seen)
}

func discoverCodexAgents(workspaceDir, projectDir string) []string {
	seen := make(map[string]struct{})

	var files []string
	if projectDir != "" {
		files = append(files, filepath.Join(projectDir, ".codex", "config.toml"))
	}

	if workspaceDir != "" && workspaceDir != projectDir {
		files = append(files, filepath.Join(workspaceDir, ".codex", "config.toml"))
	}

	if codexDir := os.Getenv("CODEX_CONFIG_DIR"); codexDir != "" {
		files = append(files, filepath.Join(codexDir, "config.toml"))
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		files = append(files, filepath.Join(home, ".codex", "config.toml"))
	}

	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}

		scanner := bufio.NewScanner(strings.NewReader(string(data)))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "[profiles.") || !strings.HasSuffix(line, "]") {
				continue
			}

			name := strings.TrimPrefix(line, "[profiles.")
			name = strings.TrimSuffix(name, "]")

			name = strings.Trim(strings.TrimSpace(name), `"'`)
			if name != "" && !strings.Contains(name, ".") {
				seen[name] = struct{}{}
			}
		}
	}

	return sortedKeys(seen)
}

func discoverPiAgents(workspaceDir, projectDir string) []string {
	seen := make(map[string]struct{})

	var dirs []string
	if projectDir != "" {
		dirs = append(dirs, filepath.Join(projectDir, ".pi"))
	}

	if workspaceDir != "" && workspaceDir != projectDir {
		dirs = append(dirs, filepath.Join(workspaceDir, ".pi"))
	}

	if piDir := os.Getenv("PI_CONFIG_DIR"); piDir != "" {
		dirs = append(dirs, piDir)
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, ".pi", "agent"))
	}

	for _, dir := range dirs {
		profilesPath := filepath.Join(dir, "dxc-profiles.json")
		if data, err := os.ReadFile(profilesPath); err == nil {
			var wrapped struct {
				Profiles map[string]any `json:"profiles"`
			}
			if err := json.Unmarshal(data, &wrapped); err == nil && len(wrapped.Profiles) > 0 {
				for k := range wrapped.Profiles {
					if k != "" {
						seen[k] = struct{}{}
					}
				}
			} else {
				var flat map[string]any
				if err := json.Unmarshal(data, &flat); err == nil {
					for k := range flat {
						if k != "" {
							seen[k] = struct{}{}
						}
					}
				}
			}
		}

		promptsDir := filepath.Join(dir, "prompts")
		if entries, err := os.ReadDir(promptsDir); err == nil {
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
					continue
				}

				name := strings.TrimSuffix(entry.Name(), ".md")
				if name != "" {
					seen[name] = struct{}{}
				}
			}
		}
	}

	return sortedKeys(seen)
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}

	sort.Strings(out)

	return out
}

// stripJSONComments removes // line comments and /* ... */ block comments
// outside of quoted strings so json.Unmarshal can parse JSONC files.
func stripJSONComments(src []byte) []byte {
	var b strings.Builder
	b.Grow(len(src))

	inString := false
	escaped := false

	for i := 0; i < len(src); i++ {
		c := src[i]
		if inString {
			b.WriteByte(c)

			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}

			continue
		}

		if c == '"' {
			inString = true

			b.WriteByte(c)

			continue
		}

		if c == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				i += 2
				for i < len(src) && src[i] != '\n' {
					i++
				}

				if i < len(src) {
					b.WriteByte('\n')
				}

				continue
			}

			if src[i+1] == '*' {
				i += 2
				for i+1 < len(src) && (src[i] != '*' || src[i+1] != '/') {
					i++
				}

				i++

				continue
			}
		}

		b.WriteByte(c)
	}

	return []byte(b.String())
}
