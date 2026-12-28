package handlers

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"heat/audit"
	"heat/middleware"
	"heat/pkg/push"
)

// pushSendTimeout bounds one FCM fan-out, including the OAuth2 token exchange.
const pushSendTimeout = 30 * time.Second

// fcmSettings is the FCM subset of the notification settings row.
type fcmSettings struct {
	Enabled           bool
	ProjectID         string
	APIKey            string
	AppID             string
	MessagingSenderID string
	ServiceAccount    string
}

// clientConfigComplete reports whether every field FirebaseOptions needs on the
// client was filled in. A half-configured channel is treated as off.
func (f fcmSettings) clientConfigComplete() bool {
	return strings.TrimSpace(f.ProjectID) != "" &&
		strings.TrimSpace(f.APIKey) != "" &&
		strings.TrimSpace(f.AppID) != "" &&
		strings.TrimSpace(f.MessagingSenderID) != ""
}

// sendConfigured reports whether the server can actually mint FCM credentials.
func (f fcmSettings) sendConfigured() bool {
	return f.Enabled && strings.TrimSpace(f.ServiceAccount) != ""
}

// loadFCM reads the FCM configuration. A missing row (first boot) is not an
// error: push is simply disabled.
func (h *Handler) loadFCM() fcmSettings {
	var (
		enabled  int
		settings fcmSettings
	)
	err := h.S.DB.QueryRow(`SELECT COALESCE(fcm_enabled, 0), COALESCE(firebase_project_id, ''), COALESCE(firebase_api_key, ''), COALESCE(firebase_app_id, ''), COALESCE(firebase_messaging_sender_id, ''), COALESCE(fcm_service_account, '') FROM notification_settings WHERE id = 1`).
		Scan(&enabled, &settings.ProjectID, &settings.APIKey, &settings.AppID, &settings.MessagingSenderID, &settings.ServiceAccount)
	if err != nil {
		return fcmSettings{}
	}
	settings.Enabled = enabled == 1
	return settings
}

// @Summary Push capability configuration
// @Description Firebase client options for the mobile app, served at runtime so no google-services.json is shipped. Public: it contains no secrets.
// @Tags Notifications
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /api/push/config [get]
func (h *Handler) GetPushConfig(c *gin.Context) {
	settings := h.loadFCM()
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"enabled": settings.Enabled && settings.clientConfigComplete(),
		"firebase": gin.H{
			"project_id":          settings.ProjectID,
			"api_key":             settings.APIKey,
			"app_id":              settings.AppID,
			"messaging_sender_id": settings.MessagingSenderID,
		},
	})
}

type pushDeviceRequest struct {
	Token      string `json:"token"`
	Platform   string `json:"platform"`
	DeviceName string `json:"device_name"`
	AppVersion string `json:"app_version"`
}

// @Summary Register a push device
// @Description Stores or refreshes an FCM registration token for the signed-in racer/admin device.
// @Tags Notifications
// @Accept json
// @Produce json
// @Success 200 {object} map[string]string
// @Security cookieAuth
// @Router /api/push/devices [post]
func (h *Handler) RegisterPushDevice(c *gin.Context) {
	var req pushDeviceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "invalid JSON: " + err.Error()})
		return
	}

	token := strings.TrimSpace(req.Token)
	if token == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "token required"})
		return
	}
	platform := strings.TrimSpace(req.Platform)
	if platform == "" {
		platform = "android"
	}
	if platform != "android" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "platform must be android"})
		return
	}

	racerID := middleware.RacerID(c)
	_, err := h.S.DB.Exec(`INSERT INTO push_devices (token, platform, device_name, app_version, racer_id, active, updated_at)
		VALUES (?, ?, ?, ?, ?, 1, datetime('now'))
		ON CONFLICT(token) DO UPDATE SET
			platform = excluded.platform,
			device_name = excluded.device_name,
			app_version = excluded.app_version,
			racer_id = excluded.racer_id,
			active = 1,
			updated_at = datetime('now')`,
		token, platform, strings.TrimSpace(req.DeviceName), strings.TrimSpace(req.AppVersion), racerID)
	if err != nil {
		h.S.Log.Errorf("push", "RegisterPushDevice: DB error: %v", err)
		internalError(c, err)
		return
	}

	h.S.Log.Infof("push", "Registered push device platform=%s racer_id=%d", platform, racerID)
	h.auditEvent(c, "push_device.register", "push_device", "", actorLabel(audit.ActorFromContext(c))+" registered a push device ("+platform+")", map[string]any{"platform": platform, "device_name": req.DeviceName, "racer_id": racerID})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// @Summary Remove a push device
