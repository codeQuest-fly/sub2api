package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccountHandlerUpdateDebugCapture(t *testing.T) {
	gin.SetMode(gin.TestMode)
	adminSvc := newStubAdminService()
	handler := NewAccountHandler(adminSvc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.PATCH("/accounts/:id/debug-capture", handler.UpdateDebugCapture)

	req := httptest.NewRequest(http.MethodPatch, "/accounts/3/debug-capture", strings.NewReader(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)

	require.Equal(t, http.StatusOK, recorder.Code)
	var payload struct {
		Code int `json:"code"`
		Data struct {
			ID                  int64          `json:"id"`
			DebugCaptureEnabled bool           `json:"debug_capture_enabled"`
			Extra               map[string]any `json:"extra"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &payload))
	require.Zero(t, payload.Code)
	require.Equal(t, int64(3), payload.Data.ID)
	require.True(t, payload.Data.DebugCaptureEnabled)
	require.Equal(t, true, payload.Data.Extra["gateway_debug_enabled"])
}

func TestAccountHandlerUpdateDebugCaptureRequiresEnabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := NewAccountHandler(newStubAdminService(), nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.PATCH("/accounts/:id/debug-capture", handler.UpdateDebugCapture)
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/accounts/3/debug-capture", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, req)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
}
