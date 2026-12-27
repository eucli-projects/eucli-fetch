package pluginexec

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"eucli-fetch/internal/protocol"
)

func parseDeclarativeResponse(opName string, spec protocol.ResponseSpec, req protocol.ExecuteRequest, body []byte, contentType string) (protocol.ExecuteResult, error) {
	primaryURL := req.URL
	if primaryURL == "" && len(req.URLs) > 0 {
		primaryURL = req.URLs[0]
	}
	if spec.PlainTextBody {
		text := strings.TrimSpace(string(body))
		if text == "" {
			return protocol.ExecuteResult{}, &protocol.ProviderError{
				Category: protocol.ErrCatUpstream,
				Message:  "上游返回空正文",
			}
		}
		return protocol.ExecuteResult{
			Document: &protocol.FetchDocument{
				URL:         primaryURL,
				FinalURL:    primaryURL,
				Content:     text,
				ContentType: contentType,
			},
		}, nil
	}

	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		return protocol.ExecuteResult{}, &protocol.ProviderError{
			Category: protocol.ErrCatUpstream,
			Message:  fmt.Sprintf("解析上游 JSON 响应失败: %v", err),
		}
	}
	if err := verifySuccessAndBusinessCode(doc, spec); err != nil {
		return protocol.ExecuteResult{}, err
	}

	res := protocol.ExecuteResult{
		CostUSD: extractFirstFloat(doc, spec.CostPath),
		Credits: extractFirstFloat(doc, spec.CreditsPath),
	}

	if opName == protocol.CapBatch || (len(spec.DocumentsPath) > 0 && len(spec.ExtractContentPath) == 0) {
		docs := mapBatchDocuments(doc, spec, contentType)
		failed := mapBatchFailed(doc, spec)
		res.Documents = docs
		res.Failed = failed
		if opName == protocol.CapFetch && len(docs) > 0 {
			first := docs[0]
			if first.URL == "" {
				first.URL = primaryURL
			}
			res.Document = &first
		}
		if len(docs) == 0 && len(failed) == 0 {
			return protocol.ExecuteResult{}, &protocol.ProviderError{
				Category: protocol.ErrCatUpstream,
				Message:  "上游响应未包含任何有效抓取文档",
			}
		}
		return res, nil
	}

	content := extractFirstString(doc, spec.ExtractContentPath)
	htmlBody := extractFirstString(doc, spec.ExtractHTMLPath)
	if content == "" && htmlBody != "" {
		content = htmlBody
	}
	if content == "" {
		return protocol.ExecuteResult{}, &protocol.ProviderError{
			Category: protocol.ErrCatUpstream,
			Message:  "上游响应未包含有效正文内容",
		}
	}
	finalURL := extractFirstString(doc, spec.ExtractURLPath)
	if finalURL == "" {
		finalURL = primaryURL
	}
	res.Document = &protocol.FetchDocument{
		URL:         primaryURL,
		FinalURL:    finalURL,
		Title:       extractFirstString(doc, spec.ExtractTitlePath),
		Content:     content,
		HTML:        htmlBody,
		ContentType: contentType,
		Author:      extractFirstString(doc, spec.ExtractAuthorPath),
		PublishedAt: extractFirstString(doc, spec.ExtractPublishedAtPath),
		Description: extractFirstString(doc, spec.ExtractDescriptionPath),
	}
	return res, nil
}

func verifySuccessAndBusinessCode(doc any, spec protocol.ResponseSpec) error {
	if err := verifySuccessFlag(doc, spec); err != nil {
		return err
	}
	if spec.CodeField == "" || spec.ExpectedCode == nil {
		return nil
	}
	val, ok := lookupDotPath(doc, spec.CodeField)
	if !ok {
		return nil
	}
	codeFloat, ok := toFloat(val)
	if !ok {
		return nil
	}
	codeInt := int(codeFloat)
	if codeInt == *spec.ExpectedCode {
		return nil
	}
	msg := ""
	if spec.MessageField != "" {
		msg = extractFirstString(doc, []string{spec.MessageField})
	}
	return &protocol.ProviderError{
		Category: classifyBusinessCode(codeInt, spec),
		Code:     strconv.Itoa(codeInt),
		Message:  fmt.Sprintf("上游业务错误码 %d: %s", codeInt, msg),
	}
}

