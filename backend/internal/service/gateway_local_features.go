package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/anthropicid"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	anthropicForceHTTP1ModeSelected = "selected"
	anthropicForceHTTP1ModeAll      = "all"
)

const (
	anthropicMessageIDRewriteModeSelected = "selected"
	anthropicMessageIDRewriteModeAll      = "all"
)

// normalizeAnthropicPassthroughUsage applies the account-level usage policy.
// It only shapes the usage returned to the client; billing keeps upstream values.
// The total context (input + cache_read + cache_write) is conserved: input is
// fixed to 1, cache_write is recomputed as round(ctx*ratio), and cache_read
// takes the remainder so that 1 + cache_read + cache_write == ctx. Output is unchanged.
func normalizeAnthropicPassthroughUsage(usage *ClaudeUsage, ratios ...float64) {
	if usage == nil {
		return
	}
	ratio := 0.3
	if len(ratios) > 0 {
		ratio = ratios[0]
	}
	if ratio <= 0 || ratio > 1 {
		ratio = 0.3
	}

	ctx := usage.InputTokens + usage.CacheReadInputTokens + usage.CacheCreationInputTokens
	newCacheWrite := int(math.Round(float64(ctx) * ratio))
	if newCacheWrite < 0 {
		newCacheWrite = 0
	}
	// input 固定占用 1 个 token，cache_write 最多只能占剩余部分。
	if maxCacheWrite := max(ctx-1, 0); newCacheWrite > maxCacheWrite {
		newCacheWrite = maxCacheWrite
	}
	orig5m := usage.CacheCreation5mTokens
	orig1h := usage.CacheCreation1hTokens
	usage.InputTokens = 1
	usage.CacheReadInputTokens = max(ctx-1-newCacheWrite, 0)
	usage.CacheCreationInputTokens = newCacheWrite
	switch {
	case newCacheWrite == 0:
		usage.CacheCreation5mTokens = 0
		usage.CacheCreation1hTokens = 0
	case orig5m == 0 && orig1h == 0:
		usage.CacheCreation5mTokens = newCacheWrite
		usage.CacheCreation1hTokens = 0
	default:
		new5m := int(math.Round(float64(newCacheWrite) * float64(orig5m) / float64(orig5m+orig1h)))
		if new5m > newCacheWrite {
			new5m = newCacheWrite
		}
		usage.CacheCreation5mTokens = new5m
		usage.CacheCreation1hTokens = newCacheWrite - new5m
	}
}

func normalizeAnthropicCacheTTLInjectionTarget(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case cacheTTLTarget5m:
		return cacheTTLTarget5m
	case cacheTTLTarget1h, "":
		return cacheTTLTarget1h
	default:
		return cacheTTLTarget1h
	}
}

func ValidateAnthropicCacheTTLInjectionTarget(raw string) error {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" || trimmed == cacheTTLTarget5m || trimmed == cacheTTLTarget1h {
		return nil
	}
	return infraerrors.BadRequest("INVALID_ANTHROPIC_CACHE_TTL_INJECTION_TARGET", "anthropic cache ttl injection target must be 5m or 1h")
}

func normalizeAnthropicMessageIDRewriteMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case anthropicMessageIDRewriteModeAll:
		return anthropicMessageIDRewriteModeAll
	case anthropicMessageIDRewriteModeSelected, "":
		return anthropicMessageIDRewriteModeSelected
	default:
		return anthropicMessageIDRewriteModeSelected
	}
}

func ValidateAnthropicMessageIDRewriteMode(raw string) error {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" || trimmed == anthropicMessageIDRewriteModeSelected || trimmed == anthropicMessageIDRewriteModeAll {
		return nil
	}
	return infraerrors.BadRequest("INVALID_ANTHROPIC_MESSAGE_ID_REWRITE_MODE", "anthropic message id rewrite mode must be selected or all")
}

func normalizeAnthropicForceHTTP1Mode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case anthropicForceHTTP1ModeAll:
		return anthropicForceHTTP1ModeAll
	case anthropicForceHTTP1ModeSelected, "":
		return anthropicForceHTTP1ModeSelected
	default:
		return anthropicForceHTTP1ModeSelected
	}
}

