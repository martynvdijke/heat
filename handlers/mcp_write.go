package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"heat/app"
	"heat/models"
	"heat/racing"
)

// mcpWritesEnabled reports whether mutating MCP tools are exposed. It is read
// per request so operators can flip MCP_WRITES without a code change and tests
// can exercise both states through the environment.
func mcpWritesEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MCP_WRITES"))) {
	case "1", "true", "yes", "enabled":
		return true
	default:
		return false
	}
}

// decodeMCPWriteArgs is the strict argument decoder for write tools: unknown
// fields and trailing JSON are rejected so a typo cannot silently mutate data.
func decodeMCPWriteArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid tool arguments: %v", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("invalid tool arguments: unexpected trailing data")
	}
	return nil
}

func mcpObj(desc string, props map[string]any, required ...string) map[string]any {
	s := map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
		"description":          desc,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func mcpStr(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func mcpInt(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

func mcpBool(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func mcpNum(desc string) map[string]any {
	return map[string]any{"type": "number", "description": desc}
}

func mcpWriteTool(name, desc string, schema map[string]any) map[string]any {
	return map[string]any{"name": name, "description": desc, "inputSchema": schema}
}

func mcpWriteToolDefinitions() []map[string]any {
	rankUpdates := map[string]any{
		"type": "array",
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":   mcpInt("Racer ID."),
				"rank": mcpInt("New rank (non-negative)."),
			},
			"required":             []string{"id", "rank"},
			"additionalProperties": false,
		},
		"description": "Array of {id, rank} pairs.",
	}
	raceResult := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"racer_id":      mcpInt("Existing racer ID."),
			"racer_name":    mcpStr("Racer display name (defaults to the stored racer name)."),
			"position":      mcpInt("Finishing position (1-based)."),
			"points":        mcpInt("Ignored: championship points are derived server-side from position/finish state."),
			"fastest_lap":   mcpBool("Whether the racer set the fastest lap."),
			"finished":      mcpBool("Whether the racer finished (default true)."),
			"did_not_start": mcpBool("Whether the racer did not start (default false)."),
		},
		"required":             []string{"racer_id", "position"},
		"additionalProperties": false,
	}
	scoreItem := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":          mcpInt("Round snapshot score ID."),
			"snapshot_id": mcpInt("Optional snapshot ID; must match the snapshot being updated if supplied."),
			"racer_id":    mcpInt("Ignored on update; the score row's racer is authoritative."),
			"racer_name":  mcpStr("Ignored on update; the score row's racer name is authoritative."),
			"points":      mcpInt("Ignored: points are derived server-side."),
			"position":    mcpInt("Finishing position (0 allowed when DNF/DNS)."),
			"dnf":         mcpBool("Did not finish."),
			"dns":         mcpBool("Did not start."),
			"spins":       mcpInt("Spins count (non-negative)."),
			"overheated":  mcpInt("Overheated count (non-negative)."),
		},
		"required":             []string{"id", "position"},
		"additionalProperties": false,
	}

	return []map[string]any{
		// Racers / race management
		mcpWriteTool("upsert_racer", "Create a racer (omit id or id=0) or update an existing racer. Name is required; omitted fields keep their existing value on update and use defaults on create.", mcpInputSchema(map[string]any{
			"id":              mcpInt("Racer ID to update; omit or 0 to create."),
			"name":            mcpStr("Racer name (required, non-empty)."),
			"profile_picture": mcpStr("Profile picture URL."),
			"car_color":       mcpStr("Car color."),
			"car_name":        mcpStr("Car name."),
			"points":          mcpInt("Points (non-negative)."),
			"rank":            mcpInt("Rank (non-negative)."),
			"position":        mcpInt("Board/race position (non-negative)."),
			"team_id":         mcpInt("Existing team ID, or 0 for no team."),
		}, "name")),
		mcpWriteTool("update_racer_ranks", "Batch-update racer ranks in one transaction. Accepts `updates` (or alias `ranks`) as an array of {id, rank} pairs.", mcpInputSchema(map[string]any{
			"updates": rankUpdates,
			"ranks":   rankUpdates,
		})),
		mcpWriteTool("delete_racer", "Delete a racer and run the full racer cascade (stats, sessions, tokens and anonymised historical rows).", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing racer ID."),
		}, "id")),
		mcpWriteTool("update_race_info", "Update the current race info (country, track, laps, next race date). Omitted fields keep the previous values.", mcpInputSchema(map[string]any{
			"country":        mcpStr("Country."),
			"track":          mcpStr("Track display name."),
			"track_id":       mcpStr("Existing track ID (defaults to monza)."),
			"laps":           mcpInt("Race lap count (1-1000)."),
			"next_race_date": mcpStr("Next race date as YYYY-MM-DD, or empty to unset."),
		})),
		mcpWriteTool("save_track", "Create or update a track in the catalog. Required on create: id, name, country and length_km.", mcpInputSchema(map[string]any{
			"id":              mcpStr("Track ID (required)."),
			"name":            mcpStr("Track name."),
			"country":         mcpStr("Track country."),
			"geojson":         mcpStr("Track GeoJSON."),
			"length_km":       mcpInt("Track length in km (> 0)."),
			"lap_record":      mcpStr("Lap record text."),
			"use_map_image":   mcpBool("Use an uploaded map image instead of GeoJSON."),
			"map_image_url":   mcpStr("Map image URL."),
			"refresh_geojson": mcpBool("Whether GeoJSON refreshes live."),
			"extension_id":    mcpInt("Existing extension ID (0 allowed)."),
			"module_id":       mcpInt("Existing module ID (0 allowed); overrides extension_id with the module's extension."),
		}, "id")),
		mcpWriteTool("delete_track", "Delete a track and its board-game/asset associations.", mcpInputSchema(map[string]any{
			"id": mcpStr("Existing track ID."),
		}, "id")),
		mcpWriteTool("set_board_game_tracks", "Replace the board-game track list with the submitted track IDs; every ID must exist.", mcpInputSchema(map[string]any{
			"track_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Existing track IDs."},
		}, "track_ids")),
		mcpWriteTool("save_race_history", "Archive a completed race to race history with results. Championship points and race stats are derived server-side.", mcpInputSchema(map[string]any{
			"name":       mcpStr("Race name (defaults to race_date)."),
			"race_date":  mcpStr("Race date YYYY-MM-DD (defaults to today)."),
			"country":    mcpStr("Country."),
			"track":      mcpStr("Track name."),
			"track_id":   mcpStr("Existing track ID."),
			"total_laps": mcpInt("Total laps (> 0)."),
			"race_type":  map[string]any{"type": "string", "enum": []string{"season", "oneoff"}, "description": "Race type (default season)."},
			"season_id":  mcpInt("Existing season ID; omit for automatic active-season linkage."),
			"results":    map[string]any{"type": "array", "items": raceResult, "description": "Finishing results."},
		})),
		mcpWriteTool("delete_race_history", "Delete a race history entry and its results.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing race history ID."),
		}, "id")),
		mcpWriteTool("create_season", "Create a new active season, optionally linked to existing gameplay modules.", mcpInputSchema(map[string]any{
			"name":    mcpStr("Season name (required)."),
			"modules": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "Existing module IDs."},
		}, "name")),
		mcpWriteTool("archive_season", "Archive a season and set its end date to today.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing season ID."),
		}, "id")),
		mcpWriteTool("delete_season", "Delete a season, its round snapshots/scores and module links.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing season ID."),
		}, "id")),

		// Race state / rounds
		mcpWriteTool("take_round_snapshot", "Create a draft round snapshot for a season, seeded from current racer standings.", mcpInputSchema(map[string]any{
			"race_name": mcpStr("Race name (defaults to Round YYYY-MM-DD)."),
			"round":     mcpInt("Round number (0 = next available)."),
			"season_id": mcpInt("Existing non-archived season ID (required)."),
		}, "season_id")),
		mcpWriteTool("update_round_scores", "Update scores for a round snapshot. Points and podiums are derived server-side; applying changes on a final round updates totals with deltas.", mcpInputSchema(map[string]any{
			"id":     mcpInt("Existing round snapshot ID."),
			"scores": map[string]any{"type": "array", "items": scoreItem, "description": "Score updates."},
		}, "id", "scores")),
		mcpWriteTool("finalize_round", "Finalize a round snapshot, applying points and stats to racer totals.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing round snapshot ID."),
		}, "id")),
		mcpWriteTool("rename_round", "Rename a round snapshot's race name.", mcpInputSchema(map[string]any{
			"id":        mcpInt("Existing round snapshot ID."),
			"race_name": mcpStr("New race name (required)."),
		}, "id", "race_name")),
		mcpWriteTool("delete_round_snapshot", "Delete a round snapshot and its scores, reversing applied results first if it was final.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing round snapshot ID."),
		}, "id")),
		mcpWriteTool("post_race_state", "Apply a race lifecycle transition (start, pause, resume or stop) to the server-authoritative race state.", mcpInputSchema(map[string]any{
			"action":     map[string]any{"type": "string", "enum": []string{"start", "pause", "resume", "stop"}, "description": "Lifecycle action."},
			"total_laps": mcpInt("Total laps (optional, used with start; 0-10000)."),
		}, "action")),
		mcpWriteTool("delete_oneoff_race", "Delete a one-off race history entry and its results.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing one-off race history ID."),
		}, "id")),

		// Content / mechanics
		mcpWriteTool("save_quote", "Create or update a quote. Text is required; author defaults to Commentator.", mcpInputSchema(map[string]any{
			"id":     mcpInt("Quote ID to update; omit or 0 to create."),
			"text":   mcpStr("Quote text (required)."),
			"author": mcpStr("Quote author (defaults to Commentator)."),
		}, "text")),
		mcpWriteTool("delete_quote", "Delete a quote by ID.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing quote ID."),
		}, "id")),
		mcpWriteTool("save_team", "Create or update a team. Name is required and unique; color defaults to #d40000.", mcpInputSchema(map[string]any{
			"id":    mcpInt("Team ID to update; omit or 0 to create."),
			"name":  mcpStr("Team name (required, unique)."),
			"color": mcpStr("Team color (default #d40000)."),
		}, "name")),
		mcpWriteTool("delete_team", "Delete a team and unassign its racers.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing team ID."),
		}, "id")),
		mcpWriteTool("assign_team", "Assign a racer to an existing team, or pass team_id=0 to unassign.", mcpInputSchema(map[string]any{
			"racer_id": mcpInt("Existing racer ID."),
			"team_id":  mcpInt("Existing team ID, or 0."),
		}, "racer_id", "team_id")),
		mcpWriteTool("add_heat_card", "Add a heat/stress card to a racer's deck.", mcpInputSchema(map[string]any{
			"racer_id":  mcpInt("Existing racer ID."),
			"location":  map[string]any{"type": "string", "enum": []string{"engine", "hand", "discard", "deck"}, "description": "Card location."},
			"card_type": map[string]any{"type": "string", "enum": []string{"heat", "stress", "boost"}, "description": "Card type (default heat)."},
			"lap_added": mcpInt("Lap the card was added (non-negative)."),
		}, "racer_id", "location")),
		mcpWriteTool("delete_heat_card", "Delete a heat card by ID.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing heat card ID."),
		}, "id")),
		mcpWriteTool("add_gear_shift", "Record a gear shift for a racer.", mcpInputSchema(map[string]any{
			"racer_id": mcpInt("Existing racer ID."),
			"race_id":  mcpInt("Race ID (0 for the live race; non-negative)."),
			"lap":      mcpInt("Lap number (>= 1)."),
			"gear":     mcpInt("Gear (1-5)."),
			"stress":   mcpInt("Stress added (0-20)."),
		}, "racer_id", "lap", "gear")),
		mcpWriteTool("delete_gear_shift", "Delete a gear shift record by ID.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing gear shift ID."),
		}, "id")),
		mcpWriteTool("save_upgrade_card", "Create or update an upgrade/legendary/sponsorship card.", mcpInputSchema(map[string]any{
			"id":           mcpInt("Card ID to update; omit or 0 to create."),
			"name":         mcpStr("Card name (required on create)."),
			"description":  mcpStr("Card description."),
			"card_type":    map[string]any{"type": "string", "enum": []string{"upgrade", "legendary", "sponsorship"}, "description": "Card type (default upgrade)."},
			"cost":         mcpInt("Cost (non-negative)."),
			"effects":      mcpStr("Effects JSON string."),
			"extension_id": mcpInt("Existing extension ID (0 allowed)."),
		})),
		mcpWriteTool("delete_upgrade_card", "Delete an upgrade card and all racer ownership rows for it.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing upgrade card ID."),
		}, "id")),
		mcpWriteTool("buy_player_upgrade", "Buy an upgrade card for a racer.", mcpInputSchema(map[string]any{
			"racer_id":   mcpInt("Existing racer ID."),
			"upgrade_id": mcpInt("Existing upgrade card ID."),
			"season_id":  mcpInt("Season ID (0 allowed; otherwise must exist)."),
			"round":      mcpInt("Round bought (non-negative)."),
		}, "racer_id", "upgrade_id")),
		mcpWriteTool("toggle_player_upgrade", "Equip or unequip a racer upgrade.", mcpInputSchema(map[string]any{
			"id":       mcpInt("Existing player upgrade ID."),
			"equipped": mcpBool("Whether the upgrade is equipped."),
		}, "id", "equipped")),
		mcpWriteTool("delete_player_upgrade", "Delete a racer's owned upgrade row.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing player upgrade ID."),
		}, "id")),
		mcpWriteTool("assign_legend_ability", "Assign an owned legend ability to a racer.", mcpInputSchema(map[string]any{
			"racer_id":   mcpInt("Existing racer ID."),
			"ability_id": mcpInt("Existing (owned) legend ability ID."),
		}, "racer_id", "ability_id")),
		mcpWriteTool("toggle_legend_ability", "Activate or deactivate an assigned legend ability.", mcpInputSchema(map[string]any{
			"id":     mcpInt("Existing racer legend ability ID."),
			"active": mcpBool("Whether the ability is active."),
		}, "id", "active")),
		mcpWriteTool("set_weather", "Create or update a weather condition window.", mcpInputSchema(map[string]any{
			"id":            mcpInt("Weather ID to update; omit or 0 to create."),
			"race_id":       mcpInt("Race ID (0 for the live race; non-negative)."),
			"condition":     map[string]any{"type": "string", "enum": []string{"dry", "damp", "wet", "torrential"}, "description": "Weather condition."},
			"lap_start":     mcpInt("Start lap (>= 1)."),
			"lap_end":       mcpInt("End lap (>= lap_start)."),
			"grip_modifier": mcpNum("Grip modifier (> 0)."),
		})),
		mcpWriteTool("delete_weather", "Delete a weather condition window by ID.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing weather ID."),
		}, "id")),
		mcpWriteTool("add_turbo_log", "Record turbo usage for a racer on a lap.", mcpInputSchema(map[string]any{
			"racer_id":   mcpInt("Existing racer ID."),
			"race_id":    mcpInt("Race ID (0 for the live race; non-negative)."),
			"lap":        mcpInt("Lap number (>= 1)."),
			"times_used": mcpInt("Times used (>= 1)."),
		}, "racer_id", "lap")),
		mcpWriteTool("delete_turbo_log", "Delete a turbo log entry by ID.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing turbo log ID."),
		}, "id")),
		mcpWriteTool("delete_lap_records", "Delete all lap records for a race ID (including 0 for the live race).", mcpInputSchema(map[string]any{
			"race_id": mcpInt("Race ID (non-negative)."),
		}, "race_id")),
		mcpWriteTool("delete_race_event", "Delete a race event by ID.", mcpInputSchema(map[string]any{
			"id": mcpInt("Existing race event ID."),
		}, "id")),
	}
}

