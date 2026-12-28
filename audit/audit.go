// Package audit implements the append-only account and operation audit trail.
//
// Audit rows are deliberately separate from the application debug logs: they
// answer who did what, to which record, from which IP and with what outcome.
// Secrets are never written to audit metadata (see SanitizeMetadata).
package audit

import (
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// SchemaSQL creates the append-only audit_log table and its indexes. It is
// idempotent and shared with db/init.go so tests and production agree.
const SchemaSQL = `CREATE TABLE IF NOT EXISTS audit_log (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
	actor_type TEXT NOT NULL DEFAULT 'anonymous',
	actor_id TEXT NOT NULL DEFAULT '',
	actor_username TEXT NOT NULL DEFAULT '',
	actor_role TEXT NOT NULL DEFAULT '',
	auth_method TEXT NOT NULL DEFAULT 'none',
	ip TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	action TEXT NOT NULL,
	entity_type TEXT NOT NULL DEFAULT '',
	entity_id TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '',
	metadata TEXT NOT NULL DEFAULT '{}',
	outcome TEXT NOT NULL DEFAULT 'success',
	http_status INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_audit_log_created_at ON audit_log(created_at);
CREATE INDEX IF NOT EXISTS idx_audit_log_actor_username ON audit_log(actor_username);
CREATE INDEX IF NOT EXISTS idx_audit_log_actor_id ON audit_log(actor_id);
CREATE INDEX IF NOT EXISTS idx_audit_log_action ON audit_log(action);
CREATE INDEX IF NOT EXISTS idx_audit_log_entity ON audit_log(entity_type, entity_id);
CREATE INDEX IF NOT EXISTS idx_audit_log_ip ON audit_log(ip);
CREATE INDEX IF NOT EXISTS idx_audit_log_outcome ON audit_log(outcome);`

// Actor is the resolved identity snapshot attached to an audit row.
type Actor struct {
	Type       string
	ID         string
	Username   string
	Role       string
	AuthMethod string
}

// Entry is one audit log row as returned by List and rendered in the admin API.
type Entry struct {
	ID            int64  `json:"id"`
	CreatedAt     string `json:"created_at"`
	ActorType     string `json:"actor_type"`
	ActorID       string `json:"actor_id"`
	ActorUsername string `json:"actor_username"`
	ActorRole     string `json:"actor_role"`
	AuthMethod    string `json:"auth_method"`
	IP            string `json:"ip"`
	UserAgent     string `json:"user_agent"`
	Action        string `json:"action"`
	EntityType    string `json:"entity_type"`
	EntityID      string `json:"entity_id"`
	Summary       string `json:"summary"`
	Metadata      string `json:"metadata"`
	Outcome       string `json:"outcome"`
	HTTPStatus    int    `json:"http_status"`
}

// Event is a rich audit record supplied by a handler. Actor overrides the
// request-resolved actor when set (for example a failed login names the
// attempted username before any session exists).
type Event struct {
	Actor      *Actor
	Action     string
	EntityType string
	EntityID   string
	Summary    string
	Metadata   map[string]any
	Outcome    string
	HTTPStatus int
}

const (
	ctxActor  = "audit_actor"
	ctxMarked = "audit_logged"
)

// SetActor stores the request actor in the Gin context.
func SetActor(c *gin.Context, a Actor) { c.Set(ctxActor, a) }

// ActorFromContext returns the actor resolved for this request.
func ActorFromContext(c *gin.Context) Actor {
	if v, ok := c.Get(ctxActor); ok {
		if a, ok := v.(Actor); ok {
			return a
		}
	}
	return Actor{Type: "anonymous", AuthMethod: "none"}
}

// Mark records that an explicit audit row was written for this request so the
// fallback middleware does not write a duplicate generic row.
func Mark(c *gin.Context) { c.Set(ctxMarked, true) }

// IsMarked reports whether this request already wrote an explicit audit row.
func IsMarked(c *gin.Context) bool {
	v, ok := c.Get(ctxMarked)
	return ok && v == true
}

// ClientIP returns the client IP for a request. Gin's ClientIP honours the
// engine's trusted-proxy configuration; main.go sets that from
// TRUSTED_PROXIES and defaults to trusting none, so X-Forwarded-For from an
// arbitrary client is ignored unless a proxy is configured.
func ClientIP(c *gin.Context) string {
	if c == nil {
		return ""
	}
	if ip := strings.TrimSpace(c.ClientIP()); ip != "" {
		if host, _, err := net.SplitHostPort(ip); err == nil {
			return host
		}
		return ip
	}
	if c.Request == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err == nil {
		return host
	}
	return c.Request.RemoteAddr
}

// ParseTrustedProxies reads TRUSTED_PROXIES (comma-separated IPs or CIDRs).
// An empty value means no proxies are trusted and ClientIP uses RemoteAddr.
func ParseTrustedProxies(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	out := make([]string, 0)
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// TrustedProxiesFromEnv reads the configured trusted proxy list.
func TrustedProxiesFromEnv() []string {
	return ParseTrustedProxies(os.Getenv("TRUSTED_PROXIES"))
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max <= 0 {
		return ""
	}
	return s[:max]
}

// sensitiveKeyParts are matched against lowercase metadata keys. Anything
// containing one of these is dropped rather than serialized.
var sensitiveKeyParts = []string{
	"password", "passwd", "secret", "token", "cookie", "authorization",
	"api_key", "apikey", "api-key", "private_key", "privatekey",
	"service_account", "serviceaccount", "credential", "session",
	"client_secret", "access_key", "refresh", "otp", "hash", "webhook_url",
}

// IsSensitiveKey reports whether a metadata key must be redacted.
func IsSensitiveKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	for _, part := range sensitiveKeyParts {
		if strings.Contains(k, part) {
			return true
		}
	}
	return false
}

// SanitizeMetadata returns a deep copy of v with sensitive keys removed. It
// works on maps, slices and scalar values so nested request-derived data can
// never smuggle a secret into the ledger.
func SanitizeMetadata(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if IsSensitiveKey(k) {
				continue
			}
			out[k] = SanitizeMetadata(val)
		}
		return out
	case map[string]string:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if IsSensitiveKey(k) {
				continue
			}
			out[k] = val
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = SanitizeMetadata(val)
		}
		return out
	case []map[string]any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = SanitizeMetadata(val)
		}
		return out
	default:
		return v
	}
}

