package handlers

import (
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"heat/audit"
	"heat/models"
	"heat/racing"
)

// scorePointsForPosition derives championship points for a snapshot score.
// DNF/DNS never score; otherwise the fixed P1..P6 table applies.
func scorePointsForPosition(position int, dnf, dns bool) int {
	if dnf || dns {
		return 0
	}
	return racing.PointsForPosition(position)
}

// effectivePodiumPosition returns the finishing position that should count
// toward a podium. DNF/DNS never podium, regardless of the recorded position.
func effectivePodiumPosition(position int, dnf, dns bool) int {
	if dnf || dns {
		return 0
	}
	return position
}

// recalcRacerRanks recomputes every racer's rank from points (desc) with name
// as the tie-breaker. It must be called inside a transaction.
func recalcRacerRanks(tx *sql.Tx) error {
	_, err := tx.Exec(`UPDATE racers SET rank = (SELECT COUNT(*) FROM racers r2 WHERE r2.points > racers.points OR (r2.points = racers.points AND r2.name < racers.name)) + 1`)
	return err
}

// ensureRacerStats makes sure a racer has a stats row, inserting a zeroed one
// when missing. It must be called inside a transaction.
func ensureRacerStats(tx *sql.Tx, racerID int) error {
	var id int
	err := tx.QueryRow("SELECT id FROM racer_stats WHERE racer_id = ?", racerID).Scan(&id)
	if err == sql.ErrNoRows {
		_, err = tx.Exec("INSERT INTO racer_stats (racer_id, races, wins, gold, silver, bronze, fastest_laps, dnf, dns, spins, overheated) VALUES (?, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)", racerID)
	}
	return err
}

