package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	maxResponseDeleteFields             = 200
	maxResponseDeleteFieldPathLength    = 512
	maxResponseDeleteFieldsConfigLength = 64 * 1024
	maxResponseReplaceRules             = 200
	maxResponseReplaceValueLength       = 8192
)

type ResponseReplaceRule struct {
	Path    string `json:"path"`
	From    string `json:"from"`
	To      string `json:"to"`
	Enabled bool   `json:"enabled"`
}

func ParseResponseDeleteFieldsConfig(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return nil, nil
	}
	if len(raw) > maxResponseDeleteFieldsConfigLength {
		return nil, fmt.Errorf("response delete fields config exceeds %d bytes", maxResponseDeleteFieldsConfigLength)
	}

	var items []string
	if strings.HasPrefix(raw, "[") {
		if err := json.Unmarshal([]byte(raw), &items); err != nil {
			return nil, fmt.Errorf("invalid response delete fields JSON array: %w", err)
		}
	} else {
		items = strings.FieldsFunc(raw, func(r rune) bool {
			return r == '\n' || r == '\r' || r == ','
		})
	}

	seen := make(map[string]struct{}, len(items))
	paths := make([]string, 0, len(items))
	for _, item := range items {
		path := strings.TrimSpace(item)
		path = strings.Trim(path, `"'`)
		if path == "" {
			continue
		}
		if err := validateResponseDeleteFieldPath(path); err != nil {
			return nil, err
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		paths = append(paths, path)
		if len(paths) > maxResponseDeleteFields {
			return nil, fmt.Errorf("response delete fields exceed limit: %d > %d", len(paths), maxResponseDeleteFields)
		}
	}

	return paths, nil
}

func ValidateResponseDeleteFieldsConfig(raw string) error {
	_, err := ParseResponseDeleteFieldsConfig(raw)
	return err
}

func NormalizeResponseDeleteFieldsConfig(raw string) (string, error) {
	paths, err := ParseResponseDeleteFieldsConfig(raw)
	if err != nil {
		return "", err
	}
	return strings.Join(paths, "\n"), nil
}

func ParseResponseReplaceRulesConfig(raw string) ([]ResponseReplaceRule, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return nil, nil
	}
	if len(raw) > maxResponseDeleteFieldsConfigLength {
		return nil, fmt.Errorf("response replace rules config exceeds %d bytes", maxResponseDeleteFieldsConfigLength)
	}

	var rules []ResponseReplaceRule
	if strings.HasPrefix(raw, "[") {
		var rawRules []struct {
			Path    string `json:"path"`
			Field   string `json:"field"`
			From    string `json:"from"`
			Search  string `json:"search"`
			To      string `json:"to"`
			Replace string `json:"replace"`
			Enabled *bool  `json:"enabled"`
		}
		if err := json.Unmarshal([]byte(raw), &rawRules); err != nil {
			return nil, fmt.Errorf("invalid response replace rules JSON array: %w", err)
		}
		rules = make([]ResponseReplaceRule, 0, len(rawRules))
		for _, rawRule := range rawRules {
			enabled := true
			if rawRule.Enabled != nil {
				enabled = *rawRule.Enabled
			}
			rules = append(rules, ResponseReplaceRule{
				Path:    firstNonEmpty(rawRule.Path, rawRule.Field),
				From:    firstNonEmpty(rawRule.From, rawRule.Search),
				To:      firstNonEmpty(rawRule.To, rawRule.Replace),
				Enabled: enabled,
			})
		}
	} else {
		for lineNumber, line := range strings.Split(raw, "\n") {
			line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
			if line == "" {
				continue
			}
			rule, err := parseResponseReplaceRuleLine(line)
			if err != nil {
				return nil, fmt.Errorf("response replace rule line %d is invalid: %w", lineNumber+1, err)
			}
			rules = append(rules, rule)
		}
	}

	normalized := make([]ResponseReplaceRule, 0, len(rules))
	for i, rule := range rules {
		rule.Path = strings.TrimSpace(rule.Path)
		rule.From = strings.TrimSpace(rule.From)
		rule.To = strings.TrimSpace(rule.To)
		if !rule.Enabled {
			continue
		}
		if err := validateResponseReplaceRule(rule); err != nil {
			return nil, fmt.Errorf("response replace rule %d is invalid: %w", i+1, err)
		}
		normalized = append(normalized, rule)
		if len(normalized) > maxResponseReplaceRules {
			return nil, fmt.Errorf("response replace rules exceed limit: %d > %d", len(normalized), maxResponseReplaceRules)
		}
	}

	return normalized, nil
}

