package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestHistoryPageRenders(t *testing.T) {
	r := gin.New()
	r.GET("/history.html", func(c *gin.Context) {
		serveTemplate(c, "history.html", testServer)
	})

	req, _ := http.NewRequest("GET", "/history.html", nil)
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rr.Code, rr.Body.String())
	}

	body := rr.Body.String()
	for _, marker := range []string{
		"HEAT: Race History",
		`id="filter-season"`,
		`id="filter-track"`,
		`id="filter-search"`,
		`id="history-body"`,
		"/api/races/export.ics",
		`/static/js/history.js`,
	} {
		if !strings.Contains(body, marker) {
			t.Errorf("expected history page to contain %q", marker)
		}
	}
}