// @Summary Take round snapshot
// @Description Take a snapshot of current racer standings for a season round
// @Tags Seasons
// @Accept json
// @Produce json
// @Param snapshot body object true "Round snapshot data (race_name, season_id, round)"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]string
// @Router /api/rounds [post]
func (h *Handler) TakeRoundSnapshot(c *gin.Context) {
	var input struct {
		RaceName string `json:"race_name"`
		Round    int    `json:"round"`
		SeasonID int    `json:"season_id"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if input.RaceName == "" {
		input.RaceName = time.Now().Format("Round 2006-01-02")
	}
	if input.SeasonID == 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "season_id is required"})
		return
	}

	// Reject if season is archived or missing
	var seasonStatus string
	if err := h.S.DB.QueryRow("SELECT status FROM seasons WHERE id = ?", input.SeasonID).Scan(&seasonStatus); err != nil {
		if err == sql.ErrNoRows {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "season not found"})
		} else {
			internalError(c, err)
		}
		return
	}
	if seasonStatus == "archived" {
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": "cannot create rounds in an archived season"})
		return
	}

	raceDate := time.Now().Format("2006-01-02")

	var roundNum int
	h.S.DB.QueryRow("SELECT COALESCE(MAX(round), 0) + 1 FROM round_snapshots WHERE season_id = ?", input.SeasonID).Scan(&roundNum)
	if input.Round > 0 {
		roundNum = input.Round
	}

	rows, err := h.S.DB.Query("SELECT id, name, points FROM racers ORDER BY points DESC, name ASC")
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

	type racerScore struct {
		ID     int
		Name   string
		Points int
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

	tx, err := h.S.DB.Begin()
	if err != nil {
		internalError(c, err)
		return
	}
	defer tx.Rollback()

	res, err := tx.Exec("INSERT INTO round_snapshots (season_id, race_name, race_date, round, status) VALUES (?, ?, ?, ?, 'draft')",
		input.SeasonID, input.RaceName, raceDate, roundNum)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint") {
			c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": "round number already exists in this season"})
		} else {
			internalError(c, err)
		}
		return
	}
	snapshotID, _ := res.LastInsertId()

	if len(scores) > 0 {
		query := "INSERT INTO round_snapshot_scores (snapshot_id, racer_id, racer_name, points, position, dnf, dns, spins, overheated) VALUES "
		args := make([]interface{}, 0, len(scores)*9)
		for i, s := range scores {
			if i > 0 {
				query += ", "
			}
			query += "(?, ?, ?, ?, ?, 0, 0, 0, 0)"
			args = append(args, snapshotID, s.ID, s.Name, racing.PointsForPosition(i+1), i+1)
		}
		if _, err := tx.Exec(query, args...); err != nil {
			internalError(c, err)
			return
		}
	}

	if err := tx.Commit(); err != nil {
		internalError(c, err)
		return
	}

	h.auditEvent(c, "round.create", "round", strconv.FormatInt(snapshotID, 10), actorLabel(audit.ActorFromContext(c))+" created round "+strconv.Itoa(roundNum)+" snapshot #"+strconv.FormatInt(snapshotID, 10), map[string]any{"round": roundNum, "race_name": input.RaceName, "season_id": input.SeasonID})
	h.S.BroadcastRacers()
	c.JSON(http.StatusOK, gin.H{"id": snapshotID, "round": roundNum})
}

// @Summary Get round snapshots batch
// @Description Get multiple round snapshots with scores by IDs (comma-separated)
// @Tags Seasons
// @Produce json
// @Param ids query string true "Comma-separated snapshot IDs"
// @Success 200 {array} models.RoundSnapshot
// @Router /api/rounds/batch [get]
func (h *Handler) GetRoundSnapshotsBatch(c *gin.Context) {
	idsStr := c.Query("ids")
	if idsStr == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "ids required"})
		return
	}

	idStrs := strings.Split(idsStr, ",")
	ids := make([]int, 0, len(idStrs))
	placeholders := make([]string, 0, len(idStrs))
	for _, s := range idStrs {
		id, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			continue
		}
		ids = append(ids, id)
		placeholders = append(placeholders, "?")
	}

	if len(ids) == 0 {
		c.JSON(http.StatusOK, []models.RoundSnapshot{})
		return
	}

	query := fmt.Sprintf(
		"SELECT id, season_id, race_name, race_date, round, created_at, status FROM round_snapshots WHERE id IN (%s) ORDER BY round ASC",
		strings.Join(placeholders, ","),
	)
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}

	rows, err := h.S.DB.Query(query, args...)
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

	snapshotIdx := make(map[int]int)
	var snapshots []models.RoundSnapshot
	for rows.Next() {
		var s models.RoundSnapshot
		if err := rows.Scan(&s.ID, &s.SeasonID, &s.RaceName, &s.RaceDate, &s.Round, &s.CreatedAt, &s.Status); err != nil {
			continue
		}
		snapshotIdx[s.ID] = len(snapshots)
		snapshots = append(snapshots, s)
	}

	if len(snapshots) == 0 {
		c.JSON(http.StatusOK, snapshots)
		return
	}

	scoreQuery := fmt.Sprintf(
		"SELECT id, snapshot_id, racer_id, racer_name, points, position, dnf, dns, spins, overheated FROM round_snapshot_scores WHERE snapshot_id IN (%s) ORDER BY position",
		strings.Join(placeholders, ","),
	)
	scoreRows, err := h.S.DB.Query(scoreQuery, args...)
	if err != nil {
		internalError(c, err)
		return
	}
	defer scoreRows.Close()

	for scoreRows.Next() {
		var sc models.RoundSnapshotScore
		if err := scoreRows.Scan(&sc.ID, &sc.SnapshotID, &sc.RacerID, &sc.RacerName, &sc.Points, &sc.Position, &sc.DNF, &sc.DNS, &sc.Spins, &sc.Overheated); err != nil {
			continue
		}
		if idx, ok := snapshotIdx[sc.SnapshotID]; ok {
			snapshots[idx].Scores = append(snapshots[idx].Scores, sc)
		}
	}

	c.JSON(http.StatusOK, snapshots)
}

// @Summary Get round snapshots
// @Description Get round snapshots, optionally filtered by ID or season_id
// @Tags Seasons
// @Produce json
// @Param id query int false "Snapshot ID"
// @Param season_id query int false "Season ID"
// @Success 200 {array} models.RoundSnapshot
// @Router /api/rounds [get]
func (h *Handler) GetRoundSnapshots(c *gin.Context) {
	idStr := c.Query("id")
	seasonIDStr := c.Query("season_id")

	if idStr != "" {
		id, _ := strconv.Atoi(idStr)
		var s models.RoundSnapshot
		err := h.S.DB.QueryRow("SELECT id, season_id, race_name, race_date, round, created_at, status FROM round_snapshots WHERE id = ?", id).
			Scan(&s.ID, &s.SeasonID, &s.RaceName, &s.RaceDate, &s.Round, &s.CreatedAt, &s.Status)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "snapshot not found"})
			return
		}

		scoreRows, err := h.S.DB.Query("SELECT id, snapshot_id, racer_id, racer_name, points, position, dnf, dns, spins, overheated FROM round_snapshot_scores WHERE snapshot_id = ? ORDER BY position", id)
		if err != nil {
			internalError(c, err)
			return
		}
		defer scoreRows.Close()

		for scoreRows.Next() {
			var sc models.RoundSnapshotScore
			if err := scoreRows.Scan(&sc.ID, &sc.SnapshotID, &sc.RacerID, &sc.RacerName, &sc.Points, &sc.Position, &sc.DNF, &sc.DNS, &sc.Spins, &sc.Overheated); err != nil {
				continue
			}
			s.Scores = append(s.Scores, sc)
		}

		c.JSON(http.StatusOK, s)
		return
	}

	query := "SELECT id, season_id, race_name, race_date, round, created_at, status FROM round_snapshots ORDER BY round ASC"
	args := []any{}
	if seasonIDStr != "" {
		query = "SELECT id, season_id, race_name, race_date, round, created_at, status FROM round_snapshots WHERE season_id = ? ORDER BY round ASC"
		args = append(args, seasonIDStr)
	} else if seasonIDs, err := parseSeasonScope(c); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	} else if len(seasonIDs) > 0 {
		placeholders := make([]string, len(seasonIDs))
		for i, sid := range seasonIDs {
			placeholders[i] = "?"
			args = append(args, sid)
		}
		query = "SELECT id, season_id, race_name, race_date, round, created_at, status FROM round_snapshots WHERE season_id IN (" + strings.Join(placeholders, ",") + ") ORDER BY round ASC"
	}

	rows, err := h.S.DB.Query(query, args...)
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

	snapshots := make([]models.RoundSnapshot, 0)
	for rows.Next() {
		var s models.RoundSnapshot
		if err := rows.Scan(&s.ID, &s.SeasonID, &s.RaceName, &s.RaceDate, &s.Round, &s.CreatedAt, &s.Status); err != nil {
			continue
		}
		snapshots = append(snapshots, s)
	}
	c.JSON(http.StatusOK, snapshots)
}

// @Summary Delete round snapshot
// @Description Delete a round snapshot by ID
// @Tags Seasons
// @Produce json
// @Param id query string true "Snapshot ID"
// @Success 200
// @Failure 400 {object} map[string]string
// @Router /api/rounds [delete]
func (h *Handler) DeleteRoundSnapshot(c *gin.Context) {
	id := c.Query("id")
	if id == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "id required"})
		return
	}

	// Check if parent season is archived
	var seasonID int
	var status string
	err := h.S.DB.QueryRow("SELECT season_id, COALESCE(status, 'draft') FROM round_snapshots WHERE id = ?", id).Scan(&seasonID, &status)
	if err != nil {
		if err == sql.ErrNoRows {
			// Preserve the historical no-op behaviour for unknown round IDs.
			c.Status(http.StatusOK)
		} else {
			internalError(c, err)
		}
		return
	}
	var seasonStatus string
	if err := h.S.DB.QueryRow("SELECT status FROM seasons WHERE id = ?", seasonID).Scan(&seasonStatus); err != nil {
		if err == sql.ErrNoRows {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "season not found"})
		} else {
			internalError(c, err)
		}
		return
	}
	if seasonStatus == "archived" {
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": "cannot delete rounds in an archived season"})
		return
	}

	tx, err := h.S.DB.Begin()
	if err != nil {
		internalError(c, err)
		return
	}
	defer tx.Rollback()

	if status == "final" {
		rows, err := tx.Query("SELECT racer_id, applied_points, applied_dnf, applied_dns, applied_spins, applied_overheated, applied_position FROM round_snapshot_scores WHERE snapshot_id = ?", id)
		if err != nil {
			internalError(c, err)
			return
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
			if _, err := tx.Exec("UPDATE racers SET points = MAX(0, points - ?) WHERE id = ?", a.Points, a.RacerID); err != nil {
				internalError(c, err)
				return
			}
			if err := ensureRacerStats(tx, a.RacerID); err != nil {
				internalError(c, err)
				return
			}
			wins, gold, silver, bronze := racing.PodiumForPosition(a.AppliedPosition)
			if _, err := tx.Exec("UPDATE racer_stats SET races = MAX(0, races - 1), wins = MAX(0, wins - ?), gold = MAX(0, gold - ?), silver = MAX(0, silver - ?), bronze = MAX(0, bronze - ?), dnf = MAX(0, dnf - ?), dns = MAX(0, dns - ?), spins = MAX(0, spins - ?), overheated = MAX(0, overheated - ?) WHERE racer_id = ?",
				wins, gold, silver, bronze, a.DNF, a.DNS, a.Spins, a.Overheated, a.RacerID); err != nil {
				internalError(c, err)
				return
			}
		}

		if err := recalcRacerRanks(tx); err != nil {
			internalError(c, err)
			return
		}
	}

	if _, err := tx.Exec("DELETE FROM round_snapshot_scores WHERE snapshot_id = ?", id); err != nil {
		internalError(c, err)
		return
	}
	if _, err := tx.Exec("DELETE FROM round_snapshots WHERE id = ?", id); err != nil {
		internalError(c, err)
		return
	}
	if err := tx.Commit(); err != nil {
		internalError(c, err)
		return
	}
	h.S.StatsCache.InvalidatePrefix("stats:")
	h.S.BroadcastRacers()
	h.auditEvent(c, "round.delete", "round", id, actorLabel(audit.ActorFromContext(c))+" deleted round snapshot #"+id, map[string]any{"round_id": id})
	c.Status(http.StatusOK)
}

// @Summary Update round scores
// @Description Update the scores for a round. Points are always derived server-side.
// @Tags Seasons
// @Accept json
// @Produce json
// @Param id query string true "Round snapshot ID"
// @Param scores body []models.RoundSnapshotScore true "Array of updated scores"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Security cookieAuth
// @Router /api/rounds [patch]
func (h *Handler) UpdateRoundScores(c *gin.Context) {
	idStr := c.Query("id")
	if idStr == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "id required"})
		return
	}

	var status string
	var seasonID int
	err := h.S.DB.QueryRow("SELECT status, season_id FROM round_snapshots WHERE id = ?", idStr).Scan(&status, &seasonID)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "round not found"})
		return
	}

	// Check if parent season is archived
	var seasonStatus string
	if err := h.S.DB.QueryRow("SELECT status FROM seasons WHERE id = ?", seasonID).Scan(&seasonStatus); err != nil {
		if err == sql.ErrNoRows {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "season not found"})
		} else {
			internalError(c, err)
		}
		return
	}
	if seasonStatus == "archived" {
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": "cannot edit rounds in an archived season"})
		return
	}

	var scores []models.RoundSnapshotScore
	if err := c.ShouldBindJSON(&scores); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tx, err := h.S.DB.Begin()
	if err != nil {
		internalError(c, err)
		return
	}
	defer tx.Rollback()

	isFinal := status == "final"

	for _, sc := range scores {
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
		err := tx.QueryRow("SELECT racer_id, applied, applied_points, applied_dnf, applied_dns, applied_spins, applied_overheated, applied_position FROM round_snapshot_scores WHERE id = ? AND snapshot_id = ?", sc.ID, idStr).
			Scan(&old.RacerID, &old.Applied, &old.AppliedPoints, &old.AppliedDNF, &old.AppliedDNS, &old.AppliedSpins, &old.AppliedOverheated, &old.AppliedPosition)
		if err != nil {
			if err == sql.ErrNoRows {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "score does not belong to round"})
			} else {
				internalError(c, err)
			}
			return
		}

		newPoints := scorePointsForPosition(sc.Position, sc.DNF, sc.DNS)
		newDNF := boolToInt(sc.DNF)
		newDNS := boolToInt(sc.DNS)
		newPosition := effectivePodiumPosition(sc.Position, sc.DNF, sc.DNS)

		if isFinal {
			if _, err := tx.Exec("UPDATE round_snapshot_scores SET points = ?, position = ?, dnf = ?, dns = ?, spins = ?, overheated = ?, applied = 1, applied_points = ?, applied_dnf = ?, applied_dns = ?, applied_spins = ?, applied_overheated = ?, applied_position = ? WHERE id = ? AND snapshot_id = ?",
				newPoints, sc.Position, sc.DNF, sc.DNS, sc.Spins, sc.Overheated, newPoints, newDNF, newDNS, sc.Spins, sc.Overheated, newPosition, sc.ID, idStr); err != nil {
				internalError(c, err)
				return
			}

			// Apply only the change since the last applied values.
			if _, err := tx.Exec("UPDATE racers SET points = MAX(0, points + ?) WHERE id = ?", newPoints-old.AppliedPoints, old.RacerID); err != nil {
				internalError(c, err)
				return
			}
			if err := ensureRacerStats(tx, old.RacerID); err != nil {
				internalError(c, err)
				return
			}

			// Podium deltas are derived from the position that was previously
			// applied versus the position now being applied.
			oldWins, oldGold, oldSilver, oldBronze := racing.PodiumForPosition(old.AppliedPosition)
			newWins, newGold, newSilver, newBronze := racing.PodiumForPosition(newPosition)
			if _, err := tx.Exec("UPDATE racer_stats SET dnf = MAX(0, dnf + ?), dns = MAX(0, dns + ?), spins = MAX(0, spins + ?), overheated = MAX(0, overheated + ?), wins = MAX(0, wins + ?), gold = MAX(0, gold + ?), silver = MAX(0, silver + ?), bronze = MAX(0, bronze + ?) WHERE racer_id = ?",
				newDNF-old.AppliedDNF, newDNS-old.AppliedDNS, sc.Spins-old.AppliedSpins, sc.Overheated-old.AppliedOverheated,
				newWins-oldWins, newGold-oldGold, newSilver-oldSilver, newBronze-oldBronze, old.RacerID); err != nil {
				internalError(c, err)
				return
			}
		} else {
			if _, err := tx.Exec("UPDATE round_snapshot_scores SET points = ?, position = ?, dnf = ?, dns = ?, spins = ?, overheated = ? WHERE id = ? AND snapshot_id = ?",
				newPoints, sc.Position, sc.DNF, sc.DNS, sc.Spins, sc.Overheated, sc.ID, idStr); err != nil {
				internalError(c, err)
				return
			}
		}
	}

	if isFinal {
		if err := recalcRacerRanks(tx); err != nil {
			internalError(c, err)
			return
		}
	}

	if err := tx.Commit(); err != nil {
		internalError(c, err)
		return
	}

	h.S.StatsCache.InvalidatePrefix("stats:")
	h.S.BroadcastRacers()

	h.auditEvent(c, "round.scores.update", "round", idStr, actorLabel(audit.ActorFromContext(c))+" updated scores for round #"+idStr, map[string]any{"round_id": idStr, "score_count": len(scores)})
	c.JSON(http.StatusOK, gin.H{"status": "saved"})
}

// @Summary Finalize a round
// @Description Mark a round final and update driver totals (points, stats, spins).
// @Tags Seasons
// @Accept json
// @Produce json
// @Param id query string true "Round snapshot ID"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Security cookieAuth
// @Router /api/rounds/finalize [patch]
func (h *Handler) FinalizeRound(c *gin.Context) {
	idStr := c.Query("id")
	if idStr == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "id required"})
		return
	}

	var status string
	var seasonID int
	var raceName, raceDate string
	err := h.S.DB.QueryRow("SELECT status, season_id, race_name, race_date FROM round_snapshots WHERE id = ?", idStr).Scan(&status, &seasonID, &raceName, &raceDate)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "round not found"})
		return
	}
	wasFinal := status == "final"

	// Check if parent season is archived
	var seasonStatus string
	if err := h.S.DB.QueryRow("SELECT status FROM seasons WHERE id = ?", seasonID).Scan(&seasonStatus); err != nil {
		if err == sql.ErrNoRows {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "season not found"})
		} else {
			internalError(c, err)
		}
		return
	}
	if seasonStatus == "archived" {
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": "cannot finalize rounds in an archived season"})
		return
	}

	rows, err := h.S.DB.Query("SELECT id, racer_id, racer_name, position, dnf, dns, spins, overheated, applied, applied_points, applied_dnf, applied_dns, applied_spins, applied_overheated, applied_position FROM round_snapshot_scores WHERE snapshot_id = ?", idStr)
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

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
			RacerID:    s.RacerID,
			RacerName:  s.RacerName,
			Points:     s.Points,
			Position:   s.Position,
			DNF:        s.DNF,
			DNS:        s.DNS,
			Spins:      s.Spins,
			Overheated: s.Overheated,
		})
	}
	rows.Close()

	tx, err := h.S.DB.Begin()
	if err != nil {
		internalError(c, err)
		return
	}
	defer tx.Rollback()

	for _, s := range scores {
		newDNF := boolToInt(s.DNF)
		newDNS := boolToInt(s.DNS)
		newPosition := effectivePodiumPosition(s.Position, s.DNF, s.DNS)
		newWins, newGold, newSilver, newBronze := racing.PodiumForPosition(newPosition)
		oldWins, oldGold, oldSilver, oldBronze := racing.PodiumForPosition(s.AppliedPosition)

		if s.Applied == 0 {
			// First application: add full values and count the race once.
			if _, err := tx.Exec("UPDATE racers SET points = points + ? WHERE id = ?", s.Points, s.RacerID); err != nil {
				internalError(c, err)
				return
			}
			if err := ensureRacerStats(tx, s.RacerID); err != nil {
				internalError(c, err)
				return
			}
			if _, err := tx.Exec("UPDATE racer_stats SET races = races + 1, wins = wins + ?, gold = gold + ?, silver = silver + ?, bronze = bronze + ?, dnf = dnf + ?, dns = dns + ?, spins = spins + ?, overheated = overheated + ? WHERE racer_id = ?",
				newWins, newGold, newSilver, newBronze, newDNF, newDNS, s.Spins, s.Overheated, s.RacerID); err != nil {
				internalError(c, err)
				return
			}
		} else {
			// Already applied: only apply the deltas, never count another race.
			if _, err := tx.Exec("UPDATE racers SET points = MAX(0, points + ?) WHERE id = ?", s.Points-s.AppliedPoints, s.RacerID); err != nil {
				internalError(c, err)
				return
			}
			if err := ensureRacerStats(tx, s.RacerID); err != nil {
				internalError(c, err)
				return
			}
			if _, err := tx.Exec("UPDATE racer_stats SET dnf = MAX(0, dnf + ?), dns = MAX(0, dns + ?), spins = MAX(0, spins + ?), overheated = MAX(0, overheated + ?), wins = MAX(0, wins + ?), gold = MAX(0, gold + ?), silver = MAX(0, silver + ?), bronze = MAX(0, bronze + ?) WHERE racer_id = ?",
				newDNF-s.AppliedDNF, newDNS-s.AppliedDNS, s.Spins-s.AppliedSpins, s.Overheated-s.AppliedOverheated,
				newWins-oldWins, newGold-oldGold, newSilver-oldSilver, newBronze-oldBronze, s.RacerID); err != nil {
				internalError(c, err)
				return
			}
		}

		if _, err := tx.Exec("UPDATE round_snapshot_scores SET points = ?, position = ?, applied = 1, applied_points = ?, applied_dnf = ?, applied_dns = ?, applied_spins = ?, applied_overheated = ?, applied_position = ? WHERE id = ?",
			s.Points, s.Position, s.Points, newDNF, newDNS, s.Spins, s.Overheated, newPosition, s.ID); err != nil {
			internalError(c, err)
			return
		}
	}

	if err := recalcRacerRanks(tx); err != nil {
		internalError(c, err)
		return
	}

	// Mark round as final
	_, err = tx.Exec("UPDATE round_snapshots SET status = 'final' WHERE id = ?", idStr)
	if err != nil {
		internalError(c, err)
		return
	}

	if err := tx.Commit(); err != nil {
		internalError(c, err)
		return
	}

	h.S.StatsCache.InvalidatePrefix("stats:")
	h.S.BroadcastRacers()

	if !wasFinal {
		// Send email notifications asynchronously
		go h.SendRoundEmail(raceName, raceDate, emailScores)

		// Push the finalized results to Android devices (non-blocking).
		go h.SendRoundPush(raceName)

		// Push the finalized results to Telegram subscribers (non-blocking).
		h.enqueueTelegram(models.TelegramEvent{Kind: "round_final"})
	}

	h.auditEvent(c, "round.finalize", "round", idStr, actorLabel(audit.ActorFromContext(c))+" finalized round #"+idStr+" ("+raceName+")", map[string]any{"round_id": idStr, "race_name": raceName, "was_final": wasFinal})
	c.JSON(http.StatusOK, gin.H{"status": "finalized"})
}

// @Summary Rename a round
// @Description Rename a round/race name (works for draft and final rounds)
// @Tags Seasons
// @Accept json
// @Produce json
// @Param id query string true "Round snapshot ID"
// @Param body body object true "Round name (race_name)"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Security cookieAuth
// @Router /api/rounds/name [patch]
func (h *Handler) RenameRound(c *gin.Context) {
	idStr := c.Query("id")
	if idStr == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "id required"})
		return
	}

	var input struct {
		RaceName string `json:"race_name"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	input.RaceName = strings.TrimSpace(input.RaceName)
	if input.RaceName == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "race_name required"})
		return
	}

	var seasonID int
	if err := h.S.DB.QueryRow("SELECT season_id FROM round_snapshots WHERE id = ?", idStr).Scan(&seasonID); err != nil {
		if err == sql.ErrNoRows {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "round not found"})
		} else {
			internalError(c, err)
		}
		return
	}

	var seasonStatus string
	if err := h.S.DB.QueryRow("SELECT status FROM seasons WHERE id = ?", seasonID).Scan(&seasonStatus); err != nil {
		if err == sql.ErrNoRows {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "season not found"})
		} else {
			internalError(c, err)
		}
		return
	}
	if seasonStatus == "archived" {
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": "cannot edit rounds in an archived season"})
		return
	}

	if _, err := h.S.DB.Exec("UPDATE round_snapshots SET race_name = ? WHERE id = ?", input.RaceName, idStr); err != nil {
		internalError(c, err)
		return
	}

	h.auditEvent(c, "round.rename", "round", idStr, actorLabel(audit.ActorFromContext(c))+" renamed round #"+idStr+" to "+input.RaceName, map[string]any{"round_id": idStr, "race_name": input.RaceName})
	c.JSON(http.StatusOK, gin.H{"status": "renamed"})
}

