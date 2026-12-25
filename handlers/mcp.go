package handlers

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"

	"heat/app"
	"heat/models"
	"heat/racing"
)

const (
	mcpServerName       = "heat-mcp"
	mcpServerVersion    = "1.0.0"
	mcpLegacyProtocol   = "2025-11-25"
	mcpMaxRequestBody   = 4 << 20
	mcpDefaultListLimit = 100
	mcpMaxListLimit     = 500
)

// MCPHandler serves a Model Context Protocol server over Streamable HTTP at
// POST /api/mcp. Authentication is a static bearer token read from the
// MCP_TOKEN environment variable; the data is the single global Heat database,
// so no per-user scoping is applied. Read tools are always available. Mutating
// tools are opt-in and only exposed when MCP_WRITES is truthy. Player session
// tokens and other secrets are never exposed by any tool.
type MCPHandler struct {
	S *app.Server
}

func NewMCPHandler(s *app.Server) *MCPHandler {
	return &MCPHandler{S: s}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

var rpcNullID = json.RawMessage("null")

// Handle is the HTTP entry point for /api/mcp. It implements JSON-RPC 2.0
// requests used by MCP Streamable HTTP: POST carries requests and
// notifications; other methods receive 405 with Allow: POST.
func (h *MCPHandler) Handle(c *gin.Context) {
	if c.Request.Method != http.MethodPost {
		c.Header("Allow", "POST")
		c.JSON(http.StatusMethodNotAllowed, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32600, Message: "method not allowed; use POST"},
		})
		return
	}

	if !mcpAuthorized(c.Request) {
		c.Header("WWW-Authenticate", "Bearer")
		c.JSON(http.StatusUnauthorized, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32001, Message: "unauthorized"},
		})
		return
	}
	c.Header("Cache-Control", "no-store")

	body, err := io.ReadAll(io.LimitReader(c.Request.Body, mcpMaxRequestBody+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32700, Message: "failed to read request body"},
		})
		return
	}
	if len(body) > mcpMaxRequestBody {
		c.JSON(http.StatusRequestEntityTooLarge, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32600, Message: "request body too large"},
		})
		return
	}

	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "[") {
		c.JSON(http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32600, Message: "JSON-RPC batch requests are not supported"},
		})
		return
	}

	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		c.JSON(http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32700, Message: "parse error"},
		})
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		id := req.ID
		if len(id) == 0 {
			id = rpcNullID
		}
		c.JSON(http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: -32600, Message: "invalid JSON-RPC request"},
		})
		return
	}

	c.Header("MCP-Protocol-Version", mcpNegotiateProtocol(req))

	// JSON-RPC notifications have no id and expect no response body.
	if len(req.ID) == 0 {
		c.Status(http.StatusAccepted)
		c.Writer.WriteHeaderNow()
		return
	}

	result, rpcErr := h.dispatch(req)
	if rpcErr != nil {
		c.JSON(http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr})
		return
	}
	c.JSON(http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
}

// mcpAuthorized checks the Authorization header against MCP_TOKEN. An unset or
// empty MCP_TOKEN disables the endpoint entirely. Both values are hashed
// before the constant-time comparison so differing lengths do not short-cut.
func mcpAuthorized(r *http.Request) bool {
	expected := os.Getenv("MCP_TOKEN")
	if expected == "" {
		return false
	}
	parts := strings.SplitN(r.Header.Get("Authorization"), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return false
	}
	gotHash := sha256.Sum256([]byte(parts[1]))
	wantHash := sha256.Sum256([]byte(expected))
	return subtle.ConstantTimeCompare(gotHash[:], wantHash[:]) == 1
}

var mcpSupportedProtocols = []string{
	"2024-11-05",
	"2025-03-26",
	"2025-06-18",
	"2025-11-25",
}

func mcpSupportedProtocol(version string) bool {
	for _, v := range mcpSupportedProtocols {
		if version == v {
			return true
		}
	}
	return false
}

func mcpNegotiateProtocol(req rpcRequest) string {
	if req.Method == "initialize" && len(req.Params) > 0 {
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(req.Params, &params) == nil && mcpSupportedProtocol(params.ProtocolVersion) {
			return params.ProtocolVersion
		}
	}
	return mcpLegacyProtocol
}

