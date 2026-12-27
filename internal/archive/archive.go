package archive

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxSlugRunes      = 80
	maxCollisionIndex = 1000
)

// Entry describes one fetched document to persist as an archived Markdown file with YAML frontmatter.
type Entry struct {
	SourceURL string
	FinalURL  string
	Title     string
	Provider  string
	Content   string
	FetchedAt time.Time
}

// SaveMarkdown writes entry into dir using a sanitized filename and atomic O_CREATE|O_EXCL anti-overwrite allocation.
func SaveMarkdown(dir string, entry Entry) (string, error) {
	absDir, err := filepath.Abs(strings.TrimSpace(dir))
	if err != nil {
		return "", fmt.Errorf("解析归档目录 %q 失败: %w", dir, err)
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return "", fmt.Errorf("创建归档目录 %q 失败: %w", absDir, err)
	}

	baseSlug := deriveSafeSlug(entry.Title, entry.SourceURL)
	payload := formatFrontmatterDocument(entry)

	for i := 0; i < maxCollisionIndex; i++ {
		fileName := baseSlug + ".md"
		if i > 0 {
			fileName = fmt.Sprintf("%s(%d).md", baseSlug, i)
		}
		target := filepath.Join(absDir, fileName)
		if !isDirectChild(absDir, target) {
			return "", fmt.Errorf("归档目标路径越界，已拒绝写入: %q", fileName)
		}
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			if os.IsExist(err) {
				continue
			}
			return "", fmt.Errorf("创建归档文件 %q 失败: %w", target, err)
		}
		_, writeErr := f.WriteString(payload)
		closeErr := f.Close()
		if writeErr != nil {
			_ = os.Remove(target)
			return "", fmt.Errorf("写入归档文件 %q 失败: %w", target, writeErr)
		}
		if closeErr != nil {
			return "", fmt.Errorf("关闭归档文件 %q 失败: %w", target, closeErr)
		}
		return target, nil
	}
	return "", fmt.Errorf("归档目录 %q 中同名文件超过 %d 个，已拒绝继续生成尾缀", absDir, maxCollisionIndex)
}

func formatFrontmatterDocument(entry Entry) string {
	ts := entry.FetchedAt.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	finalURL := strings.TrimSpace(entry.FinalURL)
	if finalURL == "" {
		finalURL = entry.SourceURL
	}
	lines := []string{
		"---",
		"source_url: " + quoteYAML(entry.SourceURL),
		"final_url: " + quoteYAML(finalURL),
		"title: " + quoteYAML(entry.Title),
		"provider: " + quoteYAML(entry.Provider),
		"fetched_at: " + quoteYAML(ts.Format(time.RFC3339)),
		"---",
		"",
		strings.TrimSpace(entry.Content),
		"",
	}
	return strings.Join(lines, "\n")
}

func quoteYAML(s string) string {
	b, _ := json.Marshal(strings.TrimSpace(s))
	return string(b)
}

func deriveSafeSlug(title, rawURL string) string {
	candidate := strings.TrimSpace(title)
	if candidate == "" {
		if u, err := url.Parse(rawURL); err == nil {
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(parts) > 0 && parts[len(parts)-1] != "" {
				candidate = parts[len(parts)-1]
			} else if u.Hostname() != "" {
				candidate = u.Hostname()
			}
		}
	}
	candidate = sanitizeFilenameToken(candidate)
	if candidate == "" {
		return "webpage"
	}
	return candidate
}

func sanitizeFilenameToken(raw string) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case r < 0x20 || r == 0x7f:
			continue
		case strings.ContainsRune(`\/:*?"<>|`, r):
			if !prevUnderscore {
				b.WriteByte('_')
				prevUnderscore = true
			}
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if !prevUnderscore {
				b.WriteByte('-')
				prevUnderscore = true
			}
		default:
			b.WriteRune(r)
			prevUnderscore = false
		}
	}
	cleaned := strings.Trim(b.String(), " ._-")
	cleaned = strings.ReplaceAll(cleaned, "..", "_")
	runes := []rune(cleaned)
	if len(runes) > maxSlugRunes {
		cleaned = strings.Trim(string(runes[:maxSlugRunes]), " ._-")
	}
	return cleaned
}

func isDirectChild(parentDir, targetPath string) bool {
	rel, err := filepath.Rel(parentDir, targetPath)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, "..") && !strings.ContainsRune(rel, filepath.Separator)
}