func ValidateAnthropicForceHTTP1Mode(raw string) error {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" || trimmed == anthropicForceHTTP1ModeSelected || trimmed == anthropicForceHTTP1ModeAll {
		return nil
	}
	return infraerrors.BadRequest("INVALID_ANTHROPIC_FORCE_HTTP1_MODE", "anthropic force http1 mode must be selected or all")
}

func parsePositiveInt64JSONIDs(raw string, errorCode string, message string) ([]int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var ids []int64
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, infraerrors.BadRequest(errorCode, message)
	}
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, infraerrors.BadRequest(errorCode, "api key account ids must be positive integers")
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

func normalizePositiveInt64JSONIDs(raw string, errorCode string, message string) (string, error) {
	ids, err := parsePositiveInt64JSONIDs(raw, errorCode, message)
	if err != nil {
		return "", err
	}
	if len(ids) == 0 {
		return "[]", nil
	}
	blob, err := json.Marshal(ids)
	if err != nil {
		return "", fmt.Errorf("marshal id list: %w", err)
	}
	return string(blob), nil
}

func parseClaudeOAuthSystemPromptInjectionAPIKeyAccountIDs(raw string) ([]int64, error) {
	return parsePositiveInt64JSONIDs(
		raw,
		"INVALID_CLAUDE_OAUTH_SYSTEM_PROMPT_INJECTION_API_KEY_ACCOUNT_IDS",
		"api key account ids must be a JSON array",
	)
}

func ValidateClaudeOAuthSystemPromptInjectionAPIKeyAccountIDs(raw string) error {
	_, err := parseClaudeOAuthSystemPromptInjectionAPIKeyAccountIDs(raw)
	return err
}

func parseAnthropicCacheTTLInjectionAPIKeyAccountIDs(raw string) ([]int64, error) {
	return parsePositiveInt64JSONIDs(
		raw,
		"INVALID_ANTHROPIC_CACHE_TTL_INJECTION_API_KEY_ACCOUNT_IDS",
		"anthropic cache ttl injection api key account ids must be a JSON array",
	)
}

func ValidateAnthropicCacheTTLInjectionAPIKeyAccountIDs(raw string) error {
	_, err := parseAnthropicCacheTTLInjectionAPIKeyAccountIDs(raw)
	return err
}

func parseAnthropicMessageIDRewriteAPIKeyAccountIDs(raw string) ([]int64, error) {
	return parsePositiveInt64JSONIDs(
		raw,
		"INVALID_ANTHROPIC_MESSAGE_ID_REWRITE_API_KEY_ACCOUNT_IDS",
		"anthropic message id rewrite api key account ids must be a JSON array",
	)
}

func ValidateAnthropicMessageIDRewriteAPIKeyAccountIDs(raw string) error {
	_, err := parseAnthropicMessageIDRewriteAPIKeyAccountIDs(raw)
	return err
}

func parseAnthropicForceHTTP1APIKeyAccountIDs(raw string) ([]int64, error) {
	return parsePositiveInt64JSONIDs(
		raw,
		"INVALID_ANTHROPIC_FORCE_HTTP1_API_KEY_ACCOUNT_IDS",
		"anthropic force http1 api key account ids must be a JSON array",
	)
}

func ValidateAnthropicForceHTTP1APIKeyAccountIDs(raw string) error {
	_, err := parseAnthropicForceHTTP1APIKeyAccountIDs(raw)
	return err
}

func parseGatewayDebugCaptureAccountIDs(raw string) ([]int64, error) {
	return parsePositiveInt64JSONIDs(
		raw,
		"INVALID_GATEWAY_DEBUG_CAPTURE_ACCOUNT_IDS",
		"gateway debug capture account ids must be a JSON array",
	)
}

func parseGatewayDebugCaptureGroupIDs(raw string) ([]int64, error) {
	return parsePositiveInt64JSONIDs(
		raw,
		"INVALID_GATEWAY_DEBUG_CAPTURE_GROUP_IDS",
		"gateway debug capture group ids must be a JSON array",
	)
}

