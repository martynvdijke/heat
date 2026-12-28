package handlers

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"heat/audit"
	"heat/db"
	"heat/middleware"
	"heat/models"
	"heat/racing"
)

// @Summary Get current race info
// @Description Get the current race information (country, track, laps)
// @Tags Race
// @Produce json
// @Success 200 {object} models.RaceInfo
// @Router /api/race-info [get]
func (h *Handler) GetRaceInfo(c *gin.Context) {
	var ri models.RaceInfo
	err := h.S.DB.QueryRow("SELECT country, track, COALESCE(track_id, 'monza'), laps, COALESCE(next_race_date, '') FROM race_info ORDER BY id DESC LIMIT 1").
		Scan(&ri.Country, &ri.Track, &ri.TrackID, &ri.Laps, &ri.NextRaceDate)
	if err != nil {
		ri = models.RaceInfo{Country: "Italy", Track: "Monza", TrackID: "monza", Laps: 53}
	}
	c.JSON(http.StatusOK, ri)
}

// @Summary Update race info
// @Description Update the current race information
// @Tags Race
// @Accept json
// @Produce json
// @Param raceInfo body models.RaceInfo true "Race info"
// @Success 200
// @Failure 400 {object} map[string]string
// @Security cookieAuth
// @Router /api/race-info [post]
func (h *Handler) UpdateRaceInfo(c *gin.Context) {
	var ri models.RaceInfo
	if err := c.ShouldBindJSON(&ri); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if ri.TrackID == "" {
		ri.TrackID = "monza"
	}

	// Validate next_race_date format (YYYY-MM-DD); empty string means unset
	if ri.NextRaceDate != "" {
		if _, err := time.Parse("2006-01-02", ri.NextRaceDate); err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "next_race_date must be in YYYY-MM-DD format"})
			return
		}
	}

	_, err := h.S.DB.Exec("INSERT INTO race_info (country, track, track_id, laps, next_race_date) VALUES (?, ?, ?, ?, ?)",
		ri.Country, ri.Track, ri.TrackID, ri.Laps, ri.NextRaceDate)
	if err != nil {
		internalError(c, err)
		return
	}
	actor := audit.ActorFromContext(c)
	audit.Log(c, h.S.DB, audit.Event{
		Action:     "race.info.update",
		EntityType: "race_info",
		Summary:    actorLabel(actor) + " updated race info: " + ri.Track + " (" + ri.Country + "), " + strconv.Itoa(ri.Laps) + " laps",
		Metadata:   map[string]any{"country": ri.Country, "track": ri.Track, "track_id": ri.TrackID, "laps": ri.Laps, "next_race_date": ri.NextRaceDate},
	})
	c.Status(http.StatusOK)
}

