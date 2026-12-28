package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"heat/audit"
	"heat/db"
	"heat/middleware"
	"heat/models"
	"heat/pkg/push"
	"heat/wled"
)

// @Summary Get AI settings
// @Description Get the AI track extraction settings
// @Tags Settings
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Security cookieAuth
// @Router /api/ai-settings [get]
func (h *Handler) GetAISettings(c *gin.Context) {
	var s models.AISettings
	var enabled int
	err := h.S.DB.QueryRow("SELECT id, COALESCE(track_extract_url, ''), COALESCE(text_gen_url, ''), COALESCE(text_gen_model, ''), COALESCE(api_key, ''), COALESCE(enabled, 0) FROM ai_settings WHERE id = 1").
		Scan(&s.ID, &s.TrackExtractURL, &s.TextGenURL, &s.TextGenModel, &s.APIKey, &enabled)
	if err != nil {
		s = models.AISettings{ID: 1, Enabled: false}
		c.JSON(http.StatusOK, s)
		return
	}
	s.Enabled = enabled == 1
	hasKey := s.APIKey != ""
	s.APIKey = ""
	h.S.Log.Debugf("ai", "GetAISettings: enabled=%v has_key=%v text_gen_url=%q", s.Enabled, hasKey, s.TextGenURL)
	c.JSON(http.StatusOK, gin.H{"id": s.ID, "track_extract_url": s.TrackExtractURL, "text_gen_url": s.TextGenURL, "text_gen_model": s.TextGenModel, "has_api_key": hasKey, "enabled": s.Enabled})
}