// @Summary List seasons
// @Description Get the list of all seasons
// @Tags Seasons
// @Produce json
// @Success 200 {array} models.Season
// @Router /api/seasons [get]
func (h *Handler) GetSeasons(c *gin.Context) {
	rows, err := h.S.DB.Query("SELECT id, name, start_date, COALESCE(end_date, ''), status, created_at FROM seasons ORDER BY id DESC")
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

	seasons := make([]models.Season, 0)
	for rows.Next() {
		var s models.Season
		if err := rows.Scan(&s.ID, &s.Name, &s.StartDate, &s.EndDate, &s.Status, &s.CreatedAt); err != nil {
			continue
		}
		seasons = append(seasons, s)
	}

	// Attach configured modules per season
	moduleRows, err := h.S.DB.Query("SELECT season_id, module_id FROM season_modules ORDER BY season_id, module_id")
	if err == nil {
		modulesBySeason := make(map[int][]int)
		for moduleRows.Next() {
			var seasonID, moduleID int
			if moduleRows.Scan(&seasonID, &moduleID) == nil {
				modulesBySeason[seasonID] = append(modulesBySeason[seasonID], moduleID)
			}
		}
		moduleRows.Close()
		for i := range seasons {
			seasons[i].ModuleIDs = modulesBySeason[seasons[i].ID]
		}
	}

	c.JSON(http.StatusOK, seasons)
}

