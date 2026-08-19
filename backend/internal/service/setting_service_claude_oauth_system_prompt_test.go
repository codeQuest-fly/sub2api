package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func resetGatewayForwardingSettingsCacheForTest(t *testing.T) {
	t.Helper()
	gatewayForwardingSF.Forget("gateway_forwarding")
	gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{})
	t.Cleanup(func() {
		gatewayForwardingSF.Forget("gateway_forwarding")
		gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{})
	})
}

func TestSettingService_GetClaudeOAuthSystemPromptInjectionSettings(t *testing.T) {
	t.Run("defaults to enabled with empty prompt", func(t *testing.T) {
		resetGatewayForwardingSettingsCacheForTest(t)
		svc := NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{}}, &config.Config{})

		enabled, prompt, blocks, apiKeyAccountIDs := svc.GetClaudeOAuthSystemPromptInjectionSettings(context.Background())

		require.True(t, enabled)
		require.Empty(t, prompt)
		require.Empty(t, blocks)
		require.Empty(t, apiKeyAccountIDs)
	})

	t.Run("uses configured switch prompt and blocks", func(t *testing.T) {
		resetGatewayForwardingSettingsCacheForTest(t)
		const customPrompt = "custom prompt\n\nkeep spacing"
		const customBlocks = `[{"type":"text","text":"custom block","cache_control":true}]`
		const apiKeyAccountIDs = `[101,202]`
		svc := NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{
			SettingKeyEnableClaudeOAuthSystemPromptInjection:           "false",
			SettingKeyClaudeOAuthSystemPrompt:                          customPrompt,
			SettingKeyClaudeOAuthSystemPromptBlocks:                    customBlocks,
			SettingKeyClaudeOAuthSystemPromptInjectionAPIKeyAccountIDs: apiKeyAccountIDs,
		}}, &config.Config{})

		enabled, prompt, blocks, gotAPIKeyAccountIDs := svc.GetClaudeOAuthSystemPromptInjectionSettings(context.Background())

		require.False(t, enabled)
		require.Equal(t, customPrompt, prompt)
		require.Equal(t, customBlocks, blocks)
		require.Equal(t, apiKeyAccountIDs, gotAPIKeyAccountIDs)
	})
}

func TestSettingService_GetMessagesFirstByteTimeoutSettings(t *testing.T) {
	t.Run("falls back to startup config when setting is absent", func(t *testing.T) {
		resetGatewayForwardingSettingsCacheForTest(t)
		svc := NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{}}, &config.Config{
			Gateway: config.GatewayConfig{MessagesFirstByteTimeout: 12},
		})

		streamEnabled, streamSeconds, nonStreamEnabled, nonStreamSeconds := svc.GetMessagesFirstByteTimeoutSettings(context.Background())
		require.True(t, streamEnabled)
		require.Equal(t, 12, streamSeconds)
		require.True(t, nonStreamEnabled)
		require.Equal(t, 12, nonStreamSeconds)
	})

	t.Run("stored setting overrides startup config", func(t *testing.T) {
		resetGatewayForwardingSettingsCacheForTest(t)
		svc := NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{
			SettingKeyMessagesFirstByteTimeout: "3",
		}}, &config.Config{
			Gateway: config.GatewayConfig{MessagesFirstByteTimeout: 12},
		})

		streamEnabled, streamSeconds, nonStreamEnabled, nonStreamSeconds := svc.GetMessagesFirstByteTimeoutSettings(context.Background())
		require.True(t, streamEnabled)
		require.Equal(t, 3, streamSeconds)
		require.True(t, nonStreamEnabled)
		require.Equal(t, 3, nonStreamSeconds)
	})

	t.Run("uses separate stored stream and non-stream settings", func(t *testing.T) {
		resetGatewayForwardingSettingsCacheForTest(t)
		svc := NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{
			SettingKeyMessagesFirstByteTimeout:                 "3",
			SettingKeyMessagesStreamFirstByteTimeoutEnabled:    "true",
			SettingKeyMessagesStreamFirstByteTimeoutSeconds:    "5",
			SettingKeyMessagesNonStreamFirstByteTimeoutEnabled: "false",
			SettingKeyMessagesNonStreamFirstByteTimeoutSeconds: "9",
		}}, &config.Config{})

		streamEnabled, streamSeconds, nonStreamEnabled, nonStreamSeconds := svc.GetMessagesFirstByteTimeoutSettings(context.Background())
		require.True(t, streamEnabled)
		require.Equal(t, 5, streamSeconds)
		require.False(t, nonStreamEnabled)
		require.Equal(t, 9, nonStreamSeconds)
	})

	t.Run("stored zero disables startup config timeout", func(t *testing.T) {
		resetGatewayForwardingSettingsCacheForTest(t)
		svc := NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{
			SettingKeyMessagesFirstByteTimeout: "0",
		}}, &config.Config{
			Gateway: config.GatewayConfig{MessagesFirstByteTimeout: 12},
		})

		streamEnabled, streamSeconds, nonStreamEnabled, nonStreamSeconds := svc.GetMessagesFirstByteTimeoutSettings(context.Background())
		require.False(t, streamEnabled)
		require.Zero(t, streamSeconds)
		require.False(t, nonStreamEnabled)
		require.Zero(t, nonStreamSeconds)
	})
}

