package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"heat/middleware"
)

func TestRoundMutationsRequireAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.POST("/api/rounds", middleware.CSRFMiddleware(), middleware.AdminOrPlayerAuthMiddleware(testServer), testHandler.TakeRoundSnapshot)
	r.DELETE("/api/rounds", middleware.CSRFMiddleware(), middleware.AuthMiddleware(testServer), testHandler.DeleteRoundSnapshot)

	uniq := time.Now().UnixNano()
	res, err := testServer.DB.Exec("INSERT INTO seasons (name, start_date, status) VALUES (?, date('now'), 'active')", fmt.Sprintf("round-auth-%d", uniq))
	if err != nil {
		t.Fatalf("insert season: %v", err)
	}
	seasonID64, _ := res.LastInsertId()
	seasonID := int(seasonID64)
	res, err = testServer.DB.Exec("INSERT INTO racers (name, profile_picture, car_color, car_name, points, rank) VALUES (?, '', 'red', 'Auth Car', 0, 0)", fmt.Sprintf("AUTH RACER %d", uniq))
	if err != nil {
		t.Fatalf("insert racer: %v", err)
	}
	racerID64, _ := res.LastInsertId()
	racerID := int(racerID64)
	token := createTestPlayerToken(t, racerID)
	t.Cleanup(func() {
		testServer.DB.Exec("DELETE FROM round_snapshot_scores WHERE snapshot_id IN (SELECT id FROM round_snapshots WHERE season_id = ?)", seasonID)
		testServer.DB.Exec("DELETE FROM round_snapshots WHERE season_id = ?", seasonID)
		testServer.DB.Exec("DELETE FROM seasons WHERE id = ?", seasonID)
		testServer.DB.Exec("DELETE FROM racers WHERE id = ?", racerID)
	})

	body, _ := json.Marshal(map[string]any{
		"race_name": fmt.Sprintf("Auth Round %d", uniq),
		"season_id": seasonID,
	})
	origin := "http://127.0.0.1:6270"

	do := func(method, target string, payload []byte, withOrigin bool, playerToken, sessionID string) *httptest.ResponseRecorder {
		t.Helper()
		req, _ := http.NewRequest(method, target, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		if withOrigin {
			req.Header.Set("Origin", origin)
		}
		req.Host = "127.0.0.1:6270"
		if playerToken != "" {
			req.Header.Set("X-Player-Token", playerToken)
		}
		if sessionID != "" {
			req.AddCookie(&http.Cookie{Name: "session", Value: sessionID})
		}
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		return rr
	}

	// A cross-origin/missing-Origin request is rejected by CSRF before auth.
	if rr := do("POST", "/api/rounds", body, false, token, ""); rr.Code != http.StatusForbidden {
		t.Fatalf("missing Origin: expected 403, got %d: %s", rr.Code, rr.Body.String())
	}
	// Anonymous callers can no longer create rounds in a season.
	if rr := do("POST", "/api/rounds", body, true, "", ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous POST: expected 401, got %d: %s", rr.Code, rr.Body.String())
	}
	// A signed-in player can still create the snapshot from the mobile app.
	rr := do("POST", "/api/rounds", body, true, token, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("player POST: expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
	var created struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil || created.ID <= 0 {
		t.Fatalf("player POST: invalid response %q: %v", rr.Body.String(), err)
	}

	// Anonymous deletes are rejected; admin (race director) deletes still work.
	deletePath := fmt.Sprintf("/api/rounds?id=%d", created.ID)
	if rr := do("DELETE", deletePath, nil, true, "", ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous DELETE: expected 401, got %d: %s", rr.Code, rr.Body.String())
	}
	sessionID := createAdminSession(t)
	defer removeAdminSession(sessionID)
	if rr := do("DELETE", deletePath, nil, true, "", sessionID); rr.Code != http.StatusOK {
		t.Fatalf("admin DELETE: expected 200, got %d: %s", rr.Code, rr.Body.String())
	}
}
