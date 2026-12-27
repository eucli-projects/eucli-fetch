package urlguard

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"
)

const MaxURLLength = 4096

// ResolverFunc resolves a hostname to IP addresses (injectable for deterministic tests).
type ResolverFunc func(ctx context.Context, host string) ([]net.IP, error)

var (
	blockedCIDRs  []*net.IPNet
	tunFakeCIDRs  []*net.IPNet
	blockedSuffix = []string{".localhost", ".local", ".internal", ".home.arpa"}
)

func init() {
	for _, raw := range []string{
		"198.18.0.0/15",       // RFC 2544 IPv4 TUN Fake-IP (Clash / mihomo / sing-box)
		"fdfe:dcba:9876::/48", // Common IPv6 TUN Fake-IP (Clash Meta / mihomo)
	} {
		if _, cidr, err := net.ParseCIDR(raw); err == nil {
			tunFakeCIDRs = append(tunFakeCIDRs, cidr)
		}
	}
	rawCIDRs := []string{
		"0.0.0.0/8",
		"10.0.0.0/8",
		"100.64.0.0/10",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"172.16.0.0/12",
		"192.0.0.0/24",
		"192.168.0.0/16",
		"224.0.0.0/4",
		"240.0.0.0/4",
		"::/128",
		"::1/128",
		"fc00::/7",
		"fe80::/10",
		"ff00::/8",
	}
	for _, raw := range rawCIDRs {
		if _, cidr, err := net.ParseCIDR(raw); err == nil {
			blockedCIDRs = append(blockedCIDRs, cidr)
		}
	}
}

// NormalizeAndValidate strictly validates a user-supplied target URL for web fetching.
func NormalizeAndValidate(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("目标 URL 不能为空")
	}
	if len(trimmed) > MaxURLLength {
		return nil, fmt.Errorf("目标 URL 长度超出上限（%d > %d）", len(trimmed), MaxURLLength)
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return nil, fmt.Errorf("目标 URL 包含非法控制字符")
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("无效 URL %q: %w", raw, err)
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("仅支持 http:// 与 https:// 协议（收到 %q）", u.Scheme)
	}
	if u.User != nil {
		return nil, fmt.Errorf("安全策略拒绝携带嵌入凭据（user:pass@host）的 URL")
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return nil, fmt.Errorf("目标 URL 缺少有效主机名: %q", raw)
	}
	return u, nil
}

// IsBlockedIP reports whether ip falls into loopback, private, link-local, CGNAT, or multicast ranges,
// explicitly exempting IPv4/IPv6 TUN Fake-IP pools used by local VPN/TUN proxies.
func IsBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	for _, fake := range tunFakeCIDRs {
		if fake.Contains(ip) {
			return false
		}
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, cidr := range blockedCIDRs {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

// CheckTarget validates URL syntax and guards against private/internal SSRF targets without performing
// local DNS lookups (cloud API providers resolve public domains remotely; local TUN DNS returns synthetic Fake-IPs).
func CheckTarget(ctx context.Context, raw string, allowPrivate bool) error {
	return CheckTargetWithResolver(ctx, raw, allowPrivate, nil)
}

// CheckTargetWithResolver executes URL validation, syntactic host policy checks, and optional IP resolution checks.
func CheckTargetWithResolver(ctx context.Context, raw string, allowPrivate bool, resolver ResolverFunc) error {
	u, err := NormalizeAndValidate(raw)
	if err != nil {
		return err
	}
	if allowPrivate {
		return nil
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if isBlockedHostName(host) {
		return fmt.Errorf("安全策略拒绝抓取本机或内网主机 %q（如确需访问请显式传 --allow-private）", host)
	}
	if ip := net.ParseIP(host); ip != nil {
		if IsBlockedIP(ip) {
			return fmt.Errorf("安全策略拒绝抓取私有或环回地址 %q（如确需访问请显式传 --allow-private）", host)
		}
		return nil
	}
	if !strings.Contains(host, ".") {
		return fmt.Errorf("安全策略拒绝单段内网主机名 %q（如确需访问请显式传 --allow-private）", host)
	}
	if resolver == nil {
		return nil
	}
	ips, err := resolver(ctx, host)
	if err != nil {
		return fmt.Errorf("解析主机 %q 地址失败: %w", host, err)
	}
	for _, ip := range ips {
		if IsBlockedIP(ip) {
			return fmt.Errorf("安全策略拒绝抓取解析到内网地址 %s 的主机 %q（如确需访问请显式传 --allow-private）", ip.String(), host)
		}
	}
	return nil
}

func isBlockedHostName(host string) bool {
	if host == "localhost" {
		return true
	}
	for _, suf := range blockedSuffix {
		if strings.HasSuffix(host, suf) {
			return true
		}
	}
	return false
}
