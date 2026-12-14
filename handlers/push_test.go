package handlers

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	_ "github.com/mattn/go-sqlite3"

	"heat/app"
	"heat/models"
	"heat/pkg/logger"
)

func pushTestHandler(t *testing.T) *Handler {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`
		CREATE TABLE notification_settings (
			id INTEGER PRIMARY KEY,
			gotify_url TEXT NOT NULL DEFAULT '',
			gotify_token TEXT NOT NULL DEFAULT '',
			notify_winner INTEGER NOT NULL DEFAULT 0,
			notify_race_start INTEGER NOT NULL DEFAULT 0,
			notify_podium INTEGER NOT NULL DEFAULT 0,
			fcm_enabled INTEGER NOT NULL DEFAULT 0,
			firebase_project_id TEXT NOT NULL DEFAULT '',
			firebase_api_key TEXT NOT NULL DEFAULT '',
			firebase_app_id TEXT NOT NULL DEFAULT '',
			firebase_messaging_sender_id TEXT NOT NULL DEFAULT '',
			fcm_service_account TEXT NOT NULL DEFAULT ''
		);
		CREATE TABLE push_devices (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			token TEXT UNIQUE NOT NULL,
			platform TEXT NOT NULL DEFAULT 'android',
			device_name TEXT NOT NULL DEFAULT '',
			app_version TEXT NOT NULL DEFAULT '',
			racer_id INTEGER NOT NULL DEFAULT 0,
			active INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL DEFAULT (datetime('now')),
			updated_at TEXT NOT NULL DEFAULT (datetime('now'))
		);
	`); err != nil {
		t.Fatalf("schema: %v", err)
	}
	log := logger.New(db)
	t.Cleanup(log.Stop)
	return New(&app.Server{DB: db, Log: log})
}

func validPushServiceAccount(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	doc, err := json.Marshal(map[string]string{
		"project_id":   "heat-test",
		"client_email": "push@heat-test.iam.gserviceaccount.com",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
	})
	if err != nil {
		t.Fatalf("marshal service account: %v", err)
	}
	return string(doc)
}

func deleteDeviceRequest(t *testing.T, h *Handler, token string, racerID int) *httptest.ResponseRecorder {
	t.Helper()
	r := gin.New()
	r.DELETE("/api/push/devices", func(c *gin.Context) {
		if racerID > 0 {
			c.Set("racer_id", racerID)
		}
		h.DeletePushDevice(c)
	})
	body, _ := json.Marshal(map[string]string{"token": token})
	req := httptest.NewRequest(http.MethodDelete, "/api/push/devices", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	return rr
}

func insertPushDevice(t *testing.T, h *Handler, token string, racerID int) {
	t.Helper()
	if _, err := h.S.DB.Exec(`INSERT INTO push_devices (token, platform, racer_id) VALUES (?, 'android', ?)`, token, racerID); err != nil {
		t.Fatalf("insert device: %v", err)
	}
}

func pushDeviceOwner(t *testing.T, h *Handler, token string) (int, bool) {
	t.Helper()
	var racerID int
	err := h.S.DB.QueryRow(`SELECT racer_id FROM push_devices WHERE token = ?`, token).Scan(&racerID)
	if err == sql.ErrNoRows {
		return 0, false
	}
	if err != nil {
		t.Fatalf("query device: %v", err)
	}
	return racerID, true
}

func TestDeletePushDeviceScopedToOwner(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("racer deletes own device", func(t *testing.T) {
		h := pushTestHandler(t)
		insertPushDevice(t, h, "racer-1-token", 1)
		if rr := deleteDeviceRequest(t, h, "racer-1-token", 1); rr.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
		}
		if _, ok := pushDeviceOwner(t, h, "racer-1-token"); ok {
			t.Fatal("expected device to be deleted")
		}
	})

	t.Run("racer cannot delete another racer's device", func(t *testing.T) {
		h := pushTestHandler(t)
		insertPushDevice(t, h, "racer-2-token", 2)
		if rr := deleteDeviceRequest(t, h, "racer-2-token", 1); rr.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
		}
		if owner, ok := pushDeviceOwner(t, h, "racer-2-token"); !ok || owner != 2 {
			t.Fatalf("device owner = (%d, %v), want (2, true)", owner, ok)
		}
	})

	t.Run("admin cannot delete racer device", func(t *testing.T) {
		h := pushTestHandler(t)
		insertPushDevice(t, h, "racer-2-token", 2)
		if rr := deleteDeviceRequest(t, h, "racer-2-token", 0); rr.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
		}
		if owner, ok := pushDeviceOwner(t, h, "racer-2-token"); !ok || owner != 2 {
			t.Fatalf("device owner = (%d, %v), want (2, true)", owner, ok)
		}
	})

	t.Run("admin deletes admin-owned device", func(t *testing.T) {
		h := pushTestHandler(t)
		insertPushDevice(t, h, "admin-token", 0)
		if rr := deleteDeviceRequest(t, h, "admin-token", 0); rr.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
		}
		if _, ok := pushDeviceOwner(t, h, "admin-token"); ok {
			t.Fatal("expected admin device to be deleted")
		}
	})

	t.Run("missing token remains idempotent", func(t *testing.T) {
		h := pushTestHandler(t)
		if rr := deleteDeviceRequest(t, h, "unknown-token", 1); rr.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rr.Code, rr.Body.String())
		}
	})
}

