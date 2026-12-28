package handlers

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"

	"heat/app"
	"heat/audit"
)

// Device Pairing v1 (6-character code) constants.
const (
	deviceCodeTTLSeconds       = 600
	devicePollIntervalSeconds  = 2
	deviceSlowDownSeconds      = 5
	deviceUserCodeLen          = 6
	deviceUserCodeAlphabet     = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	devicePruneAge             = 24 * time.Hour
	deviceNameMaxRunes         = 200
	deviceApproveFailureLimit  = 10
	deviceApproveFailureWindow = 15 * time.Minute
)

// DeviceApprovalCSRF derives the hidden form token from the signed-in browser
// session. The browser CSRF middleware still checks Origin/Referer; the hidden
// token additionally binds each approval form to the signed-in session.
func DeviceApprovalCSRF(sessionID string) string {
	sum := sha256.Sum256([]byte("heat-device-approval:" + sessionID))
	return hex.EncodeToString(sum[:])
}

// NormalizeDeviceUserCode canonicalises a user-entered pairing code: uppercase,
// strip spaces, '-' and '_', then require exactly six alphabet characters.
func NormalizeDeviceUserCode(raw string) (string, bool) {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		switch r {
		case ' ', '\t', '\r', '\n', '-', '_':
			continue
		}
		if !strings.ContainsRune(deviceUserCodeAlphabet, r) {
			return "", false
		}
		b.WriteRune(r)
	}
	code := b.String()
	if len(code) != deviceUserCodeLen || !utf8.ValidString(code) {
		return "", false
	}
	return code, true
}

// DisplayDeviceUserCode formats a normalized code in its grouped K7M-4QX form
// for display only; the wire format stays six characters without a dash.
func DisplayDeviceUserCode(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	if len(code) == deviceUserCodeLen {
		return code[:3] + "-" + code[3:]
	}
	return code
}

