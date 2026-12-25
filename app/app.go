package app

import (
	"database/sql"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/time/rate"

	"heat/ent"
	"heat/models"
	"heat/pkg/logger"
	"heat/racing"
)

type SessionInfo struct {
	Expiry int64
	IP     string
	// AdminUserID is the admin_users row that owns this session. Zero means
	// the session predates account-scoped tracking; such a session cannot be
	// used to close an account because the server cannot prove whom it is.
	AdminUserID int
}

// OIDCPendingLogin holds the result of a completed OIDC login that was started
// from a native app. The app polls for the session using the device code it
// supplied to /api/auth/oidc/login.
type OIDCPendingLogin struct {
	Expiry    int64
	SessionID string
	Error     string
}

// RacerSessionCookie is the cookie name carrying a verified racer's website
// session. It is intentionally distinct from the admin "session" cookie.
const RacerSessionCookie = "racer_session"

// RacerSession is a website session for a verified racer. It is kept in a store
// separate from admin sessions so that a racer session can never satisfy admin
// authentication.
type RacerSession struct {
	RacerID int
	Expiry  int64
	IP      string
}

// OIDCConfig holds Authelia OIDC relying-party settings (see
// openspec/changes/add-authelia-oidc). Secrets come from
// OIDC_CLIENT_SECRET_FILE or OIDC_CLIENT_SECRET env, never git.
type OIDCConfig struct {
	Enabled      bool
	IssuerURL    string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       []string
	LogoutURL    string
}

// LoadOIDCConfig reads OIDC_* env vars. Secret file takes precedence.
func LoadOIDCConfig() OIDCConfig {
	scopes := []string{"openid", "email", "profile", "groups"}
	if s := os.Getenv("OIDC_SCOPES"); s != "" {
		scopes = strings.Split(s, " ")
	}
	secret := os.Getenv("OIDC_CLIENT_SECRET")
	if f := os.Getenv("OIDC_CLIENT_SECRET_FILE"); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			secret = strings.TrimSpace(string(b))
		}
	}
	return OIDCConfig{
		Enabled:      os.Getenv("OIDC_ENABLED") == "true",
		IssuerURL:    strings.TrimSuffix(os.Getenv("OIDC_ISSUER_URL"), "/"),
		ClientID:     os.Getenv("OIDC_CLIENT_ID"),
		ClientSecret: secret,
		RedirectURL:  os.Getenv("OIDC_REDIRECT_URL"),
		Scopes:       scopes,
		LogoutURL:    os.Getenv("OIDC_LOGOUT_URL"),
	}
}

type Server struct {
	DB              *sql.DB
	Ent             *ent.Client
	SessionStore    map[string]SessionInfo
	SessionStoreMu  sync.RWMutex
	SessionTTL      time.Duration
	OIDCPending     map[string]OIDCPendingLogin
	OIDCPendingMu   sync.Mutex
	RacerSessions   map[string]RacerSession
	RacerSessionsMu sync.RWMutex
	Broadcast       chan []models.Racer

	FlagBroadcast          chan models.FlagCommand
	WLEDBroadcast          chan models.FlagCommand
	WLEDArmed              atomic.Bool
	GameMechanicsBroadcast chan models.GameMechanicsUpdate
	WeatherBroadcast       chan models.WeatherCondition
	LapReplayBroadcast     chan models.LapReplayFrame
	SoundBroadcast         chan models.SoundCommand
	RaceRadioBroadcast     chan models.RaceRadioMessage
	CommentaryBroadcast    chan models.Commentary
	RaceStateBroadcast     chan models.RaceState
	StandingsBroadcast     chan []models.Standing
	TelegramBroadcast      chan models.TelegramEvent

	BasePath       string
	DBPath         string
	MediaPath      string
	CurrentVersion string

	LoginLimiter         *rate.Limiter
	SecureCookies        bool
	OIDC                 OIDCConfig
	Legal                LegalConfig
	Upgrader             websocket.Upgrader
	LoginLimiters        map[string]*rate.Limiter
	LoginLimitersMu      sync.Mutex
	BroadcastRacers      func()
	BroadcastSelfService func(action models.SelfServiceAction)

	Log        *logger.Logger
	StatsCache *racing.Cache
}

func NewServer() *Server {
	return &Server{
		SessionStore:           make(map[string]SessionInfo),
		SessionTTL:             LoadSessionTTL(),
		OIDCPending:            make(map[string]OIDCPendingLogin),
		RacerSessions:          make(map[string]RacerSession),
		Broadcast:              make(chan []models.Racer, wsChannelBuffer),
		FlagBroadcast:          make(chan models.FlagCommand, wsChannelBuffer),
		WLEDBroadcast:          make(chan models.FlagCommand, wsChannelBuffer),
		GameMechanicsBroadcast: make(chan models.GameMechanicsUpdate, wsChannelBuffer),
		WeatherBroadcast:       make(chan models.WeatherCondition, wsChannelBuffer),
		LapReplayBroadcast:     make(chan models.LapReplayFrame, wsChannelBuffer),
		SoundBroadcast:         make(chan models.SoundCommand, wsChannelBuffer),
		RaceRadioBroadcast:     make(chan models.RaceRadioMessage, wsChannelBuffer),
		CommentaryBroadcast:    make(chan models.Commentary, wsChannelBuffer),
		RaceStateBroadcast:     make(chan models.RaceState, wsChannelBuffer),
		StandingsBroadcast:     make(chan []models.Standing, wsChannelBuffer),
		TelegramBroadcast:      make(chan models.TelegramEvent, wsChannelBuffer),
		LoginLimiter:           rate.NewLimiter(rate.Limit(5), 10),
		LoginLimiters:          make(map[string]*rate.Limiter),
		CurrentVersion:         "1.86.0",
		BasePath:               "/app",
		DBPath:                 "/db/heat.db",
		MediaPath:              "/app/media",
		SecureCookies:          os.Getenv("DOCKER") == "true",
		OIDC:                   LoadOIDCConfig(),
		Legal:                  LoadLegalConfig(),
		Upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool {
				origin := r.Header.Get("Origin")
				if origin == "" {
					return true
				}
				u, err := url.Parse(origin)
				if err != nil {
					return false
				}
				return u.Host == r.Host
			},
		},
	}
}
