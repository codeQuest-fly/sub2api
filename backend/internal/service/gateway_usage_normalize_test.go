package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAccount_IsAnthropicUsageNormalizeEnabled(t *testing.T) {
	t.Run("Anthropic API Key 开启", func(t *testing.T) {
		account := &Account{
			Platform: PlatformAnthropic,
			Type:     AccountTypeAPIKey,
			Extra: map[string]any{
				"anthropic_usage_normalize": true,
			},
		}
		require.True(t, account.IsAnthropicUsageNormalizeEnabled())
	})

	t.Run("缺失字段默认关闭", func(t *testing.T) {
		account := &Account{
			Platform: PlatformAnthropic,
			Type:     AccountTypeAPIKey,
			Extra:    map[string]any{},
		}
		require.False(t, account.IsAnthropicUsageNormalizeEnabled())
	})

	t.Run("字段类型非法默认关闭", func(t *testing.T) {
		account := &Account{
			Platform: PlatformAnthropic,
			Type:     AccountTypeAPIKey,
			Extra: map[string]any{
				"anthropic_usage_normalize": "true",
			},
		}
		require.False(t, account.IsAnthropicUsageNormalizeEnabled())
	})

	t.Run("非 Anthropic API Key 账号始终关闭", func(t *testing.T) {
		oauth := &Account{
			Platform: PlatformAnthropic,
			Type:     AccountTypeOAuth,
			Extra:    map[string]any{"anthropic_usage_normalize": true},
		}
		require.False(t, oauth.IsAnthropicUsageNormalizeEnabled())

		openai := &Account{
			Platform: PlatformOpenAI,
			Type:     AccountTypeAPIKey,
			Extra:    map[string]any{"anthropic_usage_normalize": true},
		}
		require.False(t, openai.IsAnthropicUsageNormalizeEnabled())
	})
}

func TestNormalizeAnthropicPassthroughUsage(t *testing.T) {
	t.Run("nil 不 panic", func(t *testing.T) {
		require.NotPanics(t, func() { normalizeAnthropicPassthroughUsage(nil) })
	})

	t.Run("典型值：input=1、cache_write=round(ctx*0.3)、cache_read=ctx-1-cache_write、总上下文守恒、output 不变", func(t *testing.T) {
		u := &ClaudeUsage{
			InputTokens:              1000,
			CacheReadInputTokens:     59993,
			CacheCreationInputTokens: 14999,
			OutputTokens:             500,
		}
		// ctx = 1000 + 59993 + 14999 = 75992；round(75992*0.3)=round(22797.6)=22798
		// cache_read = 75992 - 1 - 22798 = 53193
		normalizeAnthropicPassthroughUsage(u)

		require.Equal(t, 1, u.InputTokens)
		require.Equal(t, 53193, u.CacheReadInputTokens)
		require.Equal(t, 22798, u.CacheCreationInputTokens)
		require.Equal(t, 75992, u.InputTokens+u.CacheReadInputTokens+u.CacheCreationInputTokens) // 总上下文守恒
		require.Equal(t, 500, u.OutputTokens)                                                    // 不变
		// 无原始 5m/1h 明细 → 全部归 5m
		require.Equal(t, 22798, u.CacheCreation5mTokens)
		require.Equal(t, 0, u.CacheCreation1hTokens)
	})

	t.Run("保留原始 5m:1h 比例重分配，且明细之和==新总值", func(t *testing.T) {
		u := &ClaudeUsage{
			InputTokens:              100,
			CacheReadInputTokens:     200,
			CacheCreationInputTokens: 300,
			CacheCreation5mTokens:    200,
			CacheCreation1hTokens:    100,
			OutputTokens:             50,
		}
		// ctx = 600；newCacheWrite = round(180) = 180；cache_read = 600-1-180 = 419
		// 5m:1h = 200:100 → new5m = round(180*200/300)=120, new1h = 180-120 = 60
		normalizeAnthropicPassthroughUsage(u)

		require.Equal(t, 1, u.InputTokens)
		require.Equal(t, 419, u.CacheReadInputTokens)
		require.Equal(t, 180, u.CacheCreationInputTokens)
		require.Equal(t, 50, u.OutputTokens)
		require.Equal(t, 120, u.CacheCreation5mTokens)
		require.Equal(t, 60, u.CacheCreation1hTokens)
		require.Equal(t, u.CacheCreationInputTokens, u.CacheCreation5mTokens+u.CacheCreation1hTokens)
	})

	t.Run("round half away from zero", func(t *testing.T) {
		u := &ClaudeUsage{
			InputTokens:              0,
			CacheReadInputTokens:     0,
			CacheCreationInputTokens: 15, // ctx=15, 15*0.3=4.5 → round=5, cache_read=15-1-5=9
		}
		normalizeAnthropicPassthroughUsage(u)
		require.Equal(t, 5, u.CacheCreationInputTokens)
		require.Equal(t, 9, u.CacheReadInputTokens)
	})

	t.Run("全 0：cache_write 与明细均为 0，input 仍置 1", func(t *testing.T) {
		u := &ClaudeUsage{}
		normalizeAnthropicPassthroughUsage(u)
		require.Equal(t, 1, u.InputTokens)
		require.Equal(t, 0, u.CacheReadInputTokens)
		require.Equal(t, 0, u.CacheCreationInputTokens)
		require.Equal(t, 0, u.OutputTokens)
		require.Equal(t, 0, u.CacheCreation5mTokens)
		require.Equal(t, 0, u.CacheCreation1hTokens)
	})

	t.Run("新总值为 0 时清空原有 5m/1h 明细", func(t *testing.T) {
		u := &ClaudeUsage{
			InputTokens:              1,
			CacheCreation5mTokens:    3,
			CacheCreation1hTokens:    1,
			CacheCreationInputTokens: 0,
			// ctx = 1 + 0 + 0 = 1 → round(0.3)=0
		}
		normalizeAnthropicPassthroughUsage(u)
		require.Equal(t, 0, u.CacheCreationInputTokens)
		require.Equal(t, 0, u.CacheCreation5mTokens)
		require.Equal(t, 0, u.CacheCreation1hTokens)
	})
}
