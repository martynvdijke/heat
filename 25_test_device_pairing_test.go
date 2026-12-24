package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"heat/app"
	"heat/handlers"
	"heat/middleware"
)

var deviceTestIPCounter atomic.Uint32

func deviceTestIP() string {
	n := deviceTestIPCounter.Add(1)
	return fmt.Sprintf("10.%d.%d.%d", 100+(n/65536)%200, (n/256)%256, n%256)
}

func deviceTestRouter() *gin.Engine {
	r := gin.New()
	r.POST("/auth/device/start", testHandler.StartDeviceAuth)
	r.POST("/auth/device/poll", testHandler.PollDeviceAuth)
	r.GET("/auth/device", testHandler.DeviceApprovalPage)
	r.POST("/auth/device/approve", middleware.CSRFMiddleware(), testHandler.ApproveDeviceAuth)
	r.POST("/auth/device/deny", middleware.CSRFMiddleware(), testHandler.DenyDeviceAuth)
	return r
}

func resetDevicePairingTest(t *testing.T) {
	t.Helper()
	testHandler.ResetDevicePairingLimits()
	if _, err := testServer.DB.Exec("DELETE FROM device_authorizations"); err != nil {
		t.Fatalf("clear device_authorizations: %v", err)
	}
	t.Cleanup(func() {
		_, _ = testServer.DB.Exec("DELETE FROM device_authorizations")
		testHandler.ResetDevicePairingLimits()
	})
}

type deviceStartResp struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

func deviceStartRequest(t *testing.T, r http.Handler, ip, deviceName string) (*httptest.ResponseRecorder, deviceStartResp) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"device_name": deviceName})
	req := httptest.NewRequest(http.MethodPost, "/auth/device/start", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "HeatTestAgent/1.0")
	req.Host = "heat.test"
	req.RemoteAddr = ip + ":1234"
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	var out deviceStartResp
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	return rr, out
}

func devicePollRequest(t *testing.T, r http.Handler, ip, deviceCode string) *httptest.ResponseRecorder {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"device_code": deviceCode})
	req := httptest.NewRequest(http.MethodPost, "/auth/device/poll", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Host = "heat.test"
	req.RemoteAddr = ip + ":1234"
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	return rr
}

func decodeDeviceJSON(t *testing.T, rr *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("invalid JSON (status %d): %v body=%q", rr.Code, err, rr.Body.String())
	}
	return out
}

type deviceAdminSession struct {
	ID        int
	Username  string
	Email     string
	SessionID string
	IP        string
	Cookie    *http.Cookie
}

func createDeviceTestAdmin(t *testing.T) deviceAdminSession {
	t.Helper()
	username := fmt.Sprintf("pair-admin-%d", time.Now().UnixNano())
	email := username + "@example.test"
	res, err := testServer.DB.Exec("INSERT INTO admin_users (username, password, email) VALUES (?, ?, ?)", username, "x", email)
	if err != nil {
		t.Fatalf("insert admin: %v", err)
	}
	id, _ := res.LastInsertId()
	ip := deviceTestIP()
	sessionID := fmt.Sprintf("pair-admin-session-%d", time.Now().UnixNano())
	testServer.PutSession(sessionID, app.SessionInfo{
		Expiry:      time.Now().Add(time.Hour).Unix(),
		IP:          ip,
		AdminUserID: int(id),
	})
	t.Cleanup(func() {
		testServer.DeleteSession(sessionID)
		_, _ = testServer.DB.Exec("DELETE FROM admin_users WHERE id = ?", id)
	})
	return deviceAdminSession{
		ID:        int(id),
		Username:  username,
		Email:     email,
		SessionID: sessionID,
		IP:        ip,
		Cookie:    &http.Cookie{Name: "session", Value: sessionID},
	}
}

var deviceCSRFPattern = regexp.MustCompile(`name="csrf_token" value="([0-9a-f]+)"`)

func deviceApprovalPageRequest(t *testing.T, r http.Handler, admin *deviceAdminSession, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "heat.test"
	req.RemoteAddr = admin.IP + ":1234"
	req.AddCookie(admin.Cookie)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	return rr
}

