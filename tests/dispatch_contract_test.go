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
)

func TestContract_CustomDispatchStrategyLifecycleAndGuide(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "efetch-data")

	// 1. Offline guide must expose dedicated `dispatch` topic.
	code, out, errOut := runFetchDispatchCLI([]string{"guide"}, dataDir)
	if code != exitcode.OK || !strings.Contains(out, "dispatch") {
		t.Fatalf("expected guide catalog to list dispatch topic, code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runFetchDispatchCLI([]string{"guide", "dispatch"}, dataDir)
	if code != exitcode.OK || !strings.Contains(out, "round-robin") || !strings.Contains(out, "race") || !strings.Contains(out, "strategy") {
		t.Fatalf("expected rich dispatch guide content, code=%d out=%q err=%q", code, out, errOut)
	}

	// 2. Old v0.1.0 config.json without strategies/modeStrategies must load cleanly.
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacyCfg := `{"version":2,"logLevel":"info","note":"legacy","defaultMode":"auto","defaultFormat":"markdown","defaultStrategy":"chain","defaultMaxChars":100000,"defaultConcurrency":4,"providers":{"alpha":{"enabled":true,"apiKeys":["tok-legacy"]}}}`
	if err := os.WriteFile(filepath.Join(dataDir, "config.json"), []byte(legacyCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runFetchDispatchCLI([]string{"--json", "config", "show"}, dataDir)
	if code != exitcode.OK || !strings.Contains(out, "legacy") {
		t.Fatalf("legacy config failed to load cleanly: code=%d out=%q err=%q", code, out, errOut)
	}

	// 3. Create named strategy presets with dry-run & CAS.
	code, _, errOut = runFetchDispatchCLI([]string{"strategy", "set", "cost-first", "--algorithm", "chain", "--providers", "beta,alpha", "--desc", "省钱优先", "--expected-version", "2", "--dry-run"}, dataDir)
	if code != exitcode.OK {
		t.Fatalf("dry-run strategy set failed: code=%d err=%q", code, errOut)
	}
	code, _, errOut = runFetchDispatchCLI([]string{"strategy", "set", "cost-first", "--algorithm", "chain", "--providers", "beta,alpha", "--desc", "省钱优先", "--expected-version", "2"}, dataDir)
	if code != exitcode.OK {
		t.Fatalf("strategy set failed: code=%d err=%q", code, errOut)
	}
	code, _, _ = runFetchDispatchCLI([]string{"strategy", "set", "fast-race", "--algorithm", "race", "--sources", "2", "--expected-version", "2"}, dataDir)
	if code != exitcode.Conflict {
		t.Fatalf("expected exit code %d on CAS conflict, got %d", exitcode.Conflict, code)
	}
	code, _, errOut = runFetchDispatchCLI([]string{"strategy", "set", "rr-pool", "--algorithm", "round-robin", "--providers", "alpha,beta", "--strict"}, dataDir)
	if code != exitcode.OK {
		t.Fatalf("strategy set rr-pool failed: code=%d err=%q", code, errOut)
	}

	// 4. Default & mode bind.
	code, _, errOut = runFetchDispatchCLI([]string{"strategy", "default", "cost-first"}, dataDir)
	if code != exitcode.OK {
		t.Fatalf("strategy default failed: code=%d err=%q", code, errOut)
	}
	code, _, errOut = runFetchDispatchCLI([]string{"strategy", "bind", "markdown", "rr-pool"}, dataDir)
	if code != exitcode.OK {
		t.Fatalf("strategy bind failed: code=%d err=%q", code, errOut)
	}

	// 5. List & show.
	code, out, errOut = runFetchDispatchCLI([]string{"--json", "strategy", "list"}, dataDir)
	if code != exitcode.OK || !strings.Contains(out, "cost-first") || !strings.Contains(out, "rr-pool") {
		t.Fatalf("strategy list failed: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runFetchDispatchCLI([]string{"strategy", "show", "cost-first"}, dataDir)
	if code != exitcode.OK || !strings.Contains(out, "beta") || !strings.Contains(out, "chain") {
		t.Fatalf("strategy show failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// 6. Removing in-use strategy requires --force.
	code, _, _ = runFetchDispatchCLI([]string{"strategy", "remove", "cost-first"}, dataDir)
	if code == exitcode.OK {
		t.Fatalf("expected removing active default strategy without --force to fail")
	}
	code, _, errOut = runFetchDispatchCLI([]string{"strategy", "remove", "cost-first", "--force"}, dataDir)
	if code != exitcode.OK {
		t.Fatalf("expected --force remove to succeed: code=%d err=%q", code, errOut)
	}
	code, _, errOut = runFetchDispatchCLI([]string{"strategy", "unbind", "markdown"}, dataDir)
	if code != exitcode.OK {
		t.Fatalf("strategy unbind failed: code=%d err=%q", code, errOut)
	}
}

func TestE2E_CustomNamedStrategyAndRoundRobinFetch(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "efetch-e2e-dispatch")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prov := strings.TrimPrefix(r.URL.Path, "/")
		prov = strings.TrimSuffix(prov, "/fetch")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"title":   "Page from " + prov,
			"content": "# Page from " + prov + "\n\nClean fetched markdown content.",
		})
	}))
	defer srv.Close()

	for _, id := range []string{"alpha", "beta"} {
		zipPath := buildFetchMockZip(t, id, srv.URL+"/"+id)
		code, _, errOut := runFetchDispatchCLI([]string{"plugin", "import", zipPath}, dataDir)
		if code != exitcode.OK {
			t.Fatalf("import %s failed: code=%d err=%q", id, code, errOut)
		}
	}

	// Default preset beta-first -> zero-flag fetch uses beta!
	code, _, errOut := runFetchDispatchCLI([]string{"strategy", "set", "beta-first", "--algorithm", "chain", "--providers", "beta,alpha"}, dataDir)
	if code != exitcode.OK {
		t.Fatalf("strategy set beta-first failed: %s", errOut)
	}
	code, _, errOut = runFetchDispatchCLI([]string{"strategy", "default", "beta-first"}, dataDir)
	if code != exitcode.OK {
		t.Fatalf("strategy default failed: %s", errOut)
	}
	code, out, errOut := runFetchDispatchCLI([]string{"--json", "fetch", "https://example.com"}, dataDir)
	if code != exitcode.OK {
		t.Fatalf("fetch with default preset failed: code=%d err=%q", code, errOut)
	}
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Routing struct {
				Strategy       string `json:"strategy"`
				StrategyPreset string `json:"strategyPreset"`
			} `json:"routing"`
			Documents []struct {
				Provider string `json:"provider"`
			} `json:"documents"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("decode json: %v\nraw=%s", err, out)
	}
	if env.Data.Routing.StrategyPreset != "beta-first" || env.Data.Routing.Strategy != "chain" || len(env.Data.Documents) != 1 || env.Data.Documents[0].Provider != "beta" {
		t.Fatalf("unexpected beta-first result: %+v", env.Data)
	}

	// Round-robin preset alternates alpha -> beta -> alpha across invocations!
	code, _, errOut = runFetchDispatchCLI([]string{"strategy", "set", "even-rr", "--algorithm", "round-robin", "--providers", "alpha,beta"}, dataDir)
	if code != exitcode.OK {
		t.Fatalf("strategy set even-rr failed: %s", errOut)
	}
	for i, want := range []string{"alpha", "beta", "alpha"} {
		code, out, errOut = runFetchDispatchCLI([]string{"--json", "fetch", "--strategy", "even-rr", "https://example.com"}, dataDir)
		if code != exitcode.OK {
			t.Fatalf("rr call %d failed: %s", i, errOut)
		}
		if !strings.Contains(out, `"provider": "`+want+`"`) {
			t.Fatalf("rr call %d: expected provider %s in output, got %s", i, want, out)
		}
	}

	code, out, errOut = runFetchDispatchCLI([]string{"--json", "strategy", "cursors"}, dataDir)
	if code != exitcode.OK || !strings.Contains(out, "preset:even-rr") {
		t.Fatalf("expected preset:even-rr cursor, code=%d out=%s err=%s", code, out, errOut)
	}
	code, _, errOut = runFetchDispatchCLI([]string{"strategy", "cursors", "--reset"}, dataDir)
	if code != exitcode.OK {
		t.Fatalf("cursors reset failed: %s", errOut)
	}
}

func buildFetchMockZip(t *testing.T, id, baseURL string) string {
	t.Helper()
	manifest := map[string]any{
		"protocolVersion": 1,
		"id":              id,
		"name":            "Mock " + id,
		"description":     "Mock fetch provider",
		"version":         "1.0.0",
		"kind":            "declarative",
		"capabilities":    []string{"fetch"},
		"modes":           []string{"fast", "markdown"},
		"cliCompatibility": map[string]any{
			"minimumVersion":          "0.1.0",
			"maximumVersionExclusive": "2.0.0",
		},
		"auth":   map[string]any{"required": false, "allowAnonymous": true},
		"limits": map[string]any{"maxBatchUrls": 1},
	}
	spec := map[string]any{
		"baseUrl": baseURL,
		"operations": map[string]any{
			"fetch": map[string]any{
				"method": "POST",
				"path":   "/fetch",
				"bodyTemplate": map[string]any{
					"url": "{url}",
				},
				"response": map[string]any{
					"extractTitlePath":   []string{"title"},
					"extractContentPath": []string{"content"},
				},
			},
		},
	}
	mb, _ := json.MarshalIndent(manifest, "", "  ")
	sb, _ := json.MarshalIndent(spec, "", "  ")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string][]byte{
		"manifest.json": mb,
		"spec.json":     sb,
		"guide.md":      []byte("# " + id + "\n\n## 一、快速上手与密钥获取\n\n## 二、支持模式与能力边界\n\n## 三、专属参数与配置项说明\n\n## 四、实战调用示例\n"),
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), id+".zip")
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return zipPath
}

func runFetchDispatchCLI(args []string, dataDir string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	fullArgs := append([]string{"--data-dir", dataDir}, args...)
	code := cli.Run(fullArgs, strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}
