package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

func newTestGatewayDebugCaptureService(t *testing.T, enabled bool, maxBodyBytes int64) *GatewayDebugCaptureService {
	t.Helper()
	if maxBodyBytes <= 0 {
		maxBodyBytes = gatewayDebugDefaultMaxBodyBytes
	}
	return &GatewayDebugCaptureService{
		enabledResolver: func(context.Context) bool { return enabled },
		baseDir:         t.TempDir(),
		maxBodyBytes:    maxBodyBytes,
		maxTotalBytes:   gatewayDebugDefaultMaxTotalBytes,
		retention:       gatewayDebugDefaultRetention,
		cleanupEvery:    gatewayDebugDefaultCleanupEvery,
		scopes:          make(map[gatewayDebugScopeKey]*GatewayDebugCaptureSession),
		stopCh:          make(chan struct{}),
	}
}

func gatewayDebugTestContext(id string) context.Context {
	ctx := context.WithValue(context.Background(), ctxkey.ClientRequestID, id)
	return context.WithValue(ctx, ctxkey.RequestID, "server-"+id)
}

func startGatewayDebugTestScope(t *testing.T, svc *GatewayDebugCaptureService, ctx context.Context, accountEnabled bool) *GatewayDebugCaptureSession {
	t.Helper()
	session, err := svc.Start(ctx, GatewayDebugCaptureStartInput{
		APIKey:   &APIKey{ID: 12, Name: "debug-key", UserID: 34},
		Account:  &Account{ID: 56, Name: "debug-account", Platform: PlatformAnthropic, Type: AccountTypeOAuth, Extra: map[string]any{"gateway_debug_enabled": accountEnabled}},
		Endpoint: "/v1/messages",
		Path:     "/v1/messages?client=value",
		Model:    "claude-test",
		Stream:   true,
	})
	require.NoError(t, err)
	return session
}

func TestGatewayDebugCaptureRequiresMasterAndAccountSwitch(t *testing.T) {
	ctx := gatewayDebugTestContext("policy")
	require.Nil(t, startGatewayDebugTestScope(t, newTestGatewayDebugCaptureService(t, false, 0), ctx, true))
	require.Nil(t, startGatewayDebugTestScope(t, newTestGatewayDebugCaptureService(t, true, 0), ctx, false))
	require.NotNil(t, startGatewayDebugTestScope(t, newTestGatewayDebugCaptureService(t, true, 0), ctx, true))
}

