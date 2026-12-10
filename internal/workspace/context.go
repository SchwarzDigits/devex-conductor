package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	ContextDirRel       = ".dxc/context"
	MaxContextFiles     = 10
	MaxContextFileSize  = 10 << 20 // 10 MiB
	MaxContextTotalSize = 25 << 20 // 25 MiB
)

type ContextFileInfo struct {
	Name        string `json:"name"`
	RelPath     string `json:"rel_path"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	IsImage     bool   `json:"is_image"`
}

type RawContextUpload struct {
	Filename string
	Data     []byte
}

type PendingContextFile struct {
	Name        string
	ContentType string
	IsImage     bool
	Data        []byte
}

var rejectedBinaryExtensions = map[string]bool{
	".exe":    true,
	".dll":    true,
	".so":     true,
	".dylib":  true,
	".zip":    true,
	".tar":    true,
	".gz":     true,
	".7z":     true,
	".rar":    true,
	".bin":    true,
	".dmg":    true,
	".iso":    true,
	".db":     true,
	".sqlite": true,
}

var allowedImageExtByMIME = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/webp": ".webp",
	"image/gif":  ".gif",
}

var genericClipboardNames = map[string]bool{
	"":                 true,
	"image.png":        true,
	"image":            true,
	"blob":             true,
	"pasted-image.png": true,
}

// ValidateAndPrepareContextFiles validates uploaded context files and prepares
// sanitized, deduplicated filenames without touching the filesystem.
func ValidateAndPrepareContextFiles(uploads []RawContextUpload) ([]PendingContextFile, error) {
	if len(uploads) == 0 {
		return nil, nil
	}

	if len(uploads) > MaxContextFiles {
		return nil, fmt.Errorf("too many context files: maximum is %d, got %d", MaxContextFiles, len(uploads))
	}

	var totalSize int64

	usedNames := make(map[string]bool, len(uploads))
	pending := make([]PendingContextFile, 0, len(uploads))
	now := time.Now()

	for _, u := range uploads {
		size := int64(len(u.Data))
		if size == 0 {
			return nil, fmt.Errorf("context file %q is empty", u.Filename)
		}

		if size > MaxContextFileSize {
			return nil, fmt.Errorf("context file %q exceeds maximum size of 10 MiB", u.Filename)
		}

		totalSize += size
		if totalSize > MaxContextTotalSize {
			return nil, fmt.Errorf("total context upload size exceeds maximum of 25 MiB")
		}

		baseName := extractBaseFilename(u.Filename)

		ext := strings.ToLower(filepath.Ext(baseName))
		if rejectedBinaryExtensions[ext] {
			return nil, fmt.Errorf("context file %q has unsupported binary/archive extension %q", baseName, ext)
		}

		contentType, isImage, err := detectAllowedContentType(baseName, u.Data)
		if err != nil {
			return nil, err
		}

		sanitized := sanitizeContextFilename(baseName, contentType, isImage, now)
		uniqueName := deduplicateFilename(sanitized, func(candidate string) bool {
			return usedNames[strings.ToLower(candidate)]
		})
		usedNames[strings.ToLower(uniqueName)] = true

		pending = append(pending, PendingContextFile{
			Name:        uniqueName,
			ContentType: contentType,
			IsImage:     isImage,
			Data:        u.Data,
		})
	}

	return pending, nil
}

// SaveContextFiles persists validated context files into <workDir>/.dxc/context/.
func SaveContextFiles(workDir string, files []PendingContextFile) ([]ContextFileInfo, error) {
	if len(files) == 0 {
		return []ContextFileInfo{}, nil
	}

	contextDir := filepath.Clean(filepath.Join(workDir, filepath.FromSlash(ContextDirRel)))
	if err := os.MkdirAll(contextDir, 0o755); err != nil {
		return nil, fmt.Errorf("create context directory: %w", err)
	}

	saved := make([]ContextFileInfo, 0, len(files))
	for _, f := range files {
		finalName := deduplicateFilename(f.Name, func(candidate string) bool {
			_, err := os.Stat(filepath.Join(contextDir, candidate))

			return err == nil
		})

		targetPath := filepath.Clean(filepath.Join(contextDir, finalName))
		if !strings.HasPrefix(targetPath, contextDir+string(filepath.Separator)) {
			return nil, fmt.Errorf("invalid context file path %q", finalName)
		}

		if err := os.WriteFile(targetPath, f.Data, 0o644); err != nil {
			return nil, fmt.Errorf("write context file %q: %w", finalName, err)
		}

		saved = append(saved, ContextFileInfo{
			Name:        finalName,
			RelPath:     ContextDirRel + "/" + finalName,
			Size:        int64(len(f.Data)),
			ContentType: f.ContentType,
			IsImage:     f.IsImage,
		})
	}

	return saved, nil
}

// ListContextFiles returns sorted metadata for regular non-dotfile entries in <workDir>/.dxc/context/.
func ListContextFiles(workDir string) []ContextFileInfo {
	result := []ContextFileInfo{}
	if strings.TrimSpace(workDir) == "" {
		return result
	}

	contextDir := filepath.Join(workDir, filepath.FromSlash(ContextDirRel))

	entries, err := os.ReadDir(contextDir)
	if err != nil {
		return result
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}

		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}

		fullPath := filepath.Join(contextDir, name)
		contentType, isImage := sniffFileContentType(fullPath)
		result = append(result, ContextFileInfo{
			Name:        name,
			RelPath:     ContextDirRel + "/" + name,
			Size:        info.Size(),
			ContentType: contentType,
			IsImage:     isImage,
		})
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})

	return result
}

// ResolveContextFilePath validates a single-segment filename and resolves it inside <workDir>/.dxc/context/.
func ResolveContextFilePath(workDir, name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\\") {
		return "", fmt.Errorf("invalid context filename %q", name)
	}

	contextDir := filepath.Clean(filepath.Join(workDir, filepath.FromSlash(ContextDirRel)))

	targetPath := filepath.Clean(filepath.Join(contextDir, name))
	if !strings.HasPrefix(targetPath, contextDir+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid context file path %q", name)
	}

	info, err := os.Stat(targetPath)
	if err != nil {
		return "", err
	}

	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("context file %q is not a regular file", name)
	}

	return targetPath, nil
}

func extractBaseFilename(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if idx := strings.LastIndexAny(trimmed, "/\\"); idx >= 0 {
		trimmed = trimmed[idx+1:]
	}

	return trimmed
}

func detectAllowedContentType(name string, data []byte) (string, bool, error) {
	if bytes.HasPrefix(data, []byte("%PDF-")) {
		return "application/pdf", false, nil
	}

	sniffLen := min(len(data), 512)

	detected := http.DetectContentType(data[:sniffLen])
	if _, ok := allowedImageExtByMIME[detected]; ok {
		return detected, true, nil
	}

	if !bytes.Contains(data, []byte{0}) && utf8.Valid(data) {
		return "text/plain; charset=utf-8", false, nil
	}

	return "", false, fmt.Errorf("context file %q has unsupported or binary content type (%s)", name, detected)
}

func sanitizeContextFilename(baseName, contentType string, isImage bool, now time.Time) string {
	if isImage && genericClipboardNames[strings.ToLower(baseName)] {
		ext := allowedImageExtByMIME[contentType]
		if ext == "" {
			ext = ".png"
		}

		return fmt.Sprintf("screenshot-%s%s", now.Format("20060102-150405"), ext)
	}

	cleaned := strings.TrimLeft(baseName, ".")

	var b strings.Builder
	b.Grow(len(cleaned))

	prevHyphen := false

	for i := 0; i < len(cleaned); i++ {
		c := cleaned[i]

		isAllowed := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-'
		if isAllowed {
			if c == '-' {
				if !prevHyphen {
					b.WriteByte('-')

					prevHyphen = true
				}
			} else {
				b.WriteByte(c)

				prevHyphen = false
			}
		} else if !prevHyphen {
			b.WriteByte('-')

			prevHyphen = true
		}
	}

	result := strings.Trim(b.String(), "-")
	if result == "" || result == "." || result == ".." {
		if isImage {
			ext := allowedImageExtByMIME[contentType]
			if ext == "" {
				ext = ".png"
			}

			return fmt.Sprintf("screenshot-%s%s", now.Format("20060102-150405"), ext)
		}

		return "context-file.txt"
	}

	return result
}

func deduplicateFilename(name string, exists func(string) bool) string {
	if !exists(name) {
		return name
	}

	ext := filepath.Ext(name)

	stem := strings.TrimSuffix(name, ext)
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-%d%s", stem, i, ext)
		if !exists(candidate) {
			return candidate
		}
	}
}

func sniffFileContentType(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "application/octet-stream", false
	}
	defer f.Close()

	buf := make([]byte, 512)

	n, err := f.Read(buf)
	if err != nil && !errors.Is(err, io.EOF) {
		return "application/octet-stream", false
	}

	buf = buf[:n]

	if bytes.HasPrefix(buf, []byte("%PDF-")) {
		return "application/pdf", false
	}

	detected := http.DetectContentType(buf)
	if _, ok := allowedImageExtByMIME[detected]; ok {
		return detected, true
	}

	if strings.HasPrefix(detected, "text/") {
		return detected, false
	}

	return "text/plain; charset=utf-8", false
}
