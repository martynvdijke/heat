package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"heat/handlers"
)

const mcpTestToken = "heat-mcp-test-token"

type mcpTestEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type mcpTestToolResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent map[string]any `json:"structuredContent"`
	IsError           bool           `json:"isError"`
}

func newMCPTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Any("/api/mcp", handlers.NewMCPHandler(testServer).Handle)
	return r
}

func mcpTestRequest(t *testing.T, r http.Handler, method, authHeader, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/api/mcp", strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	return rr
}

func mcpTestBearer() string {
	return "Bearer " + mcpTestToken
}

func decodeMCPTestEnvelope(t *testing.T, rr *httptest.ResponseRecorder) mcpTestEnvelope {
	t.Helper()
	var env mcpTestEnvelope
	if err := json.Unmarshal(rr.Body.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON-RPC envelope (status %d, body %q): %v", rr.Code, rr.Body.String(), err)
	}
	return env
}

func mcpTestRPC(t *testing.T, r http.Handler, payload any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	return mcpTestRequest(t, r, http.MethodPost, mcpTestBearer(), string(body))
}

func mcpTestCallTool(t *testing.T, r http.Handler, name string, args any) mcpTestToolResult {
	t.Helper()
	params := map[string]any{"name": name}
	if args != nil {
		params["arguments"] = args
	}
	rr := mcpTestRPC(t, r, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params":  params,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("tool %s: expected HTTP 200, got %d: %s", name, rr.Code, rr.Body.String())
	}
	env := decodeMCPTestEnvelope(t, rr)
	if env.Error != nil {
		t.Fatalf("tool %s: unexpected RPC error %+v", name, env.Error)
	}
	var result mcpTestToolResult
	if err := json.Unmarshal(env.Result, &result); err != nil {
		t.Fatalf("tool %s: invalid result: %v", name, err)
	}
	return result
}

func mcpTestNum(v any) int {
	if f, ok := v.(float64); ok {
		return int(f)
	}
	return -1
}

func mcpTestMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("expected object, got %T", v)
	}
	return m
}

func mcpTestSlice(t *testing.T, v any) []map[string]any {
	t.Helper()
	arr, ok := v.([]any)
	if !ok {
		t.Fatalf("expected array, got %T", v)
	}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("expected object item, got %T", item)
		}
		out = append(out, m)
	}
	return out
}

type mcpTestFixture struct {
	seasonID int
	racer1   int
	racer2   int
	marker   string
}

func setupMCPTestFixture(t *testing.T) *mcpTestFixture {
	t.Helper()
	db := testServer.DB
	fx := &mcpTestFixture{marker: fmt.Sprintf("MCPTEST%d", time.Now().UnixNano())}

	res, err := db.Exec("INSERT INTO seasons (name, start_date, end_date, status) VALUES (?, '2026-01-01', '', 'active')", fx.marker+" Season")
	if err != nil {
		t.Fatalf("insert season: %v", err)
	}
	fx.seasonID = int(mustLastInsertID(t, res))

	insertRacer := func(name string) int {
		res, err := db.Exec("INSERT INTO racers (name, profile_picture, car_color, car_name, points, rank, position, team_id) VALUES (?, '', '', '', 0, 0, 0, 0)", name)
		if err != nil {
			t.Fatalf("insert racer: %v", err)
		}
		return int(mustLastInsertID(t, res))
	}
	fx.racer1 = insertRacer(fx.marker + " Racer A")
	fx.racer2 = insertRacer(fx.marker + " Racer B")

	var snapshotIDs []int
	for round := 1; round <= 2; round++ {
		res, err := db.Exec("INSERT INTO round_snapshots (race_name, race_date, round, created_at, season_id, status) VALUES (?, ?, ?, '', ?, 'final')",
			fmt.Sprintf("%s GP %d", fx.marker, round), fmt.Sprintf("2026-01-%02d", 9+round*7), round, fx.seasonID)
		if err != nil {
			t.Fatalf("insert snapshot: %v", err)
		}
		snapID := int(mustLastInsertID(t, res))
		snapshotIDs = append(snapshotIDs, snapID)
		// Racer A wins every round, Racer B finishes second.
		if _, err := db.Exec("INSERT INTO round_snapshot_scores (snapshot_id, racer_id, racer_name, points, position, dnf, dns, spins, overheated) VALUES (?, ?, ?, 10, 1, 0, 0, 0, 0)",
			snapID, fx.racer1, fx.marker+" Racer A"); err != nil {
			t.Fatalf("insert snapshot score A: %v", err)
		}
		if _, err := db.Exec("INSERT INTO round_snapshot_scores (snapshot_id, racer_id, racer_name, points, position, dnf, dns, spins, overheated) VALUES (?, ?, ?, 7, 2, 0, 0, 0, 0)",
			snapID, fx.racer2, fx.marker+" Racer B"); err != nil {
			t.Fatalf("insert snapshot score B: %v", err)
		}
	}

	var raceIDs []int
	for race := 1; race <= 3; race++ {
		res, err := db.Exec("INSERT INTO race_history (name, race_date, country, track, track_id, total_laps, race_type, season_id) VALUES (?, ?, 'Italy', 'Monza', 'monza', 10, 'season', ?)",
			fmt.Sprintf("%s History %d", fx.marker, race), fmt.Sprintf("2026-02-%02d", race*7), fx.seasonID)
		if err != nil {
			t.Fatalf("insert race history: %v", err)
		}
		raceID := int(mustLastInsertID(t, res))
		raceIDs = append(raceIDs, raceID)
		if _, err := db.Exec("INSERT INTO race_results (race_id, racer_id, racer_name, position, points, fastest_lap, finished) VALUES (?, ?, ?, 1, 10, 0, 1)",
			raceID, fx.racer1, fx.marker+" Racer A"); err != nil {
			t.Fatalf("insert race result A: %v", err)
		}
		if _, err := db.Exec("INSERT INTO race_results (race_id, racer_id, racer_name, position, points, fastest_lap, finished) VALUES (?, ?, ?, 2, 7, 0, 1)",
			raceID, fx.racer2, fx.marker+" Racer B"); err != nil {
			t.Fatalf("insert race result B: %v", err)
		}
	}

	t.Cleanup(func() {
		for _, id := range raceIDs {
			db.Exec("DELETE FROM race_results WHERE race_id = ?", id)
			db.Exec("DELETE FROM race_history WHERE id = ?", id)
		}
		for _, id := range snapshotIDs {
			db.Exec("DELETE FROM round_snapshot_scores WHERE snapshot_id = ?", id)
			db.Exec("DELETE FROM round_snapshots WHERE id = ?", id)
		}
		db.Exec("DELETE FROM racers WHERE id IN (?, ?)", fx.racer1, fx.racer2)
		db.Exec("DELETE FROM seasons WHERE id = ?", fx.seasonID)
	})
	return fx
}

func mustLastInsertID(t *testing.T, res interface{ LastInsertId() (int64, error) }) int64 {
	t.Helper()
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}
	return id
}

