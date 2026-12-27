package pluginexec

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"eucli-fetch/internal/protocol"
)

// Declarative executes declarative HTTP/JSON fetch provider plugins defined by manifest.json + spec.json.
type Declarative struct {
	manifest protocol.Manifest
	spec     protocol.DeclarativeSpec
	client   *http.Client
}

// NewDeclarative builds a declarative plugin executor.
func NewDeclarative(manifest protocol.Manifest, spec protocol.DeclarativeSpec, client *http.Client) *Declarative {
	if client == nil {
		client = &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}
	}
	return &Declarative{manifest: manifest, spec: spec, client: client}
}

// Manifest returns the plugin's authoritative manifest.
func (d *Declarative) Manifest() protocol.Manifest { return d.manifest }

// Probe verifies manifest and declarative spec invariants offline.
func (d *Declarative) Probe(_ context.Context, _ time.Duration) error {
	if err := d.manifest.Validate(); err != nil {
		return err
	}
	return d.spec.Validate(d.manifest)
}

// Execute renders the declared HTTP request, executes it, and normalizes the response.
func (d *Declarative) Execute(ctx context.Context, req protocol.ExecuteRequest) (protocol.ExecuteResult, error) {
	opName := req.Operation
	if opName == "" {
		opName = protocol.CapFetch
	}
	op, ok := d.spec.Operations[opName]
	if !ok {
		return protocol.ExecuteResult{}, &protocol.ProviderError{
			Category: protocol.ErrCatInvalid,
			Code:     "UNSUPPORTED_OPERATION",
			Message:  fmt.Sprintf("插件 %q 不支持操作 %q", d.manifest.ID, opName),
		}
	}
	if d.manifest.Auth.Required && strings.TrimSpace(req.APIKey) == "" && !d.manifest.Auth.AllowAnonymous {
		return protocol.ExecuteResult{}, &protocol.ProviderError{
			Category: protocol.ErrCatAuth,
			Code:     "MISSING_API_KEY",
			Message:  fmt.Sprintf("插件 %q 需要配置 API Key", d.manifest.ID),
		}
	}

	httpReq, err := d.buildRequest(ctx, op, req)
	if err != nil {
		return protocol.ExecuteResult{}, &protocol.ProviderError{
			Category: protocol.ErrCatInvalid,
			Message:  err.Error(),
		}
	}

	reqCtx, cancel := resolveBudget(ctx, req.TimeoutMs)
	defer cancel()
	httpReq = httpReq.WithContext(reqCtx)

	resp, err := d.client.Do(httpReq)
	if err != nil {
		cat := protocol.ErrCatUpstream
		if reqCtx.Err() != nil {
			cat = protocol.ErrCatTimeout
		}
		return protocol.ExecuteResult{}, &protocol.ProviderError{
			Category: cat,
			Message:  fmt.Sprintf("请求插件 %q 上游失败: %v", d.manifest.ID, err),
		}
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, defaultMaxResponseLen))
	if err != nil {
		return protocol.ExecuteResult{}, &protocol.ProviderError{
			Category: protocol.ErrCatUpstream,
			Message:  fmt.Sprintf("读取插件 %q 响应失败: %v", d.manifest.ID, err),
		}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return protocol.ExecuteResult{}, &protocol.ProviderError{
			Category:   classifyHTTPStatus(resp.StatusCode, op.Response),
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfterSeconds(resp.Header.Get("Retry-After")),
			Message:    fmt.Sprintf("HTTP %d: %s", resp.StatusCode, summarizeBody(body)),
		}
	}
	return parseDeclarativeResponse(opName, op.Response, req, body, resp.Header.Get("Content-Type"))
}

