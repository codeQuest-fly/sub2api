package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func runtimeFailureFixture(t *testing.T, passthrough bool, status int, payload string) (*gin.Context, *httptest.ResponseRecorder, *queuedHTTPUpstreamStub, *ForwardResult, error) {
	t.Helper()
	return runtimeFailureWithWriter(t, passthrough, status, payload, nil)
}

func runtimeFailureWithWriter(t *testing.T, passthrough bool, status int, payload string, prepare func(*gin.Context)) (*gin.Context, *httptest.ResponseRecorder, *queuedHTTPUpstreamStub, *ForwardResult, error) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	body := []byte(`{"model":"claude-sonnet-5","stream":true,"max_tokens":8,"messages":[{"role":"user","content":"fixture"}]}`)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	parsed, err := ParseGatewayRequest(NewRequestBodyRef(body), PlatformAnthropic)
	require.NoError(t, err)
	ct := "application/json"
	if status == 200 {
		ct = "text/event-stream"
	}
	upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{{StatusCode: status,
		Header: http.Header{"Content-Type": {ct}}, Body: io.NopCloser(strings.NewReader(payload))}}}
	cfg := &config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize, LogUpstreamErrorBody: true}}
	svc := &GatewayService{cfg: cfg, httpUpstream: upstream, responseHeaderFilter: compileResponseHeaderFilter(cfg),
		rateLimitService: &RateLimitService{}, deferredService: &DeferredService{}, tlsFPProfileService: &TLSFingerprintProfileService{}}
	account := &Account{ID: 99, Name: "private-name", Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
		Status: StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: map[string]any{"api_key": "synthetic", "base_url": "http://inject-99-egress:8890", "pool_mode": true,
			"custom_error_codes_enabled": true, "custom_error_codes": []any{float64(429)}},
		Extra: map[string]any{"inject": map[string]any{"id": "fixture"}, "anthropic_passthrough": passthrough}}
	if prepare != nil {
		prepare(c)
	}
	result, err := svc.Forward(context.Background(), c, account, parsed)
	return c, rec, upstream, result, err
}

func TestInjectRuntimeErrorStopsBeforeRetryAndFailover(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, tc := range []struct {
			status int
			field  string
			code   string
		}{
			{503, "type", "runtime_restart_required"},
			{504, "type", "native_tail_timeout"},
			{504, "code", "runtime_abort_stalled"},
		} {
			t.Run(fmt.Sprintf("%s/passthrough=%t", tc.code, passthrough), func(t *testing.T) {
				payload := fmt.Sprintf(`{"type":"error","error":{"%s":"%s","message":"private-error pool_warming"}}`, tc.field, tc.code)
				c, rec, upstream, result, err := runtimeFailureFixture(t, passthrough, tc.status, payload)
				require.Equal(t, 1, upstream.callCount)
				require.Nil(t, result)
				require.Empty(t, rec.Body.String())
				var fail *UpstreamFailoverError
				require.ErrorAs(t, err, &fail)
				require.Equal(t, tc.status, fail.StatusCode)
				require.Equal(t, GatewayFailureReason(tc.code), fail.Reason)
				require.False(t, fail.ShouldRetryNextAccount())
				require.False(t, fail.RetryableOnSameAccount)
				require.True(t, fail.RequestScopedTransient)
				events := c.MustGet(OpsUpstreamErrorsKey).([]*OpsUpstreamErrorEvent)
				require.Len(t, events, 1)
				require.Equal(t, tc.code, events[0].Reason)
				require.Equal(t, tc.status, events[0].UpstreamStatusCode)
				dump, err := json.Marshal(events)
				require.NoError(t, err)
				require.NotContains(t, string(dump), "private-")
				require.NotContains(t, string(fail.ResponseBody), "private-")
			})
		}
	}
}

