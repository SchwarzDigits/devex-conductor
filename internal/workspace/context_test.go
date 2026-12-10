package workspace

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var (
	samplePNG  = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
	sampleJPG  = []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}
	sampleGIF  = []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")
	sampleWEBP = []byte{'R', 'I', 'F', 'F', 0x24, 0x00, 0x00, 0x00, 'W', 'E', 'B', 'P', 'V', 'P', '8', ' '}
	samplePDF  = []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n")
)

func TestValidateAndPrepareContextFiles_AllowedTypes(t *testing.T) {
	uploads := []RawContextUpload{
		{Filename: "shot.png", Data: samplePNG},
		{Filename: "photo.jpg", Data: sampleJPG},
		{Filename: "anim.gif", Data: sampleGIF},
		{Filename: "img.webp", Data: sampleWEBP},
		{Filename: "spec.pdf", Data: samplePDF},
		{Filename: "notes.md", Data: []byte("# Notes\nHello UTF-8")},
	}

	got, err := ValidateAndPrepareContextFiles(uploads)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(got) != len(uploads) {
		t.Fatalf("expected %d files, got %d", len(uploads), len(got))
	}

	if !got[0].IsImage || got[0].ContentType != "image/png" {
		t.Errorf("expected png image, got %+v", got[0])
	}

	if !got[1].IsImage || got[1].ContentType != "image/jpeg" {
		t.Errorf("expected jpeg image, got %+v", got[1])
	}

	if !got[2].IsImage || got[2].ContentType != "image/gif" {
		t.Errorf("expected gif image, got %+v", got[2])
	}

	if !got[3].IsImage || got[3].ContentType != "image/webp" {
		t.Errorf("expected webp image, got %+v", got[3])
	}

	if got[4].IsImage || got[4].ContentType != "application/pdf" {
		t.Errorf("expected pdf, got %+v", got[4])
	}

	if got[5].IsImage || !strings.HasPrefix(got[5].ContentType, "text/plain") {
		t.Errorf("expected text/plain, got %+v", got[5])
	}
}

func TestValidateAndPrepareContextFiles_Rejections(t *testing.T) {
	t.Run("empty file", func(t *testing.T) {
		_, err := ValidateAndPrepareContextFiles([]RawContextUpload{{Filename: "empty.txt", Data: nil}})
		if err == nil {
			t.Fatal("expected error for empty file")
		}
	})

	t.Run("too many files", func(t *testing.T) {
		uploads := make([]RawContextUpload, MaxContextFiles+1)
		for i := range uploads {
			uploads[i] = RawContextUpload{Filename: "a.txt", Data: []byte("ok")}
		}

		_, err := ValidateAndPrepareContextFiles(uploads)
		if err == nil {
			t.Fatal("expected error for too many files")
		}
	})

	t.Run("oversized single file", func(t *testing.T) {
		big := bytes.Repeat([]byte("a"), MaxContextFileSize+1)

		_, err := ValidateAndPrepareContextFiles([]RawContextUpload{{Filename: "big.txt", Data: big}})
		if err == nil {
			t.Fatal("expected error for oversized file")
		}
	})

	t.Run("oversized total", func(t *testing.T) {
		chunk := bytes.Repeat([]byte("a"), 9<<20)
		uploads := []RawContextUpload{
			{Filename: "1.txt", Data: chunk},
			{Filename: "2.txt", Data: chunk},
			{Filename: "3.txt", Data: chunk},
		}

		_, err := ValidateAndPrepareContextFiles(uploads)
		if err == nil {
			t.Fatal("expected error for total size exceeding 25 MiB")
		}
	})

	t.Run("binary extension", func(t *testing.T) {
		_, err := ValidateAndPrepareContextFiles([]RawContextUpload{{Filename: "archive.zip", Data: []byte("plain")}})
		if err == nil {
			t.Fatal("expected error for .zip extension")
		}
	})

	t.Run("binary content with null bytes", func(t *testing.T) {
		_, err := ValidateAndPrepareContextFiles([]RawContextUpload{{Filename: "data.dat", Data: []byte{0x01, 0x00, 0x02}}})
		if err == nil {
			t.Fatal("expected error for binary content")
		}
	})
}

