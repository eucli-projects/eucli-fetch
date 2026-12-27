package archive

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSaveMarkdown_WritesFrontmatterAndAvoidsOverwrite(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 28, 4, 0, 0, 0, time.UTC)

	first, err := SaveMarkdown(dir, Entry{
		SourceURL: "https://example.com/docs/intro",
		FinalURL:  "https://example.com/docs/intro",
		Title:     "Intro: Getting Started / Quick?",
		Provider:  "deepseek",
		Content:   "# Intro\n\nHello world.",
		FetchedAt: now,
	})
	if err != nil {
		t.Fatalf("first save failed: %v", err)
	}
	if !strings.HasSuffix(first, ".md") {
		t.Fatalf("expected .md file, got %q", first)
	}
	raw, err := os.ReadFile(first)
	if err != nil {
		t.Fatalf("read saved file: %v", err)
	}
	text := string(raw)
	for _, want := range []string{"source_url:", "provider: \"deepseek\"", "fetched_at:", "# Intro", "Hello world."} {
		if !strings.Contains(text, want) {
			t.Fatalf("saved archive missing %q:\n%s", want, text)
		}
	}

	// Second save with identical title must create a distinct suffixed file rather than overwriting.
	second, err := SaveMarkdown(dir, Entry{
		SourceURL: "https://example.com/docs/intro",
		Title:     "Intro: Getting Started / Quick?",
		Provider:  "tavily",
		Content:   "# Second version",
		FetchedAt: now,
	})
	if err != nil {
		t.Fatalf("second save failed: %v", err)
	}
	if second == first {
		t.Fatalf("expected distinct path on collision, got identical %q", second)
	}
	if filepath.Dir(second) != dir {
		t.Fatalf("expected saved file inside %q, got %q", dir, second)
	}
}

func TestSaveMarkdown_RejectsTraversalFileName(t *testing.T) {
	dir := t.TempDir()
	saved, err := SaveMarkdown(dir, Entry{
		SourceURL: "https://example.com/../../../etc/passwd",
		Title:     "../../evil",
		Provider:  "jina",
		Content:   "safe body",
		FetchedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	rel, err := filepath.Rel(dir, saved)
	if err != nil || strings.HasPrefix(rel, "..") || strings.Contains(rel, string(filepath.Separator)) {
		t.Fatalf("expected sanitized single-level filename inside target dir, got %q (rel=%q)", saved, rel)
	}
}
