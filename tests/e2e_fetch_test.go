package tests

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestE2E_FullInstallConfigFetchArchiveAndDoctorFlow(t *testing.T) {
	binExt := ""
	if runtime.GOOS == "windows" {
		binExt = ".exe"
	}
	binPath := filepath.Join(t.TempDir(), "efetch"+binExt)
	buildCmd := exec.Command("go", "build", "-o", binPath, "../cmd/efetch")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build efetch binary failed: %v\n%s", err, string(out))
	}

	var srvURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/fetch", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer live-demo-key" {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"title":"Example Page","content":"# Example Page\n\nFetched cleanly via efetch plugin."}`))
	})

	// Serve static plugin catalog & zip artifact over HTTP to exercise the full remote install pipeline.
	// Use NewUnstartedServer so immutable payloads are constructed strictly before handler goroutines start.
	srv := httptest.NewUnstartedServer(mux)
	srvURL = "http://" + srv.Listener.Addr().String()

	zipBytes := buildInMemoryPluginZip(t, srvURL)
	sum := sha256.Sum256(zipBytes)
	indexDoc := map[string]any{
		"schemaVersion": 1,
		"updatedAt":     "2026-12-28T04:00:00Z",
		"plugins": []map[string]any{
			{
				"id":            "demo",
				"name":          "Demo Fetch",
				"description":   "E2E demo plugin",
				"kind":          "declarative",
				"capabilities":  []string{"fetch"},
				"modes":         []string{"fast", "markdown"},
				"latestVersion": "1.0.0",
				"versions": []map[string]any{
					{
						"version":         "1.0.0",
						"protocolVersion": 1,
						"publishedAt":     "2026-12-28T04:00:00Z",
						"artifacts": []map[string]any{
							{
								"os":     "any",
								"arch":   "any",
								"url":    srvURL + "/releases/demo-1.0.0-any.zip",
								"sha256": hex.EncodeToString(sum[:]),
								"size":   len(zipBytes),
								"format": "zip",
							},
						},
					},
				},
			},
		},
	}
	indexBytes, _ := json.Marshal(indexDoc)
	mux.HandleFunc("/registry/index.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(indexBytes)
	})
	mux.HandleFunc("/releases/demo-1.0.0-any.zip", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBytes)
	})
	srv.Start()
	defer srv.Close()

	dataDir := filepath.Join(t.TempDir(), "efetch-data")
	saveDir := filepath.Join(t.TempDir(), "saved-md")
	runBin := func(args ...string) (string, error) {
		full := append([]string{"--data-dir", dataDir}, args...)
		c := exec.Command(binPath, full...)
		out, err := c.CombinedOutput()
		return string(out), err
	}

	if out, err := runBin("plugin", "install", "--source", srvURL+"/registry/index.json", "demo"); err != nil {
		t.Fatalf("plugin install failed: %v\n%s", err, out)
	}
	if out, err := runBin("config", "provider-set", "demo", "--api-keys", "live-demo-key"); err != nil {
		t.Fatalf("config provider-set failed: %v\n%s", err, out)
	}
	out, err := runBin("--json", "fetch", "--save-dir", saveDir, "https://example.com/article")
	if err != nil {
		t.Fatalf("e2e fetch failed: %v\n%s", err, out)
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(out), &env); err != nil || env["ok"] != true {
		t.Fatalf("e2e fetch returned invalid JSON: %v\n%s", err, out)
	}
	if strings.Contains(out, "live-demo-key") {
		t.Fatalf("secret leaked in e2e output: %s", out)
	}
	entries, err := os.ReadDir(saveDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 archived markdown file in %s, got %d (err=%v)", saveDir, len(entries), err)
	}
	if out, err := runBin("--json", "doctor", "--live"); err != nil || !strings.Contains(out, `"liveOk": true`) {
		t.Fatalf("doctor --live failed: err=%v\n%s", err, out)
	}
}

func buildInMemoryPluginZip(t *testing.T, baseURL string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"manifest.json": `{
  "protocolVersion": 1,
  "id": "demo",
  "name": "Demo Fetch",
  "description": "E2E demo plugin",
  "version": "1.0.0",
  "kind": "declarative",
  "capabilities": ["fetch"],
  "modes": ["fast", "markdown"],
  "auth": {"required": true},
  "limits": {"maxBatchUrls": 1},
  "guide": "guide.md"
}`,
		"spec.json": `{
  "baseUrl": "` + baseURL + `",
  "operations": {
    "fetch": {
      "method": "POST",
      "path": "/fetch",
      "authHeader": {"name": "Authorization", "prefix": "Bearer "},
      "bodyTemplate": {"url": "{url}"},
      "response": {
        "extractTitlePath": ["title"],
        "extractContentPath": ["content"]
      }
    }
  }
}`,
		"guide.md": "# Demo\n\n## 一、定位与适用场景\nE2E\n\n## 二、支持参数与专属选项\n无\n\n## 三、配额、计费与避坑要点\n无\n\n## 四、常用调用示例\nefetch fetch https://example.com\n",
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
	return buf.Bytes()
}