func (h *MCPHandler) callWriteTool(name string, rawArgs json.RawMessage) (any, error) {
	switch name {
	case "upsert_racer":
		return h.writeUpsertRacer(rawArgs)
	case "update_racer_ranks":
		return h.writeUpdateRacerRanks(rawArgs)
	case "delete_racer":
		return h.writeDeleteRacer(rawArgs)
	case "update_race_info":
		return h.writeUpdateRaceInfo(rawArgs)
	case "save_track":
		return h.writeSaveTrack(rawArgs)
	case "delete_track":
		return h.writeDeleteTrack(rawArgs)
	case "set_board_game_tracks":
		return h.writeSetBoardGameTracks(rawArgs)
	case "save_race_history":
		return h.writeSaveRaceHistory(rawArgs)
	case "delete_race_history":
		return h.writeDeleteRaceHistory(rawArgs)
	case "create_season":
		return h.writeCreateSeason(rawArgs)
	case "archive_season":
		return h.writeArchiveSeason(rawArgs)
	case "delete_season":
		return h.writeDeleteSeason(rawArgs)
	case "take_round_snapshot":
		return h.writeTakeRoundSnapshot(rawArgs)
	case "update_round_scores":
		return h.writeUpdateRoundScores(rawArgs)
	case "finalize_round":
		return h.writeFinalizeRound(rawArgs)
	case "rename_round":
		return h.writeRenameRound(rawArgs)
	case "delete_round_snapshot":
		return h.writeDeleteRoundSnapshot(rawArgs)
	case "post_race_state":
		return h.writePostRaceState(rawArgs)
	case "delete_oneoff_race":
		return h.writeDeleteOneOffRace(rawArgs)
	case "save_quote":
		return h.writeSaveQuote(rawArgs)
	case "delete_quote":
		return h.writeDeleteQuote(rawArgs)
	case "save_team":
		return h.writeSaveTeam(rawArgs)
	case "delete_team":
		return h.writeDeleteTeam(rawArgs)
	case "assign_team":
		return h.writeAssignTeam(rawArgs)
	case "add_heat_card":
		return h.writeAddHeatCard(rawArgs)
	case "delete_heat_card":
		return h.writeDeleteHeatCard(rawArgs)
	case "add_gear_shift":
		return h.writeAddGearShift(rawArgs)
	case "delete_gear_shift":
		return h.writeDeleteGearShift(rawArgs)
	case "save_upgrade_card":
		return h.writeSaveUpgradeCard(rawArgs)
	case "delete_upgrade_card":
		return h.writeDeleteUpgradeCard(rawArgs)
	case "buy_player_upgrade":
		return h.writeBuyPlayerUpgrade(rawArgs)
	case "toggle_player_upgrade":
		return h.writeTogglePlayerUpgrade(rawArgs)
	case "delete_player_upgrade":
		return h.writeDeletePlayerUpgrade(rawArgs)
	case "assign_legend_ability":
		return h.writeAssignLegendAbility(rawArgs)
	case "toggle_legend_ability":
		return h.writeToggleLegendAbility(rawArgs)
	case "set_weather":
		return h.writeSetWeather(rawArgs)
	case "delete_weather":
		return h.writeDeleteWeather(rawArgs)
	case "add_turbo_log":
		return h.writeAddTurboLog(rawArgs)
	case "delete_turbo_log":
		return h.writeDeleteTurboLog(rawArgs)
	case "delete_lap_records":
		return h.writeDeleteLapRecords(rawArgs)
	case "delete_race_event":
		return h.writeDeleteRaceEvent(rawArgs)
	default:
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
}

func (h *MCPHandler) rowExists(ctx context.Context, table string, id any) (bool, error) {
	var count int
	query := fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE id = ?", table)
	if err := h.S.DB.QueryRowContext(ctx, query, id).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func (h *MCPHandler) requireRow(ctx context.Context, table, label string, id any) error {
	ok, err := h.rowExists(ctx, table, id)
	if err != nil {
		return fmt.Errorf("failed to look up %s", label)
	}
	if !ok {
		return fmt.Errorf("%s %v not found", label, id)
	}
	return nil
}

func (h *MCPHandler) core() *Handler {
	return &Handler{S: h.S}
}

func (h *MCPHandler) invalidateStatsCache(prefix string) {
	if h.S != nil && h.S.StatsCache != nil {
		h.S.StatsCache.InvalidatePrefix(prefix)
	}
}

func (h *MCPHandler) broadcastRacersSafe() {
	if h.S != nil && h.S.BroadcastRacers != nil {
		h.S.BroadcastRacers()
	}
}

func validHexOrColor(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 64
}

// ---------------------------------------------------------------------------
// Racers / race management
// ---------------------------------------------------------------------------

func (h *MCPHandler) writeUpsertRacer(raw json.RawMessage) (any, error) {
	var args struct {
		ID             *int    `json:"id"`
		Name           *string `json:"name"`
		ProfilePicture *string `json:"profile_picture"`
		CarColor       *string `json:"car_color"`
		CarName        *string `json:"car_name"`
		Points         *int    `json:"points"`
		Rank           *int    `json:"rank"`
		Position       *int    `json:"position"`
		TeamID         *int    `json:"team_id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	id := 0
	if args.ID != nil {
		id = *args.ID
	}
	if id < 0 {
		return nil, fmt.Errorf("id must be non-negative")
	}
	if args.Name == nil || strings.TrimSpace(*args.Name) == "" {
		return nil, fmt.Errorf("name is required and must be non-empty")
	}
	name := strings.TrimSpace(*args.Name)
	ctx := context.Background()

	// Load existing values for update, or defaults for create.
	var profilePicture, carColor, carName string
	var points, rank, position, teamID int
	exists := false
	if id > 0 {
		err := h.S.DB.QueryRowContext(ctx, "SELECT name, profile_picture, car_color, car_name, points, rank, position, COALESCE(team_id, 0) FROM racers WHERE id = ?", id).
			Scan(&name, &profilePicture, &carColor, &carName, &points, &rank, &position, &teamID)
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("racer %d not found", id)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to look up racer")
		}
		exists = true
		name = strings.TrimSpace(*args.Name)
	}
	if args.ProfilePicture != nil {
		profilePicture = *args.ProfilePicture
	}
	if args.CarColor != nil {
		carColor = *args.CarColor
	}
	if args.CarName != nil {
		carName = *args.CarName
	}
	if args.Points != nil {
		points = *args.Points
	}
	if args.Rank != nil {
		rank = *args.Rank
	}
	if args.Position != nil {
		position = *args.Position
	}
	if args.TeamID != nil {
		teamID = *args.TeamID
	}
	if points < 0 || rank < 0 || position < 0 {
		return nil, fmt.Errorf("points, rank and position must be non-negative")
	}
	if teamID < 0 {
		return nil, fmt.Errorf("team_id must be non-negative")
	}
	if teamID > 0 {
		if err := h.requireRow(ctx, "teams", "team", teamID); err != nil {
			return nil, err
		}
	}

	if !exists {
		res, err := h.S.DB.ExecContext(ctx,
			"INSERT INTO racers (name, profile_picture, car_color, car_name, points, rank, position, team_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			name, profilePicture, carColor, carName, points, rank, position, teamID)
		if err != nil {
			return nil, fmt.Errorf("failed to create racer")
		}
		newID, err := res.LastInsertId()
		if err != nil {
			return nil, fmt.Errorf("failed to create racer")
		}
		id = int(newID)
	} else {
		if _, err := h.S.DB.ExecContext(ctx,
			"UPDATE racers SET name=?, profile_picture=?, car_color=?, car_name=?, points=?, rank=?, position=?, team_id=? WHERE id=?",
			name, profilePicture, carColor, carName, points, rank, position, teamID, id); err != nil {
			return nil, fmt.Errorf("failed to update racer")
		}
	}
	h.broadcastRacersSafe()
	return map[string]any{"id": id, "ok": true}, nil
}

func (h *MCPHandler) writeUpdateRacerRanks(raw json.RawMessage) (any, error) {
	type rankUpdate struct {
		ID   int `json:"id"`
		Rank int `json:"rank"`
	}
	var args struct {
		Updates []rankUpdate `json:"updates"`
		Ranks   []rankUpdate `json:"ranks"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	updates := append([]rankUpdate{}, args.Updates...)
	updates = append(updates, args.Ranks...)
	if len(updates) == 0 {
		return nil, fmt.Errorf("updates is required and must contain at least one {id, rank} entry")
	}
	seen := map[int]bool{}
	for _, u := range updates {
		if u.ID <= 0 {
			return nil, fmt.Errorf("each update requires a positive id")
		}
		if u.Rank < 0 {
			return nil, fmt.Errorf("rank must be non-negative")
		}
		if seen[u.ID] {
			return nil, fmt.Errorf("duplicate racer id %d in updates", u.ID)
		}
		seen[u.ID] = true
	}

	ctx := context.Background()
	tx, err := h.S.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to update racer ranks")
	}
	defer tx.Rollback()
	for _, u := range updates {
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM racers WHERE id = ?", u.ID).Scan(&exists); err != nil {
			return nil, fmt.Errorf("failed to look up racer")
		}
		if exists == 0 {
			return nil, fmt.Errorf("racer %d not found", u.ID)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE racers SET rank = ? WHERE id = ?", u.Rank, u.ID); err != nil {
			return nil, fmt.Errorf("failed to update racer rank")
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to update racer ranks")
	}
	h.broadcastRacersSafe()
	return map[string]any{"ok": true, "updated": len(updates)}, nil
}

func (h *MCPHandler) writeDeleteRacer(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	if err := h.core().deleteRacer(ctx, args.ID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("racer %d not found", args.ID)
		}
		return nil, fmt.Errorf("failed to delete racer")
	}
	h.S.RacerSessionsMu.Lock()
	for token, sess := range h.S.RacerSessions {
		if sess.RacerID == args.ID {
			delete(h.S.RacerSessions, token)
		}
	}
	h.S.RacerSessionsMu.Unlock()
	h.broadcastRacersSafe()
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}

func (h *MCPHandler) writeUpdateRaceInfo(raw json.RawMessage) (any, error) {
	var args struct {
		Country      *string `json:"country"`
		Track        *string `json:"track"`
		TrackID      *string `json:"track_id"`
		Laps         *int    `json:"laps"`
		NextRaceDate *string `json:"next_race_date"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.Country == nil && args.Track == nil && args.TrackID == nil && args.Laps == nil && args.NextRaceDate == nil {
		return nil, fmt.Errorf("at least one race info field is required")
	}
	ctx := context.Background()
	country, track, trackID, nextRaceDate := "Italy", "Monza", "monza", ""
	laps := 53
	err := h.S.DB.QueryRowContext(ctx, "SELECT country, track, COALESCE(track_id, 'monza'), laps, COALESCE(next_race_date, '') FROM race_info ORDER BY id DESC LIMIT 1").
		Scan(&country, &track, &trackID, &laps, &nextRaceDate)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("failed to load race info")
	}
	if args.Country != nil {
		country = *args.Country
	}
	if args.Track != nil {
		track = *args.Track
	}
	if args.TrackID != nil {
		trackID = strings.TrimSpace(*args.TrackID)
	}
	if args.Laps != nil {
		laps = *args.Laps
	}
	if args.NextRaceDate != nil {
		nextRaceDate = strings.TrimSpace(*args.NextRaceDate)
	}
	if trackID == "" {
		trackID = "monza"
	}
	if laps <= 0 || laps > 1000 {
		return nil, fmt.Errorf("laps must be between 1 and 1000")
	}
	if nextRaceDate != "" {
		if _, err := time.Parse("2006-01-02", nextRaceDate); err != nil {
			return nil, fmt.Errorf("next_race_date must be in YYYY-MM-DD format")
		}
	}
	if err := h.requireRow(ctx, "tracks", "track", trackID); err != nil {
		return nil, err
	}
	if _, err := h.S.DB.ExecContext(ctx,
		"INSERT INTO race_info (country, track, track_id, laps, next_race_date) VALUES (?, ?, ?, ?, ?)",
		country, track, trackID, laps, nextRaceDate); err != nil {
		return nil, fmt.Errorf("failed to update race info")
	}
	return map[string]any{
		"ok":             true,
		"country":        country,
		"track":          track,
		"track_id":       trackID,
		"laps":           laps,
		"next_race_date": nextRaceDate,
	}, nil
}

func (h *MCPHandler) writeSaveTrack(raw json.RawMessage) (any, error) {
	var args struct {
		ID             string  `json:"id"`
		Name           *string `json:"name"`
		Country        *string `json:"country"`
		GeoJSON        *string `json:"geojson"`
		LengthKm       *int    `json:"length_km"`
		LapRecord      *string `json:"lap_record"`
		UseMapImage    *bool   `json:"use_map_image"`
		MapImageURL    *string `json:"map_image_url"`
		RefreshGeoJSON *bool   `json:"refresh_geojson"`
		ExtensionID    *int    `json:"extension_id"`
		ModuleID       *int    `json:"module_id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(args.ID)
	if id == "" {
		return nil, fmt.Errorf("id is required")
	}
	ctx := context.Background()
	name, country, geojson, lapRecord, mapImageURL := "", "", "", "", ""
	lengthKm, useMapImage, refreshGeoJSON, extensionID, moduleID := 0, 0, 1, 0, 0
	exists := false
	err := h.S.DB.QueryRowContext(ctx, `SELECT name, country, COALESCE(geojson,''), COALESCE(length_km,0), COALESCE(lap_record,''),
		COALESCE(use_map_image,0), COALESCE(map_image_url,''), COALESCE(refresh_geojson,1), COALESCE(extension_id,0), COALESCE(module_id,0)
		FROM tracks WHERE id = ?`, id).
		Scan(&name, &country, &geojson, &lengthKm, &lapRecord, &useMapImage, &mapImageURL, &refreshGeoJSON, &extensionID, &moduleID)
	if err == sql.ErrNoRows {
		exists = false
	} else if err != nil {
		return nil, fmt.Errorf("failed to look up track")
	} else {
		exists = true
	}
	if args.Name != nil {
		name = strings.TrimSpace(*args.Name)
	}
	if args.Country != nil {
		country = strings.TrimSpace(*args.Country)
	}
	if args.GeoJSON != nil {
		geojson = *args.GeoJSON
	}
	if args.LengthKm != nil {
		lengthKm = *args.LengthKm
	}
	if args.LapRecord != nil {
		lapRecord = *args.LapRecord
	}
	if args.UseMapImage != nil {
		useMapImage = boolToInt(*args.UseMapImage)
	}
	if args.MapImageURL != nil {
		mapImageURL = *args.MapImageURL
	}
	if args.RefreshGeoJSON != nil {
		refreshGeoJSON = boolToInt(*args.RefreshGeoJSON)
	}
	if args.ExtensionID != nil {
		extensionID = *args.ExtensionID
	}
	if args.ModuleID != nil {
		moduleID = *args.ModuleID
	}
	if name == "" || country == "" {
		return nil, fmt.Errorf("name and country are required")
	}
	if lengthKm <= 0 || lengthKm > 100000 {
		return nil, fmt.Errorf("length_km must be positive")
	}
	if extensionID < 0 || moduleID < 0 {
		return nil, fmt.Errorf("extension_id and module_id must be non-negative")
	}
	if moduleID > 0 {
		var modExt int
		err := h.S.DB.QueryRowContext(ctx, "SELECT extension_id FROM modules WHERE id = ?", moduleID).Scan(&modExt)
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("module %d not found", moduleID)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to look up module")
		}
		if modExt > 0 {
			extensionID = modExt
		}
	} else if extensionID > 0 {
		if err := h.requireRow(ctx, "extensions", "extension", extensionID); err != nil {
			return nil, err
		}
	}
	if !exists {
		if _, err := h.S.DB.ExecContext(ctx, `INSERT INTO tracks (id, name, country, geojson, length_km, lap_record, use_map_image, map_image_url, refresh_geojson, extension_id, module_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, name, country, geojson, lengthKm, lapRecord, useMapImage, mapImageURL, refreshGeoJSON, extensionID, moduleID); err != nil {
			return nil, fmt.Errorf("failed to create track")
		}
	} else {
		if _, err := h.S.DB.ExecContext(ctx, `UPDATE tracks SET name=?, country=?, geojson=?, length_km=?, lap_record=?, use_map_image=?, map_image_url=?, refresh_geojson=?, extension_id=?, module_id=? WHERE id=?`,
			name, country, geojson, lengthKm, lapRecord, useMapImage, mapImageURL, refreshGeoJSON, extensionID, moduleID, id); err != nil {
			return nil, fmt.Errorf("failed to update track")
		}
	}
	return map[string]any{"ok": true, "id": id}, nil
}

func (h *MCPHandler) writeDeleteTrack(raw json.RawMessage) (any, error) {
	var args struct {
		ID string `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(args.ID)
	if id == "" {
		return nil, fmt.Errorf("id is required")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "tracks", "track", id); err != nil {
		return nil, err
	}
	tx, err := h.S.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to delete track")
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM tracks WHERE id = ?", id); err != nil {
		return nil, fmt.Errorf("failed to delete track")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM board_game_tracks WHERE track_id = ?", id); err != nil {
		return nil, fmt.Errorf("failed to delete track")
	}
	if _, err := tx.ExecContext(ctx, "UPDATE assets SET track_id = '' WHERE track_id = ?", id); err != nil {
		return nil, fmt.Errorf("failed to delete track")
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to delete track")
	}
	return map[string]any{"ok": true, "deleted_id": id}, nil
}

func (h *MCPHandler) writeSetBoardGameTracks(raw json.RawMessage) (any, error) {
	var args struct {
		TrackIDs *[]string `json:"track_ids"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.TrackIDs == nil {
		return nil, fmt.Errorf("track_ids is required")
	}
	ctx := context.Background()
	seen := map[string]bool{}
	ids := make([]string, 0, len(*args.TrackIDs))
	for _, id := range *args.TrackIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil, fmt.Errorf("track_ids must not contain empty IDs")
		}
		if seen[id] {
			continue
		}
		if err := h.requireRow(ctx, "tracks", "track", id); err != nil {
			return nil, err
		}
		seen[id] = true
		ids = append(ids, id)
	}
	tx, err := h.S.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to set board game tracks")
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM board_game_tracks"); err != nil {
		return nil, fmt.Errorf("failed to set board game tracks")
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO board_game_tracks (track_id) VALUES (?)", id); err != nil {
			return nil, fmt.Errorf("failed to set board game tracks")
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to set board game tracks")
	}
	return map[string]any{"ok": true, "count": len(ids), "track_ids": ids}, nil
}

func (h *MCPHandler) writeSaveRaceHistory(raw json.RawMessage) (any, error) {
	type resultArg struct {
		RacerID     int    `json:"racer_id"`
		RacerName   string `json:"racer_name"`
		Position    int    `json:"position"`
		Points      *int   `json:"points"`
		FastestLap  bool   `json:"fastest_lap"`
		Finished    *bool  `json:"finished"`
		DidNotStart bool   `json:"did_not_start"`
	}
	var args struct {
		Name      string      `json:"name"`
		RaceDate  string      `json:"race_date"`
		Country   string      `json:"country"`
		Track     string      `json:"track"`
		TrackID   string      `json:"track_id"`
		TotalLaps *int        `json:"total_laps"`
		RaceType  string      `json:"race_type"`
		SeasonID  *int        `json:"season_id"`
		Results   []resultArg `json:"results"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	ctx := context.Background()
	raceType := strings.ToLower(strings.TrimSpace(args.RaceType))
	if raceType == "" {
		raceType = "season"
	}
	if raceType != "season" && raceType != "oneoff" {
		return nil, fmt.Errorf("race_type must be season or oneoff")
	}
	raceDate := strings.TrimSpace(args.RaceDate)
	if raceDate == "" {
		raceDate = time.Now().Format("2006-01-02")
	} else if _, err := time.Parse("2006-01-02", raceDate); err != nil {
		return nil, fmt.Errorf("race_date must be in YYYY-MM-DD format")
	}
	name := strings.TrimSpace(args.Name)
	if name == "" {
		name = raceDate
	}
	if args.TotalLaps == nil || *args.TotalLaps <= 0 || *args.TotalLaps > 1000 {
		return nil, fmt.Errorf("total_laps is required and must be between 1 and 1000")
	}
	totalLaps := *args.TotalLaps
	trackID := strings.TrimSpace(args.TrackID)
	if trackID != "" {
		if err := h.requireRow(ctx, "tracks", "track", trackID); err != nil {
			return nil, err
		}
	}
	if args.SeasonID != nil && *args.SeasonID < 0 {
		return nil, fmt.Errorf("season_id must be non-negative")
	}
	if args.SeasonID != nil && *args.SeasonID > 0 {
		if err := h.requireRow(ctx, "seasons", "season", *args.SeasonID); err != nil {
			return nil, err
		}
	}

	type preparedResult struct {
		RacerID     int
		RacerName   string
		Position    int
		Points      int
		FastestLap  bool
		Finished    bool
		DidNotStart bool
	}
	isOneOff := raceType == "oneoff"
	prepared := make([]preparedResult, 0, len(args.Results))
	seenRacers := map[int]bool{}
	for i, res := range args.Results {
		if res.RacerID <= 0 {
			return nil, fmt.Errorf("results[%d].racer_id must be positive", i)
		}
		if seenRacers[res.RacerID] {
			return nil, fmt.Errorf("duplicate racer_id %d in results", res.RacerID)
		}
		seenRacers[res.RacerID] = true
		var storedName string
		err := h.S.DB.QueryRowContext(ctx, "SELECT name FROM racers WHERE id = ?", res.RacerID).Scan(&storedName)
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("racer %d not found", res.RacerID)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to look up racer")
		}
		racerName := strings.TrimSpace(res.RacerName)
		if racerName == "" {
			racerName = storedName
		}
		if res.Position <= 0 || res.Position > 1000 {
			return nil, fmt.Errorf("results[%d].position must be between 1 and 1000", i)
		}
		finished := true
		if res.Finished != nil {
			finished = *res.Finished
		}
		points := 0
		if finished && !res.DidNotStart {
			points = racing.PointsForPosition(res.Position)
		}
		prepared = append(prepared, preparedResult{
			RacerID:     res.RacerID,
			RacerName:   racerName,
			Position:    res.Position,
			Points:      points,
			FastestLap:  res.FastestLap,
			Finished:    finished,
			DidNotStart: res.DidNotStart,
		})
	}

	var seasonID any
	if args.SeasonID != nil && *args.SeasonID > 0 {
		seasonID = *args.SeasonID
	} else if !isOneOff {
		var sid int
		if err := h.S.DB.QueryRowContext(ctx, "SELECT id FROM seasons WHERE status = 'active' ORDER BY id DESC LIMIT 1").Scan(&sid); err == nil && sid > 0 {
			seasonID = sid
		} else if err := h.S.DB.QueryRowContext(ctx, "SELECT id FROM seasons ORDER BY id DESC LIMIT 1").Scan(&sid); err == nil && sid > 0 {
			seasonID = sid
		}
	}

	result, err := h.S.DB.ExecContext(ctx,
		"INSERT INTO race_history (name, race_date, country, track, track_id, total_laps, race_type, season_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		name, raceDate, args.Country, args.Track, trackID, totalLaps, raceType, seasonID)
	if err != nil {
		return nil, fmt.Errorf("failed to save race history")
	}
	raceID, err := result.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("failed to save race history")
	}

	for _, res := range prepared {
		if _, err := h.S.DB.ExecContext(ctx,
			"INSERT INTO race_results (race_id, racer_id, racer_name, position, points, fastest_lap) VALUES (?, ?, ?, ?, ?, ?)",
			raceID, res.RacerID, res.RacerName, res.Position, res.Points, boolToInt(res.FastestLap)); err != nil {
			return nil, fmt.Errorf("failed to save race results")
		}
		if !isOneOff {
			if _, err := h.S.DB.ExecContext(ctx, `INSERT INTO racer_stats (racer_id, races, wins, gold, silver, bronze, fastest_laps, dnf, dns) VALUES (?, 1, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(racer_id) DO UPDATE SET
				races = races + 1,
				wins = wins + excluded.wins,
				gold = gold + excluded.gold,
				silver = silver + excluded.silver,
				bronze = bronze + excluded.bronze,
				fastest_laps = fastest_laps + excluded.fastest_laps,
				dnf = dnf + excluded.dnf,
				dns = dns + excluded.dns`,
				res.RacerID,
				boolToInt(res.Position == 1),
				boolToInt(res.Position == 1),
				boolToInt(res.Position == 2),
				boolToInt(res.Position == 3),
				boolToInt(res.FastestLap),
				boolToInt(!res.Finished && !res.DidNotStart),
				boolToInt(res.DidNotStart)); err != nil {
				return nil, fmt.Errorf("failed to update racer stats")
			}
		}
	}

	if !isOneOff && len(prepared) > 0 {
		winner, second, third := "", "", ""
		for _, res := range prepared {
			switch res.Position {
			case 1:
				winner = res.RacerName
			case 2:
				second = res.RacerName
			case 3:
				third = res.RacerName
			}
		}
		h.core().NotifyRaceWinner(winner, args.Track)
		if second != "" && third != "" {
			h.core().NotifyRacePodium(winner, second, third, args.Track)
		}
	}
	h.core().enqueueTelegram(models.TelegramEvent{Kind: "race_saved", RaceID: int(raceID)})
	h.invalidateStatsCache("stats:")

	emailResults := make([]models.RaceResult, 0, len(prepared))
	for _, res := range prepared {
		emailResults = append(emailResults, models.RaceResult{
			RacerID:    res.RacerID,
			RacerName:  res.RacerName,
			Position:   res.Position,
			Points:     res.Points,
			FastestLap: res.FastestLap,
			Finished:   res.Finished,
		})
	}
	go h.core().SendRaceEmail(name, args.Country, args.Track, totalLaps, emailResults)
	return map[string]any{"id": int(raceID)}, nil
}

func (h *MCPHandler) writeDeleteRaceHistory(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "race_history", "race", args.ID); err != nil {
		return nil, err
	}
	tx, err := h.S.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to delete race history")
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM race_results WHERE race_id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete race history")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM race_history WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete race history")
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to delete race history")
	}
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}

