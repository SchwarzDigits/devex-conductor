package workspace

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/SchwarzDigits/devex-conductor/assets"
	"github.com/SchwarzDigits/devex-conductor/internal/config"

	"gopkg.in/yaml.v3"
)

// DefaultDXCYAML is the default configuration template for .dxc.yaml.
const DefaultDXCYAML = `max_iterations: 5
cleanup_artifacts: true
phases:
  metadata:
    harness: opencode
    effort: low
  spec:
    harness: opencode
    effort: high
  implement:
    harness: opencode
    effort: low
  review:
    enabled: true
    harness: opencode
    effort: medium
  verify:
    enabled: true
  coverage:
    enabled: false
    harness: opencode
    effort: medium
  finalize:
    mode: message
    harness: opencode
    effort: low
`

// InitWorkspace scaffolds .dxc.yaml and native harness assets into targetDir.
// If force is true, existing dxc harness configurations and agent templates are
// cleanly removed before being freshly recreated from embedded assets.
func InitWorkspace(targetDir string, force bool) error {
	absDir, err := filepath.Abs(targetDir)
	if err != nil {
		return fmt.Errorf("resolve target dir: %w", err)
	}

	target := filepath.Join(absDir, ".dxc.yaml")
	if _, err := os.Stat(target); err != nil || force {
		if err := os.WriteFile(target, []byte(DefaultDXCYAML), 0o644); err != nil {
			return fmt.Errorf("write .dxc.yaml: %w", err)
		}
	} else {
		if err := supplementDXCYAML(target); err != nil {
			return fmt.Errorf("supplement .dxc.yaml: %w", err)
		}
	}

	if force {
		cleanDirs := []string{
			filepath.Join(absDir, ".opencode", "agents", "dxc"),
			filepath.Join(absDir, ".claude", "agents"),
			filepath.Join(absDir, ".claude", "commands"),
			filepath.Join(absDir, ".claude", "mcp"),
			filepath.Join(absDir, ".codex"),
			filepath.Join(absDir, ".pi"),
			filepath.Join(absDir, ".agents", "skills", "dxc-worktree-setup"),
		}
		for _, d := range cleanDirs {
			_ = os.RemoveAll(d)
		}
	}

	err = fs.WalkDir(assets.HarnessAssets, "harness", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if path == "harness" || d.Name() == ".gitkeep" {
			return nil
		}

		rel := strings.TrimPrefix(path, "harness/")

		dest := filepath.Join(absDir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(dest, 0o755)
		}

		if !force {
			if _, err := os.Stat(dest); err == nil {
				if rel == ".pi/dxc-profiles.json" {
					data, err := assets.HarnessAssets.ReadFile(path)
					if err != nil {
						return err
					}

					return supplementPiProfiles(dest, data)
				}

				if rel == ".codex/config.toml" {
					data, err := assets.HarnessAssets.ReadFile(path)
					if err != nil {
						return err
					}

					return supplementCodexConfig(dest, data)
				}
			}
		}

		data, err := assets.HarnessAssets.ReadFile(path)
		if err != nil {
			return err
		}

		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}

		mode := os.FileMode(0o644)
		if strings.HasSuffix(dest, ".sh") {
			mode = 0o755
		}

		return os.WriteFile(dest, data, mode)
	})
	if err != nil {
		return fmt.Errorf("scaffold harness assets: %w", err)
	}

	if err := EnsureGitIgnoreEntry(absDir, ".dxc/"); err != nil {
		return err
	}

	digests, err := computeEmbeddedHarnessDigests()
	if err != nil {
		return fmt.Errorf("compute harness manifest: %w", err)
	}

	if err := writeHarnessManifest(absDir, digests); err != nil {
		return fmt.Errorf("write harness manifest: %w", err)
	}

	return nil
}

