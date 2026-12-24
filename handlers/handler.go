package handlers

import (
	"sync"
	"time"

	"golang.org/x/time/rate"

	"heat/app"
)

type Handler struct {
	S *app.Server

	// Device pairing rate limits live per handler/server instance. Start and
	// poll use token buckets per client IP; approve failures use a windowed
	// counter per signed-in user and IP.
	deviceLimitMu      sync.Mutex
	deviceStartLimits  map[string]*deviceStartLimiters
	devicePollLimits   map[string]*rate.Limiter
	deviceApproveFails map[string]*deviceFailWindow
}

type deviceStartLimiters struct {
	hour  *rate.Limiter
	burst *rate.Limiter
}

type deviceFailWindow struct {
	count int
	reset time.Time
}

func New(s *app.Server) *Handler {
	return &Handler{
		S:                  s,
		deviceStartLimits:  make(map[string]*deviceStartLimiters),
		devicePollLimits:   make(map[string]*rate.Limiter),
		deviceApproveFails: make(map[string]*deviceFailWindow),
	}
}
