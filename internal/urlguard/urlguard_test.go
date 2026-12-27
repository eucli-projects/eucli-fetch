package urlguard

import (
	"context"
	"net"
	"testing"
)

func TestValidateURL_AcceptsValidPublicHTTPAndHTTPS(t *testing.T) {
	cases := []string{
		"https://example.com",
		"https://example.com/path/to/article?id=42#section",
		"http://docs.example.org:8080/guide",
	}
	for _, raw := range cases {
		if _, err := NormalizeAndValidate(raw); err != nil {
			t.Fatalf("expected valid URL %q, got error: %v", raw, err)
		}
	}
}

func TestValidateURL_RejectsDangerousOrMalformedInputs(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"file:///etc/passwd",
		"ftp://example.com/file.txt",
		"javascript:alert(1)",
		"https://user:secret@example.com/private",
		"https://user@example.com/private",
		"https://example.com/bad\nheader",
		"https://",
		"not-a-url",
	}
	for _, raw := range cases {
		if _, err := NormalizeAndValidate(raw); err == nil {
			t.Fatalf("expected URL %q to be rejected, but succeeded", raw)
		}
	}
}

func TestSecurityPolicy_SSRFAndTUNFakeIP(t *testing.T) {
	blockedIPs := []string{
		"127.0.0.1",
		"::1",
		"10.0.0.1",
		"172.16.0.1",
		"192.168.1.10",
		"169.254.169.254",
		"100.64.0.1",
		"fc00::1",
		"fe80::1",
		"0.0.0.0",
	}
	for _, raw := range blockedIPs {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("invalid test IP %q", raw)
		}
		if !IsBlockedIP(ip) {
			t.Fatalf("expected SSRF private/internal IP %s to be blocked", raw)
		}
	}

	// TUN Fake-IP (IPv4 198.18.0.0/15 and IPv6 fdfe:dcba:9876::/48) used by Clash/mihomo/sing-box MUST NOT be false-blocked.
	allowedIPs := []string{
		"198.18.0.1",
		"198.19.255.254",
		"fdfe:dcba:9876::12",
		"93.184.216.34",
		"1.1.1.1",
		"2606:2800:220:1:248:1893:25c8:1946",
	}
	for _, raw := range allowedIPs {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("invalid test IP %q", raw)
		}
		if IsBlockedIP(ip) {
			t.Fatalf("expected public or TUN Fake-IP %s to be allowed, but was blocked", raw)
		}
	}

	// Host-level check with custom resolver.
	resolver := func(_ context.Context, host string) ([]net.IP, error) {
		switch host {
		case "internal.corp":
			return []net.IP{net.ParseIP("10.1.2.3")}, nil
		case "tun-site.example":
			return []net.IP{net.ParseIP("198.18.0.42")}, nil
		default:
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		}
	}
	if err := CheckTargetWithResolver(context.Background(), "https://internal.corp/secret", false, resolver); err == nil {
		t.Fatal("expected private host to be blocked when allowPrivate=false")
	}
	if err := CheckTargetWithResolver(context.Background(), "https://internal.corp/secret", true, resolver); err != nil {
		t.Fatalf("expected private host allowed when allowPrivate=true, got %v", err)
	}
	if err := CheckTargetWithResolver(context.Background(), "https://tun-site.example/doc", false, resolver); err != nil {
		t.Fatalf("expected TUN Fake-IP host to pass without false positive, got %v", err)
	}
	if err := CheckTargetWithResolver(context.Background(), "https://localhost/admin", false, resolver); err == nil {
		t.Fatal("expected localhost to be blocked when allowPrivate=false")
	}
}