// EnsureGitIgnoreEntry ensures entry is listed in .gitignore in dir.
func EnsureGitIgnoreEntry(dir, entry string) error {
	giPath := filepath.Join(dir, ".gitignore")

	data, err := os.ReadFile(giPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	trimmedEntry := strings.TrimSuffix(entry, "/")

	for line := range strings.SplitSeq(string(data), "\n") {
		l := strings.TrimSpace(line)
		if l == entry || l == trimmedEntry {
			return nil
		}
	}

	content := string(data)
	if len(content) > 0 && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}

	content += entry + "\n"

	return os.WriteFile(giPath, []byte(content), 0o644)
}

// HasGlobalConfig reports whether .dxc.yaml exists in dir.
func HasGlobalConfig(dir string) bool {
	fi, err := os.Stat(filepath.Join(dir, ".dxc.yaml"))

	return err == nil && !fi.IsDir()
}

// HasHarnessFiles reports whether required native harness configuration files exist in dir.
func HasHarnessFiles(dir string) bool {
	requiredDirs := []string{
		filepath.Join(dir, ".opencode", "agents", "dxc"),
		filepath.Join(dir, ".claude", "agents"),
		filepath.Join(dir, ".agents", "skills"),
	}
	for _, p := range requiredDirs {
		fi, err := os.Stat(p)
		if err != nil || !fi.IsDir() {
			return false
		}
	}

	requiredFiles := []string{
		filepath.Join(dir, ".opencode", "agents", "dxc", "metadata.md"),
		filepath.Join(dir, ".opencode", "agents", "dxc", "spec.md"),
		filepath.Join(dir, ".opencode", "agents", "dxc", "implement.md"),
		filepath.Join(dir, ".opencode", "agents", "dxc", "review.md"),
		filepath.Join(dir, ".opencode", "agents", "dxc", "coverage.md"),
		filepath.Join(dir, ".opencode", "agents", "dxc", "finalize.md"),
		filepath.Join(dir, ".claude", "agents", "dxc-metadata.md"),
		filepath.Join(dir, ".claude", "agents", "dxc-spec.md"),
		filepath.Join(dir, ".claude", "agents", "dxc-implement.md"),
		filepath.Join(dir, ".claude", "agents", "dxc-review.md"),
		filepath.Join(dir, ".claude", "agents", "dxc-coverage.md"),
		filepath.Join(dir, ".claude", "agents", "dxc-finalize.md"),
		filepath.Join(dir, ".pi", "prompts", "dxc-metadata.md"),
		filepath.Join(dir, ".pi", "prompts", "dxc-finalize.md"),
		filepath.Join(dir, ".pi", "dxc-profiles.json"),
		filepath.Join(dir, ".codex", "config.toml"),
	}
	for _, p := range requiredFiles {
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() {
			return false
		}
	}

	if !hasPiProfiles(filepath.Join(dir, ".pi", "dxc-profiles.json"), "dxc-metadata", "dxc-finalize") ||
		!hasCodexProfiles(filepath.Join(dir, ".codex", "config.toml"), "dxc-metadata", "dxc-finalize") {
		return false
	}

	manifest, err := readHarnessManifest(dir)
	if err != nil {
		return false
	}

	embedded, err := computeEmbeddedHarnessDigests()
	if err != nil {
		return false
	}

	for rel, digest := range embedded {
		if manifest.Files[rel] != digest {
			return false
		}

		fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil || fi.IsDir() {
			return false
		}
	}

	return true
}

const harnessManifestRelPath = ".dxc/harness-manifest.json"

type harnessManifest struct {
	Files map[string]string `json:"files"`
}

func computeEmbeddedHarnessDigests() (map[string]string, error) {
	files := make(map[string]string)

	err := fs.WalkDir(assets.HarnessAssets, "harness", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if path == "harness" || d.IsDir() || d.Name() == ".gitkeep" {
			return nil
		}

		data, err := assets.HarnessAssets.ReadFile(path)
		if err != nil {
			return err
		}

		sum := sha256.Sum256(data)
		rel := strings.TrimPrefix(path, "harness/")
		files[rel] = hex.EncodeToString(sum[:])

		return nil
	})
	if err != nil {
		return nil, err
	}

	return files, nil
}

