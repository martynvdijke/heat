package db

import (
	"context"
	"log"

	"heat/app"
)

var srv *app.Server

func SetServer(s *app.Server) {
	srv = s
}

func Init(s *app.Server) {
	srv = s
	ctx := context.Background()

	if err := srv.Ent.Schema.Create(ctx); err != nil {
		log.Fatalf("[DB] Failed to run Ent auto-migration: %v", err)
	}

	// Backfill round_snapshots: set season_id to the active season or 1 for NULL/0 values
	srv.DB.Exec(`UPDATE round_snapshots SET season_id = (SELECT COALESCE((SELECT id FROM seasons WHERE status = 'active' LIMIT 1), 1)) WHERE season_id IS NULL OR season_id = 0`)

	// Deduplicate (season_id, round) pairs: re-number duplicate rounds to the next available number
	srv.DB.Exec(`UPDATE round_snapshots SET round = (SELECT COALESCE(MAX(r2.round), 0) + 1 FROM round_snapshots r2 WHERE r2.season_id = round_snapshots.season_id AND r2.id != round_snapshots.id) WHERE id IN (SELECT id FROM round_snapshots r1 WHERE (SELECT COUNT(*) FROM round_snapshots r2 WHERE r2.season_id = r1.season_id AND r2.round = r1.round AND r2.id < r1.id) > 0)`)

	// Add UNIQUE constraint on (season_id, round) for round-season enforcement
	srv.DB.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_round_snapshots_season_round ON round_snapshots(season_id, round)")

	// Link race_history to seasons: ensure the column exists, then backfill
	// from round_snapshots matched on (race_name, race_date).
	if err := EnsureRaceHistorySeasonColumn(srv.DB); err != nil {
		log.Printf("[DB] race_history season_id migration failed: %v", err)
	}
	if err := BackfillRaceHistorySeasons(srv.DB); err != nil {
		log.Printf("[DB] race_history season backfill failed: %v", err)
	}

	srv.DB.Exec("PRAGMA foreign_keys=OFF")
	defer func() {
		srv.DB.Exec("PRAGMA foreign_keys=ON")
	}()

	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS app_logs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		timestamp TEXT NOT NULL DEFAULT (datetime('now')),
		level TEXT NOT NULL,
		module TEXT NOT NULL,
		message TEXT NOT NULL,
		data TEXT,
		trace_id TEXT
	)`)
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS log_settings (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		module TEXT UNIQUE NOT NULL,
		level TEXT NOT NULL DEFAULT 'WARN'
	)`)

	// Append-only audit trail: account/auth events and state-changing
	// operations. Separate from app_logs (debug logging). created_at is UTC.
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS audit_log (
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
	)`)
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_audit_log_created_at ON audit_log(created_at)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_audit_log_actor_username ON audit_log(actor_username)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_audit_log_actor_id ON audit_log(actor_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_audit_log_action ON audit_log(action)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_audit_log_entity ON audit_log(entity_type, entity_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_audit_log_ip ON audit_log(ip)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_audit_log_outcome ON audit_log(outcome)")

	// Migrate round_snapshots table (add status column if missing)
	srv.DB.Exec("ALTER TABLE round_snapshots ADD COLUMN status TEXT NOT NULL DEFAULT 'draft'")
	srv.DB.Exec("ALTER TABLE round_snapshot_scores ADD COLUMN dnf INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE round_snapshot_scores ADD COLUMN dns INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE round_snapshot_scores ADD COLUMN spins INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE racer_stats ADD COLUMN spins INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE round_snapshot_scores ADD COLUMN overheated INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE racer_stats ADD COLUMN overheated INTEGER NOT NULL DEFAULT 0")

	// Track which score values have already been applied to racer totals and
	// stats, so finalized rounds can be edited without double-counting.
	srv.DB.Exec("ALTER TABLE round_snapshot_scores ADD COLUMN applied INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE round_snapshot_scores ADD COLUMN applied_points INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE round_snapshot_scores ADD COLUMN applied_dnf INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE round_snapshot_scores ADD COLUMN applied_dns INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE round_snapshot_scores ADD COLUMN applied_spins INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE round_snapshot_scores ADD COLUMN applied_overheated INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE round_snapshot_scores ADD COLUMN applied_position INTEGER NOT NULL DEFAULT 0")

	// Backfill legacy finalized rounds so their already-counted results are
	// recorded as applied instead of being counted again on the next edit.
	srv.DB.Exec(`UPDATE round_snapshot_scores SET applied = 1, applied_points = points, applied_dnf = dnf, applied_dns = dns, applied_spins = spins, applied_overheated = overheated, applied_position = CASE WHEN dnf = 1 OR dns = 1 THEN 0 ELSE position END WHERE applied = 0 AND snapshot_id IN (SELECT id FROM round_snapshots WHERE status = 'final')`)
	// Production rows finalized before applied_position existed already have
	// applied = 1, so the statement above skips them. Backfill the new column
	// for those too, without disturbing any values already recorded. DNF/DNS
	// scores never contribute a podium, so their applied position stays 0.
	srv.DB.Exec(`UPDATE round_snapshot_scores SET applied_position = CASE WHEN dnf = 1 OR dns = 1 THEN 0 ELSE position END WHERE applied = 1 AND applied_position = 0`)

	// Migrate tracks table: ensure columns from the Ent schema exist
	srv.DB.Exec("ALTER TABLE tracks ADD COLUMN use_map_image INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE tracks ADD COLUMN map_image_url TEXT NOT NULL DEFAULT ''")
	srv.DB.Exec("ALTER TABLE tracks ADD COLUMN refresh_geojson INTEGER NOT NULL DEFAULT 1")

	// Migrate race_info table: next race event date ('' = unset)
	srv.DB.Exec("ALTER TABLE race_info ADD COLUMN next_race_date TEXT NOT NULL DEFAULT ''")

	// Commentary feed: manual + auto-generated race commentary entries
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS commentary (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		race_id INTEGER NOT NULL DEFAULT 0,
		lap INTEGER NOT NULL DEFAULT 0,
		racer_id INTEGER NULL,
		message TEXT NOT NULL,
		template_key TEXT NULL,
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`)
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_commentary_race_id ON commentary(race_id)")

	// Server-authoritative race state (live-race-state-broadcast): a single row
	// (id=1) holding the lifecycle state, start timestamp, accumulated elapsed
	// milliseconds, and lap counters. Persists across restart/reload.
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS race_state (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		state TEXT NOT NULL DEFAULT 'stopped',
		started_at TEXT NOT NULL DEFAULT '',
		accumulated_ms INTEGER NOT NULL DEFAULT 0,
		current_lap INTEGER NOT NULL DEFAULT 0,
		total_laps INTEGER NOT NULL DEFAULT 0,
		updated_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`)
	srv.DB.Exec("INSERT OR IGNORE INTO race_state (id, state) VALUES (1, 'stopped')")

	// Extension/module catalog tables (module-extension-tracker)
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS extensions (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		is_base INTEGER NOT NULL DEFAULT 0,
		sort_order INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`)
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS modules (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		extension_id INTEGER NOT NULL DEFAULT 0,
		sort_order INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`)
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS season_modules (
		season_id INTEGER NOT NULL,
		module_id INTEGER NOT NULL,
		PRIMARY KEY (season_id, module_id)
	)`)

	// Migrate content tables: attribute tracks/upgrades/legends to an extension
	srv.DB.Exec("ALTER TABLE tracks ADD COLUMN extension_id INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE upgrade_cards ADD COLUMN extension_id INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE legend_abilities ADD COLUMN extension_id INTEGER NOT NULL DEFAULT 0")

	// Migrate tracks table: module attribution (0 = not module-specific)
	srv.DB.Exec("ALTER TABLE tracks ADD COLUMN module_id INTEGER NOT NULL DEFAULT 0")

	// Migrate admin_users: recovery email used for the forgot-password flow
	srv.DB.Exec("ALTER TABLE admin_users ADD COLUMN email TEXT NOT NULL DEFAULT ''")
	// OIDC linking (add-authelia-oidc): issuer+sub link + auth method marker
	srv.DB.Exec("ALTER TABLE admin_users ADD COLUMN oidc_sub TEXT NOT NULL DEFAULT ''")
	srv.DB.Exec("ALTER TABLE admin_users ADD COLUMN auth_method TEXT NOT NULL DEFAULT 'password'")
	srv.DB.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_admin_users_oidc_sub ON admin_users(oidc_sub) WHERE oidc_sub <> ''")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_admin_users_email ON admin_users(email)")

	// Password reset tokens for the forgot-password flow
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS password_reset_tokens (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		admin_user_id INTEGER NOT NULL,
		token TEXT UNIQUE NOT NULL,
		created_at TEXT NOT NULL DEFAULT (datetime('now')),
		expires_at TEXT NOT NULL,
		used INTEGER NOT NULL DEFAULT 0
	)`)
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_password_reset_tokens_admin_user ON password_reset_tokens(admin_user_id)")

	// Board game track list: the curated set of tracks the group plays with
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS board_game_tracks (
		track_id TEXT PRIMARY KEY
	)`)

	// Owned extensions: the set of extension packs the group owns. The Base
	// Game is always owned (seeded below and enforced by the APIs).
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS owned_extensions (
		extension_id INTEGER PRIMARY KEY
	)`)

	// Telegram bot: single-row settings plus the self-serve subscriber list
	// populated by the bot's /subscribe command.
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS telegram_settings (
		id INTEGER PRIMARY KEY,
		bot_token TEXT NOT NULL DEFAULT '',
		enabled INTEGER NOT NULL DEFAULT 0,
		default_chat_id TEXT NOT NULL DEFAULT '',
		notify_results INTEGER NOT NULL DEFAULT 1,
		notify_next_race INTEGER NOT NULL DEFAULT 1,
		reminder_days TEXT NOT NULL DEFAULT '7,1',
		reminder_hour INTEGER NOT NULL DEFAULT 18
	)`)
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS telegram_subscribers (
		chat_id TEXT PRIMARY KEY,
		username TEXT NOT NULL DEFAULT '',
		first_name TEXT NOT NULL DEFAULT '',
		subscribed INTEGER NOT NULL DEFAULT 1,
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`)

	// Racer identity: single-use tokens proving ownership of a racer's email,
	// and the resulting chat -> racer links created by the Telegram /login flow.
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS telegram_link_tokens (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		token TEXT UNIQUE NOT NULL,
		racer_id INTEGER NOT NULL,
		chat_id TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (datetime('now')),
		expires_at TEXT NOT NULL,
		used INTEGER NOT NULL DEFAULT 0
	)`)
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_telegram_link_tokens_racer ON telegram_link_tokens(racer_id)")
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS telegram_links (
		chat_id TEXT PRIMARY KEY,
		racer_id INTEGER NOT NULL,
		linked_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`)
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_telegram_links_racer ON telegram_links(racer_id)")

	// Personal result DMs are opt-in per chat (default OFF) and only apply to
	// chats that have linked their racer via /login. Status is "in", "out" or
	// "maybe" for the race-day RSVP poll.
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS telegram_notify_prefs (
		chat_id TEXT PRIMARY KEY,
		personal INTEGER NOT NULL DEFAULT 0,
		updated_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`)
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS telegram_rsvp (
		race_date TEXT NOT NULL,
		chat_id TEXT NOT NULL,
		racer_id INTEGER NOT NULL DEFAULT 0,
		status TEXT NOT NULL,
		updated_at TEXT NOT NULL DEFAULT (datetime('now')),
		PRIMARY KEY (race_date, chat_id)
	)`)
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_telegram_rsvp_date ON telegram_rsvp(race_date)")

	// Racer achievements: one row per racer per achievement code, awarded by the
	// bot when a round is finalized. `detail` carries context (e.g. the race).
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS racer_achievements (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		racer_id INTEGER NOT NULL,
		code TEXT NOT NULL,
		label TEXT NOT NULL,
		detail TEXT NOT NULL DEFAULT '',
		race_id INTEGER NOT NULL DEFAULT 0,
		achieved_at TEXT NOT NULL DEFAULT (datetime('now')),
		UNIQUE(racer_id, code)
	)`)
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_racer_achievements_racer ON racer_achievements(racer_id)")

	// Asset library: unofficial maps and extension files. Writes are admin-only;
	// reads and downloads are public. Files live under media/assets/<hash[:2]>/.
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS assets (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		hash TEXT NOT NULL UNIQUE,
		ext TEXT NOT NULL,
		mime_type TEXT NOT NULL,
		size_bytes INTEGER NOT NULL DEFAULT 0,
		original_name TEXT NOT NULL DEFAULT '',
		title TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		kind TEXT NOT NULL DEFAULT 'other',
		extension_id INTEGER NOT NULL DEFAULT 0,
		track_id TEXT NOT NULL DEFAULT '',
		url TEXT NOT NULL,
		thumbnail_url TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`)

	// Performance indexes for common query patterns
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_race_results_racer_id ON race_results(racer_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_race_results_race_id ON race_results(race_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_race_history_race_type ON race_history(race_type)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_race_history_race_date ON race_history(race_date)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_race_history_type_date ON race_history(race_type, race_date)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_lap_records_racer_id ON lap_records(racer_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_lap_records_race_id ON lap_records(race_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_race_events_race_id ON race_events(race_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_racer_sectors_race_id ON racer_sectors(race_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_racers_rank ON racers(rank)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_racers_name ON racers(name)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_racers_points ON racers(points)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_racers_team_id ON racers(team_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_teams_name ON teams(name)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_heat_cards_racer_id ON heat_cards(racer_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_gear_shifts_racer_id ON gear_shifts(racer_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_player_sessions_racer_id ON player_sessions(racer_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_round_snapshots_season_id ON round_snapshots(season_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_racerstats_racer_id ON racer_stats(racer_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_race_results_racer_race ON race_results(racer_id, race_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_lap_records_racer_lap ON lap_records(racer_id, lap_number)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_assets_kind ON assets(kind)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_assets_extension_id ON assets(extension_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_assets_track_id ON assets(track_id)")
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_assets_created_at ON assets(created_at)")

	// FCM push channel: the client Firebase configuration and the server-side
	// service account live on the existing single-row notification settings.
	// The ALTERs are idempotent so databases created before the column keep
	// working; ent/schema is the source of truth for fresh databases.
	srv.DB.Exec("ALTER TABLE notification_settings ADD COLUMN fcm_enabled INTEGER NOT NULL DEFAULT 0")
	srv.DB.Exec("ALTER TABLE notification_settings ADD COLUMN firebase_project_id TEXT NOT NULL DEFAULT ''")
	srv.DB.Exec("ALTER TABLE notification_settings ADD COLUMN firebase_api_key TEXT NOT NULL DEFAULT ''")
	srv.DB.Exec("ALTER TABLE notification_settings ADD COLUMN firebase_app_id TEXT NOT NULL DEFAULT ''")
	srv.DB.Exec("ALTER TABLE notification_settings ADD COLUMN firebase_messaging_sender_id TEXT NOT NULL DEFAULT ''")
	srv.DB.Exec("ALTER TABLE notification_settings ADD COLUMN fcm_service_account TEXT NOT NULL DEFAULT ''")

	// FCM registration tokens registered by the mobile app. A token is unique;
	// registering it again refreshes the row. active=0 marks a token FCM
	// reported as unregistered so the next real registration revives it.
	srv.DB.Exec(`CREATE TABLE IF NOT EXISTS push_devices (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		token TEXT UNIQUE NOT NULL,
		platform TEXT NOT NULL DEFAULT 'android',
		device_name TEXT NOT NULL DEFAULT '',
		app_version TEXT NOT NULL DEFAULT '',
		racer_id INTEGER NOT NULL DEFAULT 0,
		active INTEGER NOT NULL DEFAULT 1,
		created_at TEXT NOT NULL DEFAULT (datetime('now')),
		updated_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`)
	srv.DB.Exec("CREATE INDEX IF NOT EXISTS idx_push_devices_active ON push_devices(active)")

	// 6-character device pairing login requests (see handlers/device_auth.go).
	EnsureDeviceAuth(srv.DB)

	var count int
	srv.DB.QueryRow("SELECT COUNT(*) FROM racers").Scan(&count)
	if count == 0 {
		SeedData()
	}
	SeedTracks()
	SeedQuotes()
	SeedTeams()
	SeedSeason()
	SeedNotificationSettings()
	SeedAISettings()
	SeedEmailSettings()
	SeedUmamiSettings()
	SeedBackupSettings()
	SeedUpgrades()
	SeedLegendAbilities()
	SeedExtensions()
	// Owned extensions: the Base Game is always owned (idempotent)
	srv.DB.Exec("INSERT OR IGNORE INTO owned_extensions (extension_id) SELECT id FROM extensions WHERE is_base = 1")
	backfillBaseGameContent()
	SeedModules()
	SeedBoardGameTracks()
	SeedSectors()
	SeedLogSettings()
	SeedOTelSettings()
	SeedWLEDSettings()
	SeedTelegramSettings()
}
