package quality

import (
	"strings"
	"testing"
)

func TestCheckReadable_AcceptsCleanMarkdownAndCJK(t *testing.T) {
	samples := []string{
		"# Example Domain\n\nThis domain is for use in documentation.",
		"# 深入理解 Go 并发模型\n\n这是一篇包含代码片段与表格的正常中文 Markdown 正文。\n\n```go\nfmt.Println(\"ok\")\n```",
	}
	for _, s := range samples {
		if err := CheckReadable(s); err != nil {
			t.Fatalf("expected readable content, got error: %v", err)
		}
	}
}

func TestCheckReadable_RejectsEmptyNULControlAndGarbledText(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{"empty", ""},
		{"whitespace_only", "   \n\t\r\n  "},
		{"nul_byte", "valid prefix\x00binary tail"},
		{"control_flood", strings.Repeat("\x01\x02\x03\x04", 6) + "abc"},
		{"replacement_flood", strings.Repeat("\uFFFD", 12) + "normal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := CheckReadable(tc.input); err == nil {
				t.Fatalf("expected %s to fail readability check", tc.name)
			}
		})
	}
}
