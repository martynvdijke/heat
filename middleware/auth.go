package middleware

import (
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"heat/app"
)

func AuthMiddleware(s *app.Server) gin.HandlerFunc {
	return func(c *gin.Context) {
		log.Printf("[AUTH] Checking session for: %s", c.Request.URL.Path)

		var sessionCookie string
		for _, cookie := range c.Request.Cookies() {
			if cookie.Name == "session" {
				sessionCookie = cookie.Value
				break
			}
		}

		if sessionCookie == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}

		info, ok := s.LookupSession(sessionCookie)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Session expired"})
			return
		}
		if time.Now().Unix() > info.Expiry {
			s.DeleteSession(sessionCookie)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Session expired"})
			return
		}

		if !app.SameClientIP(info.IP, c.ClientIP()) {
			s.DeleteSession(sessionCookie)
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Session invalid"})
			return
		}

		c.Next()
	}
}

// AdminOrPlayerAuthMiddleware authenticates either a race director (admin
// session cookie) or a racer/player (racer website session cookie or the
// X-Player-Token issued to the mobile app). When the credential resolves to a
// racer, racer_id is put on the context so the action can be attributed. It is
// used by endpoints the mobile app calls in either sign-in mode, such as
// creating a round snapshot.
func AdminOrPlayerAuthMiddleware(s *app.Server) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Admin session cookie (race director).
		for _, cookie := range c.Request.Cookies() {
			if cookie.Name != "session" || cookie.Value == "" {
				continue
			}
			info, ok := s.LookupSession(cookie.Value)
			if ok && time.Now().Unix() <= info.Expiry && app.SameClientIP(info.IP, c.ClientIP()) {
				c.Next()
				return
			}
			break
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
				c.Set("racer_id", info.RacerID)
				c.Next()
				return
			}
			break
		}

		// Player token issued to the app.
		if playerToken := c.GetHeader("X-Player-Token"); playerToken != "" && s.DB != nil {
			var racerID int
			if err := s.DB.QueryRow("SELECT racer_id FROM player_sessions WHERE token = ?", playerToken).Scan(&racerID); err == nil && racerID > 0 {
				c.Set("racer_id", racerID)
				c.Next()
				return
			}
		}

		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
	}
}

// DeviceAuthMiddleware authenticates a mobile push-device registration. The
// mobile app lets both race directors (admin session) and racers/players
// (racer session or X-Player-Token) sign in, and either may register a device.
func DeviceAuthMiddleware(s *app.Server) gin.HandlerFunc {
	return AdminOrPlayerAuthMiddleware(s)
}
