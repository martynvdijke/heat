package handlers

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"heat/app"
	"heat/audit"
	"heat/models"
)

// @Summary Check if admin is set up
// @Description Returns whether an admin user has been created
// @Tags Auth
// @Produce json
// @Success 200 {object} map[string]bool
// @Router /api/check-setup [get]
func (h *Handler) HandleCheckSetup(c *gin.Context) {
	var count int
	h.S.DB.QueryRow("SELECT COUNT(*) FROM admin_users").Scan(&count)
	c.JSON(http.StatusOK, gin.H{"setup": count > 0})
}

// @Summary Login or create admin account
// @Description Login with existing credentials or create the first admin account during setup
// @Tags Auth
// @Accept json
// @Produce json
// @Param credentials body object true "Login credentials"
// @Success 200 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Router /api/login [post]
func (h *Handler) HandleLogin(c *gin.Context) {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Setup    bool   `json:"setup"`
		Email    string `json:"email"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		log.Printf("[LOGIN] Failed to decode JSON: %v", err)
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var count int
	h.S.DB.QueryRow("SELECT COUNT(*) FROM admin_users").Scan(&count)

	if input.Setup && count > 0 {
		audit.Log(c, h.S.DB, audit.Event{
			Actor:      &audit.Actor{Type: "anonymous", AuthMethod: "password"},
			Action:     "auth.setup.denied",
			EntityType: "user",
			Summary:    "setup attempt rejected: an admin already exists",
			Outcome:    "denied",
			HTTPStatus: http.StatusForbidden,
		})
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Setup already completed"})
		return
	}

	if count == 0 {
		if len(input.Password) < 8 {
			audit.Log(c, h.S.DB, audit.Event{
				Actor:      &audit.Actor{Type: "anonymous", Username: input.Username, AuthMethod: "password"},
				Action:     "auth.setup.failure",
				Summary:    "initial admin setup rejected: password too short",
				Outcome:    "failure",
				HTTPStatus: http.StatusBadRequest,
			})
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Password must be at least 8 characters"})
			return
		}
		hashed := hashPassword(input.Password)
		res, err := h.S.DB.Exec("INSERT INTO admin_users (username, password, email) VALUES (?, ?, ?)", input.Username, hashed, input.Email)
		if err != nil {
			internalError(c, err)
			return
		}
		userID, _ := res.LastInsertId()

		sessionID := generateSessionID()
		ttl := h.S.EffectiveSessionTTL()
		h.S.PutSession(sessionID, app.SessionInfo{Expiry: time.Now().Add(ttl).Unix(), IP: c.ClientIP(), AdminUserID: int(userID)})
		setSessionCookie(c, sessionID, h.S.SecureCookies, ttl)
		audit.Log(c, h.S.DB, audit.Event{
			Actor:      &audit.Actor{Type: "admin", ID: strconv.FormatInt(userID, 10), Username: input.Username, Role: "admin", AuthMethod: "password"},
			Action:     "auth.setup.success",
			EntityType: "user",
			EntityID:   strconv.FormatInt(userID, 10),
			Summary:    "initial admin account created: " + input.Username,
			Metadata:   map[string]any{"username": input.Username},
		})
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
		return
	}

	var user models.AdminUser
	err := h.S.DB.QueryRow("SELECT id, username, password FROM admin_users WHERE username = ?", input.Username).Scan(&user.ID, &user.Username, &user.Password)
	if err != nil {
		if err == sql.ErrNoRows {
			audit.Log(c, h.S.DB, audit.Event{
				Actor:      &audit.Actor{Type: "anonymous", Username: input.Username, AuthMethod: "password"},
				Action:     "auth.login.failure",
				EntityType: "user",
				Summary:    "failed admin login for username " + input.Username + " (unknown user)",
				Outcome:    "denied",
				HTTPStatus: http.StatusUnauthorized,
			})
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Invalid credentials"})
			return
		}
		internalError(c, err)
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(input.Password)); err != nil {
		if !checkLegacyPassword(user.Password, input.Password) {
			audit.Log(c, h.S.DB, audit.Event{
				Actor:      &audit.Actor{Type: "anonymous", ID: strconv.Itoa(user.ID), Username: input.Username, AuthMethod: "password"},
				Action:     "auth.login.failure",
				EntityType: "user",
				EntityID:   strconv.Itoa(user.ID),
				Summary:    "failed admin login for username " + input.Username + " (wrong password)",
				Outcome:    "denied",
				HTTPStatus: http.StatusUnauthorized,
			})
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Invalid credentials"})
			return
		}
		upgradePassword(user.ID, input.Password, h.S.DB)
	}

	sessionID := generateSessionID()
	ttl := h.S.EffectiveSessionTTL()
	h.S.PutSession(sessionID, app.SessionInfo{Expiry: time.Now().Add(ttl).Unix(), IP: c.ClientIP(), AdminUserID: user.ID})
	setSessionCookie(c, sessionID, h.S.SecureCookies, ttl)
	audit.Log(c, h.S.DB, audit.Event{
		Actor:      &audit.Actor{Type: "admin", ID: strconv.Itoa(user.ID), Username: user.Username, Role: "admin", AuthMethod: "password"},
		Action:     "auth.login.success",
		EntityType: "user",
		EntityID:   strconv.Itoa(user.ID),
		Summary:    user.Username + " signed in",
		Metadata:   map[string]any{"username": user.Username},
	})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// @Summary Logout
// @Description Clear the session cookie and logout
// @Tags Auth
// @Produce json
// @Success 200 {object} map[string]string
// @Security cookieAuth
// @Router /api/logout [post]
func (h *Handler) HandleLogout(c *gin.Context) {
	actor := audit.ActorFromContext(c)
	cookie, err := c.Request.Cookie("session")
	if err == nil {
		h.S.DeleteSession(cookie.Value)
	}
	c.SetCookie("session", "", -1, "/", "", h.S.SecureCookies, true)
	audit.Log(c, h.S.DB, audit.Event{
		Actor:      &actor,
		Action:     "auth.logout",
		EntityType: "user",
		EntityID:   actor.ID,
		Summary:    actorLabel(actor) + " signed out",
	})
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// actorLabel returns a readable identifier for summaries.
func actorLabel(a audit.Actor) string {
	if a.Username != "" {
		return a.Username
	}
	if a.ID != "" {
		return a.Type + " #" + a.ID
	}
	return "anonymous"
}

func generateSessionID() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

func setSessionCookie(c *gin.Context, sessionID string, secureCookies bool, ttl time.Duration) {
	if ttl <= 0 {
		ttl = app.DefaultSessionTTL
	}
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie("session", sessionID, int(ttl/time.Second), "/", "", secureCookies, true)
}

func hashPassword(password string) string {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return ""
	}
	return string(hash)
}

func checkLegacyPassword(stored, input string) bool {
	if len(stored) == 0 || stored[0] == '$' {
		return false
	}
	hash := sha256.Sum256([]byte(input))
	return base64.StdEncoding.EncodeToString(hash[:]) == stored
}

func upgradePassword(userID int, password string, db *sql.DB) {
	newHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return
	}
	db.Exec("UPDATE admin_users SET password = ? WHERE id = ?", string(newHash), userID)
}
