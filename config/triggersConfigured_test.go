package config_test

import (
	"goUp/config"
	"testing"
)

func TestMQTTIsConfigured(t *testing.T) {
	m := config.MQTTTrigger{}
	if m.IsConfigured() {
		t.Error("expected false when broker is nil")
	}
	broker := "tcp://localhost:1883"
	m.Mqtt_broker = &broker
	if !m.IsConfigured() {
		t.Error("expected true when broker is set")
	}
}

func TestWebhookIsConfigured(t *testing.T) {
	w := config.WebhookTrigger{}
	if w.IsConfigured() {
		t.Error("expected false when URL is nil")
	}
	url := "http://localhost/hook"
	w.Webhook_url = &url
	if !w.IsConfigured() {
		t.Error("expected true when URL is set")
	}
}

func TestSMTPIsConfigured(t *testing.T) {
	e := config.SMTPTrigger{}
	if e.IsConfigured() {
		t.Error("expected false when unconfigured")
	}
	server := "smtp.example.com:587"
	email := "user@example.com"
	pass := "secret"
	e.SMTPServer = &server
	if e.IsConfigured() {
		t.Error("expected false with only server set")
	}
	e.Email = &email
	if e.IsConfigured() {
		t.Error("expected false with server and email but no password")
	}
	e.App_Password = &pass
	if !e.IsConfigured() {
		t.Error("expected true when all three fields are set")
	}
}

func TestGotifyIsConfigured(t *testing.T) {
	g := config.GotifyTrigger{}
	if g.IsConfigured() {
		t.Error("expected false when unconfigured")
	}
	srv := "http://gotify.example.com"
	g.Gotify_Server = &srv
	if g.IsConfigured() {
		t.Error("expected false with only server set")
	}
	tok := "token123"
	g.Gotify_Token = &tok
	if !g.IsConfigured() {
		t.Error("expected true when server and token are set")
	}
}

func TestSlackIsConfigured(t *testing.T) {
	s := config.SlackTrigger{}
	if s.IsConfigured() {
		t.Error("expected false when unconfigured")
	}
	tok := "xoxb-token"
	s.Slack_Token = &tok
	if s.IsConfigured() {
		t.Error("expected false with only token set")
	}
	ch := "#alerts"
	s.Slack_Channel = &ch
	if !s.IsConfigured() {
		t.Error("expected true when token and channel are set")
	}
}

func TestTelegramIsConfigured(t *testing.T) {
	tg := config.TelegramTrigger{}
	if tg.IsConfigured() {
		t.Error("expected false when unconfigured")
	}
	tok := "bot-token"
	tg.Telegram_Token = &tok
	if tg.IsConfigured() {
		t.Error("expected false with only token set")
	}
	ch := "-1001234567890"
	tg.Telegram_Channel_Id = &ch
	if !tg.IsConfigured() {
		t.Error("expected true when token and channel ID are set")
	}
}

func TestHAIsConfigured(t *testing.T) {
	h := config.HATrigger{}
	if h.IsConfigured() {
		t.Error("expected false when unconfigured")
	}
	url := "http://homeassistant.local:8123"
	h.HA_URL = &url
	if h.IsConfigured() {
		t.Error("expected false with only URL set")
	}
	tok := "ha-long-lived-token"
	h.HA_Token = &tok
	if !h.IsConfigured() {
		t.Error("expected true when URL and token are set")
	}
}

func TestDiscordIsConfigured(t *testing.T) {
	d := config.DiscordTrigger{}
	if d.IsConfigured() {
		t.Error("expected false when unconfigured")
	}
	auth := "Bot my-discord-token"
	d.Discord_Auth = &auth
	if d.IsConfigured() {
		t.Error("expected false with only auth set")
	}
	ch := "123456789012345678"
	d.Discord_Channel = &ch
	if !d.IsConfigured() {
		t.Error("expected true when auth and channel are set")
	}
}
