package workspace

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// ListProjectFiles returns all non-ignored, relative file paths inside dir.
// It uses `git ls-files -co --exclude-standard -z` for Git repositories and
// falls back to walking the directory tree when dir is not a Git repository.
func ListProjectFiles(dir string) ([]string, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}

	if !info.IsDir() {
		return nil, fmt.Errorf("path is not a directory: %s", dir)
	}

	cmd := exec.Command("git", "-C", dir, "ls-files", "-co", "--exclude-standard", "-z")

	out, err := cmd.Output()
	if err == nil {
		return parseGitLsFilesOutput(out), nil
	}

	return walkProjectFiles(dir)
}

func parseGitLsFilesOutput(out []byte) []string {
	if len(out) == 0 {
		return []string{}
	}

	parts := bytes.Split(out, []byte{0})
	seen := make(map[string]struct{}, len(parts))

	files := make([]string, 0, len(parts))
	for _, part := range parts {
		if len(part) == 0 {
			continue
		}

		p := filepath.ToSlash(string(part))
		if p == "" || p == "." {
			continue
		}

		if _, exists := seen[p]; exists {
			continue
		}

		seen[p] = struct{}{}
		files = append(files, p)
	}

	sort.Strings(files)

	return files
}

func walkProjectFiles(dir string) ([]string, error) {
	var files []string

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == ".dxc" {
				return filepath.SkipDir
			}

			return nil
		}

		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}

		rel = filepath.ToSlash(rel)
		if rel != "" && rel != "." && !strings.HasPrefix(rel, "../") {
			files = append(files, rel)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Strings(files)

	return files, nil
}