func NormalizeResponseReplaceRulesConfig(raw string) (string, error) {
	rules, err := ParseResponseReplaceRulesConfig(raw)
	if err != nil {
		return "", err
	}
	lines := make([]string, 0, len(rules))
	for _, rule := range rules {
		lines = append(lines, rule.Path+" "+rule.From+" -> "+rule.To)
	}
	return strings.Join(lines, "\n"), nil
}

func parseResponseReplaceRuleLine(line string) (ResponseReplaceRule, error) {
	left, right, ok := strings.Cut(line, "->")
	if !ok {
		return ResponseReplaceRule{}, fmt.Errorf("expected format: field from -> to")
	}
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if left == "" {
		return ResponseReplaceRule{}, fmt.Errorf("missing field and search value")
	}
	path, from, ok := strings.Cut(left, " ")
	if !ok {
		path, from, ok = strings.Cut(left, "\t")
	}
	if !ok {
		return ResponseReplaceRule{}, fmt.Errorf("missing search value")
	}
	path = strings.TrimSuffix(strings.TrimSpace(path), ":")
	return ResponseReplaceRule{
		Path:    path,
		From:    from,
		To:      right,
		Enabled: true,
	}, nil
}

func validateResponseReplaceRule(rule ResponseReplaceRule) error {
	if rule.Path == "" {
		return fmt.Errorf("field path is required")
	}
	if err := validateResponseDeleteFieldPath(rule.Path); err != nil {
		return err
	}
	if rule.From == "" {
		return fmt.Errorf("search value is required")
	}
	if len(rule.From) > maxResponseReplaceValueLength {
		return fmt.Errorf("search value is too long")
	}
	if len(rule.To) > maxResponseReplaceValueLength {
		return fmt.Errorf("replacement value is too long")
	}
	return nil
}

func validateResponseDeleteFieldPath(path string) error {
	if len(path) > maxResponseDeleteFieldPathLength {
		return fmt.Errorf("response delete field path is too long: %q", path)
	}
	for _, r := range path {
		if unicode.IsControl(r) {
			return fmt.Errorf("response delete field path contains control characters: %q", path)
		}
	}
	return nil
}

func getGatewayResponseBodyDeleteFields(ctx context.Context, settingService *SettingService) []string {
	if settingService == nil {
		return nil
	}
	paths, err := ParseResponseDeleteFieldsConfig(settingService.GetResponseBodyDeleteFields(ctx))
	if err != nil {
		return nil
	}
	return paths
}

func getGatewayResponseSSEDeleteFields(ctx context.Context, settingService *SettingService) []string {
	if settingService == nil {
		return nil
	}
	paths, err := ParseResponseDeleteFieldsConfig(settingService.GetResponseSSEDeleteFields(ctx))
	if err != nil {
		return nil
	}
	return paths
}

func getGatewayResponseBodyReplaceRules(ctx context.Context, settingService *SettingService) []ResponseReplaceRule {
	if settingService == nil {
		return nil
	}
	rules, err := ParseResponseReplaceRulesConfig(settingService.GetResponseBodyReplaceRules(ctx))
	if err != nil {
		return nil
	}
	return rules
}

func getGatewayResponseSSEReplaceRules(ctx context.Context, settingService *SettingService) []ResponseReplaceRule {
	if settingService == nil {
		return nil
	}
	rules, err := ParseResponseReplaceRulesConfig(settingService.GetResponseSSEReplaceRules(ctx))
	if err != nil {
		return nil
	}
	return rules
}

func deleteJSONFieldsFromBytes(body []byte, paths []string) ([]byte, bool) {
	if len(body) == 0 || len(paths) == 0 || !json.Valid(body) {
		return body, false
	}
	out := body
	changed := false
	for _, path := range paths {
		next, err := sjson.DeleteBytes(out, path)
		if err != nil {
			continue
		}
		if !bytes.Equal(next, out) {
			changed = true
			out = next
		}
	}
	if !changed {
		return body, false
	}
	return out, true
}

func replaceJSONFieldValuesFromBytes(body []byte, rules []ResponseReplaceRule) ([]byte, bool) {
	if len(body) == 0 || len(rules) == 0 || !json.Valid(body) {
		return body, false
	}
	out := body
	changed := false
	for _, rule := range rules {
		if !rule.Enabled || rule.Path == "" || rule.From == "" {
			continue
		}
		var ok bool
		out, ok = replaceJSONFieldValue(out, rule)
		changed = ok || changed
	}
	if !changed {
		return body, false
	}
	return out, true
}