func (d *Declarative) buildRequest(ctx context.Context, op protocol.HTTPOperation, req protocol.ExecuteRequest) (*http.Request, error) {
	base := firstNonEmpty(req.BaseURL, configString(req.PluginConfig, "baseUrl"), d.spec.BaseURL)
	cleanBase, err := ensureAbsoluteBase(base)
	if err != nil {
		return nil, err
	}
	vars := buildTemplateVars(req, cleanBase)
	pathTpl, opHeaders, querySpecs, bodyMap := resolveEffectiveOperation(op, req, vars)

	targetURL, err := buildRequestURL(d.manifest.ID, cleanBase, pathTpl, querySpecs, op.AuthQueryParam, req.APIKey, vars)
	if err != nil {
		return nil, err
	}
	method := strings.ToUpper(strings.TrimSpace(op.Method))
	bodyReader, err := buildRequestBody(method, bodyMap, op.AuthBodyField, req, vars)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("创建 HTTP 请求失败: %w", err)
	}
	if method == http.MethodPost {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	applyHeaders(httpReq, d.spec.Headers, vars)
	applyHeaders(httpReq, opHeaders, vars)
	apiKey := strings.TrimSpace(req.APIKey)
	if apiKey != "" {
		if op.AuthBasicUser {
			httpReq.SetBasicAuth(apiKey, "")
		} else if op.AuthHeader != nil {
			httpReq.Header.Set(op.AuthHeader.Name, op.AuthHeader.Prefix+apiKey)
		}
	}
	return httpReq, nil
}

func resolveEffectiveOperation(op protocol.HTTPOperation, req protocol.ExecuteRequest, vars map[string]string) (string, map[string]string, []protocol.QueryParamSpec, map[string]any) {
	pathTpl := op.Path
	headers := cloneStringMap(op.Headers)
	querySpecs := append([]protocol.QueryParamSpec(nil), op.QueryParams...)
	bodyMap := cloneMap(op.BodyTemplate)
	ov, ok := op.ModeOverrides[strings.ToLower(strings.TrimSpace(req.Mode))]
	if !ok {
		return pathTpl, headers, querySpecs, bodyMap
	}
	if ov.Path != "" {
		pathTpl = ov.Path
	}
	for k, v := range ov.Headers {
		if headers == nil {
			headers = map[string]string{}
		}
		if existing, exists := headers[k]; exists && hasExplicitUserOverride(existing, req, vars) {
			continue
		}
		headers[k] = v
	}
	if len(ov.QueryParams) > 0 {
		querySpecs = mergeOverrideQueryParams(querySpecs, ov.QueryParams, req, vars)
	}
	for k, v := range ov.BodyFields {
		if bodyMap == nil {
			bodyMap = map[string]any{}
		}
		if existing, exists := bodyMap[k]; exists && hasExplicitUserOverride(existing, req, vars) {
			continue
		}
		bodyMap[k] = v
	}
	return pathTpl, headers, querySpecs, bodyMap
}

func mergeOverrideQueryParams(base, overrides []protocol.QueryParamSpec, req protocol.ExecuteRequest, vars map[string]string) []protocol.QueryParamSpec {
	explicitNames := make(map[string]bool, len(base))
	for _, qp := range base {
		if hasExplicitUserOverride(qp.Value, req, vars) {
			explicitNames[qp.Name] = true
		}
	}
	merged := append([]protocol.QueryParamSpec(nil), base...)
	for _, ov := range overrides {
		if explicitNames[ov.Name] {
			continue
		}
		merged = append(merged, ov)
	}
	return merged
}

func hasExplicitUserOverride(tplVal any, req protocol.ExecuteRequest, vars map[string]string) bool {
	s, ok := tplVal.(string)
	if !ok {
		return false
	}
	isPlaceholder := strings.HasPrefix(s, "$option:") || strings.HasPrefix(s, "$config:") || (strings.Contains(s, "{") && strings.Contains(s, "}"))
	if !isPlaceholder {
		return false
	}
	val, keep := expandBodyString(s, req, vars)
	if !keep {
		return false
	}
	if str, isStr := val.(string); isStr {
		return strings.TrimSpace(str) != ""
	}
	return val != nil
}