func deviceCSRFFromPage(t *testing.T, body string) string {
	t.Helper()
	m := deviceCSRFPattern.FindStringSubmatch(body)
	if len(m) != 2 {
		t.Fatalf("no csrf_token hidden input in approval page: %q", body)
	}
	return m[1]
}

func deviceFormPost(t *testing.T, r http.Handler, admin *deviceAdminSession, path, code, csrf string, withOrigin bool) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{}
	form.Set("code", code)
	if csrf != "" {
		form.Set("csrf_token", csrf)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if withOrigin {
		req.Header.Set("Origin", "http://heat.test")
		req.Header.Set("Referer", "http://heat.test/auth/device")
	}
	req.Host = "heat.test"
	req.RemoteAddr = admin.IP + ":1234"
	req.AddCookie(admin.Cookie)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	return rr
}

func TestDevicePairingStartCodeFormatAndNormalization(t *testing.T) {
	resetDevicePairingTest(t)
	r := deviceTestRouter()
	ip := deviceTestIP()
	rr, start := deviceStartRequest(t, r, ip, "Living room TV")
	if rr.Code != http.StatusOK {
		t.Fatalf("start status = %d, body=%s", rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if len(start.DeviceCode) != 43 {
		t.Fatalf("device_code length = %d, want 43; value=%q", len(start.DeviceCode), start.DeviceCode)
	}
	if len(start.UserCode) != 6 {
		t.Fatalf("user_code = %q, want 6 chars", start.UserCode)
	}
	for _, ch := range start.UserCode {
		if !strings.ContainsRune("ABCDEFGHJKLMNPQRSTUVWXYZ23456789", ch) {
			t.Fatalf("user_code %q contains invalid character %q", start.UserCode, ch)
		}
	}
	if start.ExpiresIn != 600 || start.Interval != 2 {
		t.Fatalf("expires_in=%d interval=%d, want 600/2", start.ExpiresIn, start.Interval)
	}
	if !strings.HasSuffix(start.VerificationURI, "/auth/device") {
		t.Fatalf("verification_uri = %q", start.VerificationURI)
	}
	if start.VerificationURIComplete != start.VerificationURI+"?code="+start.UserCode {
		t.Fatalf("verification_uri_complete = %q", start.VerificationURIComplete)
	}

	var storedUserHash, storedDeviceHash, storedIP, storedName string
	if err := testServer.DB.QueryRow(`SELECT user_code_hash, device_code_hash, ip, device_name FROM device_authorizations LIMIT 1`).
		Scan(&storedUserHash, &storedDeviceHash, &storedIP, &storedName); err != nil {
		t.Fatalf("query stored pairing row: %v", err)
	}
	if storedUserHash == start.UserCode || storedDeviceHash == start.DeviceCode {
		t.Fatal("raw device/user code must not be stored")
	}
	if len(storedUserHash) != 64 || len(storedDeviceHash) != 64 {
		t.Fatalf("stored hashes should be sha256 hex: user=%d device=%d", len(storedUserHash), len(storedDeviceHash))
	}
	if storedIP != ip {
		t.Fatalf("stored ip = %q, want %q", storedIP, ip)
	}
	if storedName != "Living room TV" {
		t.Fatalf("stored device_name = %q", storedName)
	}

	t.Run("normalization", func(t *testing.T) {
		cases := map[string]string{
			"k7m-4qx":    "K7M4QX",
			" k7m 4q_x ": "K7M4QX",
			"K7M4QX":     "K7M4QX",
			"k7m4qx":     "K7M4QX",
		}
		for raw, want := range cases {
			got, ok := handlers.NormalizeDeviceUserCode(raw)
			if !ok || got != want {
				t.Errorf("NormalizeDeviceUserCode(%q) = %q,%v want %q,true", raw, got, ok, want)
			}
		}
		for _, bad := range []string{"", "K7M4Q", "K7M4QX9", "K7M4Q1", "K7M4QI", "K7M4QO", "K7M4Q0", "K7M4Q!"} {
			if got, ok := handlers.NormalizeDeviceUserCode(bad); ok {
				t.Errorf("NormalizeDeviceUserCode(%q) = %q,true; want invalid", bad, got)
			}
		}
		if got := handlers.DisplayDeviceUserCode("K7M4QX"); got != "K7M-4QX" {
			t.Errorf("DisplayDeviceUserCode = %q, want K7M-4QX", got)
		}
	})

	t.Run("defaults device name from user agent and truncates", func(t *testing.T) {
		ip2 := deviceTestIP()
		rr, _ := deviceStartRequest(t, r, ip2, "")
		if rr.Code != http.StatusOK {
			t.Fatalf("start = %d %s", rr.Code, rr.Body.String())
		}
		var name string
		if err := testServer.DB.QueryRow(`SELECT device_name FROM device_authorizations WHERE ip = ?`, ip2).Scan(&name); err != nil {
			t.Fatalf("query name: %v", err)
		}
		if name != "HeatTestAgent/1.0" {
			t.Fatalf("default device_name = %q, want user agent", name)
		}

		long := strings.Repeat("X", 250)
		ip3 := deviceTestIP()
		rr, _ = deviceStartRequest(t, r, ip3, long)
		if rr.Code != http.StatusOK {
			t.Fatalf("start long = %d %s", rr.Code, rr.Body.String())
		}
		if err := testServer.DB.QueryRow(`SELECT device_name FROM device_authorizations WHERE ip = ?`, ip3).Scan(&name); err != nil {
			t.Fatalf("query long name: %v", err)
		}
		if len([]rune(name)) != 200 {
			t.Fatalf("truncated device_name runes = %d, want 200", len([]rune(name)))
		}
	})
}

func TestDevicePairingApprovePollSingleUse(t *testing.T) {
	resetDevicePairingTest(t)
	r := deviceTestRouter()
	deviceIP := deviceTestIP()
	rr, start := deviceStartRequest(t, r, deviceIP, "Pit wall tablet")
	if rr.Code != http.StatusOK {
		t.Fatalf("start = %d %s", rr.Code, rr.Body.String())
	}

	// Pending poll.
	rr = devicePollRequest(t, r, deviceIP, start.DeviceCode)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("pending poll = %d %s", rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("Retry-After"); got != "2" {
		t.Fatalf("pending Retry-After = %q, want 2", got)
	}
	pending := decodeDeviceJSON(t, rr)
	if pending["error"] != "authorization_pending" {
		t.Fatalf("pending error = %v", pending["error"])
	}

	// Polling again immediately must slow_down.
	rr = devicePollRequest(t, r, deviceIP, start.DeviceCode)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("fast poll = %d %s", rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("Retry-After"); got != "5" {
		t.Fatalf("slow_down Retry-After = %q, want 5", got)
	}
	if got := decodeDeviceJSON(t, rr)["error"]; got != "slow_down" {
		t.Fatalf("fast poll error = %v, want slow_down", got)
	}

	// Approval page requires sign-in.
	anonReq := httptest.NewRequest(http.MethodGet, "/auth/device?code="+start.UserCode, nil)
	anonReq.Host = "heat.test"
	anonRR := httptest.NewRecorder()
	r.ServeHTTP(anonRR, anonReq)
	if anonRR.Code != http.StatusSeeOther {
		t.Fatalf("anonymous page = %d, want 303", anonRR.Code)
	}
	loc := anonRR.Header().Get("Location")
	if !strings.HasPrefix(loc, "/login.html?next=") || !strings.Contains(loc, "auth%2Fdevice") {
		t.Fatalf("anonymous redirect = %q", loc)
	}

	admin := createDeviceTestAdmin(t)
	// The page accepts the grouped uppercase display form too.
	page := deviceApprovalPageRequest(t, r, &admin, "/auth/device?code="+url.QueryEscape(handlers.DisplayDeviceUserCode(start.UserCode)))
	if page.Code != http.StatusOK {
		t.Fatalf("approval page = %d %s", page.Code, page.Body.String())
	}
	html := page.Body.String()
	if !strings.Contains(html, "Pit wall tablet") {
		t.Fatalf("approval page missing device name; body=%s", html)
	}
	if !strings.Contains(html, handlers.DisplayDeviceUserCode(start.UserCode)) {
		t.Fatalf("approval page missing display code; body=%s", html)
	}
	if !strings.Contains(html, `name="code"`) || !strings.Contains(html, `maxlength="9"`) || !strings.Contains(html, `placeholder="ABC123"`) {
		t.Fatalf("approval page missing manual code input; body=%s", html)
	}
	if !strings.Contains(html, `action="/auth/device/approve"`) || !strings.Contains(html, `action="/auth/device/deny"`) {
		t.Fatalf("approval page missing approve/deny forms")
	}
	csrf := deviceCSRFFromPage(t, html)

	// CSRF checks: missing token, wrong token, missing Origin.
	if rr := deviceFormPost(t, r, &admin, "/auth/device/approve", start.UserCode, "", true); rr.Code != http.StatusForbidden {
		t.Fatalf("approve without csrf = %d, want 403", rr.Code)
	}
	if rr := deviceFormPost(t, r, &admin, "/auth/device/approve", start.UserCode, strings.Repeat("0", 64), true); rr.Code != http.StatusForbidden {
		t.Fatalf("approve wrong csrf = %d, want 403", rr.Code)
	}
	if rr := deviceFormPost(t, r, &admin, "/auth/device/approve", start.UserCode, csrf, false); rr.Code != http.StatusForbidden {
		t.Fatalf("approve without Origin = %d, want 403", rr.Code)
	}

	// Approve with normalized (dash/space) form input.
	rr = deviceFormPost(t, r, &admin, "/auth/device/approve", strings.ToLower(handlers.DisplayDeviceUserCode(start.UserCode)), csrf, true)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("approve = %d %s", rr.Code, rr.Body.String())
	}
	if loc := rr.Header().Get("Location"); !strings.Contains(loc, "code="+start.UserCode) || !strings.Contains(loc, "status=approved") {
		t.Fatalf("approve redirect = %q", loc)
	}
	// Repeating an approval by the same user is idempotent.
	rr = deviceFormPost(t, r, &admin, "/auth/device/approve", start.UserCode, csrf, true)
	if rr.Code != http.StatusSeeOther || !strings.Contains(rr.Header().Get("Location"), "status=approved") {
		t.Fatalf("idempotent approve = %d loc=%q", rr.Code, rr.Header().Get("Location"))
	}

	// Poll succeeds once with a normal admin session bound to the device IP.
	rr = devicePollRequest(t, r, deviceIP, start.DeviceCode)
	if rr.Code != http.StatusOK {
		t.Fatalf("poll approved = %d %s", rr.Code, rr.Body.String())
	}
	if got := rr.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("poll Cache-Control = %q, want no-store", got)
	}
	resp := decodeDeviceJSON(t, rr)
	token, _ := resp["token"].(string)
	if token == "" || resp["token_type"] != "Cookie" || resp["cookie_name"] != "session" {
		t.Fatalf("approved poll response = %v", resp)
	}
	if resp["session"] != token {
		t.Fatalf("session field = %v, want token", resp["session"])
	}
	user, _ := resp["user"].(map[string]any)
	if user == nil || user["username"] != admin.Username || user["email"] != admin.Email || user["id"] != float64(admin.ID) {
		t.Fatalf("approved user = %v", resp["user"])
	}
	info, ok := testServer.LookupSession(token)
	if !ok {
		t.Fatal("issued session not found in session store")
	}
	if info.AdminUserID != admin.ID {
		t.Fatalf("session admin id = %d, want %d", info.AdminUserID, admin.ID)
	}
	if info.IP != deviceIP {
		t.Fatalf("session IP = %q, want start IP %q (not approving browser IP)", info.IP, deviceIP)
	}
	wantTTL := testServer.EffectiveSessionTTL()
	remaining := time.Until(time.Unix(info.Expiry, 0))
	if remaining < wantTTL-time.Minute || remaining > wantTTL+time.Minute {
		t.Fatalf("session TTL remaining = %v, want ~%v", remaining, wantTTL)
	}

	// The session works with the existing auth middleware from the device IP...
	authRouter := gin.New()
	authRouter.GET("/api/private", middleware.AuthMiddleware(testServer), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	authReq := httptest.NewRequest(http.MethodGet, "/api/private", nil)
	authReq.RemoteAddr = deviceIP + ":1234"
	authReq.AddCookie(&http.Cookie{Name: "session", Value: token})
	authRR := httptest.NewRecorder()
	authRouter.ServeHTTP(authRR, authReq)
	if authRR.Code != http.StatusOK {
		t.Fatalf("paired session rejected by AuthMiddleware: %d %s", authRR.Code, authRR.Body.String())
	}
	// ...but not from a different client IP.
	otherReq := httptest.NewRequest(http.MethodGet, "/api/private", nil)
	otherReq.RemoteAddr = deviceTestIP() + ":1234"
	otherReq.AddCookie(&http.Cookie{Name: "session", Value: token})
	otherRR := httptest.NewRecorder()
	authRouter.ServeHTTP(otherRR, otherReq)
	if otherRR.Code != http.StatusUnauthorized {
		t.Fatalf("paired session accepted from a different IP: %d", otherRR.Code)
	}
	defer testServer.DeleteSession(token)

	// Second poll is invalid_grant (single use).
	rr = devicePollRequest(t, r, deviceIP, start.DeviceCode)
	if rr.Code != http.StatusBadRequest || decodeDeviceJSON(t, rr)["error"] != "invalid_grant" {
		t.Fatalf("second poll = %d %s, want invalid_grant", rr.Code, rr.Body.String())
	}
	// Approval page after consumption still shows approved.
	page = deviceApprovalPageRequest(t, r, &admin, "/auth/device?code="+start.UserCode)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Approved") {
		t.Fatalf("post-consume page = %d body=%s", page.Code, page.Body.String())
	}
}

func TestDevicePairingDenyFlow(t *testing.T) {
	resetDevicePairingTest(t)
	r := deviceTestRouter()
	deviceIP := deviceTestIP()
	_, start := deviceStartRequest(t, r, deviceIP, "TV")
	admin := createDeviceTestAdmin(t)
	page := deviceApprovalPageRequest(t, r, &admin, "/auth/device?code="+start.UserCode)
	csrf := deviceCSRFFromPage(t, page.Body.String())

	rr := deviceFormPost(t, r, &admin, "/auth/device/deny", start.UserCode, csrf, true)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("deny = %d %s", rr.Code, rr.Body.String())
	}
	if loc := rr.Header().Get("Location"); !strings.Contains(loc, "status=denied") {
		t.Fatalf("deny redirect = %q", loc)
	}
	rr = devicePollRequest(t, r, deviceIP, start.DeviceCode)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("denied poll = %d %s", rr.Code, rr.Body.String())
	}
	if got := decodeDeviceJSON(t, rr)["error"]; got != "access_denied" {
		t.Fatalf("denied poll error = %v, want access_denied", got)
	}
	// Approving after deny is rejected.
	rr = deviceFormPost(t, r, &admin, "/auth/device/approve", start.UserCode, csrf, true)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("approve after deny = %d, want 400", rr.Code)
	}
	// Deny is idempotent for the same code.
	rr = deviceFormPost(t, r, &admin, "/auth/device/deny", start.UserCode, csrf, true)
	if rr.Code != http.StatusSeeOther || !strings.Contains(rr.Header().Get("Location"), "status=denied") {
		t.Fatalf("repeat deny = %d loc=%q", rr.Code, rr.Header().Get("Location"))
	}
}