func NormalizeGatewayDebugCaptureAccountIDs(raw string) (string, error) {
	return normalizePositiveInt64JSONIDs(
		raw,
		"INVALID_GATEWAY_DEBUG_CAPTURE_ACCOUNT_IDS",
		"gateway debug capture account ids must be a JSON array",
	)
}

func NormalizeGatewayDebugCaptureGroupIDs(raw string) (string, error) {
	return normalizePositiveInt64JSONIDs(
		raw,
		"INVALID_GATEWAY_DEBUG_CAPTURE_GROUP_IDS",
		"gateway debug capture group ids must be a JSON array",
	)
}

func NormalizeGatewayDebugCapturePlatforms(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "[]", nil
	}
	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return "", infraerrors.BadRequest("INVALID_GATEWAY_DEBUG_CAPTURE_PLATFORMS", "gateway debug capture platforms must be a JSON array")
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		platform := strings.ToLower(strings.TrimSpace(value))
		switch platform {
		case PlatformAnthropic, PlatformOpenAI:
		case "":
			continue
		default:
			return "", infraerrors.BadRequest("INVALID_GATEWAY_DEBUG_CAPTURE_PLATFORMS", "gateway debug capture platforms must only include anthropic or openai")
		}
		if _, ok := seen[platform]; ok {
			continue
		}
		seen[platform] = struct{}{}
		out = append(out, platform)
	}
	if len(out) == 0 {
		return "[]", nil
	}
	blob, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("marshal gateway debug capture platforms: %w", err)
	}
	return string(blob), nil
}

func ValidateGatewayDebugCaptureAccountIDs(raw string) error {
	_, err := NormalizeGatewayDebugCaptureAccountIDs(raw)
	return err
}

func ValidateGatewayDebugCaptureGroupIDs(raw string) error {
	_, err := NormalizeGatewayDebugCaptureGroupIDs(raw)
	return err
}

func ValidateGatewayDebugCapturePlatforms(raw string) error {
	_, err := NormalizeGatewayDebugCapturePlatforms(raw)
	return err
}

func claudeSystemPromptInjectionMatchesAPIKeyAccount(raw string, account *Account) bool {
	if account == nil || account.Platform != PlatformAnthropic || account.Type != AccountTypeAPIKey {
		return false
	}
	ids, err := parseClaudeOAuthSystemPromptInjectionAPIKeyAccountIDs(raw)
	if err != nil || len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		if id == account.ID {
			return true
		}
	}
	return false
}

func anthropicCacheTTLInjectionMatchesAPIKeyAccount(raw string, account *Account) bool {
	if account == nil || account.Platform != PlatformAnthropic || account.Type != AccountTypeAPIKey {
		return false
	}
	ids, err := parseAnthropicCacheTTLInjectionAPIKeyAccountIDs(raw)
	if err != nil || len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		if id == account.ID {
			return true
		}
	}
	return false
}

func anthropicMessageIDRewriteMatchesAPIKeyAccount(raw string, account *Account) bool {
	if account == nil || account.Platform != PlatformAnthropic || account.Type != AccountTypeAPIKey {
		return false
	}
	ids, err := parseAnthropicMessageIDRewriteAPIKeyAccountIDs(raw)
	if err != nil || len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		if id == account.ID {
			return true
		}
	}
	return false
}

func anthropicForceHTTP1MatchesAPIKeyAccount(raw string, account *Account) bool {
	if account == nil || account.Platform != PlatformAnthropic || account.Type != AccountTypeAPIKey {
		return false
	}
	ids, err := parseAnthropicForceHTTP1APIKeyAccountIDs(raw)
	if err != nil || len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		if id == account.ID {
			return true
		}
	}
	return false
}

