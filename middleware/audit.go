package middleware

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"heat/app"
	"heat/audit"
)

// AuditMiddleware resolves the request actor before handlers run and writes a
// generic fallback audit row after the response for every state-changing
// request that did not record a richer explicit event. Handlers call
// audit.Log, which marks the request so the fallback skips it.
func AuditMiddleware(s *app.Server) gin.HandlerFunc {
	return func(c *gin.Context) {
		audit.SetActor(c, resolveAuditActor(s, c))
		c.Next()

		path := c.Request.URL.Path
		if !audit.IsMutating(c.Request.Method) && !isStateChangingGet(path) {
			return
		}
		if audit.IsMarked(c) {
			return
		}
		if s == nil || s.DB == nil {
			return
		}
		status := c.Writer.Status()
		outcome := "success"
		switch {
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			outcome = "denied"
		case status >= 400:
			outcome = "failure"
		}
		full := c.FullPath()
		action := audit.ActionForRequest(c.Request.Method, full, path)
		route := full
		if route == "" {
			route = path
		}
		meta := map[string]any{
			"method": c.Request.Method,
			"route":  route,
		}
		if len(c.Errors) > 0 {
			meta["errors"] = c.Errors.String()
		}
		// The fallback never reads request bodies, so credentials carried in a
		// body cannot leak; headers are not copied either.
		audit.Log(c, s.DB, audit.Event{
			Action:     action,
			Summary:    c.Request.Method + " " + route + " -> " + strconv.Itoa(status),
			Metadata:   meta,
			Outcome:    outcome,
			HTTPStatus: status,
		})
	}
}

func isStateChangingGet(path string) bool {
	switch path {
	case "/api/auth/oidc/callback", "/api/auth/oidc/logout", "/api/admin/backup":
		return true
	}
	return false
}

// resolveAuditActor snapshots the identity from any credential the request
// carries. Snapshots are written per event, so later renames/deletions do not
// rewrite history.
func resolveAuditActor(s *app.Server, c *gin.Context) audit.Actor {
	anon := audit.Actor{Type: "anonymous", AuthMethod: "none"}
	if s == nil || c.Request == nil {
		return anon
	}

	// Admin web session ("session" cookie).
	for _, cookie := range c.Request.Cookies() {
		if cookie.Name != "session" || cookie.Value == "" {
			continue
		}
		info, ok := s.LookupSession(cookie.Value)
		if !ok || time.Now().Unix() > info.Expiry {
			break
		}
		a := audit.Actor{Type: "admin", ID: strconv.Itoa(info.AdminUserID), Role: "admin", AuthMethod: "session"}
		if s.DB != nil && info.AdminUserID > 0 {
			var username, email, method string
			if err := s.DB.QueryRow("SELECT username, COALESCE(email,''), COALESCE(auth_method,'') FROM admin_users WHERE id = ?", info.AdminUserID).
				Scan(&username, &email, &method); err == nil {
				a.Username = username
				if method == "oidc" {
					a.AuthMethod = "oidc"
				}
			}
		}
		return a
	}

	// Racer website session.
	for _, cookie := range c.Request.Cookies() {
		if cookie.Name != app.RacerSessionCookie || cookie.Value == "" {
			continue
		}
		s.RacerSessionsMu.RLock()
		info, ok := s.RacerSessions[cookie.Value]
		s.RacerSessionsMu.RUnlock()
		if ok && time.Now().Unix() <= info.Expiry {
			return racerActor(s, info.RacerID, "session")
		}
		break
	}

	// Player device token (native app).
	if token := strings.TrimSpace(c.GetHeader("X-Player-Token")); token != "" && s.DB != nil {
		var racerID int
		if err := s.DB.QueryRow("SELECT racer_id FROM player_sessions WHERE token = ?", token).Scan(&racerID); err == nil && racerID > 0 {
			return racerActor(s, racerID, "bearer")
		}
	}

	// Telegram bot endpoint.
	if c.GetHeader("X-Bot-Token") != "" {
		return audit.Actor{Type: "system", Username: "telegram-bot", Role: "service", AuthMethod: "api_token"}
	}

	return anon
}

func racerActor(s *app.Server, racerID int, authMethod string) audit.Actor {
	a := audit.Actor{Type: "racer", ID: strconv.Itoa(racerID), Role: "racer", AuthMethod: authMethod}
	if s.DB != nil {
		var name string
		if err := s.DB.QueryRow("SELECT COALESCE(name,'') FROM racers WHERE id = ?", racerID).Scan(&name); err == nil {
			a.Username = name
		}
	}
	return a
}

// ResolveAuditActor exposes the request actor resolution to tests.
func ResolveAuditActor(s *app.Server, c *gin.Context) audit.Actor {
	return resolveAuditActor(s, c)
}