func TestDevicePairingExpiryInvalidAndRateLimits(t *testing.T) {
	resetDevicePairingTest(t)
	r := deviceTestRouter()

	t.Run("unknown device code", func(t *testing.T) {
		rr := devicePollRequest(t, r, deviceTestIP(), "totally-unknown-device-code")
		if rr.Code != http.StatusBadRequest || decodeDeviceJSON(t, rr)["error"] != "invalid_grant" {
			t.Fatalf("unknown poll = %d %s, want invalid_grant", rr.Code, rr.Body.String())
		}
	})

	t.Run("expired device authorization", func(t *testing.T) {
		ip := deviceTestIP()
		_, start := deviceStartRequest(t, r, ip, "TV")
		if _, err := testServer.DB.Exec(`UPDATE device_authorizations SET expires_at = ? WHERE user_code_hash = ?`,
			time.Now().Add(-time.Minute).Unix(), hashForDeviceTest(start.UserCode)); err != nil {
			t.Fatalf("expire row: %v", err)
		}
		rr := devicePollRequest(t, r, ip, start.DeviceCode)
		if rr.Code != http.StatusBadRequest || decodeDeviceJSON(t, rr)["error"] != "expired_token" {
			t.Fatalf("expired poll = %d %s, want expired_token", rr.Code, rr.Body.String())
		}
		var count int
		testServer.DB.QueryRow(`SELECT COUNT(*) FROM device_authorizations WHERE user_code_hash = ?`, hashForDeviceTest(start.UserCode)).Scan(&count)
		if count != 0 {
			t.Fatalf("expired row not cleaned on poll: count=%d", count)
		}
	})

	t.Run("invalid approve form and unauthenticated approve", func(t *testing.T) {
		anon := httptest.NewRequest(http.MethodPost, "/auth/device/approve", strings.NewReader("code=K7M4QX"))
		anon.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		anon.Header.Set("Origin", "http://heat.test")
		anon.Host = "heat.test"
		anonRR := httptest.NewRecorder()
		r.ServeHTTP(anonRR, anon)
		if anonRR.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated approve = %d, want 401", anonRR.Code)
		}

		admin := createDeviceTestAdmin(t)
		page := deviceApprovalPageRequest(t, r, &admin, "/auth/device")
		if page.Code != http.StatusBadRequest {
			t.Fatalf("page without code = %d, want 400", page.Code)
		}
		csrf := deviceCSRFFromPage(t, page.Body.String())
		rr := deviceFormPost(t, r, &admin, "/auth/device/approve", "K7M4Q1", csrf, true)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("approve with alphabet-excluded code = %d, want 400", rr.Code)
		}
		rr = deviceFormPost(t, r, &admin, "/auth/device/approve", "ZZZZZZ", csrf, true)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("approve unknown code = %d, want 400", rr.Code)
		}
	})

	t.Run("start rate limit burst five per minute", func(t *testing.T) {
		testHandler.ResetDevicePairingLimits()
		ip := deviceTestIP()
		for i := 0; i < 5; i++ {
			rr, _ := deviceStartRequest(t, r, ip, "TV")
			if rr.Code != http.StatusOK {
				t.Fatalf("start %d = %d %s", i+1, rr.Code, rr.Body.String())
			}
		}
		rr, _ := deviceStartRequest(t, r, ip, "TV")
		if rr.Code != http.StatusTooManyRequests {
			t.Fatalf("6th start in a minute = %d, want 429", rr.Code)
		}
		testHandler.ResetDevicePairingLimits()
	})

	t.Run("poll rate limit", func(t *testing.T) {
		testHandler.ResetDevicePairingLimits()
		ip := deviceTestIP()
		for i := 0; i < 60; i++ {
			rr := devicePollRequest(t, r, ip, "unknown")
			if rr.Code == http.StatusTooManyRequests {
				t.Fatalf("poll %d unexpectedly rate limited", i+1)
			}
		}
		rr := devicePollRequest(t, r, ip, "unknown")
		if rr.Code != http.StatusTooManyRequests {
			t.Fatalf("61st poll = %d, want 429", rr.Code)
		}
		testHandler.ResetDevicePairingLimits()
	})

	t.Run("failed approve attempts rate limited per user and IP", func(t *testing.T) {
		testHandler.ResetDevicePairingLimits()
		admin := createDeviceTestAdmin(t)
		page := deviceApprovalPageRequest(t, r, &admin, "/auth/device")
		csrf := deviceCSRFFromPage(t, page.Body.String())
		for i := 0; i < 10; i++ {
			rr := deviceFormPost(t, r, &admin, "/auth/device/approve", "ZZZZZZ", csrf, true)
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("failed approve %d = %d, want 400", i+1, rr.Code)
			}
		}
		rr := deviceFormPost(t, r, &admin, "/auth/device/approve", "ZZZZZZ", csrf, true)
		if rr.Code != http.StatusTooManyRequests {
			t.Fatalf("11th failed approve = %d, want 429", rr.Code)
		}
	})
}

