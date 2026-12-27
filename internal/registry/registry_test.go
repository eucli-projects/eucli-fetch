package registry

import "testing"

func TestParseModeAndAllModes(t *testing.T) {
	all := AllModes()
	if len(all) != 8 {
		t.Fatalf("expected 8 authoritative fetch modes, got %d", len(all))
	}
	for _, spec := range all {
		parsed, err := ParseMode(string(spec.Mode))
		if err != nil || parsed != spec.Mode {
			t.Fatalf("ParseMode(%q) = (%q, %v)", spec.Mode, parsed, err)
		}
		if spec.AttemptBudget <= 0 || spec.Deadline <= 0 {
			t.Fatalf("mode %q must have positive budgets", spec.Mode)
		}
	}
	if _, err := ParseMode("nonexistent"); err == nil {
		t.Fatal("expected unknown mode to fail")
	}
}

func TestRouteDeterministicAutoSelection(t *testing.T) {
	d1 := Route(ModeAuto, []string{"https://example.com/docs"}, FormatMarkdown)
	if d1.ResolvedMode != ModeMarkdown {
		t.Fatalf("ordinary URL should resolve to markdown, got %s", d1.ResolvedMode)
	}

	d2 := Route(ModeAuto, []string{"https://mp.weixin.qq.com/s/abcdef"}, FormatMarkdown)
	if d2.ResolvedMode != ModeRender {
		t.Fatalf("dynamic Chinese platform URL should resolve to render, got %s", d2.ResolvedMode)
	}

	d3 := Route(ModeAuto, []string{"https://a.example.com", "https://b.example.com"}, FormatMarkdown)
	if d3.ResolvedMode != ModeBatch {
		t.Fatalf("multi-URL request should resolve to batch, got %s", d3.ResolvedMode)
	}

	d4 := Route(ModeAuto, []string{"https://example.com/page"}, FormatHTML)
	if d4.ResolvedMode != ModeHTML {
		t.Fatalf("html format should resolve to html mode, got %s", d4.ResolvedMode)
	}

	d5 := Route(ModeStealth, []string{"https://example.com/page"}, FormatMarkdown)
	if d5.ResolvedMode != ModeStealth {
		t.Fatalf("explicit stealth mode must be preserved, got %s", d5.ResolvedMode)
	}
}
