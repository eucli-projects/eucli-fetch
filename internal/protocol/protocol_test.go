package protocol

import "testing"

func TestManifestValidation(t *testing.T) {
	valid := Manifest{
		ProtocolVersion: VersionV1,
		ID:              "deepseek",
		Name:            "DeepSeek Fetch",
		Description:     "Official DeepSeek Web Fetch API",
		Version:         "1.0.0",
		Kind:            KindDeclarative,
		Capabilities:    []string{CapFetch},
		Modes:           []string{"fast", "markdown"},
		Auth:            AuthSpec{Required: true, EnvVars: []string{"DEEPSEEK_API_KEY"}},
		Limits:          LimitsSpec{MaxBatchURLs: 1},
		Guide:           "guide.md",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid manifest failed: %v", err)
	}

	badCap := valid
	badCap.Capabilities = []string{"search"}
	if err := badCap.Validate(); err == nil {
		t.Fatal("expected unsupported capability 'search' to fail validation")
	}

	badBatch := valid
	badBatch.Limits.MaxBatchURLs = 0
	if err := badBatch.Validate(); err == nil {
		t.Fatal("expected maxBatchUrls=0 to fail validation")
	}

	badGuide := valid
	badGuide.Guide = "../outside.md"
	if err := badGuide.Validate(); err == nil {
		t.Fatal("expected path traversal guide to fail validation")
	}
}

func TestDeclarativeSpecValidation(t *testing.T) {
	m := Manifest{
		ProtocolVersion: VersionV1,
		ID:              "tavily",
		Name:            "Tavily Extract",
		Version:         "1.0.0",
		Kind:            KindDeclarative,
		Capabilities:    []string{CapFetch, CapBatch},
		Modes:           []string{"markdown", "batch"},
		Limits:          LimitsSpec{MaxBatchURLs: 20},
	}
	spec := DeclarativeSpec{
		BaseURL: "https://api.tavily.com",
		Operations: map[string]HTTPOperation{
			CapFetch: {
				Method: "POST",
				Path:   "/extract",
				Response: ResponseSpec{
					ExtractContentPath: []string{"results.0.raw_content"},
				},
			},
			CapBatch: {
				Method: "POST",
				Path:   "/extract",
				Response: ResponseSpec{
					DocumentsPath: []string{"results"},
					DocFields: DocumentFieldMapping{
						URL:     []string{"url"},
						Content: []string{"raw_content"},
					},
				},
			},
		},
	}
	if err := spec.Validate(m); err != nil {
		t.Fatalf("valid batch+fetch spec failed: %v", err)
	}

	missingBatchDocs := spec
	missingBatchDocs.Operations = map[string]HTTPOperation{
		CapFetch: spec.Operations[CapFetch],
		CapBatch: {Method: "POST", Path: "/extract"},
	}
	if err := missingBatchDocs.Validate(m); err == nil {
		t.Fatal("expected batch op without documentsPath to fail")
	}
}

func TestScopedOptionsResolutionAndValidation(t *testing.T) {
	m := Manifest{
		ProtocolVersion: VersionV1,
		ID:              "tavily",
		Name:            "Tavily",
		Version:         "1.0.0",
		Kind:            KindDeclarative,
		Capabilities:    []string{CapFetch},
		Modes:           []string{"markdown"},
		Limits:          LimitsSpec{MaxBatchURLs: 20},
		Options: []OptionSpec{
			{Name: "extract_depth", Type: OptionTypeEnum, Enum: []string{"basic", "advanced"}, Description: "提取深度"},
			{Name: "include_images", Type: OptionTypeBool, Description: "返回图片列表"},
			{Name: "zone", Type: OptionTypeString, Scope: OptionScopeConfig, Description: "持久区域"},
		},
	}

	resolved, err := ResolveRequestOptions(m, map[string]any{
		"tavily.extract_depth":  "advanced",
		"tavily.include_images": "true",
		"jina.engine":           "browser",
	})
	if err != nil {
		t.Fatalf("ResolveRequestOptions failed: %v", err)
	}
	if resolved["extract_depth"] != "advanced" || resolved["include_images"] != true {
		t.Fatalf("unexpected resolved options: %#v", resolved)
	}
	if _, leaked := resolved["engine"]; leaked {
		t.Fatal("other provider's scoped option must not leak")
	}

	if err := ValidateScopedOptionsForProviders([]Manifest{m}, map[string]any{"tavily.extract_depth": "bogus"}); err == nil {
		t.Fatal("expected invalid enum value to fail pre-flight validation")
	}
	if err := ValidateScopedOptionsForProviders([]Manifest{m}, map[string]any{"tavily.zone": "unblocker"}); err == nil {
		t.Fatal("expected config-only option passed on request to fail pre-flight validation")
	}
	cfgOpts, err := ValidateConfigOptions(m, map[string]any{"zone": "unblocker"})
	if err != nil || cfgOpts["zone"] != "unblocker" {
		t.Fatalf("expected config option accepted, got %#v err=%v", cfgOpts, err)
	}
}