func TestValidateAndPrepareContextFiles_SanitizeAndDeduplicate(t *testing.T) {
	uploads := []RawContextUpload{
		{Filename: "image.png", Data: samplePNG},
		{Filename: "pasted-image.png", Data: samplePNG},
		{Filename: `C:\Users\dev\..\.hidden file (1).txt`, Data: []byte("hi")},
		{Filename: "hidden file (1).txt", Data: []byte("hi2")},
	}

	got, err := ValidateAndPrepareContextFiles(uploads)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.HasPrefix(got[0].Name, "screenshot-") || !strings.HasSuffix(got[0].Name, ".png") {
		t.Errorf("expected screenshot-*.png, got %q", got[0].Name)
	}

	if got[1].Name == got[0].Name {
		t.Errorf("expected deduplicated screenshot name, got duplicate %q", got[1].Name)
	}

	if !strings.HasSuffix(got[1].Name, "-2.png") {
		t.Errorf("expected -2.png suffix, got %q", got[1].Name)
	}

	if got[2].Name != "hidden-file-1-.txt" && got[2].Name != "hidden-file-1.txt" {
		// Note: "(1)" -> "-1-" before ".txt", so "hidden-file-1-.txt" or similar without leading dot or slashes
		if strings.ContainsAny(got[2].Name, `/\ `) || strings.HasPrefix(got[2].Name, ".") {
			t.Errorf("unsanitized filename: %q", got[2].Name)
		}
	}
}

func TestSaveListAndResolveContextFiles(t *testing.T) {
	workDir := t.TempDir()

	if list := ListContextFiles(workDir); len(list) != 0 {
		t.Fatalf("expected empty list before saving, got %d", len(list))
	}

	pending, err := ValidateAndPrepareContextFiles([]RawContextUpload{
		{Filename: "b.txt", Data: []byte("hello")},
		{Filename: "a.png", Data: samplePNG},
	})
	if err != nil {
		t.Fatalf("validate: %v", err)
	}

	saved, err := SaveContextFiles(workDir, pending)
	if err != nil {
		t.Fatalf("save: %v", err)
	}

	if len(saved) != 2 {
		t.Fatalf("expected 2 saved files, got %d", len(saved))
	}

	// Create a dotfile and subdirectory to ensure ListContextFiles ignores them.
	ctxDir := filepath.Join(workDir, filepath.FromSlash(ContextDirRel))
	if err := os.WriteFile(filepath.Join(ctxDir, ".DS_Store"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(ctxDir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}

	listed := ListContextFiles(workDir)
	if len(listed) != 2 {
		t.Fatalf("expected 2 listed files, got %d", len(listed))
	}

	if listed[0].Name != "a.png" || listed[1].Name != "b.txt" {
		t.Errorf("expected sorted [a.png, b.txt], got [%s, %s]", listed[0].Name, listed[1].Name)
	}

	if listed[0].RelPath != ".dxc/context/a.png" || !listed[0].IsImage {
		t.Errorf("unexpected metadata for a.png: %+v", listed[0])
	}

	// Resolve valid file
	resolved, err := ResolveContextFilePath(workDir, "a.png")
	if err != nil {
		t.Fatalf("resolve a.png: %v", err)
	}

	if !strings.HasSuffix(resolved, filepath.Join(".dxc", "context", "a.png")) {
		t.Errorf("unexpected resolved path: %s", resolved)
	}

	// Reject traversal, dotfiles, slashes, missing
	badNames := []string{"", ".", "..", ".DS_Store", "../a.png", "sub/a.png", `sub\a.png`, "missing.txt"}
	for _, bad := range badNames {
		if _, err := ResolveContextFilePath(workDir, bad); err == nil {
			t.Errorf("expected error resolving %q", bad)
		}
	}
}