func TestMCP_AuthAndProtocol(t *testing.T) {
	t.Setenv("MCP_TOKEN", mcpTestToken)
	r := newMCPTestRouter()

	t.Run("MissingAuth", func(t *testing.T) {
		rr := mcpTestRequest(t, r, http.MethodPost, "", `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
		if rr.Code != http.StatusUnauthorized {
			t.Errorf("expected 401, got %d: %s", rr.Code, rr.Body.String())
		}
		if got := rr.Header().Get("WWW-Authenticate"); got != "Bearer" {
			t.Errorf("expected WWW-Authenticate Bearer, got %q", got)
		}
		env := decodeMCPTestEnvelope(t, rr)
		if env.JSONRPC != "2.0" || string(env.ID) != "null" || env.Error == nil || env.Error.Code != -32001 || env.Error.Message != "unauthorized" {
			t.Errorf("unexpected unauthorized envelope: %+v (id=%s)", env, string(env.ID))
		}
	})

	t.Run("WrongToken", func(t *testing.T) {
		rr := mcpTestRequest(t, r, http.MethodPost, "Bearer wrong-token", `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
		if rr.Code != http.StatusUnauthorized {
			t.Errorf("expected 401, got %d", rr.Code)
		}
		if env := decodeMCPTestEnvelope(t, rr); env.Error == nil || env.Error.Code != -32001 {
			t.Errorf("expected -32001, got %+v", env.Error)
		}
	})

	t.Run("NonBearerScheme", func(t *testing.T) {
		rr := mcpTestRequest(t, r, http.MethodPost, "Basic "+mcpTestToken, `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
		if rr.Code != http.StatusUnauthorized {
			t.Errorf("expected 401, got %d", rr.Code)
		}
	})

	t.Run("UnsetTokenDisablesEndpoint", func(t *testing.T) {
		t.Setenv("MCP_TOKEN", "")
		rr := mcpTestRequest(t, r, http.MethodPost, mcpTestBearer(), `{"jsonrpc":"2.0","id":1,"method":"ping"}`)
		if rr.Code != http.StatusUnauthorized {
			t.Errorf("expected 401 when MCP_TOKEN unset, got %d", rr.Code)
		}
		if env := decodeMCPTestEnvelope(t, rr); env.Error == nil || env.Error.Code != -32001 {
			t.Errorf("expected -32001, got %+v", env.Error)
		}
	})

	t.Run("NonPostMethod", func(t *testing.T) {
		for _, method := range []string{http.MethodGet, http.MethodDelete, http.MethodPut} {
			rr := mcpTestRequest(t, r, method, mcpTestBearer(), "")
			if rr.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s: expected 405, got %d", method, rr.Code)
			}
			if got := rr.Header().Get("Allow"); got != "POST" {
				t.Errorf("%s: expected Allow POST, got %q", method, got)
			}
		}
	})

	t.Run("MalformedJSON", func(t *testing.T) {
		rr := mcpTestRequest(t, r, http.MethodPost, mcpTestBearer(), `{not-json`)
		if rr.Code != http.StatusBadRequest {
			t.Errorf("expected 400, got %d", rr.Code)
		}
		if env := decodeMCPTestEnvelope(t, rr); env.Error == nil || env.Error.Code != -32700 {
			t.Errorf("expected -32700, got %+v", env.Error)
		}
	})

	t.Run("BatchRejected", func(t *testing.T) {
		for _, body := range []string{`[]`, `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`} {
			rr := mcpTestRequest(t, r, http.MethodPost, mcpTestBearer(), body)
			if rr.Code != http.StatusBadRequest {
				t.Errorf("batch %q: expected 400, got %d", body, rr.Code)
			}
			if env := decodeMCPTestEnvelope(t, rr); env.Error == nil || env.Error.Code != -32600 {
				t.Errorf("batch %q: expected -32600, got %+v", body, env.Error)
			}
		}
	})

	t.Run("InvalidRequest", func(t *testing.T) {
		cases := []string{
			`{"jsonrpc":"1.0","id":1,"method":"ping"}`,
			`{"jsonrpc":"2.0","id":1}`,
			`{"id":1,"method":"ping"}`,
		}
		for _, body := range cases {
			rr := mcpTestRequest(t, r, http.MethodPost, mcpTestBearer(), body)
			if rr.Code != http.StatusBadRequest {
				t.Errorf("%s: expected 400, got %d", body, rr.Code)
			}
			if env := decodeMCPTestEnvelope(t, rr); env.Error == nil || env.Error.Code != -32600 {
				t.Errorf("%s: expected -32600, got %+v", body, env.Error)
			}
		}
	})

	t.Run("UnknownMethod", func(t *testing.T) {
		rr := mcpTestRPC(t, r, map[string]any{"jsonrpc": "2.0", "id": 9, "method": "does/not/exist"})
		if rr.Code != http.StatusOK {
			t.Errorf("expected 200, got %d", rr.Code)
		}
		if env := decodeMCPTestEnvelope(t, rr); env.Error == nil || env.Error.Code != -32601 {
			t.Errorf("expected -32601, got %+v", env.Error)
		}
	})

	t.Run("UnknownNotification", func(t *testing.T) {
		rr := mcpTestRPC(t, r, map[string]any{"jsonrpc": "2.0", "id": 10, "method": "notifications/whatever"})
		env := decodeMCPTestEnvelope(t, rr)
		if env.Error != nil || strings.TrimSpace(string(env.Result)) != "{}" {
			t.Errorf("expected empty object result, got error=%+v result=%s", env.Error, env.Result)
		}
	})

	t.Run("NotificationNoID", func(t *testing.T) {
		rr := mcpTestRequest(t, r, http.MethodPost, mcpTestBearer(), `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		if rr.Code != http.StatusAccepted {
			t.Errorf("expected 202, got %d", rr.Code)
		}
		if rr.Body.Len() != 0 {
			t.Errorf("expected empty body, got %q", rr.Body.String())
		}
	})

	t.Run("BodyTooLarge", func(t *testing.T) {
		body := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"pad":"` + strings.Repeat("a", 4<<20) + `"}}`
		rr := mcpTestRequest(t, r, http.MethodPost, mcpTestBearer(), body)
		if rr.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("expected 413, got %d", rr.Code)
		}
		if env := decodeMCPTestEnvelope(t, rr); env.Error == nil || env.Error.Code != -32600 {
			t.Errorf("expected -32600, got %+v", env.Error)
		}
	})
}

func TestMCP_InitializePingAndToolsList(t *testing.T) {
	t.Setenv("MCP_TOKEN", mcpTestToken)
	r := newMCPTestRouter()

	t.Run("InitializeNegotiatesSupportedVersion", func(t *testing.T) {
		rr := mcpTestRPC(t, r, map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "initialize",
			"params": map[string]any{
				"protocolVersion": "2025-03-26",
				"capabilities":    map[string]any{},
				"clientInfo":      map[string]any{"name": "test", "version": "1.0"},
			},
		})
		if rr.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
		}
		if got := rr.Header().Get("MCP-Protocol-Version"); got != "2025-03-26" {
			t.Errorf("expected MCP-Protocol-Version 2025-03-26, got %q", got)
		}
		if got := rr.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("expected Cache-Control no-store, got %q", got)
		}
		env := decodeMCPTestEnvelope(t, rr)
		if env.Error != nil {
			t.Fatalf("unexpected RPC error %+v", env.Error)
		}
		var result struct {
			ProtocolVersion string `json:"protocolVersion"`
			Capabilities    struct {
				Tools map[string]any `json:"tools"`
			} `json:"capabilities"`
			ServerInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
			Instructions string `json:"instructions"`
		}
		if err := json.Unmarshal(env.Result, &result); err != nil {
			t.Fatalf("decode initialize: %v", err)
		}
		if result.ProtocolVersion != "2025-03-26" {
			t.Errorf("protocolVersion = %q, want 2025-03-26", result.ProtocolVersion)
		}
		if result.ServerInfo.Name != "heat-mcp" || result.ServerInfo.Version != "1.0.0" {
			t.Errorf("unexpected serverInfo: %+v", result.ServerInfo)
		}
		if result.Capabilities.Tools == nil || result.Capabilities.Tools["listChanged"] != false {
			t.Errorf("expected tools.listChanged=false, got %+v", result.Capabilities.Tools)
		}
		if result.Instructions == "" {
			t.Error("expected non-empty instructions")
		}
	})

	t.Run("InitializeDefaultsToLatest", func(t *testing.T) {
		for _, payload := range []map[string]any{
			{"jsonrpc": "2.0", "id": 1, "method": "initialize"},
			{"jsonrpc": "2.0", "id": 2, "method": "initialize", "params": map[string]any{"protocolVersion": "1999-01-01"}},
		} {
			rr := mcpTestRPC(t, r, payload)
			if got := rr.Header().Get("MCP-Protocol-Version"); got != "2025-11-25" {
				t.Errorf("expected default protocol 2025-11-25, got %q", got)
			}
			env := decodeMCPTestEnvelope(t, rr)
			var result struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			if err := json.Unmarshal(env.Result, &result); err != nil {
				t.Fatalf("decode initialize: %v", err)
			}
			if result.ProtocolVersion != "2025-11-25" {
				t.Errorf("protocolVersion = %q, want 2025-11-25", result.ProtocolVersion)
			}
		}
	})

	t.Run("Ping", func(t *testing.T) {
		rr := mcpTestRPC(t, r, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "ping"})
		if rr.Code != http.StatusOK {
			t.Fatalf("ping: expected 200, got %d", rr.Code)
		}
		env := decodeMCPTestEnvelope(t, rr)
		if env.Error != nil || strings.TrimSpace(string(env.Result)) != "{}" {
			t.Errorf("ping: expected {} result, got error=%+v result=%s", env.Error, env.Result)
		}
	})

	t.Run("ToolsList", func(t *testing.T) {
		rr := mcpTestRPC(t, r, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "tools/list"})
		env := decodeMCPTestEnvelope(t, rr)
		if env.Error != nil {
			t.Fatalf("tools/list RPC error: %+v", env.Error)
		}
		var list struct {
			Tools []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		}
		if err := json.Unmarshal(env.Result, &list); err != nil {
			t.Fatalf("decode tools/list: %v", err)
		}
		if len(list.Tools) < 5 || len(list.Tools) > 8 {
			t.Errorf("expected 5-8 tools, got %d", len(list.Tools))
		}
		names := make(map[string]bool)
		for _, tool := range list.Tools {
			names[tool.Name] = true
			if tool.Description == "" {
				t.Errorf("tool %s has empty description", tool.Name)
			}
			if tool.InputSchema["type"] != "object" {
				t.Errorf("tool %s inputSchema.type = %v, want object", tool.Name, tool.InputSchema["type"])
			}
		}
		for _, want := range []string{"list_seasons", "list_racers", "list_tracks", "racer_stats_by_season", "season_standings", "head_to_head", "get_stats", "list_race_history"} {
			if !names[want] {
				t.Errorf("tools/list missing %s", want)
			}
		}
	})
}

func TestMCP_ToolsCall(t *testing.T) {
	t.Setenv("MCP_TOKEN", mcpTestToken)
	r := newMCPTestRouter()
	fx := setupMCPTestFixture(t)

	t.Run("ListSeasons", func(t *testing.T) {
		res := mcpTestCallTool(t, r, "list_seasons", map[string]any{})
		if res.IsError {
			t.Fatalf("list_seasons error: %+v", res.Content)
		}
		found := false
		for _, s := range mcpTestSlice(t, res.StructuredContent["seasons"]) {
			if mcpTestNum(s["id"]) == fx.seasonID {
				found = true
				if s["name"] != fx.marker+" Season" || s["status"] != "active" {
					t.Errorf("unexpected season: %+v", s)
				}
			}
		}
		if !found {
			t.Errorf("fixture season %d not in list_seasons", fx.seasonID)
		}
		if mcpTestNum(res.StructuredContent["count"]) < 1 {
			t.Errorf("expected count >= 1")
		}

		res = mcpTestCallTool(t, r, "list_seasons", map[string]any{"status": "archived"})
		for _, s := range mcpTestSlice(t, res.StructuredContent["seasons"]) {
			if mcpTestNum(s["id"]) == fx.seasonID {
				t.Errorf("active season leaked into archived filter")
			}
		}
	})

	t.Run("ListRacers", func(t *testing.T) {
		res := mcpTestCallTool(t, r, "list_racers", map[string]any{"q": fx.marker + " Racer"})
		if res.IsError {
			t.Fatalf("list_racers error: %+v", res.Content)
		}
		racers := mcpTestSlice(t, res.StructuredContent["racers"])
		if len(racers) != 2 {
			t.Errorf("expected 2 fixture racers, got %d", len(racers))
		}
		seen := map[int]bool{}
		for _, racer := range racers {
			seen[mcpTestNum(racer["id"])] = true
		}
		if !seen[fx.racer1] || !seen[fx.racer2] {
			t.Errorf("fixture racers missing: %+v", seen)
		}

		res = mcpTestCallTool(t, r, "list_racers", map[string]any{"q": fx.marker + " Racer A"})
		if got := len(mcpTestSlice(t, res.StructuredContent["racers"])); got != 1 {
			t.Errorf("expected 1 filtered racer, got %d", got)
		}
	})

	t.Run("ListTracks", func(t *testing.T) {
		res := mcpTestCallTool(t, r, "list_tracks", map[string]any{})
		if res.IsError {
			t.Fatalf("list_tracks error: %+v", res.Content)
		}
		tracks := mcpTestSlice(t, res.StructuredContent["tracks"])
		if len(tracks) == 0 {
			t.Fatal("expected seeded tracks")
		}
		found := false
		for _, track := range tracks {
			if track["id"] == "monza" {
				found = true
				if track["name"] != "Monza" || track["country"] != "Italy" {
					t.Errorf("unexpected monza track: %+v", track)
				}
			}
			if _, exists := track["geojson"]; exists {
				t.Errorf("track payload should not include full geojson")
			}
		}
		if !found {
			t.Errorf("seeded monza track missing")
		}
	})

	t.Run("RacerStatsBySeason", func(t *testing.T) {
		res := mcpTestCallTool(t, r, "racer_stats_by_season", map[string]any{"season_id": fx.seasonID, "racer_id": fx.racer1})
		if res.IsError {
			t.Fatalf("racer_stats_by_season single error: %+v", res.Content)
		}
		if mcpTestNum(res.StructuredContent["season_id"]) != fx.seasonID {
			t.Errorf("season_id mismatch: %v", res.StructuredContent["season_id"])
		}
		stats := mcpTestMap(t, res.StructuredContent["stats"])
		if mcpTestNum(stats["races"]) != 2 || mcpTestNum(stats["wins"]) != 2 || mcpTestNum(stats["points"]) != 20 {
			t.Errorf("unexpected racer1 stats: %+v", stats)
		}
		racer := mcpTestMap(t, res.StructuredContent["racer"])
		if racer["name"] != fx.marker+" Racer A" {
			t.Errorf("unexpected racer info: %+v", racer)
		}

		res = mcpTestCallTool(t, r, "racer_stats_by_season", map[string]any{"season_id": fx.seasonID})
		statsList := mcpTestSlice(t, res.StructuredContent["stats"])
		if len(statsList) != 2 {
			t.Errorf("expected 2 racer stats rows, got %d", len(statsList))
		}
		points := map[int]int{}
		for _, row := range statsList {
			points[mcpTestNum(row["racer_id"])] = mcpTestNum(row["points"])
		}
		if points[fx.racer1] != 20 || points[fx.racer2] != 14 {
			t.Errorf("unexpected season points: %+v", points)
		}
	})

	t.Run("SeasonStandings", func(t *testing.T) {
		res := mcpTestCallTool(t, r, "season_standings", map[string]any{"season_id": fx.seasonID})
		if res.IsError {
			t.Fatalf("season_standings error: %+v", res.Content)
		}
		standings := mcpTestSlice(t, res.StructuredContent["standings"])
		if len(standings) != 2 {
			t.Fatalf("expected 2 standings rows, got %d", len(standings))
		}
		first := standings[0]
		if mcpTestNum(first["racer_id"]) != fx.racer1 || mcpTestNum(first["points"]) != 20 || mcpTestNum(first["wins"]) != 2 || mcpTestNum(first["races"]) != 2 {
			t.Errorf("unexpected standings leader: %+v", first)
		}
		if standings[1]["racer_name"] != fx.marker+" Racer B" || mcpTestNum(standings[1]["points"]) != 14 {
			t.Errorf("unexpected second standings row: %+v", standings[1])
		}

		res = mcpTestCallTool(t, r, "season_standings", map[string]any{})
		if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "season_id") {
			t.Errorf("expected missing season_id tool error, got %+v", res)
		}
		res = mcpTestCallTool(t, r, "season_standings", map[string]any{"season_id": 999999999})
		if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "not found") {
			t.Errorf("expected unknown season tool error, got %+v", res)
		}
	})

	t.Run("HeadToHead", func(t *testing.T) {
		res := mcpTestCallTool(t, r, "head_to_head", map[string]any{"racer1": fx.racer1, "racer2": fx.racer2, "season_id": fx.seasonID})
		if res.IsError {
			t.Fatalf("head_to_head error: %+v", res.Content)
		}
		h2h := mcpTestMap(t, res.StructuredContent["head_to_head"])
		if mcpTestNum(h2h["races"]) != 3 || mcpTestNum(h2h["racer1_wins"]) != 3 || mcpTestNum(h2h["racer2_wins"]) != 0 {
			t.Errorf("unexpected head-to-head counts: %+v", h2h)
		}
		if h2h["racer1"] != fx.marker+" Racer A" || h2h["racer2"] != fx.marker+" Racer B" {
			t.Errorf("unexpected head-to-head names: %+v", h2h)
		}
		if h2h["racer1_avg_position"] != float64(1) || h2h["racer2_avg_position"] != float64(2) {
			t.Errorf("unexpected head-to-head averages: %+v", h2h)
		}

		res = mcpTestCallTool(t, r, "head_to_head", map[string]any{"racer1": fx.racer1, "racer2": fx.racer1})
		if !res.IsError {
			t.Errorf("expected same-racer error")
		}
		res = mcpTestCallTool(t, r, "head_to_head", map[string]any{"racer1": fx.racer1})
		if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "racer2") {
			t.Errorf("expected missing racer2 error, got %+v", res)
		}
	})

	t.Run("GetStatsCombined", func(t *testing.T) {
		res := mcpTestCallTool(t, r, "get_stats", map[string]any{"season_id": fx.seasonID})
		if res.IsError {
			t.Fatalf("get_stats error: %+v", res.Content)
		}
		for _, key := range []string{"consistency", "streaks", "elo"} {
			if _, ok := res.StructuredContent[key]; !ok {
				t.Errorf("get_stats missing %s", key)
			}
		}
		consistency := mcpTestSlice(t, res.StructuredContent["consistency"])
		seenConsistency := map[int]bool{}
		for _, row := range consistency {
			seenConsistency[mcpTestNum(row["racer_id"])] = true
		}
		if !seenConsistency[fx.racer1] || !seenConsistency[fx.racer2] {
			t.Errorf("consistency missing fixture racers: %+v", consistency)
		}
		streaks := mcpTestSlice(t, res.StructuredContent["streaks"])
		seenStreaks := map[int]bool{}
		for _, row := range streaks {
			seenStreaks[mcpTestNum(row["racer_id"])] = true
			if mcpTestNum(row["current_streak"]) != 3 || mcpTestNum(row["best_streak"]) != 3 {
				t.Errorf("unexpected streak row: %+v", row)
			}
		}
		if !seenStreaks[fx.racer1] || !seenStreaks[fx.racer2] {
			t.Errorf("streaks missing fixture racers: %+v", streaks)
		}
		elo := mcpTestSlice(t, res.StructuredContent["elo"])
		seenElo := map[int]bool{}
		for _, row := range elo {
			seenElo[mcpTestNum(row["racer_id"])] = true
		}
		if !seenElo[fx.racer1] || !seenElo[fx.racer2] {
			t.Errorf("elo missing fixture racers: %+v", elo)
		}
	})

	t.Run("GetStatsSingleKindAndRacer", func(t *testing.T) {
		res := mcpTestCallTool(t, r, "get_stats", map[string]any{"kind": "streaks", "racer_id": fx.racer1, "season_id": fx.seasonID})
		if res.IsError {
			t.Fatalf("get_stats streaks error: %+v", res.Content)
		}
		if _, ok := res.StructuredContent["consistency"]; ok {
			t.Errorf("kind=streaks should not include consistency")
		}
		if _, ok := res.StructuredContent["elo"]; ok {
			t.Errorf("kind=streaks should not include elo")
		}
		streaks := mcpTestSlice(t, res.StructuredContent["streaks"])
		if len(streaks) != 1 || mcpTestNum(streaks[0]["racer_id"]) != fx.racer1 {
			t.Errorf("expected single streak for racer1, got %+v", streaks)
		}

		res = mcpTestCallTool(t, r, "get_stats", map[string]any{"kind": "nope"})
		if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "kind must be") {
			t.Errorf("expected invalid kind error, got %+v", res)
		}
	})

	t.Run("ListRaceHistory", func(t *testing.T) {
		res := mcpTestCallTool(t, r, "list_race_history", map[string]any{"type": "season"})
		if res.IsError {
			t.Fatalf("list_race_history error: %+v", res.Content)
		}
		races := mcpTestSlice(t, res.StructuredContent["races"])
		found := 0
		for _, race := range races {
			if strings.HasPrefix(fmt.Sprint(race["name"]), fx.marker) {
				found++
				if race["track"] != "Monza" || race["race_type"] != "season" {
					t.Errorf("unexpected race row: %+v", race)
				}
			}
		}
		if found != 3 {
			t.Errorf("expected 3 fixture races in history, got %d", found)
		}

		res = mcpTestCallTool(t, r, "list_race_history", map[string]any{"type": "bogus"})
		if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "type must be") {
			t.Errorf("expected invalid type error, got %+v", res)
		}
	})

	t.Run("LimitClamping", func(t *testing.T) {
		res := mcpTestCallTool(t, r, "list_racers", map[string]any{"limit": 1})
		if res.IsError {
			t.Fatalf("list_racers limit=1 error: %+v", res.Content)
		}
		if got := len(mcpTestSlice(t, res.StructuredContent["racers"])); got != 1 {
			t.Errorf("expected 1 racer with limit=1, got %d", got)
		}
	})
}

func TestMCP_ToolCallErrors(t *testing.T) {
	t.Setenv("MCP_TOKEN", mcpTestToken)
	r := newMCPTestRouter()

	t.Run("UnknownTool", func(t *testing.T) {
		rr := mcpTestRPC(t, r, map[string]any{
			"jsonrpc": "2.0",
			"id":      5,
			"method":  "tools/call",
			"params":  map[string]any{"name": "nope"},
		})
		env := decodeMCPTestEnvelope(t, rr)
		if env.Error == nil || env.Error.Code != -32602 {
			t.Errorf("expected -32602, got %+v", env.Error)
		}
	})

	t.Run("MissingToolName", func(t *testing.T) {
		rr := mcpTestRPC(t, r, map[string]any{
			"jsonrpc": "2.0",
			"id":      6,
			"method":  "tools/call",
			"params":  map[string]any{},
		})
		env := decodeMCPTestEnvelope(t, rr)
		if env.Error == nil || env.Error.Code != -32602 {
			t.Errorf("expected -32602, got %+v", env.Error)
		}
	})

	t.Run("InvalidArgumentShape", func(t *testing.T) {
		rr := mcpTestRPC(t, r, map[string]any{
			"jsonrpc": "2.0",
			"id":      7,
			"method":  "tools/call",
			"params":  map[string]any{"name": "list_racers", "arguments": "bad"},
		})
		if rr.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rr.Code)
		}
		env := decodeMCPTestEnvelope(t, rr)
		if env.Error != nil {
			t.Fatalf("invalid arguments should be a tool error, got RPC error %+v", env.Error)
		}
		var result mcpTestToolResult
		if err := json.Unmarshal(env.Result, &result); err != nil {
			t.Fatalf("decode tool result: %v", err)
		}
		if !result.IsError || len(result.Content) == 0 || !strings.Contains(result.Content[0].Text, "invalid tool arguments") {
			t.Errorf("expected tool error for invalid arguments, got %+v", result)
		}
	})

	t.Run("InvalidArgumentType", func(t *testing.T) {
		res := mcpTestCallTool(t, r, "racer_stats_by_season", map[string]any{"season_id": "not-a-number"})
		if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "invalid tool arguments") {
			t.Errorf("expected invalid tool arguments error, got %+v", res)
		}
	})

	t.Run("SuccessPopulatesContentAndStructured", func(t *testing.T) {
		res := mcpTestCallTool(t, r, "list_seasons", nil)
		if res.IsError {
			t.Fatalf("unexpected tool error: %+v", res.Content)
		}
		if len(res.Content) == 0 || res.Content[0].Type != "text" {
			t.Fatalf("expected text content, got %+v", res.Content)
		}
		if !strings.Contains(res.Content[0].Text, `"seasons"`) {
			t.Errorf("expected pretty JSON text content, got %q", res.Content[0].Text)
		}
		if res.StructuredContent == nil {
			t.Error("expected structuredContent")
		}
	})
}

func mcpExpectToolError(t *testing.T, res mcpTestToolResult, substr string) {
	t.Helper()
	if !res.IsError {
		t.Fatalf("expected tool error containing %q, got success: %+v", substr, res.StructuredContent)
	}
	if len(res.Content) == 0 {
		t.Fatalf("expected error text containing %q, got no content", substr)
	}
	if substr != "" && !strings.Contains(res.Content[0].Text, substr) {
		t.Fatalf("expected error containing %q, got %q", substr, res.Content[0].Text)
	}
}

func mcpListToolNames(t *testing.T, r http.Handler) map[string]map[string]any {
	t.Helper()
	rr := mcpTestRPC(t, r, map[string]any{"jsonrpc": "2.0", "id": 5, "method": "tools/list"})
	env := decodeMCPTestEnvelope(t, rr)
	if env.Error != nil {
		t.Fatalf("tools/list RPC error: %+v", env.Error)
	}
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(env.Result, &list); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	out := make(map[string]map[string]any, len(list.Tools))
	for _, tool := range list.Tools {
		if tool.Description == "" {
			t.Errorf("tool %s has empty description", tool.Name)
		}
		if tool.InputSchema["type"] != "object" {
			t.Errorf("tool %s inputSchema.type = %v, want object", tool.Name, tool.InputSchema["type"])
		}
		out[tool.Name] = map[string]any{"description": tool.Description, "schema": tool.InputSchema}
	}
	return out
}

func TestMCP_WriteGate(t *testing.T) {
	t.Setenv("MCP_TOKEN", mcpTestToken)
	r := newMCPTestRouter()

	readTools := []string{"list_seasons", "list_racers", "list_tracks", "racer_stats_by_season", "season_standings", "head_to_head", "get_stats", "list_race_history"}
	writeTools := []string{
		"upsert_racer", "update_racer_ranks", "delete_racer", "update_race_info",
		"save_track", "delete_track", "set_board_game_tracks", "save_race_history", "delete_race_history",
		"create_season", "archive_season", "delete_season",
		"take_round_snapshot", "update_round_scores", "finalize_round", "rename_round", "delete_round_snapshot",
		"post_race_state", "delete_oneoff_race",
		"save_quote", "delete_quote", "save_team", "delete_team", "assign_team",
		"add_heat_card", "delete_heat_card", "add_gear_shift", "delete_gear_shift",
		"save_upgrade_card", "delete_upgrade_card", "buy_player_upgrade", "toggle_player_upgrade",
		"delete_player_upgrade", "assign_legend_ability", "toggle_legend_ability",
		"set_weather", "delete_weather", "add_turbo_log", "delete_turbo_log",
		"delete_lap_records", "delete_race_event",
	}

	t.Run("OffByDefaultHidesAndDeniesWrites", func(t *testing.T) {
		t.Setenv("MCP_WRITES", "")
		names := mcpListToolNames(t, r)
		if len(names) != len(readTools) {
			t.Fatalf("expected %d read tools with gate off, got %d", len(readTools), len(names))
		}
		for _, name := range readTools {
			if _, ok := names[name]; !ok {
				t.Errorf("read tool %s missing with gate off", name)
			}
		}
		for _, name := range writeTools {
			if _, ok := names[name]; ok {
				t.Errorf("write tool %s should be hidden with gate off", name)
			}
		}
		res := mcpTestCallTool(t, r, "upsert_racer", map[string]any{"name": "gate off"})
		mcpExpectToolError(t, res, "disabled")
	})

	t.Run("WriteToolNamesAndSchemasWhenEnabled", func(t *testing.T) {
		for _, val := range []string{"1", "true", "YES", "Enabled"} {
			t.Setenv("MCP_WRITES", val)
			names := mcpListToolNames(t, r)
			if len(names) != len(readTools)+len(writeTools) {
				t.Fatalf("MCP_WRITES=%q: expected %d tools, got %d", val, len(readTools)+len(writeTools), len(names))
			}
			for _, name := range append(append([]string{}, readTools...), writeTools...) {
				if _, ok := names[name]; !ok {
					t.Errorf("MCP_WRITES=%q: tool %s missing", val, name)
				}
			}
		}
	})

	t.Run("FalseValuesHideWrites", func(t *testing.T) {
		for _, val := range []string{"0", "false", "no", "disabled"} {
			t.Setenv("MCP_WRITES", val)
			names := mcpListToolNames(t, r)
			if len(names) != len(readTools) {
				t.Errorf("MCP_WRITES=%q: expected %d tools, got %d", val, len(readTools), len(names))
			}
			if _, ok := names["save_quote"]; ok {
				t.Errorf("MCP_WRITES=%q: save_quote should be hidden", val)
			}
		}
	})

	t.Run("WriteCallRequiresBearerNotCookie", func(t *testing.T) {
		t.Setenv("MCP_WRITES", "enabled")
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"save_quote","arguments":{"text":"x"}}}`
		for _, header := range []string{"", "Basic " + mcpTestToken, "Bearer wrong"} {
			rr := mcpTestRequest(t, r, http.MethodPost, header, body)
			if rr.Code != http.StatusUnauthorized {
				t.Errorf("auth %q: expected 401, got %d", header, rr.Code)
			}
		}
		// A session cookie or Origin must not authorize MCP writes.
		req := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://127.0.0.1:6270")
		req.Header.Set("Cookie", "session=some-session")
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		if rr.Code != http.StatusUnauthorized {
			t.Errorf("cookie-only request: expected 401, got %d", rr.Code)
		}
	})
}

func TestMCP_WriteRacersAndRaceInfo(t *testing.T) {
	t.Setenv("MCP_TOKEN", mcpTestToken)
	t.Setenv("MCP_WRITES", "enabled")
	r := newMCPTestRouter()
	fx := setupMCPTestFixture(t)
	marker := fmt.Sprintf("MCPW%d", time.Now().UnixNano())

	var prevRaceInfoID int
	testServer.DB.QueryRow("SELECT COALESCE(MAX(id), 0) FROM race_info").Scan(&prevRaceInfoID)
	t.Cleanup(func() {
		testServer.DB.Exec("DELETE FROM race_info WHERE id > ?", prevRaceInfoID)
	})

	var createdID int
	t.Cleanup(func() {
		if createdID > 0 {
			testServer.DB.Exec("DELETE FROM racers WHERE id = ?", createdID)
		}
	})

	res := mcpTestCallTool(t, r, "upsert_racer", map[string]any{
		"name": marker + " Created", "car_name": "McTest", "car_color": "#ff0000", "points": 5, "rank": 3, "position": 1,
	})
	if res.IsError {
		t.Fatalf("upsert_racer create error: %+v", res.Content)
	}
	createdID = mcpTestNum(res.StructuredContent["id"])
	if createdID <= 0 {
		t.Fatalf("upsert_racer did not return id: %+v", res.StructuredContent)
	}
	var name, carName string
	var points, rank int
	if err := testServer.DB.QueryRow("SELECT name, car_name, points, rank FROM racers WHERE id = ?", createdID).Scan(&name, &carName, &points, &rank); err != nil {
		t.Fatalf("created racer not persisted: %v", err)
	}
	if name != marker+" Created" || carName != "McTest" || points != 5 || rank != 3 {
		t.Errorf("unexpected created racer: %q %q %d %d", name, carName, points, rank)
	}

	res = mcpTestCallTool(t, r, "upsert_racer", map[string]any{"id": createdID, "name": marker + " Updated", "points": 12})
	if res.IsError {
		t.Fatalf("upsert_racer update error: %+v", res.Content)
	}
	if err := testServer.DB.QueryRow("SELECT name, car_name, points FROM racers WHERE id = ?", createdID).Scan(&name, &carName, &points); err != nil {
		t.Fatalf("updated racer lookup: %v", err)
	}
	if name != marker+" Updated" || carName != "McTest" || points != 12 {
		t.Errorf("unexpected updated racer: %q %q %d", name, carName, points)
	}

	mcpExpectToolError(t, mcpTestCallTool(t, r, "upsert_racer", map[string]any{"name": "x", "bogus": 1}), "invalid tool arguments")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "upsert_racer", map[string]any{"name": "  "}), "name is required")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "upsert_racer", map[string]any{"name": "x", "points": -1}), "non-negative")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "upsert_racer", map[string]any{"name": "x", "team_id": 999999}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "upsert_racer", map[string]any{"id": 999999, "name": "x"}), "not found")

	res = mcpTestCallTool(t, r, "update_racer_ranks", map[string]any{"updates": []map[string]any{{"id": fx.racer1, "rank": 42}, {"id": fx.racer2, "rank": 43}}})
	if res.IsError {
		t.Fatalf("update_racer_ranks error: %+v", res.Content)
	}
	var rank1, rank2 int
	testServer.DB.QueryRow("SELECT rank FROM racers WHERE id = ?", fx.racer1).Scan(&rank1)
	testServer.DB.QueryRow("SELECT rank FROM racers WHERE id = ?", fx.racer2).Scan(&rank2)
	if rank1 != 42 || rank2 != 43 {
		t.Errorf("ranks not updated: %d %d", rank1, rank2)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "update_racer_ranks", map[string]any{}), "updates is required")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "update_racer_ranks", map[string]any{"updates": []map[string]any{{"id": 999999, "rank": 1}}}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "update_racer_ranks", map[string]any{"updates": []map[string]any{{"id": fx.racer1, "rank": -1}}}), "non-negative")

	res = mcpTestCallTool(t, r, "update_race_info", map[string]any{
		"country": "MC", "track": "Test Circuit", "track_id": "monza", "laps": 77, "next_race_date": "2026-12-31",
	})
	if res.IsError {
		t.Fatalf("update_race_info error: %+v", res.Content)
	}
	var riCountry, riTrack, riTrackID, riNext string
	var riLaps int
	if err := testServer.DB.QueryRow("SELECT country, track, track_id, laps, next_race_date FROM race_info ORDER BY id DESC LIMIT 1").Scan(&riCountry, &riTrack, &riTrackID, &riLaps, &riNext); err != nil {
		t.Fatalf("race info lookup: %v", err)
	}
	if riCountry != "MC" || riTrack != "Test Circuit" || riTrackID != "monza" || riLaps != 77 || riNext != "2026-12-31" {
		t.Errorf("unexpected race info: %q %q %q %d %q", riCountry, riTrack, riTrackID, riLaps, riNext)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "update_race_info", map[string]any{"next_race_date": "31-12-2026"}), "YYYY-MM-DD")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "update_race_info", map[string]any{"laps": 0}), "laps")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "update_race_info", map[string]any{"track_id": "missing"}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "update_race_info", map[string]any{}), "at least one")

	res = mcpTestCallTool(t, r, "delete_racer", map[string]any{"id": createdID})
	if res.IsError {
		t.Fatalf("delete_racer error: %+v", res.Content)
	}
	var count int
	testServer.DB.QueryRow("SELECT COUNT(*) FROM racers WHERE id = ?", createdID).Scan(&count)
	if count != 0 {
		t.Errorf("racer not deleted")
	}
	createdID = 0
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_racer", map[string]any{"id": 999999}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_racer", map[string]any{"id": 0}), "positive")
}

