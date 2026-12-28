package handlers

import (
	"net/http"
	"os"
	"path/filepath"

	"github.com/gin-gonic/gin"

	"heat/audit"
	"heat/db"
	"heat/models"
)

// @Summary Get backup settings
// @Description Get the backup configuration settings
// @Tags Backup
// @Produce json
// @Success 200 {object} models.BackupSettings
// @Router /api/backup-settings [get]
func (h *Handler) GetBackupSettings(c *gin.Context) {
	var s models.BackupSettings
	err := h.S.DB.QueryRow("SELECT id, enabled, interval_hrs, retention_count FROM backup_settings WHERE id = 1").Scan(&s.ID, &s.Enabled, &s.IntervalHrs, &s.RetentionCount)
	if err != nil {
		h.S.Log.Errorf("backup", "GetBackupSettings: %v", err)
		internalError(c, err)
		return
	}
	if s.RetentionCount <= 0 {
		s.RetentionCount = 7
	}
	h.S.Log.Debugf("backup", "GetBackupSettings: enabled=%v interval=%dhrs retention=%d", s.Enabled, s.IntervalHrs, s.RetentionCount)
	c.JSON(http.StatusOK, s)
}

// @Summary Save backup settings
// @Description Save the backup configuration settings
// @Tags Backup
// @Accept json
// @Produce json
// @Param settings body models.BackupSettings true "Backup settings"
// @Success 200
// @Failure 400 {object} map[string]string
// @Router /api/backup-settings [post]
func (h *Handler) SaveBackupSettings(c *gin.Context) {
	var s models.BackupSettings
	if err := c.ShouldBindJSON(&s); err != nil {
		h.S.Log.Errorf("backup", "SaveBackupSettings: invalid JSON: %v", err)
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	enabled := 0
	if s.Enabled {
		enabled = 1
	}
	if s.RetentionCount <= 0 {
		s.RetentionCount = 7
	}
	_, err := h.S.DB.Exec("UPDATE backup_settings SET enabled = ?, interval_hrs = ?, retention_count = ? WHERE id = 1", enabled, s.IntervalHrs, s.RetentionCount)
	if err != nil {
		h.S.Log.Errorf("backup", "SaveBackupSettings: DB error: %v", err)
		internalError(c, err)
		return
	}

	h.S.Log.Infof("backup", "Backup settings saved: enabled=%v interval=%dhrs retention=%d", s.Enabled, s.IntervalHrs, s.RetentionCount)
	actor := audit.ActorFromContext(c)
	audit.Log(c, h.S.DB, audit.Event{
		Action:     "settings.backup.update",
		EntityType: "backup_settings",
		Summary:    actorLabel(actor) + " updated backup settings",
		Metadata:   map[string]any{"enabled": s.Enabled, "interval_hrs": s.IntervalHrs, "retention_count": s.RetentionCount},
	})
	c.Status(http.StatusOK)
}

// @Summary Create manual backup
// @Description Trigger a manual database backup
// @Tags Backup
// @Produce json
// @Success 200 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Security cookieAuth
// @Router /api/backup/manual [post]
func (h *Handler) TriggerManualBackup(c *gin.Context) {
	if err := db.CreateBackup(); err != nil {
		h.S.Log.Errorf("backup", "Manual backup failed: %v", err)
		internalError(c, err)
		return
	}
	if err := db.PruneBackups(); err != nil {
		h.S.Log.Warnf("backup", "Prune failed: %v", err)
	}
	h.S.Log.Infof("backup", "Manual backup created successfully")
	actor := audit.ActorFromContext(c)
	audit.Log(c, h.S.DB, audit.Event{
		Action:     "backup.manual.create",
		EntityType: "backup",
		Summary:    actorLabel(actor) + " created a manual database backup",
	})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// @Summary List backups
// @Description List recent backup files
// @Tags Backup
// @Produce json
// @Success 200 {array} object
// @Router /api/backup/list [get]
func (h *Handler) ListBackups(c *gin.Context) {
	backupDir := filepath.Join(filepath.Dir(h.S.DBPath), "backups")
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		c.JSON(http.StatusOK, []gin.H{})
		return
	}

	type BackupInfo struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
		Time string `json:"time"`
	}

	var backups []BackupInfo
	for _, e := range entries {
		if !e.IsDir() {
			info, _ := e.Info()
			backups = append(backups, BackupInfo{
				Name: e.Name(),
				Size: info.Size(),
				Time: info.ModTime().Format("2006-01-02 15:04:05"),
			})
		}
	}
	c.JSON(http.StatusOK, backups)
}