// @Summary Save race to history
// @Description Archive a completed race to history with results
// @Tags Race
// @Accept json
// @Produce json
// @Param race body object true "Race history data with results"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]string
// @Security cookieAuth
// @Router /api/race-history [post]
func (h *Handler) SaveRaceToHistory(c *gin.Context) {
	var input struct {
		Name      string `json:"name"`
		RaceDate  string `json:"race_date"`
		Country   string `json:"country"`
		Track     string `json:"track"`
		TrackID   string `json:"track_id"`
		TotalLaps int    `json:"total_laps"`
		RaceType  string `json:"race_type"`
		SeasonID  *int   `json:"season_id"`
		Results   []struct {
			RacerID     int    `json:"racer_id"`
			RacerName   string `json:"racer_name"`
			Position    int    `json:"position"`
			Points      int    `json:"points"`
			FastestLap  bool   `json:"fastest_lap"`
			Finished    bool   `json:"finished"`
			DidNotStart bool   `json:"did_not_start"`
		} `json:"results"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if input.RaceDate == "" {
		input.RaceDate = time.Now().Format("2006-01-02")
	}
	if input.Name == "" {
		input.Name = input.RaceDate
	}
	if input.RaceType == "" {
		input.RaceType = "season"
	}

	// Championship points are server-authoritative: ignore whatever the client
	// sent and derive them from the finishing position.
	for i := range input.Results {
		if !input.Results[i].Finished || input.Results[i].DidNotStart {
			input.Results[i].Points = 0
		} else {
			input.Results[i].Points = racing.PointsForPosition(input.Results[i].Position)
		}
	}

	isOneOff := input.RaceType == "oneoff"

	// Season linkage: explicit season_id wins; otherwise a season race is
	// linked to the active season (latest active, falling back to the latest
	// of any status); oneoffs stay unlinked.
	var seasonID any
	if input.SeasonID != nil && *input.SeasonID > 0 {
		seasonID = *input.SeasonID
	} else if !isOneOff {
		var sid int
		if err := h.S.DB.QueryRow("SELECT id FROM seasons WHERE status = 'active' ORDER BY id DESC LIMIT 1").Scan(&sid); err == nil && sid > 0 {
			seasonID = sid
		} else if err := h.S.DB.QueryRow("SELECT id FROM seasons ORDER BY id DESC LIMIT 1").Scan(&sid); err == nil && sid > 0 {
			seasonID = sid
		}
	}

	result, err := h.S.DB.Exec("INSERT INTO race_history (name, race_date, country, track, track_id, total_laps, race_type, season_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		input.Name, input.RaceDate, input.Country, input.Track, input.TrackID, input.TotalLaps, input.RaceType, seasonID)
	if err != nil {
		internalError(c, err)
		return
	}
	raceID, _ := result.LastInsertId()

	for _, res := range input.Results {
		h.S.DB.Exec("INSERT INTO race_results (race_id, racer_id, racer_name, position, points, fastest_lap) VALUES (?, ?, ?, ?, ?, ?)",
			raceID, res.RacerID, res.RacerName, res.Position, res.Points, db.BoolToInt(res.FastestLap))

		if !isOneOff {
			h.S.DB.Exec(`INSERT INTO racer_stats (racer_id, races, wins, gold, silver, bronze, fastest_laps, dnf, dns) VALUES (?, 1, ?, ?, ?, ?, ?, ?, ?)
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
				db.BoolToInt(res.Position == 1),
				db.BoolToInt(res.Position == 1),
				db.BoolToInt(res.Position == 2),
				db.BoolToInt(res.Position == 3),
				db.BoolToInt(res.FastestLap),
				db.BoolToInt(!res.Finished && !res.DidNotStart),
				db.BoolToInt(res.DidNotStart))
		}
	}

	if !isOneOff && len(input.Results) > 0 {
		winner := ""
		second := ""
		third := ""
		for _, res := range input.Results {
			if res.Position == 1 {
				winner = res.RacerName
			} else if res.Position == 2 {
				second = res.RacerName
			} else if res.Position == 3 {
				third = res.RacerName
			}
		}
		h.NotifyRaceWinner(winner, input.Track)
		if second != "" && third != "" {
			h.NotifyRacePodium(winner, second, third, input.Track)
		}
	}

	// Push the saved race to Telegram subscribers (non-blocking).
	h.enqueueTelegram(models.TelegramEvent{Kind: "race_saved", RaceID: int(raceID)})

	// Invalidate stats cache after race results change
	h.S.StatsCache.InvalidatePrefix("stats:")

	results := make([]models.RaceResult, len(input.Results))
	for i, res := range input.Results {
		results[i] = models.RaceResult{
			RacerID:    res.RacerID,
			RacerName:  res.RacerName,
			Position:   res.Position,
			Points:     res.Points,
			FastestLap: res.FastestLap,
		}
	}
	go h.SendRaceEmail(input.Name, input.Country, input.Track, input.TotalLaps, results)

	actor := audit.ActorFromContext(c)
	audit.Log(c, h.S.DB, audit.Event{
		Action:     "race_history.create",
		EntityType: "race",
		EntityID:   strconv.FormatInt(raceID, 10),
		Summary:    actorLabel(actor) + " saved race #" + strconv.FormatInt(raceID, 10) + " (" + input.Name + ", " + strconv.Itoa(len(input.Results)) + " results)",
		Metadata: map[string]any{
			"name": input.Name, "race_date": input.RaceDate, "track": input.Track,
			"race_type": input.RaceType, "total_laps": input.TotalLaps, "result_count": len(input.Results),
		},
	})
	c.JSON(http.StatusOK, gin.H{"id": raceID})
}