func TestMCP_WriteTracksAndRaceHistory(t *testing.T) {
	t.Setenv("MCP_TOKEN", mcpTestToken)
	t.Setenv("MCP_WRITES", "enabled")
	r := newMCPTestRouter()
	fx := setupMCPTestFixture(t)
	marker := fmt.Sprintf("MCPW%d", time.Now().UnixNano())
	trackID := "mcp-track-" + marker

	// Preserve the board-game track list.
	var originalBG []string
	rows, err := testServer.DB.Query("SELECT track_id FROM board_game_tracks ORDER BY track_id")
	if err != nil {
		t.Fatalf("read original board game tracks: %v", err)
	}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			originalBG = append(originalBG, id)
		}
	}
	rows.Close()
	t.Cleanup(func() {
		testServer.DB.Exec("DELETE FROM tracks WHERE id = ?", trackID)
		testServer.DB.Exec("DELETE FROM board_game_tracks")
		for _, id := range originalBG {
			testServer.DB.Exec("INSERT OR IGNORE INTO board_game_tracks (track_id) VALUES (?)", id)
		}
	})

	res := mcpTestCallTool(t, r, "save_track", map[string]any{
		"id": trackID, "name": "MCP Circuit", "country": "Testland", "length_km": 7, "lap_record": "1:23", "use_map_image": false, "refresh_geojson": true,
	})
	if res.IsError {
		t.Fatalf("save_track create error: %+v", res.Content)
	}
	var tName, tCountry string
	var tLen int
	if err := testServer.DB.QueryRow("SELECT name, country, length_km FROM tracks WHERE id = ?", trackID).Scan(&tName, &tCountry, &tLen); err != nil {
		t.Fatalf("saved track lookup: %v", err)
	}
	if tName != "MCP Circuit" || tCountry != "Testland" || tLen != 7 {
		t.Errorf("unexpected track: %q %q %d", tName, tCountry, tLen)
	}
	res = mcpTestCallTool(t, r, "save_track", map[string]any{"id": trackID, "name": "MCP Circuit 2"})
	if res.IsError {
		t.Fatalf("save_track update error: %+v", res.Content)
	}
	testServer.DB.QueryRow("SELECT name, country, length_km FROM tracks WHERE id = ?", trackID).Scan(&tName, &tCountry, &tLen)
	if tName != "MCP Circuit 2" || tCountry != "Testland" || tLen != 7 {
		t.Errorf("unexpected partially updated track: %q %q %d", tName, tCountry, tLen)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_track", map[string]any{"id": "x", "name": "n", "country": "c", "length_km": 0}), "length_km")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_track", map[string]any{"id": "x", "name": "", "country": "c", "length_km": 5}), "name and country")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_track", map[string]any{"id": "x", "name": "n", "country": "c", "length_km": 5, "extension_id": 999999}), "not found")

	res = mcpTestCallTool(t, r, "set_board_game_tracks", map[string]any{"track_ids": []string{"monza", trackID}})
	if res.IsError {
		t.Fatalf("set_board_game_tracks error: %+v", res.Content)
	}
	testServer.DB.QueryRow("SELECT COUNT(*) FROM board_game_tracks WHERE track_id = ?", trackID).Scan(&tLen)
	if tLen != 1 {
		t.Errorf("custom track not added to board game list")
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "set_board_game_tracks", map[string]any{"track_ids": []string{"does-not-exist"}}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "set_board_game_tracks", map[string]any{}), "track_ids is required")

	res = mcpTestCallTool(t, r, "delete_track", map[string]any{"id": trackID})
	if res.IsError {
		t.Fatalf("delete_track error: %+v", res.Content)
	}
	var count int
	testServer.DB.QueryRow("SELECT COUNT(*) FROM tracks WHERE id = ?", trackID).Scan(&count)
	if count != 0 {
		t.Errorf("track not deleted")
	}
	testServer.DB.QueryRow("SELECT COUNT(*) FROM board_game_tracks WHERE track_id = ?", trackID).Scan(&count)
	if count != 0 {
		t.Errorf("board game association not removed")
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_track", map[string]any{"id": trackID}), "not found")

	var raceID int
	var historyID int
	t.Cleanup(func() {
		if raceID > 0 {
			testServer.DB.Exec("DELETE FROM race_results WHERE race_id = ?", raceID)
			testServer.DB.Exec("DELETE FROM race_history WHERE id = ?", raceID)
		}
		if historyID > 0 {
			testServer.DB.Exec("DELETE FROM race_results WHERE race_id = ?", historyID)
			testServer.DB.Exec("DELETE FROM race_history WHERE id = ?", historyID)
		}
		testServer.DB.Exec("DELETE FROM racer_stats WHERE racer_id IN (?, ?)", fx.racer1, fx.racer2)
	})

	res = mcpTestCallTool(t, r, "save_race_history", map[string]any{
		"name": marker + " GP", "race_date": "2026-03-03", "country": "Italy", "track": "Monza", "track_id": "monza",
		"total_laps": 10, "race_type": "season", "season_id": fx.seasonID,
		"results": []map[string]any{
			{"racer_id": fx.racer1, "racer_name": fx.marker + " Racer A", "position": 1, "fastest_lap": true, "finished": true},
			{"racer_id": fx.racer2, "position": 2, "finished": true},
		},
	})
	if res.IsError {
		t.Fatalf("save_race_history error: %+v", res.Content)
	}
	raceID = mcpTestNum(res.StructuredContent["id"])
	if raceID <= 0 {
		t.Fatalf("save_race_history missing id: %+v", res.StructuredContent)
	}
	var hName, hRaceType string
	testServer.DB.QueryRow("SELECT name, race_type FROM race_history WHERE id = ?", raceID).Scan(&hName, &hRaceType)
	if hName != marker+" GP" || hRaceType != "season" {
		t.Errorf("unexpected race history row: %q %q", hName, hRaceType)
	}
	var p1, p2 int
	testServer.DB.QueryRow("SELECT points FROM race_results WHERE race_id = ? AND racer_id = ?", raceID, fx.racer1).Scan(&p1)
	testServer.DB.QueryRow("SELECT points FROM race_results WHERE race_id = ? AND racer_id = ?", raceID, fx.racer2).Scan(&p2)
	if p1 != 9 || p2 != 6 {
		t.Errorf("unexpected derived points: %d %d", p1, p2)
	}
	var r2Name string
	testServer.DB.QueryRow("SELECT racer_name FROM race_results WHERE race_id = ? AND racer_id = ?", raceID, fx.racer2).Scan(&r2Name)
	if r2Name != fx.marker+" Racer B" {
		t.Errorf("expected racer name fallback, got %q", r2Name)
	}

	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_race_history", map[string]any{"name": "x", "race_type": "bogus", "total_laps": 5}), "race_type")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_race_history", map[string]any{"name": "x", "race_date": "bad", "total_laps": 5}), "YYYY-MM-DD")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_race_history", map[string]any{"name": "x"}), "total_laps")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_race_history", map[string]any{"name": "x", "total_laps": 5, "track_id": "nope"}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_race_history", map[string]any{"name": "x", "total_laps": 5, "results": []map[string]any{{"racer_id": 999999, "position": 1}}}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_race_history", map[string]any{"name": "x", "total_laps": 5, "results": []map[string]any{{"racer_id": fx.racer1, "position": 0}}}), "position")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_race_history", map[string]any{"name": "x", "total_laps": 5, "results": []map[string]any{{"racer_id": fx.racer1, "position": 1}, {"racer_id": fx.racer1, "position": 2}}}), "duplicate")

	res = mcpTestCallTool(t, r, "delete_race_history", map[string]any{"id": raceID})
	if res.IsError {
		t.Fatalf("delete_race_history error: %+v", res.Content)
	}
	testServer.DB.QueryRow("SELECT COUNT(*) FROM race_history WHERE id = ?", raceID).Scan(&count)
	if count != 0 {
		t.Errorf("race history not deleted")
	}
	raceID = 0
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_race_history", map[string]any{"id": 999999}), "not found")

	// One-off race save then delete.
	res = mcpTestCallTool(t, r, "save_race_history", map[string]any{
		"name": marker + " OneOff", "race_date": "2026-04-04", "country": "MC", "track": "Street", "track_id": "monza",
		"total_laps": 5, "race_type": "oneoff",
		"results": []map[string]any{{"racer_id": fx.racer1, "position": 1, "finished": true}},
	})
	if res.IsError {
		t.Fatalf("save oneoff error: %+v", res.Content)
	}
	historyID = mcpTestNum(res.StructuredContent["id"])
	res = mcpTestCallTool(t, r, "delete_oneoff_race", map[string]any{"id": historyID})
	if res.IsError {
		t.Fatalf("delete_oneoff_race error: %+v", res.Content)
	}
	testServer.DB.QueryRow("SELECT COUNT(*) FROM race_history WHERE id = ?", historyID).Scan(&count)
	if count != 0 {
		t.Errorf("one-off race not deleted")
	}
	historyID = 0
	var seasonRaceID int
	testServer.DB.QueryRow("SELECT COALESCE((SELECT id FROM race_history LIMIT 1), 0)").Scan(&seasonRaceID)
	if seasonRaceID > 0 {
		var rt string
		testServer.DB.QueryRow("SELECT COALESCE(race_type,'season') FROM race_history WHERE id = ?", seasonRaceID).Scan(&rt)
		if rt != "oneoff" {
			mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_oneoff_race", map[string]any{"id": seasonRaceID}), "not a one-off")
		}
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_oneoff_race", map[string]any{"id": 999999}), "not found")
}