func saveNotificationSettingsRequest(t *testing.T, h *Handler, s models.NotificationSettings) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	router := gin.New()
	router.POST("/api/notification-settings", h.SaveNotificationSettings)
	req := httptest.NewRequest(http.MethodPost, "/api/notification-settings", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	return rr
}

func validNotificationSettings(account string) models.NotificationSettings {
	return models.NotificationSettings{
		FCMEnabled:                true,
		FirebaseProjectID:         "heat-test",
		FirebaseAPIKey:            "AIza-test",
		FirebaseAppID:             "1:123:android:abc",
		FirebaseMessagingSenderID: "123",
		FCMServiceAccount:         account,
	}
}

func TestSaveNotificationSettingsFCMValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("rejects malformed new service account", func(t *testing.T) {
		h := pushTestHandler(t)
		rr := saveNotificationSettingsRequest(t, h, validNotificationSettings("{not-json"))
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body = %s", rr.Code, rr.Body.String())
		}
		var resp map[string]string
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil || resp["error"] == "" {
			t.Fatalf("expected JSON error body, got %s", rr.Body.String())
		}
	})

	t.Run("rejects service account without private key", func(t *testing.T) {
		h := pushTestHandler(t)
		rr := saveNotificationSettingsRequest(t, h, validNotificationSettings(`{"project_id":"p","client_email":"a@b"}`))
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body = %s", rr.Code, rr.Body.String())
		}
	})

	t.Run("rejects enabling with missing fields", func(t *testing.T) {
		h := pushTestHandler(t)
		s := validNotificationSettings(validPushServiceAccount(t))
		s.FirebaseProjectID = ""
		rr := saveNotificationSettingsRequest(t, h, s)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body = %s", rr.Code, rr.Body.String())
		}
		var resp map[string]string
		if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil || resp["error"] == "" {
			t.Fatalf("expected JSON error body, got %s", rr.Body.String())
		}
	})

	t.Run("rejects enabling without service account", func(t *testing.T) {
		h := pushTestHandler(t)
		s := validNotificationSettings("")
		rr := saveNotificationSettingsRequest(t, h, s)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400; body = %s", rr.Code, rr.Body.String())
		}
	})

	t.Run("accepts valid enabled config and preserves stored account when blank", func(t *testing.T) {
		h := pushTestHandler(t)
		account := validPushServiceAccount(t)
		s := validNotificationSettings(account)
		rr := saveNotificationSettingsRequest(t, h, s)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rr.Code, rr.Body.String())
		}

		var stored string
		if err := h.S.DB.QueryRow(`SELECT fcm_service_account FROM notification_settings WHERE id = 1`).Scan(&stored); err != nil {
			t.Fatalf("query stored account: %v", err)
		}
		if stored != account {
			t.Fatal("stored service account does not match saved value")
		}

		// Write-only behaviour: an empty field keeps the stored credential.
		s.FCMServiceAccount = ""
		rr = saveNotificationSettingsRequest(t, h, s)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rr.Code, rr.Body.String())
		}
		if err := h.S.DB.QueryRow(`SELECT fcm_service_account FROM notification_settings WHERE id = 1`).Scan(&stored); err != nil {
			t.Fatalf("query stored account: %v", err)
		}
		if stored != account {
			t.Fatal("blank service account did not preserve stored value")
		}
	})

	t.Run("allows disabled config without FCM fields", func(t *testing.T) {
		h := pushTestHandler(t)
		s := models.NotificationSettings{
			GotiFyURL:    "https://gotify.example.com",
			GotiFyToken:  "token",
			NotifyWinner: true,
		}
		rr := saveNotificationSettingsRequest(t, h, s)
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rr.Code, rr.Body.String())
		}
	})
}