func hashDeviceSecret(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func generateDeviceUserCode() (string, error) {
	buf := make([]byte, deviceUserCodeLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	out := make([]byte, deviceUserCodeLen)
	for i, b := range buf {
		// 256 is a multiple of 32, so the low 5 bits are uniform.
		out[i] = deviceUserCodeAlphabet[int(b)&31]
	}
	return string(out), nil
}

func generateDeviceCode() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func truncateRunes(value string, max int) string {
	if max <= 0 || utf8.RuneCountInString(value) <= max {
		return value
	}
	r := []rune(value)
	return string(r[:max])
}

func devicePublicBase(c *gin.Context, h *Handler) string {
	if base := strings.TrimRight(strings.TrimSpace(h.S.Legal.BaseURL), "/"); base != "" {
		return base
	}
	return strings.TrimRight(trmnlAbsoluteURL(c, ""), "/")
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") || strings.Contains(msg, "constraint failed")
}

// --- Rate limiting -------------------------------------------------------

func (h *Handler) initDeviceLimitMapsLocked() {
	if h.deviceStartLimits == nil {
		h.deviceStartLimits = make(map[string]*deviceStartLimiters)
	}
	if h.devicePollLimits == nil {
		h.devicePollLimits = make(map[string]*rate.Limiter)
	}
	if h.deviceApproveFails == nil {
		h.deviceApproveFails = make(map[string]*deviceFailWindow)
	}
}

// ResetDevicePairingLimits clears the per-instance pairing rate limit state.
// It exists for tests that exercise many flows from one client address.
func (h *Handler) ResetDevicePairingLimits() {
	h.deviceLimitMu.Lock()
	defer h.deviceLimitMu.Unlock()
	h.deviceStartLimits = make(map[string]*deviceStartLimiters)
	h.devicePollLimits = make(map[string]*rate.Limiter)
	h.deviceApproveFails = make(map[string]*deviceFailWindow)
}

func (h *Handler) allowDeviceStart(ip string) bool {
	h.deviceLimitMu.Lock()
	defer h.deviceLimitMu.Unlock()
	h.initDeviceLimitMapsLocked()
	if len(h.deviceStartLimits) > 4096 {
		h.deviceStartLimits = make(map[string]*deviceStartLimiters)
	}
	l, ok := h.deviceStartLimits[ip]
	if !ok {
		l = &deviceStartLimiters{
			hour:  rate.NewLimiter(rate.Every(time.Hour/10), 10),
			burst: rate.NewLimiter(rate.Every(time.Minute/5), 5),
		}
		h.deviceStartLimits[ip] = l
	}
	if !l.burst.Allow() {
		return false
	}
	return l.hour.Allow()
}

func (h *Handler) allowDevicePoll(ip string) bool {
	h.deviceLimitMu.Lock()
	defer h.deviceLimitMu.Unlock()
	h.initDeviceLimitMapsLocked()
	if len(h.devicePollLimits) > 4096 {
		h.devicePollLimits = make(map[string]*rate.Limiter)
	}
	l, ok := h.devicePollLimits[ip]
	if !ok {
		l = rate.NewLimiter(rate.Every(time.Minute/60), 60)
		h.devicePollLimits[ip] = l
	}
	return l.Allow()
}

func (h *Handler) deviceApproveBlocked(key string) bool {
	h.deviceLimitMu.Lock()
	defer h.deviceLimitMu.Unlock()
	h.initDeviceLimitMapsLocked()
	w, ok := h.deviceApproveFails[key]
	if !ok {
		return false
	}
	if time.Now().After(w.reset) {
		delete(h.deviceApproveFails, key)
		return false
	}
	return w.count >= deviceApproveFailureLimit
}

func (h *Handler) recordDeviceApproveFailure(key string) {
	h.deviceLimitMu.Lock()
	defer h.deviceLimitMu.Unlock()
	h.initDeviceLimitMapsLocked()
	now := time.Now()
	if len(h.deviceApproveFails) > 4096 {
		for k, w := range h.deviceApproveFails {
			if now.After(w.reset) {
				delete(h.deviceApproveFails, k)
			}
		}
	}
	w, ok := h.deviceApproveFails[key]
	if !ok || now.After(w.reset) {
		w = &deviceFailWindow{reset: now.Add(deviceApproveFailureWindow)}
		h.deviceApproveFails[key] = w
	}
	if w.count < deviceApproveFailureLimit {
		w.count++
	}
}

func (h *Handler) clearDeviceApproveFailures(key string) {
	h.deviceLimitMu.Lock()
	defer h.deviceLimitMu.Unlock()
	delete(h.deviceApproveFails, key)
}

// --- Storage helpers -----------------------------------------------------

type deviceAuthRecord struct {
	DeviceCodeHash string
	UserCodeHash   string
	DeviceName     string
	IP             string
	CreatedAt      int64
	ExpiresAt      int64
	UserID         sql.NullInt64
	ApproverType   string
	ApprovedAt     sql.NullInt64
	DeniedAt       sql.NullInt64
	ConsumedAt     sql.NullInt64
	LastPolledAt   sql.NullInt64
}

func (h *Handler) cleanupDeviceAuthorizations(now int64, excludeDeviceHash string) {
	if excludeDeviceHash == "" {
		_, _ = h.S.DB.Exec(`DELETE FROM device_authorizations WHERE expires_at <= ?`, now)
	} else {
		_, _ = h.S.DB.Exec(`DELETE FROM device_authorizations WHERE expires_at <= ? AND device_code_hash <> ?`, now, excludeDeviceHash)
	}
	cutoff := now - int64(devicePruneAge/time.Second)
	_, _ = h.S.DB.Exec(`DELETE FROM device_authorizations
		WHERE (consumed_at IS NOT NULL OR denied_at IS NOT NULL OR approved_at IS NOT NULL)
		AND COALESCE(consumed_at, denied_at, approved_at, created_at) < ?`, cutoff)
}

const deviceAuthColumns = `device_code_hash, user_code_hash, device_name, ip, created_at, expires_at,
	user_id, approver_type, approved_at, denied_at, consumed_at, last_polled_at`

func scanDeviceAuth(scan func(dest ...any) error) (*deviceAuthRecord, error) {
	var r deviceAuthRecord
	err := scan(&r.DeviceCodeHash, &r.UserCodeHash, &r.DeviceName, &r.IP, &r.CreatedAt, &r.ExpiresAt,
		&r.UserID, &r.ApproverType, &r.ApprovedAt, &r.DeniedAt, &r.ConsumedAt, &r.LastPolledAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (h *Handler) lookupDeviceAuthByDeviceHash(hash string) (*deviceAuthRecord, error) {
	row := h.S.DB.QueryRow(`SELECT `+deviceAuthColumns+` FROM device_authorizations WHERE device_code_hash = ?`, hash)
	return scanDeviceAuth(row.Scan)
}

func (h *Handler) lookupDeviceAuthByUserHash(hash string) (*deviceAuthRecord, error) {
	row := h.S.DB.QueryRow(`SELECT `+deviceAuthColumns+` FROM device_authorizations WHERE user_code_hash = ?`, hash)
	return scanDeviceAuth(row.Scan)
}

// --- Start / poll JSON endpoints ----------------------------------------

func writeDeviceTokenError(c *gin.Context, errorCode, description string, retryAfter int) {
	if errorCode == "authorization_pending" || errorCode == "slow_down" || errorCode == "expired_token" || errorCode == "access_denied" || errorCode == "invalid_grant" {
		if retryAfter > 0 {
			c.Header("Retry-After", itoa(retryAfter))
		}
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
			"error":             errorCode,
			"error_description": description,
		})
		return
	}
	c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": errorCode, "error_description": description})
}

func itoa(v int) string {
	// small non-negative integers only
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

func decodeDeviceJSON(c *gin.Context, dst any, optional bool) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<16)
	err := json.NewDecoder(c.Request.Body).Decode(dst)
	if errors.Is(err, io.EOF) && optional {
		return nil
	}
	return err
}

func (h *Handler) deviceNameFromRequest(raw string, c *gin.Context) string {
	name := strings.TrimSpace(raw)
	if name == "" {
		name = strings.TrimSpace(c.GetHeader("User-Agent"))
	}
	if name == "" {
		name = strings.TrimSpace(c.Request.Host)
	}
	if name == "" {
		name = "Device"
	}
	return truncateRunes(name, deviceNameMaxRunes)
}

// StartDeviceAuth creates a pending pairing request. It is public JSON: no
// cookie auth, no CSRF middleware, and Cache-Control: no-store.
func (h *Handler) StartDeviceAuth(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ip := c.ClientIP()
	if !h.allowDeviceStart(ip) {
		c.Header("Retry-After", "60")
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
			"error":             "rate_limited",
			"error_description": "Too many pairing requests. Try again later.",
		})
		return
	}
	var body struct {
		DeviceName string `json:"device_name"`
	}
	if err := decodeDeviceJSON(c, &body, true); err != nil {
		writeDeviceTokenError(c, "invalid_request", "The request body must be a JSON object.", 0)
		return
	}
	deviceName := h.deviceNameFromRequest(body.DeviceName, c)
	now := time.Now().UTC().Unix()
	h.cleanupDeviceAuthorizations(now, "")

	base := devicePublicBase(c, h)
	verificationURI := base + "/auth/device"

	var userCode, deviceCode string
	var deviceHash, userHash string
	for attempt := 0; attempt < 3; attempt++ {
		var err error
		deviceCode, err = generateDeviceCode()
		if err != nil {
			internalError(c, err)
			return
		}
		userCode, err = generateDeviceUserCode()
		if err != nil {
			internalError(c, err)
			return
		}
		deviceHash = hashDeviceSecret(deviceCode)
		userHash = hashDeviceSecret(userCode)
		_, err = h.S.DB.Exec(`INSERT INTO device_authorizations
			(device_code_hash, user_code_hash, device_name, ip, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			deviceHash, userHash, deviceName, ip, now, now+deviceCodeTTLSeconds)
		if err == nil {
			audit.Log(c, h.S.DB, audit.Event{
				Action:     "auth.device.start",
				EntityType: "device_authorization",
				Summary:    "device pairing started (" + deviceName + ")",
				Metadata:   map[string]any{"device_name": deviceName},
			})
			c.JSON(http.StatusOK, gin.H{
				"device_code":               deviceCode,
				"user_code":                 userCode,
				"verification_uri":          verificationURI,
				"verification_uri_complete": verificationURI + "?code=" + url.QueryEscape(userCode),
				"expires_in":                deviceCodeTTLSeconds,
				"interval":                  devicePollIntervalSeconds,
			})
			return
		}
		if isUniqueConstraintError(err) {
			continue
		}
		internalError(c, err)
		return
	}
	internalError(c, errors.New("could not allocate a unique device user code"))
}

// PollDeviceAuth is the public JSON endpoint the device polls until the
// signed-in browser approves or denies the request.
func (h *Handler) PollDeviceAuth(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if !h.allowDevicePoll(c.ClientIP()) {
		c.Header("Retry-After", "60")
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
			"error":             "rate_limited",
			"error_description": "Too many pairing status requests. Try again later.",
		})
		return
	}
	var body struct {
		DeviceCode string `json:"device_code"`
	}
	if err := decodeDeviceJSON(c, &body, false); err != nil {
		writeDeviceTokenError(c, "invalid_request", "The request body must be a JSON object.", 0)
		return
	}
	deviceCode := strings.TrimSpace(body.DeviceCode)
	if deviceCode == "" || len(deviceCode) > 256 {
		writeDeviceTokenError(c, "invalid_grant", "This sign-in request is invalid or was already used.", 0)
		return
	}
	hash := hashDeviceSecret(deviceCode)
	now := time.Now().UTC().Unix()
	h.cleanupDeviceAuthorizations(now, hash)

	row, err := h.lookupDeviceAuthByDeviceHash(hash)
	if errors.Is(err, sql.ErrNoRows) {
		writeDeviceTokenError(c, "invalid_grant", "This sign-in request is invalid or was already used.", 0)
		return
	}
	if err != nil {
		internalError(c, err)
		return
	}
	if row.ConsumedAt.Valid {
		writeDeviceTokenError(c, "invalid_grant", "This sign-in request is invalid or was already used.", 0)
		return
	}
	if row.ExpiresAt <= now {
		_, _ = h.S.DB.Exec(`DELETE FROM device_authorizations WHERE device_code_hash = ?`, hash)
		writeDeviceTokenError(c, "expired_token", "This sign-in request has expired. Start again.", 0)
		return
	}
	if row.DeniedAt.Valid {
		writeDeviceTokenError(c, "access_denied", "The sign-in request was denied.", 0)
		return
	}
	if row.ApprovedAt.Valid && row.UserID.Valid && row.UserID.Int64 > 0 {
		h.finishApprovedDevicePoll(c, row, now)
		return
	}

	// Pending: claim a poll slot atomically so rapid polling gets slow_down.
	res, err := h.S.DB.Exec(`UPDATE device_authorizations SET last_polled_at = ?
		WHERE device_code_hash = ?
		  AND user_id IS NULL AND approved_at IS NULL AND denied_at IS NULL AND consumed_at IS NULL
		  AND expires_at > ?
		  AND (last_polled_at IS NULL OR last_polled_at <= ?)`,
		now, hash, now, now-devicePollIntervalSeconds)
	if err != nil {
		internalError(c, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 1 {
		writeDeviceTokenError(c, "authorization_pending", "Waiting for approval in the browser.", devicePollIntervalSeconds)
		return
	}
	// The row may have been approved between our read and the claim attempt.
	fresh, err := h.lookupDeviceAuthByDeviceHash(hash)
	if err == nil {
		if fresh.ConsumedAt.Valid {
			writeDeviceTokenError(c, "invalid_grant", "This sign-in request is invalid or was already used.", 0)
			return
		}
		if fresh.ExpiresAt <= now {
			_, _ = h.S.DB.Exec(`DELETE FROM device_authorizations WHERE device_code_hash = ?`, hash)
			writeDeviceTokenError(c, "expired_token", "This sign-in request has expired. Start again.", 0)
			return
		}
		if fresh.DeniedAt.Valid {
			writeDeviceTokenError(c, "access_denied", "The sign-in request was denied.", 0)
			return
		}
		if fresh.ApprovedAt.Valid && fresh.UserID.Valid && fresh.UserID.Int64 > 0 {
			h.finishApprovedDevicePoll(c, fresh, now)
			return
		}
	}
	writeDeviceTokenError(c, "slow_down", "Poll less frequently.", deviceSlowDownSeconds)
}

// finishApprovedDevicePoll consumes an approved request exactly once and
// issues the normal session cookie or player token for the device.
func (h *Handler) finishApprovedDevicePoll(c *gin.Context, row *deviceAuthRecord, now int64) {
	userID := int(row.UserID.Int64)
	var user gin.H
	var racerName string
	switch row.ApproverType {
	case "admin":
		var username, email string
		if err := h.S.DB.QueryRow(`SELECT username, COALESCE(email, '') FROM admin_users WHERE id = ?`, userID).Scan(&username, &email); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeDeviceTokenError(c, "access_denied", "The approving account is no longer available.", 0)
				return
			}
			internalError(c, err)
			return
		}
		user = gin.H{"id": userID, "name": username, "username": username, "email": email, "role": "race_director"}
	case "racer":
		var email string
		if err := h.S.DB.QueryRow(`SELECT name FROM racers WHERE id = ?`, userID).Scan(&racerName); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeDeviceTokenError(c, "access_denied", "The approving racer is no longer available.", 0)
				return
			}
			internalError(c, err)
			return
		}
		_ = h.S.DB.QueryRow(`SELECT email FROM racer_emails WHERE racer_id = ? ORDER BY id LIMIT 1`, userID).Scan(&email)
		user = gin.H{"id": userID, "name": racerName, "username": racerName, "email": email, "role": "racer"}
	default:
		writeDeviceTokenError(c, "access_denied", "The approving account is not recognized.", 0)
		return
	}

	res, err := h.S.DB.Exec(`UPDATE device_authorizations SET consumed_at = ?
		WHERE device_code_hash = ?
		  AND user_id IS NOT NULL AND approved_at IS NOT NULL AND denied_at IS NULL
		  AND consumed_at IS NULL AND expires_at > ?`,
		now, row.DeviceCodeHash, now)
	if err != nil {
		internalError(c, err)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		// Someone else consumed it, it was denied, or it expired. Inspect the
		// row to return the most accurate protocol error.
		fresh, err := h.lookupDeviceAuthByDeviceHash(row.DeviceCodeHash)
		if err != nil {
			writeDeviceTokenError(c, "invalid_grant", "This sign-in request is invalid or was already used.", 0)
			return
		}
		switch {
		case fresh.ConsumedAt.Valid:
			writeDeviceTokenError(c, "invalid_grant", "This sign-in request is invalid or was already used.", 0)
		case fresh.DeniedAt.Valid:
			writeDeviceTokenError(c, "access_denied", "The sign-in request was denied.", 0)
		case fresh.ExpiresAt <= now:
			writeDeviceTokenError(c, "expired_token", "This sign-in request has expired. Start again.", 0)
		default:
			writeDeviceTokenError(c, "invalid_grant", "This sign-in request is invalid or was already used.", 0)
		}
		return
	}

	switch row.ApproverType {
	case "admin":
		sessionID := generateSessionID()
		if sessionID == "" {
			internalError(c, errors.New("could not generate session id"))
			return
		}
		ttl := h.S.EffectiveSessionTTL()
		if ttl <= 0 {
			ttl = app.DefaultSessionTTL
		}
		// Bind the session to the IP that started the pairing (the device),
		// not the approving browser, and use the same same-client-IP check as
		// every other session.
		h.S.PutSession(sessionID, app.SessionInfo{
			Expiry:      time.Now().Add(ttl).Unix(),
			IP:          row.IP,
			AdminUserID: userID,
		})
		c.JSON(http.StatusOK, gin.H{
			"token":       sessionID,
			"token_type":  "Cookie",
			"cookie_name": "session",
			"session":     sessionID,
			"expires_in":  int(ttl / time.Second),
			"user":        user,
		})
	case "racer":
		token := generateToken()
		if token == "" {
			internalError(c, errors.New("could not generate player token"))
			return
		}
		_, err := h.S.DB.Exec(`INSERT INTO player_sessions (racer_id, token, device_name, last_seen, created_at)
			VALUES (?, ?, ?, datetime('now'), datetime('now'))
			ON CONFLICT(racer_id) DO UPDATE SET token = excluded.token, device_name = excluded.device_name, last_seen = datetime('now')`,
			userID, token, row.DeviceName)
		if err != nil {
			internalError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"token":      token,
			"token_type": "Bearer",
			"racer_id":   userID,
			"racer_name": racerName,
			"user":       user,
		})
	}
}

// --- Browser approval page ----------------------------------------------

type deviceApprover struct {
	Type      string // "admin" or "racer"
	ID        int
	Username  string
	Name      string
	Email     string
	Role      string
	SessionID string
}

func (h *Handler) currentDeviceApprover(c *gin.Context) (*deviceApprover, bool) {
	if cookie, err := c.Request.Cookie("session"); err == nil && cookie.Value != "" {
		if info, ok := h.S.LookupSession(cookie.Value); ok &&
			time.Now().Unix() <= info.Expiry &&
			app.SameClientIP(info.IP, c.ClientIP()) &&
			info.AdminUserID > 0 {
			var a deviceApprover
			a.Type = "admin"
			a.ID = info.AdminUserID
			a.Role = "race_director"
			a.SessionID = cookie.Value
			if err := h.S.DB.QueryRow(`SELECT id, username, COALESCE(email, '') FROM admin_users WHERE id = ?`, info.AdminUserID).
				Scan(&a.ID, &a.Username, &a.Email); err == nil && a.ID > 0 {
				a.Name = a.Username
				return &a, true
			}
		}
	}
	if cookie, err := c.Request.Cookie(app.RacerSessionCookie); err == nil && cookie.Value != "" {
		h.S.RacerSessionsMu.RLock()
		info, ok := h.S.RacerSessions[cookie.Value]
		h.S.RacerSessionsMu.RUnlock()
		if ok && time.Now().Unix() <= info.Expiry && info.RacerID > 0 {
			var a deviceApprover
			a.Type = "racer"
			a.ID = info.RacerID
			a.Role = "racer"
			a.SessionID = cookie.Value
			if err := h.S.DB.QueryRow(`SELECT name FROM racers WHERE id = ?`, info.RacerID).Scan(&a.Name); err == nil {
				a.Username = a.Name
				_ = h.S.DB.QueryRow(`SELECT email FROM racer_emails WHERE racer_id = ? ORDER BY id LIMIT 1`, info.RacerID).Scan(&a.Email)
				return &a, true
			}
		}
	}
	return nil, false
}

func (h *Handler) approveRateKey(a *deviceApprover, ip string) string {
	return a.Type + ":" + itoa(a.ID) + "|" + ip
}

type devicePageView struct {
	State       string // pending, approved, denied, expired, invalid
	Code        string // normalized six-character code, when known
	DisplayCode string
	FormCode    string
	DeviceName  string
	IP          string
	CreatedAt   string
	Message     string
	CSRF        string
	SignedInAs  string
}

var deviceApprovalTemplate = template.Must(template.New("device").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Approve sign-in · HEAT</title>
<style>
  :root { color-scheme: dark; }
  * { box-sizing: border-box; }
  body { margin: 0; min-height: 100vh; display: grid; place-items: center; padding: 24px 16px;
    background: radial-gradient(circle at 50% 0%, #1a1f2e 0%, #080a0f 72%); color: #f1f2f6;
    font-family: system-ui, -apple-system, "Segoe UI", sans-serif; }
  main { width: min(460px, 100%); padding: 26px 22px; background: #131722;
    border: 1px solid #1e2a3a; border-radius: 16px; box-shadow: 0 18px 50px rgba(0,0,0,.45); }
  .brand { display: flex; align-items: center; gap: 10px; margin-bottom: 18px; }
  .mark { width: 34px; height: 34px; border-radius: 9px; background: #ff3d2e; display: grid; place-items: center; font-weight: 900; color: #fff; }
  .brand strong { letter-spacing: 2px; font-size: 14px; }
  h1 { margin: 0 0 8px; font-size: 22px; letter-spacing: .3px; }
  p { margin: 0 0 12px; color: #9aa3b8; font-size: 14px; line-height: 1.5; }
  .code { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 34px;
    font-weight: 800; letter-spacing: 6px; text-align: center; padding: 14px 8px; margin: 14px 0;
    background: #0c1018; border: 1px solid #223047; border-radius: 12px; color: #fff; }
  dl { display: grid; grid-template-columns: auto 1fr; gap: 6px 14px; margin: 14px 0; font-size: 13px; }
  dt { color: #7a8499; } dd { margin: 0; color: #e6e9f0; word-break: break-word; }
  label { display: block; font-size: 11px; font-weight: 800; letter-spacing: 1.2px; color: #9aa3b8; margin: 14px 0 6px; text-transform: uppercase; }
  input[type="text"] { width: 100%; padding: 12px 12px; font-size: 20px; letter-spacing: 3px; text-transform: uppercase;
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; color: #fff; background: #0c1018;
    border: 1px solid #2a3a52; border-radius: 10px; outline: none; }
  input[type="text"]:focus { border-color: #ff3d2e; }
  button { width: 100%; margin-top: 10px; padding: 12px 14px; border-radius: 10px; border: 1px solid transparent;
    font-weight: 800; font-size: 12px; letter-spacing: 1.2px; cursor: pointer; }
  .approve { background: #ff3d2e; color: #fff; }
  .deny { background: transparent; color: #ff8b82; border-color: #3a2727; }
  .status { padding: 10px 12px; border-radius: 10px; font-size: 13px; margin: 12px 0; border: 1px solid #223047; background: #0d121b; color: #c7d0e0; }
  .status.approved { border-color: rgba(0,230,118,.35); color: #00e676; background: rgba(0,230,118,.08); }
  .status.denied, .status.invalid, .status.expired { border-color: rgba(255,90,90,.35); color: #ff8b82; background: rgba(255,90,90,.08); }
  .fine { font-size: 11px; color: #7a8499; margin-top: 14px; }
  .signed { font-size: 12px; color: #9aa3b8; margin-bottom: 12px; }
</style>
</head>
<body>
<main>
  <div class="brand"><span class="mark">H</span><strong>HEAT · RACE CONTROL</strong></div>
  <h1>Approve device sign-in</h1>
  {{if .SignedInAs}}<p class="signed">Signed in as <strong>{{.SignedInAs}}</strong></p>{{end}}
  {{if eq .State "pending"}}
    <p>Check that the code below matches the one shown in the HEAT app. Only approve if you started this sign-in on your own device.</p>
    <div class="code">{{.DisplayCode}}</div>
    <dl>
      {{if .DeviceName}}<dt>Device</dt><dd>{{.DeviceName}}</dd>{{end}}
      {{if .IP}}<dt>Requesting IP</dt><dd>{{.IP}}</dd>{{end}}
      {{if .CreatedAt}}<dt>Requested</dt><dd>{{.CreatedAt}} UTC</dd>{{end}}
    </dl>
    <p>Approving signs the HEAT app into this account for up to 90 days of activity. You can sign it out from Settings at any time.</p>
  {{else if eq .State "approved"}}
    <div class="status approved">Approved — you're signed in. Return to the HEAT app; this tab can be closed.</div>
  {{else if eq .State "denied"}}
    <div class="status denied">Sign-in cancelled. Nothing was approved; you can close this tab and start again from the app.</div>
  {{else if eq .State "expired"}}
    <div class="status expired">{{if .Message}}{{.Message}}{{else}}This sign-in request has expired. Start again from the HEAT app.{{end}}</div>
  {{else}}
    <div class="status invalid">{{if .Message}}{{.Message}}{{else}}This sign-in code is not valid. Check the code shown in the app and try again.{{end}}</div>
  {{end}}

  <form method="post" action="/auth/device/approve">
    <input type="hidden" name="csrf_token" value="{{.CSRF}}">
    <label for="approve-code">Code from the app</label>
    <input id="approve-code" name="code" type="text" maxlength="9" autocomplete="off" autocapitalize="characters" spellcheck="false" placeholder="ABC123" value="{{.FormCode}}" required>
    <button class="approve" type="submit">APPROVE SIGN-IN</button>
  </form>
  <form method="post" action="/auth/device/deny">
    <input type="hidden" name="csrf_token" value="{{.CSRF}}">
    <label for="deny-code">Code to cancel</label>
    <input id="deny-code" name="code" type="text" maxlength="9" autocomplete="off" autocapitalize="characters" spellcheck="false" placeholder="ABC123" value="{{.FormCode}}" required>
    <button class="deny" type="submit">CANCEL SIGN-IN</button>
  </form>
  <p class="fine">Never approve a sign-in you did not start. The code expires in 10 minutes and works once.</p>
</main>
</body>
</html>`))

