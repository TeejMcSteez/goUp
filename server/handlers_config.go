package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"goUp/config"
	"log/slog"
	"net/http"
)

var errServiceURLExists = errors.New("URL for this service is already in the configuration")

// edit runs a conf.go mutator against a private clone inside store.Update.
// The mutators edit c in place; their returned *Config is the same pointer.
// store.Update re-derives triggers on the clone before publishing.
func (s *Server) edit(fn func(c *config.Config) (*config.Config, error)) error {
	return s.cfgStore.Update(func(c *config.Config) error {
		_, err := fn(c)
		return err
	})
}

func writeOK(w http.ResponseWriter) {
	if _, err := fmt.Fprint(w, `{ "ok": true }`); err != nil {
		slog.Error("failed to write response", "error", err)
	}
}

// ServiceUpdatePayload is the request body for PUT /api/config/service.
type ServiceUpdatePayload struct {
	OldName string         `json:"old_name"`
	Service config.Service `json:"service"`
}

// Used as the response for GET request
type DatabaseSizePayload struct {
	Size string `json:"db_max_size"`
}

// BackoffPayload is the request/response body for GET/POST /api/config/backoff.
type BackoffPayload struct {
	Backoff_Period string `json:"backoff_period"`
}

// @Summary Get full configuration
// @Tags config
// @Produce json
// @Success 200 {object} config.ConfigData
// @Failure 500 {string} string "internal server error"
// @Router /api/config [get]
func (s *Server) ReadConfigData(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	c := s.cfgStore.Get()
	sData := config.ReadConfigServices(c)
	mData := config.ReadConfigMQTT(c)
	wData := config.ReadConfigWebhook(c)
	eData := config.ReadConfigSMTP(c)
	gData := config.ReadConfigGotify(c)
	slData := config.ReadConfigSlack(c)
	tgData := config.ReadConfigTelegram(c)
	haData := config.ReadConfigHA(c)
	dData := config.ReadConfigDiscord(c)
	backoffData := config.ReadConfigBackoff(c)

	data := config.ConfigData{Services: sData, MQTT: mData, Webhook: wData, SMTP: eData, Gotify: gData, Slack: slData, Telegram: tgData, HA: haData, Discord: dData, Backoff_Period: backoffData}

	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("Error encoding configuration data to json", "error", err)
		http.Error(w, "Server Error: Failed to parse config data", 500)
		return
	}
}

