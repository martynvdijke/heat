package handlers

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"heat/app"
	"heat/audit"
	"heat/models"
)

// Heat Cards

func (h *Handler) GetHeatCards(c *gin.Context) {
	racerIDStr := c.Query("racer_id")
	racerID, _ := strconv.Atoi(racerIDStr)

	query := "SELECT id, racer_id, location, card_type, lap_added FROM heat_cards"
	var args []any
	if racerID > 0 {
		query += " WHERE racer_id = ?"
		args = append(args, racerID)
	}
	query += " ORDER BY racer_id, location"

	rows, err := h.S.DB.Query(query, args...)
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

	cards := make([]models.HeatCard, 0)
	for rows.Next() {
		var hc models.HeatCard
		if err := rows.Scan(&hc.ID, &hc.RacerID, &hc.Location, &hc.CardType, &hc.LapAdded); err != nil {
			continue
		}
		cards = append(cards, hc)
	}
	c.JSON(http.StatusOK, cards)
}

func (h *Handler) AddHeatCard(c *gin.Context) {
	var hc models.HeatCard
	if err := c.ShouldBindJSON(&hc); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	_, err := h.S.DB.Exec("INSERT INTO heat_cards (racer_id, location, card_type, lap_added) VALUES (?, ?, ?, ?)",
		hc.RacerID, hc.Location, hc.CardType, hc.LapAdded)
	if err != nil {
		internalError(c, err)
		return
	}
	h.auditEvent(c, "heat_card.add", "racer", strconv.Itoa(hc.RacerID), actorLabel(audit.ActorFromContext(c))+" added heat card to racer #"+strconv.Itoa(hc.RacerID)+" ("+hc.Location+")", map[string]any{"racer_id": hc.RacerID, "location": hc.Location, "card_type": hc.CardType, "lap_added": hc.LapAdded})
	app.TrySend(h.S, h.S.GameMechanicsBroadcast, models.GameMechanicsUpdate{Type: "heat_cards", RacerID: hc.RacerID, Action: "added"})
	c.Status(http.StatusOK)
}

