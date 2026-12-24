package db

import (
	"database/sql"
	"log"
)

// deviceAuthSchema stores pending 6-character device-pairing requests. Only
// SHA-256 hashes of the device code and the normalized user code are kept, so
// a database read never yields a usable code. user_id refers to admin_users or
// racers depending on approver_type ('admin' or 'racer').
const deviceAuthSchema = `CREATE TABLE IF NOT EXISTS device_authorizations (
	device_code_hash TEXT PRIMARY KEY,
	user_code_hash TEXT NOT NULL UNIQUE,
	device_name TEXT NOT NULL DEFAULT '',
	ip TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	user_id INTEGER NULL,
	approver_type TEXT NOT NULL DEFAULT '',
	approved_at INTEGER NULL,
	denied_at INTEGER NULL,
	consumed_at INTEGER NULL,
	last_polled_at INTEGER NULL
)`

// EnsureDeviceAuth creates the device-pairing table and its indexes. It is
// idempotent so both fresh and upgraded databases end up with the same layout.
func EnsureDeviceAuth(db *sql.DB) {
	if db == nil {
		return
	}
	if _, err := db.Exec(deviceAuthSchema); err != nil {
		log.Printf("[DB] device_authorizations schema failed: %v", err)
		return
	}
	if _, err := db.Exec("CREATE INDEX IF NOT EXISTS idx_device_authorizations_expires_at ON device_authorizations(expires_at)"); err != nil {
		log.Printf("[DB] device_authorizations expires index failed: %v", err)
	}
	if _, err := db.Exec("CREATE INDEX IF NOT EXISTS idx_device_authorizations_user_code_hash ON device_authorizations(user_code_hash)"); err != nil {
		log.Printf("[DB] device_authorizations user_code index failed: %v", err)
	}
}