func (h *MCPHandler) writeCreateSeason(raw json.RawMessage) (any, error) {
	var args struct {
		Name    string `json:"name"`
		Modules []int  `json:"modules"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(args.Name)
	if name == "" {
		return nil, fmt.Errorf("name is required and must be non-empty")
	}
	ctx := context.Background()
	seen := map[int]bool{}
	moduleIDs := make([]int, 0, len(args.Modules))
	for _, moduleID := range args.Modules {
		if moduleID <= 0 {
			return nil, fmt.Errorf("modules must contain positive IDs")
		}
		if seen[moduleID] {
			continue
		}
		if err := h.requireRow(ctx, "modules", "module", moduleID); err != nil {
			return nil, err
		}
		seen[moduleID] = true
		moduleIDs = append(moduleIDs, moduleID)
	}
	tx, err := h.S.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create season")
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "INSERT INTO seasons (name, start_date, status) VALUES (?, date('now'), 'active')", name)
	if err != nil {
		return nil, fmt.Errorf("failed to create season")
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("failed to create season")
	}
	for _, moduleID := range moduleIDs {
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO season_modules (season_id, module_id) VALUES (?, ?)", id, moduleID); err != nil {
			return nil, fmt.Errorf("failed to create season")
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to create season")
	}
	return map[string]any{"id": int(id), "name": name}, nil
}

func (h *MCPHandler) writeArchiveSeason(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "seasons", "season", args.ID); err != nil {
		return nil, err
	}
	if _, err := h.S.DB.ExecContext(ctx, "UPDATE seasons SET status = 'archived', end_date = date('now') WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to archive season")
	}
	return map[string]any{"ok": true, "id": args.ID, "status": "archived"}, nil
}

func (h *MCPHandler) writeDeleteSeason(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "seasons", "season", args.ID); err != nil {
		return nil, err
	}
	tx, err := h.S.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to delete season")
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM round_snapshot_scores WHERE snapshot_id IN (SELECT id FROM round_snapshots WHERE season_id = ?)", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete season")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM round_snapshots WHERE season_id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete season")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM season_modules WHERE season_id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete season")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM seasons WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete season")
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to delete season")
	}
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}

// ---------------------------------------------------------------------------
// Rounds / race state
// ---------------------------------------------------------------------------

func (h *MCPHandler) writeTakeRoundSnapshot(raw json.RawMessage) (any, error) {
	var args struct {
		RaceName string `json:"race_name"`
		Round    int    `json:"round"`
		SeasonID int    `json:"season_id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.SeasonID <= 0 {
		return nil, fmt.Errorf("season_id is required and must be positive")
	}
	if args.Round < 0 || args.Round > 100000 {
		return nil, fmt.Errorf("round must be non-negative")
	}
	raceName := strings.TrimSpace(args.RaceName)
	if raceName == "" {
		raceName = time.Now().Format("Round 2006-01-02")
	}
	ctx := context.Background()
	var seasonStatus string
	err := h.S.DB.QueryRowContext(ctx, "SELECT status FROM seasons WHERE id = ?", args.SeasonID).Scan(&seasonStatus)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("season %d not found", args.SeasonID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up season")
	}
	if seasonStatus == "archived" {
		return nil, fmt.Errorf("cannot create rounds in an archived season")
	}
	roundNum := args.Round
	if roundNum == 0 {
		if err := h.S.DB.QueryRowContext(ctx, "SELECT COALESCE(MAX(round), 0) + 1 FROM round_snapshots WHERE season_id = ?", args.SeasonID).Scan(&roundNum); err != nil {
			return nil, fmt.Errorf("failed to determine round number")
		}
	}

	type racerScore struct {
		ID     int
		Name   string
		Points int
	}
	rows, err := h.S.DB.QueryContext(ctx, "SELECT id, name, points FROM racers ORDER BY points DESC, name ASC")
	if err != nil {
		return nil, fmt.Errorf("failed to query racers")
	}
	var scores []racerScore
	for rows.Next() {
		var s racerScore
		if err := rows.Scan(&s.ID, &s.Name, &s.Points); err != nil {
			continue
		}
		scores = append(scores, s)
	}
	rows.Close()

	tx, err := h.S.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create round snapshot")
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "INSERT INTO round_snapshots (season_id, race_name, race_date, round, status) VALUES (?, ?, ?, ?, 'draft')",
		args.SeasonID, raceName, time.Now().Format("2006-01-02"), roundNum)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, fmt.Errorf("round number %d already exists in this season", roundNum)
		}
		return nil, fmt.Errorf("failed to create round snapshot")
	}
	snapshotID, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("failed to create round snapshot")
	}
	if len(scores) > 0 {
		query := "INSERT INTO round_snapshot_scores (snapshot_id, racer_id, racer_name, points, position, dnf, dns, spins, overheated) VALUES "
		buildArgs := make([]any, 0, len(scores)*9)
		for i, s := range scores {
			if i > 0 {
				query += ", "
			}
			query += "(?, ?, ?, ?, ?, 0, 0, 0, 0)"
			buildArgs = append(buildArgs, snapshotID, s.ID, s.Name, racing.PointsForPosition(i+1), i+1)
		}
		if _, err := tx.ExecContext(ctx, query, buildArgs...); err != nil {
			return nil, fmt.Errorf("failed to create round snapshot scores")
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to create round snapshot")
	}
	h.broadcastRacersSafe()
	return map[string]any{"id": int(snapshotID), "round": roundNum}, nil
}

