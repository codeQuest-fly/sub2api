package admin

import (
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type GatewayDebugCaptureHandler struct {
	service *service.GatewayDebugCaptureService
}

func NewGatewayDebugCaptureHandler(service *service.GatewayDebugCaptureService) *GatewayDebugCaptureHandler {
	return &GatewayDebugCaptureHandler{service: service}
}

func (h *GatewayDebugCaptureHandler) List(c *gin.Context) {
	limit := 50
	if raw := c.Query("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	accountID := int64(0)
	if raw := strings.TrimSpace(c.Query("account_id")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed <= 0 {
			response.BadRequest(c, "Invalid account ID")
			return
		}
		accountID = parsed
	}
	items, err := h.service.List(limit, accountID)
	if err != nil {
		response.Error(c, http.StatusInternalServerError, "Failed to list gateway debug captures")
		return
	}
	response.Success(c, gin.H{"items": items})
}

func (h *GatewayDebugCaptureHandler) GetMeta(c *gin.Context) {
	meta, err := h.service.GetMeta(c.Param("id"))
	if err != nil {
		writeGatewayDebugReadError(c, err)
		return
	}
	response.Success(c, meta)
}

func (h *GatewayDebugCaptureHandler) GetRequestBody(c *gin.Context) {
	h.writeBody(c, "request")
}

func (h *GatewayDebugCaptureHandler) GetResponseBody(c *gin.Context) {
	h.writeBody(c, "response")
}

func (h *GatewayDebugCaptureHandler) writeBody(c *gin.Context, kind string) {
	path, contentType, err := h.service.BodyPath(c.Param("id"), kind)
	if err != nil {
		writeGatewayDebugReadError(c, err)
		return
	}
	c.Header("Content-Type", contentType)
	c.File(path)
}

func (h *GatewayDebugCaptureHandler) Delete(c *gin.Context) {
	if err := h.service.Delete(c.Param("id")); err != nil {
		writeGatewayDebugReadError(c, err)
		return
	}
	response.Success(c, gin.H{"deleted": true})
}

func writeGatewayDebugReadError(c *gin.Context, err error) {
	if errors.Is(err, os.ErrNotExist) {
		response.NotFound(c, "Gateway debug capture not found")
		return
	}
	response.Error(c, http.StatusBadRequest, err.Error())
}
