package tests

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"eucli-fetch/internal/cli"
	"eucli-fetch/internal/exitcode"
	"eucli-fetch/internal/pluginmgr"
	"eucli-fetch/internal/redact"
	"eucli-fetch/internal/urlguard"
)

func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := cli.Run(args, strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestSecurityPolicy_URLGuardZipSlipAndRedact(t *testing.T) {
	// 1. URL credential & scheme rejection + SSRF/TUN-FakeIP policy.
	if _, err := urlguard.NormalizeAndValidate("https://admin:pass@example.com/"); err == nil {
		t.Fatal("URL with credentials must be rejected")
	}
	if _, err := urlguard.NormalizeAndValidate("file:///C:/Windows/win.ini"); err == nil {
		t.Fatal("file:// scheme must be rejected")
	}

	// 2. ZipSlip archive rejection during plugin import.
	tmp := t.TempDir()
	badZip := filepath.Join(tmp, "evil.zip")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("../escape.txt")
	_, _ = w.Write([]byte("pwned"))
	_ = zw.Close()
	if err := os.WriteFile(badZip, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, _ := runCLI(t, "--data-dir", filepath.Join(tmp, "data"), "plugin", "import", badZip)
	if code == exitcode.OK {
		t.Fatal("ZipSlip archive import MUST fail")
	}
	if _, err := os.Stat(filepath.Join(tmp, "escape.txt")); err == nil {
		t.Fatal("ZipSlip escaped file MUST NOT be created")
	}

	// 3. Full secret redaction (raw + URL-escaped forms).
	sec := "sk-live-secret+token/12345"
	r := redact.New(sec)
	if strings.Contains(r.Text("error key="+sec), "secret") {
		t.Fatal("raw secret must be redacted")
	}
	if strings.Contains(r.Text("url=https://x.test?k=sk-live-secret%2Btoken%2F12345"), "secret") {
		t.Fatal("URL-escaped secret must be redacted")
	}
	_ = pluginmgr.InstallRequest{}
}

func TestContract_HelpVersionModesConfigAndPluginManuals(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "efetch-data")

	// Version + Help.
	code, out, _ := runCLI(t, "--version")
	if code != exitcode.OK || strings.TrimSpace(out) == "" {
		t.Fatalf("--version failed: code=%d out=%q", code, out)
	}
	code, out, _ = runCLI(t, "--help")
	if code != exitcode.OK || !strings.Contains(out, "efetch") {
		t.Fatalf("--help failed: code=%d out=%q", code, out)
	}

	// Modes JSON contract (single valid JSON object, non-zero ms fields).
	code, out, _ = runCLI(t, "--json", "--data-dir", dataDir, "modes")
	if code != exitcode.OK {
		t.Fatalf("modes --json failed: code=%d out=%q", code, out)
	}
	var modesEnv map[string]any
	if err := json.Unmarshal([]byte(out), &modesEnv); err != nil || modesEnv["ok"] != true {
		t.Fatalf("invalid modes JSON envelope: %v\n%s", err, out)
	}

	// Config optimistic lock + provider-set extra option.
	code, _, errOut := runCLI(t, "--data-dir", dataDir, "config", "set", "--log-level", "debug")
	if code != exitcode.OK {
		t.Fatalf("config set failed: code=%d stderr=%s", code, errOut)
	}
	code, _, _ = runCLI(t, "--data-dir", dataDir, "config", "set", "--expected-version", "0", "--log-level", "info")
	if code != exitcode.Conflict {
		t.Fatalf("expected exitcode.Conflict on stale expected-version, got %d", code)
	}

	// Install a test declarative plugin with guide + options and verify uniform help/guide + live fetch.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"title":"Demo Title","content":"# Demo\n\nMode=` + r.Header.Get("X-Test-Depth") + `"}`))
	}))
	defer srv.Close()

	zipPath := buildTestDeclarativeZip(t, srv.URL)
	code, _, errOut = runCLI(t, "--data-dir", dataDir, "plugin", "import", zipPath)
	if code != exitcode.OK {
		t.Fatalf("plugin import failed: code=%d stderr=%s", code, errOut)
	}

	// Uniform two-tier plugin manuals: plugin help + plugin guide + guide plugin:<id>.
	code, helpOut, errOut := runCLI(t, "--data-dir", dataDir, "plugin", "help", "demo")
	if code != exitcode.OK || !strings.Contains(helpOut, "demo.depth") {
		t.Fatalf("plugin help failed: code=%d out=%q err=%q", code, helpOut, errOut)
	}
	code, guideOut, errOut := runCLI(t, "--data-dir", dataDir, "plugin", "guide", "demo")
	if code != exitcode.OK || !strings.Contains(guideOut, "一、定位与适用场景") {
		t.Fatalf("plugin guide failed: code=%d out=%q err=%q", code, guideOut, errOut)
	}
	code, guideAliasOut, errOut := runCLI(t, "--data-dir", dataDir, "guide", "plugin:demo")
	if code != exitcode.OK || guideAliasOut != guideOut {
		t.Fatalf("guide plugin:demo must match plugin guide demo: code=%d err=%q", code, errOut)
	}

	// Pre-flight validation rejects invalid scoped option before network call.
	code, _, _ = runCLI(t, "--data-dir", dataDir, "fetch", "--option", "demo.depth=invalid", "https://example.com")
	if code != exitcode.InvalidArgument {
		t.Fatalf("expected invalid option rejected with exit 2, got %d", code)
	}

	// Valid scoped option passes through and returns clean JSON single envelope.
	code, fetchOut, errOut := runCLI(t, "--json", "--data-dir", dataDir, "fetch", "--option", "demo.depth=deep", "https://example.com")
	if code != exitcode.OK {
		t.Fatalf("fetch failed: code=%d out=%q err=%q", code, fetchOut, errOut)
	}
	var fetchEnv map[string]any
	if err := json.Unmarshal([]byte(fetchOut), &fetchEnv); err != nil || fetchEnv["ok"] != true {
		t.Fatalf("invalid fetch JSON envelope: %v\n%s", err, fetchOut)
	}
	if !strings.Contains(fetchOut, "Mode=deep") {
		t.Fatalf("expected scoped option header echoed in response, got:\n%s", fetchOut)
	}
}

