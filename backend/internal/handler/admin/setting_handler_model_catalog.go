package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// GetModelCatalog returns the admin-defined model catalog overrides.
// GET /api/v1/admin/settings/model-catalog
func (h *SettingHandler) GetModelCatalog(c *gin.Context) {
	catalog, err := h.settingService.GetModelCatalog(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, catalog)
}

// UpdateModelCatalog validates and persists admin-defined model catalog overrides.
// PUT /api/v1/admin/settings/model-catalog
func (h *SettingHandler) UpdateModelCatalog(c *gin.Context) {
	var req service.ModelCatalog
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	catalog, err := h.settingService.UpdateModelCatalog(c.Request.Context(), req)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, catalog)
}

// ResetModelCatalog removes all model catalog overrides.
// DELETE /api/v1/admin/settings/model-catalog
func (h *SettingHandler) ResetModelCatalog(c *gin.Context) {
	if err := h.settingService.ResetModelCatalog(c.Request.Context()); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"reset": true})
}
