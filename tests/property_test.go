package tests

import (
	"strings"
	"testing"
	"testing/quick"

	"eucli-fetch/internal/redact"
	"eucli-fetch/internal/urlguard"
)

func TestProperty_RedactorNeverLeavesSecretSubstring(t *testing.T) {
	fn := func(prefix, secret, suffix string) bool {
		clean := strings.TrimSpace(secret)
		if len(clean) < 6 {
			return true
		}
		r := redact.New(clean)
		out := r.Text(prefix + clean + suffix)
		return !strings.Contains(out, clean)
	}
	if err := quick.Check(fn, &quick.Config{MaxCount: 200}); err != nil {
		t.Fatalf("redaction property failed: %v", err)
	}
}

func TestProperty_URLGuardNeverAllowsEmbeddedCredentials(t *testing.T) {
	fn := func(user, pass string) bool {
		u := strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				return r
			}
			return -1
		}, user)
		p := strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				return r
			}
			return -1
		}, pass)
		if u == "" {
			u = "alice"
		}
		raw := "https://" + u + ":" + p + "@example.com/path"
		_, err := urlguard.NormalizeAndValidate(raw)
		return err != nil
	}
	if err := quick.Check(fn, &quick.Config{MaxCount: 200}); err != nil {
		t.Fatalf("urlguard credential rejection property failed: %v", err)
	}
}
