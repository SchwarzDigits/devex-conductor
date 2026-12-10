package workspace

import (
	"encoding/json"
	"fmt"
	"strings"
)

var umlautReplacer = strings.NewReplacer(
	"ä", "ae",
	"ö", "oe",
	"ü", "ue",
	"ß", "ss",
	"Ä", "ae",
	"Ö", "oe",
	"Ü", "ue",
)

// BuildBranchAndTitlePrompt builds a single-turn, tool-free metadata classification prompt for the Specify agent.
func BuildBranchAndTitlePrompt(prompt string) string {
	return "You are performing a single-turn, metadata-only classification step prior to worktree setup.\n" +
		"Do NOT invoke any tools (no read, glob, grep, shell, edit, or skill calls), do NOT inspect files, do NOT create branches, worktrees, or plans, and do NOT ask clarifying questions.\n\n" +
		"Summarize the following task into a concise git branch name and run title in American English.\n" +
		"Respond with ONLY a valid JSON object: {\"branch\": \"...\", \"title\": \"...\"}\n\n" +
		"Rules:\n" +
		"- Summarize semantically in American English; NEVER copy or translate the prompt word-for-word.\n" +
		"- branch: must start with \"feat/\" or \"fix/\", followed by 2 to 4 lowercase ASCII keywords separated by hyphens, max 28 characters after the prefix.\n" +
		"- title: 3 to 6 words in Title Case, max 48 characters, no trailing punctuation, and no ellipses (\"...\").\n\n" +
		"Examples:\n" +
		"- Input: \"Add support for exporting reports as CSV files from the dashboard.\"\n" +
		"  Output: {\"branch\": \"feat/csv-report-export\", \"title\": \"Add CSV Report Export\"}\n" +
		"- Input: \"Fix pagination reset when clearing the filter input.\"\n" +
		"  Output: {\"branch\": \"fix/filter-pagination-reset\", \"title\": \"Fix Filter Pagination Reset\"}\n\n" +
		"Task:\n" + strings.TrimSpace(prompt)
}

// ParseBranchAndTitleJSON extracts, validates, and normalizes LLM-generated branch and title JSON.
func ParseBranchAndTitleJSON(raw string) (branch, title string, err error) {
	start := strings.IndexByte(raw, '{')

	end := strings.LastIndexByte(raw, '}')
	if start < 0 || end <= start {
		return "", "", fmt.Errorf("missing JSON object in derivation response")
	}

	var parsed struct {
		Branch string `json:"branch"`
		Title  string `json:"title"`
	}
	if err := json.Unmarshal([]byte(raw[start:end+1]), &parsed); err != nil {
		return "", "", fmt.Errorf("invalid derivation JSON: %w", err)
	}

	b := strings.TrimSpace(parsed.Branch)

	var prefix string

	switch {
	case strings.HasPrefix(b, "feat/"):
		prefix = "feat/"
		b = strings.TrimPrefix(b, "feat/")
		b = strings.TrimPrefix(b, "feat-")
	case strings.HasPrefix(b, "fix/"):
		prefix = "fix/"
		b = strings.TrimPrefix(b, "fix/")
		b = strings.TrimPrefix(b, "fix-")
	default:
		return "", "", fmt.Errorf("branch %q must start with \"feat/\" or \"fix/\"", b)
	}

	slug := slugify(b, 28)
	if slug == "" {
		return "", "", fmt.Errorf("branch %q produced an empty slug", parsed.Branch)
	}

	t := strings.Join(strings.Fields(parsed.Title), " ")
	t = strings.TrimRight(t, ".!?,;:")
	t = trimTitleAtWordBoundary(t, 48)

	t = strings.TrimRight(t, ".!?,;:")
	if t == "" {
		return "", "", fmt.Errorf("title is empty")
	}

	return prefix + slug, t, nil
}

func trimTitleAtWordBoundary(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}

	cut := string(runes[:maxRunes])
	if lastSpace := strings.LastIndex(cut, " "); lastSpace > maxRunes/2 {
		cut = cut[:lastSpace]
	}

	return strings.TrimSpace(cut)
}

func slugify(s string, maxLen int) string {
	s = umlautReplacer.Replace(s)
	s = strings.ToLower(s)

	var b strings.Builder

	prevDash := true
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)

			prevDash = false
		} else if !prevDash {
			b.WriteByte('-')

			prevDash = true
		}
	}

	slug := strings.Trim(b.String(), "-")
	if len(slug) > maxLen {
		slug = slug[:maxLen]
		if idx := strings.LastIndex(slug, "-"); idx > maxLen/2 {
			slug = slug[:idx]
		}

		slug = strings.Trim(slug, "-")
	}

	return slug
}
