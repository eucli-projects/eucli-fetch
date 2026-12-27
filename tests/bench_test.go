package tests

import (
	"testing"

	"eucli-fetch/internal/quality"
	"eucli-fetch/internal/redact"
	"eucli-fetch/internal/registry"
)

func BenchmarkRouteAndQuality(b *testing.B) {
	sample := "# Benchmark Document\n\nClean markdown body for LLM agent consumption."
	red := redact.New("sk-bench-secret-token-123456")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = registry.Route(registry.ModeAuto, []string{"https://example.com/docs"}, registry.FormatMarkdown)
		_ = quality.CheckReadable(sample)
		_ = red.Text("status ok for benchmark")
	}
}