func (h *Handler) renderDevicePage(c *gin.Context, status int, view devicePageView) {
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Type", "text/html; charset=utf-8")
	var buf bytes.Buffer
	if err := deviceApprovalTemplate.Execute(&buf, view); err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	c.Data(status, "text/html; charset=utf-8", buf.Bytes())
}

func deviceApproverLabel(a *deviceApprover) string {
	if a == nil {
		return ""
	}
	if a.Email != "" {
		return a.Name + " (" + a.Email + ")"
	}
	return a.Name
}

func validDeviceFormCSRF(c *gin.Context, sessionID string) bool {
	got := strings.TrimSpace(c.PostForm("csrf_token"))
	if got == "" {
		return false
	}
	want := DeviceApprovalCSRF(sessionID)
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// DeviceApprovalPage renders the browser approval page. It requires an
// existing signed-in session (admin or racer) and sends sign-in-less visitors
// to the normal login with this page preserved as the next target.
func (h *Handler) DeviceApprovalPage(c *gin.Context) {
	approver, ok := h.currentDeviceApprover(c)
	if !ok {
		next := url.QueryEscape(c.Request.URL.RequestURI())
		c.Redirect(http.StatusSeeOther, "/login.html?next="+next)
		return
	}
	now := time.Now().UTC().Unix()
	view := devicePageView{
		State:      "invalid",
		CSRF:       DeviceApprovalCSRF(approver.SessionID),
		SignedInAs: deviceApproverLabel(approver),
	}
	rawCode := strings.TrimSpace(c.Query("code"))
	statusParam := strings.ToLower(strings.TrimSpace(c.Query("status")))
	if rawCode == "" {
		if statusParam == "denied" {
			view.State = "denied"
			h.renderDevicePage(c, http.StatusOK, view)
			return
		}
		if statusParam == "approved" {
			view.State = "approved"
			h.renderDevicePage(c, http.StatusOK, view)
			return
		}
		view.Message = "Enter the six-character code shown in the HEAT app."
		h.renderDevicePage(c, http.StatusBadRequest, view)
		return
	}
	view.FormCode = truncateRunes(rawCode, 9)
	code, valid := NormalizeDeviceUserCode(rawCode)
	if !valid {
		view.Message = "That sign-in code is not valid. Codes have six characters from the letters and numbers shown in the app."
		h.renderDevicePage(c, http.StatusBadRequest, view)
		return
	}
	view.Code = code
	view.DisplayCode = DisplayDeviceUserCode(code)
	view.FormCode = code

	userHash := hashDeviceSecret(code)
	row, err := h.lookupDeviceAuthByUserHash(userHash)
	if errors.Is(err, sql.ErrNoRows) {
		view.Message = "That sign-in code is not valid. It may have expired, been cancelled, or been typed incorrectly."
		h.renderDevicePage(c, http.StatusBadRequest, view)
		return
	}
	if err != nil {
		internalError(c, err)
		return
	}
	view.DeviceName = row.DeviceName
	view.IP = row.IP
	if row.CreatedAt > 0 {
		view.CreatedAt = time.Unix(row.CreatedAt, 0).UTC().Format("2006-01-02 15:04:05")
	}
	switch {
	case row.ExpiresAt <= now:
		view.State = "expired"
		view.Message = "This sign-in request has expired. Start again from the HEAT app."
		h.renderDevicePage(c, http.StatusBadRequest, view)
	case row.DeniedAt.Valid || statusParam == "denied":
		view.State = "denied"
		h.renderDevicePage(c, http.StatusOK, view)
	case row.ApprovedAt.Valid && row.UserID.Valid && row.UserID.Int64 > 0:
		view.State = "approved"
		h.renderDevicePage(c, http.StatusOK, view)
	default:
		view.State = "pending"
		h.renderDevicePage(c, http.StatusOK, view)
	}
}

// ApproveDeviceAuth binds a pending pairing request to the signed-in user.
// Same-origin CSRF middleware plus the hidden session-bound form token guard
// the POST; repeating an approval by the same user is idempotent.
func (h *Handler) ApproveDeviceAuth(c *gin.Context) {
	approver, ok := h.currentDeviceApprover(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Sign in to approve this device"})
		return
	}
	now := time.Now().UTC().Unix()
	key := h.approveRateKey(approver, c.ClientIP())
	if h.deviceApproveBlocked(key) {
		view := devicePageView{
			State:      "invalid",
			CSRF:       DeviceApprovalCSRF(approver.SessionID),
			SignedInAs: deviceApproverLabel(approver),
			Message:    "Too many failed approval attempts. Wait a few minutes and try again.",
		}
		view.FormCode = truncateRunes(strings.TrimSpace(c.PostForm("code")), 9)
		h.renderDevicePage(c, http.StatusTooManyRequests, view)
		return
	}
	if !validDeviceFormCSRF(c, approver.SessionID) {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Invalid or missing CSRF token"})
		return
	}
	rawCode := strings.TrimSpace(c.PostForm("code"))
	view := devicePageView{
		State:      "invalid",
		FormCode:   truncateRunes(rawCode, 9),
		CSRF:       DeviceApprovalCSRF(approver.SessionID),
		SignedInAs: deviceApproverLabel(approver),
	}
	code, valid := NormalizeDeviceUserCode(rawCode)
	if !valid {
		h.recordDeviceApproveFailure(key)
		view.Message = "That sign-in code is not valid. Enter the six characters shown in the app."
		h.renderDevicePage(c, http.StatusBadRequest, view)
		return
	}
	view.Code = code
	view.DisplayCode = DisplayDeviceUserCode(code)
	view.FormCode = code
	userHash := hashDeviceSecret(code)

	res, err := h.S.DB.Exec(`UPDATE device_authorizations SET user_id = ?, approver_type = ?, approved_at = ?
		WHERE user_code_hash = ?
		  AND user_id IS NULL AND approved_at IS NULL AND denied_at IS NULL AND consumed_at IS NULL
		  AND expires_at > ?`,
		approver.ID, approver.Type, now, userHash, now)
	if err != nil {
		internalError(c, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 1 {
		h.clearDeviceApproveFailures(key)
		audit.Log(c, h.S.DB, audit.Event{
			Action:     "auth.device.approve",
			EntityType: "device_authorization",
			Summary:    actorLabel(audit.ActorFromContext(c)) + " approved a device pairing request",
			Metadata:   map[string]any{"approver_type": approver.Type, "approver_id": approver.ID},
		})
		c.Redirect(http.StatusSeeOther, "/auth/device?code="+url.QueryEscape(code)+"&status=approved")
		return
	}

	row, err := h.lookupDeviceAuthByUserHash(userHash)
	if errors.Is(err, sql.ErrNoRows) {
		h.recordDeviceApproveFailure(key)
		view.Message = "This sign-in code is not valid. It may have expired, been cancelled, or been typed incorrectly."
		h.renderDevicePage(c, http.StatusBadRequest, view)
		return
	}
	if err != nil {
		internalError(c, err)
		return
	}
	view.DeviceName = row.DeviceName
	view.IP = row.IP
	if row.CreatedAt > 0 {
		view.CreatedAt = time.Unix(row.CreatedAt, 0).UTC().Format("2006-01-02 15:04:05")
	}
	if row.ExpiresAt <= now {
		view.State = "expired"
		view.Message = "This sign-in request has expired. Start again from the HEAT app."
		h.recordDeviceApproveFailure(key)
		h.renderDevicePage(c, http.StatusBadRequest, view)
		return
	}
	if row.ApprovedAt.Valid && row.UserID.Valid && row.UserID.Int64 == int64(approver.ID) && row.ApproverType == approver.Type {
		// Idempotent: the same signed-in user approving again sees success.
		h.clearDeviceApproveFailures(key)
		c.Redirect(http.StatusSeeOther, "/auth/device?code="+url.QueryEscape(code)+"&status=approved")
		return
	}
	h.recordDeviceApproveFailure(key)
	if row.DeniedAt.Valid {
		view.State = "invalid"
		view.Message = "This sign-in request was already cancelled. Start again from the HEAT app."
	} else if row.ApprovedAt.Valid {
		view.State = "invalid"
		view.Message = "This sign-in request was already approved by another account."
	} else {
		view.State = "invalid"
		view.Message = "This sign-in request can no longer be approved. Start again from the HEAT app."
	}
	h.renderDevicePage(c, http.StatusBadRequest, view)
}

// DenyDeviceAuth cancels a pending pairing request. Requests already approved
// or consumed cannot be denied.
func (h *Handler) DenyDeviceAuth(c *gin.Context) {
	approver, ok := h.currentDeviceApprover(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Sign in to cancel this device request"})
		return
	}
	if !validDeviceFormCSRF(c, approver.SessionID) {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Invalid or missing CSRF token"})
		return
	}
	now := time.Now().UTC().Unix()
	rawCode := strings.TrimSpace(c.PostForm("code"))
	view := devicePageView{
		State:      "invalid",
		FormCode:   truncateRunes(rawCode, 9),
		CSRF:       DeviceApprovalCSRF(approver.SessionID),
		SignedInAs: deviceApproverLabel(approver),
	}
	code, valid := NormalizeDeviceUserCode(rawCode)
	if !valid {
		view.Message = "That sign-in code is not valid. Enter the six characters shown in the app."
		h.renderDevicePage(c, http.StatusBadRequest, view)
		return
	}
	view.Code = code
	view.DisplayCode = DisplayDeviceUserCode(code)
	view.FormCode = code
	userHash := hashDeviceSecret(code)

	res, err := h.S.DB.Exec(`UPDATE device_authorizations SET denied_at = ?
		WHERE user_code_hash = ?
		  AND approved_at IS NULL AND consumed_at IS NULL AND denied_at IS NULL
		  AND expires_at > ?`,
		now, userHash, now)
	if err != nil {
		internalError(c, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 1 {
		audit.Log(c, h.S.DB, audit.Event{
			Action:     "auth.device.deny",
			EntityType: "device_authorization",
			Summary:    actorLabel(audit.ActorFromContext(c)) + " denied a device pairing request",
			Metadata:   map[string]any{"approver_type": approver.Type, "approver_id": approver.ID},
		})
		c.Redirect(http.StatusSeeOther, "/auth/device?code="+url.QueryEscape(code)+"&status=denied")
		return
	}
	row, err := h.lookupDeviceAuthByUserHash(userHash)
	if errors.Is(err, sql.ErrNoRows) {
		view.Message = "This sign-in code is not valid. It may have expired or been typed incorrectly."
		h.renderDevicePage(c, http.StatusBadRequest, view)
		return
	}
	if err != nil {
		internalError(c, err)
		return
	}
	view.DeviceName = row.DeviceName
	view.IP = row.IP
	if row.ExpiresAt <= now {
		view.State = "expired"
		view.Message = "This sign-in request has expired. Start again from the HEAT app."
		h.renderDevicePage(c, http.StatusBadRequest, view)
		return
	}
	if row.DeniedAt.Valid {
		c.Redirect(http.StatusSeeOther, "/auth/device?code="+url.QueryEscape(code)+"&status=denied")
		return
	}
	view.State = "invalid"
	view.Message = "This sign-in request was already approved and can no longer be cancelled."
	h.renderDevicePage(c, http.StatusBadRequest, view)
}
