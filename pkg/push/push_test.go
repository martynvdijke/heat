package push

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func testServiceAccountJSON(t *testing.T, projectID, tokenURI string) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	doc, err := json.Marshal(map[string]string{
		"project_id":   projectID,
		"client_email": "push@example.iam.gserviceaccount.com",
		"private_key":  pemKey,
		"token_uri":    tokenURI,
	})
	if err != nil {
		t.Fatalf("marshal service account: %v", err)
	}
	return string(doc)
}

func TestNewSenderProjectIDOverride(t *testing.T) {
	account := testServiceAccountJSON(t, "service-account-project", "https://oauth2.googleapis.com/token")

	t.Run("falls back to service account project", func(t *testing.T) {
		sender, err := NewSender(account, nil)
		if err != nil {
			t.Fatalf("NewSender: %v", err)
		}
		if got := sender.ProjectID(); got != "service-account-project" {
			t.Fatalf("ProjectID = %q, want service-account-project", got)
		}
		if !strings.Contains(sender.endpoint, "/projects/service-account-project/") {
			t.Fatalf("endpoint = %q, want service-account-project", sender.endpoint)
		}
	})

	t.Run("uses configured project when non-empty", func(t *testing.T) {
		sender, err := NewSender(account, nil, "configured-project")
		if err != nil {
			t.Fatalf("NewSender: %v", err)
		}
		if got := sender.ProjectID(); got != "configured-project" {
			t.Fatalf("ProjectID = %q, want configured-project", got)
		}
		if !strings.Contains(sender.endpoint, "/projects/configured-project/") {
			t.Fatalf("endpoint = %q, want configured-project", sender.endpoint)
		}
	})

	t.Run("blank configured project falls back", func(t *testing.T) {
		sender, err := NewSender(account, nil, "   ")
		if err != nil {
			t.Fatalf("NewSender: %v", err)
		}
		if got := sender.ProjectID(); got != "service-account-project" {
			t.Fatalf("ProjectID = %q, want service-account-project", got)
		}
	})
}

func TestNewSenderValidation(t *testing.T) {
	if _, err := NewSender("   ", nil); err == nil {
		t.Fatal("expected error for empty service account")
	}
	if _, err := NewSender("{not json", nil); err == nil {
		t.Fatal("expected error for malformed JSON")
	}
	if _, err := NewSender(`{"project_id":"p","client_email":"a@b"}`, nil); err == nil {
		t.Fatal("expected error for missing private key")
	}
}

func TestSendUsesChannelIDAndConfiguredProject(t *testing.T) {
	var (
		mu       sync.Mutex
		path     string
		payload  map[string]any
		tokenURI string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/token" {
			tokenURI = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"test-access","expires_in":3600}`))
			return
		}
		path = r.URL.Path
		_ = json.Unmarshal(body, &payload)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	account := testServiceAccountJSON(t, "service-account-project", srv.URL+"/token")
	sender, err := NewSender(account, srv.Client(), "configured-project")
	if err != nil {
		t.Fatalf("NewSender: %v", err)
	}
	sender.endpoint = srv.URL + "/fcm"

	results := sender.Send(context.Background(), []string{"device-token"}, Notification{
		Title: "Race results",
		Body:  "Round finalized",
		Data:  map[string]string{"type": "round_final"},
	})
	if len(results) != 1 || !results[0].OK() {
		t.Fatalf("Send results = %+v", results)
	}

	mu.Lock()
	defer mu.Unlock()
	if tokenURI != "/token" {
		t.Fatalf("token endpoint path = %q, want /token", tokenURI)
	}
	if path != "/fcm" {
		t.Fatalf("FCM path = %q, want /fcm", path)
	}
	message, _ := payload["message"].(map[string]any)
	if message == nil {
		t.Fatalf("payload missing message: %v", payload)
	}
	if message["token"] != "device-token" {
		t.Fatalf("token = %v, want device-token", message["token"])
	}
	android, _ := message["android"].(map[string]any)
	if android == nil {
		t.Fatalf("payload missing android: %v", payload)
	}
	if android["priority"] != "high" {
		t.Fatalf("priority = %v, want high", android["priority"])
	}
	notification, _ := android["notification"].(map[string]any)
	if notification == nil {
		t.Fatalf("android payload missing notification: %v", android)
	}
	if notification["channel_id"] != "heat_race_updates" {
		t.Fatalf("channel_id = %v, want heat_race_updates", notification["channel_id"])
	}
}
