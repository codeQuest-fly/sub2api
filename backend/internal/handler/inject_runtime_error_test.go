package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestInjectRuntimeErrorPreservesGatewayTimeout(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, EndpointMessages, nil)
	c.Header("Content-Type", "text/event-stream")
	fail := &service.UpstreamFailoverError{StatusCode: 504, ClientStatusCode: 504,
		Reason: "native_tail_timeout", ClientMessage: "Upstream worker timed out",
		NextAccountAction: service.NextAccountStop, RequestScopedTransient: true}
	(&GatewayHandler{}).handleFailoverExhausted(c, fail, service.PlatformAnthropic, false)
	require.Equal(t, http.StatusGatewayTimeout, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	require.JSONEq(t, `{"type":"error","error":{"type":"upstream_error","message":"Upstream worker timed out"}}`, rec.Body.String())
}

func TestInjectRuntimeFailoverDoesNotRestorePrivateOpsMessage(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, EndpointMessages, nil)
	c.Set(service.OpsUpstreamErrorDetailKey, "private-detail")
	fail := &service.UpstreamFailoverError{StatusCode: 503, RedactUpstreamMessage: true,
		ResponseBody: []byte(`{"error":{"message":"private-message"}}`)}
	(&GatewayHandler{}).handleFailoverExhausted(c, fail, service.PlatformAnthropic, false)
	require.Equal(t, "Upstream request failed", c.GetString(service.OpsUpstreamErrorMessageKey))
	require.Empty(t, c.GetString(service.OpsUpstreamErrorDetailKey))
}

func TestInjectRuntimeStopsWithoutSwitchOrBackoff(t *testing.T) {
	for _, stream := range []bool{false, true} {
		failure := &service.UpstreamFailoverError{StatusCode: 503, ClientStatusCode: 503,
			Reason: "runtime_restart_required", ClientMessage: "Worker unavailable",
			NextAccountAction: service.NextAccountStop, RequestScopedTransient: true}
		state := NewFailoverState(10, true)
		mock := &mockTempUnscheduler{}
		action := state.HandleFailoverError(context.Background(), mock, 9, service.PlatformAnthropic, 5, failure)
		require.Equal(t, FailoverExhausted, action)
		require.Zero(t, state.SwitchCount)
		require.Empty(t, mock.calls)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, EndpointMessages, nil)
		if stream {
			c.Header("Content-Type", "text/event-stream")
			_, _ = c.Writer.WriteString(": ping\n\n")
		}
		h := &GatewayHandler{}
		h.handleFailoverExhausted(c, state.LastFailoverErr, service.PlatformAnthropic, stream)
		h.handleFailoverExhausted(c, state.LastFailoverErr, service.PlatformAnthropic, stream)
		require.True(t, service.IsResponseCommitted(c))
		require.Equal(t, 1, strings.Count(rec.Body.String(), "Worker unavailable"))
		if stream {
			require.Equal(t, 200, rec.Code)
			streamErr := c.MustGet(service.OpsStreamErrorKey).(service.OpsStreamError)
			require.True(t, streamErr.CountTowardsSLA)
			require.Equal(t, "runtime_restart_required", streamErr.Code)
			require.Equal(t, 1, strings.Count(rec.Body.String(), `"type":"error"`))
		} else {
			require.Equal(t, 503, rec.Code)
		}
		require.Contains(t, rec.Body.String(), "Worker unavailable")
	}
}
