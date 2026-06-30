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
				"Authorization": "Bearer nope"
			}
		}
	]`)
	require.Error(t, err)
	require.Contains(t, err.Error(), "protected")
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
