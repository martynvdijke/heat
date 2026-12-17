package app

import (
	"database/sql"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

func TestDefaultSessionTTL(t *testing.T) {
	if DefaultSessionTTL != 2160*time.Hour {
		t.Fatalf("DefaultSessionTTL = %s, want 2160h (90 days)", DefaultSessionTTL)
	}
}

func TestLoadSessionTTL(t *testing.T) {
	cases := []struct {
		name string
		env  string
		want time.Duration
	}{
		{"unset default", "", DefaultSessionTTL},
		{"valid hours", "720h", 720 * time.Hour},
		{"valid compound", "1h30m", 90 * time.Minute},
		{"invalid duration", "90d", DefaultSessionTTL},
		{"zero", "0s", DefaultSessionTTL},
		{"negative", "-1h", DefaultSessionTTL},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SESSION_TTL", tc.env)
			if got := LoadSessionTTL(); got != tc.want {
				t.Fatalf("LoadSessionTTL() with SESSION_TTL=%q = %s, want %s", tc.env, got, tc.want)
			}
		})
	}
}

func TestNewServerLoadsSessionTTL(t *testing.T) {
	t.Setenv("SESSION_TTL", "12h")
	s := NewServer()
	if s.SessionTTL != 12*time.Hour {
		t.Fatalf("NewServer SessionTTL = %s, want 12h", s.SessionTTL)
	}

	zero := &Server{}
	if got := zero.EffectiveSessionTTL(); got != DefaultSessionTTL {
		t.Fatalf("zero Server EffectiveSessionTTL = %s, want default %s", got, DefaultSessionTTL)
	}
}

func newSessionTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestLookupSessionSlidesNearExpiry(t *testing.T) {
	s := NewServer()
	s.SessionTTL = 24 * time.Hour
	s.DB = newSessionTestDB(t)

	now := time.Now().Unix()
	freshExpiry := now + int64((20*time.Hour)/time.Second)
	s.PutSession("fresh", SessionInfo{Expiry: freshExpiry, IP: "10.0.0.1", AdminUserID: 1})
	got, ok := s.LookupSession("fresh")
	if !ok {
		t.Fatal("fresh session not found")
	}
	if got.Expiry != freshExpiry {
		t.Fatalf("fresh session with >half lifetime remaining slid: expiry=%d want=%d", got.Expiry, freshExpiry)
	}

	nearExpiry := now + int64(time.Hour/time.Second)
	s.PutSession("near", SessionInfo{Expiry: nearExpiry, IP: "10.0.0.2", AdminUserID: 7})
	before := time.Now()
	got, ok = s.LookupSession("near")
	after := time.Now()
	if !ok {
		t.Fatal("near-expiry session not found")
	}
	if got.Expiry < before.Add(24*time.Hour).Unix() || got.Expiry > after.Add(24*time.Hour).Unix() {
		t.Fatalf("near-expiry session expiry = %d, want now+24h in [%d,%d]", got.Expiry, before.Add(24*time.Hour).Unix(), after.Add(24*time.Hour).Unix())
	}
	if got.IP != "10.0.0.2" || got.AdminUserID != 7 {
		t.Fatalf("slid session lost metadata: %+v", got)
	}

	s.SessionStoreMu.RLock()
	cached := s.SessionStore["near"]
	s.SessionStoreMu.RUnlock()
	if cached.Expiry != got.Expiry {
		t.Fatalf("cache expiry = %d, want %d", cached.Expiry, got.Expiry)
	}
	var dbExpiry int64
	if err := s.DB.QueryRow(`SELECT expiry FROM web_sessions WHERE id = ?`, "near").Scan(&dbExpiry); err != nil {
		t.Fatalf("read db expiry: %v", err)
	}
	if dbExpiry != got.Expiry {
		t.Fatalf("db expiry = %d, want %d", dbExpiry, got.Expiry)
	}
}

func TestLookupSessionSQLiteFallbackAndExpiry(t *testing.T) {
	s := NewServer()
	s.SessionTTL = 24 * time.Hour
	s.DB = newSessionTestDB(t)
	now := time.Now().Unix()

	// Simulate a server restart: the session exists only in SQLite.
	s.PutSession("restart-near", SessionInfo{Expiry: now + int64(time.Hour/time.Second), IP: "10.0.0.3", AdminUserID: 9})
	s.SessionStoreMu.Lock()
	delete(s.SessionStore, "restart-near")
	s.SessionStoreMu.Unlock()

	before := time.Now()
	got, ok := s.LookupSession("restart-near")
	after := time.Now()
	if !ok {
		t.Fatal("SQLite-backed session not resolved after cache miss")
	}
	if got.Expiry < before.Add(24*time.Hour).Unix() || got.Expiry > after.Add(24*time.Hour).Unix() {
		t.Fatalf("fallback lookup expiry = %d, want now+24h in [%d,%d]", got.Expiry, before.Add(24*time.Hour).Unix(), after.Add(24*time.Hour).Unix())
	}
	if got.IP != "10.0.0.3" || got.AdminUserID != 9 {
		t.Fatalf("fallback lookup metadata = %+v", got)
	}
	var dbExpiry int64
	if err := s.DB.QueryRow(`SELECT expiry FROM web_sessions WHERE id = ?`, "restart-near").Scan(&dbExpiry); err != nil {
		t.Fatalf("read slid db expiry: %v", err)
	}
	if dbExpiry != got.Expiry {
		t.Fatalf("fallback db expiry = %d, want %d", dbExpiry, got.Expiry)
	}

	// Expired rows are rejected and deleted from both cache and SQLite.
	s.PutSession("expired", SessionInfo{Expiry: now - 10, IP: "10.0.0.4"})
	s.SessionStoreMu.Lock()
	delete(s.SessionStore, "expired")
	s.SessionStoreMu.Unlock()
	if _, ok := s.LookupSession("expired"); ok {
		t.Fatal("expired SQLite session was accepted")
	}
	var count int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM web_sessions WHERE id = ?`, "expired").Scan(&count); err != nil {
		t.Fatalf("count expired session: %v", err)
	}
	if count != 0 {
		t.Fatalf("expired session rows = %d, want 0", count)
	}

	// Cache-only path (nil DB) slides too and rejects expired cache entries.
	cacheOnly := NewServer()
	cacheOnly.SessionTTL = 24 * time.Hour
	cacheOnly.SessionStore["cache-near"] = SessionInfo{Expiry: now + int64(time.Hour/time.Second), IP: "10.0.0.5"}
	cacheBefore := time.Now()
	cacheGot, ok := cacheOnly.LookupSession("cache-near")
	cacheAfter := time.Now()
	if !ok {
		t.Fatal("cache-only session not found")
	}
	if cacheGot.Expiry < cacheBefore.Add(24*time.Hour).Unix() || cacheGot.Expiry > cacheAfter.Add(24*time.Hour).Unix() {
		t.Fatalf("cache-only slide expiry = %d, want now+24h", cacheGot.Expiry)
	}

	cacheOnly.SessionStore["cache-expired"] = SessionInfo{Expiry: now - 1}
	if _, ok := cacheOnly.LookupSession("cache-expired"); ok {
		t.Fatal("expired cache-only session was accepted")
	}
	cacheOnly.SessionStoreMu.RLock()
	_, stillCached := cacheOnly.SessionStore["cache-expired"]
	cacheOnly.SessionStoreMu.RUnlock()
	if stillCached {
		t.Fatal("expired cache-only session was not deleted")
	}
}