func verifySuccessFlag(doc any, spec protocol.ResponseSpec) error {
	if spec.SuccessField == "" {
		return nil
	}
	val, ok := lookupDotPath(doc, spec.SuccessField)
	if !ok {
		return nil
	}
	b, isBool := val.(bool)
	if !isBool || b {
		return nil
	}
	msg := extractFirstString(doc, []string{spec.MessageField, "error", "message", "errors.0.message"})
	if msg == "" {
		msg = "upstream returned success=false"
	}
	return &protocol.ProviderError{Category: protocol.ErrCatUpstream, Message: msg}
}

func classifyBusinessCode(codeInt int, spec protocol.ResponseSpec) string {
	switch {
	case containsInt(spec.AuthStatusCodes, codeInt):
		return protocol.ErrCatAuth
	case containsInt(spec.QuotaStatusCodes, codeInt):
		return protocol.ErrCatQuota
	case containsInt(spec.RateLimitStatusCodes, codeInt):
		return protocol.ErrCatRateLimit
	default:
		return protocol.ErrCatUpstream
	}
}

func mapBatchDocuments(doc any, spec protocol.ResponseSpec, contentType string) []protocol.FetchDocument {
	rawItems := extractFirstSlice(doc, spec.DocumentsPath)
	out := make([]protocol.FetchDocument, 0, len(rawItems))
	for _, raw := range rawItems {
		content := extractFirstString(raw, spec.DocFields.Content)
		htmlBody := extractFirstString(raw, spec.DocFields.HTML)
		if content == "" && htmlBody != "" {
			content = htmlBody
		}
		itemURL := extractFirstString(raw, spec.DocFields.URL)
		if content == "" {
			continue
		}
		out = append(out, protocol.FetchDocument{
			URL:         itemURL,
			FinalURL:    itemURL,
			Title:       extractFirstString(raw, spec.DocFields.Title),
			Content:     content,
			HTML:        htmlBody,
			ContentType: contentType,
			Author:      extractFirstString(raw, spec.DocFields.Author),
			PublishedAt: extractFirstString(raw, spec.DocFields.PublishedAt),
			Description: extractFirstString(raw, spec.DocFields.Description),
		})
	}
	return out
}

func mapBatchFailed(doc any, spec protocol.ResponseSpec) []protocol.FailedURL {
	if len(spec.FailedPath) == 0 {
		return nil
	}
	rawFailed := extractFirstSlice(doc, spec.FailedPath)
	out := make([]protocol.FailedURL, 0, len(rawFailed))
	for _, raw := range rawFailed {
		u := extractFirstString(raw, spec.FailedFields.URL)
		errMsg := extractFirstString(raw, spec.FailedFields.Error)
		if u == "" && errMsg == "" {
			continue
		}
		if errMsg == "" {
			errMsg = "上游批量提取返回失败"
		}
		out = append(out, protocol.FailedURL{URL: u, Error: errMsg})
	}
	return out
}

func extractFirstString(doc any, paths []string) string {
	for _, p := range paths {
		if p == "" {
			continue
		}
		val, ok := lookupDotPath(doc, p)
		if !ok {
			continue
		}
		if s := valueToText(val); s != "" {
			return s
		}
	}
	return ""
}

func extractFirstFloat(doc any, paths []string) *float64 {
	for _, p := range paths {
		val, ok := lookupDotPath(doc, p)
		if !ok {
			continue
		}
		if f, ok := toFloat(val); ok {
			cp := f
			return &cp
		}
	}
	return nil
}

func extractFirstSlice(doc any, paths []string) []any {
	for _, p := range paths {
		if p == "$" {
			if arr, ok := doc.([]any); ok {
				return arr
			}
			continue
		}
		val, ok := lookupDotPath(doc, p)
		if !ok {
			continue
		}
		if arr, ok := val.([]any); ok {
			return arr
		}
	}
	return nil
}

func lookupDotPath(doc any, dotPath string) (any, bool) {
	if dotPath == "" {
		return nil, false
	}
	cur := doc
	for _, seg := range strings.Split(dotPath, ".") {
		switch typed := cur.(type) {
		case map[string]any:
			next, ok := typed[seg]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(typed) {
				return nil, false
			}
			cur = typed[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

func valueToText(val any) string {
	switch t := val.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case []any:
		parts := make([]string, 0, len(t))
		for _, item := range t {
			if s := valueToText(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n\n")
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		return ""
	}
}

func toFloat(val any) (float64, bool) {
	switch t := val.(type) {
	case float64:
		return t, true
	case int:
		return float64(t), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		return f, err == nil
	default:
		return 0, false
	}
}