// @Summary Get race history
// @Description Get race history entries, optionally filtered by ID or type
// @Tags Race
// @Produce json
// @Param id query int false "Race ID"
// @Param type query string false "Race type (season, oneoff)"
// @Success 200 {array} models.RaceHistory
// @Router /api/race-history [get]
func (h *Handler) GetRaceHistory(c *gin.Context) {
	raceID := c.Query("id")
	raceType := c.Query("type")

	var query string
	var args []any

	if raceID != "" {
		query = `SELECT rh.id, COALESCE(rh.name, ''), rh.race_date, rh.country, rh.track, rh.track_id, rh.total_laps, COALESCE(rh.race_type, 'season'),
				 COALESCE(GROUP_CONCAT(rr.racer_id || ':' || rr.racer_name || ':' || rr.position || ':' || rr.points || ':' || rr.fastest_lap, '|'), '') as results
				 FROM race_history rh
				 LEFT JOIN race_results rr ON rh.id = rr.race_id
				 WHERE rh.id = ?
				 GROUP BY rh.id`
		args = []any{raceID}
	} else {
		if raceType != "" {
			query = `SELECT id, COALESCE(name, ''), race_date, country, track, track_id, total_laps, COALESCE(race_type, 'season')
					 FROM race_history WHERE race_type = ? ORDER BY race_date DESC LIMIT 20`
			args = []any{raceType}
		} else {
			query = `SELECT id, COALESCE(name, ''), race_date, country, track, track_id, total_laps, COALESCE(race_type, 'season') FROM race_history ORDER BY race_date DESC LIMIT 20`
		}
	}

	var rows *sql.Rows
	err := middleware.TraceDBQuery(c.Request.Context(), "GetRaceHistory", func(ctx context.Context) error {
		var innerErr error
		rows, innerErr = h.S.DB.QueryContext(ctx, query, args...)
		return innerErr
	})
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

	history := make([]models.RaceHistory, 0)
	for rows.Next() {
		var h models.RaceHistory
		var resultsStr string
		var raceType string
		if raceID != "" {
			rows.Scan(&h.ID, &h.Name, &h.Date, &h.Country, &h.Track, &h.TrackID, &h.TotalLaps, &raceType, &resultsStr)
			h.RaceType = raceType
			if resultsStr != "" {
				for r := range strings.SplitSeq(resultsStr, "|") {
					parts := strings.Split(r, ":")
					if len(parts) >= 5 {
						rid, _ := strconv.Atoi(parts[0])
						pos, _ := strconv.Atoi(parts[2])
						pts, _ := strconv.Atoi(parts[3])
						fl, _ := strconv.Atoi(parts[4])
						h.Results = append(h.Results, models.RaceResult{
							RacerID:    rid,
							RacerName:  parts[1],
							Position:   pos,
							Points:     pts,
							FastestLap: fl == 1,
						})
					}
				}
			}
		} else {
			rows.Scan(&h.ID, &h.Name, &h.Date, &h.Country, &h.Track, &h.TrackID, &h.TotalLaps, &h.RaceType)
		}
		history = append(history, h)
	}
	c.JSON(http.StatusOK, history)
}

// @Summary Delete race from history
// @Description Delete a race history entry by ID
// @Tags Race
// @Produce json
// @Param id query string true "Race ID"
// @Success 200
// @Failure 400 {object} map[string]string
// @Security cookieAuth
// @Router /api/race-history [delete]
func (h *Handler) DeleteRaceHistory(c *gin.Context) {
	id := c.Query("id")
	if id == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "ID required"})
		return
	}
	h.S.DB.Exec("DELETE FROM race_results WHERE race_id = ?", id)
	h.S.DB.Exec("DELETE FROM race_history WHERE id = ?", id)
	actor := audit.ActorFromContext(c)
	audit.Log(c, h.S.DB, audit.Event{
		Action:     "race_history.delete",
		EntityType: "race",
		EntityID:   id,
		Summary:    actorLabel(actor) + " deleted race history #" + id,
	})
	c.Status(http.StatusOK)
}