func (h *Handler) MoveHeatCard(c *gin.Context) {
	var req struct {
		CardID   int    `json:"card_id"`
		Location string `json:"location"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	_, err := h.S.DB.Exec("UPDATE heat_cards SET location = ? WHERE id = ?", req.Location, req.CardID)
	if err != nil {
		internalError(c, err)
		return
	}
	h.auditEvent(c, "heat_card.move", "heat_card", strconv.Itoa(req.CardID), actorLabel(audit.ActorFromContext(c))+" moved heat card #"+strconv.Itoa(req.CardID)+" to "+req.Location, map[string]any{"card_id": req.CardID, "location": req.Location})
	c.Status(http.StatusOK)
}

func (h *Handler) DeleteHeatCard(c *gin.Context) {
	idStr := c.Query("id")
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Invalid card ID"})
		return
	}
	var racerID int
	h.S.DB.QueryRow("SELECT racer_id FROM heat_cards WHERE id = ?", id).Scan(&racerID)
	h.S.DB.Exec("DELETE FROM heat_cards WHERE id = ?", id)
	h.auditEvent(c, "heat_card.delete", "heat_card", strconv.Itoa(id), actorLabel(audit.ActorFromContext(c))+" deleted heat card #"+strconv.Itoa(id), map[string]any{"card_id": id, "racer_id": racerID})
	app.TrySend(h.S, h.S.GameMechanicsBroadcast, models.GameMechanicsUpdate{Type: "heat_cards", RacerID: racerID, Action: "removed"})
	c.Status(http.StatusOK)
}

func (h *Handler) ClearHeatCards(c *gin.Context) {
	racerIDStr := c.Query("racer_id")
	racerID, _ := strconv.Atoi(racerIDStr)
	if racerID > 0 {
		h.S.DB.Exec("DELETE FROM heat_cards WHERE racer_id = ?", racerID)
	} else {
		h.S.DB.Exec("DELETE FROM heat_cards")
	}
	h.auditEvent(c, "heat_card.clear", "heat_card", racerIDStr, actorLabel(audit.ActorFromContext(c))+" cleared heat cards", map[string]any{"racer_id": racerID})
	c.Status(http.StatusOK)
}

// Gear Shifts

func (h *Handler) GetGearShifts(c *gin.Context) {
	racerIDStr := c.Query("racer_id")
	raceIDStr := c.Query("race_id")
	racerID, _ := strconv.Atoi(racerIDStr)
	raceID, _ := strconv.Atoi(raceIDStr)

	query := "SELECT id, racer_id, race_id, lap, gear, stress FROM gear_shifts WHERE 1=1"
	var args []any
	if racerID > 0 {
		query += " AND racer_id = ?"
		args = append(args, racerID)
	}
	if raceID > 0 {
		query += " AND race_id = ?"
		args = append(args, raceID)
	}
	query += " ORDER BY racer_id, lap"

	rows, err := h.S.DB.Query(query, args...)
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

	shifts := make([]models.GearShift, 0)
	for rows.Next() {
		var gs models.GearShift
		if err := rows.Scan(&gs.ID, &gs.RacerID, &gs.RaceID, &gs.Lap, &gs.Gear, &gs.Stress); err != nil {
			continue
		}
		shifts = append(shifts, gs)
	}
	c.JSON(http.StatusOK, shifts)
}

func (h *Handler) AddGearShift(c *gin.Context) {
	var gs models.GearShift
	if err := c.ShouldBindJSON(&gs); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	_, err := h.S.DB.Exec("INSERT INTO gear_shifts (racer_id, race_id, lap, gear, stress) VALUES (?, ?, ?, ?, ?)",
		gs.RacerID, gs.RaceID, gs.Lap, gs.Gear, gs.Stress)
	if err != nil {
		internalError(c, err)
		return
	}
	app.TrySend(h.S, h.S.GameMechanicsBroadcast, models.GameMechanicsUpdate{
		Type: "gear_shifts", RacerID: gs.RacerID, Action: "shifted",
		Data: func() json.RawMessage {
			d, _ := json.Marshal(map[string]int{"lap": gs.Lap, "gear": gs.Gear, "stress": gs.Stress})
			return d
		}(),
	})
	h.auditEvent(c, "gear_shift.add", "racer", strconv.Itoa(gs.RacerID), actorLabel(audit.ActorFromContext(c))+" recorded gear "+strconv.Itoa(gs.Gear)+" on lap "+strconv.Itoa(gs.Lap)+" for racer #"+strconv.Itoa(gs.RacerID), map[string]any{"racer_id": gs.RacerID, "lap": gs.Lap, "gear": gs.Gear, "stress": gs.Stress})
	c.Status(http.StatusOK)
}

func (h *Handler) DeleteGearShift(c *gin.Context) {
	idStr := c.Query("id")
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Invalid shift ID"})
		return
	}
	h.S.DB.Exec("DELETE FROM gear_shifts WHERE id = ?", id)
	h.auditEvent(c, "gear_shift.delete", "gear_shift", strconv.Itoa(id), actorLabel(audit.ActorFromContext(c))+" deleted gear shift #"+strconv.Itoa(id), map[string]any{"gear_shift_id": id})
	c.Status(http.StatusOK)
}

// Upgrades

func (h *Handler) GetUpgradeCards(c *gin.Context) {
	rows, err := h.S.DB.Query("SELECT id, name, description, card_type, cost, effects, extension_id FROM upgrade_cards ORDER BY card_type, cost")
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

	upgrades := make([]models.UpgradeCard, 0)
	for rows.Next() {
		var u models.UpgradeCard
		if err := rows.Scan(&u.ID, &u.Name, &u.Description, &u.CardType, &u.Cost, &u.Effects, &u.ExtensionID); err != nil {
			continue
		}
		upgrades = append(upgrades, u)
	}
	c.JSON(http.StatusOK, upgrades)
}

func (h *Handler) SaveUpgradeCard(c *gin.Context) {
	var u models.UpgradeCard
	if err := c.ShouldBindJSON(&u); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	action := "upgrade_card.update"
	if u.ID == 0 {
		res, err := h.S.DB.Exec("INSERT INTO upgrade_cards (name, description, card_type, cost, effects, extension_id) VALUES (?, ?, ?, ?, ?, ?)",
			u.Name, u.Description, u.CardType, u.Cost, u.Effects, u.ExtensionID)
		if err != nil {
			internalError(c, err)
			return
		}
		if nid, _ := res.LastInsertId(); nid > 0 {
			u.ID = int(nid)
		}
		action = "upgrade_card.create"
	} else {
		_, err := h.S.DB.Exec("UPDATE upgrade_cards SET name=?, description=?, card_type=?, cost=?, effects=?, extension_id=? WHERE id=?",
			u.Name, u.Description, u.CardType, u.Cost, u.Effects, u.ExtensionID, u.ID)
		if err != nil {
			internalError(c, err)
			return
		}
	}
	h.auditEvent(c, action, "upgrade_card", strconv.Itoa(u.ID), actorLabel(audit.ActorFromContext(c))+" saved upgrade card #"+strconv.Itoa(u.ID)+" ("+u.Name+")", map[string]any{"name": u.Name, "card_type": u.CardType, "cost": u.Cost, "extension_id": u.ExtensionID})
	c.Status(http.StatusOK)
}

func (h *Handler) DeleteUpgradeCard(c *gin.Context) {
	idStr := c.Query("id")
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Invalid upgrade ID"})
		return
	}
	h.S.DB.Exec("DELETE FROM upgrade_cards WHERE id = ?", id)
	h.S.DB.Exec("DELETE FROM player_upgrades WHERE upgrade_id = ?", id)
	h.auditEvent(c, "upgrade_card.delete", "upgrade_card", strconv.Itoa(id), actorLabel(audit.ActorFromContext(c))+" deleted upgrade card #"+strconv.Itoa(id), map[string]any{"upgrade_id": id})
	c.Status(http.StatusOK)
}

// Player Upgrades

func (h *Handler) GetPlayerUpgrades(c *gin.Context) {
	racerIDStr := c.Query("racer_id")
	seasonIDStr := c.Query("season_id")
	racerID, _ := strconv.Atoi(racerIDStr)
	seasonID, _ := strconv.Atoi(seasonIDStr)

	query := `SELECT pu.id, pu.racer_id, pu.upgrade_id, pu.season_id, pu.equipped, pu.round_bought,
		uc.id, uc.name, uc.description, uc.card_type, uc.cost, uc.effects
		FROM player_upgrades pu
		JOIN upgrade_cards uc ON pu.upgrade_id = uc.id WHERE 1=1`
	var args []any
	if racerID > 0 {
		query += " AND pu.racer_id = ?"
		args = append(args, racerID)
	}
	if seasonID > 0 {
		query += " AND pu.season_id = ?"
		args = append(args, seasonID)
	}
	query += " ORDER BY pu.racer_id, pu.round_bought"

	rows, err := h.S.DB.Query(query, args...)
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

	playerUpgrades := make([]models.PlayerUpgrade, 0)
	for rows.Next() {
		var pu models.PlayerUpgrade
		var uc models.UpgradeCard
		if err := rows.Scan(&pu.ID, &pu.RacerID, &pu.UpgradeID, &pu.SeasonID, &pu.Equipped, &pu.RoundBought,
			&uc.ID, &uc.Name, &uc.Description, &uc.CardType, &uc.Cost, &uc.Effects); err != nil {
			continue
		}
		pu.Upgrade = &uc
		playerUpgrades = append(playerUpgrades, pu)
	}
	c.JSON(http.StatusOK, playerUpgrades)
}

func (h *Handler) BuyUpgrade(c *gin.Context) {
	var req struct {
		RacerID   int `json:"racer_id"`
		UpgradeID int `json:"upgrade_id"`
		SeasonID  int `json:"season_id"`
		Round     int `json:"round"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	_, err := h.S.DB.Exec("INSERT INTO player_upgrades (racer_id, upgrade_id, season_id, equipped, round_bought) VALUES (?, ?, ?, 1, ?)",
		req.RacerID, req.UpgradeID, req.SeasonID, req.Round)
	if err != nil {
		internalError(c, err)
		return
	}
	h.auditEvent(c, "upgrade.buy", "racer", strconv.Itoa(req.RacerID), actorLabel(audit.ActorFromContext(c))+" bought upgrade #"+strconv.Itoa(req.UpgradeID)+" for racer #"+strconv.Itoa(req.RacerID), map[string]any{"racer_id": req.RacerID, "upgrade_id": req.UpgradeID, "season_id": req.SeasonID, "round": req.Round})
	app.TrySend(h.S, h.S.GameMechanicsBroadcast, models.GameMechanicsUpdate{
		Type: "upgrades", RacerID: req.RacerID, Action: "bought",
		Data: func() json.RawMessage {
			d, _ := json.Marshal(map[string]int{"upgrade_id": req.UpgradeID, "round": req.Round})
			return d
		}(),
	})
	c.Status(http.StatusOK)
}

func (h *Handler) ToggleUpgrade(c *gin.Context) {
	var req struct {
		ID       int  `json:"id"`
		Equipped bool `json:"equipped"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	equipped := 0
	if req.Equipped {
		equipped = 1
	}
	_, err := h.S.DB.Exec("UPDATE player_upgrades SET equipped = ? WHERE id = ?", equipped, req.ID)
	if err != nil {
		internalError(c, err)
		return
	}
	h.auditEvent(c, "upgrade.toggle", "player_upgrade", strconv.Itoa(req.ID), actorLabel(audit.ActorFromContext(c))+" set player upgrade #"+strconv.Itoa(req.ID)+" equipped="+strconv.FormatBool(req.Equipped), map[string]any{"player_upgrade_id": req.ID, "equipped": req.Equipped})
	c.Status(http.StatusOK)
}

func (h *Handler) DeletePlayerUpgrade(c *gin.Context) {
	idStr := c.Query("id")
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Invalid upgrade ID"})
		return
	}
	h.S.DB.Exec("DELETE FROM player_upgrades WHERE id = ?", id)
	h.auditEvent(c, "player_upgrade.delete", "player_upgrade", strconv.Itoa(id), actorLabel(audit.ActorFromContext(c))+" deleted player upgrade #"+strconv.Itoa(id), map[string]any{"player_upgrade_id": id})
	c.Status(http.StatusOK)
}

// Legend Abilities

func (h *Handler) GetLegendAbilities(c *gin.Context) {
	// The assignment catalog is restricted to content the group owns.
	rows, err := h.S.DB.Query(`SELECT id, name, description, ability_type, racer_name, extension_id FROM legend_abilities
		WHERE extension_id = 0 OR extension_id IN (SELECT extension_id FROM owned_extensions)`)
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

	abilities := make([]models.LegendAbility, 0)
	for rows.Next() {
		var la models.LegendAbility
		if err := rows.Scan(&la.ID, &la.Name, &la.Description, &la.AbilityType, &la.RacerName, &la.ExtensionID); err != nil {
			continue
		}
		abilities = append(abilities, la)
	}
	c.JSON(http.StatusOK, abilities)
}

func (h *Handler) GetRacerLegendAbilities(c *gin.Context) {
	racerIDStr := c.Query("racer_id")
	racerID, _ := strconv.Atoi(racerIDStr)

	query := `SELECT rla.id, rla.racer_id, rla.ability_id, rla.active,
		la.id, la.name, la.description, la.ability_type, la.racer_name
		FROM racer_legend_abilities rla
		JOIN legend_abilities la ON rla.ability_id = la.id`
	var args []any
	if racerID > 0 {
		query += " WHERE rla.racer_id = ?"
		args = append(args, racerID)
	}

	rows, err := h.S.DB.Query(query, args...)
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

	result := make([]models.RacerLegendAbility, 0)
	for rows.Next() {
		var rla models.RacerLegendAbility
		var la models.LegendAbility
		if err := rows.Scan(&rla.ID, &rla.RacerID, &rla.AbilityID, &rla.Active,
			&la.ID, &la.Name, &la.Description, &la.AbilityType, &la.RacerName); err != nil {
			continue
		}
		rla.Ability = &la
		result = append(result, rla)
	}
	c.JSON(http.StatusOK, result)
}

func (h *Handler) AssignLegendAbility(c *gin.Context) {
	var req struct {
		RacerID   int `json:"racer_id"`
		AbilityID int `json:"ability_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	_, err := h.S.DB.Exec("INSERT OR IGNORE INTO racer_legend_abilities (racer_id, ability_id, active) VALUES (?, ?, 1)",
		req.RacerID, req.AbilityID)
	if err != nil {
		internalError(c, err)
		return
	}
	h.auditEvent(c, "legend_ability.assign", "racer", strconv.Itoa(req.RacerID), actorLabel(audit.ActorFromContext(c))+" assigned legend ability #"+strconv.Itoa(req.AbilityID)+" to racer #"+strconv.Itoa(req.RacerID), map[string]any{"racer_id": req.RacerID, "ability_id": req.AbilityID})
	c.Status(http.StatusOK)
}

func (h *Handler) ToggleLegendAbility(c *gin.Context) {
	var req struct {
		ID     int  `json:"id"`
		Active bool `json:"active"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	active := 0
	if req.Active {
		active = 1
	}
	_, err := h.S.DB.Exec("UPDATE racer_legend_abilities SET active = ? WHERE id = ?", active, req.ID)
	if err != nil {
		internalError(c, err)
		return
	}
	h.auditEvent(c, "legend_ability.toggle", "racer_legend_ability", strconv.Itoa(req.ID), actorLabel(audit.ActorFromContext(c))+" set legend ability #"+strconv.Itoa(req.ID)+" active="+strconv.FormatBool(req.Active), map[string]any{"racer_legend_ability_id": req.ID, "active": req.Active})
	c.Status(http.StatusOK)
}

// Deck Builder

func (h *Handler) GetAvailableUpgradesForRacer(c *gin.Context) {
	racerIDStr := c.Query("racer_id")
	racerID, _ := strconv.Atoi(racerIDStr)

	rows, err := h.S.DB.Query(`SELECT uc.id, uc.name, uc.description, uc.card_type, uc.cost, uc.effects
		FROM upgrade_cards uc WHERE uc.card_type = 'upgrade'
		AND (uc.extension_id = 0 OR uc.extension_id IN (SELECT extension_id FROM owned_extensions))
		AND uc.id NOT IN (
			SELECT upgrade_id FROM player_upgrades WHERE racer_id = ?
		) ORDER BY uc.cost`, racerID)
	if err != nil {
		internalError(c, err)
		return
	}
	defer rows.Close()

	upgrades := make([]models.UpgradeCard, 0)
	for rows.Next() {
		var u models.UpgradeCard
		if err := rows.Scan(&u.ID, &u.Name, &u.Description, &u.CardType, &u.Cost, &u.Effects); err != nil {
			continue
		}
		upgrades = append(upgrades, u)
	}
	c.JSON(http.StatusOK, upgrades)
}

// Bulk heat card operations for race start
func (h *Handler) InitializeHeatDecks(c *gin.Context) {
	var req struct {
		RaceID   int   `json:"race_id"`
		RacerIDs []int `json:"racer_ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	for _, racerID := range req.RacerIDs {
		// Each racer starts with 7 heat cards in their deck
		for range 7 {
			h.S.DB.Exec("INSERT INTO heat_cards (racer_id, location, card_type, lap_added) VALUES (?, 'deck', 'heat', 0)",
				racerID)
		}
		// Deal 3 to hand
		h.S.DB.Exec(`UPDATE heat_cards SET location = 'hand' WHERE racer_id = ? AND location = 'deck' LIMIT 3`, racerID)
	}
	h.auditEvent(c, "heat_deck.initialize", "race", strconv.Itoa(req.RaceID), actorLabel(audit.ActorFromContext(c))+" initialized heat decks for "+strconv.Itoa(len(req.RacerIDs))+" racers", map[string]any{"race_id": req.RaceID, "racer_ids": req.RacerIDs})
	c.JSON(http.StatusOK, gin.H{"message": "Decks initialized"})
}
