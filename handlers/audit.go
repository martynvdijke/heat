package handlers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"heat/audit"
)

// @Summary Query the audit log
// @Description Paginated account and operation audit trail, newest first. Admin only.
// @Tags Audit
// @Produce json
// @Param actor query string false "Actor username or id (substring)"
// @Param action query string false "Exact dotted action"
// @Param entity_type query string false "Entity type"
// @Param entity_id query string false "Entity id"
// @Param ip query string false "Client IP"
// @Param status query string false "Outcome (success/failure/denied) or HTTP status"
// @Param from query string false "Start date (YYYY-MM-DD or RFC3339)"
// @Param to query string false "End date (YYYY-MM-DD or RFC3339)"
// @Param limit query int false "Page size (default 50, max 500)"
// @Param offset query int false "Offset"
// @Success 200 {object} map[string]interface{}
// @Security cookieAuth
// @Router /api/admin/audit [get]
func (h *Handler) GetAuditLogs(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	// Also accept page/pageSize for parity with the application log viewer.
	if c.Query("limit") == "" {
		if pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "0")); pageSize > 0 {
			limit = pageSize
		}
	}
	if c.Query("offset") == "" {
		if page, _ := strconv.Atoi(c.DefaultQuery("page", "1")); page > 1 && limit > 0 {
			offset = (page - 1) * limit
		}
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	if offset < 0 {
		offset = 0
	}
	status := strings.TrimSpace(c.Query("status"))
	if status == "" {
		status = strings.TrimSpace(c.Query("outcome"))
	}
	entries, total, err := audit.List(h.S.DB, audit.Filter{
		Actor:      c.Query("actor"),
		Action:     c.Query("action"),
		EntityType: c.Query("entity_type"),
		EntityID:   c.Query("entity_id"),
		IP:         c.Query("ip"),
		Status:     status,
		From:       c.Query("from"),
		To:         c.Query("to"),
		Limit:      limit,
		Offset:     offset,
	})
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"entries": []audit.Entry{},
			"total":   0,
			"limit":   limit,
			"offset":  offset,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"entries": entries,
		"total":   total,
		"limit":   limit,
		"offset":  offset,
	})
}