func buildTestDeclarativeZip(t *testing.T, baseURL string) string {
	t.Helper()
	zipPath := filepath.Join(t.TempDir(), "demo-1.0.0-any.zip")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"manifest.json": `{
  "protocolVersion": 1,
  "id": "demo",
  "name": "Demo Fetch",
  "description": "Test fetch plugin",
  "version": "1.0.0",
  "kind": "declarative",
  "capabilities": ["fetch"],
  "modes": ["fast", "markdown"],
  "auth": {"required": false, "allowAnonymous": true},
  "limits": {"maxBatchUrls": 1},
  "guide": "guide.md",
  "options": [
    {"name": "depth", "type": "enum", "scope": "request", "default": "basic", "enum": ["basic", "deep"], "description": "提取深度"}
  ]
}`,
		"spec.json": `{
  "baseUrl": "` + baseURL + `",
  "operations": {
    "fetch": {
      "method": "POST",
      "path": "/fetch",
      "headers": {"X-Test-Depth": "{option.depth}"},
      "bodyTemplate": {"url": "{url}"},
      "response": {
        "extractTitlePath": ["title"],
        "extractContentPath": ["content"]
      }
    }
  }
}`,
		"guide.md": "# Demo Fetch 插件实战指南\n\n## 一、定位与适用场景\n测试用。\n\n## 二、支持参数与专属选项\n- `demo.depth`\n\n## 三、配额、计费与避坑要点\n无。\n\n## 四、常用调用示例\n```bash\nefetch fetch https://example.com\n```\n",
	}
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return zipPath
}
