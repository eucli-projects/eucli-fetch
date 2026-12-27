package euclifetch

import (
	"embed"
	"encoding/json"
	"strings"
)

//go:embed version.json
var embeddedVersionJSON []byte

// EmbeddedDocs bundles core documentation so `efetch guide` works completely offline.
//
//go:embed docs/overview.md docs/usage.md docs/dispatch.md docs/plugin-protocol.md docs/development.md
var EmbeddedDocs embed.FS

type versionManifest struct {
	Version string `json:"version"`
}

// Version returns the single-source-of-truth semantic version declared in version.json.
func Version() string {
	var m versionManifest
	if err := json.Unmarshal(embeddedVersionJSON, &m); err != nil {
		return "0.0.0-invalid"
	}
	v := strings.TrimSpace(m.Version)
	if v == "" {
		return "0.0.0-invalid"
	}
	return v
}
