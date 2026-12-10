package triggers

import (
	"context"
	"log/slog"
	"time"

	"goUp/config"
	"goUp/types"
)

type Kind string

const (
	KindAlert       Kind = "alert"
	KindClear       Kind = "clear"
	KindOffline     Kind = "offline"
	KindReconnected Kind = "reconnected"
	KindInfo        Kind = "info" // arbitrary
)

type Message struct {
	Kind     Kind
	Title    string
	Body     string
	Services []types.ServiceData
}

type Notifier interface {
	Name() string
	IsConfigured() bool
	BackoffDuration() time.Duration
	Send(ctx context.Context, m Message) error
}

// window is the resolved backoff duration embedded in every notifier.
type window time.Duration

func (w window) BackoffDuration() time.Duration { return time.Duration(w) }

// Each notifier embeds its config block (fields and IsConfigured are
// promoted) plus the backoff window resolved by Notifiers.
type (
	MQTT struct {
		config.MQTTTrigger
		window
	}
	Webhook struct {
		config.WebhookTrigger
		window
	}
	SMTP struct {
		config.SMTPTrigger
		window
	}
	Gotify struct {
		config.GotifyTrigger
		window
	}
	Slack struct {
		config.SlackTrigger
		window
	}
	Telegram struct {
		config.TelegramTrigger
		window
	}
	HomeAssistant struct {
		config.HATrigger
		window
	}
	Discord struct {
		config.DiscordTrigger
		window
	}
)

func (m *MQTT) Name() string          { return "MQTT" }
func (w *Webhook) Name() string       { return "Webhook" }
func (s *SMTP) Name() string          { return "SMTP" }
func (g *Gotify) Name() string        { return "Gotify" }
func (s *Slack) Name() string         { return "Slack" }
func (t *Telegram) Name() string      { return "Telegram" }
func (h *HomeAssistant) Name() string { return "Home Assistant" }
func (d *Discord) Name() string       { return "Discord" }

// Notifiers builds the configured notifiers for t, resolving each one's
// backoff window from its own period or the global Trigger.Backoff_Period.
// The result holds copies of t's config, so later changes to t don't leak in.
func Notifiers(t config.Trigger) []Notifier {
	var global time.Duration
	if t.Backoff_Period != nil && *t.Backoff_Period != "" {
		dur, err := time.ParseDuration(*t.Backoff_Period)
		if err != nil {
			slog.Warn("Invalid trigger backoff period, disabling backoff", "period", *t.Backoff_Period, "error", err)
		} else {
			slog.Info("Trigger backoff period set", "duration", dur)
			global = dur
		}
	} else {
		slog.Info("No backoff period setup")
	}

	resolve := func(name string, b config.Backoff) window {
		return window(resolveBackoff(name, b.Backoff_Period, global))
	}

	var ns []Notifier
	if t.MQTT.IsConfigured() {
		ns = append(ns, &MQTT{t.MQTT, resolve("MQTT", t.MQTT.Backoff)})
	}
	if t.Webhook.IsConfigured() {
		ns = append(ns, &Webhook{t.Webhook, resolve("Webhook", t.Webhook.Backoff)})
	}
	if t.SMTP.IsConfigured() {
		ns = append(ns, &SMTP{t.SMTP, resolve("SMTP", t.SMTP.Backoff)})
	}
	if t.Gotify.IsConfigured() {
		ns = append(ns, &Gotify{t.Gotify, resolve("Gotify", t.Gotify.Backoff)})
	}
	if t.Slack.IsConfigured() {
		ns = append(ns, &Slack{t.Slack, resolve("Slack", t.Slack.Backoff)})
	}
	if t.Telegram.IsConfigured() {
		ns = append(ns, &Telegram{t.Telegram, resolve("Telegram", t.Telegram.Backoff)})
	}
	if t.HA.IsConfigured() {
		ns = append(ns, &HomeAssistant{t.HA, resolve("Home Assistant", t.HA.Backoff)})
	}
	if t.Discord.IsConfigured() {
		ns = append(ns, &Discord{t.Discord, resolve("Discord", t.Discord.Backoff)})
	}

	if len(ns) == 0 {
		slog.Info("No triggers configured")
	} else {
		slog.Info("Triggers setup", "count", len(ns))
	}
	return ns
}