func TestInjectRuntimeErrorIsStructuredAndScoped(t *testing.T) {
	account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Extra: map[string]any{"inject": map[string]any{}}}
	for _, tc := range []struct {
		status int
		body   string
	}{
		{503, `{"error":{"type":"pool_warming","message":"runtime_restart_required"}}`},
		{503, `{"error":{"type":"oauth_token_expired"}}`},
		{503, `{"error":{"type":"native_tail_timeout"}}`},
		{503, `{"error":{"type":"runtime_restart_required"}`},
		{503, `{"error":{"type":"pool_warming","code":"runtime_restart_required"}}`},
		{200, `{"type":"message_delta","error":{"type":"native_tail_timeout"}}`},
		{429, `{"error":{"code":"pool_token_rate_limited"}}`},
		{529, `{"error":{"type":"overloaded_error"}}`},
	} {
		require.Nil(t, classifyInjectRuntimeError(account, tc.status, []byte(tc.body)))
	}
	require.Nil(t, classifyInjectRuntimeError(&Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey},
		503, []byte(`{"error":{"type":"runtime_restart_required"}}`)))
}

func TestInjectRuntimeFirstFrameAndPing(t *testing.T) {
	const failure = "event: error\r\ndata: {\"type\":\"error\",\r\ndata: \"error\":{\"code\":\"runtime_abort_stalled\",\"message\":\"private-detail\"}}"
	for _, passthrough := range []bool{false, true} {
		for _, ping := range []bool{false, true} {
			t.Run(fmt.Sprintf("passthrough=%t/ping=%t", passthrough, ping), func(t *testing.T) {
				c, rec, upstream, result, err := runtimeFailureWithWriter(t, passthrough, 200, failure, func(c *gin.Context) {
					if ping {
						c.Header("Content-Type", "text/event-stream")
						_, _ = c.Writer.WriteString(": ping\n\n")
						c.Writer.Flush()
					}
				})
				require.Error(t, err)
				require.Nil(t, result)
				require.Equal(t, 1, upstream.callCount)
				require.NotContains(t, rec.Body.String(), "private-")
				require.Len(t, c.MustGet(OpsUpstreamErrorsKey).([]*OpsUpstreamErrorEvent), 1)
				var fail *UpstreamFailoverError
				if ping {
					require.NotErrorAs(t, err, &fail)
					require.True(t, IsResponseCommitted(c))
					require.Equal(t, 1, strings.Count(rec.Body.String(), "event: error"))
					failure := c.MustGet(OpsStreamErrorKey).(OpsStreamError)
					require.True(t, failure.CountTowardsSLA)
					require.Equal(t, 504, failure.IntendedStatus)
				} else {
					require.ErrorAs(t, err, &fail)
					require.True(t, fail.IsInjectRuntimeFailure())
					require.Equal(t, 504, fail.StatusCode)
					require.False(t, c.Writer.Written())
				}
			})
		}
	}
}

type injectDisconnectedWriter struct {
	gin.ResponseWriter
	writes int
}

func (w *injectDisconnectedWriter) Write([]byte) (int, error) {
	w.writes++
	return 0, io.ErrClosedPipe
}

func (w *injectDisconnectedWriter) WriteString(string) (int, error) {
	return w.Write(nil)
}

func TestInjectRuntimeDisconnectDrainsUsageWithoutRetry(t *testing.T) {
	const payload = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":23}}}\n\n" +
		"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"native_tail_timeout\"}}\n\n"
	for _, passthrough := range []bool{false, true} {
		w := &injectDisconnectedWriter{}
		c, rec, upstream, result, err := runtimeFailureWithWriter(t, passthrough, 200, payload, func(c *gin.Context) {
			w.ResponseWriter = c.Writer
			c.Writer = w
		})
		require.Error(t, err)
		require.NotNil(t, result)
		require.EqualValues(t, 23, result.Usage.InputTokens)
		require.True(t, result.ClientDisconnect)
		require.True(t, IsResponseCommitted(c))
		require.Empty(t, rec.Body.String())
		require.Equal(t, 1, upstream.callCount)
		require.Equal(t, 1, w.writes)
	}
}