func encodeMetadata(meta map[string]any) string {
	if len(meta) == 0 {
		return "{}"
	}
	safe := SanitizeMetadata(meta)
	b, err := json.Marshal(safe)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// Record inserts one audit row. A nil db or empty action fails quietly.
func Record(db *sql.DB, e Entry) error {
	if db == nil {
		return nil
	}
	if e.Action == "" {
		return nil
	}
	if e.CreatedAt == "" {
		e.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if e.ActorType == "" {
		e.ActorType = "anonymous"
	}
	if e.AuthMethod == "" {
		e.AuthMethod = "none"
	}
	if e.Outcome == "" {
		e.Outcome = "success"
	}
	if e.Metadata == "" {
		e.Metadata = "{}"
	}
	_, err := db.Exec(`INSERT INTO audit_log
		(created_at, actor_type, actor_id, actor_username, actor_role, auth_method, ip, user_agent,
		 action, entity_type, entity_id, summary, metadata, outcome, http_status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.CreatedAt, e.ActorType, truncate(e.ActorID, 128), truncate(e.ActorUsername, 256),
		truncate(e.ActorRole, 64), e.AuthMethod, truncate(e.IP, 64), truncate(e.UserAgent, 512),
		truncate(e.Action, 128), truncate(e.EntityType, 64), truncate(e.EntityID, 128),
		truncate(e.Summary, 1000), e.Metadata, e.Outcome, e.HTTPStatus,
	)
	return err
}

// Log writes a rich audit event for the current request, filling actor, IP,
// user-agent and HTTP status from the Gin context, then marks the request so
// the fallback middleware does not double-log it.
func Log(c *gin.Context, db *sql.DB, ev Event) {
	if c == nil {
		return
	}
	actor := ActorFromContext(c)
	if ev.Actor != nil {
		actor = *ev.Actor
	}
	status := ev.HTTPStatus
	if status == 0 && c.Writer != nil {
		status = c.Writer.Status()
	}
	outcome := ev.Outcome
	if outcome == "" {
		switch {
		case status == 0 || status < 400:
			outcome = "success"
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			outcome = "denied"
		default:
			outcome = "failure"
		}
	}
	ua := ""
	if c.Request != nil {
		ua = c.Request.UserAgent()
	}
	entityID := ev.EntityID
	if entityID == "" && actor.ID != "" {
		// Entity id is independent of actor; never fall back to actor id.
		entityID = ""
	}
	_ = Record(db, Entry{
		ActorType:     actor.Type,
		ActorID:       actor.ID,
		ActorUsername: actor.Username,
		ActorRole:     actor.Role,
		AuthMethod:    actor.AuthMethod,
		IP:            ClientIP(c),
		UserAgent:     ua,
		Action:        ev.Action,
		EntityType:    ev.EntityType,
		EntityID:      entityID,
		Summary:       ev.Summary,
		Metadata:      encodeMetadata(ev.Metadata),
		Outcome:       outcome,
		HTTPStatus:    status,
	})
	Mark(c)
}

// Filter selects audit rows for List.
type Filter struct {
	Actor      string
	Action     string
	EntityType string
	EntityID   string
	IP         string
	Status     string
	From       string
	To         string
	Limit      int
	Offset     int
}

func normalizeDateBound(s string, end bool) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// A bare date is interpreted as the whole UTC day.
	if len(s) == 10 {
		if end {
			if t, err := time.Parse("2006-01-02", s); err == nil {
				return t.AddDate(0, 0, 1).UTC().Format("2006-01-02")
			}
		}
		return s
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return s
}

// List returns audit rows newest first plus the total matching count.
func List(db *sql.DB, f Filter) ([]Entry, int, error) {
	if db == nil {
		return []Entry{}, 0, nil
	}
	where := ""
	args := make([]any, 0)
	add := func(cond string, val any) {
		where += " AND " + cond
		args = append(args, val)
	}
	if v := strings.TrimSpace(f.Actor); v != "" {
		like := "%" + v + "%"
		where += " AND (actor_username LIKE ? OR actor_id = ? OR actor_id LIKE ?)"
		args = append(args, like, v, like)
	}
	if v := strings.TrimSpace(f.Action); v != "" {
		add("action = ?", v)
	}
	if v := strings.TrimSpace(f.EntityType); v != "" {
		add("entity_type = ?", v)
	}
	if v := strings.TrimSpace(f.EntityID); v != "" {
		add("entity_id = ?", v)
	}
	if v := strings.TrimSpace(f.IP); v != "" {
		add("ip = ?", v)
	}
	if v := strings.TrimSpace(f.Status); v != "" {
		// "status" may carry outcome or an HTTP status code.
		if n, ok := atoi(v); ok {
			add("http_status = ?", n)
		} else {
			add("outcome = ?", v)
		}
	}
	if v := strings.TrimSpace(f.From); v != "" {
		add("created_at >= ?", normalizeDateBound(v, false))
	}
	if v := strings.TrimSpace(f.To); v != "" {
		if len(strings.TrimSpace(f.To)) == 10 {
			add("created_at < ?", normalizeDateBound(v, true))
		} else {
			add("created_at <= ?", normalizeDateBound(v, true))
		}
	}

	var total int
	if err := db.QueryRow("SELECT COUNT(*) FROM audit_log WHERE 1=1"+where, args...).Scan(&total); err != nil {
		return []Entry{}, 0, err
	}

	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	query := `SELECT id, created_at, actor_type, actor_id, actor_username, actor_role, auth_method, ip, user_agent,
		action, entity_type, entity_id, summary, metadata, outcome, http_status
		FROM audit_log WHERE 1=1` + where + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := db.Query(query, qargs...)
	if err != nil {
		return []Entry{}, total, err
	}
	defer rows.Close()
	out := make([]Entry, 0)
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.ActorType, &e.ActorID, &e.ActorUsername,
			&e.ActorRole, &e.AuthMethod, &e.IP, &e.UserAgent, &e.Action, &e.EntityType,
			&e.EntityID, &e.Summary, &e.Metadata, &e.Outcome, &e.HTTPStatus); err != nil {
			continue
		}
		out = append(out, e)
	}
	return out, total, nil
}

func atoi(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	return n, true
}

// ActionForRequest derives the fallback dotted action for a request.
func ActionForRequest(method, fullPath, rawPath string) string {
	path := fullPath
	if path == "" {
		path = rawPath
	}
	path = strings.Trim(path, "/")
	path = strings.ReplaceAll(path, "/", ".")
	path = strings.ReplaceAll(path, ":", "")
	if path == "" {
		path = "unknown"
	}
	return "http." + strings.ToLower(method) + "." + path
}

// IsMutating reports whether a request method is state-changing.
func IsMutating(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}