// @Summary Get the configured database max size
// @Tags config
// @Produce json
// @Success 200 {object} DatabaseSizePayload
// @Failure 500 {string} string "internal server error"
// @Router /api/config/size [get]
func (s *Server) configDatabaseGet(w http.ResponseWriter, _ *http.Request) {
	c := s.cfgStore.Get()
	size, err := config.ReadDatabaseSize(c)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := json.NewEncoder(w).Encode(DatabaseSizePayload{Size: size}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// @Summary Update the database max size
// @Tags config
// @Accept json
// @Produce json
// @Param db_max_size body DatabaseSizePayload true "Size string (e.g. 1kb, 2mb, 3gb)"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/size [post]
func (s *Server) configDatabasePost(w http.ResponseWriter, req *http.Request) {
	var data DatabaseSizePayload
	if err := json.NewDecoder(req.Body).Decode(&data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := s.edit(func(c *config.Config) (*config.Config, error) {
		return config.UpdateDatabaseSize(c, data.Size)
	}); err != nil {
		slog.Error("Error updating database size", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

func (s *Server) ConfigDatabaseApi(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "GET":
		s.configDatabaseGet(w, req)
	case "POST":
		s.configDatabasePost(w, req)
	default:
		http.Error(w, "Bad method", http.StatusBadRequest)
	}
}

// @Summary Add a monitored service
// @Tags config
// @Accept json
// @Produce json
// @Param service body config.Service true "Service definition"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 409 {string} string "conflict"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/service [post]
func (s *Server) configServicePost(w http.ResponseWriter, req *http.Request) {
	var service config.Service
	if err := json.NewDecoder(req.Body).Decode(&service); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// URL check runs inside Update so two concurrent POSTs can't both pass it
	err := s.edit(func(c *config.Config) (*config.Config, error) {
		if config.ServiceURLExists(c, service.URL) {
			return nil, errServiceURLExists
		}
		return config.AddConfigService(c, service)
	})
	if errors.Is(err, errServiceURLExists) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		slog.Error("Error adding config service", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

// @Summary Update a monitored service
// @Tags config
// @Accept json
// @Produce json
// @Param payload body ServiceUpdatePayload true "Old name + new service definition"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/service [put]
func (s *Server) configServicePut(w http.ResponseWriter, req *http.Request) {
	var payload ServiceUpdatePayload
	if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.edit(func(c *config.Config) (*config.Config, error) {
		return config.UpdateConfigService(c, payload.OldName, payload.Service)
	}); err != nil {
		slog.Error("Error updating config service", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// database rename is handled by the DbSyncServices store subscriber
	writeOK(w)
}

// @Summary Delete a monitored service
// @Tags config
// @Accept json
// @Produce json
// @Param service body config.Service true "Service definition"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/service [delete]
func (s *Server) configServiceDelete(w http.ResponseWriter, req *http.Request) {
	var service config.Service
	if err := json.NewDecoder(req.Body).Decode(&service); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.edit(func(c *config.Config) (*config.Config, error) {
		return config.DeleteConfigService(c, service)
	}); err != nil {
		slog.Error("Error deleting config service", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// row + TLS cleanup is handled by the DbSyncServices store subscriber
	writeOK(w)
}

func (s *Server) ConfigServiceApi(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "POST":
		s.configServicePost(w, req)
	case "PUT":
		s.configServicePut(w, req)
	case "DELETE":
		s.configServiceDelete(w, req)
	default:
		http.Error(w, "Invalid method", http.StatusBadRequest)
	}
}

// @Summary Set MQTT trigger configuration
// @Tags config
// @Accept json
// @Produce json
// @Param mqtt body config.MQTTTrigger true "MQTT config"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/mqtt [post]
func (s *Server) configMQTTPost(w http.ResponseWriter, req *http.Request) {
	var mqtt config.MQTTTrigger
	if err := json.NewDecoder(req.Body).Decode(&mqtt); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.edit(func(c *config.Config) (*config.Config, error) {
		return config.AddConfigMQTTTrigger(c, mqtt)
	}); err != nil {
		slog.Error("Error adding MQTT config", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

// @Summary Remove MQTT trigger configuration
// @Tags config
// @Produce json
// @Success 200 {object} map[string]bool
// @Failure 500 {string} string "internal server error"
// @Router /api/config/mqtt [delete]
func (s *Server) configMQTTDelete(w http.ResponseWriter, _ *http.Request) {
	if err := s.edit(config.DeleteConfigMQTT); err != nil {
		slog.Error("Error deleting MQTT config", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

func (s *Server) ConfigMQTTApi(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "POST":
		s.configMQTTPost(w, req)
	case "DELETE":
		s.configMQTTDelete(w, req)
	default:
		http.Error(w, "Invalid method", http.StatusBadRequest)
	}
}

// @Summary Set webhook trigger configuration
// @Tags config
// @Accept json
// @Produce json
// @Param webhook body config.WebhookTrigger true "Webhook config"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/webhook [post]
func (s *Server) configWebhookPost(w http.ResponseWriter, req *http.Request) {
	var webhook config.WebhookTrigger
	if err := json.NewDecoder(req.Body).Decode(&webhook); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.edit(func(c *config.Config) (*config.Config, error) {
		return config.AddConfigWebhookTrigger(c, webhook)
	}); err != nil {
		slog.Error("Error adding webhook config", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

// @Summary Remove webhook trigger configuration
// @Tags config
// @Produce json
// @Success 200 {object} map[string]bool
// @Failure 500 {string} string "internal server error"
// @Router /api/config/webhook [delete]
func (s *Server) configWebhookDelete(w http.ResponseWriter, _ *http.Request) {
	if err := s.edit(config.DeleteConfigWebhook); err != nil {
		slog.Error("Error deleting webhook config", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

func (s *Server) ConfigWebhookApi(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "POST":
		s.configWebhookPost(w, req)
	case "DELETE":
		s.configWebhookDelete(w, req)
	default:
		http.Error(w, "Invalid method", http.StatusBadRequest)
	}
}

// @Summary Set SMTP trigger configuration
// @Tags config
// @Accept json
// @Produce json
// @Param smtp body config.SMTPTrigger true "SMTP config"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/smtp [post]
func (s *Server) configSMTPPost(w http.ResponseWriter, req *http.Request) {
	var smtp config.SMTPTrigger
	if err := json.NewDecoder(req.Body).Decode(&smtp); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.edit(func(c *config.Config) (*config.Config, error) {
		return config.AddConfigSMTPTrigger(c, smtp)
	}); err != nil {
		slog.Error("Error adding SMTP trigger", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

// @Summary Remove SMTP trigger configuration
// @Tags config
// @Produce json
// @Success 200 {object} map[string]bool
// @Failure 500 {string} string "internal server error"
// @Router /api/config/smtp [delete]
func (s *Server) configSMTPDelete(w http.ResponseWriter, _ *http.Request) {
	if err := s.edit(config.DeleteConfigSMTPTrigger); err != nil {
		slog.Error("Error deleting SMTP trigger", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

func (s *Server) ConfigSMTPApi(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "POST":
		s.configSMTPPost(w, req)
	case "DELETE":
		s.configSMTPDelete(w, req)
	default:
		http.Error(w, "Invalid method", http.StatusBadRequest)
	}
}

// @Summary Set Gotify trigger configuration
// @Tags config
// @Accept json
// @Produce json
// @Param gotify body config.GotifyTrigger true "Gotify config"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/gotify [post]
func (s *Server) configGotifyPost(w http.ResponseWriter, req *http.Request) {
	var gotify config.GotifyTrigger
	if err := json.NewDecoder(req.Body).Decode(&gotify); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.edit(func(c *config.Config) (*config.Config, error) {
		return config.AddConfigGotifyTrigger(c, gotify)
	}); err != nil {
		slog.Error("Error adding Gotify trigger", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

// @Summary Remove Gotify trigger configuration
// @Tags config
// @Produce json
// @Success 200 {object} map[string]bool
// @Failure 500 {string} string "internal server error"
// @Router /api/config/gotify [delete]
func (s *Server) configGotifyDelete(w http.ResponseWriter, _ *http.Request) {
	if err := s.edit(config.DeleteConfigGotifyTrigger); err != nil {
		slog.Error("Error deleting Gotify trigger", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

func (s *Server) ConfigGotifyApi(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "POST":
		s.configGotifyPost(w, req)
	case "DELETE":
		s.configGotifyDelete(w, req)
	default:
		http.Error(w, "Invalid method", http.StatusBadRequest)
	}
}

// @Summary Set Slack trigger configuration
// @Tags config
// @Accept json
// @Produce json
// @Param slack body config.SlackTrigger true "Slack config"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/slack [post]
func (s *Server) configSlackPost(w http.ResponseWriter, req *http.Request) {
	var slack config.SlackTrigger
	if err := json.NewDecoder(req.Body).Decode(&slack); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.edit(func(c *config.Config) (*config.Config, error) {
		return config.AddConfigSlackTrigger(c, slack)
	}); err != nil {
		slog.Error("Error adding Slack trigger", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

// @Summary Remove Slack trigger configuration
// @Tags config
// @Produce json
// @Success 200 {object} map[string]bool
// @Failure 500 {string} string "internal server error"
// @Router /api/config/slack [delete]
func (s *Server) configSlackDelete(w http.ResponseWriter, _ *http.Request) {
	if err := s.edit(config.DeleteConfigSlackTrigger); err != nil {
		slog.Error("Error deleting Slack trigger", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

func (s *Server) ConfigSlackApi(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "POST":
		s.configSlackPost(w, req)
	case "DELETE":
		s.configSlackDelete(w, req)
	default:
		http.Error(w, "Invalid method", http.StatusBadRequest)
	}
}

// @Summary Set Telegram trigger configuration
// @Tags config
// @Accept json
// @Produce json
// @Param telegram body config.TelegramTrigger true "Telegram config"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/telegram [post]
func (s *Server) configTelegramPost(w http.ResponseWriter, req *http.Request) {
	var telegram config.TelegramTrigger
	if err := json.NewDecoder(req.Body).Decode(&telegram); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.edit(func(c *config.Config) (*config.Config, error) {
		return config.AddConfigTelegramTrigger(c, telegram)
	}); err != nil {
		slog.Error("Error adding Telegram trigger", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

// @Summary Remove Telegram trigger configuration
// @Tags config
// @Produce json
// @Success 200 {object} map[string]bool
// @Failure 500 {string} string "internal server error"
// @Router /api/config/telegram [delete]
func (s *Server) configTelegramDelete(w http.ResponseWriter, _ *http.Request) {
	if err := s.edit(config.DeleteConfigTelegramTrigger); err != nil {
		slog.Error("Error deleting Telegram trigger", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

func (s *Server) ConfigTelegramApi(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "POST":
		s.configTelegramPost(w, req)
	case "DELETE":
		s.configTelegramDelete(w, req)
	default:
		http.Error(w, "Invalid method", http.StatusBadRequest)
	}
}

// @Summary Set Home Assistant trigger configuration
// @Tags config
// @Accept json
// @Produce json
// @Param ha body config.HATrigger true "Home Assistant config"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/ha [post]
func (s *Server) configHAPost(w http.ResponseWriter, req *http.Request) {
	var ha config.HATrigger
	if err := json.NewDecoder(req.Body).Decode(&ha); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.edit(func(c *config.Config) (*config.Config, error) {
		return config.AddConfigHATrigger(c, ha)
	}); err != nil {
		slog.Error("Error adding Home Assistant trigger", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

// @Summary Remove Home Assistant trigger configuration
// @Tags config
// @Produce json
// @Success 200 {object} map[string]bool
// @Failure 500 {string} string "internal server error"
// @Router /api/config/ha [delete]
func (s *Server) configHADelete(w http.ResponseWriter, _ *http.Request) {
	if err := s.edit(config.DeleteConfigHATrigger); err != nil {
		slog.Error("Error deleting Home Assistant trigger", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

func (s *Server) ConfigHAApi(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "POST":
		s.configHAPost(w, req)
	case "DELETE":
		s.configHADelete(w, req)
	default:
		http.Error(w, "Invalid method", http.StatusBadRequest)
	}
}

// @Summary Set Discord trigger configuration
// @Tags config
// @Accept json
// @Produce json
// @Param discord body config.DiscordTrigger true "Discord config"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/discord [post]
func (s *Server) configDiscordPost(w http.ResponseWriter, req *http.Request) {
	var discord config.DiscordTrigger
	if err := json.NewDecoder(req.Body).Decode(&discord); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.edit(func(c *config.Config) (*config.Config, error) {
		return config.AddConfigDiscordTrigger(c, discord)
	}); err != nil {
		slog.Error("Error adding Discord trigger", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

// @Summary Remove Discord trigger configuration
// @Tags config
// @Produce json
// @Success 200 {object} map[string]bool
// @Failure 500 {string} string "internal server error"
// @Router /api/config/discord [delete]
func (s *Server) configDiscordDelete(w http.ResponseWriter, _ *http.Request) {
	if err := s.edit(config.DeleteConfigDiscordTrigger); err != nil {
		slog.Error("Error deleting Discord trigger", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

func (s *Server) ConfigDiscordApi(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "POST":
		s.configDiscordPost(w, req)
	case "DELETE":
		s.configDiscordDelete(w, req)
	default:
		http.Error(w, "Invalid method", http.StatusBadRequest)
	}
}

// @Summary Get the global trigger backoff period
// @Tags config
// @Produce json
// @Success 200 {object} BackoffPayload
// @Failure 500 {string} string "internal server error"
// @Router /api/config/backoff [get]
func (s *Server) configBackoffGet(w http.ResponseWriter, _ *http.Request) {
	payload := BackoffPayload{Backoff_Period: config.ReadConfigBackoff(s.cfgStore.Get())}
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// @Summary Set the global trigger backoff period
// @Tags config
// @Accept json
// @Produce json
// @Param backoff body BackoffPayload true "Backoff duration, e.g. 5m; blank disables the global backoff"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/backoff [post]
func (s *Server) configBackoffPost(w http.ResponseWriter, req *http.Request) {
	var payload BackoffPayload
	if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.edit(func(c *config.Config) (*config.Config, error) {
		return config.UpdateBackoff(c, payload.Backoff_Period, "global")
	}); err != nil {
		slog.Error("Error updating global backoff", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

func (s *Server) ConfigBackoffApi(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case "GET":
		s.configBackoffGet(w, req)
	case "POST":
		s.configBackoffPost(w, req)
	default:
		http.Error(w, "Invalid method", http.StatusBadRequest)
	}
}

// @Summary Get a service's active (fetch enabled) state
// @Tags config
// @Produce json
// @Param name query string true "Service name to look up"
// @Success 200 {object} config.Service
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/service/active [get]
func (s *Server) configActiveGet(w http.ResponseWriter, req *http.Request) {
	// This is not really used in client as API returns the Service which contains active state passed to component
	// However, this is mainly for the API to explicitly get active state for a service
	name := req.URL.Query().Get("name")
	if name == "" {
		http.Error(w, "missing required query parameter: name", http.StatusBadRequest)
		return
	}
	svc, err := config.ReadConfigService(s.cfgStore.Get(), config.Service{Name: name})
	if err != nil {
		http.Error(w, fmt.Sprintf("could not read service: %v", err), http.StatusInternalServerError)
		return
	}
	if err := json.NewEncoder(w).Encode(svc); err != nil {
		http.Error(w, "Failed to write response", http.StatusInternalServerError)
	}
}

// @Summary Enable or disable fetch for a service
// @Tags config
// @Accept json
// @Produce json
// @Param service body config.Service true "Service to toggle active state"
// @Success 200 {object} map[string]bool
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/service/active [post]
func (s *Server) configActivePost(w http.ResponseWriter, req *http.Request) {
	var service config.Service
	if err := json.NewDecoder(req.Body).Decode(&service); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.edit(func(c *config.Config) (*config.Config, error) {
		return config.UpdateConfigServiceActive(c, service)
	}); err != nil {
		http.Error(w, fmt.Sprintf("could not update service: %v", err), http.StatusInternalServerError)
		return
	}
	writeOK(w)
}

func (s *Server) ConfigActiveApi(w http.ResponseWriter, req *http.Request) {
	w.Header().Add("Content-Type", "application/json")
	switch req.Method {
	case "GET":
		s.configActiveGet(w, req)
	case "POST":
		s.configActivePost(w, req)
	default:
		http.Error(w, "Invalid method", http.StatusBadRequest)
	}
}