func (h *MCPHandler) writeUpdateRoundScores(raw json.RawMessage) (any, error) {
	type scoreArg struct {
		ID         int    `json:"id"`
		SnapshotID int    `json:"snapshot_id"`
		RacerID    int    `json:"racer_id"`
		RacerName  string `json:"racer_name"`
		Points     int    `json:"points"`
		Position   int    `json:"position"`
		DNF        bool   `json:"dnf"`
		DNS        bool   `json:"dns"`
		Spins      int    `json:"spins"`
		Overheated int    `json:"overheated"`
	}
	var args struct {
		ID     int        `json:"id"`
		Scores []scoreArg `json:"scores"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	if len(args.Scores) == 0 {
		return nil, fmt.Errorf("scores is required and must contain at least one score")
	}
	for i, sc := range args.Scores {
		if sc.ID <= 0 {
			return nil, fmt.Errorf("scores[%d].id must be positive", i)
		}
		if sc.SnapshotID != 0 && sc.SnapshotID != args.ID {
			return nil, fmt.Errorf("scores[%d].snapshot_id does not match id", i)
		}
		if sc.Position < 0 || sc.Position > 1000 {
			return nil, fmt.Errorf("scores[%d].position must be between 0 and 1000", i)
		}
		if sc.Spins < 0 || sc.Spins > 1000 {
			return nil, fmt.Errorf("scores[%d].spins must be non-negative", i)
		}
		if sc.Overheated < 0 || sc.Overheated > 1000 {
			return nil, fmt.Errorf("scores[%d].overheated must be non-negative", i)
		}
	}
	ctx := context.Background()
	var status string
	var seasonID int
	err := h.S.DB.QueryRowContext(ctx, "SELECT status, season_id FROM round_snapshots WHERE id = ?", args.ID).Scan(&status, &seasonID)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("round %d not found", args.ID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up round")
	}
	var seasonStatus string
	err = h.S.DB.QueryRowContext(ctx, "SELECT status FROM seasons WHERE id = ?", seasonID).Scan(&seasonStatus)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("season %d not found", seasonID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up season")
	}
	if seasonStatus == "archived" {
		return nil, fmt.Errorf("cannot edit rounds in an archived season")
	}

	tx, err := h.S.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to update round scores")
	}
	defer tx.Rollback()
	isFinal := status == "final"
	for _, sc := range args.Scores {
		var old struct {
			RacerID           int
			Applied           int
			AppliedPoints     int
			AppliedDNF        int
			AppliedDNS        int
			AppliedSpins      int
			AppliedOverheated int
			AppliedPosition   int
		}
		err := tx.QueryRowContext(ctx,
			"SELECT racer_id, applied, applied_points, applied_dnf, applied_dns, applied_spins, applied_overheated, applied_position FROM round_snapshot_scores WHERE id = ? AND snapshot_id = ?",
			sc.ID, args.ID).
			Scan(&old.RacerID, &old.Applied, &old.AppliedPoints, &old.AppliedDNF, &old.AppliedDNS, &old.AppliedSpins, &old.AppliedOverheated, &old.AppliedPosition)
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("score %d does not belong to round", sc.ID)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to look up round score")
		}

		newPoints := scorePointsForPosition(sc.Position, sc.DNF, sc.DNS)
		newDNF := boolToInt(sc.DNF)
		newDNS := boolToInt(sc.DNS)
		newPosition := effectivePodiumPosition(sc.Position, sc.DNF, sc.DNS)

		if isFinal {
			if _, err := tx.ExecContext(ctx,
				"UPDATE round_snapshot_scores SET points = ?, position = ?, dnf = ?, dns = ?, spins = ?, overheated = ?, applied = 1, applied_points = ?, applied_dnf = ?, applied_dns = ?, applied_spins = ?, applied_overheated = ?, applied_position = ? WHERE id = ? AND snapshot_id = ?",
				newPoints, sc.Position, newDNF, newDNS, sc.Spins, sc.Overheated, newPoints, newDNF, newDNS, sc.Spins, sc.Overheated, newPosition, sc.ID, args.ID); err != nil {
				return nil, fmt.Errorf("failed to update round score")
			}
			if _, err := tx.ExecContext(ctx, "UPDATE racers SET points = MAX(0, points + ?) WHERE id = ?", newPoints-old.AppliedPoints, old.RacerID); err != nil {
				return nil, fmt.Errorf("failed to update racer points")
			}
			if err := ensureRacerStats(tx, old.RacerID); err != nil {
				return nil, fmt.Errorf("failed to update racer stats")
			}
			oldWins, oldGold, oldSilver, oldBronze := racing.PodiumForPosition(old.AppliedPosition)
			newWins, newGold, newSilver, newBronze := racing.PodiumForPosition(newPosition)
			if _, err := tx.ExecContext(ctx,
				"UPDATE racer_stats SET dnf = MAX(0, dnf + ?), dns = MAX(0, dns + ?), spins = MAX(0, spins + ?), overheated = MAX(0, overheated + ?), wins = MAX(0, wins + ?), gold = MAX(0, gold + ?), silver = MAX(0, silver + ?), bronze = MAX(0, bronze + ?) WHERE racer_id = ?",
				newDNF-old.AppliedDNF, newDNS-old.AppliedDNS, sc.Spins-old.AppliedSpins, sc.Overheated-old.AppliedOverheated,
				newWins-oldWins, newGold-oldGold, newSilver-oldSilver, newBronze-oldBronze, old.RacerID); err != nil {
				return nil, fmt.Errorf("failed to update racer stats")
			}
		} else {
			if _, err := tx.ExecContext(ctx,
				"UPDATE round_snapshot_scores SET points = ?, position = ?, dnf = ?, dns = ?, spins = ?, overheated = ? WHERE id = ? AND snapshot_id = ?",
				newPoints, sc.Position, newDNF, newDNS, sc.Spins, sc.Overheated, sc.ID, args.ID); err != nil {
				return nil, fmt.Errorf("failed to update round score")
			}
		}
	}
	if isFinal {
		if err := recalcRacerRanks(tx); err != nil {
			return nil, fmt.Errorf("failed to recalculate ranks")
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to update round scores")
	}
	h.invalidateStatsCache("stats:")
	h.broadcastRacersSafe()
	return map[string]any{"status": "saved"}, nil
}

func (h *MCPHandler) writeFinalizeRound(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	var status string
	var seasonID int
	var raceName, raceDate string
	err := h.S.DB.QueryRowContext(ctx, "SELECT status, season_id, race_name, race_date FROM round_snapshots WHERE id = ?", args.ID).
		Scan(&status, &seasonID, &raceName, &raceDate)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("round %d not found", args.ID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up round")
	}
	wasFinal := status == "final"
	var seasonStatus string
	err = h.S.DB.QueryRowContext(ctx, "SELECT status FROM seasons WHERE id = ?", seasonID).Scan(&seasonStatus)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("season %d not found", seasonID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up season")
	}
	if seasonStatus == "archived" {
		return nil, fmt.Errorf("cannot finalize rounds in an archived season")
	}

	type score struct {
		ID                int
		RacerID           int
		RacerName         string
		Position          int
		DNF               bool
		DNS               bool
		Spins             int
		Overheated        int
		Applied           int
		AppliedPoints     int
		AppliedDNF        int
		AppliedDNS        int
		AppliedSpins      int
		AppliedOverheated int
		AppliedPosition   int
		Points            int
	}
	rows, err := h.S.DB.QueryContext(ctx,
		"SELECT id, racer_id, racer_name, position, dnf, dns, spins, overheated, applied, applied_points, applied_dnf, applied_dns, applied_spins, applied_overheated, applied_position FROM round_snapshot_scores WHERE snapshot_id = ?",
		args.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to load round scores")
	}
	var scores []score
	var emailScores []models.RoundSnapshotScore
	for rows.Next() {
		var s score
		if err := rows.Scan(&s.ID, &s.RacerID, &s.RacerName, &s.Position, &s.DNF, &s.DNS, &s.Spins, &s.Overheated, &s.Applied, &s.AppliedPoints, &s.AppliedDNF, &s.AppliedDNS, &s.AppliedSpins, &s.AppliedOverheated, &s.AppliedPosition); err != nil {
			continue
		}
		s.Points = scorePointsForPosition(s.Position, s.DNF, s.DNS)
		scores = append(scores, s)
		emailScores = append(emailScores, models.RoundSnapshotScore{
			RacerID: s.RacerID, RacerName: s.RacerName, Points: s.Points,
			Position: s.Position, DNF: s.DNF, DNS: s.DNS, Spins: s.Spins, Overheated: s.Overheated,
		})
	}
	rows.Close()

	tx, err := h.S.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to finalize round")
	}
	defer tx.Rollback()
	for _, s := range scores {
		newDNF := boolToInt(s.DNF)
		newDNS := boolToInt(s.DNS)
		newPosition := effectivePodiumPosition(s.Position, s.DNF, s.DNS)
		newWins, newGold, newSilver, newBronze := racing.PodiumForPosition(newPosition)
		oldWins, oldGold, oldSilver, oldBronze := racing.PodiumForPosition(s.AppliedPosition)

		if s.Applied == 0 {
			if _, err := tx.ExecContext(ctx, "UPDATE racers SET points = points + ? WHERE id = ?", s.Points, s.RacerID); err != nil {
				return nil, fmt.Errorf("failed to update racer points")
			}
			if err := ensureRacerStats(tx, s.RacerID); err != nil {
				return nil, fmt.Errorf("failed to update racer stats")
			}
			if _, err := tx.ExecContext(ctx,
				"UPDATE racer_stats SET races = races + 1, wins = wins + ?, gold = gold + ?, silver = silver + ?, bronze = bronze + ?, dnf = dnf + ?, dns = dns + ?, spins = spins + ?, overheated = overheated + ? WHERE racer_id = ?",
				newWins, newGold, newSilver, newBronze, newDNF, newDNS, s.Spins, s.Overheated, s.RacerID); err != nil {
				return nil, fmt.Errorf("failed to update racer stats")
			}
		} else {
			if _, err := tx.ExecContext(ctx, "UPDATE racers SET points = MAX(0, points + ?) WHERE id = ?", s.Points-s.AppliedPoints, s.RacerID); err != nil {
				return nil, fmt.Errorf("failed to update racer points")
			}
			if err := ensureRacerStats(tx, s.RacerID); err != nil {
				return nil, fmt.Errorf("failed to update racer stats")
			}
			if _, err := tx.ExecContext(ctx,
				"UPDATE racer_stats SET dnf = MAX(0, dnf + ?), dns = MAX(0, dns + ?), spins = MAX(0, spins + ?), overheated = MAX(0, overheated + ?), wins = MAX(0, wins + ?), gold = MAX(0, gold + ?), silver = MAX(0, silver + ?), bronze = MAX(0, bronze + ?) WHERE racer_id = ?",
				newDNF-s.AppliedDNF, newDNS-s.AppliedDNS, s.Spins-s.AppliedSpins, s.Overheated-s.AppliedOverheated,
				newWins-oldWins, newGold-oldGold, newSilver-oldSilver, newBronze-oldBronze, s.RacerID); err != nil {
				return nil, fmt.Errorf("failed to update racer stats")
			}
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE round_snapshot_scores SET points = ?, position = ?, applied = 1, applied_points = ?, applied_dnf = ?, applied_dns = ?, applied_spins = ?, applied_overheated = ?, applied_position = ? WHERE id = ?",
			s.Points, s.Position, s.Points, newDNF, newDNS, s.Spins, s.Overheated, newPosition, s.ID); err != nil {
			return nil, fmt.Errorf("failed to update round score")
		}
	}
	if err := recalcRacerRanks(tx); err != nil {
		return nil, fmt.Errorf("failed to recalculate ranks")
	}
	if _, err := tx.ExecContext(ctx, "UPDATE round_snapshots SET status = 'final' WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to finalize round")
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to finalize round")
	}
	h.invalidateStatsCache("stats:")
	h.broadcastRacersSafe()
	if !wasFinal {
		go h.core().SendRoundEmail(raceName, raceDate, emailScores)
		go h.core().SendRoundPush(raceName)
		h.core().enqueueTelegram(models.TelegramEvent{Kind: "round_final"})
	}
	return map[string]any{"status": "finalized"}, nil
}

func (h *MCPHandler) writeRenameRound(raw json.RawMessage) (any, error) {
	var args struct {
		ID       int    `json:"id"`
		RaceName string `json:"race_name"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	raceName := strings.TrimSpace(args.RaceName)
	if raceName == "" {
		return nil, fmt.Errorf("race_name is required and must be non-empty")
	}
	ctx := context.Background()
	var seasonID int
	err := h.S.DB.QueryRowContext(ctx, "SELECT season_id FROM round_snapshots WHERE id = ?", args.ID).Scan(&seasonID)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("round %d not found", args.ID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up round")
	}
	var seasonStatus string
	err = h.S.DB.QueryRowContext(ctx, "SELECT status FROM seasons WHERE id = ?", seasonID).Scan(&seasonStatus)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("season %d not found", seasonID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up season")
	}
	if seasonStatus == "archived" {
		return nil, fmt.Errorf("cannot edit rounds in an archived season")
	}
	if _, err := h.S.DB.ExecContext(ctx, "UPDATE round_snapshots SET race_name = ? WHERE id = ?", raceName, args.ID); err != nil {
		return nil, fmt.Errorf("failed to rename round")
	}
	return map[string]any{"status": "renamed"}, nil
}

func (h *MCPHandler) writeDeleteRoundSnapshot(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	var seasonID int
	var status string
	err := h.S.DB.QueryRowContext(ctx, "SELECT season_id, COALESCE(status, 'draft') FROM round_snapshots WHERE id = ?", args.ID).Scan(&seasonID, &status)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("round %d not found", args.ID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up round")
	}
	var seasonStatus string
	err = h.S.DB.QueryRowContext(ctx, "SELECT status FROM seasons WHERE id = ?", seasonID).Scan(&seasonStatus)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("season %d not found", seasonID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up season")
	}
	if seasonStatus == "archived" {
		return nil, fmt.Errorf("cannot delete rounds in an archived season")
	}
	tx, err := h.S.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to delete round")
	}
	defer tx.Rollback()
	if status == "final" {
		rows, err := tx.QueryContext(ctx, "SELECT racer_id, applied_points, applied_dnf, applied_dns, applied_spins, applied_overheated, applied_position FROM round_snapshot_scores WHERE snapshot_id = ?", args.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to load round scores")
		}
		type applied struct {
			RacerID         int
			Points          int
			DNF             int
			DNS             int
			Spins           int
			Overheated      int
			AppliedPosition int
		}
		var appliedScores []applied
		for rows.Next() {
			var a applied
			if err := rows.Scan(&a.RacerID, &a.Points, &a.DNF, &a.DNS, &a.Spins, &a.Overheated, &a.AppliedPosition); err != nil {
				continue
			}
			appliedScores = append(appliedScores, a)
		}
		rows.Close()
		for _, a := range appliedScores {
			if _, err := tx.ExecContext(ctx, "UPDATE racers SET points = MAX(0, points - ?) WHERE id = ?", a.Points, a.RacerID); err != nil {
				return nil, fmt.Errorf("failed to reverse racer points")
			}
			if err := ensureRacerStats(tx, a.RacerID); err != nil {
				return nil, fmt.Errorf("failed to update racer stats")
			}
			wins, gold, silver, bronze := racing.PodiumForPosition(a.AppliedPosition)
			if _, err := tx.ExecContext(ctx,
				"UPDATE racer_stats SET races = MAX(0, races - 1), wins = MAX(0, wins - ?), gold = MAX(0, gold - ?), silver = MAX(0, silver - ?), bronze = MAX(0, bronze - ?), dnf = MAX(0, dnf - ?), dns = MAX(0, dns - ?), spins = MAX(0, spins - ?), overheated = MAX(0, overheated - ?) WHERE racer_id = ?",
				wins, gold, silver, bronze, a.DNF, a.DNS, a.Spins, a.Overheated, a.RacerID); err != nil {
				return nil, fmt.Errorf("failed to reverse racer stats")
			}
		}
		if err := recalcRacerRanks(tx); err != nil {
			return nil, fmt.Errorf("failed to recalculate ranks")
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM round_snapshot_scores WHERE snapshot_id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete round scores")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM round_snapshots WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete round")
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to delete round")
	}
	h.invalidateStatsCache("stats:")
	h.broadcastRacersSafe()
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}