func hashForDeviceTest(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func TestDevicePairingRacerApproval(t *testing.T) {
	resetDevicePairingTest(t)
	r := deviceTestRouter()
	racerName := fmt.Sprintf("PAIR RACER %d", time.Now().UnixNano())
	res, err := testServer.DB.Exec(`INSERT INTO racers (name, profile_picture, car_color, car_name, points, rank) VALUES (?, '', '', '', 0, 0)`, racerName)
	if err != nil {
		t.Fatalf("insert racer: %v", err)
	}
	racerID, _ := res.LastInsertId()
	t.Cleanup(func() {
		_, _ = testServer.DB.Exec("DELETE FROM player_sessions WHERE racer_id = ?", racerID)
		_, _ = testServer.DB.Exec("DELETE FROM racers WHERE id = ?", racerID)
	})

	sessionID := fmt.Sprintf("pair-racer-session-%d", time.Now().UnixNano())
	testServer.RacerSessionsMu.Lock()
	testServer.RacerSessions[sessionID] = app.RacerSession{RacerID: int(racerID), Expiry: time.Now().Add(time.Hour).Unix(), IP: "10.250.0.1"}
	testServer.RacerSessionsMu.Unlock()
	t.Cleanup(func() {
		testServer.RacerSessionsMu.Lock()
		delete(testServer.RacerSessions, sessionID)
		testServer.RacerSessionsMu.Unlock()
	})
	racerCookie := &http.Cookie{Name: app.RacerSessionCookie, Value: sessionID}
	racerIP := deviceTestIP()

	// Racer sign-in via racer_session cookie on the approval page.
	deviceIP := deviceTestIP()
	_, start := deviceStartRequest(t, r, deviceIP, "Racer phone")
	getReq := httptest.NewRequest(http.MethodGet, "/auth/device?code="+start.UserCode, nil)
	getReq.Host = "heat.test"
	getReq.RemoteAddr = racerIP + ":1234"
	getReq.AddCookie(racerCookie)
	getRR := httptest.NewRecorder()
	r.ServeHTTP(getRR, getReq)
	if getRR.Code != http.StatusOK {
		t.Fatalf("racer approval page = %d %s", getRR.Code, getRR.Body.String())
	}
	if !strings.Contains(getRR.Body.String(), racerName) {
		t.Fatalf("racer approval page missing racer name %q", racerName)
	}
	csrf := deviceCSRFFromPage(t, getRR.Body.String())

	form := url.Values{"code": {start.UserCode}, "csrf_token": {csrf}}
	postReq := httptest.NewRequest(http.MethodPost, "/auth/device/approve", strings.NewReader(form.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postReq.Header.Set("Origin", "http://heat.test")
	postReq.Host = "heat.test"
	postReq.RemoteAddr = racerIP + ":1234"
	postReq.AddCookie(racerCookie)
	postRR := httptest.NewRecorder()
	r.ServeHTTP(postRR, postReq)
	if postRR.Code != http.StatusSeeOther {
		t.Fatalf("racer approve = %d %s", postRR.Code, postRR.Body.String())
	}

	pollRR := devicePollRequest(t, r, deviceIP, start.DeviceCode)
	if pollRR.Code != http.StatusOK {
		t.Fatalf("racer poll = %d %s", pollRR.Code, pollRR.Body.String())
	}
	resp := decodeDeviceJSON(t, pollRR)
	token, _ := resp["token"].(string)
	if token == "" || resp["token_type"] != "Bearer" {
		t.Fatalf("racer poll response = %v", resp)
	}
	if resp["racer_id"] != float64(racerID) || resp["racer_name"] != racerName {
		t.Fatalf("racer poll identity = %v / %v", resp["racer_id"], resp["racer_name"])
	}
	var storedRacerID int64
	var storedDevice, storedToken string
	if err := testServer.DB.QueryRow(`SELECT racer_id, token, device_name FROM player_sessions WHERE racer_id = ?`, racerID).
		Scan(&storedRacerID, &storedToken, &storedDevice); err != nil {
		t.Fatalf("player session not created: %v", err)
	}
	if storedToken != token || storedDevice != "Racer phone" {
		t.Fatalf("player session rows = token_match:%v device:%q", storedToken == token, storedDevice)
	}
	// Player token works with the existing validation endpoint contract.
	var racerIDFromToken int
	if err := testServer.DB.QueryRow(`SELECT racer_id FROM player_sessions WHERE token = ?`, token).Scan(&racerIDFromToken); err != nil || racerIDFromToken != int(racerID) {
		t.Fatalf("player token lookup = %d,%v", racerIDFromToken, err)
	}
}