func TestSettingService_GetAnthropicMessageIDRewriteSettings(t *testing.T) {
	t.Run("defaults to disabled selected with empty account list", func(t *testing.T) {
		resetGatewayForwardingSettingsCacheForTest(t)
		svc := NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{}}, &config.Config{})

		enabled, mode, apiKeyAccountIDs := svc.GetAnthropicMessageIDRewriteSettings(context.Background())

		require.False(t, enabled)
		require.Equal(t, anthropicMessageIDRewriteModeSelected, mode)
		require.Equal(t, "[]", apiKeyAccountIDs)
	})

	t.Run("uses configured switch mode and account ids", func(t *testing.T) {
		resetGatewayForwardingSettingsCacheForTest(t)
		svc := NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{
			SettingKeyEnableAnthropicMessageIDRewrite:           "true",
			SettingKeyAnthropicMessageIDRewriteMode:             anthropicMessageIDRewriteModeAll,
			SettingKeyAnthropicMessageIDRewriteAPIKeyAccountIDs: `[201,303]`,
		}}, &config.Config{})

		enabled, mode, apiKeyAccountIDs := svc.GetAnthropicMessageIDRewriteSettings(context.Background())

		require.True(t, enabled)
		require.Equal(t, anthropicMessageIDRewriteModeAll, mode)
		require.Equal(t, `[201,303]`, apiKeyAccountIDs)
	})
}

func TestSettingService_GetAnthropicForceHTTP1Settings(t *testing.T) {
	t.Run("defaults to disabled selected with empty account list", func(t *testing.T) {
		resetGatewayForwardingSettingsCacheForTest(t)
		svc := NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{}}, &config.Config{})

		enabled, mode, apiKeyAccountIDs := svc.GetAnthropicForceHTTP1Settings(context.Background())

		require.False(t, enabled)
		require.Equal(t, anthropicForceHTTP1ModeSelected, mode)
		require.Equal(t, "[]", apiKeyAccountIDs)
	})

	t.Run("uses configured switch mode and account ids", func(t *testing.T) {
		resetGatewayForwardingSettingsCacheForTest(t)
		svc := NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{
			SettingKeyEnableAnthropicForceHTTP1:           "true",
			SettingKeyAnthropicForceHTTP1Mode:             anthropicForceHTTP1ModeAll,
			SettingKeyAnthropicForceHTTP1APIKeyAccountIDs: `[201,303]`,
		}}, &config.Config{})

		enabled, mode, apiKeyAccountIDs := svc.GetAnthropicForceHTTP1Settings(context.Background())

		require.True(t, enabled)
		require.Equal(t, anthropicForceHTTP1ModeAll, mode)
		require.Equal(t, `[201,303]`, apiKeyAccountIDs)
	})
}