func (h *MCPHandler) writePostRaceState(raw json.RawMessage) (any, error) {
	var args struct {
		Action    string `json:"action"`
		TotalLaps int    `json:"total_laps"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(args.Action))
	switch action {
	case "start", "pause", "resume", "stop":
	default:
		return nil, fmt.Errorf("action must be start, pause, resume, or stop")
	}
	if args.TotalLaps < 0 || args.TotalLaps > 10000 {
		return nil, fmt.Errorf("total_laps must be between 0 and 10000")
	}
	st, err := h.S.ApplyRaceAction(action, args.TotalLaps)
	if err != nil {
		if errors.Is(err, app.ErrInvalidRaceState) {
			return nil, fmt.Errorf("invalid race state transition for action %s", action)
		}
		return nil, fmt.Errorf("failed to update race state")
	}
	app.TrySend(h.S, h.S.RaceStateBroadcast, st)
	if standings, err := h.S.ComputeStandings(0); err == nil {
		app.TrySend(h.S, h.S.StandingsBroadcast, standings)
	}
	return st, nil
}

func (h *MCPHandler) writeDeleteOneOffRace(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	var raceType string
	err := h.S.DB.QueryRowContext(ctx, "SELECT COALESCE(race_type, 'season') FROM race_history WHERE id = ?", args.ID).Scan(&raceType)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("race %d not found", args.ID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up race")
	}
	if raceType != "oneoff" {
		return nil, fmt.Errorf("race %d is not a one-off race", args.ID)
	}
	tx, err := h.S.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to delete one-off race")
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM race_results WHERE race_id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete one-off race")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM race_history WHERE id = ? AND race_type = 'oneoff'", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete one-off race")
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to delete one-off race")
	}
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}

// ---------------------------------------------------------------------------
// Content / mechanics
// ---------------------------------------------------------------------------

func (h *MCPHandler) writeSaveQuote(raw json.RawMessage) (any, error) {
	var args struct {
		ID     *int   `json:"id"`
		Text   string `json:"text"`
		Author string `json:"author"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	id := 0
	if args.ID != nil {
		id = *args.ID
	}
	if id < 0 {
		return nil, fmt.Errorf("id must be non-negative")
	}
	text := strings.TrimSpace(args.Text)
	if text == "" {
		return nil, fmt.Errorf("text is required and must be non-empty")
	}
	author := strings.TrimSpace(args.Author)
	if author == "" {
		author = "Commentator"
	}
	ctx := context.Background()
	if id == 0 {
		res, err := h.S.DB.ExecContext(ctx, "INSERT INTO quotes (text, author) VALUES (?, ?)", text, author)
		if err != nil {
			return nil, fmt.Errorf("failed to create quote")
		}
		newID, err := res.LastInsertId()
		if err != nil {
			return nil, fmt.Errorf("failed to create quote")
		}
		id = int(newID)
	} else {
		if err := h.requireRow(ctx, "quotes", "quote", id); err != nil {
			return nil, err
		}
		if _, err := h.S.DB.ExecContext(ctx, "UPDATE quotes SET text=?, author=? WHERE id=?", text, author, id); err != nil {
			return nil, fmt.Errorf("failed to update quote")
		}
	}
	return map[string]any{"id": id, "text": text, "author": author}, nil
}

func (h *MCPHandler) writeDeleteQuote(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "quotes", "quote", args.ID); err != nil {
		return nil, err
	}
	if _, err := h.S.DB.ExecContext(ctx, "DELETE FROM quotes WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete quote")
	}
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}

