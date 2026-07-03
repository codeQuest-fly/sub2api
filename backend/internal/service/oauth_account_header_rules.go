package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

const (
	maxOAuthAccountHeaderRules          = 100
	maxOAuthAccountHeaderRuleHeaders    = 50
	maxOAuthAccountHeaderRuleNameLength = 128
	maxOAuthAccountHeaderValueLength    = 8192
)

var blockedOAuthAccountHeaderNames = map[string]struct{}{
	"authorization":       {},
	"cookie":              {},
	"set-cookie":          {},
	"x-api-key":           {},
	"x-goog-api-key":      {},
	"host":                {},
	"content-length":      {},
	"connection":          {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"te":                  {},
	"trailer":             {},
	"transfer-encoding":   {},
	"upgrade":             {},
	"alt-svc":             {},
}

type OAuthAccountHeaderRule struct {
	ID                  string            `json:"id,omitempty"`
	Enabled             bool              `json:"enabled"`
	Platforms           []string          `json:"platforms,omitempty"`
	AccountTypes        []string          `json:"account_types,omitempty"`
	AccountIDs          []int64           `json:"account_ids,omitempty"`
	AccountNameContains string            `json:"account_name_contains,omitempty"`
	AccountNameRegex    string            `json:"account_name_regex,omitempty"`
	Headers             map[string]string `json:"headers"`
}

func ParseOAuthAccountHeaderRulesConfig(raw string) ([]OAuthAccountHeaderRule, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var rules []OAuthAccountHeaderRule
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return nil, fmt.Errorf("invalid oauth account header rules JSON: %w", err)
	}
	if err := validateOAuthAccountHeaderRules(rules); err != nil {
		return nil, err
	}
	return rules, nil
}

func ValidateOAuthAccountHeaderRulesConfig(raw string) error {
	_, err := ParseOAuthAccountHeaderRulesConfig(raw)
	return err
}

func validateOAuthAccountHeaderRules(rules []OAuthAccountHeaderRule) error {
	if len(rules) > maxOAuthAccountHeaderRules {
		return fmt.Errorf("oauth account header rules exceed limit: %d > %d", len(rules), maxOAuthAccountHeaderRules)
	}
	for i, rule := range rules {
		if len(rule.Headers) > maxOAuthAccountHeaderRuleHeaders {
			return fmt.Errorf("oauth account header rule %d has too many headers: %d > %d", i+1, len(rule.Headers), maxOAuthAccountHeaderRuleHeaders)
		}
		if strings.TrimSpace(rule.AccountNameRegex) != "" {
			if _, err := regexp.Compile(rule.AccountNameRegex); err != nil {
				return fmt.Errorf("oauth account header rule %d has invalid account_name_regex: %w", i+1, err)
			}
		}
		for key, value := range rule.Headers {
			key = strings.TrimSpace(key)
			if key == "" {
				return fmt.Errorf("oauth account header rule %d contains empty header name", i+1)
			}
			if len(key) > maxOAuthAccountHeaderRuleNameLength {
				return fmt.Errorf("oauth account header rule %d header %q is too long", i+1, key)
			}
			if !isValidOAuthAccountHeaderName(key) {
				return fmt.Errorf("oauth account header rule %d header %q is invalid", i+1, key)
			}
			if _, blocked := blockedOAuthAccountHeaderNames[strings.ToLower(key)]; blocked {
				return fmt.Errorf("oauth account header rule %d header %q is protected and cannot be customized", i+1, key)
			}
			if len(value) > maxOAuthAccountHeaderValueLength {
				return fmt.Errorf("oauth account header rule %d header %q value is too long", i+1, key)
			}
		}
	}
	return nil
}

func isValidOAuthAccountHeaderName(name string) bool {
	for _, r := range name {
		if r <= 32 || r >= 127 {
			return false
		}
		switch r {
		case '(', ')', '<', '>', '@', ',', ';', ':', '\\', '"', '/', '[', ']', '?', '=', '{', '}':
			return false
		}
	}
	return true
}

func applyOAuthAccountHeaderRules(ctx context.Context, settingService *SettingService, account *Account, req *http.Request) {
	if req == nil {
		return
	}
	applyOAuthAccountHeaderRulesToHeader(ctx, settingService, account, req.Header)
}

func applyOAuthAccountHeaderRulesToHeader(ctx context.Context, settingService *SettingService, account *Account, headers http.Header) {
	if settingService == nil || account == nil || headers == nil || !supportsOAuthAccountHeaderRules(account) {
		return
	}
	rules, err := ParseOAuthAccountHeaderRulesConfig(settingService.GetOAuthAccountHeaderRules(ctx))
	if err != nil || len(rules) == 0 {
		return
	}
	for _, rule := range rules {
		if !rule.Enabled || !oauthAccountHeaderRuleMatches(rule, account) {
			continue
		}
		for key, value := range rule.Headers {
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			if strings.TrimSpace(value) == "" {
				deleteHeaderAllForms(headers, key)
				continue
			}
			deleteHeaderAllForms(headers, key)
			setHeaderRaw(headers, key, value)
		}
	}
}

func oauthAccountHeaderRuleMatches(rule OAuthAccountHeaderRule, account *Account) bool {
	if account == nil {
		return false
	}
	if account.Type == AccountTypeAPIKey && len(rule.AccountTypes) == 0 {
		return false
	}
	if !matchesStringFilter(rule.Platforms, account.Platform) {
		return false
	}
	if !matchesStringFilter(rule.AccountTypes, account.Type) {
		return false
	}
	if len(rule.AccountIDs) > 0 {
		matched := false
		for _, id := range rule.AccountIDs {
			if id == account.ID {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if needle := strings.TrimSpace(rule.AccountNameContains); needle != "" {
		if !strings.Contains(strings.ToLower(account.Name), strings.ToLower(needle)) {
			return false
		}
	}
	if pattern := strings.TrimSpace(rule.AccountNameRegex); pattern != "" {
		re, err := regexp.Compile(pattern)
		if err != nil || !re.MatchString(account.Name) {
			return false
		}
	}
	return true
}

func supportsOAuthAccountHeaderRules(account *Account) bool {
	if account == nil {
		return false
	}
	if account.IsOAuth() {
		return true
	}
	return account.Platform == PlatformAnthropic && account.Type == AccountTypeAPIKey
}

func matchesStringFilter(allowed []string, value string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, item := range allowed {
		if strings.EqualFold(strings.TrimSpace(item), value) {
			return true
		}
	}
	return false
}