func (s *GatewayService) resolveAnthropicCacheTTLInjectionTarget(ctx context.Context, account *Account) (string, bool) {
	if account == nil || account.Platform != PlatformAnthropic || s == nil || s.settingService == nil {
		return "", false
	}
	enabled, target, apiKeyAccountIDs := s.settingService.GetAnthropicCacheTTLInjectionSettings(ctx)
	if !enabled {
		return "", false
	}
	if account.IsAnthropicOAuthOrSetupToken() || anthropicCacheTTLInjectionMatchesAPIKeyAccount(apiKeyAccountIDs, account) {
		return normalizeAnthropicCacheTTLInjectionTarget(target), true
	}
	return "", false
}

func shouldRewriteAnthropicMessageIDForAccount(ctx context.Context, settingService *SettingService, account *Account) bool {
	if account == nil || account.Platform != PlatformAnthropic || account.Type != AccountTypeAPIKey || settingService == nil {
		return false
	}
	enabled, mode, apiKeyAccountIDs := settingService.GetAnthropicMessageIDRewriteSettings(ctx)
	if !enabled {
		return false
	}
	if normalizeAnthropicMessageIDRewriteMode(mode) == anthropicMessageIDRewriteModeAll {
		return true
	}
	return anthropicMessageIDRewriteMatchesAPIKeyAccount(apiKeyAccountIDs, account)
}

func (s *GatewayService) shouldForceAnthropicHTTP1(ctx context.Context, account *Account) bool {
	if s == nil || s.settingService == nil || account == nil || account.Platform != PlatformAnthropic || account.Type != AccountTypeAPIKey {
		return false
	}
	enabled, mode, apiKeyAccountIDs := s.settingService.GetAnthropicForceHTTP1Settings(ctx)
	if !enabled {
		return false
	}
	if normalizeAnthropicForceHTTP1Mode(mode) == anthropicForceHTTP1ModeAll {
		return true
	}
	return anthropicForceHTTP1MatchesAPIKeyAccount(apiKeyAccountIDs, account)
}

func (s *GatewayService) applyAnthropicHTTP1Profile(ctx context.Context, req *http.Request, account *Account) *http.Request {
	if req == nil || !s.shouldForceAnthropicHTTP1(ctx, account) {
		return req
	}
	if account != nil && req.URL != nil {
		logger.LegacyPrintf("service.gateway", "[Anthropic Force HTTP/1.1] applied: account=%d name=%s host=%s path=%s",
			account.ID, account.Name, req.URL.Host, req.URL.Path)
	}
	return req.WithContext(WithHTTPUpstreamProfile(req.Context(), HTTPUpstreamProfileAnthropicHTTP1))
}

func rewriteAnthropicMessageIDInBody(body []byte) []byte {
	if !gjson.GetBytes(body, "id").Exists() {
		return body
	}
	if next, err := sjson.SetBytes(body, "id", anthropicid.GenerateMessageID()); err == nil {
		return next
	}
	return body
}

func rewriteAnthropicMessageIDInSSEData(data string) (string, bool) {
	if strings.TrimSpace(data) == "" || strings.TrimSpace(data) == "[DONE]" {
		return data, false
	}
	parsed := gjson.Parse(data)
	if parsed.Get("type").String() != "message_start" || !parsed.Get("message.id").Exists() {
		return data, false
	}
	next, err := sjson.Set(data, "message.id", anthropicid.GenerateMessageID())
	if err != nil {
		return data, false
	}
	return next, true
}

func (s *GatewayService) shouldApplyClaudeSystemPromptInjection(ctx context.Context, account *Account, isClaudeCode bool) bool {
	if account == nil || account.Platform != PlatformAnthropic || isClaudeCode {
		return false
	}
	if account.IsOAuth() {
		return true
	}
	enabled, _, _, apiKeyAccountIDs := s.claudeOAuthSystemPromptInjectionSettings(ctx)
	if !enabled {
		return false
	}
	return claudeSystemPromptInjectionMatchesAPIKeyAccount(apiKeyAccountIDs, account)
}

func bodyHasClaudeCodeBillingBlock(body []byte) bool {
	system := gjson.GetBytes(body, "system")
	if !system.IsArray() {
		return false
	}
	found := false
	system.ForEach(func(_, block gjson.Result) bool {
		if strings.Contains(block.Get("text").String(), "x-anthropic-billing-header:") {
			found = true
			return false
		}
		return true
	})
	return found
}