// @Summary Create season
// @Description Create a new season
// @Tags Seasons
// @Accept json
// @Produce json
// @Param season body object true "Season data (name)"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]string
// @Security cookieAuth
// @Router /api/seasons [post]
func (h *Handler) CreateSeason(c *gin.Context) {
	var input struct {
		Name    string `json:"name"`
		Modules []int  `json:"modules"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.Name == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "name required"})
		return
	}

	res, err := h.S.DB.Exec("INSERT INTO seasons (name, start_date, status) VALUES (?, date('now'), 'active')", input.Name)
	if err != nil {
		internalError(c, err)
		return
	}
	id, _ := res.LastInsertId()

	if len(input.Modules) > 0 {
		for _, moduleID := range input.Modules {
			h.S.DB.Exec("INSERT OR IGNORE INTO season_modules (season_id, module_id) VALUES (?, ?)", id, moduleID)
		}
	}
	h.auditEvent(c, "season.create", "season", strconv.FormatInt(id, 10), actorLabel(audit.ActorFromContext(c))+" created season #"+strconv.FormatInt(id, 10)+" ("+input.Name+")", map[string]any{"name": input.Name, "modules": input.Modules})
	c.JSON(http.StatusOK, gin.H{"id": id})
}

// @Summary Delete season
// @Description Delete a season by ID
// @Tags Seasons
// @Produce json
// @Param id query string true "Season ID"
// @Success 200
// @Security cookieAuth
// @Router /api/seasons [delete]
func (h *Handler) DeleteSeason(c *gin.Context) {
	id := c.Query("id")
	if id == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "id required"})
		return
	}
	h.S.DB.Exec("DELETE FROM round_snapshot_scores WHERE snapshot_id IN (SELECT id FROM round_snapshots WHERE season_id = ?)", id)
	h.S.DB.Exec("DELETE FROM round_snapshots WHERE season_id = ?", id)
	h.S.DB.Exec("DELETE FROM season_modules WHERE season_id = ?", id)
	h.S.DB.Exec("DELETE FROM seasons WHERE id = ?", id)
	h.auditEvent(c, "season.delete", "season", id, actorLabel(audit.ActorFromContext(c))+" deleted season #"+id, map[string]any{"season_id": id})
	c.Status(http.StatusOK)
}

// @Summary Archive season
// @Description Archive a season by ID
// @Tags Seasons
// @Produce json
// @Param id query string true "Season ID"
// @Success 200
// @Failure 400 {object} map[string]string
// @Security cookieAuth
// @Router /api/seasons/archive [post]
func (h *Handler) ArchiveSeason(c *gin.Context) {
	id := c.Query("id")
	if id == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "id required"})
		return
	}
	_, err := h.S.DB.Exec("UPDATE seasons SET status = 'archived', end_date = date('now') WHERE id = ?", id)
	if err != nil {
		internalError(c, err)
		return
	}
	h.auditEvent(c, "season.archive", "season", id, actorLabel(audit.ActorFromContext(c))+" archived season #"+id, map[string]any{"season_id": id})
	c.Status(http.StatusOK)
}
