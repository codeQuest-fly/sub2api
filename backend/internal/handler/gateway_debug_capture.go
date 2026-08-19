package handler

import (
	"log/slog"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *GatewayHandler) beginDebugCapture(c *gin.Context, apiKey *service.APIKey, account *service.Account, endpoint string, model string, stream bool, body []byte) (*service.GatewayDebugCaptureSession, gin.ResponseWriter) {
	if h == nil || h.debugCaptureService == nil || c == nil || c.Request == nil {
		return nil, nil
	}
	return beginGatewayDebugCapture(c, h.debugCaptureService, apiKey, account, endpoint, model, stream, body)
}

func (h *OpenAIGatewayHandler) beginDebugCapture(c *gin.Context, apiKey *service.APIKey, account *service.Account, endpoint string, model string, stream bool, body []byte) (*service.GatewayDebugCaptureSession, gin.ResponseWriter) {
	if h == nil || h.debugCaptureService == nil || c == nil || c.Request == nil {
		return nil, nil
	}
	return beginGatewayDebugCapture(c, h.debugCaptureService, apiKey, account, endpoint, model, stream, body)
}

func beginGatewayDebugCapture(c *gin.Context, captureService *service.GatewayDebugCaptureService, apiKey *service.APIKey, account *service.Account, endpoint string, model string, stream bool, body []byte) (*service.GatewayDebugCaptureSession, gin.ResponseWriter) {
	originalWriter := c.Writer
	session, err := captureService.Start(c.Request.Context(), service.GatewayDebugCaptureStartInput{
		APIKey:   apiKey,
		Account:  account,
		Endpoint: endpoint,
		Method:   c.Request.Method,
		Path:     c.Request.URL.RequestURI(),
		Model:    model,
		Stream:   stream,
		Body:     body,
		Headers:  c.Request.Header,
	})
	if err != nil {
		slog.Warn("gateway debug capture start failed", "error", err)
		return nil, nil
	}
	if session == nil {
		return nil, nil
	}
	return session, originalWriter
}

func finishGatewayDebugCapture(c *gin.Context, session *service.GatewayDebugCaptureSession, originalWriter gin.ResponseWriter, err error) {
	if session == nil {
		return
	}
	status := 0
	if c != nil && c.Writer != nil {
		status = c.Writer.Status()
	}
	session.Finish(status, err)
}
