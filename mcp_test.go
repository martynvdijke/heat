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