// @Description Forgets an FCM registration token. Idempotent; a token that is not stored is not an error.
// @Tags Notifications
// @Accept json
// @Produce json
// @Success 200 {object} map[string]string
// @Security cookieAuth
// @Router /api/push/devices [delete]
func (h *Handler) DeletePushDevice(c *gin.Context) {
	var req struct {
		Token string `json:"token"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "invalid JSON: " + err.Error()})
		return
	}
	token := strings.TrimSpace(req.Token)
	if token == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "token required"})
		return
	}

	racerID := middleware.RacerID(c)
	if _, err := h.S.DB.Exec("DELETE FROM push_devices WHERE token = ? AND racer_id = ?", token, racerID); err != nil {
		h.S.Log.Errorf("push", "DeletePushDevice: DB error: %v", err)
		internalError(c, err)
		return
	}
	h.auditEvent(c, "push_device.delete", "push_device", "", actorLabel(audit.ActorFromContext(c))+" removed a push device", map[string]any{"racer_id": racerID})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// SendPushNotification delivers one notification to every active Android
// device. It is best-effort: failures are logged, never returned, and FCM
// registrations that are permanently gone are deactivated. Callers run it in a
// goroutine so race operations are never delayed.
func (h *Handler) SendPushNotification(title, body string, data map[string]string) {
	settings := h.loadFCM()
	if !settings.sendConfigured() {
		return
	}

	sender, err := push.NewSender(settings.ServiceAccount, nil, settings.ProjectID)
	if err != nil {
		h.S.Log.Errorf("push", "SendPushNotification: invalid service account: %v", err)
		return
	}

	rows, err := h.S.DB.Query("SELECT token FROM push_devices WHERE active = 1")
	if err != nil {
		h.S.Log.Errorf("push", "SendPushNotification: list devices: %v", err)
		return
	}
	defer rows.Close()

	tokens := make([]string, 0, 16)
	for rows.Next() {
		var token string
		if err := rows.Scan(&token); err == nil && token != "" {
			tokens = append(tokens, token)
		}
	}
	if len(tokens) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), pushSendTimeout)
	defer cancel()

	notification := push.Notification{Title: title, Body: body, Data: data}
	sent, failed := 0, 0
	permanent := make([]string, 0)
	for _, result := range sender.Send(ctx, tokens, notification) {
		if result.OK() {
			sent++
			continue
		}
		failed++
		h.S.Log.Warnf("push", "FCM delivery failed: %v", result.Err)
		if result.Permanent {
			permanent = append(permanent, result.Target)
		}
	}

	for _, token := range permanent {
		if _, err := h.S.DB.Exec("UPDATE push_devices SET active = 0, updated_at = datetime('now') WHERE token = ?", token); err != nil {
			h.S.Log.Errorf("push", "SendPushNotification: deactivate token: %v", err)
		}
	}
	h.S.Log.Infof("push", "Push '%s' delivered sent=%d failed=%d deactivated=%d", title, sent, failed, len(permanent))
}

// SendRoundPush announces a finalized round to every registered device.
func (h *Handler) SendRoundPush(raceName string) {
	title := "Race results are in"
	if strings.TrimSpace(raceName) != "" {
		title = "Results: " + raceName
	}
	h.SendPushNotification(title, "The round has been finalized. Open HEAT to see the standings.", map[string]string{
		"type":      "round_final",
		"race_name": raceName,
	})
}

// SendTestPush delivers a test notification and reports whether any device was
// reached. It is used by the admin "send test notification" action alongside
// the Gotify path.
func (h *Handler) SendTestPush() (int, error) {
	settings := h.loadFCM()
	if !settings.sendConfigured() {
		return 0, nil
	}
	if _, err := push.NewSender(settings.ServiceAccount, nil, settings.ProjectID); err != nil {
		return 0, err
	}
	rows, err := h.S.DB.Query("SELECT COUNT(*) FROM push_devices WHERE active = 1")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var total int
	if rows.Next() {
		_ = rows.Scan(&total)
	}
	if total == 0 {
		return 0, nil
	}
	h.SendPushNotification("Test Notification", "This is a test notification from HEAT", map[string]string{"type": "test"})
	return total, nil
}
