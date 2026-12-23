package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDumpFailedGatewayRequestWritesCompleteBodies(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(errorRequestDumpDirEnv, dir)
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	req = req.WithContext(context.WithValue(req.Context(), ctxkey.RequestID, "req-dump-fixture"))
	req = req.WithContext(context.WithValue(req.Context(), ctxkey.ClientRequestID, "client-dump-fixture"))
	req.Header.Set("Anthropic-Beta", "per-turn-control-2026-07-01")
	c.Request = req

	original := []byte(`{"model":"claude-opus-5-6","messages":[{"role":"user","content":"hello"},{"role":"system","content":[],"output_config":{"effort":"low"}}]}`)
	upstream := []byte(`{"model":"claude-opus-5-6","messages":[{"role":"user","content":"hello"}]}`)
	parsed := &ParsedRequest{Model: "claude-opus-5-6", Stream: true}
	account := &Account{ID: 468, Name: "inject-fixture", Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
	failure := &UpstreamFailoverError{StatusCode: http.StatusBadRequest, Reason: GatewayFailureReason("native_tail_timeout")}

	dumpFailedGatewayRequest(c, account, parsed, original, upstream, "http://inject-468-egress:8890/v1/messages?beta=true", "claude-code-20250219,per-turn-control-2026-07-01", failure)

	requestDir := filepath.Join(dir, "req-dump-fixture")
	clientBody, err := os.ReadFile(filepath.Join(requestDir, "client.body"))
	require.NoError(t, err)
	require.Equal(t, original, clientBody)
	upstreamBody, err := os.ReadFile(filepath.Join(requestDir, "upstream.body"))
	require.NoError(t, err)
	require.Equal(t, upstream, upstreamBody)
	metaData, err := os.ReadFile(filepath.Join(requestDir, "meta.json"))
	require.NoError(t, err)
	var meta failedRequestDumpMeta
	require.NoError(t, json.Unmarshal(metaData, &meta))
	require.Equal(t, "req-dump-fixture", meta.RequestID)
	require.Equal(t, "client-dump-fixture", meta.ClientRequestID)
	require.Equal(t, int64(468), meta.AccountID)
	require.Equal(t, "claude-opus-5-6", meta.Model)
	require.Equal(t, http.StatusBadRequest, meta.UpstreamStatus)
	require.Equal(t, "per-turn-control-2026-07-01", meta.ClientAnthropicBeta)
	require.Equal(t, "claude-code-20250219,per-turn-control-2026-07-01", meta.UpstreamAnthropicBeta)
	require.Equal(t, len(original), meta.ClientBodyBytes)
	require.Equal(t, len(upstream), meta.UpstreamBodyBytes)
	require.Equal(t, "client.body", meta.ClientBodyFile)
	require.Equal(t, "upstream.body", meta.UpstreamBodyFile)
	info, err := os.Stat(filepath.Join(requestDir, "client.body"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestForwardDumpsFailedRequestOnUpstreamError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(errorRequestDumpDirEnv, dir)
	payload := `{"type":"error","error":{"type":"runtime_restart_required","message":"private"}}`
	_, _, upstream, result, err := runtimeFailureWithWriter(t, false, http.StatusServiceUnavailable, payload, func(c *gin.Context) {
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ctxkey.RequestID, "req-forward-dump"))
	})
	require.Error(t, err)
	require.Nil(t, result)
	require.Equal(t, 1, upstream.callCount)
	requestDir := filepath.Join(dir, "req-forward-dump")
	clientBody, readErr := os.ReadFile(filepath.Join(requestDir, "client.body"))
	require.NoError(t, readErr)
	require.Contains(t, string(clientBody), `"model":"claude-sonnet-5"`)
	upstreamBody, readErr := os.ReadFile(filepath.Join(requestDir, "upstream.body"))
	require.NoError(t, readErr)
	require.Contains(t, string(upstreamBody), `"model":"claude-sonnet-5"`)
}