func buildRequestURL(pluginID, cleanBase, pathTpl string, querySpecs []protocol.QueryParamSpec, authQueryParam, apiKey string, vars map[string]string) (string, error) {
	expandedPath, missingPathVar := expandString(pathTpl, vars)
	if missingPathVar {
		return "", fmt.Errorf("插件 %q 路径模板 %q 缺少必需配置或选项（请运行 efetch plugin help %s 查看配置方式）", pluginID, pathTpl, pluginID)
	}
	targetURL := expandedPath
	if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
		if !strings.HasPrefix(targetURL, "/") {
			targetURL = "/" + targetURL
		}
		targetURL = cleanBase + targetURL
	}
	u, err := url.Parse(targetURL)
	if err != nil {
		return "", fmt.Errorf("构造请求 URL 失败: %w", err)
	}
	q := u.Query()
	for _, qp := range querySpecs {
		val, missing := expandString(qp.Value, vars)
		if (missing || strings.TrimSpace(val) == "") && qp.OmitEmpty {
			continue
		}
		if strings.TrimSpace(val) == "" && missing {
			continue
		}
		q.Set(qp.Name, val)
	}
	if authQueryParam != "" && strings.TrimSpace(apiKey) != "" {
		q.Set(authQueryParam, strings.TrimSpace(apiKey))
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func buildRequestBody(method string, bodyMap map[string]any, authBodyField string, req protocol.ExecuteRequest, vars map[string]string) (io.Reader, error) {
	if method != http.MethodPost {
		return nil, nil
	}
	expandedBody := expandBodyObject(bodyMap, req, vars)
	if authBodyField != "" && strings.TrimSpace(req.APIKey) != "" {
		expandedBody[authBodyField] = strings.TrimSpace(req.APIKey)
	}
	rawJSON, err := json.Marshal(expandedBody)
	if err != nil {
		return nil, fmt.Errorf("序列化请求 JSON 失败: %w", err)
	}
	return bytes.NewReader(rawJSON), nil
}

func applyHeaders(httpReq *http.Request, hdrs map[string]string, vars map[string]string) {
	for k, v := range hdrs {
		expanded, missing := expandString(v, vars)
		if missing || strings.TrimSpace(expanded) == "" {
			continue
		}
		httpReq.Header.Set(k, expanded)
	}
}

func buildTemplateVars(req protocol.ExecuteRequest, baseURL string) map[string]string {
	primaryURL := strings.TrimSpace(req.URL)
	if primaryURL == "" && len(req.URLs) > 0 {
		primaryURL = strings.TrimSpace(req.URLs[0])
	}
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "markdown"
	}
	timeoutSec := ""
	timeoutMs := ""
	if req.TimeoutMs > 0 {
		timeoutMs = strconv.FormatInt(req.TimeoutMs, 10)
		sec := (req.TimeoutMs + 999) / 1000
		if sec < 1 {
			sec = 1
		}
		timeoutSec = strconv.FormatInt(sec, 10)
	}
	maxChars := ""
	if req.MaxChars > 0 {
		maxChars = strconv.Itoa(req.MaxChars)
	}
	vars := map[string]string{
		"baseUrl":    baseURL,
		"url":        primaryURL,
		"urlEncoded": url.QueryEscape(primaryURL),
		"mode":       strings.ToLower(strings.TrimSpace(req.Mode)),
		"format":     format,
		"objective":  strings.TrimSpace(req.Objective),
		"selector":   strings.TrimSpace(req.Selector),
		"maxChars":   maxChars,
		"timeoutMs":  timeoutMs,
		"timeoutSec": timeoutSec,
		"apiKey":     strings.TrimSpace(req.APIKey),
	}
	for k, v := range req.Options {
		if s := scalarToString(v); s != "" {
			vars["option."+k] = s
		}
	}
	for k, v := range req.PluginConfig {
		if s := scalarToString(v); s != "" {
			vars["config."+k] = s
		}
	}
	return vars
}

