package service

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var ErrUpstreamFirstByteTimeout = errors.New("upstream first byte timeout")

// UpstreamFirstByteTimeoutError indicates that the upstream response body did
// not produce its first byte before the configured deadline.
type UpstreamFirstByteTimeoutError struct {
	Timeout time.Duration
}

func (e *UpstreamFirstByteTimeoutError) Error() string {
	return UpstreamFirstByteTimeoutMessage(e.Timeout)
}

func (e *UpstreamFirstByteTimeoutError) Unwrap() error {
	return ErrUpstreamFirstByteTimeout
}

func UpstreamFirstByteTimeoutMessage(timeout time.Duration) string {
	if timeout <= 0 {
		return "Upstream did not return the first response byte before the configured timeout"
	}
	return fmt.Sprintf("Upstream did not return the first response byte within %s", timeout)
}

func IsUpstreamFirstByteTimeout(err error) bool {
	return errors.Is(err, ErrUpstreamFirstByteTimeout)
}

type upstreamFirstByteTimeoutContextKey struct{}
type messagesFirstByteTimeoutSettingsContextKey struct{}

// MessagesFirstByteTimeoutSettings configures /v1/messages first-byte timeout
// separately for streaming and non-streaming requests.
type MessagesFirstByteTimeoutSettings struct {
	StreamEnabled    bool
	StreamTimeout    time.Duration
	NonStreamEnabled bool
	NonStreamTimeout time.Duration
}

func WithMessagesFirstByteTimeoutSettings(ctx context.Context, settings MessagesFirstByteTimeoutSettings) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, messagesFirstByteTimeoutSettingsContextKey{}, settings)
}

// ApplyMessagesFirstByteTimeout selects and attaches the configured timeout
// after the handler has parsed the request's stream flag.
func ApplyMessagesFirstByteTimeout(ctx context.Context, stream bool) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	settings, ok := ctx.Value(messagesFirstByteTimeoutSettingsContextKey{}).(MessagesFirstByteTimeoutSettings)
	if !ok {
		return ctx
	}
	if stream {
		if !settings.StreamEnabled {
			return ctx
		}
		return WithUpstreamFirstByteTimeout(ctx, settings.StreamTimeout)
	}
	if !settings.NonStreamEnabled {
		return ctx
	}
	return WithUpstreamFirstByteTimeout(ctx, settings.NonStreamTimeout)
}

// WithUpstreamFirstByteTimeout attaches a first-response-body-byte timeout to
// the next upstream HTTP request. A non-positive timeout leaves ctx unchanged.
func WithUpstreamFirstByteTimeout(ctx context.Context, timeout time.Duration) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		return ctx
	}
	return context.WithValue(ctx, upstreamFirstByteTimeoutContextKey{}, timeout)
}

func UpstreamFirstByteTimeoutFromContext(ctx context.Context) time.Duration {
	if ctx == nil {
		return 0
	}
	timeout, ok := ctx.Value(upstreamFirstByteTimeoutContextKey{}).(time.Duration)
	if !ok || timeout <= 0 {
		return 0
	}
	return timeout
}
