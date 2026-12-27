package protocol

import (
	"fmt"
	"net/http"
	"strings"
)

// DeclarativeSpec is the schema of spec.json for declarative HTTP/JSON fetch provider plugins.
type DeclarativeSpec struct {
	BaseURL    string                   `json:"baseUrl"`
	Headers    map[string]string        `json:"headers,omitempty"`
	Operations map[string]HTTPOperation `json:"operations"`
}

// AuthHeaderSpec injects an API key into an HTTP header when a key is present.
type AuthHeaderSpec struct {
	Name   string `json:"name"`
	Prefix string `json:"prefix,omitempty"`
}

// QueryParamSpec maps a URL query parameter with optional empty omission.
type QueryParamSpec struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	OmitEmpty bool   `json:"omitEmpty,omitempty"`
}

// ModeOverride customizes path, headers, query params, or body fields for a specific fetch mode.
type ModeOverride struct {
	Path        string            `json:"path,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	QueryParams []QueryParamSpec  `json:"queryParams,omitempty"`
	BodyFields  map[string]any    `json:"bodyFields,omitempty"`
}

// DocumentFieldMapping extracts normalized fields from each batch result item.
type DocumentFieldMapping struct {
	URL         []string `json:"url,omitempty"`
	Title       []string `json:"title,omitempty"`
	Content     []string `json:"content,omitempty"`
	HTML        []string `json:"html,omitempty"`
	Author      []string `json:"author,omitempty"`
	PublishedAt []string `json:"publishedAt,omitempty"`
	Description []string `json:"description,omitempty"`
}

// FailedFieldMapping extracts URL and error reason from each failed batch item.
type FailedFieldMapping struct {
	URL   []string `json:"url,omitempty"`
	Error []string `json:"error,omitempty"`
}

// ResponseSpec defines how an HTTP response is verified and normalized into canonical fetched documents.
type ResponseSpec struct {
	PlainTextBody          bool                 `json:"plainTextBody,omitempty"`
	SuccessField           string               `json:"successField,omitempty"`
	CodeField              string               `json:"codeField,omitempty"`
	ExpectedCode           *int                 `json:"expectedCode,omitempty"`
	MessageField           string               `json:"messageField,omitempty"`
	ExtractURLPath         []string             `json:"extractUrlPath,omitempty"`
	ExtractTitlePath       []string             `json:"extractTitlePath,omitempty"`
	ExtractContentPath     []string             `json:"extractContentPath,omitempty"`
	ExtractHTMLPath        []string             `json:"extractHtmlPath,omitempty"`
	ExtractAuthorPath      []string             `json:"extractAuthorPath,omitempty"`
	ExtractPublishedAtPath []string             `json:"extractPublishedAtPath,omitempty"`
	ExtractDescriptionPath []string             `json:"extractDescriptionPath,omitempty"`
	DocumentsPath          []string             `json:"documentsPath,omitempty"`
	DocFields              DocumentFieldMapping `json:"docFields,omitempty"`
	FailedPath             []string             `json:"failedPath,omitempty"`
	FailedFields           FailedFieldMapping   `json:"failedFields,omitempty"`
	CostPath               []string             `json:"costPath,omitempty"`
	CreditsPath            []string             `json:"creditsPath,omitempty"`
	AuthStatusCodes        []int                `json:"authStatusCodes,omitempty"`
	RateLimitStatusCodes   []int                `json:"rateLimitStatusCodes,omitempty"`
	QuotaStatusCodes       []int                `json:"quotaStatusCodes,omitempty"`
}

// HTTPOperation describes one executable HTTP operation (fetch, batch, or health).
type HTTPOperation struct {
	Method         string                  `json:"method"`
	Path           string                  `json:"path"`
	Headers        map[string]string       `json:"headers,omitempty"`
	AuthHeader     *AuthHeaderSpec         `json:"authHeader,omitempty"`
	AuthBasicUser  bool                    `json:"authBasicUser,omitempty"`
	AuthQueryParam string                  `json:"authQueryParam,omitempty"`
	AuthBodyField  string                  `json:"authBodyField,omitempty"`
	QueryParams    []QueryParamSpec        `json:"queryParams,omitempty"`
	BodyTemplate   map[string]any          `json:"bodyTemplate,omitempty"`
	ModeOverrides  map[string]ModeOverride `json:"modeOverrides,omitempty"`
	Response       ResponseSpec            `json:"response"`
}

// Validate checks structural invariants of a declarative spec against its manifest.
func (s DeclarativeSpec) Validate(m Manifest) error {
	if strings.TrimSpace(s.BaseURL) == "" && !hasBaseURLConfig(m) {
		return fmt.Errorf("声明式插件 %q 缺少 baseUrl（且未声明默认配置）", m.ID)
	}
	if len(s.Operations) == 0 {
		return fmt.Errorf("声明式插件 %q 缺少 operations 定义", m.ID)
	}
	for _, capName := range m.Capabilities {
		op, ok := s.Operations[capName]
		if !ok {
			return fmt.Errorf("声明式插件 %q 声明了 capability %q 但未定义对应 operation", m.ID, capName)
		}
		if err := op.Validate(m.ID, capName); err != nil {
			return err
		}
	}
	if healthOp, ok := s.Operations["health"]; ok {
		if err := healthOp.Validate(m.ID, "health"); err != nil {
			return err
		}
	}
	return nil
}

func hasBaseURLConfig(m Manifest) bool {
	if m.ConfigDefaults == nil {
		return false
	}
	_, ok := m.ConfigDefaults["baseUrl"]
	return ok
}

// Validate ensures an HTTPOperation has a legal HTTP method and response specification.
func (o HTTPOperation) Validate(pluginID, opName string) error {
	method := strings.ToUpper(strings.TrimSpace(o.Method))
	if method != http.MethodGet && method != http.MethodPost {
		return fmt.Errorf("插件 %q 的操作 %q 使用了不支持的 HTTP 方法 %q（仅允许 GET/POST）", pluginID, opName, o.Method)
	}
	if strings.TrimSpace(o.Path) == "" {
		return fmt.Errorf("插件 %q 的操作 %q 缺少 path", pluginID, opName)
	}
	if opName == CapFetch && !o.Response.PlainTextBody && len(o.Response.ExtractContentPath) == 0 && len(o.Response.DocumentsPath) == 0 {
		return fmt.Errorf("插件 %q 的 fetch 操作必须声明 response.extractContentPath、documentsPath 或 plainTextBody", pluginID)
	}
	if opName == CapBatch && len(o.Response.DocumentsPath) == 0 {
		return fmt.Errorf("插件 %q 的 batch 操作必须声明 response.documentsPath", pluginID)
	}
	return nil
}
