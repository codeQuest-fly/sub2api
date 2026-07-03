package service

import (
	"net/http"
	"net/url"
	"strings"
)

var allowedAnthropicAPIKeyAuthHeaderNames = map[string]struct{}{
	"authorization": {},
	"x-api-key":     {},
}

func parseAnthropicAPIKeyAuthHeader(raw string) (string, string, bool) {
	raw = strings.TrimSpace(raw)
	colon := strings.Index(raw, ":")
	if colon <= 0 {
		return "", "", false
	}
	name := strings.TrimSpace(raw[:colon])
	value := strings.TrimSpace(raw[colon+1:])
	if name == "" || value == "" || !isValidOAuthAccountHeaderName(name) {
		return "", "", false
	}
	if _, ok := allowedAnthropicAPIKeyAuthHeaderNames[strings.ToLower(name)]; !ok {
		return "", "", false
	}
	return name, value, true
}

func shouldUseBearerAuthForAnthropicAPIKey(baseURL string, token string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}
	if _, _, ok := parseAnthropicAPIKeyAuthHeader(token); ok {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "api.individual.githubcopilot.com" || strings.HasSuffix(host, ".githubcopilot.com") {
		return true
	}
	return strings.HasPrefix(token, "gho_") ||
		strings.HasPrefix(token, "ghu_") ||
		strings.HasPrefix(token, "ghs_") ||
		strings.HasPrefix(token, "ghp_") ||
		strings.HasPrefix(token, "github_pat_")
}

func setAnthropicAPIKeyAuthHeader(headers http.Header, token string) {
	setAnthropicAPIKeyAuthHeaderForBaseURL(headers, token, "")
}

func setAnthropicAPIKeyAuthHeaderForBaseURL(headers http.Header, token string, baseURL string) {
	if headers == nil {
		return
	}
	deleteHeaderAllForms(headers, "authorization")
	deleteHeaderAllForms(headers, "x-api-key")
	deleteHeaderAllForms(headers, "x-goog-api-key")
	if name, value, ok := parseAnthropicAPIKeyAuthHeader(token); ok {
		setHeaderRaw(headers, name, value)
		return
	}
	if shouldUseBearerAuthForAnthropicAPIKey(baseURL, token) {
		setHeaderRaw(headers, "authorization", "Bearer "+strings.TrimSpace(token))
		return
	}
	setHeaderRaw(headers, "x-api-key", token)
}