// @Summary Save AI settings
// @Description Save the AI track extraction settings
// @Tags Settings
// @Accept json
// @Produce json
// @Param settings body models.AISettings true "AI settings"
// @Success 200 {object} map[string]string
// @Security cookieAuth
// @Router /api/ai-settings [post]
func (h *Handler) SaveAISettings(c *gin.Context) {
	var s models.AISettings
	if err := c.ShouldBindJSON(&s); err != nil {
		h.S.Log.Errorf("ai", "SaveAISettings: invalid JSON: %v", err)
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if s.APIKey == "" {
		var existingKey string
		h.S.DB.QueryRow("SELECT COALESCE(api_key, '') FROM ai_settings WHERE id = 1").Scan(&existingKey)
		s.APIKey = existingKey
	}

	_, err := h.S.DB.Exec(`INSERT OR REPLACE INTO ai_settings (id, track_extract_url, text_gen_url, text_gen_model, api_key, enabled) VALUES (1, ?, ?, ?, ?, ?)`,
		s.TrackExtractURL, s.TextGenURL, s.TextGenModel, s.APIKey, db.BoolToInt(s.Enabled))
	if err != nil {
		h.S.Log.Errorf("ai", "SaveAISettings: DB error: %v", err)
		internalError(c, err)
		return
	}
	h.S.Log.Infof("ai", "AI settings saved: track_extract_url=%q text_gen_url=%q text_gen_model=%q enabled=%v", s.TrackExtractURL, s.TextGenURL, s.TextGenModel, s.Enabled)
	h.auditEvent(c, "settings.ai.update", "ai_settings", "1", actorLabel(audit.ActorFromContext(c))+" updated AI settings", map[string]any{"enabled": s.Enabled, "text_gen_model": s.TextGenModel, "has_api_key": s.APIKey != ""})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// @Summary Get notification settings
// @Description Get Gotify notification settings
// @Tags Settings
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Security cookieAuth
// @Router /api/notification-settings [get]
func (h *Handler) GetNotificationSettings(c *gin.Context) {
	var s models.NotificationSettings
	err := h.S.DB.QueryRow("SELECT id, COALESCE(gotify_url, ''), COALESCE(gotify_token, ''), COALESCE(notify_winner, 0), COALESCE(notify_race_start, 0), COALESCE(notify_podium, 0), COALESCE(fcm_enabled, 0), COALESCE(firebase_project_id, ''), COALESCE(firebase_api_key, ''), COALESCE(firebase_app_id, ''), COALESCE(firebase_messaging_sender_id, ''), COALESCE(fcm_service_account, '') FROM notification_settings WHERE id = 1").
		Scan(&s.ID, &s.GotiFyURL, &s.GotiFyToken, &s.NotifyWinner, &s.NotifyRaceStart, &s.NotifyPodium,
			&s.FCMEnabled, &s.FirebaseProjectID, &s.FirebaseAPIKey, &s.FirebaseAppID, &s.FirebaseMessagingSenderID, &s.FCMServiceAccount)
	if err != nil {
		s = models.NotificationSettings{ID: 1, NotifyWinner: true, NotifyRaceStart: false, NotifyPodium: false}
	}
	hasToken := s.GotiFyToken != ""
	hasServiceAccount := s.FCMServiceAccount != ""
	s.GotiFyToken = ""
	s.FCMServiceAccount = ""
	h.S.Log.Debugf("notification", "GetNotificationSettings: url=%q notify_winner=%v fcm_enabled=%v", s.GotiFyURL, s.NotifyWinner, s.FCMEnabled)
	c.JSON(http.StatusOK, gin.H{
		"id":                           s.ID,
		"gotify_url":                   s.GotiFyURL,
		"has_gotify_token":             hasToken,
		"notify_winner":                s.NotifyWinner,
		"notify_race_start":            s.NotifyRaceStart,
		"notify_podium":                s.NotifyPodium,
		"fcm_enabled":                  s.FCMEnabled,
		"firebase_project_id":          s.FirebaseProjectID,
		"firebase_api_key":             s.FirebaseAPIKey,
		"firebase_app_id":              s.FirebaseAppID,
		"firebase_messaging_sender_id": s.FirebaseMessagingSenderID,
		"has_fcm_service_account":      hasServiceAccount,
	})
}

// @Summary Save notification settings
// @Description Save Gotify notification settings
// @Tags Settings
// @Accept json
// @Produce json
// @Param settings body models.NotificationSettings true "Notification settings"
// @Success 200 {object} map[string]string
// @Security cookieAuth
// @Router /api/notification-settings [post]
func (h *Handler) SaveNotificationSettings(c *gin.Context) {
	var s models.NotificationSettings
	if err := c.ShouldBindJSON(&s); err != nil {
		h.S.Log.Errorf("notification", "SaveNotificationSettings: invalid JSON: %v", err)
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if s.GotiFyURL == "" {
		var existingURL string
		h.S.DB.QueryRow("SELECT COALESCE(gotify_url, '') FROM notification_settings WHERE id = 1").Scan(&existingURL)
		s.GotiFyURL = existingURL
	}
	if s.GotiFyToken == "" {
		var existingToken string
		h.S.DB.QueryRow("SELECT COALESCE(gotify_token, '') FROM notification_settings WHERE id = 1").Scan(&existingToken)
		s.GotiFyToken = existingToken
	}
	// The service account is write-only in the UI; an empty value keeps the
	// stored credential, exactly like the Gotify token. A newly supplied value
	// must parse and contain usable key material before it is stored.
	s.FCMServiceAccount = strings.TrimSpace(s.FCMServiceAccount)
	if s.FCMServiceAccount == "" {
		var existingAccount string
		h.S.DB.QueryRow("SELECT COALESCE(fcm_service_account, '') FROM notification_settings WHERE id = 1").Scan(&existingAccount)
		s.FCMServiceAccount = existingAccount
	} else if _, err := push.NewSender(s.FCMServiceAccount, nil, s.FirebaseProjectID); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "invalid FCM service account: " + err.Error()})
		return
	}

	if s.FCMEnabled {
		var missing []string
		if strings.TrimSpace(s.FirebaseProjectID) == "" {
			missing = append(missing, "firebase_project_id")
		}
		if strings.TrimSpace(s.FirebaseAPIKey) == "" {
			missing = append(missing, "firebase_api_key")
		}
		if strings.TrimSpace(s.FirebaseAppID) == "" {
			missing = append(missing, "firebase_app_id")
		}
		if strings.TrimSpace(s.FirebaseMessagingSenderID) == "" {
			missing = append(missing, "firebase_messaging_sender_id")
		}
		if s.FCMServiceAccount == "" {
			missing = append(missing, "fcm_service_account")
		}
		if len(missing) > 0 {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "cannot enable FCM: missing " + strings.Join(missing, ", ")})
			return
		}
		if _, err := push.NewSender(s.FCMServiceAccount, nil, s.FirebaseProjectID); err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "cannot enable FCM: invalid service account: " + err.Error()})
			return
		}
	}

	_, err := h.S.DB.Exec(`INSERT OR REPLACE INTO notification_settings (id, gotify_url, gotify_token, notify_winner, notify_race_start, notify_podium, fcm_enabled, firebase_project_id, firebase_api_key, firebase_app_id, firebase_messaging_sender_id, fcm_service_account) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.GotiFyURL, s.GotiFyToken, db.BoolToInt(s.NotifyWinner), db.BoolToInt(s.NotifyRaceStart), db.BoolToInt(s.NotifyPodium),
		db.BoolToInt(s.FCMEnabled), s.FirebaseProjectID, s.FirebaseAPIKey, s.FirebaseAppID, s.FirebaseMessagingSenderID, s.FCMServiceAccount)
	if err != nil {
		h.S.Log.Errorf("notification", "SaveNotificationSettings: DB error: %v", err)
		internalError(c, err)
		return
	}
	h.S.Log.Infof("notification", "Notification settings saved: url=%q winner=%v podium=%v race_start=%v fcm_enabled=%v", s.GotiFyURL, s.NotifyWinner, s.NotifyPodium, s.NotifyRaceStart, s.FCMEnabled)
	h.auditEvent(c, "settings.notification.update", "notification_settings", "1", actorLabel(audit.ActorFromContext(c))+" updated notification settings", map[string]any{"gotify_url": s.GotiFyURL, "notify_winner": s.NotifyWinner, "notify_race_start": s.NotifyRaceStart, "notify_podium": s.NotifyPodium, "fcm_enabled": s.FCMEnabled, "firebase_project_id": s.FirebaseProjectID})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// @Summary Get email settings
// @Description Get SMTP email settings
// @Tags Settings
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Security cookieAuth
// @Router /api/email-settings [get]
func (h *Handler) GetEmailSettings(c *gin.Context) {
	var s models.EmailSettings
	var enabled int
	var password string
	err := h.S.DB.QueryRow("SELECT id, COALESCE(smtp_host, ''), COALESCE(smtp_port, 587), COALESCE(username, ''), COALESCE(password, ''), COALESCE(from_addr, ''), COALESCE(enabled, 0) FROM email_settings WHERE id = 1").
		Scan(&s.ID, &s.SMTPHost, &s.SMTPPort, &s.Username, &password, &s.FromAddr, &enabled)
	if err != nil {
		s = models.EmailSettings{ID: 1, SMTPPort: 587, Enabled: false}
		c.JSON(http.StatusOK, s)
		return
	}
	s.Enabled = enabled == 1

	var adminEmail string
	h.S.DB.QueryRow("SELECT COALESCE(email, '') FROM admin_users ORDER BY id LIMIT 1").Scan(&adminEmail)

	h.S.Log.Debugf("email", "GetEmailSettings: host=%q from=%q enabled=%v", s.SMTPHost, s.FromAddr, s.Enabled)
	c.JSON(http.StatusOK, gin.H{"id": s.ID, "smtp_host": s.SMTPHost, "smtp_port": s.SMTPPort, "username": s.Username, "has_password": password != "", "from_addr": s.FromAddr, "enabled": s.Enabled, "admin_email": adminEmail})
}

// @Summary Save email settings
// @Description Save SMTP email settings
// @Tags Settings
// @Accept json
// @Produce json
// @Param settings body models.EmailSettings true "Email settings"
// @Success 200 {object} map[string]string
// @Security cookieAuth
// @Router /api/email-settings [post]
func (h *Handler) SaveEmailSettings(c *gin.Context) {
	var input struct {
		models.EmailSettings
		AdminEmail string `json:"admin_email"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		h.S.Log.Errorf("email", "SaveEmailSettings: invalid JSON: %v", err)
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s := input.EmailSettings

	if s.Password == "" {
		var existingPw string
		h.S.DB.QueryRow("SELECT COALESCE(password, '') FROM email_settings WHERE id = 1").Scan(&existingPw)
		s.Password = existingPw
	}

	_, err := h.S.DB.Exec(`INSERT OR REPLACE INTO email_settings (id, smtp_host, smtp_port, username, password, from_addr, enabled) VALUES (1, ?, ?, ?, ?, ?, ?)`,
		s.SMTPHost, s.SMTPPort, s.Username, s.Password, s.FromAddr, db.BoolToInt(s.Enabled))
	if err != nil {
		h.S.Log.Errorf("email", "SaveEmailSettings: DB error: %v", err)
		internalError(c, err)
		return
	}

	// Persist the admin recovery email on the first admin user (used for password resets).
	if input.AdminEmail != "" {
		h.S.DB.Exec("UPDATE admin_users SET email = ? WHERE id = (SELECT MIN(id) FROM admin_users)", input.AdminEmail)
	}

	h.S.Log.Infof("email", "Email settings saved: host=%q from=%q enabled=%v", s.SMTPHost, s.FromAddr, s.Enabled)
	h.auditEvent(c, "settings.email.update", "email_settings", "1", actorLabel(audit.ActorFromContext(c))+" updated email settings", map[string]any{"smtp_host": s.SMTPHost, "smtp_port": s.SMTPPort, "from_addr": s.FromAddr, "enabled": s.Enabled, "admin_email_changed": input.AdminEmail != ""})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// @Summary Get analytics settings
// @Description Get Umami analytics settings
// @Tags Settings
// @Produce json
// @Success 200 {object} models.UmamiSettings
// @Security cookieAuth
// @Router /api/umami-settings [get]
func (h *Handler) GetUmamiSettings(c *gin.Context) {
	var s models.UmamiSettings
	err := h.S.DB.QueryRow("SELECT id, COALESCE(url, ''), COALESCE(website_id, ''), COALESCE(enabled, 0) FROM umami_settings WHERE id = 1").
		Scan(&s.ID, &s.URL, &s.WebsiteID, &s.Enabled)
	if err != nil {
		s = models.UmamiSettings{ID: 1, Enabled: false}
	}
	h.S.Log.Debugf("umami", "GetUmamiSettings: url=%q enabled=%v", s.URL, s.Enabled)
	c.JSON(http.StatusOK, s)
}

// @Summary Save analytics settings
// @Description Save Umami analytics settings
// @Tags Settings
// @Accept json
// @Produce json
// @Param settings body models.UmamiSettings true "Umami settings"
// @Success 200 {object} models.UmamiSettings
// @Security cookieAuth
// @Router /api/umami-settings [post]
func (h *Handler) SaveUmamiSettings(c *gin.Context) {
	var s models.UmamiSettings
	if err := c.ShouldBindJSON(&s); err != nil {
		h.S.Log.Errorf("umami", "SaveUmamiSettings: invalid JSON: %v", err)
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	_, err := h.S.DB.Exec(`INSERT OR REPLACE INTO umami_settings (id, url, website_id, enabled) VALUES (1, ?, ?, ?)`,
		s.URL, s.WebsiteID, db.BoolToInt(s.Enabled))
	if err != nil {
		h.S.Log.Errorf("umami", "SaveUmamiSettings: DB error: %v", err)
		internalError(c, err)
		return
	}
	h.S.Log.Infof("umami", "Umami settings saved: url=%q enabled=%v", s.URL, s.Enabled)
	h.auditEvent(c, "settings.umami.update", "umami_settings", "1", actorLabel(audit.ActorFromContext(c))+" updated Umami analytics settings", map[string]any{"url": s.URL, "enabled": s.Enabled})
	c.JSON(http.StatusOK, s)
}

// @Summary Get OTel settings
// @Description Get the OpenTelemetry endpoint settings
// @Tags Settings
// @Produce json
// @Success 200 {object} models.OTelSettings
// @Security cookieAuth
// @Router /api/otel-settings [get]
func (h *Handler) GetOTelSettings(c *gin.Context) {
	var s models.OTelSettings
	var tracesEnabled, metricsEnabled, logsEnabled int
	err := middleware.TraceDBQuery(c.Request.Context(), "GetOTelSettings", func(ctx context.Context) error {
		return h.S.DB.QueryRowContext(ctx, "SELECT id, COALESCE(endpoint, ''), COALESCE(traces_enabled, 0), COALESCE(metrics_enabled, 0), COALESCE(logs_enabled, 0) FROM otel_settings WHERE id = 1").
			Scan(&s.ID, &s.Endpoint, &tracesEnabled, &metricsEnabled, &logsEnabled)
	})
	if err != nil {
		s = models.OTelSettings{ID: 1}
		c.JSON(http.StatusOK, s)
		return
	}
	s.TracesEnabled = tracesEnabled == 1
	s.MetricsEnabled = metricsEnabled == 1
	s.LogsEnabled = logsEnabled == 1
	h.S.Log.Debugf("otel", "GetOTelSettings: endpoint=%q", s.Endpoint)
	c.JSON(http.StatusOK, s)
}

// @Summary Save OTel settings
// @Description Save the OpenTelemetry endpoint settings
// @Tags Settings
// @Accept json
// @Produce json
// @Param settings body models.OTelSettings true "OTel settings"
// @Success 200 {object} map[string]string
// @Security cookieAuth
// @Router /api/otel-settings [post]
func (h *Handler) SaveOTelSettings(c *gin.Context) {
	var s models.OTelSettings
	if err := c.ShouldBindJSON(&s); err != nil {
		h.S.Log.Errorf("otel", "SaveOTelSettings: invalid JSON: %v", err)
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	_, err := h.S.DB.Exec(`INSERT OR REPLACE INTO otel_settings (id, endpoint, traces_enabled, metrics_enabled, logs_enabled) VALUES (1, ?, ?, ?, ?)`,
		s.Endpoint, db.BoolToInt(s.TracesEnabled), db.BoolToInt(s.MetricsEnabled), db.BoolToInt(s.LogsEnabled))
	if err != nil {
		h.S.Log.Errorf("otel", "SaveOTelSettings: DB error: %v", err)
		internalError(c, err)
		return
	}
	h.S.Log.Infof("otel", "OTel settings saved: endpoint=%q traces=%v metrics=%v logs=%v", s.Endpoint, s.TracesEnabled, s.MetricsEnabled, s.LogsEnabled)
	h.auditEvent(c, "settings.otel.update", "otel_settings", "1", actorLabel(audit.ActorFromContext(c))+" updated OpenTelemetry settings", map[string]any{"endpoint": s.Endpoint, "traces_enabled": s.TracesEnabled, "metrics_enabled": s.MetricsEnabled, "logs_enabled": s.LogsEnabled})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// @Summary Get one-off races
// @Description Get the list of one-off race history entries
// @Tags Race
// @Produce json
// @Success 200 {array} models.RaceHistory
// @Router /api/oneoff-races [get]
func (h *Handler) GetOneOffRaces(c *gin.Context) {
	var rows *sql.Rows
	err := middleware.TraceDBQuery(c.Request.Context(), "GetOneOffRaces", func(ctx context.Context) error {
		var innerErr error
		rows, innerErr = h.S.DB.QueryContext(ctx, `SELECT id, COALESCE(name, ''), race_date, country, track, track_id, total_laps, COALESCE(race_type, 'oneoff')
					   FROM race_history WHERE race_type = 'oneoff' ORDER BY race_date DESC LIMIT 20`)
		return innerErr
	})
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

	history := make([]models.RaceHistory, 0)
	for rows.Next() {
		var h models.RaceHistory
		rows.Scan(&h.ID, &h.Name, &h.Date, &h.Country, &h.Track, &h.TrackID, &h.TotalLaps, &h.RaceType)
		history = append(history, h)
	}
	c.JSON(http.StatusOK, history)
}

// @Summary Delete a one-off race
// @Description Delete a one-off race history entry by ID
// @Tags Race
// @Produce json
// @Param id query string true "Race ID"
// @Success 200
// @Failure 400 {object} map[string]string
// @Security cookieAuth
// @Router /api/oneoff-races [delete]
func (h *Handler) DeleteOneOffRace(c *gin.Context) {
	id := c.Query("id")
	if id == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "ID required"})
		return
	}
	h.S.DB.Exec("DELETE FROM race_results WHERE race_id = ?", id)
	h.S.DB.Exec("DELETE FROM race_history WHERE id = ? AND race_type = 'oneoff'", id)
	h.auditEvent(c, "oneoff_race.delete", "race", id, actorLabel(audit.ActorFromContext(c))+" deleted one-off race #"+id, map[string]any{"race_id": id})
	c.Status(http.StatusOK)
}

// @Summary Get WLED settings
// @Description Get the WLED light sync settings
// @Tags Settings
// @Produce json
// @Success 200 {object} models.WLEDSettings
// @Security cookieAuth
// @Router /api/wled-settings [get]
func (h *Handler) GetWLEDSettings(c *gin.Context) {
	s, err := wled.LoadSettings(h.S)
	if err != nil {
		s = models.WLEDSettings{ID: 1, Presets: map[string]int{}}
	}
	if s.Presets == nil {
		s.Presets = map[string]int{}
	}
	c.JSON(http.StatusOK, s)
}

// @Summary Save WLED settings
// @Description Save the WLED light sync settings
// @Tags Settings
// @Accept json
// @Produce json
// @Param settings body models.WLEDSettings true "WLED settings"
// @Success 200 {object} models.WLEDSettings
// @Security cookieAuth
// @Router /api/wled-settings [post]
func (h *Handler) SaveWLEDSettings(c *gin.Context) {
	var s models.WLEDSettings
	if err := c.ShouldBindJSON(&s); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	presets, _ := json.Marshal(s.Presets)
	_, err := h.S.DB.Exec(`INSERT OR REPLACE INTO wled_settings (id, url, enabled, presets) VALUES (1, ?, ?, ?)`,
		s.URL, db.BoolToInt(s.Enabled), string(presets))
	if err != nil {
		internalError(c, err)
		return
	}
	h.S.Log.Infof("wled", "WLED settings saved: url=%q enabled=%v", s.URL, s.Enabled)
	h.auditEvent(c, "settings.wled.update", "wled_settings", "1", actorLabel(audit.ActorFromContext(c))+" updated WLED settings", map[string]any{"url": s.URL, "enabled": s.Enabled})
	c.JSON(http.StatusOK, s)
}

// @Summary Test WLED connection
// @Description Send a test color to the configured WLED device
// @Tags Settings
// @Produce json
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Security cookieAuth
// @Router /api/wled-settings/test [post]
func (h *Handler) TestWLED(c *gin.Context) {
	s, err := wled.LoadSettings(h.S)
	if err != nil || s.URL == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "WLED URL not configured"})
		return
	}
	if err := wled.New(h.S).SendTest(s.URL); err != nil {
		h.auditEvent(c, "settings.wled.test", "wled_settings", "1", actorLabel(audit.ActorFromContext(c))+" WLED test failed", map[string]any{"ok": false})
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	h.auditEvent(c, "settings.wled.test", "wled_settings", "1", actorLabel(audit.ActorFromContext(c))+" sent a WLED test", map[string]any{"ok": true})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// @Summary Get WLED status
// @Description Get whether WLED sync is enabled and armed
// @Tags Settings
// @Produce json
// @Success 200 {object} map[string]bool
// @Security cookieAuth
// @Router /api/wled/status [get]
func (h *Handler) GetWLEDStatus(c *gin.Context) {
	s, err := wled.LoadSettings(h.S)
	enabled := err == nil && s.Enabled && s.URL != ""
	c.JSON(http.StatusOK, gin.H{"enabled": enabled, "armed": h.S.WLEDArmed.Load()})
}

// @Summary Arm or disarm WLED sync
// @Description Toggle whether flag changes are mirrored to WLED
// @Tags Settings
// @Accept json
// @Produce json
// @Param body body map[string]bool true "Armed state"
// @Success 200 {object} map[string]bool
// @Security cookieAuth
// @Router /api/wled/arm [post]
func (h *Handler) SetWLEDArmed(c *gin.Context) {
	var body struct {
		Armed bool `json:"armed"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	h.S.WLEDArmed.Store(body.Armed)
	h.auditEvent(c, "wled.armed.set", "wled", "", actorLabel(audit.ActorFromContext(c))+" set WLED armed="+strconv.FormatBool(body.Armed), map[string]any{"armed": body.Armed})
	c.JSON(http.StatusOK, gin.H{"armed": body.Armed})
}
