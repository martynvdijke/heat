package handlers

import (
	"github.com/gin-gonic/gin"

	"heat/audit"
)

// auditEvent is a small shorthand for handlers recording a successful explicit
// audit event with rich business context.
func (h *Handler) auditEvent(c *gin.Context, action, entityType, entityID, summary string, meta map[string]any) {
	audit.Log(c, h.S.DB, audit.Event{
		Action:     action,
		EntityType: entityType,
		EntityID:   entityID,
		Summary:    summary,
		Metadata:   meta,
	})
}