func TestMCP_WriteSeasonsAndRounds(t *testing.T) {
	t.Setenv("MCP_TOKEN", mcpTestToken)
	t.Setenv("MCP_WRITES", "enabled")
	r := newMCPTestRouter()
	fx := setupMCPTestFixture(t)
	marker := fmt.Sprintf("MCPS%d", time.Now().UnixNano())
	t.Cleanup(func() {
		testServer.DB.Exec("DELETE FROM racer_stats WHERE racer_id IN (?, ?)", fx.racer1, fx.racer2)
	})

	var seasonID int
	t.Cleanup(func() {
		if seasonID > 0 {
			testServer.DB.Exec("DELETE FROM round_snapshot_scores WHERE snapshot_id IN (SELECT id FROM round_snapshots WHERE season_id = ?)", seasonID)
			testServer.DB.Exec("DELETE FROM round_snapshots WHERE season_id = ?", seasonID)
			testServer.DB.Exec("DELETE FROM season_modules WHERE season_id = ?", seasonID)
			testServer.DB.Exec("DELETE FROM seasons WHERE id = ?", seasonID)
		}
	})

	res := mcpTestCallTool(t, r, "create_season", map[string]any{"name": marker + " Season"})
	if res.IsError {
		t.Fatalf("create_season error: %+v", res.Content)
	}
	seasonID = mcpTestNum(res.StructuredContent["id"])
	if seasonID <= 0 {
		t.Fatalf("create_season missing id: %+v", res.StructuredContent)
	}
	var sName, sStatus string
	if err := testServer.DB.QueryRow("SELECT name, status FROM seasons WHERE id = ?", seasonID).Scan(&sName, &sStatus); err != nil {
		t.Fatalf("created season lookup: %v", err)
	}
	if sName != marker+" Season" || sStatus != "active" {
		t.Errorf("unexpected created season: %q %q", sName, sStatus)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "create_season", map[string]any{"name": ""}), "name")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "create_season", map[string]any{"name": "x", "modules": []int{999999}}), "not found")

	res = mcpTestCallTool(t, r, "archive_season", map[string]any{"id": seasonID})
	if res.IsError {
		t.Fatalf("archive_season error: %+v", res.Content)
	}
	testServer.DB.QueryRow("SELECT status, COALESCE(end_date,'') FROM seasons WHERE id = ?", seasonID).Scan(&sStatus, &sName)
	if sStatus != "archived" || sName == "" {
		t.Errorf("season not archived correctly: %q %q", sStatus, sName)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "archive_season", map[string]any{"id": 999999}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "take_round_snapshot", map[string]any{"season_id": seasonID}), "archived")

	// Round lifecycle using the active fixture season.
	var beforePoints int
	testServer.DB.QueryRow("SELECT points FROM racers WHERE id = ?", fx.racer1).Scan(&beforePoints)
	var snapID, roundNum int
	res = mcpTestCallTool(t, r, "take_round_snapshot", map[string]any{"season_id": fx.seasonID, "race_name": marker + " Round"})
	if res.IsError {
		t.Fatalf("take_round_snapshot error: %+v", res.Content)
	}
	snapID = mcpTestNum(res.StructuredContent["id"])
	roundNum = mcpTestNum(res.StructuredContent["round"])
	if snapID <= 0 || roundNum <= 0 {
		t.Fatalf("unexpected take_round_snapshot result: %+v", res.StructuredContent)
	}
	t.Cleanup(func() {
		if snapID > 0 {
			testServer.DB.Exec("DELETE FROM round_snapshot_scores WHERE snapshot_id = ?", snapID)
			testServer.DB.Exec("DELETE FROM round_snapshots WHERE id = ?", snapID)
		}
	})
	mcpExpectToolError(t, mcpTestCallTool(t, r, "take_round_snapshot", map[string]any{"season_id": fx.seasonID, "round": roundNum}), "already exists")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "take_round_snapshot", map[string]any{}), "season_id")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "take_round_snapshot", map[string]any{"season_id": 999999}), "not found")

	var score1, score2 int
	testServer.DB.QueryRow("SELECT id FROM round_snapshot_scores WHERE snapshot_id = ? AND racer_id = ?", snapID, fx.racer1).Scan(&score1)
	testServer.DB.QueryRow("SELECT id FROM round_snapshot_scores WHERE snapshot_id = ? AND racer_id = ?", snapID, fx.racer2).Scan(&score2)
	if score1 == 0 || score2 == 0 {
		t.Fatalf("snapshot scores missing: %d %d", score1, score2)
	}
	res = mcpTestCallTool(t, r, "update_round_scores", map[string]any{
		"id": snapID,
		"scores": []map[string]any{
			{"id": score1, "snapshot_id": snapID, "position": 2, "spins": 1},
			{"id": score2, "position": 1},
		},
	})
	if res.IsError {
		t.Fatalf("update_round_scores error: %+v", res.Content)
	}
	var s1Points, s2Points, s1Pos, s2Pos int
	testServer.DB.QueryRow("SELECT points, position FROM round_snapshot_scores WHERE id = ?", score1).Scan(&s1Points, &s1Pos)
	testServer.DB.QueryRow("SELECT points, position FROM round_snapshot_scores WHERE id = ?", score2).Scan(&s2Points, &s2Pos)
	if s1Pos != 2 || s1Points != 6 || s2Pos != 1 || s2Points != 9 {
		t.Errorf("unexpected updated scores: s1 %d/%d s2 %d/%d", s1Pos, s1Points, s2Pos, s2Points)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "update_round_scores", map[string]any{"id": snapID, "scores": []map[string]any{{"id": 999999, "position": 1}}}), "does not belong")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "update_round_scores", map[string]any{"id": snapID, "scores": []map[string]any{{"id": score1, "position": 1, "spins": -1}}}), "spins")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "update_round_scores", map[string]any{"id": snapID}), "scores")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "update_round_scores", map[string]any{"id": 999999, "scores": []map[string]any{{"id": score1, "position": 1}}}), "not found")

	res = mcpTestCallTool(t, r, "rename_round", map[string]any{"id": snapID, "race_name": marker + " Renamed"})
	if res.IsError {
		t.Fatalf("rename_round error: %+v", res.Content)
	}
	var renamed string
	testServer.DB.QueryRow("SELECT race_name FROM round_snapshots WHERE id = ?", snapID).Scan(&renamed)
	if renamed != marker+" Renamed" {
		t.Errorf("round not renamed: %q", renamed)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "rename_round", map[string]any{"id": snapID, "race_name": " "}), "race_name")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "rename_round", map[string]any{"id": 999999, "race_name": "x"}), "not found")

	res = mcpTestCallTool(t, r, "finalize_round", map[string]any{"id": snapID})
	if res.IsError {
		t.Fatalf("finalize_round error: %+v", res.Content)
	}
	var status string
	var afterPoints int
	testServer.DB.QueryRow("SELECT status FROM round_snapshots WHERE id = ?", snapID).Scan(&status)
	testServer.DB.QueryRow("SELECT points FROM racers WHERE id = ?", fx.racer1).Scan(&afterPoints)
	if status != "final" {
		t.Errorf("snapshot status = %q, want final", status)
	}
	if afterPoints != beforePoints+6 {
		t.Errorf("racer1 points after finalize = %d, want %d", afterPoints, beforePoints+6)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "finalize_round", map[string]any{"id": 999999}), "not found")

	res = mcpTestCallTool(t, r, "delete_round_snapshot", map[string]any{"id": snapID})
	if res.IsError {
		t.Fatalf("delete_round_snapshot error: %+v", res.Content)
	}
	var restoredPoints, count int
	testServer.DB.QueryRow("SELECT points FROM racers WHERE id = ?", fx.racer1).Scan(&restoredPoints)
	if restoredPoints != beforePoints {
		t.Errorf("racer1 points after snapshot delete = %d, want %d", restoredPoints, beforePoints)
	}
	testServer.DB.QueryRow("SELECT COUNT(*) FROM round_snapshots WHERE id = ?", snapID).Scan(&count)
	if count != 0 {
		t.Errorf("snapshot not deleted")
	}
	testServer.DB.QueryRow("SELECT COUNT(*) FROM round_snapshot_scores WHERE snapshot_id = ?", snapID).Scan(&count)
	if count != 0 {
		t.Errorf("snapshot scores not deleted")
	}
	snapID = 0
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_round_snapshot", map[string]any{"id": 999999}), "not found")

	// Delete archived test season.
	res = mcpTestCallTool(t, r, "delete_season", map[string]any{"id": seasonID})
	if res.IsError {
		t.Fatalf("delete_season error: %+v", res.Content)
	}
	testServer.DB.QueryRow("SELECT COUNT(*) FROM seasons WHERE id = ?", seasonID).Scan(&count)
	if count != 0 {
		t.Errorf("season not deleted")
	}
	seasonID = 0
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_season", map[string]any{"id": 999999}), "not found")

	// Race state transitions.
	resetRaceState(t)
	t.Cleanup(func() { resetRaceState(t) })
	res = mcpTestCallTool(t, r, "post_race_state", map[string]any{"action": "start", "total_laps": 12})
	if res.IsError {
		t.Fatalf("post_race_state start error: %+v", res.Content)
	}
	if res.StructuredContent["state"] != "racing" || mcpTestNum(res.StructuredContent["total_laps"]) != 12 {
		t.Errorf("unexpected race state after start: %+v", res.StructuredContent)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "post_race_state", map[string]any{"action": "bogus"}), "action must be")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "post_race_state", map[string]any{"action": "start"}), "invalid race state transition")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "post_race_state", map[string]any{"action": "start", "total_laps": -1}), "total_laps")
	res = mcpTestCallTool(t, r, "post_race_state", map[string]any{"action": "stop"})
	if res.IsError {
		t.Fatalf("post_race_state stop error: %+v", res.Content)
	}
	if res.StructuredContent["state"] != "stopped" {
		t.Errorf("unexpected race state after stop: %+v", res.StructuredContent)
	}
}