func (h *MCPHandler) writeSaveTeam(raw json.RawMessage) (any, error) {
	var args struct {
		ID    *int   `json:"id"`
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	id := 0
	if args.ID != nil {
		id = *args.ID
	}
	if id < 0 {
		return nil, fmt.Errorf("id must be non-negative")
	}
	name := strings.TrimSpace(args.Name)
	if name == "" {
		return nil, fmt.Errorf("name is required and must be non-empty")
	}
	color := strings.TrimSpace(args.Color)
	if color == "" {
		color = "#d40000"
	}
	if !validHexOrColor(color) {
		return nil, fmt.Errorf("color must be a non-empty string")
	}
	ctx := context.Background()
	var duplicateID int
	err := h.S.DB.QueryRowContext(ctx, "SELECT id FROM teams WHERE LOWER(name) = LOWER(?) AND id != ? LIMIT 1", name, id).Scan(&duplicateID)
	if err == nil {
		return nil, fmt.Errorf("team name already exists")
	}
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("failed to look up team")
	}
	if id == 0 {
		res, err := h.S.DB.ExecContext(ctx, "INSERT INTO teams (name, color) VALUES (?, ?)", name, color)
		if err != nil {
			return nil, fmt.Errorf("failed to create team")
		}
		newID, err := res.LastInsertId()
		if err != nil {
			return nil, fmt.Errorf("failed to create team")
		}
		id = int(newID)
	} else {
		if err := h.requireRow(ctx, "teams", "team", id); err != nil {
			return nil, err
		}
		if _, err := h.S.DB.ExecContext(ctx, "UPDATE teams SET name=?, color=? WHERE id=?", name, color, id); err != nil {
			return nil, fmt.Errorf("failed to update team")
		}
	}
	return map[string]any{"id": id, "name": name, "color": color}, nil
}

