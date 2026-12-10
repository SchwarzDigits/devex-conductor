package server

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SchwarzDigits/devex-conductor/internal/engine"
	"github.com/SchwarzDigits/devex-conductor/internal/workspace"
)

func (s *Server) resolvePromptMentions(run engine.RunState, prompt string) string {
	baseDir := run.WorkDir
	if baseDir == "" {
		baseDir = run.RepoDir
	}

	if baseDir == "" {
		return prompt
	}

	var otherProjects map[string]string

	if s.workspaceDir != "" {
		if projects, err := workspace.ScanWorkspace(s.workspaceDir); err == nil {
			otherProjects = make(map[string]string, len(projects))

			cleanRepoDir := filepath.Clean(run.RepoDir)
			for _, p := range projects {
				if p.ID == run.ProjectID {
					continue
				}

				if run.RepoDir != "" && filepath.Clean(p.Path) == cleanRepoDir {
					continue
				}

				otherProjects[p.ID] = p.Path
			}
		}
	}

	return ResolvePromptMentions(prompt, baseDir, otherProjects)
}

// ResolvePromptMentions rewrites valid #project and @file mentions in prompt
// into concrete paths relative to baseDir. Unmatched tokens (emails, Markdown
// headings, code annotations, or non-existent files) are preserved verbatim.
func ResolvePromptMentions(prompt, baseDir string, otherProjects map[string]string) string {
	if prompt == "" || baseDir == "" {
		return prompt
	}

	cleanBaseDir := filepath.Clean(baseDir)

	projectIDs := make([]string, 0, len(otherProjects))
	for id := range otherProjects {
		if id != "" {
			projectIDs = append(projectIDs, id)
		}
	}
	// Sort longest-first so prefix-overlapping project IDs match greedily.
	sort.Slice(projectIDs, func(i, j int) bool {
		if len(projectIDs[i]) != len(projectIDs[j]) {
			return len(projectIDs[i]) > len(projectIDs[j])
		}

		return projectIDs[i] < projectIDs[j]
	})

	var out strings.Builder
	out.Grow(len(prompt))

	i := 0
	for i < len(prompt) {
		ch := prompt[i]
		if (ch == '#' || ch == '@') && isMentionBoundaryPrefix(prompt, i) {
			if ch == '#' {
				if i+1 < len(prompt) && prompt[i+1] == '#' {
					out.WriteByte(ch)

					i++

					continue
				}

				rest := prompt[i+1:]
				matched := false

				for _, id := range projectIDs {
					if strings.HasPrefix(rest, id) && isMentionBoundarySuffix(rest, len(id)) {
						cleanProjPath := filepath.Clean(otherProjects[id])
						if rel, err := filepath.Rel(cleanBaseDir, cleanProjPath); err == nil {
							out.WriteString(filepath.ToSlash(rel))

							i += 1 + len(id)
							matched = true

							break
						}
					}
				}

				if matched {
					continue
				}
			} else if ch == '@' {
				rest := prompt[i+1:]

				tokenEnd := findNonWhitespaceEnd(rest)
				if tokenEnd > 0 {
					rawToken := rest[:tokenEnd]

					cleanToken := stripTrailingSentencePunct(rawToken)
					if cleanToken != "" && isSafeRelativeFile(cleanBaseDir, cleanToken) {
						out.WriteString(cleanToken)
						i += 1 + len(cleanToken)

						continue
					}
				}
			}
		}

		_, size := utf8.DecodeRuneInString(prompt[i:])
		out.WriteString(prompt[i : i+size])
		i += size
	}

	return out.String()
}

func isMentionBoundaryPrefix(s string, idx int) bool {
	if idx == 0 {
		return true
	}

	r, _ := utf8.DecodeLastRuneInString(s[:idx])
	if unicode.IsSpace(r) {
		return true
	}

	switch r {
	case '(', '[', '"', '\'', '`':
		return true
	default:
		return false
	}
}

func isMentionBoundarySuffix(rest string, offset int) bool {
	if offset >= len(rest) {
		return true
	}

	r, _ := utf8.DecodeRuneInString(rest[offset:])
	if unicode.IsSpace(r) {
		return true
	}

	switch r {
	case '.', ',', ';', ':', '!', '?', ')', ']', '"', '\'', '`':
		return true
	default:
		return false
	}
}

func findNonWhitespaceEnd(s string) int {
	for i, r := range s {
		if unicode.IsSpace(r) {
			return i
		}
	}

	return len(s)
}

func stripTrailingSentencePunct(token string) string {
	for len(token) > 0 {
		last := token[len(token)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?', ')', ']', '"', '\'', '`':
			token = token[:len(token)-1]
		default:
			return token
		}
	}

	return token
}

func isSafeRelativeFile(cleanBaseDir, relPath string) bool {
	if relPath == "" || filepath.IsAbs(relPath) || strings.HasPrefix(relPath, "/") || strings.HasPrefix(relPath, "\\") {
		return false
	}

	cleanRel := filepath.Clean(filepath.FromSlash(relPath))
	if cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return false
	}

	fullPath := filepath.Join(cleanBaseDir, cleanRel)

	relCheck, err := filepath.Rel(cleanBaseDir, fullPath)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return false
	}

	info, err := os.Stat(fullPath)
	if err != nil {
		return false
	}

	return !info.IsDir()
}
