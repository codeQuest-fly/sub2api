package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOAuthAccountHeaderRulesValidateRejectsProtectedHeaders(t *testing.T) {
	err := ValidateOAuthAccountHeaderRulesConfig(`[
		{
			"enabled": true,
			"headers": {
				"Host": "api.example.com"
			}
		}
	]`)
	require.Error(t, err)
	require.Contains(t, err.Error(), "protected")
}

func TestOAuthAccountHeaderRulesValidateAllowsAuthHeaders(t *testing.T) {
	err := ValidateOAuthAccountHeaderRulesConfig(`[
		{
			"enabled": true,
			"platforms": ["anthropic"],
			"account_types": ["apikey"],
			"headers": {
				"authorization": "Bearer upstream-token",
				"x-api-key": ""
			}
		}
	]`)
	require.NoError(t, err)
}

func TestApplyOAuthAccountHeaderRulesToHeaderMatchesAndOverrides(t *testing.T) {
	raw := `[
		{
			"enabled": true,
			"platforms": ["openai"],
			"headers": {
				"X-Shared": "first",
				"X-Delete-Me": "set"
			}
		},
		{
			"enabled": true,
			"account_name_contains": "prod",
			"headers": {
				"X-Shared": "second",
				"X-Delete-Me": ""
			}
		}
	]`

	storeOAuthAccountHeaderRulesCacheForTest(t, raw)

	headers := http.Header{}
	headers.Set("X-Shared", "original")
	headers.Set("X-Delete-Me", "original")

	applyOAuthAccountHeaderRulesToHeader(
		context.Background(),
		&SettingService{},
		&Account{
			ID:       42,
			Name:     "prod-openai",
			Platform: PlatformOpenAI,
			Type:     AccountTypeOAuth,
		},
		headers,
	)

	require.Equal(t, "second", headers.Get("X-Shared"))
	require.Empty(t, headers.Get("X-Delete-Me"))
}

func TestApplyOAuthAccountHeaderRulesToHeaderSkipsNonOAuthAccounts(t *testing.T) {
	raw := `[
		{
			"enabled": true,
			"headers": {
				"X-Shared": "changed"
			}
		}
	]`

	storeOAuthAccountHeaderRulesCacheForTest(t, raw)

	headers := http.Header{}
	headers.Set("X-Shared", "original")

	applyOAuthAccountHeaderRulesToHeader(
		context.Background(),
		&SettingService{},
		&Account{
			ID:       43,
			Name:     "plain-key",
			Platform: PlatformOpenAI,
			Type:     AccountTypeAPIKey,
		},
		headers,
	)

	require.Equal(t, "original", headers.Get("X-Shared"))
}

func TestApplyOAuthAccountHeaderRulesToHeaderAnthropicAPIKeyRequiresExplicitType(t *testing.T) {
	raw := `[
		{
			"enabled": true,
			"platforms": ["anthropic"],
			"headers": {
				"User-Agent": "legacy-rule"
			}
		},
		{
			"enabled": true,
			"platforms": ["anthropic"],
			"account_types": ["apikey"],
			"headers": {
				"User-Agent": "claude-console-rule"
			}
		}
	]`

	storeOAuthAccountHeaderRulesCacheForTest(t, raw)

	headers := http.Header{}
	headers.Set("User-Agent", "client")

	applyOAuthAccountHeaderRulesToHeader(
		context.Background(),
		&SettingService{},
		&Account{
			ID:       44,
			Name:     "claude-console",
			Platform: PlatformAnthropic,
			Type:     AccountTypeAPIKey,
		},
		headers,
	)

	require.Equal(t, "claude-console-rule", headers.Get("User-Agent"))
}

func TestApplyOAuthAccountHeaderRulesToHeaderSkipsAnthropicAPIKeyWithoutExplicitType(t *testing.T) {
	raw := `[
		{
			"enabled": true,
			"platforms": ["anthropic"],
			"headers": {
				"User-Agent": "legacy-rule"
			}
		}
	]`

	storeOAuthAccountHeaderRulesCacheForTest(t, raw)

	headers := http.Header{}
	headers.Set("User-Agent", "client")

	applyOAuthAccountHeaderRulesToHeader(
		context.Background(),
		&SettingService{},
		&Account{
			ID:       45,
			Name:     "claude-console",
			Platform: PlatformAnthropic,
			Type:     AccountTypeAPIKey,
		},
		headers,
	)

	require.Equal(t, "client", headers.Get("User-Agent"))
}

func TestApplyOAuthAccountHeaderRulesToHeaderCanOverrideAuthHeaders(t *testing.T) {
	raw := `[
		{
			"enabled": true,
			"platforms": ["anthropic"],
			"account_types": ["apikey"],
			"headers": {
				"authorization": "Bearer copilot-token",
				"x-api-key": ""
			}
		}
	]`

	storeOAuthAccountHeaderRulesCacheForTest(t, raw)

	headers := http.Header{}
	setHeaderRaw(headers, "x-api-key", "default-upstream-key")

	applyOAuthAccountHeaderRulesToHeader(
		context.Background(),
		&SettingService{},
		&Account{
			ID:       46,
			Name:     "copilot-max",
			Platform: PlatformAnthropic,
			Type:     AccountTypeAPIKey,
		},
		headers,
	)

	require.Equal(t, "Bearer copilot-token", getHeaderRaw(headers, "authorization"))
	require.Empty(t, getHeaderRaw(headers, "x-api-key"))
}

func storeOAuthAccountHeaderRulesCacheForTest(t *testing.T, raw string) {
	t.Helper()
	gatewayForwardingSF.Forget("gateway_forwarding")
	gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{
		oauthAccountHeaderRules: raw,
		expiresAt:               time.Now().Add(time.Minute).UnixNano(),
	})
	t.Cleanup(func() {
		gatewayForwardingSF.Forget("gateway_forwarding")
		gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{})
	})
}