func TestInjectRuntimeDebugStatsOnly(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/private-url?key=private-token", nil)
	req.Header.Set("User-Agent", "private-device")
	req.Header.Set("Cookie", "private-cookie")
	body := []byte(`{"system":"private-prompt","metadata":{"user_id":"private-identifier"}}`)
	line := buildClaudeMimicDebugLine(req, body, &Account{ID: 9, Name: "private-name"}, "private-token", true)
	require.NotContains(t, line, "private-")
	require.Contains(t, line, "account=9")
	require.Equal(t, "[present]", shortSessionHash("abc"))
	require.Equal(t, "[present]", shortSessionHash("private-session"))
	svc := &GatewayService{}
	path := filepath.Join(t.TempDir(), "gateway.log")
	svc.initDebugGatewayBodyFile(path)
	f := svc.debugGatewayBodyFile.Load()
	require.NotNil(t, f)
	svc.debugLogGatewaySnapshot("CLIENT_ORIGINAL", len(req.Header), len(body), true)
	require.NoError(t, f.Close())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(data), fmt.Sprintf("CLIENT_ORIGINAL header_count=2 body_bytes=%d stream=true", len(body)))
	require.NotContains(t, string(data), "private-")
}

func TestInjectRuntimeOpsRedactsIntermediateAttempts(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	account := &Account{ID: 9, Extra: map[string]any{"inject": map[string]any{}}}
	ev := OpsUpstreamErrorEvent{AccountID: 9, AccountName: "private-name", Kind: "retry", UpstreamStatusCode: 503,
		UpstreamRequestID: "private-id", UpstreamURL: "http://private-url", Message: "private-message",
		Detail: "private-detail", UpstreamResponseBody: "private-body"}
	appendGatewayUpstreamError(c, account, ev)
	appendGatewayUpstreamError(c, &Account{}, ev)
	events := c.MustGet(OpsUpstreamErrorsKey).([]*OpsUpstreamErrorEvent)
	require.Len(t, events, 2)
	data, err := json.Marshal(events[0])
	require.NoError(t, err)
	require.NotContains(t, string(data), "private-")
	require.Equal(t, 503, events[0].UpstreamStatusCode)
	require.Equal(t, "private-detail", events[1].Detail)
	require.NotContains(t, gatewayTransportMessage(account, fmt.Errorf("https://private-host/secret")), "private-")
}

func TestInjectRuntimeUnrecognizedBodyRemainsReadable(t *testing.T) {
	account := &Account{Extra: map[string]any{"inject": map[string]any{}}}
	for _, payload := range []string{`{"error":{"type":"pool_warming"}}`, strings.Repeat("x", int(gatewayUpstreamErrorBodyReadLimit)+100)} {
		resp := &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(payload))}
		require.Nil(t, checkInjectRuntimeResponse(nil, account, resp))
		got, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, payload, string(got))
	}
}

func TestInjectRuntimeStreamErrorPreservesPartialUsageOnce(t *testing.T) {
	const start = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":17}}}\n\n"
	const failure = "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"native_tail_timeout\",\"message\":\"private-detail\"}}\n\n"
	for _, passthrough := range []bool{false, true} {
		t.Run(fmt.Sprintf("passthrough=%t", passthrough), func(t *testing.T) {
			c, rec, upstream, result, err := runtimeFailureFixture(t, passthrough, 200, start+failure)
			require.Error(t, err)
			require.Equal(t, 1, upstream.callCount)
			require.NotNil(t, result)
			require.EqualValues(t, 17, result.Usage.InputTokens)
			require.True(t, IsResponseCommitted(c))
			require.Equal(t, 1, strings.Count(rec.Body.String(), "event: error"))
			require.NotContains(t, rec.Body.String(), "private-detail")
			require.NotContains(t, rec.Body.String(), "message_stop")
			events := c.MustGet(OpsUpstreamErrorsKey).([]*OpsUpstreamErrorEvent)
			require.Len(t, events, 1)
			require.Equal(t, 504, events[0].UpstreamStatusCode)
			require.Equal(t, "native_tail_timeout", events[0].Reason)
		})
	}
}