func TestGatewayDebugCaptureStoresFinalUpstreamRequestAndCompleteResponse(t *testing.T) {
	svc := newTestGatewayDebugCaptureService(t, true, 0)
	ctx := gatewayDebugTestContext("complete")
	session := startGatewayDebugTestScope(t, svc, ctx, true)
	require.NotNil(t, session)
	defer session.Close()

	requestBody := `{"model":"mapped-upstream-model","messages":[{"role":"user","content":"hello"}]}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://upstream.example/v1/messages?api_key=secret&mode=test", strings.NewReader(requestBody))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("X-Trace-ID", "trace-123")
	req.Header.Set("Content-Type", "application/json")
	attempt := svc.StartUpstreamAttempt(ctx, 56, req)
	require.NotNil(t, attempt)
	forwardedRequest, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.NoError(t, req.Body.Close())
	require.Equal(t, requestBody, string(forwardedRequest))

	responseBody := `{"id":"upstream-response","content":"ok"}`
	resp := &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": []string{"application/json"}, "Set-Cookie": []string{"session=secret"}},
		Body:          io.NopCloser(strings.NewReader(responseBody)),
		ContentLength: int64(len(responseBody)),
	}
	attempt.WrapResponse(resp)
	forwardedResponse, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, responseBody, string(forwardedResponse))

	items, err := svc.List(10, 56)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, gatewayDebugCaptureStateComplete, items[0].CaptureState)
	require.Equal(t, int64(1), items[0].Attempt)

	meta, err := svc.GetMeta(items[0].ID)
	require.NoError(t, err)
	require.True(t, meta.RequestComplete)
	require.True(t, meta.ResponseComplete)
	require.Equal(t, int64(len(requestBody)), meta.RequestCapturedBytes)
	require.Equal(t, int64(len(responseBody)), meta.ResponseCapturedBytes)
	require.Equal(t, "trace-123", meta.RequestHeaders["X-Trace-Id"])
	require.Contains(t, meta.RequestHeaders["Authorization"], "[redacted;")
	require.NotContains(t, meta.RequestHeaders["Authorization"], "secret-token")
	require.Contains(t, meta.ResponseHeaders["Set-Cookie"], "[redacted;")
	require.NotContains(t, meta.UpstreamURL, "secret")
	require.Contains(t, meta.UpstreamURL, "api_key=%5Bredacted%5D")

	requestPath, _, err := svc.BodyPath(meta.ID, "request")
	require.NoError(t, err)
	storedRequest, err := os.ReadFile(requestPath)
	require.NoError(t, err)
	require.Equal(t, requestBody, string(storedRequest))
	responsePath, _, err := svc.BodyPath(meta.ID, "response")
	require.NoError(t, err)
	storedResponse, err := os.ReadFile(responsePath)
	require.NoError(t, err)
	require.Equal(t, responseBody, string(storedResponse))
}

func TestGatewayDebugCaptureSSEAttemptsPartialAndTruncatedStates(t *testing.T) {
	t.Run("separate attempts preserve exact SSE bytes", func(t *testing.T) {
		svc := newTestGatewayDebugCaptureService(t, true, 0)
		ctx := gatewayDebugTestContext("sse-attempts")
		session := startGatewayDebugTestScope(t, svc, ctx, true)
		defer session.Close()

		for _, body := range []string{"data: {\"delta\":1}\n\n", "event: done\ndata: [DONE]\n\n"} {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://upstream.example/v1/messages", strings.NewReader(`{"stream":true}`))
			require.NoError(t, err)
			attempt := svc.StartUpstreamAttempt(ctx, 56, req)
			require.NotNil(t, attempt)
			_, err = io.Copy(io.Discard, req.Body)
			require.NoError(t, err)
			require.NoError(t, req.Body.Close())
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1}
			attempt.WrapResponse(resp)
			got, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.Equal(t, body, string(got))
			require.NoError(t, resp.Body.Close())
		}

		items, err := svc.List(10)
		require.NoError(t, err)
		require.Len(t, items, 2)
		require.ElementsMatch(t, []int64{1, 2}, []int64{items[0].Attempt, items[1].Attempt})
		for _, item := range items {
			require.Equal(t, gatewayDebugCaptureStateComplete, item.CaptureState)
		}
	})

	t.Run("early response close is partial", func(t *testing.T) {
		svc := newTestGatewayDebugCaptureService(t, true, 0)
		ctx := gatewayDebugTestContext("partial")
		session := startGatewayDebugTestScope(t, svc, ctx, true)
		defer session.Close()
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://upstream.example/v1/messages", strings.NewReader("request"))
		attempt := svc.StartUpstreamAttempt(ctx, 56, req)
		_, _ = io.Copy(io.Discard, req.Body)
		_ = req.Body.Close()
		resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("response-not-fully-read")), ContentLength: -1}
		attempt.WrapResponse(resp)
		buf := make([]byte, 4)
		_, err := resp.Body.Read(buf)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		items, err := svc.List(10)
		require.NoError(t, err)
		require.Len(t, items, 1)
		require.Equal(t, gatewayDebugCaptureStatePartial, items[0].CaptureState)
	})

	t.Run("body limit marks capture truncated without changing forwarded bytes", func(t *testing.T) {
		svc := newTestGatewayDebugCaptureService(t, true, 8)
		ctx := gatewayDebugTestContext("truncated")
		session := startGatewayDebugTestScope(t, svc, ctx, true)
		defer session.Close()
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://upstream.example/v1/messages", strings.NewReader("0123456789"))
		attempt := svc.StartUpstreamAttempt(ctx, 56, req)
		requestBytes, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.Equal(t, "0123456789", string(requestBytes))
		_ = req.Body.Close()
		resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("abcdefghij")), ContentLength: 10}
		attempt.WrapResponse(resp)
		responseBytes, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, "abcdefghij", string(responseBytes))
		_ = resp.Body.Close()
		items, err := svc.List(10)
		require.NoError(t, err)
		require.Len(t, items, 1)
		require.Equal(t, gatewayDebugCaptureStateTruncated, items[0].CaptureState)
		require.True(t, items[0].RequestTruncated)
		require.True(t, items[0].ResponseTruncated)
		require.Equal(t, int64(8), items[0].RequestCapturedBytes)
		require.Equal(t, int64(8), items[0].ResponseCapturedBytes)
	})
}

func TestGatewayDebugCaptureCleanupDeleteAndPathValidation(t *testing.T) {
	svc := newTestGatewayDebugCaptureService(t, true, 0)
	ctx := gatewayDebugTestContext("cleanup")
	session := startGatewayDebugTestScope(t, svc, ctx, true)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://upstream.example/v1/messages", nil)
	attempt := svc.StartUpstreamAttempt(ctx, 56, req)
	resp := &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Body: nil, ContentLength: 0}
	attempt.WrapResponse(resp)
	session.Close()
	items, err := svc.List(10)
	require.NoError(t, err)
	require.Len(t, items, 1)

	meta, err := svc.GetMeta(items[0].ID)
	require.NoError(t, err)
	meta.StartedAt = time.Now().Add(-2 * time.Hour)
	blob, err := json.Marshal(meta)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(svc.baseDir, meta.ID, gatewayDebugMetaFile), blob, 0o600))
	svc.retention = time.Hour
	require.NoError(t, svc.Cleanup())
	_, err = svc.GetMeta(meta.ID)
	require.ErrorIs(t, err, os.ErrNotExist)

	_, err = svc.captureDir("../escape")
	require.Error(t, err)
	require.Error(t, svc.Delete("../escape"))

	ctx2 := gatewayDebugTestContext("quota-delete")
	session2 := startGatewayDebugTestScope(t, svc, ctx2, true)
	req2, _ := http.NewRequestWithContext(ctx2, http.MethodPost, "https://upstream.example/v1/messages", nil)
	attempt2 := svc.StartUpstreamAttempt(ctx2, 56, req2)
	require.NotNil(t, attempt2)
	attempt2.WrapResponse(&http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header)})
	session2.Close()
	items, err = svc.List(10)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.NoError(t, svc.Delete(items[0].ID))
	_, err = svc.GetMeta(items[0].ID)
	require.ErrorIs(t, err, os.ErrNotExist)

	svc.maxTotalBytes = 1
	ctx3 := gatewayDebugTestContext("quota")
	session3 := startGatewayDebugTestScope(t, svc, ctx3, true)
	defer session3.Close()
	req3, _ := http.NewRequestWithContext(ctx3, http.MethodPost, "https://upstream.example/v1/messages", nil)
	first := svc.StartUpstreamAttempt(ctx3, 56, req3)
	require.NotNil(t, first)
	first.WrapResponse(&http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header)})
	req4, _ := http.NewRequestWithContext(ctx3, http.MethodPost, "https://upstream.example/v1/messages", nil)
	require.Nil(t, svc.StartUpstreamAttempt(ctx3, 56, req4))
}
