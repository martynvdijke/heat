package handlers

import (
	"context"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"heat/audit"
	"heat/ent"
	"heat/ent/quote"
	"heat/models"
)

// @Summary Get all quotes
// @Description Get the list of all quotes
// @Tags Quotes
// @Produce json
// @Success 200 {array} models.Quote
// @Router /api/quotes [get]
func (h *Handler) GetQuotes(c *gin.Context) {
	entQuotes, err := h.S.Ent.Quote.Query().Order(ent.Asc(quote.FieldID)).All(context.Background())
	if err != nil {
		internalError(c, err)
		return
	}

	quotes := make([]models.Quote, len(entQuotes))
	for i, q := range entQuotes {
		quotes[i] = models.Quote{ID: q.ID, Text: q.Text, Author: q.Author, CreatedAt: q.CreatedAt}
	}
	c.JSON(http.StatusOK, quotes)
}

// @Summary Get a random quote
// @Description Get a random racing quote
// @Tags Quotes
// @Produce json
// @Success 200 {object} models.Quote
// @Router /api/quote/random [get]
func (h *Handler) GetRandomQuote(c *gin.Context) {
	var q models.Quote
	err := h.S.DB.QueryRow("SELECT id, text, author, created_at FROM quotes ORDER BY RANDOM() LIMIT 1").
		Scan(&q.ID, &q.Text, &q.Author, &q.CreatedAt)
	if err != nil {
		q = models.Quote{Text: "The engines roar as these legends battle for glory!", Author: "Commentator"}
	}
	c.JSON(http.StatusOK, q)
}

// @Summary Create a quote
// @Description Create a new quote
// @Tags Quotes
// @Accept json
// @Produce json
// @Param quote body models.Quote true "Quote data"
// @Success 201 {object} models.Quote
// @Failure 400 {object} map[string]string
// @Security cookieAuth
// @Router /api/quotes [post]
func (h *Handler) HandleQuotes(c *gin.Context) {
	switch c.Request.Method {
	case "GET":
		h.GetQuotes(c)
	case "POST":
		var q models.Quote
		if err := c.ShouldBindJSON(&q); err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if q.Text == "" {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Quote text is required"})
			return
		}
		if q.Author == "" {
			q.Author = "Commentator"
		}
		created, err := h.S.Ent.Quote.Create().SetText(q.Text).SetAuthor(q.Author).Save(context.Background())
		if err != nil {
			internalError(c, err)
			return
		}
		q.ID = created.ID
		actor := audit.ActorFromContext(c)
		audit.Log(c, h.S.DB, audit.Event{
			Action:     "quote.create",
			EntityType: "quote",
			EntityID:   strconv.Itoa(q.ID),
			Summary:    actorLabel(actor) + " created quote #" + strconv.Itoa(q.ID) + " by " + q.Author,
			Metadata:   map[string]any{"author": q.Author, "text": q.Text},
		})
		c.JSON(http.StatusCreated, q)
	case "PUT":
		var q models.Quote
		if err := c.ShouldBindJSON(&q); err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if q.ID == 0 {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Quote ID is required"})
			return
		}
		_, err := h.S.Ent.Quote.UpdateOneID(q.ID).SetText(q.Text).SetAuthor(q.Author).Save(context.Background())
		if err != nil {
			internalError(c, err)
			return
		}
		actor := audit.ActorFromContext(c)
		audit.Log(c, h.S.DB, audit.Event{
			Action:     "quote.update",
			EntityType: "quote",
			EntityID:   strconv.Itoa(q.ID),
			Summary:    actorLabel(actor) + " updated quote #" + strconv.Itoa(q.ID),
			Metadata:   map[string]any{"author": q.Author, "text": q.Text},
		})
		c.JSON(http.StatusOK, q)
	case "DELETE":
		idStr := c.Query("id")
		if idStr == "" {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Quote ID is required"})
			return
		}
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Invalid quote ID"})
			return
		}
		_, err = h.S.Ent.Quote.Delete().Where(quote.ID(id)).Exec(context.Background())
		if err != nil {
			internalError(c, err)
			return
		}
		actor := audit.ActorFromContext(c)
		audit.Log(c, h.S.DB, audit.Event{
			Action:     "quote.delete",
			EntityType: "quote",
			EntityID:   strconv.Itoa(id),
			Summary:    actorLabel(actor) + " deleted quote #" + strconv.Itoa(id),
		})
		c.Status(http.StatusOK)
	}
}