func (h *MCPHandler) dispatch(req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		version := mcpNegotiateProtocol(req)
		return map[string]any{
			"protocolVersion": version,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    mcpServerName,
				"version": mcpServerVersion,
			},
			"instructions": mcpInstructions(),
		}, nil

	case "ping":
		return map[string]any{}, nil

	case "tools/list":
		writes := mcpWritesEnabled()
		tools := mcpReadToolDefinitions()
		if writes {
			tools = append(tools, mcpWriteToolDefinitions()...)
		}
		return map[string]any{"tools": tools}, nil

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			return nil, &rpcError{Code: -32602, Message: "tools/call requires a tool name"}
		}
		writes := mcpWritesEnabled()
		if !mcpToolExists(params.Name, writes) {
			if !writes && mcpWriteToolExists(params.Name) {
				return mcpToolErrorResult(fmt.Sprintf("write tool %q is disabled: set MCP_WRITES=enabled on the server", params.Name)), nil
			}
			return nil, &rpcError{Code: -32602, Message: fmt.Sprintf("unknown tool: %s", params.Name)}
		}
		result, err := h.callTool(params.Name, params.Arguments)
		if err != nil {
			return mcpToolErrorResult(err.Error()), nil
		}
		return mcpToolResult(result), nil

	case "notifications/initialized", "notifications/cancelled":
		return map[string]any{}, nil

	default:
		if strings.HasPrefix(req.Method, "notifications/") {
			return map[string]any{}, nil
		}
		return nil, &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)}
	}
}

func mcpToolErrorResult(message string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": message}},
		"isError": true,
	}
}

func mcpToolResult(v any) map[string]any {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return mcpToolErrorResult("failed to encode tool result")
	}
	return map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(b)}},
		"structuredContent": v,
	}
}

func mcpInputSchema(props map[string]any, required ...string) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	s := map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func mcpLimitSchema() map[string]any {
	return map[string]any{
		"type":        "integer",
		"minimum":     1,
		"maximum":     mcpMaxListLimit,
		"description": "Maximum number of items to return (default 100, max 500).",
	}
}

func mcpSeasonIDSchema() map[string]any {
	return map[string]any{
		"type":        "integer",
		"minimum":     1,
		"description": "Season ID (omit for all seasons where supported).",
	}
}

func mcpInstructions() string {
	base := "Access your Heat: Pedal to the Metal championship data. Use list_seasons, list_racers and list_tracks for reference data; racer_stats_by_season and season_standings for championship results; head_to_head and get_stats for comparisons, streaks, consistency and ELO; and list_race_history for archived races."
	if mcpWritesEnabled() {
		base += " Write tools are enabled: use them to update championship data. Changes apply to the single global championship database."
	}
	return base
}

func mcpReadToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "list_seasons",
			"description": "List championship seasons, newest first. Optionally filter by status (active or archived).",
			"inputSchema": mcpInputSchema(map[string]any{
				"status": map[string]any{"type": "string", "enum": []string{"active", "archived"}, "description": "Filter by season status."},
				"limit":  mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_racers",
			"description": "List racers with rank, points, car details and team names, ordered by rank. Optionally filter by name.",
			"inputSchema": mcpInputSchema(map[string]any{
				"q":     map[string]any{"type": "string", "description": "Case-insensitive substring match on racer name."},
				"limit": mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_tracks",
			"description": "List tracks in the catalog with country, length, lap record and whether each is in the board game list.",
			"inputSchema": mcpInputSchema(map[string]any{
				"q":     map[string]any{"type": "string", "description": "Case-insensitive substring match on track name or country."},
				"limit": mcpLimitSchema(),
			}),
		},
		{
			"name":        "racer_stats_by_season",
			"description": "Get racer statistics aggregated from finalized round snapshot scores. Provide racer_id for one racer, or omit it for all racers. Omit season_id for all seasons.",
			"inputSchema": mcpInputSchema(map[string]any{
				"season_id": mcpSeasonIDSchema(),
				"racer_id": map[string]any{
					"type":        "integer",
					"minimum":     1,
					"description": "Racer ID for a single-racer breakdown.",
				},
				"limit": mcpLimitSchema(),
			}),
		},
		{
			"name":        "season_standings",
			"description": "Get the championship standings for a season, computed from finalized round snapshot scores, ordered by points.",
			"inputSchema": mcpInputSchema(map[string]any{
				"season_id": mcpSeasonIDSchema(),
				"limit":     mcpLimitSchema(),
			}, "season_id"),
		},
		{
			"name":        "head_to_head",
			"description": "Compare two racers head to head across season races: races together, wins each way and average finishing positions. Omit season_id for all seasons.",
			"inputSchema": mcpInputSchema(map[string]any{
				"racer1":    map[string]any{"type": "integer", "minimum": 1, "description": "First racer ID."},
				"racer2":    map[string]any{"type": "integer", "minimum": 1, "description": "Second racer ID."},
				"season_id": mcpSeasonIDSchema(),
			}, "racer1", "racer2"),
		},
		{
			"name":        "get_stats",
			"description": "Get advanced statistics: consistency ratings, podium streaks and ELO ratings. Choose one kind or all, optionally scoped to a season and racer (racer_id filters streaks).",
			"inputSchema": mcpInputSchema(map[string]any{
				"kind":      map[string]any{"type": "string", "enum": []string{"consistency", "streaks", "elo", "all"}, "description": "Which statistic to compute (default all)."},
				"racer_id":  map[string]any{"type": "integer", "minimum": 1, "description": "For streaks: restrict to one racer. Other kinds ignore it."},
				"season_id": mcpSeasonIDSchema(),
				"limit":     mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_race_history",
			"description": "List archived races from race history, newest first, optionally filtered by race type (season or oneoff).",
			"inputSchema": mcpInputSchema(map[string]any{
				"type":  map[string]any{"type": "string", "enum": []string{"season", "oneoff"}, "description": "Filter by race type."},
				"limit": mcpLimitSchema(),
			}),
		},
	}
}

func mcpToolExists(name string, writes bool) bool {
	for _, t := range mcpReadToolDefinitions() {
		if t["name"] == name {
			return true
		}
	}
	if writes {
		for _, t := range mcpWriteToolDefinitions() {
			if t["name"] == name {
				return true
			}
		}
	}
	return false
}

func mcpWriteToolExists(name string) bool {
	for _, t := range mcpWriteToolDefinitions() {
		if t["name"] == name {
			return true
		}
	}
	return false
}

func decodeMCPArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("invalid tool arguments: %v", err)
	}
	return nil
}

func clampMCPLimit(limit int) int {
	if limit <= 0 {
		return mcpDefaultListLimit
	}
	if limit > mcpMaxListLimit {
		return mcpMaxListLimit
	}
	return limit
}

func (h *MCPHandler) callTool(name string, rawArgs json.RawMessage) (any, error) {
	switch name {
	case "list_seasons":
		return h.toolListSeasons(rawArgs)
	case "list_racers":
		return h.toolListRacers(rawArgs)
	case "list_tracks":
		return h.toolListTracks(rawArgs)
	case "racer_stats_by_season":
		return h.toolRacerStatsBySeason(rawArgs)
	case "season_standings":
		return h.toolSeasonStandings(rawArgs)
	case "head_to_head":
		return h.toolHeadToHead(rawArgs)
	case "get_stats":
		return h.toolGetStats(rawArgs)
	case "list_race_history":
		return h.toolListRaceHistory(rawArgs)
	default:
		if mcpWritesEnabled() && mcpWriteToolExists(name) {
			return h.callWriteTool(name, rawArgs)
		}
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
}

func (h *MCPHandler) toolListSeasons(rawArgs json.RawMessage) (any, error) {
	var args struct {
		Status string `json:"status"`
		Limit  int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	status := strings.ToLower(strings.TrimSpace(args.Status))
	if status != "" && status != "active" && status != "archived" {
		return nil, fmt.Errorf("status must be active or archived")
	}
	query := `SELECT id, name, COALESCE(start_date, ''), COALESCE(end_date, ''), COALESCE(status, ''), COALESCE(created_at, '') FROM seasons`
	var queryArgs []any
	if status != "" {
		query += " WHERE status = ?"
		queryArgs = append(queryArgs, status)
	}
	query += " ORDER BY id DESC LIMIT ?"
	queryArgs = append(queryArgs, clampMCPLimit(args.Limit))

	rows, err := h.S.DB.Query(query, queryArgs...)
	if err != nil {
		return nil, fmt.Errorf("failed to query seasons")
	}
	defer rows.Close()

	seasons := make([]models.Season, 0)
	for rows.Next() {
		var s models.Season
		if rows.Scan(&s.ID, &s.Name, &s.StartDate, &s.EndDate, &s.Status, &s.CreatedAt) != nil {
			continue
		}
		seasons = append(seasons, s)
	}
	return map[string]any{"seasons": seasons, "count": len(seasons)}, nil
}

func (h *MCPHandler) toolListRacers(rawArgs json.RawMessage) (any, error) {
	var args struct {
		Q     string `json:"q"`
		Limit int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	query := `SELECT r.id, r.name, COALESCE(r.profile_picture, ''), COALESCE(r.car_color, ''), COALESCE(r.car_name, ''),
			COALESCE(r.points, 0), COALESCE(r.rank, 0), COALESCE(r.position, 0), COALESCE(r.team_id, 0),
			COALESCE(t.name, ''), COALESCE(t.color, '')
		FROM racers r LEFT JOIN teams t ON r.team_id = t.id`
	var queryArgs []any
	if q := strings.TrimSpace(args.Q); q != "" {
		query += " WHERE LOWER(r.name) LIKE ?"
		queryArgs = append(queryArgs, "%"+strings.ToLower(q)+"%")
	}
	query += " ORDER BY r.rank ASC, r.id ASC LIMIT ?"
	queryArgs = append(queryArgs, clampMCPLimit(args.Limit))

	rows, err := h.S.DB.Query(query, queryArgs...)
	if err != nil {
		return nil, fmt.Errorf("failed to query racers")
	}
	defer rows.Close()

	racers := make([]models.Racer, 0)
	for rows.Next() {
		var r models.Racer
		if rows.Scan(&r.ID, &r.Name, &r.ProfilePicture, &r.CarColor, &r.CarName, &r.Points, &r.Rank, &r.Position, &r.TeamID, &r.TeamName, &r.TeamColor) != nil {
			continue
		}
		racers = append(racers, r)
	}
	return map[string]any{"racers": racers, "count": len(racers)}, nil
}

type mcpTrack struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Country     string `json:"country"`
	LengthKm    int    `json:"length_km"`
	LapRecord   string `json:"lap_record,omitempty"`
	UseMapImage bool   `json:"use_map_image"`
	MapImageURL string `json:"map_image_url,omitempty"`
	IsBoardGame bool   `json:"is_board_game"`
}

func (h *MCPHandler) toolListTracks(rawArgs json.RawMessage) (any, error) {
	var args struct {
		Q     string `json:"q"`
		Limit int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	boardGame := make(map[string]bool)
	if bgRows, err := h.S.DB.Query("SELECT track_id FROM board_game_tracks"); err == nil {
		for bgRows.Next() {
			var id string
			if bgRows.Scan(&id) == nil {
				boardGame[id] = true
			}
		}
		bgRows.Close()
	}

	rows, err := h.S.DB.Query(`SELECT id, name, country, COALESCE(length_km, 0), COALESCE(lap_record, ''),
			COALESCE(use_map_image, 0), COALESCE(map_image_url, '')
		FROM tracks ORDER BY name ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("failed to query tracks")
	}
	defer rows.Close()

	q := strings.ToLower(strings.TrimSpace(args.Q))
	limit := clampMCPLimit(args.Limit)
	tracks := make([]mcpTrack, 0)
	for rows.Next() {
		var t mcpTrack
		var useMap int
		if rows.Scan(&t.ID, &t.Name, &t.Country, &t.LengthKm, &t.LapRecord, &useMap, &t.MapImageURL) != nil {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(t.Name), q) && !strings.Contains(strings.ToLower(t.Country), q) {
			continue
		}
		t.UseMapImage = useMap != 0
		t.IsBoardGame = boardGame[t.ID]
		tracks = append(tracks, t)
		if len(tracks) >= limit {
			break
		}
	}
	return map[string]any{"tracks": tracks, "count": len(tracks)}, nil
}

func (h *MCPHandler) toolRacerStatsBySeason(rawArgs json.RawMessage) (any, error) {
	var args struct {
		SeasonID int `json:"season_id"`
		RacerID  int `json:"racer_id"`
		Limit    int `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.SeasonID < 0 || args.RacerID < 0 {
		return nil, fmt.Errorf("season_id and racer_id must be positive")
	}
	var seasonIDs []int
	if args.SeasonID > 0 {
		seasonIDs = []int{args.SeasonID}
	}

	if args.RacerID > 0 {
		stats, found := racing.SingleRacerStatsBySeasons(h.S.DB, args.RacerID, seasonIDs)
		if !found {
			return nil, fmt.Errorf("racer %d has no finalized results in this scope", args.RacerID)
		}
		result := map[string]any{
			"racer": racing.RacerInfo(h.S.DB, args.RacerID),
			"stats": stats,
		}
		if args.SeasonID > 0 {
			result["season_id"] = args.SeasonID
		}
		return result, nil
	}

	stats := racing.RacerStatsBySeasons(h.S.DB, seasonIDs)
	limit := clampMCPLimit(args.Limit)
	if len(stats) > limit {
		stats = stats[:limit]
	}
	result := map[string]any{
		"stats": stats,
		"count": len(stats),
	}
	if args.SeasonID > 0 {
		result["season_id"] = args.SeasonID
	}
	return result, nil
}

type mcpStanding struct {
	RacerID        int    `json:"racer_id"`
	RacerName      string `json:"racer_name"`
	ProfilePicture string `json:"profile_picture,omitempty"`
	TeamName       string `json:"team_name,omitempty"`
	Races          int    `json:"races"`
	Wins           int    `json:"wins"`
	Points         int    `json:"points"`
}

func (h *MCPHandler) toolSeasonStandings(rawArgs json.RawMessage) (any, error) {
	var args struct {
		SeasonID int `json:"season_id"`
		Limit    int `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.SeasonID <= 0 {
		return nil, fmt.Errorf("season_id is required and must be positive")
	}
	var exists int
	if err := h.S.DB.QueryRow("SELECT COUNT(*) FROM seasons WHERE id = ?", args.SeasonID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("failed to query season")
	}
	if exists == 0 {
		return nil, fmt.Errorf("season %d not found", args.SeasonID)
	}
	standings := racing.SeasonStandings(h.S.DB, args.SeasonID, clampMCPLimit(args.Limit))
	out := make([]mcpStanding, 0, len(standings))
	for _, s := range standings {
		out = append(out, mcpStanding{
			RacerID:        s.RacerID,
			RacerName:      s.RacerName,
			ProfilePicture: s.ProfilePicture,
			TeamName:       s.TeamName,
			Races:          s.Races,
			Wins:           s.Wins,
			Points:         s.Points,
		})
	}
	return map[string]any{
		"season_id": args.SeasonID,
		"standings": out,
		"count":     len(out),
	}, nil
}

type mcpHeadToHead struct {
	Racer1     string  `json:"racer1"`
	Racer2     string  `json:"racer2"`
	Races      int     `json:"races"`
	Racer1Wins int     `json:"racer1_wins"`
	Racer2Wins int     `json:"racer2_wins"`
	Racer1Avg  float64 `json:"racer1_avg_position"`
	Racer2Avg  float64 `json:"racer2_avg_position"`
}

func (h *MCPHandler) toolHeadToHead(rawArgs json.RawMessage) (any, error) {
	var args struct {
		Racer1   int `json:"racer1"`
		Racer2   int `json:"racer2"`
		SeasonID int `json:"season_id"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.Racer1 <= 0 || args.Racer2 <= 0 {
		return nil, fmt.Errorf("racer1 and racer2 are required and must be positive")
	}
	if args.Racer1 == args.Racer2 {
		return nil, fmt.Errorf("racer1 and racer2 must be different racers")
	}
	if args.SeasonID < 0 {
		return nil, fmt.Errorf("season_id must be positive")
	}
	var racerCount int
	if err := h.S.DB.QueryRow("SELECT COUNT(*) FROM racers WHERE id IN (?, ?)", args.Racer1, args.Racer2).Scan(&racerCount); err != nil {
		return nil, fmt.Errorf("failed to query racers")
	}
	if racerCount < 2 {
		return nil, fmt.Errorf("both racers must exist")
	}
	var seasonIDs []int
	if args.SeasonID > 0 {
		seasonIDs = []int{args.SeasonID}
	}
	result, err := racing.HeadToHead(h.S.DB, args.Racer1, args.Racer2, seasonIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to compute head-to-head")
	}
	out := map[string]any{
		"head_to_head": mcpHeadToHead{
			Racer1:     result.Racer1,
			Racer2:     result.Racer2,
			Races:      result.Races,
			Racer1Wins: result.Racer1Wins,
			Racer2Wins: result.Racer2Wins,
			Racer1Avg:  result.Racer1Avg,
			Racer2Avg:  result.Racer2Avg,
		},
	}
	if args.SeasonID > 0 {
		out["season_id"] = args.SeasonID
	}
	return out, nil
}

func (h *MCPHandler) toolGetStats(rawArgs json.RawMessage) (any, error) {
	var args struct {
		Kind     string `json:"kind"`
		RacerID  int    `json:"racer_id"`
		SeasonID int    `json:"season_id"`
		Limit    int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	if args.RacerID < 0 || args.SeasonID < 0 {
		return nil, fmt.Errorf("racer_id and season_id must be positive")
	}
	kind := strings.ToLower(strings.TrimSpace(args.Kind))
	if kind == "" {
		kind = "all"
	}
	switch kind {
	case "consistency", "streaks", "elo", "all":
	default:
		return nil, fmt.Errorf("kind must be consistency, streaks, elo, or all")
	}
	var seasonIDs []int
	if args.SeasonID > 0 {
		seasonIDs = []int{args.SeasonID}
	}
	limit := clampMCPLimit(args.Limit)
	out := map[string]any{}
	if args.SeasonID > 0 {
		out["season_id"] = args.SeasonID
	}

	if kind == "all" || kind == "consistency" {
		ratings, err := racing.ConsistencyRatings(h.S.DB, seasonIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to compute consistency")
		}
		if ratings == nil {
			ratings = []racing.ConsistencyRatingData{}
		}
		if len(ratings) > limit {
			ratings = ratings[:limit]
		}
		out["consistency"] = ratings
	}
	if kind == "all" || kind == "streaks" {
		if args.RacerID > 0 {
			streak, err := racing.Streaks(h.S.DB, args.RacerID, seasonIDs)
			if err != nil {
				return nil, fmt.Errorf("failed to compute streaks")
			}
			streaks := []racing.StreakData{}
			if streak != nil {
				streaks = append(streaks, *streak)
			}
			out["streaks"] = streaks
		} else {
			streaks := racing.AllStreaks(h.S.DB, seasonIDs)
			if streaks == nil {
				streaks = []racing.StreakData{}
			}
			if len(streaks) > limit {
				streaks = streaks[:limit]
			}
			out["streaks"] = streaks
		}
	}
	if kind == "all" || kind == "elo" {
		ratings, err := racing.ELORatings(h.S.DB, seasonIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to compute ELO ratings")
		}
		if ratings == nil {
			ratings = []racing.ELORatingData{}
		}
		if len(ratings) > limit {
			ratings = ratings[:limit]
		}
		out["elo"] = ratings
	}
	return out, nil
}

func (h *MCPHandler) toolListRaceHistory(rawArgs json.RawMessage) (any, error) {
	var args struct {
		Type  string `json:"type"`
		Limit int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	raceType := strings.ToLower(strings.TrimSpace(args.Type))
	if raceType != "" && raceType != "season" && raceType != "oneoff" {
		return nil, fmt.Errorf("type must be season or oneoff")
	}
	query := `SELECT id, COALESCE(name, ''), COALESCE(race_date, ''), COALESCE(country, ''), COALESCE(track, ''),
			COALESCE(track_id, ''), COALESCE(total_laps, 0), COALESCE(race_type, 'season')
		FROM race_history`
	var queryArgs []any
	if raceType != "" {
		query += " WHERE race_type = ?"
		queryArgs = append(queryArgs, raceType)
	}
	query += " ORDER BY race_date DESC, id DESC LIMIT ?"
	queryArgs = append(queryArgs, clampMCPLimit(args.Limit))

	rows, err := h.S.DB.Query(query, queryArgs...)
	if err != nil {
		return nil, fmt.Errorf("failed to query race history")
	}
	defer rows.Close()

	races := make([]models.RaceHistory, 0)
	for rows.Next() {
		var rh models.RaceHistory
		if rows.Scan(&rh.ID, &rh.Name, &rh.Date, &rh.Country, &rh.Track, &rh.TrackID, &rh.TotalLaps, &rh.RaceType) != nil {
			continue
		}
		races = append(races, rh)
	}
	return map[string]any{"races": races, "count": len(races)}, nil
}
