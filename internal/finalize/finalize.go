package finalize

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

type Mode string

const (
	ModeMessage Mode = "message"
	ModeCommit  Mode = "commit"
	ModePR      Mode = "pr"
	ModeNone    Mode = "none"
)

type Result struct {
	Mode          Mode   `json:"mode"`
	CommitMessage string `json:"commit_message,omitempty"`
	Output        string `json:"output,omitempty"`
}

func buildGitPathspecs(workDir string, excludePaths ...string) []string {
	specs := []string{".", ":!.dxc"}

	seen := make(map[string]struct{}, len(excludePaths))
	for _, p := range excludePaths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}

		rel := p
		if filepath.IsAbs(p) && workDir != "" {
			r, err := filepath.Rel(workDir, p)
			if err != nil {
				continue
			}

			rel = r
		}

		rel = filepath.ToSlash(filepath.Clean(rel))
		if rel == "." || rel == "" || strings.HasPrefix(rel, "../") {
			continue
		}

		if _, ok := seen[rel]; ok {
			continue
		}

		seen[rel] = struct{}{}
		specs = append(specs, ":(exclude,literal)"+rel)
	}

	return specs
}

func Run(ctx context.Context, workDir, planPath string, mode Mode, commitMessage string, excludePaths ...string) (Result, error) {
	if mode == "" {
		mode = ModeMessage
	}

	switch mode {
	case ModeNone:
		return Result{Mode: ModeNone}, nil

	case ModeMessage:
		msg := resolveCommitMessage(workDir, planPath, commitMessage)

		return Result{
			Mode:          ModeMessage,
			CommitMessage: msg,
			Output:        msg,
		}, nil

	case ModeCommit:
		pathspecs := buildGitPathspecs(workDir, excludePaths...)
		addArgs := append([]string{"-C", workDir, "add", "-A", "--"}, pathspecs...)

		addCmd := exec.CommandContext(ctx, "git", addArgs...)
		if out, err := addCmd.CombinedOutput(); err != nil {
			return Result{}, fmt.Errorf("git add failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}

		msg := resolveCommitMessage(workDir, planPath, commitMessage)
		commitCmd := exec.CommandContext(ctx, "git", "-C", workDir, "commit", "-m", msg)

		out, err := commitCmd.CombinedOutput()
		if err != nil {
			return Result{}, fmt.Errorf("git commit failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}

		return Result{
			Mode:          ModeCommit,
			CommitMessage: msg,
			Output:        strings.TrimSpace(string(out)),
		}, nil

	case ModePR:
		// Never merges back; commits any uncommitted worktree changes, pushes branch, and opens a draft PR/MR.
		var msg string

		pathspecs := buildGitPathspecs(workDir, excludePaths...)
		statusArgs := append([]string{"-C", workDir, "status", "--porcelain", "--"}, pathspecs...)

		statusOut, _ := exec.CommandContext(ctx, "git", statusArgs...).Output()
		if strings.TrimSpace(string(statusOut)) != "" {
			addArgs := append([]string{"-C", workDir, "add", "-A", "--"}, pathspecs...)

			addCmd := exec.CommandContext(ctx, "git", addArgs...)
			if out, err := addCmd.CombinedOutput(); err != nil {
				return Result{}, fmt.Errorf("git add failed: %w (%s)", err, strings.TrimSpace(string(out)))
			}

			msg = resolveCommitMessage(workDir, planPath, commitMessage)

			commitCmd := exec.CommandContext(ctx, "git", "-C", workDir, "commit", "-m", msg)
			if out, err := commitCmd.CombinedOutput(); err != nil {
				return Result{}, fmt.Errorf("git commit failed: %w (%s)", err, strings.TrimSpace(string(out)))
			}
		} else {
			msg = resolveCommitMessage(workDir, planPath, commitMessage)
		}

		pushCmd := exec.CommandContext(ctx, "git", "-C", workDir, "push", "-u", "origin", "HEAD")
		if out, err := pushCmd.CombinedOutput(); err != nil {
			return Result{}, fmt.Errorf("git push failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}

		out, err := createDraftPR(ctx, workDir, firstLine(msg), msg)
		if err != nil {
			return Result{}, err
		}

		return Result{
			Mode:          ModePR,
			CommitMessage: msg,
			Output:        out,
		}, nil

	default:
		return Result{}, fmt.Errorf("unsupported finalize mode %q", mode)
	}
}

func createDraftPR(ctx context.Context, workDir, title, body string) (string, error) {
	remoteOut, _ := exec.CommandContext(ctx, "git", "-C", workDir, "remote", "get-url", "origin").Output()
	isGitLab := strings.Contains(strings.ToLower(string(remoteOut)), "gitlab")

	if isGitLab {
		if _, err := exec.LookPath("glab"); err == nil {
			mrCmd := exec.CommandContext(ctx, "glab", "mr", "create", "--draft", "--title", title, "--description", body, "--yes")
			mrCmd.Dir = workDir

			out, err := mrCmd.CombinedOutput()
			if err != nil {
				return "", fmt.Errorf("glab mr create failed: %w (%s)", err, strings.TrimSpace(string(out)))
			}

			return strings.TrimSpace(string(out)), nil
		}
	}

	prCmd := exec.CommandContext(ctx, "gh", "pr", "create", "--draft", "--title", title, "--body", body)
	prCmd.Dir = workDir

	out, err := prCmd.CombinedOutput()
	if err != nil {
		if _, glabErr := exec.LookPath("glab"); glabErr == nil {
			mrCmd := exec.CommandContext(ctx, "glab", "mr", "create", "--draft", "--title", title, "--description", body, "--yes")
			mrCmd.Dir = workDir

			out2, err2 := mrCmd.CombinedOutput()
			if err2 == nil {
				return strings.TrimSpace(string(out2)), nil
			}
		}

		return "", fmt.Errorf("gh pr create failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	return strings.TrimSpace(string(out)), nil
}

var (
	mdLinkRe    = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	planTitleRe = regexp.MustCompile(`(?i)^(?:implementation\s+plan|plan)\s*:\s*`)
)

func resolveCommitMessage(workDir, planPath, commitMessage string) string {
	if normalized := NormalizeCommitMessage(commitMessage); normalized != "" {
		return normalized
	}

	return buildCommitMessage(workDir, planPath)
}

func stripThinkTags(s string) string {
	for {
		start := strings.Index(s, "<think>")
		if start == -1 {
			break
		}

		end := strings.Index(s[start:], "</think>")
		if end == -1 {
			s = s[:start]

			break
		}

		s = s[:start] + s[start+end+len("</think>"):]
	}

	return s
}

// NormalizeCommitMessage strips Markdown formatting and enforces a <=72-char
// single-line subject with body paragraphs wrapped at 72 characters.
func NormalizeCommitMessage(raw string) string {
	raw = stripThinkTags(strings.ReplaceAll(raw, "\r\n", "\n"))

	var cleanedLines []string

	for line := range strings.SplitSeq(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			continue
		}

		cleanedLines = append(cleanedLines, line)
	}

	var (
		rawParagraphs [][]string
		current       []string
	)

	for _, line := range cleanedLines {
		if strings.TrimSpace(line) == "" {
			if len(current) > 0 {
				rawParagraphs = append(rawParagraphs, current)
				current = nil
			}

			continue
		}

		current = append(current, line)
	}

	if len(current) > 0 {
		rawParagraphs = append(rawParagraphs, current)
	}

	if len(rawParagraphs) == 0 {
		return ""
	}

	subject := truncateWords(stripMarkdown(rawParagraphs[0][0]), 72)
	if subject == "" {
		return ""
	}

	var bodyParagraphs []string
	if len(rawParagraphs[0]) > 1 {
		bodyParagraphs = append(bodyParagraphs, wrapAt72(stripMarkdown(strings.Join(rawParagraphs[0][1:], " "))))
	}

	for _, p := range rawParagraphs[1:] {
		if wrapped := wrapAt72(stripMarkdown(strings.Join(p, " "))); wrapped != "" {
			bodyParagraphs = append(bodyParagraphs, wrapped)
		}
	}

	if len(bodyParagraphs) == 0 {
		return subject
	}

	return subject + "\n\n" + strings.Join(bodyParagraphs, "\n\n")
}

func buildCommitMessage(workDir, planPath string) string {
	commitType := "feat"
	title, objective := readPlanDetails(workDir, planPath)

	subjectText := ""
	if title != "" {
		subjectText = title
	} else if planPath != "" {
		base := strings.TrimSuffix(filepath.Base(planPath), filepath.Ext(planPath))
		if len(base) > 11 && base[4] == '-' && base[7] == '-' && base[10] == '-' {
			base = base[11:]
		}

		subjectText = strings.ReplaceAll(base, "-", " ")
	}

	if subjectText == "" {
		subjectText = "implement approved workflow plan"
	}

	lower := strings.ToLower(subjectText)
	if strings.HasPrefix(lower, "fix ") || strings.HasPrefix(lower, "fix:") || strings.Contains(lower, "bugfix") {
		commitType = "fix"
	}

	subjectText = stripMarkdown(subjectText)
	subjectText = strings.ToLower(subjectText)
	subject := truncateWords(commitType+": "+subjectText, 72)

	if objective == "" {
		return subject
	}

	body := wrapAt72(stripMarkdown(objective))
	if body == "" {
		return subject
	}

	return subject + "\n\n" + body
}

func readPlanDetails(workDir, planPath string) (title, objective string) {
	if planPath == "" {
		return "", ""
	}

	p := planPath
	if !filepath.IsAbs(p) && workDir != "" {
		p = filepath.Join(workDir, p)
	}

	data, err := os.ReadFile(p)
	if err != nil {
		return "", ""
	}

	section := ""

	var objLines []string

	for rawLine := range strings.SplitSeq(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "# ") && title == "" {
			title = planTitleRe.ReplaceAllString(strings.TrimSpace(strings.TrimPrefix(line, "# ")), "")

			continue
		}

		if after, ok := strings.CutPrefix(line, "## "); ok {
			sec := strings.ToLower(strings.TrimSpace(after))
			if strings.Contains(sec, "objective") {
				section = "objective"
			} else {
				section = "other"
			}

			continue
		}

		if strings.HasPrefix(line, "### ") {
			if section == "objective" && len(objLines) > 0 {
				section = "other"
			}

			continue
		}

		if section == "objective" {
			if line == "" {
				if len(objLines) > 0 {
					section = "other"
				}

				continue
			}

			objLines = append(objLines, line)
		}
	}

	objective = strings.Join(objLines, " ")

	return title, objective
}

func stripMarkdown(s string) string {
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = strings.ReplaceAll(s, "`", "")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")

	return strings.Join(strings.Fields(s), " ")
}

func truncateWords(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}

	cut := s[:maxLen]
	if idx := strings.LastIndexByte(cut, ' '); idx > 0 {
		return strings.TrimSpace(cut[:idx])
	}

	return strings.TrimSpace(cut)
}

func wrapAt72(text string) string {
	words := strings.Fields(text)
	if len(words) == 0 {
		return ""
	}

	var lines []string

	cur := words[0]
	for _, w := range words[1:] {
		if len(cur)+1+len(w) > 72 {
			lines = append(lines, cur)
			cur = w
		} else {
			cur += " " + w
		}
	}

	lines = append(lines, cur)

	return strings.Join(lines, "\n")
}

func firstLine(s string) string {
	if before, _, ok := strings.Cut(s, "\n"); ok {
		return before
	}

	return s
}
