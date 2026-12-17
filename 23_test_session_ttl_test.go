package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"heat/app"
	"heat/middleware"
)

func sessionCookieForTest(t *testing.T, rr *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, cookie := range rr.Result().Cookies() {
		if cookie.Name == "session" {
			return cookie
		}
	}
	t.Fatalf("response did not set a session cookie: Set-Cookie=%q", rr.Header().Get("Set-Cookie"))
	return nil
}

func TestPasswordLoginUsesSessionTTL(t *testing.T) {
	oldTTL := testServer.SessionTTL
	testServer.SessionTTL = 36 * time.Hour
	defer func() { testServer.SessionTTL = oldTTL }()

	username := "ttl-login-admin"
	testServer.DB.Exec("DELETE FROM admin_users WHERE username = ?", username)
	defer testServer.DB.Exec("DELETE FROM admin_users WHERE username = ?", username)
	if _, err := testServer.DB.Exec("INSERT INTO admin_users (username, password) VALUES (?, ?)", username, hashPassword("ttlpass123")); err != nil {
		t.Fatalf("seed admin: %v", err)
	}

	r := gin.New()
	r.POST("/api/login", testHandler.HandleLogin)
	body, _ := json.Marshal(map[string]any{"username": username, "password": "ttlpass123"})
	req, _ := http.NewRequest("POST", "/api/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	before := time.Now()
	r.ServeHTTP(rr, req)
	after := time.Now()
	if rr.Code != http.StatusOK {
		t.Fatalf("login = %d %s, want 200", rr.Code, rr.Body.String())
	}

	cookie := sessionCookieForTest(t, rr)
	defer testServer.DeleteSession(cookie.Value)
	if want := int((36 * time.Hour) / time.Second); cookie.MaxAge != want {
		t.Fatalf("session cookie MaxAge = %d, want %d", cookie.MaxAge, want)
	}
	testServer.SessionStoreMu.RLock()
	info, ok := testServer.SessionStore[cookie.Value]
	testServer.SessionStoreMu.RUnlock()
	if !ok {
		t.Fatal("login session missing from store")
	}
	if info.Expiry < before.Add(36*time.Hour).Unix() || info.Expiry > after.Add(36*time.Hour).Unix() {
		t.Fatalf("session expiry = %d, want now+36h", info.Expiry)
	}
	var dbExpiry int64
	if err := testServer.DB.QueryRow(`SELECT expiry FROM web_sessions WHERE id = ?`, cookie.Value).Scan(&dbExpiry); err != nil {
		t.Fatalf("read persisted session expiry: %v", err)
	}
	if dbExpiry != info.Expiry {
		t.Fatalf("db session expiry = %d, want %d", dbExpiry, info.Expiry)
	}
}

func TestResetPasswordUsesSessionTTL(t *testing.T) {
	oldTTL := testServer.SessionTTL
	testServer.SessionTTL = 72 * time.Hour
	defer func() { testServer.SessionTTL = oldTTL }()

	r := resetFlowRouter()
	email := seedResetAdmin(t)
	rr := postJSON(r, "/api/forgot-password", `{"email":"`+email+`"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("forgot-password = %d %s, want 200", rr.Code, rr.Body.String())
	}
	token := fetchResetToken(t)
	before := time.Now()
	rr = postJSON(r, "/api/reset-password", `{"token":"`+token+`","password":"newpass123"}`)
	after := time.Now()
	if rr.Code != http.StatusOK {
		t.Fatalf("reset-password = %d %s, want 200", rr.Code, rr.Body.String())
	}

	cookie := sessionCookieForTest(t, rr)
	defer testServer.DeleteSession(cookie.Value)
	if want := int((72 * time.Hour) / time.Second); cookie.MaxAge != want {
		t.Fatalf("session cookie MaxAge = %d, want %d", cookie.MaxAge, want)
	}
	testServer.SessionStoreMu.RLock()
	info, ok := testServer.SessionStore[cookie.Value]
	testServer.SessionStoreMu.RUnlock()
	if !ok {
		t.Fatal("password-reset session missing from store")
	}
	if info.Expiry < before.Add(72*time.Hour).Unix() || info.Expiry > after.Add(72*time.Hour).Unix() {
		t.Fatalf("session expiry = %d, want now+72h", info.Expiry)
	}
}

func TestAuthMiddlewareSlidesAndResolvesSQLiteSession(t *testing.T) {
	oldTTL := testServer.SessionTTL
	testServer.SessionTTL = 24 * time.Hour
	defer func() { testServer.SessionTTL = oldTTL }()

	sessionID := "slide-session-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	testServer.PutSession(sessionID, app.SessionInfo{Expiry: time.Now().Add(time.Hour).Unix()})
	defer testServer.DeleteSession(sessionID)
	// Simulate a restart: only SQLite still has the session.
	testServer.SessionStoreMu.Lock()
	delete(testServer.SessionStore, sessionID)
	testServer.SessionStoreMu.Unlock()

	r := gin.New()
	r.GET("/api/test", middleware.AuthMiddleware(testServer), func(c *gin.Context) {
		c.String(http.StatusOK, "Authorized")
	})
	req, _ := http.NewRequest("GET", "/api/test", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: sessionID})
	rr := httptest.NewRecorder()
	before := time.Now()
	r.ServeHTTP(rr, req)
	after := time.Now()
	if rr.Code != http.StatusOK {
		t.Fatalf("authenticated request = %d %s, want 200", rr.Code, rr.Body.String())
	}

	testServer.SessionStoreMu.RLock()
	cached, ok := testServer.SessionStore[sessionID]
	testServer.SessionStoreMu.RUnlock()
	if !ok {
		t.Fatal("middleware did not restore SQLite session into cache")
	}
	if cached.Expiry < before.Add(24*time.Hour).Unix() || cached.Expiry > after.Add(24*time.Hour).Unix() {
		t.Fatalf("slid session expiry = %d, want now+24h", cached.Expiry)
	}
	var dbExpiry int64
	if err := testServer.DB.QueryRow(`SELECT expiry FROM web_sessions WHERE id = ?`, sessionID).Scan(&dbExpiry); err != nil {
		t.Fatalf("read persisted session expiry: %v", err)
	}
	if dbExpiry != cached.Expiry {
		t.Fatalf("db expiry = %d, want %d", dbExpiry, cached.Expiry)
	}
}
