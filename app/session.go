package app

import (
	"log"
	"os"
	"strings"
	"time"
)

const (
	// DefaultSessionTTL is the default admin web session lifetime (90 days).
	// Active sessions slide forward; idle sessions still expire.
	DefaultSessionTTL = 90 * 24 * time.Hour

	// sessionTTLEnv overrides DefaultSessionTTL with a Go duration string.
	sessionTTLEnv = "SESSION_TTL"
)

// LoadSessionTTL reads SESSION_TTL as a Go duration (e.g. "720h"). An unset or
// empty value uses DefaultSessionTTL. Invalid or non-positive values are
// logged and fall back to DefaultSessionTTL so a bad deploy cannot break login.
func LoadSessionTTL() time.Duration {
	raw := strings.TrimSpace(os.Getenv(sessionTTLEnv))
	if raw == "" {
		return DefaultSessionTTL
	}
	ttl, err := time.ParseDuration(raw)
	if err != nil {
		log.Printf("[CONFIG] invalid %s=%q: %v; using default %s", sessionTTLEnv, raw, err, DefaultSessionTTL)
		return DefaultSessionTTL
	}
	if ttl <= 0 {
		log.Printf("[CONFIG] invalid %s=%q: duration must be positive; using default %s", sessionTTLEnv, raw, DefaultSessionTTL)
		return DefaultSessionTTL
	}
	return ttl
}

// EffectiveSessionTTL returns the configured session lifetime, falling back to
// DefaultSessionTTL for zero-value Servers (tests constructing app.Server
// directly).
func (s *Server) EffectiveSessionTTL() time.Duration {
	if s.SessionTTL > 0 {
		return s.SessionTTL
	}
	return DefaultSessionTTL
}

const webSessionSchema = `CREATE TABLE IF NOT EXISTS web_sessions (
	id TEXT PRIMARY KEY,
	expiry INTEGER NOT NULL,
	ip TEXT NOT NULL,
	admin_user_id INTEGER NOT NULL DEFAULT 0
)`

// PutSession stores a web session in both the in-memory cache and SQLite so
// logins survive a restart. A nil DB (unit tests) keeps the cache-only path.
func (s *Server) PutSession(id string, info SessionInfo) {
	s.SessionStoreMu.Lock()
	s.SessionStore[id] = info
	s.SessionStoreMu.Unlock()
	if s.DB == nil {
		return
	}
	if _, err := s.DB.Exec(webSessionSchema); err != nil {
		return
	}
	// Older databases predate the admin_user_id column. SQLite has no
	// ADD COLUMN IF NOT EXISTS, so ignore the duplicate-column error.
	_, _ = s.DB.Exec(`ALTER TABLE web_sessions ADD COLUMN admin_user_id INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.DB.Exec(
		`INSERT INTO web_sessions (id, expiry, ip, admin_user_id) VALUES (?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET expiry=excluded.expiry, ip=excluded.ip, admin_user_id=excluded.admin_user_id`,
		id, info.Expiry, info.IP, info.AdminUserID,
	)
}

// DeleteSession removes a web session from the cache and SQLite.
func (s *Server) DeleteSession(id string) {
	s.SessionStoreMu.Lock()
	delete(s.SessionStore, id)
	s.SessionStoreMu.Unlock()
	if s.DB == nil {
		return
	}
	_, _ = s.DB.Exec(`DELETE FROM web_sessions WHERE id = ?`, id)
}

// DeleteAllSessions revokes every admin web session, in memory and in SQLite.
// It is used when an admin account is closed: a session that outlived its user
// would keep passing AuthMiddleware even though the account row is gone.
func (s *Server) DeleteAllSessions() {
	s.SessionStoreMu.Lock()
	s.SessionStore = make(map[string]SessionInfo)
	s.SessionStoreMu.Unlock()
	if s.DB == nil {
		return
	}
	_, _ = s.DB.Exec(`DELETE FROM web_sessions`)
}

// sessionShouldSlide reports whether a live session has less than half of its
// configured lifetime remaining.
func sessionShouldSlide(expiry, now int64, ttl time.Duration) bool {
	if ttl <= 0 {
		return false
	}
	remaining := time.Duration(expiry-now) * time.Second
	return remaining < ttl/2
}

// LookupSession resolves a session from the cache, falling back to SQLite
// after a restart. Expired rows are removed on read. A live session with less
// than half its lifetime remaining is extended to now+TTL in both stores, so
// active clients keep their session without an expiry ceiling.
func (s *Server) LookupSession(id string) (SessionInfo, bool) {
	now := time.Now()
	nowUnix := now.Unix()
	ttl := s.EffectiveSessionTTL()
	extendedExpiry := now.Add(ttl).Unix()

	s.SessionStoreMu.RLock()
	info, ok := s.SessionStore[id]
	s.SessionStoreMu.RUnlock()
	if ok {
		if nowUnix > info.Expiry {
			s.DeleteSession(id)
			return SessionInfo{}, false
		}
		if sessionShouldSlide(info.Expiry, nowUnix, ttl) {
			info.Expiry = extendedExpiry
			s.SessionStoreMu.Lock()
			if current, exists := s.SessionStore[id]; exists {
				current.Expiry = extendedExpiry
				s.SessionStore[id] = current
				info = current
			}
			s.SessionStoreMu.Unlock()
			if s.DB != nil {
				_, _ = s.DB.Exec(`UPDATE web_sessions SET expiry = ? WHERE id = ?`, info.Expiry, id)
			}
		}
		return info, true
	}
	if s.DB == nil {
		return SessionInfo{}, false
	}
	_, _ = s.DB.Exec(`ALTER TABLE web_sessions ADD COLUMN admin_user_id INTEGER NOT NULL DEFAULT 0`)
	var stored SessionInfo
	if err := s.DB.QueryRow(`SELECT expiry, ip, admin_user_id FROM web_sessions WHERE id = ?`, id).Scan(&stored.Expiry, &stored.IP, &stored.AdminUserID); err != nil {
		return SessionInfo{}, false
	}
	if nowUnix > stored.Expiry {
		s.DeleteSession(id)
		return SessionInfo{}, false
	}
	if sessionShouldSlide(stored.Expiry, nowUnix, ttl) {
		stored.Expiry = extendedExpiry
		_, _ = s.DB.Exec(`UPDATE web_sessions SET expiry = ? WHERE id = ?`, stored.Expiry, id)
	}
	s.SessionStoreMu.Lock()
	s.SessionStore[id] = stored
	s.SessionStoreMu.Unlock()
	return stored, true
}
