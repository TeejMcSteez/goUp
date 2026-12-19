package server

import (
	"database/sql"
	"embed"
	"goUp/config"
	_ "goUp/docs"
	scheduler "goUp/workers"
	"io/fs"
	"log/slog"
	"net/http"

	httpSwagger "github.com/swaggo/http-swagger"
)

type Server struct {
	db       *sql.DB
	cfgStore *config.ConfigStore
	scd      *scheduler.Scheduler
	serveUi  bool
	handler  *GoupHandler
	hub      *Hub
	// shareAddr, when set, serves only the read-only share link routes on
	// a second address (see publicHandler).
	shareAddr string
	// oidc, when set, puts every admin route behind sign-in with an
	// OpenID Connect provider (see auth.go). Share links stay open.
	oidc *config.OIDCConfig
}

type GoupHandler struct {
	Cors   bool
	Origin *string
	next   http.Handler
}

func (g *GoupHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	getOrigin := func(handler *GoupHandler) string {
		if handler.Origin == nil {
			return "*"
		}
		return *handler.Origin
	}(g)
	if g.Cors {
		w.Header().Add("Access-Control-Allow-Origin", getOrigin)
	}
	g.next.ServeHTTP(w, r)
}

//go:embed all:static
var content embed.FS

// Returns a new server instance
func NewServer(db *sql.DB, scd *scheduler.Scheduler, serveUi bool, handler GoupHandler, hub *Hub, cfgStore *config.ConfigStore) *Server {
	return &Server{db: db, scd: scd, serveUi: serveUi, handler: &handler, hub: hub, cfgStore: cfgStore}
}

// WithShareAddr also serves read-only share links on addr, a listener that
// has no admin UI or config routes.
func (s *Server) WithShareAddr(addr string) *Server {
	s.shareAddr = addr
	return s
}

// WithOIDC turns on admin sign-in through an OIDC provider. nil leaves it off.
func (s *Server) WithOIDC(cfg *config.OIDCConfig) *Server {
	s.oidc = cfg
	return s
}

// Starts server with all handler functions
//
// Returns an error if a problem with the server occurs
func (s *Server) Start() error {
	if s.serveUi {
		staticFS, err := fs.Sub(content, "static")
		if err != nil {
			return err
		}
		http.Handle("/", http.FileServer(http.FS(staticFS)))
	} else {
		http.HandleFunc("/", s.HandleNoUi)
	}

	handlers := map[string]func(w http.ResponseWriter, req *http.Request){
		"/health":                    s.Health,
		"/api":                       s.Api,
		"/api/fire":                  s.ManualFire,
		"/api/schedule":              s.ScheduleApi,
		"/api/status":                s.StatusApi,
		"/api/uptime":                s.UptimeAPI,
		"/api/rt":                    s.GetResponseTimes,
		"/api/tls":                   s.GetTls,
		"/api/errors":                s.GetErrorData,
		"/api/db/size":               s.GetDatabaseSize,
		"/api/db/persist":            s.GetDatabasePersistence,
		"/api/db/clear":              s.ClearDatabase,
		"/api/db/backup":             s.GetDbBackup,
		"/api/config":                s.ReadConfigData,
		"/api/config/service":        s.ConfigServiceApi,
		"/api/config/service/active": s.ConfigActiveApi,
		"/api/config/mqtt":           s.ConfigMQTTApi,
		"/api/config/webhook":        s.ConfigWebhookApi,
		"/api/config/smtp":           s.ConfigSMTPApi,
		"/api/config/gotify":         s.ConfigGotifyApi,
		"/api/config/slack":          s.ConfigSlackApi,
		"/api/config/telegram":       s.ConfigTelegramApi,
		"/api/config/ha":             s.ConfigHAApi,
		"/api/config/discord":        s.ConfigDiscordApi,
		"/api/config/backoff":        s.ConfigBackoffApi,
		"/api/config/size":           s.ConfigDatabaseApi,
		"/api/config/share":          s.ConfigShareApi,
		"/share/":                    s.ShareRoute,
		"/swagger/":                  httpSwagger.WrapHandler,
		"/ws":                        s.handleWs,
	}

	for url, handler := range handlers {
		http.HandleFunc(url, handler)
	}

	s.handler.next = http.DefaultServeMux
	auth, err := newOIDCAuth(s.oidc)
	if err != nil {
		return err
	}
	if auth != nil {
		s.handler.next = auth.wrap(http.DefaultServeMux)
		slog.Info("Admin sign-in through OIDC enabled", "issuer", s.oidc.Issuer)
	} else {
		slog.Warn("Admin sign-in disabled: anyone who can reach this port can change config (add an oidc block to the config to require sign-in)")
	}

	if s.shareAddr != "" {
		public, err := s.publicHandler()
		if err != nil {
			return err
		}
		go func() {
			slog.Info("Serving read-only share links", "address", s.shareAddr)
			if err := http.ListenAndServe(s.shareAddr, public); err != nil {
				slog.Error("share link listener stopped", "error", err)
			}
		}()
	}
	slog.Info("Starting server", "address", "http://localhost:8101/")
	if err := http.ListenAndServe(":8101", s.handler); err != nil {
		return err
	}

	return nil
}