func readHarnessManifest(dir string) (harnessManifest, error) {
	var m harnessManifest

	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(harnessManifestRelPath)))
	if err != nil {
		return m, err
	}

	if err := json.Unmarshal(data, &m); err != nil {
		return m, err
	}

	return m, nil
}

func writeHarnessManifest(dir string, files map[string]string) error {
	manifestPath := filepath.Join(dir, filepath.FromSlash(harnessManifestRelPath))
	if err := os.MkdirAll(filepath.Dir(manifestPath), 0o755); err != nil {
		return err
	}

	out, err := json.MarshalIndent(harnessManifest{Files: files}, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(manifestPath, append(out, '\n'), 0o644)
}

func hasPiProfiles(path string, names ...string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}

	var parsed struct {
		Profiles map[string]json.RawMessage `json:"profiles"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return false
	}

	for _, n := range names {
		if _, ok := parsed.Profiles[n]; !ok {
			return false
		}
	}

	return true
}

func hasCodexProfiles(path string, names ...string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}

	content := string(data)
	for _, n := range names {
		if !strings.Contains(content, "[profiles."+n+"]") {
			return false
		}
	}

	return true
}

func supplementDXCYAML(path string) error {
	existingData, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	var existingDoc, defaultDoc yaml.Node
	if err := yaml.Unmarshal(existingData, &existingDoc); err != nil {
		return err
	}

	if err := yaml.Unmarshal([]byte(DefaultDXCYAML), &defaultDoc); err != nil {
		return err
	}

	if len(existingDoc.Content) == 0 || existingDoc.Content[0].Kind != yaml.MappingNode {
		return os.WriteFile(path, []byte(DefaultDXCYAML), 0o644)
	}

	if len(defaultDoc.Content) == 0 || defaultDoc.Content[0].Kind != yaml.MappingNode {
		return nil
	}

	existingRoot := existingDoc.Content[0]
	defaultRoot := defaultDoc.Content[0]
	mergeMissingMappingKeys(existingRoot, defaultRoot)

	if phasesNode := findMappingValue(existingRoot, "phases"); phasesNode != nil {
		config.OrderPhasesMappingNode(phasesNode)
	}

	var buf bytes.Buffer

	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)

	if err := enc.Encode(&existingDoc); err != nil {
		return err
	}

	_ = enc.Close()

	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func mergeMissingMappingKeys(dst, src *yaml.Node) {
	if dst == nil || src == nil || dst.Kind != yaml.MappingNode || src.Kind != yaml.MappingNode {
		return
	}

	for i := 0; i+1 < len(src.Content); i += 2 {
		sKey := src.Content[i]
		sVal := src.Content[i+1]

		dVal := findMappingValue(dst, sKey.Value)
		if dVal == nil {
			dst.Content = append(dst.Content, sKey, sVal)

			continue
		}

		if dVal.Kind == yaml.MappingNode && sVal.Kind == yaml.MappingNode {
			mergeMissingMappingKeys(dVal, sVal)
		}
	}
}

func findMappingValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}

	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}

	return nil
}

func supplementPiProfiles(dest string, defaultData []byte) error {
	existingData, err := os.ReadFile(dest)
	if err != nil {
		return err
	}

	var existingMap, defaultMap map[string]any
	if err := json.Unmarshal(existingData, &existingMap); err != nil {
		return err
	}

	if err := json.Unmarshal(defaultData, &defaultMap); err != nil {
		return err
	}

	existingProfiles, _ := existingMap["profiles"].(map[string]any)
	defaultProfiles, _ := defaultMap["profiles"].(map[string]any)

	if existingProfiles == nil {
		existingProfiles = make(map[string]any)
		existingMap["profiles"] = existingProfiles
	}

	changed := false

	for k, v := range defaultProfiles {
		if strings.HasPrefix(k, "dxc-") {
			existingJSON, _ := json.Marshal(existingProfiles[k])

			defaultJSON, _ := json.Marshal(v)
			if !bytes.Equal(existingJSON, defaultJSON) {
				existingProfiles[k] = v
				changed = true
			}

			continue
		}

		if _, ok := existingProfiles[k]; !ok {
			existingProfiles[k] = v
			changed = true
		}
	}

	if !changed {
		return nil
	}

	out, err := json.MarshalIndent(existingMap, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(dest, append(out, '\n'), 0o644)
}

func supplementCodexConfig(dest string, defaultData []byte) error {
	existingData, err := os.ReadFile(dest)
	if err != nil {
		return err
	}

	existingStr := strings.ReplaceAll(string(existingData), "\r\n", "\n")
	defaultBlocks := extractCodexProfileBlocks(strings.ReplaceAll(string(defaultData), "\r\n", "\n"))

	defaultByName := make(map[string]string, len(defaultBlocks))
	for _, b := range defaultBlocks {
		defaultByName[b.name] = b.content
	}

	lines := strings.Split(existingStr, "\n")

	var outLines []string

	seenProfiles := make(map[string]bool)
	inMultiline := false
	skipProfile := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inMultiline && strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			skipProfile = false

			if after, ok := strings.CutPrefix(trimmed, "[profiles."); ok {
				profName := strings.TrimSuffix(after, "]")
				if strings.HasPrefix(profName, "dxc-") {
					if newContent, ok := defaultByName[profName]; ok {
						seenProfiles[profName] = true

						outLines = append(outLines, strings.Split(newContent, "\n")...)
						skipProfile = true

						continue
					}
				}
			}
		}

		if !skipProfile {
			outLines = append(outLines, line)
		}

		if countTripleQuotes(line)%2 == 1 {
			inMultiline = !inMultiline
		}
	}

	var toAppend []string

	for _, b := range defaultBlocks {
		if !seenProfiles[b.name] {
			toAppend = append(toAppend, b.content)
		}
	}

	out := strings.TrimRight(strings.Join(outLines, "\n"), "\n")
	if len(toAppend) > 0 {
		out = out + "\n\n" + strings.Join(toAppend, "\n\n")
	}

	out += "\n"
	if out == existingStr {
		return nil
	}

	return os.WriteFile(dest, []byte(out), 0o644)
}

func countTripleQuotes(line string) int {
	return strings.Count(line, `"""`)
}

type codexProfileBlock struct {
	name    string
	content string
}

func extractCodexProfileBlocks(tomlContent string) []codexProfileBlock {
	lines := strings.Split(tomlContent, "\n")

	var (
		blocks       []codexProfileBlock
		currentName  string
		currentLines []string
	)

	inMultiline := false
	flush := func() {
		if currentName != "" {
			blocks = append(blocks, codexProfileBlock{
				name:    currentName,
				content: strings.TrimSpace(strings.Join(currentLines, "\n")),
			})
		}
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inMultiline && strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			flush()

			currentName = ""
			currentLines = nil

			if after, ok := strings.CutPrefix(trimmed, "[profiles."); ok {
				currentName = strings.TrimSuffix(after, "]")
				currentLines = []string{line}
			}

			continue
		}

		if currentName != "" {
			currentLines = append(currentLines, line)
		}

		if countTripleQuotes(line)%2 == 1 {
			inMultiline = !inMultiline
		}
	}

	flush()

	return blocks
}

// EnsureGlobalConfig writes DefaultDXCYAML to dir/.dxc.yaml if it does not already exist.
func EnsureGlobalConfig(dir string) error {
	target := filepath.Join(dir, ".dxc.yaml")
	if _, err := os.Stat(target); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat .dxc.yaml: %w", err)
	}

	if err := os.WriteFile(target, []byte(DefaultDXCYAML), 0o644); err != nil {
		return fmt.Errorf("write .dxc.yaml: %w", err)
	}

	return nil
}