func (h *MCPHandler) writeDeleteTeam(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "teams", "team", args.ID); err != nil {
		return nil, err
	}
	tx, err := h.S.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to delete team")
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE racers SET team_id = 0 WHERE team_id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete team")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM teams WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete team")
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to delete team")
	}
	h.broadcastRacersSafe()
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}

func (h *MCPHandler) writeAssignTeam(raw json.RawMessage) (any, error) {
	var args struct {
		RacerID int `json:"racer_id"`
		TeamID  int `json:"team_id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.RacerID <= 0 {
		return nil, fmt.Errorf("racer_id is required and must be positive")
	}
	if args.TeamID < 0 {
		return nil, fmt.Errorf("team_id must be non-negative")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "racers", "racer", args.RacerID); err != nil {
		return nil, err
	}
	if args.TeamID > 0 {
		if err := h.requireRow(ctx, "teams", "team", args.TeamID); err != nil {
			return nil, err
		}
	}
	res, err := h.S.DB.ExecContext(ctx, "UPDATE racers SET team_id = ? WHERE id = ?", args.TeamID, args.RacerID)
	if err != nil {
		return nil, fmt.Errorf("failed to assign team")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, fmt.Errorf("racer %d not found", args.RacerID)
	}
	h.broadcastRacersSafe()
	return map[string]any{"ok": true, "racer_id": args.RacerID, "team_id": args.TeamID}, nil
}

func (h *MCPHandler) writeAddHeatCard(raw json.RawMessage) (any, error) {
	var args struct {
		RacerID  int    `json:"racer_id"`
		Location string `json:"location"`
		CardType string `json:"card_type"`
		LapAdded int    `json:"lap_added"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.RacerID <= 0 {
		return nil, fmt.Errorf("racer_id is required and must be positive")
	}
	location := strings.ToLower(strings.TrimSpace(args.Location))
	switch location {
	case "engine", "hand", "discard", "deck":
	default:
		return nil, fmt.Errorf("location must be engine, hand, discard, or deck")
	}
	cardType := strings.ToLower(strings.TrimSpace(args.CardType))
	if cardType == "" {
		cardType = "heat"
	}
	switch cardType {
	case "heat", "stress", "boost":
	default:
		return nil, fmt.Errorf("card_type must be heat, stress, or boost")
	}
	if args.LapAdded < 0 || args.LapAdded > 100000 {
		return nil, fmt.Errorf("lap_added must be non-negative")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "racers", "racer", args.RacerID); err != nil {
		return nil, err
	}
	res, err := h.S.DB.ExecContext(ctx,
		"INSERT INTO heat_cards (racer_id, location, card_type, lap_added) VALUES (?, ?, ?, ?)",
		args.RacerID, location, cardType, args.LapAdded)
	if err != nil {
		return nil, fmt.Errorf("failed to add heat card")
	}
	id, _ := res.LastInsertId()
	app.TrySend(h.S, h.S.GameMechanicsBroadcast, models.GameMechanicsUpdate{Type: "heat_cards", RacerID: args.RacerID, Action: "added"})
	return map[string]any{"id": int(id), "ok": true}, nil
}

func (h *MCPHandler) writeDeleteHeatCard(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	var racerID int
	err := h.S.DB.QueryRowContext(ctx, "SELECT racer_id FROM heat_cards WHERE id = ?", args.ID).Scan(&racerID)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("heat card %d not found", args.ID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up heat card")
	}
	if _, err := h.S.DB.ExecContext(ctx, "DELETE FROM heat_cards WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete heat card")
	}
	app.TrySend(h.S, h.S.GameMechanicsBroadcast, models.GameMechanicsUpdate{Type: "heat_cards", RacerID: racerID, Action: "removed"})
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}

func (h *MCPHandler) writeAddGearShift(raw json.RawMessage) (any, error) {
	var args struct {
		RacerID int `json:"racer_id"`
		RaceID  int `json:"race_id"`
		Lap     int `json:"lap"`
		Gear    int `json:"gear"`
		Stress  int `json:"stress"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.RacerID <= 0 {
		return nil, fmt.Errorf("racer_id is required and must be positive")
	}
	if args.RaceID < 0 {
		return nil, fmt.Errorf("race_id must be non-negative")
	}
	if args.Lap < 1 || args.Lap > 100000 {
		return nil, fmt.Errorf("lap must be between 1 and 100000")
	}
	if args.Gear < 1 || args.Gear > 5 {
		return nil, fmt.Errorf("gear must be between 1 and 5")
	}
	if args.Stress < 0 || args.Stress > 20 {
		return nil, fmt.Errorf("stress must be between 0 and 20")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "racers", "racer", args.RacerID); err != nil {
		return nil, err
	}
	res, err := h.S.DB.ExecContext(ctx,
		"INSERT INTO gear_shifts (racer_id, race_id, lap, gear, stress) VALUES (?, ?, ?, ?, ?)",
		args.RacerID, args.RaceID, args.Lap, args.Gear, args.Stress)
	if err != nil {
		return nil, fmt.Errorf("failed to add gear shift")
	}
	id, _ := res.LastInsertId()
	data, _ := json.Marshal(map[string]int{"lap": args.Lap, "gear": args.Gear, "stress": args.Stress})
	app.TrySend(h.S, h.S.GameMechanicsBroadcast, models.GameMechanicsUpdate{
		Type: "gear_shifts", RacerID: args.RacerID, Action: "shifted", Data: data,
	})
	return map[string]any{"id": int(id), "ok": true}, nil
}

func (h *MCPHandler) writeDeleteGearShift(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "gear_shifts", "gear shift", args.ID); err != nil {
		return nil, err
	}
	if _, err := h.S.DB.ExecContext(ctx, "DELETE FROM gear_shifts WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete gear shift")
	}
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}

func (h *MCPHandler) writeSaveUpgradeCard(raw json.RawMessage) (any, error) {
	var args struct {
		ID          *int    `json:"id"`
		Name        *string `json:"name"`
		Description *string `json:"description"`
		CardType    *string `json:"card_type"`
		Cost        *int    `json:"cost"`
		Effects     *string `json:"effects"`
		ExtensionID *int    `json:"extension_id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	id := 0
	if args.ID != nil {
		id = *args.ID
	}
	if id < 0 {
		return nil, fmt.Errorf("id must be non-negative")
	}
	ctx := context.Background()
	name, description, cardType, effects := "", "", "upgrade", "{}"
	cost, extensionID := 0, 0
	exists := false
	if id > 0 {
		err := h.S.DB.QueryRowContext(ctx, "SELECT name, COALESCE(description,''), COALESCE(card_type,'upgrade'), COALESCE(cost,0), COALESCE(effects,'{}'), COALESCE(extension_id,0) FROM upgrade_cards WHERE id = ?", id).
			Scan(&name, &description, &cardType, &cost, &effects, &extensionID)
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("upgrade card %d not found", id)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to look up upgrade card")
		}
		exists = true
	}
	if args.Name != nil {
		name = strings.TrimSpace(*args.Name)
	}
	if args.Description != nil {
		description = *args.Description
	}
	if args.CardType != nil {
		cardType = strings.ToLower(strings.TrimSpace(*args.CardType))
	}
	if args.Cost != nil {
		cost = *args.Cost
	}
	if args.Effects != nil {
		effects = *args.Effects
	}
	if args.ExtensionID != nil {
		extensionID = *args.ExtensionID
	}
	if name == "" {
		return nil, fmt.Errorf("name is required and must be non-empty")
	}
	switch cardType {
	case "upgrade", "legendary", "sponsorship":
	default:
		return nil, fmt.Errorf("card_type must be upgrade, legendary, or sponsorship")
	}
	if cost < 0 || cost > 1000 {
		return nil, fmt.Errorf("cost must be between 0 and 1000")
	}
	if extensionID < 0 {
		return nil, fmt.Errorf("extension_id must be non-negative")
	}
	if extensionID > 0 {
		if err := h.requireRow(ctx, "extensions", "extension", extensionID); err != nil {
			return nil, err
		}
	}
	if !exists {
		res, err := h.S.DB.ExecContext(ctx,
			"INSERT INTO upgrade_cards (name, description, card_type, cost, effects, extension_id) VALUES (?, ?, ?, ?, ?, ?)",
			name, description, cardType, cost, effects, extensionID)
		if err != nil {
			return nil, fmt.Errorf("failed to create upgrade card")
		}
		newID, _ := res.LastInsertId()
		id = int(newID)
	} else {
		if _, err := h.S.DB.ExecContext(ctx,
			"UPDATE upgrade_cards SET name=?, description=?, card_type=?, cost=?, effects=?, extension_id=? WHERE id=?",
			name, description, cardType, cost, effects, extensionID, id); err != nil {
			return nil, fmt.Errorf("failed to update upgrade card")
		}
	}
	return map[string]any{"id": id, "ok": true}, nil
}

func (h *MCPHandler) writeDeleteUpgradeCard(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "upgrade_cards", "upgrade card", args.ID); err != nil {
		return nil, err
	}
	tx, err := h.S.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to delete upgrade card")
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM player_upgrades WHERE upgrade_id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete upgrade card")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM upgrade_cards WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete upgrade card")
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to delete upgrade card")
	}
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}

