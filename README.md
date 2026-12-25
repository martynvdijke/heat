# Heat - Pedal to the Metal Companion

<p align="center">
  <img src="https://img.shields.io/badge/Board_Game-Heat%3A_Pedal_to_the_Metal-red?style=for-the-badge" alt="Heat Board Game">
  <img src="https://img.shields.io/badge/Status-Inspired_Companion-orange?style=for-the-badge" alt="Inspired Companion">
  <img src="https://img.shields.io/badge/Go-1.21+-00ADD8?style=for-the-badge&logo=go" alt="Go Version">
</p>

> This is a fan-made, digital "side-along" companion app for the **Heat: Pedal to the Metal** board game. It is designed to enhance your tabletop experience by providing real-time race tracking, championship management, and interactive map visualization.

## 🏁 Board Game Companion Features

- 🏎️ **Racer Tracking** - Keep track of all players' positions and status on the board.
- 🗺️ **Interactive Maps** - Use official-style GeoJSON tracks or upload a photo of your own game board to use as a background.
- 🤖 **AI Board Extraction** - (Alpha) Snap a photo of your board and let the AI attempt to trace the track spaces for digital tracking.
- 📊 **Championship Management** - Automated points calculation and historical record-keeping across multiple race seasons.
- ⚡ **Digital Dashboard** - A live, synchronized view for all players to see gaps, rankings, and fastest laps.
- 📈 **Statistics & Analytics** - Advanced stats including head-to-head comparisons, points progression charts, streaks, ELO ratings, and CSV export.

## ⚖️ Privacy, Terms and Account Deletion

The server publishes three public pages that need no sign-in:

| Page | URL |
| --- | --- |
| Privacy notice (GDPR Art. 13) | `/privacy` |
| Terms of use | `/terms` |
| Account deletion instructions | `/account/delete` |

Set the controller details before exposing the instance publicly:

```bash
LEGAL_CONTROLLER_NAME="Your name or club"
LEGAL_CONTACT_EMAIL="privacy@example.org"
LEGAL_CONTACT_ADDRESS="Street 1, City, Country"
LEGAL_HOSTING_REGION="the Netherlands"
PUBLIC_BASE_URL="https://heat.example.org"
```

See `.env.example` for a complete example. Both account types can export and
delete themselves: admins via `GET /api/account/export` / `DELETE /api/account`,
racers via `GET /api/me/export` / `DELETE /api/me` (website session or
`X-Player-Token`), or the mobile app's Settings screen. Historical race results
are retained but anonymised when a racer identity is deleted. Implementation
details and the Play Store declarations are in [`docs/legal.md`](docs/legal.md)
and [`docs/play-store.md`](docs/play-store.md).

## 🚀 Quick Start

```bash
# Clone and setup
git clone <repository-url>
cd heat

# Install dependencies
go mod download

# Build
CGO_ENABLED=1 go build -o heat-server .

# Run
./heat-server
```

