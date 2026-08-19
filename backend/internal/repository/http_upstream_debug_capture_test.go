package repository

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type debugCaptureSettingRepo struct {
	values map[string]string
}

func (r *debugCaptureSettingRepo) Get(_ context.Context, key string) (*service.Setting, error) {
	return &service.Setting{Key: key, Value: r.values[key]}, nil
}
func (r *debugCaptureSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	return r.values[key], nil
}
func (r *debugCaptureSettingRepo) Set(_ context.Context, key, value string) error {
	r.values[key] = value
	return nil
}
func (r *debugCaptureSettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, key := range keys {
		if value, ok := r.values[key]; ok {
			out[key] = value
		}
	}
	return out, nil
}
func (r *debugCaptureSettingRepo) SetMultiple(_ context.Context, values map[string]string) error {
	for key, value := range values {
		r.values[key] = value
	}
	return nil
}
func (r *debugCaptureSettingRepo) GetAll(_ context.Context) (map[string]string, error) {
	return r.values, nil
}
func (r *debugCaptureSettingRepo) Delete(_ context.Context, key string) error {
	delete(r.values, key)
	return nil
}

func TestHTTPUpstreamDebugCaptureUsesFinalRequestAndDecompressedResponse(t *testing.T) {
	responseBody := `{"result":"decompressed"}`
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.JSONEq(t, `{"model":"mapped-model"}`, string(body))
		require.Equal(t, "final-header", r.Header.Get("X-Final-Header"))
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Type", "application/json")
		writer := gzip.NewWriter(w)
		_, _ = writer.Write([]byte(responseBody))
		require.NoError(t, writer.Close())
	}))
	defer upstreamServer.Close()

	cfg := &config.Config{}
	cfg.Gateway.DebugCapture.BaseDir = t.TempDir()
	settingService := service.NewSettingService(&debugCaptureSettingRepo{values: map[string]string{
		service.SettingKeyGatewayDebugCaptureEnabled: "true",
	}}, cfg)
	captureService := service.NewGatewayDebugCaptureService(settingService, cfg)
	defer captureService.Close()
	ctx := context.WithValue(context.Background(), ctxkey.ClientRequestID, "transport-debug-capture")
	scope, err := captureService.Start(ctx, service.GatewayDebugCaptureStartInput{
		APIKey:   &service.APIKey{ID: 1, Name: "key", UserID: 2},
		Account:  &service.Account{ID: 3, Name: "account", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Extra: map[string]any{"gateway_debug_enabled": true}},
		Endpoint: "/v1/responses",
		Model:    "mapped-model",
	})
	require.NoError(t, err)
	require.NotNil(t, scope)
	defer scope.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamServer.URL+"/v1/responses?key=secret", strings.NewReader(`{"model":"mapped-model"}`))
	require.NoError(t, err)
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("Authorization", "Bearer upstream-secret")
	req.Header.Set("X-Final-Header", "final-header")
	upstream := newHTTPUpstream(cfg, captureService)
	resp, err := upstream.Do(req, "", 3, 1)
	require.NoError(t, err)
	got, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, responseBody, string(got))

	items, err := captureService.List(10)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "complete", items[0].CaptureState)
	meta, err := captureService.GetMeta(items[0].ID)
	require.NoError(t, err)
	require.Equal(t, "final-header", meta.RequestHeaders["X-Final-Header"])
	require.NotContains(t, meta.RequestHeaders["Authorization"], "upstream-secret")
	path, _, err := captureService.BodyPath(meta.ID, "response")
	require.NoError(t, err)
	captured, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, responseBody, string(captured))
}