func (h *MCPHandler) writeBuyPlayerUpgrade(raw json.RawMessage) (any, error) {
	var args struct {
		RacerID     int  `json:"racer_id"`
		UpgradeID   int  `json:"upgrade_id"`
		SeasonID    int  `json:"season_id"`
		Round       int  `json:"round"`
		RoundBought *int `json:"round_bought"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.RacerID <= 0 {
		return nil, fmt.Errorf("racer_id is required and must be positive")
	}
	if args.UpgradeID <= 0 {
		return nil, fmt.Errorf("upgrade_id is required and must be positive")
	}
	if args.SeasonID < 0 {
		return nil, fmt.Errorf("season_id must be non-negative")
	}
	roundBought := args.Round
	if args.RoundBought != nil {
		roundBought = *args.RoundBought
	}
	if roundBought < 0 || roundBought > 100000 {
		return nil, fmt.Errorf("round must be non-negative")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "racers", "racer", args.RacerID); err != nil {
		return nil, err
	}
	if err := h.requireRow(ctx, "upgrade_cards", "upgrade card", args.UpgradeID); err != nil {
		return nil, err
	}
	if args.SeasonID > 0 {
		if err := h.requireRow(ctx, "seasons", "season", args.SeasonID); err != nil {
			return nil, err
		}
	}
	res, err := h.S.DB.ExecContext(ctx,
		"INSERT INTO player_upgrades (racer_id, upgrade_id, season_id, equipped, round_bought) VALUES (?, ?, ?, 1, ?)",
		args.RacerID, args.UpgradeID, args.SeasonID, roundBought)
	if err != nil {
		return nil, fmt.Errorf("failed to buy upgrade")
	}
	id, _ := res.LastInsertId()
	data, _ := json.Marshal(map[string]int{"upgrade_id": args.UpgradeID, "round": roundBought})
	app.TrySend(h.S, h.S.GameMechanicsBroadcast, models.GameMechanicsUpdate{
		Type: "upgrades", RacerID: args.RacerID, Action: "bought", Data: data,
	})
	return map[string]any{"id": int(id), "ok": true}, nil
}

func (h *MCPHandler) writeTogglePlayerUpgrade(raw json.RawMessage) (any, error) {
	var args struct {
		ID       int   `json:"id"`
		Equipped *bool `json:"equipped"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	if args.Equipped == nil {
		return nil, fmt.Errorf("equipped is required")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "player_upgrades", "player upgrade", args.ID); err != nil {
		return nil, err
	}
	equipped := boolToInt(*args.Equipped)
	if _, err := h.S.DB.ExecContext(ctx, "UPDATE player_upgrades SET equipped = ? WHERE id = ?", equipped, args.ID); err != nil {
		return nil, fmt.Errorf("failed to toggle upgrade")
	}
	return map[string]any{"ok": true, "id": args.ID, "equipped": *args.Equipped}, nil
}

func (h *MCPHandler) writeDeletePlayerUpgrade(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "player_upgrades", "player upgrade", args.ID); err != nil {
		return nil, err
	}
	if _, err := h.S.DB.ExecContext(ctx, "DELETE FROM player_upgrades WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete player upgrade")
	}
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}

func (h *MCPHandler) writeAssignLegendAbility(raw json.RawMessage) (any, error) {
	var args struct {
		RacerID   int `json:"racer_id"`
		AbilityID int `json:"ability_id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.RacerID <= 0 {
		return nil, fmt.Errorf("racer_id is required and must be positive")
	}
	if args.AbilityID <= 0 {
		return nil, fmt.Errorf("ability_id is required and must be positive")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "racers", "racer", args.RacerID); err != nil {
		return nil, err
	}
	var extensionID int
	err := h.S.DB.QueryRowContext(ctx, "SELECT COALESCE(extension_id, 0) FROM legend_abilities WHERE id = ?", args.AbilityID).Scan(&extensionID)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("legend ability %d not found", args.AbilityID)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to look up legend ability")
	}
	if extensionID > 0 {
		var owned int
		if err := h.S.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM owned_extensions WHERE extension_id = ?", extensionID).Scan(&owned); err != nil {
			return nil, fmt.Errorf("failed to check extension ownership")
		}
		if owned == 0 {
			return nil, fmt.Errorf("legend ability %d belongs to an unowned extension", args.AbilityID)
		}
	}
	if _, err := h.S.DB.ExecContext(ctx,
		"INSERT OR IGNORE INTO racer_legend_abilities (racer_id, ability_id, active) VALUES (?, ?, 1)",
		args.RacerID, args.AbilityID); err != nil {
		return nil, fmt.Errorf("failed to assign legend ability")
	}
	var id int
	if err := h.S.DB.QueryRowContext(ctx, "SELECT id FROM racer_legend_abilities WHERE racer_id = ? AND ability_id = ?", args.RacerID, args.AbilityID).Scan(&id); err != nil {
		return nil, fmt.Errorf("failed to look up assigned legend ability")
	}
	return map[string]any{"id": id, "ok": true, "racer_id": args.RacerID, "ability_id": args.AbilityID}, nil
}

func (h *MCPHandler) writeToggleLegendAbility(raw json.RawMessage) (any, error) {
	var args struct {
		ID     int   `json:"id"`
		Active *bool `json:"active"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	if args.Active == nil {
		return nil, fmt.Errorf("active is required")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "racer_legend_abilities", "racer legend ability", args.ID); err != nil {
		return nil, err
	}
	active := boolToInt(*args.Active)
	if _, err := h.S.DB.ExecContext(ctx, "UPDATE racer_legend_abilities SET active = ? WHERE id = ?", active, args.ID); err != nil {
		return nil, fmt.Errorf("failed to toggle legend ability")
	}
	return map[string]any{"ok": true, "id": args.ID, "active": *args.Active}, nil
}

func (h *MCPHandler) writeSetWeather(raw json.RawMessage) (any, error) {
	var args struct {
		ID           *int     `json:"id"`
		RaceID       *int     `json:"race_id"`
		Condition    string   `json:"condition"`
		LapStart     *int     `json:"lap_start"`
		LapEnd       *int     `json:"lap_end"`
		GripModifier *float64 `json:"grip_modifier"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	id := 0
	if args.ID != nil {
		id = *args.ID
	}
	if id < 0 {
		return nil, fmt.Errorf("id must be non-negative")
	}
	ctx := context.Background()
	raceID, lapStart, lapEnd := 0, 1, 999
	gripModifier := 1.0
	condition := ""
	exists := false
	if id > 0 {
		err := h.S.DB.QueryRowContext(ctx, "SELECT COALESCE(race_id,0), COALESCE(condition,''), COALESCE(lap_start,1), COALESCE(lap_end,999), COALESCE(grip_modifier,1.0) FROM weather_conditions WHERE id = ?", id).
			Scan(&raceID, &condition, &lapStart, &lapEnd, &gripModifier)
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("weather %d not found", id)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to look up weather")
		}
		exists = true
	}
	if args.RaceID != nil {
		raceID = *args.RaceID
	}
	cond := strings.ToLower(strings.TrimSpace(args.Condition))
	if cond != "" {
		condition = cond
	}
	if args.LapStart != nil {
		lapStart = *args.LapStart
	}
	if args.LapEnd != nil {
		lapEnd = *args.LapEnd
	}
	if args.GripModifier != nil {
		gripModifier = *args.GripModifier
	}
	if raceID < 0 {
		return nil, fmt.Errorf("race_id must be non-negative")
	}
	switch condition {
	case "dry", "damp", "wet", "torrential":
	default:
		return nil, fmt.Errorf("condition must be dry, damp, wet, or torrential")
	}
	if lapStart < 1 || lapStart > 100000 {
		return nil, fmt.Errorf("lap_start must be between 1 and 100000")
	}
	if lapEnd < lapStart || lapEnd > 100000 {
		return nil, fmt.Errorf("lap_end must be >= lap_start and <= 100000")
	}
	if gripModifier <= 0 || gripModifier > 10 {
		return nil, fmt.Errorf("grip_modifier must be greater than 0 and at most 10")
	}
	if !exists {
		res, err := h.S.DB.ExecContext(ctx,
			"INSERT INTO weather_conditions (race_id, condition, lap_start, lap_end, grip_modifier) VALUES (?, ?, ?, ?, ?)",
			raceID, condition, lapStart, lapEnd, gripModifier)
		if err != nil {
			return nil, fmt.Errorf("failed to create weather")
		}
		newID, _ := res.LastInsertId()
		id = int(newID)
	} else {
		if _, err := h.S.DB.ExecContext(ctx,
			"UPDATE weather_conditions SET condition=?, lap_start=?, lap_end=?, grip_modifier=? WHERE id=?",
			condition, lapStart, lapEnd, gripModifier, id); err != nil {
			return nil, fmt.Errorf("failed to update weather")
		}
	}
	w := models.WeatherCondition{
		ID: id, RaceID: raceID, Condition: condition,
		LapStart: lapStart, LapEnd: lapEnd, GripModifier: gripModifier,
	}
	app.TrySend(h.S, h.S.WeatherBroadcast, w)
	h.core().generateWeatherCommentary(raceID, lapStart, condition)
	return map[string]any{"id": id, "ok": true}, nil
}

func (h *MCPHandler) writeDeleteWeather(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "weather_conditions", "weather", args.ID); err != nil {
		return nil, err
	}
	if _, err := h.S.DB.ExecContext(ctx, "DELETE FROM weather_conditions WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete weather")
	}
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}

func (h *MCPHandler) writeAddTurboLog(raw json.RawMessage) (any, error) {
	var args struct {
		RacerID   int `json:"racer_id"`
		RaceID    int `json:"race_id"`
		Lap       int `json:"lap"`
		TimesUsed int `json:"times_used"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.RacerID <= 0 {
		return nil, fmt.Errorf("racer_id is required and must be positive")
	}
	if args.RaceID < 0 {
		return nil, fmt.Errorf("race_id must be non-negative")
	}
	if args.Lap < 1 || args.Lap > 100000 {
		return nil, fmt.Errorf("lap must be between 1 and 100000")
	}
	if args.TimesUsed == 0 {
		args.TimesUsed = 1
	}
	if args.TimesUsed < 1 || args.TimesUsed > 100 {
		return nil, fmt.Errorf("times_used must be between 1 and 100")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "racers", "racer", args.RacerID); err != nil {
		return nil, err
	}
	res, err := h.S.DB.ExecContext(ctx,
		"INSERT INTO turbo_logs (racer_id, race_id, lap, times_used) VALUES (?, ?, ?, ?)",
		args.RacerID, args.RaceID, args.Lap, args.TimesUsed)
	if err != nil {
		return nil, fmt.Errorf("failed to add turbo log")
	}
	id, _ := res.LastInsertId()
	data, _ := json.Marshal(map[string]int{"lap": args.Lap, "times": args.TimesUsed})
	app.TrySend(h.S, h.S.GameMechanicsBroadcast, models.GameMechanicsUpdate{
		Type: "turbo", RacerID: args.RacerID, Action: "used", Data: data,
	})
	return map[string]any{"id": int(id), "ok": true}, nil
}

func (h *MCPHandler) writeDeleteTurboLog(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "turbo_logs", "turbo log", args.ID); err != nil {
		return nil, err
	}
	if _, err := h.S.DB.ExecContext(ctx, "DELETE FROM turbo_logs WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete turbo log")
	}
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}

func (h *MCPHandler) writeDeleteLapRecords(raw json.RawMessage) (any, error) {
	var args struct {
		RaceID *int `json:"race_id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.RaceID == nil {
		return nil, fmt.Errorf("race_id is required")
	}
	if *args.RaceID < 0 {
		return nil, fmt.Errorf("race_id must be non-negative")
	}
	ctx := context.Background()
	res, err := h.S.DB.ExecContext(ctx, "DELETE FROM lap_records WHERE race_id = ?", *args.RaceID)
	if err != nil {
		return nil, fmt.Errorf("failed to delete lap records")
	}
	deleted, _ := res.RowsAffected()
	return map[string]any{"ok": true, "race_id": *args.RaceID, "deleted": deleted}, nil
}

func (h *MCPHandler) writeDeleteRaceEvent(raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPWriteArgs(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id is required and must be positive")
	}
	ctx := context.Background()
	if err := h.requireRow(ctx, "race_events", "race event", args.ID); err != nil {
		return nil, err
	}
	if _, err := h.S.DB.ExecContext(ctx, "DELETE FROM race_events WHERE id = ?", args.ID); err != nil {
		return nil, fmt.Errorf("failed to delete race event")
	}
	return map[string]any{"ok": true, "deleted_id": args.ID}, nil
}