// expandString interpolates {var} and pipe-fallback {var1|var2} placeholders.
func expandString(tpl string, vars map[string]string) (string, bool) {
	if !strings.Contains(tpl, "{") {
		return tpl, false
	}
	var out strings.Builder
	missing := false
	for i := 0; i < len(tpl); {
		openIdx := strings.IndexByte(tpl[i:], '{')
		if openIdx < 0 {
			out.WriteString(tpl[i:])
			break
		}
		out.WriteString(tpl[i : i+openIdx])
		rest := tpl[i+openIdx+1:]
		closeIdx := strings.IndexByte(rest, '}')
		if closeIdx < 0 {
			out.WriteString(tpl[i+openIdx:])
			break
		}
		expr := rest[:closeIdx]
		val := resolvePipeExpr(expr, vars)
		if val == "" {
			missing = true
		}
		out.WriteString(val)
		i += openIdx + 1 + closeIdx + 1
	}
	return out.String(), missing
}

func resolvePipeExpr(expr string, vars map[string]string) string {
	for _, part := range strings.Split(expr, "|") {
		if v := vars[strings.TrimSpace(part)]; v != "" {
			return v
		}
	}
	return ""
}

func expandBodyObject(tpl map[string]any, req protocol.ExecuteRequest, vars map[string]string) map[string]any {
	out := make(map[string]any, len(tpl))
	for k, rawVal := range tpl {
		val, keep := expandBodyValue(rawVal, req, vars)
		if keep {
			out[k] = val
		}
	}
	return out
}

func expandBodyValue(raw any, req protocol.ExecuteRequest, vars map[string]string) (any, bool) {
	switch typed := raw.(type) {
	case string:
		return expandBodyString(typed, req, vars)
	case map[string]any:
		nested := expandBodyObject(typed, req, vars)
		if len(nested) == 0 {
			return nil, false
		}
		return nested, true
	case []any:
		arr := make([]any, 0, len(typed))
		for _, elem := range typed {
			if ev, keep := expandBodyValue(elem, req, vars); keep {
				arr = append(arr, ev)
			}
		}
		if len(arr) == 0 {
			return nil, false
		}
		return arr, true
	default:
		return typed, true
	}
}

func expandBodyString(s string, req protocol.ExecuteRequest, vars map[string]string) (any, bool) {
	switch s {
	case "$urls":
		if len(req.URLs) > 0 {
			return req.URLs, true
		}
		if strings.TrimSpace(req.URL) == "" {
			return nil, false
		}
		return []string{req.URL}, true
	case "$format":
		f := strings.ToLower(strings.TrimSpace(req.Format))
		if f == "" {
			f = "markdown"
		}
		return f, true
	case "$objective":
		if strings.TrimSpace(req.Objective) == "" {
			return nil, false
		}
		return strings.TrimSpace(req.Objective), true
	case "$selector":
		if strings.TrimSpace(req.Selector) == "" {
			return nil, false
		}
		return strings.TrimSpace(req.Selector), true
	case "$maxChars":
		if req.MaxChars <= 0 {
			return nil, false
		}
		return req.MaxChars, true
	case "$timeoutMs":
		if req.TimeoutMs <= 0 {
			return nil, false
		}
		return req.TimeoutMs, true
	case "$timeoutSec":
		if req.TimeoutMs <= 0 {
			return nil, false
		}
		sec := (req.TimeoutMs + 999) / 1000
		if sec < 1 {
			sec = 1
		}
		return sec, true
	}
	if strings.HasPrefix(s, "$option:") {
		key := strings.TrimPrefix(s, "$option:")
		if v, ok := req.Options[key]; ok && v != nil {
			return v, true
		}
		return nil, false
	}
	if strings.HasPrefix(s, "$config:") {
		key := strings.TrimPrefix(s, "$config:")
		if v, ok := req.PluginConfig[key]; ok && v != nil {
			return v, true
		}
		return nil, false
	}
	expanded, missing := expandString(s, vars)
	if missing {
		return nil, false
	}
	return expanded, true
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func cloneStringMap(src map[string]string) map[string]string {
	if src == nil {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func configString(cfg map[string]any, key string) string {
	if cfg == nil {
		return ""
	}
	return scalarToString(cfg[key])
}

func scalarToString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case bool:
		return strconv.FormatBool(t)
	default:
		return ""
	}
}