func rewriteAnthropicUsageInBody(body []byte, usage *ClaudeUsage) []byte {
	if usage == nil {
		return body
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(body, &root); err != nil {
		return body
	}
	usageRaw, ok := root["usage"]
	if !ok {
		return body
	}
	var usageMap map[string]json.RawMessage
	if err := json.Unmarshal(usageRaw, &usageMap); err != nil {
		return body
	}
	setInt := func(key string, val int) {
		b, _ := json.Marshal(val)
		usageMap[key] = b
	}
	setInt("input_tokens", usage.InputTokens)
	setInt("cache_read_input_tokens", usage.CacheReadInputTokens)
	setInt("cache_creation_input_tokens", usage.CacheCreationInputTokens)
	setInt("output_tokens", usage.OutputTokens)
	if _, exists := usageMap["cache_creation"]; exists || usage.CacheCreation5mTokens > 0 || usage.CacheCreation1hTokens > 0 || usage.CacheCreationInputTokens > 0 {
		var cacheCreation map[string]json.RawMessage
		if raw, exists := usageMap["cache_creation"]; exists {
			_ = json.Unmarshal(raw, &cacheCreation)
		}
		if cacheCreation == nil {
			cacheCreation = make(map[string]json.RawMessage, 2)
		}
		b5m, _ := json.Marshal(usage.CacheCreation5mTokens)
		b1h, _ := json.Marshal(usage.CacheCreation1hTokens)
		cacheCreation["ephemeral_5m_input_tokens"] = b5m
		cacheCreation["ephemeral_1h_input_tokens"] = b1h
		if newCacheCreation, err := json.Marshal(cacheCreation); err == nil {
			usageMap["cache_creation"] = newCacheCreation
		}
	}
	newUsage, err := json.Marshal(usageMap)
	if err != nil {
		return body
	}
	root["usage"] = newUsage
	out, err := json.Marshal(root)
	if err != nil {
		return body
	}
	return out
}

func rewriteAnthropicUsageInSSEData(data string, usage *ClaudeUsage) (string, bool) {
	if usage == nil || !strings.Contains(data, `"input_tokens"`) {
		return data, false
	}
	rewritten := rewriteAnthropicUsageInBody([]byte(data), usage)
	if len(rewritten) == 0 {
		return data, false
	}
	return string(rewritten), true
}

// rewriteAnthropicUsageInSSEDataNormalized 用跨事件累计的上游 usage 规整当前 SSE 事件中的 usage。
// 不能只看单个事件：message_delta 往往只带 input/output，单独规整会把总上下文算小，
// 且逐事件反序列化拿不到嵌套的 5m/1h 明细。返回改写后的数据和规整后的 usage。
func rewriteAnthropicUsageInSSEDataNormalized(data string, accumulated *ClaudeUsage, ratio float64) (string, *ClaudeUsage, bool) {
	if accumulated == nil || !strings.Contains(data, `"input_tokens"`) {
		return data, nil, false
	}
	normalized := *accumulated
	normalized.ClientUsage = nil
	normalizeAnthropicPassthroughUsage(&normalized, ratio)
	rewritten := rewriteAnthropicUsageInBodyNested([]byte(data), &normalized)
	if len(rewritten) == 0 {
		return data, nil, false
	}
	return string(rewritten), &normalized, true
}

func rewriteAnthropicUsageInBodyNested(body []byte, usage *ClaudeUsage) []byte {
	if usage == nil {
		return body
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(body, &root); err != nil {
		return body
	}
	if _, ok := root["usage"]; ok {
		return rewriteAnthropicUsageInBody(body, usage)
	}
	msgRaw, ok := root["message"]
	if !ok {
		return body
	}
	var msgMap map[string]json.RawMessage
	if err := json.Unmarshal(msgRaw, &msgMap); err != nil {
		return body
	}
	if _, ok := msgMap["usage"]; !ok {
		return body
	}
	root["message"] = rewriteAnthropicUsageInBody(msgRaw, usage)
	out, err := json.Marshal(root)
	if err != nil {
		return body
	}
	return out
}