func TestMCP_WriteContentAndMechanics(t *testing.T) {
	t.Setenv("MCP_TOKEN", mcpTestToken)
	t.Setenv("MCP_WRITES", "enabled")
	r := newMCPTestRouter()
	fx := setupMCPTestFixture(t)
	marker := fmt.Sprintf("MCPC%d", time.Now().UnixNano())

	var prevCommentaryID int
	testServer.DB.QueryRow("SELECT COALESCE(MAX(id), 0) FROM commentary").Scan(&prevCommentaryID)
	t.Cleanup(func() {
		testServer.DB.Exec("DELETE FROM commentary WHERE id > ?", prevCommentaryID)
		testServer.DB.Exec("DELETE FROM racer_legend_abilities WHERE ability_id IN (SELECT id FROM legend_abilities WHERE name = ?)", marker+" Ability")
		testServer.DB.Exec("DELETE FROM player_upgrades WHERE racer_id = ? AND upgrade_id IN (SELECT id FROM upgrade_cards WHERE name = ?)", fx.racer1, marker+" Card")
		testServer.DB.Exec("DELETE FROM upgrade_cards WHERE name = ?", marker+" Card")
		testServer.DB.Exec("DELETE FROM quotes WHERE text LIKE ?", marker+"%")
		testServer.DB.Exec("DELETE FROM teams WHERE name LIKE ?", marker+"%")
		testServer.DB.Exec("DELETE FROM heat_cards WHERE racer_id = ?", fx.racer1)
		testServer.DB.Exec("DELETE FROM gear_shifts WHERE racer_id = ?", fx.racer1)
		testServer.DB.Exec("DELETE FROM weather_conditions WHERE condition = 'wet' AND race_id = 987654")
		testServer.DB.Exec("DELETE FROM turbo_logs WHERE racer_id = ?", fx.racer1)
		testServer.DB.Exec("DELETE FROM lap_records WHERE race_id = 987654")
		testServer.DB.Exec("DELETE FROM race_events WHERE race_id = 987654")
	})

	// Quotes
	res := mcpTestCallTool(t, r, "save_quote", map[string]any{"text": marker + " Quote"})
	if res.IsError {
		t.Fatalf("save_quote create error: %+v", res.Content)
	}
	quoteID := mcpTestNum(res.StructuredContent["id"])
	var qText, qAuthor string
	testServer.DB.QueryRow("SELECT text, author FROM quotes WHERE id = ?", quoteID).Scan(&qText, &qAuthor)
	if qText != marker+" Quote" || qAuthor != "Commentator" {
		t.Errorf("unexpected quote: %q %q", qText, qAuthor)
	}
	res = mcpTestCallTool(t, r, "save_quote", map[string]any{"id": quoteID, "text": marker + " Quote 2", "author": "Tester"})
	if res.IsError {
		t.Fatalf("save_quote update error: %+v", res.Content)
	}
	testServer.DB.QueryRow("SELECT text, author FROM quotes WHERE id = ?", quoteID).Scan(&qText, &qAuthor)
	if qText != marker+" Quote 2" || qAuthor != "Tester" {
		t.Errorf("unexpected updated quote: %q %q", qText, qAuthor)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_quote", map[string]any{"text": " "}), "text is required")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_quote", map[string]any{"text": "x", "extra": true}), "invalid tool arguments")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_quote", map[string]any{"id": 999999, "text": "x"}), "not found")
	res = mcpTestCallTool(t, r, "delete_quote", map[string]any{"id": quoteID})
	if res.IsError {
		t.Fatalf("delete_quote error: %+v", res.Content)
	}
	var count int
	testServer.DB.QueryRow("SELECT COUNT(*) FROM quotes WHERE id = ?", quoteID).Scan(&count)
	if count != 0 {
		t.Errorf("quote not deleted")
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_quote", map[string]any{"id": quoteID}), "not found")

	// Teams
	res = mcpTestCallTool(t, r, "save_team", map[string]any{"name": marker + " Team"})
	if res.IsError {
		t.Fatalf("save_team create error: %+v", res.Content)
	}
	teamID := mcpTestNum(res.StructuredContent["id"])
	var teamName, teamColor string
	testServer.DB.QueryRow("SELECT name, color FROM teams WHERE id = ?", teamID).Scan(&teamName, &teamColor)
	if teamName != marker+" Team" || teamColor != "#d40000" {
		t.Errorf("unexpected team: %q %q", teamName, teamColor)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_team", map[string]any{"name": strings.ToLower(marker + " Team")}), "already exists")
	res = mcpTestCallTool(t, r, "save_team", map[string]any{"id": teamID, "name": marker + " Team 2", "color": "#00ff00"})
	if res.IsError {
		t.Fatalf("save_team update error: %+v", res.Content)
	}
	res = mcpTestCallTool(t, r, "assign_team", map[string]any{"racer_id": fx.racer1, "team_id": teamID})
	if res.IsError {
		t.Fatalf("assign_team error: %+v", res.Content)
	}
	var assigned int
	testServer.DB.QueryRow("SELECT COALESCE(team_id,0) FROM racers WHERE id = ?", fx.racer1).Scan(&assigned)
	if assigned != teamID {
		t.Errorf("racer team_id = %d, want %d", assigned, teamID)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "assign_team", map[string]any{"racer_id": fx.racer1, "team_id": 999999}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "assign_team", map[string]any{"racer_id": 999999, "team_id": 0}), "not found")
	res = mcpTestCallTool(t, r, "delete_team", map[string]any{"id": teamID})
	if res.IsError {
		t.Fatalf("delete_team error: %+v", res.Content)
	}
	testServer.DB.QueryRow("SELECT COALESCE(team_id,0) FROM racers WHERE id = ?", fx.racer1).Scan(&assigned)
	if assigned != 0 {
		t.Errorf("racer team not cleared: %d", assigned)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_team", map[string]any{"id": teamID}), "not found")

	// Heat cards
	res = mcpTestCallTool(t, r, "add_heat_card", map[string]any{"racer_id": fx.racer1, "location": "hand", "card_type": "heat", "lap_added": 2})
	if res.IsError {
		t.Fatalf("add_heat_card error: %+v", res.Content)
	}
	cardID := mcpTestNum(res.StructuredContent["id"])
	var cardLoc string
	testServer.DB.QueryRow("SELECT location FROM heat_cards WHERE id = ?", cardID).Scan(&cardLoc)
	if cardLoc != "hand" {
		t.Errorf("heat card location = %q", cardLoc)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "add_heat_card", map[string]any{"racer_id": fx.racer1, "location": "trunk"}), "location")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "add_heat_card", map[string]any{"racer_id": 999999, "location": "hand"}), "not found")
	res = mcpTestCallTool(t, r, "delete_heat_card", map[string]any{"id": cardID})
	if res.IsError {
		t.Fatalf("delete_heat_card error: %+v", res.Content)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_heat_card", map[string]any{"id": cardID}), "not found")

	// Gear shifts
	res = mcpTestCallTool(t, r, "add_gear_shift", map[string]any{"racer_id": fx.racer1, "race_id": 0, "lap": 1, "gear": 3, "stress": 2})
	if res.IsError {
		t.Fatalf("add_gear_shift error: %+v", res.Content)
	}
	shiftID := mcpTestNum(res.StructuredContent["id"])
	mcpExpectToolError(t, mcpTestCallTool(t, r, "add_gear_shift", map[string]any{"racer_id": fx.racer1, "lap": 1, "gear": 6}), "gear")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "add_gear_shift", map[string]any{"racer_id": 999999, "lap": 1, "gear": 2}), "not found")
	res = mcpTestCallTool(t, r, "delete_gear_shift", map[string]any{"id": shiftID})
	if res.IsError {
		t.Fatalf("delete_gear_shift error: %+v", res.Content)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_gear_shift", map[string]any{"id": shiftID}), "not found")

	// Upgrade cards, player upgrades
	res = mcpTestCallTool(t, r, "save_upgrade_card", map[string]any{"name": marker + " Card", "description": "Test", "card_type": "upgrade", "cost": 3, "effects": "{}"})
	if res.IsError {
		t.Fatalf("save_upgrade_card error: %+v", res.Content)
	}
	upgradeID := mcpTestNum(res.StructuredContent["id"])
	var cost int
	testServer.DB.QueryRow("SELECT cost FROM upgrade_cards WHERE id = ?", upgradeID).Scan(&cost)
	if cost != 3 {
		t.Errorf("upgrade cost = %d", cost)
	}
	res = mcpTestCallTool(t, r, "save_upgrade_card", map[string]any{"id": upgradeID, "cost": 5})
	if res.IsError {
		t.Fatalf("save_upgrade_card update error: %+v", res.Content)
	}
	testServer.DB.QueryRow("SELECT cost, name FROM upgrade_cards WHERE id = ?", upgradeID).Scan(&cost, &teamName)
	if cost != 5 || teamName != marker+" Card" {
		t.Errorf("unexpected partially updated upgrade: %d %q", cost, teamName)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_upgrade_card", map[string]any{"name": "x", "card_type": "bogus"}), "card_type")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_upgrade_card", map[string]any{"name": "x", "cost": -1}), "cost")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "save_upgrade_card", map[string]any{"id": 999999, "name": "x"}), "not found")

	res = mcpTestCallTool(t, r, "buy_player_upgrade", map[string]any{"racer_id": fx.racer1, "upgrade_id": upgradeID, "season_id": fx.seasonID, "round": 1})
	if res.IsError {
		t.Fatalf("buy_player_upgrade error: %+v", res.Content)
	}
	playerUpgradeID := mcpTestNum(res.StructuredContent["id"])
	mcpExpectToolError(t, mcpTestCallTool(t, r, "buy_player_upgrade", map[string]any{"racer_id": fx.racer1, "upgrade_id": 999999}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "buy_player_upgrade", map[string]any{"racer_id": 999999, "upgrade_id": upgradeID}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "buy_player_upgrade", map[string]any{"racer_id": fx.racer1, "upgrade_id": upgradeID, "season_id": 999999}), "not found")
	res = mcpTestCallTool(t, r, "toggle_player_upgrade", map[string]any{"id": playerUpgradeID, "equipped": false})
	if res.IsError {
		t.Fatalf("toggle_player_upgrade error: %+v", res.Content)
	}
	var equipped int
	testServer.DB.QueryRow("SELECT equipped FROM player_upgrades WHERE id = ?", playerUpgradeID).Scan(&equipped)
	if equipped != 0 {
		t.Errorf("player upgrade equipped = %d, want 0", equipped)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "toggle_player_upgrade", map[string]any{"id": playerUpgradeID}), "equipped is required")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "toggle_player_upgrade", map[string]any{"id": 999999, "equipped": true}), "not found")
	res = mcpTestCallTool(t, r, "delete_player_upgrade", map[string]any{"id": playerUpgradeID})
	if res.IsError {
		t.Fatalf("delete_player_upgrade error: %+v", res.Content)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_player_upgrade", map[string]any{"id": playerUpgradeID}), "not found")
	res = mcpTestCallTool(t, r, "delete_upgrade_card", map[string]any{"id": upgradeID})
	if res.IsError {
		t.Fatalf("delete_upgrade_card error: %+v", res.Content)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_upgrade_card", map[string]any{"id": upgradeID}), "not found")

	// Legend abilities
	var abilityID int
	if err := testServer.DB.QueryRow("SELECT id FROM legend_abilities WHERE extension_id = 0 OR extension_id IN (SELECT extension_id FROM owned_extensions) LIMIT 1").Scan(&abilityID); err != nil {
		t.Fatalf("no seeded legend ability: %v", err)
	}
	res = mcpTestCallTool(t, r, "assign_legend_ability", map[string]any{"racer_id": fx.racer1, "ability_id": abilityID})
	if res.IsError {
		t.Fatalf("assign_legend_ability error: %+v", res.Content)
	}
	rlaID := mcpTestNum(res.StructuredContent["id"])
	t.Cleanup(func() { testServer.DB.Exec("DELETE FROM racer_legend_abilities WHERE id = ?", rlaID) })
	res = mcpTestCallTool(t, r, "toggle_legend_ability", map[string]any{"id": rlaID, "active": false})
	if res.IsError {
		t.Fatalf("toggle_legend_ability error: %+v", res.Content)
	}
	var active int
	testServer.DB.QueryRow("SELECT active FROM racer_legend_abilities WHERE id = ?", rlaID).Scan(&active)
	if active != 0 {
		t.Errorf("legend ability active = %d, want 0", active)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "assign_legend_ability", map[string]any{"racer_id": fx.racer1, "ability_id": 999999}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "assign_legend_ability", map[string]any{"racer_id": 999999, "ability_id": abilityID}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "toggle_legend_ability", map[string]any{"id": rlaID}), "active is required")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "toggle_legend_ability", map[string]any{"id": 999999, "active": true}), "not found")

	// Weather
	res = mcpTestCallTool(t, r, "set_weather", map[string]any{"race_id": 987654, "condition": "wet", "lap_start": 1, "lap_end": 10, "grip_modifier": 0.8})
	if res.IsError {
		t.Fatalf("set_weather create error: %+v", res.Content)
	}
	weatherID := mcpTestNum(res.StructuredContent["id"])
	var wCond string
	var wEnd int
	var wGrip float64
	testServer.DB.QueryRow("SELECT condition, lap_end, grip_modifier FROM weather_conditions WHERE id = ?", weatherID).Scan(&wCond, &wEnd, &wGrip)
	if wCond != "wet" || wEnd != 10 || wGrip != 0.8 {
		t.Errorf("unexpected weather: %q %d %v", wCond, wEnd, wGrip)
	}
	res = mcpTestCallTool(t, r, "set_weather", map[string]any{"id": weatherID, "condition": "dry", "lap_start": 2})
	if res.IsError {
		t.Fatalf("set_weather update error: %+v", res.Content)
	}
	testServer.DB.QueryRow("SELECT condition, lap_end, grip_modifier FROM weather_conditions WHERE id = ?", weatherID).Scan(&wCond, &wEnd, &wGrip)
	if wCond != "dry" || wEnd != 10 || wGrip != 0.8 {
		t.Errorf("unexpected updated weather: %q %d %v", wCond, wEnd, wGrip)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "set_weather", map[string]any{"condition": "snow"}), "condition must be")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "set_weather", map[string]any{"condition": "dry", "lap_start": 5, "lap_end": 4}), "lap_end")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "set_weather", map[string]any{"condition": "dry", "grip_modifier": -1}), "grip_modifier")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "set_weather", map[string]any{"id": 999999, "condition": "dry"}), "not found")
	res = mcpTestCallTool(t, r, "delete_weather", map[string]any{"id": weatherID})
	if res.IsError {
		t.Fatalf("delete_weather error: %+v", res.Content)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_weather", map[string]any{"id": weatherID}), "not found")

	// Turbo logs
	res = mcpTestCallTool(t, r, "add_turbo_log", map[string]any{"racer_id": fx.racer1, "race_id": 0, "lap": 3, "times_used": 2})
	if res.IsError {
		t.Fatalf("add_turbo_log error: %+v", res.Content)
	}
	turboID := mcpTestNum(res.StructuredContent["id"])
	var times int
	testServer.DB.QueryRow("SELECT times_used FROM turbo_logs WHERE id = ?", turboID).Scan(&times)
	if times != 2 {
		t.Errorf("turbo times_used = %d, want 2", times)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "add_turbo_log", map[string]any{"racer_id": fx.racer1, "lap": 0}), "lap")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "add_turbo_log", map[string]any{"racer_id": 999999, "lap": 1}), "not found")
	res = mcpTestCallTool(t, r, "delete_turbo_log", map[string]any{"id": turboID})
	if res.IsError {
		t.Fatalf("delete_turbo_log error: %+v", res.Content)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_turbo_log", map[string]any{"id": turboID}), "not found")

	// Lap records
	if _, err := testServer.DB.Exec("INSERT INTO lap_records (race_id, racer_id, lap_number, position, gear_used, heat_generated, turbo_used) VALUES (987654, ?, 1, 1, 1, 0, 0), (987654, ?, 2, 2, 2, 0, 0)", fx.racer1, fx.racer2); err != nil {
		t.Fatalf("insert lap records: %v", err)
	}
	res = mcpTestCallTool(t, r, "delete_lap_records", map[string]any{"race_id": 987654})
	if res.IsError {
		t.Fatalf("delete_lap_records error: %+v", res.Content)
	}
	testServer.DB.QueryRow("SELECT COUNT(*) FROM lap_records WHERE race_id = 987654").Scan(&count)
	if count != 0 {
		t.Errorf("lap records not deleted: %d remain", count)
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_lap_records", map[string]any{}), "race_id is required")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_lap_records", map[string]any{"race_id": -1}), "non-negative")

	// Race events
	sqlRes, err := testServer.DB.Exec("INSERT INTO race_events (race_id, lap, event_type, racer_id) VALUES (987654, 1, 'spin', ?)", fx.racer1)
	if err != nil {
		t.Fatalf("insert race event: %v", err)
	}
	eventID, _ := sqlRes.LastInsertId()
	res2 := mcpTestCallTool(t, r, "delete_race_event", map[string]any{"id": int(eventID)})
	if res2.IsError {
		t.Fatalf("delete_race_event error: %+v", res2.Content)
	}
	testServer.DB.QueryRow("SELECT COUNT(*) FROM race_events WHERE id = ?", eventID).Scan(&count)
	if count != 0 {
		t.Errorf("race event not deleted")
	}
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_race_event", map[string]any{"id": int(eventID)}), "not found")
	mcpExpectToolError(t, mcpTestCallTool(t, r, "delete_race_event", map[string]any{"id": 0}), "positive")
}