Open [http://localhost:6270](http://localhost:6270) in your browser.

## 📋 Prerequisites

| Component | Version | Notes |
|-----------|---------|-------|
| **Go** | 1.21+ | Backend runtime |
| **SQLite3** | - | Development libraries required |
| **GCC** | - | For CGO compilation |
| **Docker** | 20.10+ | Optional, for containerized deployment |
| **Docker Compose** | 1.29+ | Optional |

### Linux Installation

```bash
sudo apt-get update
sudo apt-get install -y build-essential libsqlite3-dev
```

### macOS Installation

```bash
# With Homebrew
brew install go sqlite3
xcode-select --install
```

## 🏗️ Project Structure

```
.
├── main.go               # Application entry point & route setup
├── main_test.go          # Integration tests
├── paths_test.go         # Path configuration tests
├── go.mod / go.sum       # Go module definition
├── heat.db               # SQLite database (created at runtime)
├── Dockerfile            # Multi-stage Docker build
├── docker-compose.yml    # Docker Compose orchestration
├── Taskfile.yml          # Task runner
├── app/                  # Application state (DB, sessions, globals)
│   └── app.go
├── db/                   # Database initialization & migrations
│   └── db.go
├── handlers/             # HTTP handlers by domain
│   ├── auth.go           # Login, logout, setup
│   ├── racers.go         # Racer CRUD
│   ├── race.go           # Race info & history
│   ├── tracks.go         # Track CRUD & AI extraction
│   ├── upload.go         # File upload & management
│   ├── quotes.go         # Quote management
│   ├── settings.go       # AI, email, notification, Umami settings
│   ├── email.go          # Email sending & racer emails
│   └── stats.go          # Statistics & analytics
├── middleware/            # HTTP middleware
│   └── middleware.go      # Auth, rate limiting, security headers, Umami
├── models/               # Data structures
│   └── models.go
├── ws/                   # WebSocket broadcasting
│   └── ws.go
├── static/               # Frontend assets
│   ├── index.html        # Main web interface
│   ├── admin.html        # Admin dashboard
│   ├── controller.html   # Race controller view
│   ├── stats.html        # Statistics view
│   ├── chat.html         # Commentary chat
│   ├── style.css         # Styling
│   └── js/               # Compiled TypeScript
├── ts/                   # TypeScript source
└── tests/                # Playwright e2e tests
```

## 🔌 API Endpoints

### Race Management

| Method | Endpoint | Auth | Description |
|--------|----------|------|-------------|
| `GET` | `/api/racers` | No | List all racers |
| `POST` | `/api/racers` | Yes | Create/update a racer |
| `DELETE` | `/api/racers` | Yes | Delete a racer |
| `GET` | `/api/race-info` | No | Get current race info |
| `POST` | `/api/race-info` | Yes | Update race info |
| `GET` | `/api/race-history` | No | Get race history (season or oneoff) |
| `POST` | `/api/race-history` | Yes | Save a race result to history |
| `DELETE` | `/api/race-history` | Yes | Delete a race history entry |
| `GET` | `/api/oneoff-races` | No | Get one-off (non-season) races |
| `DELETE` | `/api/oneoff-races` | Yes | Delete a one-off race |

### Track Management

| Method | Endpoint | Auth | Description |
|--------|----------|------|-------------|
| `GET` | `/api/tracks` | No | List all tracks |
| `POST` | `/api/tracks` | Yes | Create/update a track |
| `DELETE` | `/api/tracks` | Yes | Delete a track |
| `POST` | `/api/tracks/ai-extract` | Yes | AI track extraction from image |

### Statistics & Analytics

| Method | Endpoint | Auth | Description |
|--------|----------|------|-------------|
| `GET` | `/api/racer-stats` | No | Get racer career statistics |
| `POST` | `/api/racer-stats` | Yes | Update racer statistics manually |
| `GET` | `/api/track-stats` | No | Get per-track statistics (wins, races, fastest laps) |
| `GET` | `/api/stats/head-to-head` | No | Head-to-head comparison between two racers |
| `GET` | `/api/stats/points-progression` | No | Cumulative points progression over a season |
| `GET` | `/api/stats/streaks` | No | Win, podium, and DNF streaks for all racers |
| `GET` | `/api/stats/elo` | No | ELO-style ratings based on race results |
| `GET` | `/api/stats/export` | No | Export all racer stats as CSV |
| `GET` | `/api/stats/track-performance` | No | Per-track performance breakdown by racer |
| `GET` | `/api/trmnl/summary` | No | Compact TRMNL e-ink payload: latest race + season standings |
| `GET` | `/api/trmnl/next-race` | No | TRMNL e-ink payload: next race countdown + latest results + standings |

### Settings & Admin

| Method | Endpoint | Auth | Description |
|--------|----------|------|-------------|
| `POST` | `/api/login` | No* | Login or create admin account |
| `POST` | `/api/logout` | No | Logout and clear session |
| `GET` | `/api/check-setup` | No | Check if admin is configured |
| `GET` | `/api/ai-settings` | Yes | Get AI extraction settings |
| `POST` | `/api/ai-settings` | Yes | Update AI extraction settings |
| `GET` | `/api/notification-settings` | Yes | Get Gotify notification settings |
| `POST` | `/api/notification-settings` | Yes | Update notification settings |
| `POST` | `/api/test-notification` | Yes | Send a test notification |
| `GET` | `/api/email-settings` | Yes | Get SMTP email settings |
| `POST` | `/api/email-settings` | Yes | Update SMTP email settings |
| `GET` | `/api/racer-emails` | Yes | Get racer email addresses |
| `POST` | `/api/racer-emails` | Yes | Save a racer's email address |
| `POST` | `/api/send-race-email` | Yes | Manually send race results email |
| `GET` | `/api/umami-settings` | Yes | Get Umami analytics settings |
| `POST` | `/api/umami-settings` | Yes | Update Umami settings |

### Media & Content

| Method | Endpoint | Auth | Description |
|--------|----------|------|-------------|
| `GET` | `/api/uploads` | No | List recent file uploads |
| `POST` | `/api/upload` | Yes | Upload an image file |
| `GET` | `/api/assets` | No | List map and extension assets (`kind`, `extension_id`, `track_id`, `q`, `limit`) |
| `POST` | `/api/assets` | Yes | Upload a PDF/PNG/JPEG/WebP/GIF asset (max 25 MB) |
| `PUT` | `/api/assets` | Yes | Update asset metadata and associations |
| `DELETE` | `/api/assets` | Yes | Delete an asset and its stored file |
| `GET` | `/api/assets/{id}/file` | No | View an asset inline (browser preview) |
| `GET` | `/api/assets/{id}/thumbnail` | No | View an image asset's thumbnail |
| `GET` | `/api/assets/{id}/download` | No | Download an asset with its original filename |
| `GET` | `/api/quotes` | No | List all quotes |
| `POST` | `/api/quotes` | Yes | Add a new quote |
| `PUT` | `/api/quotes` | Yes | Update a quote |
| `DELETE` | `/api/quotes` | Yes | Delete a quote |
| `GET` | `/api/quote/random` | No | Get a random quote |

### Map & Extension Library

Admins upload unofficial maps, rule sheets, and expansion files from the **Library** tab in the admin dashboard (or from an extension's detail view). Everyone can browse and download them from `/library.html`.

- Allowed files: PDF, PNG, JPG, WebP, GIF (25 MB maximum).
- Each asset can be tagged as `map`, `extension`, or `other` and associated with an extension and/or a track.
- Image maps can optionally be applied as a track's map background during upload.
- Identical files are de-duplicated by SHA-256 and stored once under `media/assets/`.
- Asset bytes are served only through `/api/assets/{id}/file` (inline preview), `/api/assets/{id}/thumbnail`, and `/api/assets/{id}/download`; the raw `media/assets/` path returns 404 so the API stays in control of access and headers.

### System

| Method | Endpoint | Auth | Description |
|--------|----------|------|-------------|
| `GET` | `/api/version` | No | Get application version |
| `POST` | `/api/mcp` | Bearer (`MCP_TOKEN`) | Personal MCP server (Streamable HTTP); read-only unless `MCP_WRITES` is enabled |
| `GET` | `/ws` | No | WebSocket endpoint for live race updates |
| `GET` | `/docs` | No | Swagger UI documentation |
| `GET` | `/api-docs` | No | OpenAPI spec (JSON) |

> \* Login endpoint requires setup flag for initial admin creation. After setup, standard credentials required.

## 📈 Statistics & Analytics

### Head-to-Head Comparison
Compare two racers across all season races they've both participated in:
```
GET /api/stats/head-to-head?racer1=1&racer2=2
```
Returns total races together, wins per racer, and average finishing positions.

### Points Progression
Track cumulative points growth for any racer across a season:
```
GET /api/stats/points-progression?racer_id=1
```
Returns an ordered array of cumulative points after each race, suitable for line charts.

### Streaks
See which racers have the longest active and all-time streaks:
```
GET /api/stats/streaks
```
Tracks three streak types per racer:
- **wins** - Consecutive 1st place finishes
- **podiums** - Consecutive top-3 finishes
- **dnf** - Consecutive Did Not Finish results

### ELO Ratings
ELO-style skill ratings computed from all pairwise race results:
```
GET /api/stats/elo
```
Uses K=32 with 1500 starting rating. Each race creates pairwise comparisons between every two racers. Ratings update after each race and are sorted descending.

### Export to CSV
Download all racer statistics as a CSV file:
```
GET /api/stats/export
```
Returns a CSV file with columns: ID, Name, Car, Points, Rank, Races, Wins, Gold, Silver, Bronze, Fastest Laps, DNF, DNS.

### Track Performance Breakdown
Analyze performance per track:
```
GET /api/stats/track-performance           # Overview of all tracks
GET /api/stats/track-performance?racer_id=1 # Per-racer track breakdown
```
Without racer_id: returns track summaries with unique driver counts.
With racer_id: returns wins, podiums, races, and average finishing position per track for that racer.

## 🖥️ TRMNL E-Ink Display

Heat ships two TRMNL e-ink device plugins for a [TRMNL](https://usetrmnl.com) display.

### Heat Championship Stats (`trmnl/`)

Shows the latest race results and the current season championship standings.

- **Endpoint**: `GET /api/trmnl/summary` — public, unauthenticated, read-only. Returns the most recent **finalized** round (finishing order with points, top 10) and the top 8 of the season standings (active season, falling back to the most recent season).
- **Plugin directory**: `trmnl/` contains `settings.yml` and the four layout templates (`full.liquid`, `half_horizontal.liquid`, `half_vertical.liquid`, `quadrant.liquid`) required by the TRMNL plugin framework (v2.x).
- **Install**: point the plugin's `url` custom field at your Heat instance (e.g. `https://heat.example.com`); the plugin polls `<instance>/api/trmnl/summary` every 60 minutes. The `trmnl/` directory is the publishable artifact for an official TRMNL recipe.

### Heat Next Race (`trmnl-next-race/`)

Geared towards the next race: a countdown to the upcoming race, the latest results (top 3) and the championship standings (top 5).

- **Endpoint**: `GET /api/trmnl/next-race` — public, unauthenticated, read-only. Returns the next scheduled race (`race_date`, track, country, laps, `days_remaining` computed server-side — `next_race` is `null` when no race is scheduled, and the plugin shows a "Next race not scheduled" state), the most recent **finalized** round (top 3 results), and the top 5 of the season standings.
- **Plugin directory**: `trmnl-next-race/` contains `settings.yml` and the four layout templates required by the TRMNL plugin framework (v2.x).
- **Install**: point the plugin's `url` custom field at your Heat instance (e.g. `https://heat.example.com`); the plugin polls `<instance>/api/trmnl/next-race` every 60 minutes. Configure the upcoming race date under the admin race info page (field `next race date`, format `YYYY-MM-DD`).
- **Note**: the display reflects the championship — finalized round snapshots — not the manual race history archive, so the two views may diverge.

## 🔐 Racer Sign-in (Telegram & Website)

Racers can sign in with the email address on file for their racer profile (managed by an admin under **Settings → Racer Emails**). Sign-in is passwordless: the app emails a single-use link that both links the Telegram chat and opens the personal website session.

- **Telegram**: in a private chat with the bot, send `/login` and follow the prompt (or `/login you@example.com`). Once linked, `/mystats` shows career, current-season, and recent-form stats, and `/myupgrades` shows owned upgrades read-only. `/logout` unlinks the chat.
- **Website**: visit `/me.html` and enter your email to receive a sign-in link, or open the link from the bot. `/me.html` shows personal stats plus upgrade buy/equip management.
- **Configuration**: set `PUBLIC_BASE_URL` to the publicly reachable URL of your instance (e.g. `https://heat.example.com`) so emailed links point at the right host. When unset, links fall back to the request host — which is the localhost address when the Telegram bot requests them, so setting this is strongly recommended in production.

## 🤖 MCP Server

Heat exposes a personal [Model Context Protocol](https://modelcontextprotocol.io/)
server over Streamable HTTP at `POST /api/mcp`. Authentication is a static
bearer token from the `MCP_TOKEN` environment variable; leave it
unset or empty to disable the endpoint (every request then receives `401`). The
tools operate on the same global championship data as the web UI and never
expose player session tokens, API keys, SMTP/Telegram/WLED/AI settings,
backups or other secrets.

Read tools are always available. Mutating (write) tools are opt-in and are only
listed/callable when `MCP_WRITES` is truthy (`1`, `true`, `yes`, `enabled`,
case-insensitive). Set `MCP_WRITES=enabled` to turn them on. Write calls use the
same core DB/service operations and validation/cascades as the admin API.

```bash
# Set a long random token on the server (and in docker-compose / your .env)
MCP_TOKEN="$(openssl rand -hex 32)"

# Opt in to write tools (deployment default is off / read-only)
MCP_WRITES=enabled
```

Read tools:

| Tool | Description |
|---|---|
| `list_seasons` | Championship seasons, newest first, optionally filtered by status |
| `list_racers` | Racers with rank, points, car and team, optionally filtered by name |
| `list_tracks` | Track catalog with country, length, lap record and board-game flag |
| `racer_stats_by_season` | Racer stats from finalized round snapshots (all racers or one) |
| `season_standings` | Season championship standings ordered by points |
| `head_to_head` | Two-racer comparison: races, wins each way, average finishes |
| `get_stats` | Consistency ratings, podium streaks and ELO ratings |
| `list_race_history` | Archived season/oneoff races, newest first |

Write tools (only exposed when `MCP_WRITES` is enabled):

| Tool | Description |
|---|---|
| `upsert_racer`, `update_racer_ranks`, `delete_racer` | Create/update racers, bulk ranks, racer cascade delete |
| `update_race_info` | Current race country/track/laps/next race date |
| `save_track`, `delete_track`, `set_board_game_tracks` | Track CRUD and board-game track selection |
| `save_race_history`, `delete_race_history`, `delete_oneoff_race` | Archive/delete race history and one-off races |
| `create_season`, `archive_season`, `delete_season` | Season lifecycle |
| `take_round_snapshot`, `update_round_scores`, `finalize_round`, `rename_round`, `delete_round_snapshot` | Round snapshots/scores/finalization |
| `post_race_state` | Race lifecycle transitions (start/pause/resume/stop) |
| `save_quote`, `delete_quote` | Quote CRUD |
| `save_team`, `delete_team`, `assign_team` | Team CRUD and racer assignment |
| `add_heat_card`, `delete_heat_card` | Heat card tracking |
| `add_gear_shift`, `delete_gear_shift` | Gear shift log |
| `save_upgrade_card`, `delete_upgrade_card` | Upgrade card catalog |
| `buy_player_upgrade`, `toggle_player_upgrade`, `delete_player_upgrade` | Racer upgrade ownership/equip |
| `assign_legend_ability`, `toggle_legend_ability` | Racer legend abilities |
| `set_weather`, `delete_weather` | Weather condition windows |
| `add_turbo_log`, `delete_turbo_log` | Turbo usage log |
| `delete_lap_records`, `delete_race_event` | Delete lap history for a race / a race event |

Write parity intentionally excludes settings and secrets (AI, email/SMTP,
Telegram, WLED incl. arm/test, OTel, umami, backups incl. manual backup/logs),
test endpoints, driver share-token generation, file uploads, admin
users/sessions and account deletion.

Example OpenCode remote MCP configuration:

```json
{
  "mcp": {
    "servers": {
      "heat": {
        "type": "remote",
        "url": "https://heat.example.com/api/mcp",
        "headers": {
          "Authorization": "Bearer {file:/root/.config/opencode/secrets/heat_mcp_token}"
        },
        "oauth": false,
        "disabled": false,
        "codemode": false
      }
    }
  }
}
```

Store the same token in the referenced secret file and keep that file readable
only by its owner (`chmod 600`).

## 🖼️ Embedding in iframes (Slidev, OBS, dashboards)

By default Heat refuses to be framed (`X-Frame-Options: DENY`, `frame-ancestors 'none'`) to prevent clickjacking. To embed a Heat page — for example the live race view in a [Slidev](https://sli.dev) presentation or an OBS browser source — opt in with the `HEAT_FRAME_ANCESTORS` environment variable:

```bash
# Allow one specific presenter origin (e.g. the Slidev dev server)
HEAT_FRAME_ANCESTORS="http://localhost:3030" ./heat-server

# ...or allow any origin
HEAT_FRAME_ANCESTORS="*" ./heat-server
```

The value is applied as the CSP `frame-ancestors` directive; `'self'` is always included when listing origins. Login-protected pages stay safe even with `*`: session cookies are `SameSite=Strict`, so browsers do not send them inside cross-site iframes.

## 🐳 Docker Deployment

### Build Image

```bash
docker build -t heat-server .
```

### Run with Docker Compose

```bash
# Start the application
docker-compose up -d

# View logs
docker-compose logs -f heat-server

# Stop the application
docker-compose down
```

The application will be available at [http://localhost:6270](http://localhost:6270)

### Data Persistence

- **Local**: Database stored as `heat.db` in the working directory; images in `static/images`
- **Docker**: Database stored in `heat-db` volume at `/db/heat.db`; images in `heat-data` volume at `/app/images`

To remove persistent data:
```bash
docker-compose down -v
```

## 🛠️ Development

```bash
# Stop current container
docker-compose down

# Rebuild and start
docker-compose build && docker-compose up -d
```

## ⚠️ Troubleshooting

### Build Errors

| Error | Solution |
|-------|----------|
| `no C compiler found` | Install build essentials: `sudo apt-get install build-essential` |
| `sqlite3.h not found` | Install dev packages: `sudo apt-get install libsqlite3-dev` |

### Runtime Errors

| Issue | Solution |
|-------|----------|
| Port 6270 in use | Change port in `docker-compose.yml` |
| Database locked | Ensure only one instance is running |

## 📄 License

MIT License - see [LICENSE](LICENSE) for details.