func replaceJSONFieldValue(body []byte, rule ResponseReplaceRule) ([]byte, bool) {
	if isRecursiveResponseFieldName(rule.Path) {
		var root any
		if err := json.Unmarshal(body, &root); err != nil {
			return body, false
		}
		if !replaceRecursiveResponseFieldValue(root, rule) {
			return body, false
		}
		out, err := json.Marshal(root)
		if err != nil {
			return body, false
		}
		return out, true
	}

	value := gjson.GetBytes(body, rule.Path)
	if !value.Exists() || value.Type != gjson.String {
		return body, false
	}
	oldValue := value.String()
	newValue := strings.ReplaceAll(oldValue, rule.From, rule.To)
	if oldValue == newValue {
		return body, false
	}
	out, err := sjson.SetBytes(body, rule.Path, newValue)
	if err != nil {
		return body, false
	}
	return out, true
}

func isRecursiveResponseFieldName(path string) bool {
	if path == "" {
		return false
	}
	for _, r := range path {
		if r == '.' || r == '#' || r == '*' || r == '[' || r == ']' || r == '\\' || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func replaceRecursiveResponseFieldValue(value any, rule ResponseReplaceRule) bool {
	changed := false
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			if key == rule.Path {
				if s, ok := child.(string); ok {
					replaced := strings.ReplaceAll(s, rule.From, rule.To)
					if replaced != s {
						v[key] = replaced
						changed = true
					}
				}
			}
			if replaceRecursiveResponseFieldValue(child, rule) {
				changed = true
			}
		}
	case []any:
		for _, child := range v {
			if replaceRecursiveResponseFieldValue(child, rule) {
				changed = true
			}
		}
	}
	return changed
}

func transformJSONResponseFields(body []byte, deletePaths []string, replaceRules []ResponseReplaceRule) ([]byte, bool) {
	out := body
	changed := false
	if replaced, ok := replaceJSONFieldValuesFromBytes(out, replaceRules); ok {
		out = replaced
		changed = true
	}
	if cleaned, ok := deleteJSONFieldsFromBytes(out, deletePaths); ok {
		out = cleaned
		changed = true
	}
	if !changed {
		return body, false
	}
	return out, true
}

func deleteJSONFieldsFromSSEDataLine(line string, paths []string) (string, bool) {
	return transformJSONFieldsInSSEDataLine(line, paths, nil)
}

func transformJSONFieldsInSSEDataLine(line string, deletePaths []string, replaceRules []ResponseReplaceRule) (string, bool) {
	if (len(deletePaths) == 0 && len(replaceRules) == 0) || !strings.HasPrefix(line, "data:") {
		return line, false
	}
	start := len("data:")
	for start < len(line) {
		if line[start] != ' ' && line[start] != '\t' {
			break
		}
		start++
	}
	payload := strings.TrimSpace(line[start:])
	if payload == "" || payload == "[DONE]" {
		return line, false
	}
	cleaned, ok := transformJSONResponseFields([]byte(payload), deletePaths, replaceRules)
	if !ok {
		return line, false
	}
	return line[:start] + string(cleaned), true
}

func deleteJSONFieldsFromSSEBody(body []byte, paths []string) ([]byte, bool) {
	return transformJSONFieldsInSSEBody(body, paths, nil)
}

func transformJSONFieldsInSSEBody(body []byte, deletePaths []string, replaceRules []ResponseReplaceRule) ([]byte, bool) {
	if len(body) == 0 || (len(deletePaths) == 0 && len(replaceRules) == 0) {
		return body, false
	}
	text := string(body)
	var b strings.Builder
	b.Grow(len(text))
	changed := false

	for len(text) > 0 {
		line := text
		eol := ""
		if idx := strings.IndexByte(text, '\n'); idx >= 0 {
			line = text[:idx]
			eol = "\n"
			text = text[idx+1:]
		} else {
			text = ""
		}
		if strings.HasSuffix(line, "\r") {
			line = strings.TrimSuffix(line, "\r")
			eol = "\r" + eol
		}
		if cleaned, ok := transformJSONFieldsInSSEDataLine(line, deletePaths, replaceRules); ok {
			line = cleaned
			changed = true
		}
		b.WriteString(line)
		b.WriteString(eol)
	}

	if !changed {
		return body, false
	}
	return []byte(b.String()), true
}
