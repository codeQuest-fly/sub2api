package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestUpstreamFirstByteTimeoutContext(t *testing.T) {
	base := context.Background()
	require.Zero(t, UpstreamFirstByteTimeoutFromContext(base))

	ctx := WithUpstreamFirstByteTimeout(base, 3*time.Second)
	require.Equal(t, 3*time.Second, UpstreamFirstByteTimeoutFromContext(ctx))
	require.Zero(t, UpstreamFirstByteTimeoutFromContext(WithUpstreamFirstByteTimeout(base, 0)))
}

func TestApplyMessagesFirstByteTimeoutSelectsByStreamMode(t *testing.T) {
	base := WithMessagesFirstByteTimeoutSettings(context.Background(), MessagesFirstByteTimeoutSettings{
		StreamEnabled:    true,
		StreamTimeout:    2 * time.Second,
		NonStreamEnabled: true,
		NonStreamTimeout: 5 * time.Second,
	})

	require.Equal(t, 2*time.Second, UpstreamFirstByteTimeoutFromContext(ApplyMessagesFirstByteTimeout(base, true)))
	require.Equal(t, 5*time.Second, UpstreamFirstByteTimeoutFromContext(ApplyMessagesFirstByteTimeout(base, false)))
}

func TestApplyMessagesFirstByteTimeoutLeavesDisabledModeUnset(t *testing.T) {
	base := WithMessagesFirstByteTimeoutSettings(context.Background(), MessagesFirstByteTimeoutSettings{
		StreamEnabled:    false,
		StreamTimeout:    2 * time.Second,
		NonStreamEnabled: true,
		NonStreamTimeout: 5 * time.Second,
	})

	require.Zero(t, UpstreamFirstByteTimeoutFromContext(ApplyMessagesFirstByteTimeout(base, true)))
	require.Equal(t, 5*time.Second, UpstreamFirstByteTimeoutFromContext(ApplyMessagesFirstByteTimeout(base, false)))
}

func TestUpstreamFirstByteTimeoutErrorDetection(t *testing.T) {
	err := fmt.Errorf("read upstream: %w", &UpstreamFirstByteTimeoutError{Timeout: 2 * time.Second})
	require.True(t, IsUpstreamFirstByteTimeout(err))
	require.Contains(t, err.Error(), "within 2s")
}
