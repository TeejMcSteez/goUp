package triggers_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"goUp/config"
	"goUp/triggers"
	"goUp/types"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// interceptTLS creates a TLS test server and redirects the notifier HTTP client's
// transport so all outbound connections (including HTTPS to hardcoded external hosts)
// go to it instead. The returned cleanup function restores the transport and closes the server.
func interceptTLS(t *testing.T, handler http.HandlerFunc) (*httptest.Server, func()) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	restore := triggers.SetHTTPClientTransport(&http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return net.Dial("tcp", server.Listener.Addr().String())
		},
	})
	return server, func() {
		restore()
		server.Close()
	}
}

// send delivers m through n and fails the test on error.
func send(t *testing.T, n triggers.Notifier, m triggers.Message) {
	t.Helper()
	if err := n.Send(context.Background(), m); err != nil {
		t.Fatalf("%s Send(%s) failed: %v", n.Name(), m.Kind, err)
	}
}

func alert(data []types.ServiceData) triggers.Message {
	return triggers.Message{Kind: triggers.KindAlert, Services: data}
}

var clearMsg = triggers.Message{Kind: triggers.KindClear}

func TestNotifiers(t *testing.T) {
	broker := "tcp://localhost:1883"
	webhookURL := "http://localhost/webhook"
	global := "10m"
	own := "1m"
	ns := triggers.Notifiers(config.Trigger{
		Backoff_Period: &global,
		MQTT:           config.MQTTTrigger{Mqtt_broker: &broker},
		Webhook: config.WebhookTrigger{
			Webhook_url: &webhookURL,
			Backoff:     config.Backoff{Backoff_Period: &own},
		},
	})

	if len(ns) != 2 {
		t.Fatalf("expected 2 configured notifiers, got %d", len(ns))
	}
	mq, ok := ns[0].(*triggers.MQTT)
	if !ok || mq.Mqtt_broker == nil || *mq.Mqtt_broker != broker {
		t.Errorf("expected MQTT notifier with broker %s, got %#v", broker, ns[0])
	}
	if got := ns[0].BackoffDuration(); got != 10*time.Minute {
		t.Errorf("MQTT should inherit global backoff 10m, got %s", got)
	}
	wh, ok := ns[1].(*triggers.Webhook)
	if !ok || wh.Webhook_url == nil || *wh.Webhook_url != webhookURL {
		t.Errorf("expected Webhook notifier with URL %s, got %#v", webhookURL, ns[1])
	}
	if got := ns[1].BackoffDuration(); got != time.Minute {
		t.Errorf("Webhook should use its own backoff 1m, got %s", got)
	}
}

func TestFireWebhook(t *testing.T) {
	var receivedData []types.ServiceData

	// Mock server to receive the webhook
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("Expected POST request, got %s", r.Method)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("Expected Content-Type application/json, got %s", r.Header.Get("Content-Type"))
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("Expected Authorization header 'Bearer test-key', got '%s'", r.Header.Get("Authorization"))
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("Error reading request body: %v", err)
		}
		defer func() {
			if err := r.Body.Close(); err != nil {
				t.Errorf("Failed to close response body: %v", err)
			}
		}()

		err = json.Unmarshal(body, &receivedData)
		if err != nil {
			t.Fatalf("Error unmarshaling received data: %v", err)
		}

		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	key := "Bearer test-key"
	trigger := config.Trigger{
		Webhook: config.WebhookTrigger{
			Webhook_url:        &server.URL,
			Webhook_key_string: &key,
		},
	}

	testData := []types.ServiceData{
		{ServiceName: "down_service", ServiceHTTPResponse: "503", Error: true},
	}

	send(t, &triggers.Webhook{WebhookTrigger: trigger.Webhook}, alert(testData))

	if len(receivedData) != 1 {
		t.Fatalf("Expected to receive 1 service data object, got %d", len(receivedData))
	}
	if receivedData[0].ServiceName != "down_service" {
		t.Errorf("Expected service name 'down_service', got '%s'", receivedData[0].ServiceName)
	}
}

func TestWebhookCustomMessage(t *testing.T) {
	customMessage := `{"message": "Services are down!", "services": []}`
	trigger := config.Trigger{
		Webhook: config.WebhookTrigger{
			Custom_message: &customMessage,
		},
	}

	testData := []types.ServiceData{
		{ServiceName: "down_service", ServiceHTTPResponse: "503", Error: true},
	}

	var receivedPayload map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		defer func() {
			if err := r.Body.Close(); err != nil {
				t.Errorf("Failed to close response body: %v", err)
			}
		}()
		if err := json.Unmarshal(body, &receivedPayload); err != nil {
			t.Errorf("Failed to unmarshal request body: %v", err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	trigger.Webhook.Webhook_url = &server.URL
	send(t, &triggers.Webhook{WebhookTrigger: trigger.Webhook}, alert(testData))

	if msg, ok := receivedPayload["message"]; !ok || msg != "Services are down!" {
		t.Errorf("Expected custom message 'Services are down!', got '%v'", msg)
	}

	services, ok := receivedPayload["services"].([]interface{})
	if !ok {
		t.Fatalf("Expected 'services' to be a slice, got %T", receivedPayload["services"])
	}
	if len(services) != 1 {
		t.Errorf("Expected 1 service in payload, got %d", len(services))
	}

	serviceMap, ok := services[0].(map[string]interface{})
	if !ok {
		t.Fatalf("Expected service to be a map, got %T", services[0])
	}

	if serviceMap["name"] != "down_service" {
		t.Errorf("Expected service name 'down_service', got '%s'", serviceMap["name"])
	}
}

func TestFireGotify(t *testing.T) {
	var gotPath, gotKey string
	var gotBody []byte

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("X-Gotify-Key")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	title := "Test Alert"
	priority := 7
	token := "gotify-token"
	g := config.GotifyTrigger{
		Gotify_Server:   &server.URL,
		Gotify_Token:    &token,
		Gotify_Title:    &title,
		Gotify_Priority: &priority,
	}

	data := []types.ServiceData{
		{ServiceName: "api", ServiceHTTPResponse: "500", ServiceAPIResponse: "error"},
	}
	send(t, &triggers.Gotify{GotifyTrigger: g}, alert(data))

	if gotPath != "/message" {
		t.Errorf("expected path /message, got %s", gotPath)
	}
	if gotKey != token {
		t.Errorf("expected X-Gotify-Key %q, got %q", token, gotKey)
	}

	var payload map[string]any
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("failed to unmarshal payload: %v", err)
	}
	if payload["title"] != title {
		t.Errorf("expected title %q, got %v", title, payload["title"])
	}
	if payload["priority"].(float64) != float64(priority) {
		t.Errorf("expected priority %d, got %v", priority, payload["priority"])
	}
	if payload["message"] == "" {
		t.Error("expected non-empty message body")
	}
}

func TestFireGotifyDefaults(t *testing.T) {
	var gotBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	token := "tok"
	g := config.GotifyTrigger{
		Gotify_Server: &server.URL,
		Gotify_Token:  &token,
	}
	send(t, &triggers.Gotify{GotifyTrigger: g}, alert([]types.ServiceData{{ServiceName: "svc"}}))

	var payload map[string]any
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("failed to unmarshal payload: %v", err)
	}
	if payload["title"] != "GoUp Alert" {
		t.Errorf("expected default title 'GoUp Alert', got %v", payload["title"])
	}
	if payload["priority"].(float64) != 5 {
		t.Errorf("expected default priority 5, got %v", payload["priority"])
	}
}

func TestFireSlack(t *testing.T) {
	var gotAuth, gotBody string

	_, cleanup := interceptTLS(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	defer cleanup()

	tok := "xoxb-slack-token"
	ch := "#ops"
	s := config.SlackTrigger{
		Slack_Token:   &tok,
		Slack_Channel: &ch,
	}

	data := []types.ServiceData{
		{ServiceName: "db", ServiceHTTPResponse: "503"},
	}
	send(t, &triggers.Slack{SlackTrigger: s}, alert(data))

	if gotAuth != "Bearer "+tok {
		t.Errorf("expected Authorization 'Bearer %s', got %q", tok, gotAuth)
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(gotBody), &payload); err != nil {
		t.Fatalf("failed to unmarshal Slack payload: %v", err)
	}
	if payload["channel"] != ch {
		t.Errorf("expected channel %q, got %v", ch, payload["channel"])
	}
	if payload["text"] == "" {
		t.Error("expected non-empty text in Slack payload")
	}
	if payload["username"] != "GoUp Bot" {
		t.Errorf("expected default username 'GoUp Bot', got %v", payload["username"])
	}
}

func TestFireSlackCustomUsername(t *testing.T) {
	var gotBody string

	_, cleanup := interceptTLS(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	defer cleanup()

	tok := "tok"
	ch := "#ch"
	name := "Watcher"
	s := config.SlackTrigger{
		Slack_Token:   &tok,
		Slack_Channel: &ch,
		Bot_Username:  &name,
	}
	send(t, &triggers.Slack{SlackTrigger: s}, alert([]types.ServiceData{{ServiceName: "svc"}}))

	var payload map[string]any
	if err := json.Unmarshal([]byte(gotBody), &payload); err != nil {
		print("failed to marshal json")
	}
	if payload["username"] != name {
		t.Errorf("expected username %q, got %v", name, payload["username"])
	}
}

func TestFireTelegram(t *testing.T) {
	var gotBody []byte

	_, cleanup := interceptTLS(t, func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	defer cleanup()

	tok := "123456:ABC-telegram-token"
	ch := "-1001234567890"
	tg := config.TelegramTrigger{
		Telegram_Token:      &tok,
		Telegram_Channel_Id: &ch,
	}

	data := []types.ServiceData{
		{ServiceName: "cache", ServiceHTTPResponse: "500"},
	}
	send(t, &triggers.Telegram{TelegramTrigger: tg}, alert(data))

	var payload map[string]any
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("failed to unmarshal Telegram payload: %v", err)
	}
	if payload["chat_id"] != ch {
		t.Errorf("expected chat_id %q, got %v", ch, payload["chat_id"])
	}
	if payload["text"] == "" {
		t.Error("expected non-empty text in Telegram payload")
	}
}

func TestFireHA(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody []byte

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	tok := "ha-token"
	h := config.HATrigger{
		HA_URL:   &server.URL,
		HA_Token: &tok,
	}

	data := []types.ServiceData{
		{ServiceName: "lights", ServiceHTTPResponse: "503"},
	}
	send(t, &triggers.HomeAssistant{HATrigger: h}, alert(data))

	if gotPath != "/api/events/goup_alert" {
		t.Errorf("expected path /api/events/goup_alert, got %s", gotPath)
	}
	if gotAuth != "Bearer "+tok {
		t.Errorf("expected Authorization 'Bearer %s', got %q", tok, gotAuth)
	}

	var payload map[string]any
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("failed to unmarshal HA payload: %v", err)
	}
	if payload["details"] == "" {
		t.Error("expected non-empty details in HA payload")
	}
}

func TestFireDiscord(t *testing.T) {
	var gotAuth string
	var gotBody []byte

	_, cleanup := interceptTLS(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	})
	defer cleanup()

	auth := "Bot discord-bot-token"
	ch := "987654321098765432"
	d := config.DiscordTrigger{
		Discord_Auth:    &auth,
		Discord_Channel: &ch,
	}

	data := []types.ServiceData{
		{ServiceName: "api", ServiceHTTPResponse: "500"},
	}
	send(t, &triggers.Discord{DiscordTrigger: d}, alert(data))

	if gotAuth != auth {
		t.Errorf("expected Authorization %q, got %q", auth, gotAuth)
	}

	var payload map[string]any
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("failed to unmarshal Discord payload: %v", err)
	}
	content, ok := payload["content"].(string)
	if !ok || content == "" {
		t.Errorf("expected non-empty content in Discord payload, got %v", payload["content"])
	}
}

func TestWebhookClear(t *testing.T) {
	var gotAuth string
	var gotBody []byte

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("Expected POST request, got %s", r.Method)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("Expected Content-Type application/json, got %s", r.Header.Get("Content-Type"))
		}
		gotAuth = r.Header.Get("Authorization")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	key := "Bearer test-key"
	w := config.WebhookTrigger{
		Webhook_url:        &server.URL,
		Webhook_key_string: &key,
	}
	send(t, &triggers.Webhook{WebhookTrigger: w}, clearMsg)

	if gotAuth != key {
		t.Errorf("expected Authorization %q, got %q", key, gotAuth)
	}

	var payload map[string]any
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("failed to unmarshal webhook clear payload: %v", err)
	}
	if payload["message"] != "All services recovered" {
		t.Errorf("expected message 'All services recovered', got %v", payload["message"])
	}
}

func TestFireGotifyClear(t *testing.T) {
	var gotPath, gotKey string
	var gotBody []byte

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("X-Gotify-Key")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	title := "Test Alert"
	token := "gotify-token"
	g := config.GotifyTrigger{
		Gotify_Server: &server.URL,
		Gotify_Token:  &token,
		Gotify_Title:  &title,
	}
	send(t, &triggers.Gotify{GotifyTrigger: g}, clearMsg)

	if gotPath != "/message" {
		t.Errorf("expected path /message, got %s", gotPath)
	}
	if gotKey != token {
		t.Errorf("expected X-Gotify-Key %q, got %q", token, gotKey)
	}

	var payload map[string]any
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("failed to unmarshal Gotify clear payload: %v", err)
	}
	if payload["title"] != title {
		t.Errorf("expected title %q, got %v", title, payload["title"])
	}
	if payload["message"] == "" {
		t.Error("expected non-empty message in Gotify clear payload")
	}
}

func TestFireGotifyClearDefaultTitle(t *testing.T) {
	var gotBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	token := "tok"
	g := config.GotifyTrigger{
		Gotify_Server: &server.URL,
		Gotify_Token:  &token,
	}
	send(t, &triggers.Gotify{GotifyTrigger: g}, clearMsg)

	var payload map[string]any
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("failed to unmarshal Gotify clear payload: %v", err)
	}
	if payload["title"] != "GoUp Alert" {
		t.Errorf("expected default title 'GoUp Alert', got %v", payload["title"])
	}
}

func TestFireSlackClear(t *testing.T) {
	var gotAuth, gotBody string

	_, cleanup := interceptTLS(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	defer cleanup()

	tok := "xoxb-slack-token"
	ch := "#ops"
	s := config.SlackTrigger{
		Slack_Token:   &tok,
		Slack_Channel: &ch,
	}
	send(t, &triggers.Slack{SlackTrigger: s}, clearMsg)

	if gotAuth != "Bearer "+tok {
		t.Errorf("expected Authorization 'Bearer %s', got %q", tok, gotAuth)
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(gotBody), &payload); err != nil {
		t.Fatalf("failed to unmarshal Slack clear payload: %v", err)
	}
	if payload["channel"] != ch {
		t.Errorf("expected channel %q, got %v", ch, payload["channel"])
	}
	if payload["text"] == "" {
		t.Error("expected non-empty text in Slack clear payload")
	}
	if payload["username"] != "GoUp Bot" {
		t.Errorf("expected default username 'GoUp Bot', got %v", payload["username"])
	}
}

func TestFireTelegramClear(t *testing.T) {
	var gotBody []byte

	_, cleanup := interceptTLS(t, func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	defer cleanup()

	tok := "123456:ABC-telegram-token"
	ch := "-1001234567890"
	tg := config.TelegramTrigger{
		Telegram_Token:      &tok,
		Telegram_Channel_Id: &ch,
	}
	send(t, &triggers.Telegram{TelegramTrigger: tg}, clearMsg)

	var payload map[string]any
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("failed to unmarshal Telegram clear payload: %v", err)
	}
	if payload["chat_id"] != ch {
		t.Errorf("expected chat_id %q, got %v", ch, payload["chat_id"])
	}
	if payload["text"] == "" {
		t.Error("expected non-empty text in Telegram clear payload")
	}
}

func TestFireHAClear(t *testing.T) {
	var gotPath, gotAuth string
	var gotBody []byte

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	tok := "ha-token"
	h := config.HATrigger{
		HA_URL:   &server.URL,
		HA_Token: &tok,
	}
	send(t, &triggers.HomeAssistant{HATrigger: h}, clearMsg)

	if gotPath != "/api/events/goup_alert" {
		t.Errorf("expected path /api/events/goup_alert, got %s", gotPath)
	}
	if gotAuth != "Bearer "+tok {
		t.Errorf("expected Authorization 'Bearer %s', got %q", tok, gotAuth)
	}

	var payload map[string]any
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("failed to unmarshal HA clear payload: %v", err)
	}
	if payload["details"] == "" {
		t.Error("expected non-empty details in HA clear payload")
	}
}

func TestFireDiscordClear(t *testing.T) {
	var gotAuth string
	var gotBody []byte

	_, cleanup := interceptTLS(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	})
	defer cleanup()

	auth := "Bot discord-bot-token"
	ch := "987654321098765432"
	d := config.DiscordTrigger{
		Discord_Auth:    &auth,
		Discord_Channel: &ch,
	}
	send(t, &triggers.Discord{DiscordTrigger: d}, clearMsg)

	if gotAuth != auth {
		t.Errorf("expected Authorization %q, got %q", auth, gotAuth)
	}

	var payload map[string]any
	if err := json.Unmarshal(gotBody, &payload); err != nil {
		t.Fatalf("failed to unmarshal Discord clear payload: %v", err)
	}
	content, ok := payload["content"].(string)
	if !ok || content == "" {
		t.Errorf("expected non-empty content in Discord clear payload, got %v", payload["content"])
	}
}

// newTestDispatcher writes cfg to a temp file and returns a Dispatcher reading
// it through a ConfigStore, the same way main wires them.
func newTestDispatcher(t *testing.T, cfg *config.Config) *triggers.Dispatcher {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	store := config.NewConfigStore(path)
	if err := store.LoadFromFile(); err != nil {
		t.Fatalf("load config: %v", err)
	}
	return triggers.NewDispatcher(store)
}

// webhookServer counts hits; when fail is set it answers 500.
func webhookServer(t *testing.T, fail *atomic.Bool) (string, chan struct{}) {
	t.Helper()
	hits := make(chan struct{}, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail != nil && fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		hits <- struct{}{}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, hits
}

func expectHit(t *testing.T, hits chan struct{}, what string) {
	t.Helper()
	select {
	case <-hits:
	case <-time.After(2 * time.Second):
		t.Fatalf("%s never reached webhook", what)
	}
}

func expectNoHit(t *testing.T, hits chan struct{}, what string) {
	t.Helper()
	select {
	case <-hits:
		t.Errorf("%s should have been blocked by backoff but reached webhook", what)
	case <-time.After(100 * time.Millisecond):
	}
}

func backoffConfig(url, backoff string) *config.Config {
	return &config.Config{
		Triggers: config.Trigger{
			Backoff_Period: &backoff,
			Webhook:        config.WebhookTrigger{Webhook_url: &url},
		},
	}
}

func TestFireWithBackoff(t *testing.T) {
	url, hits := webhookServer(t, nil)
	d := newTestDispatcher(t, backoffConfig(url, "50ms"))
	ctx := context.Background()
	msg := alert([]types.ServiceData{{ServiceName: "svc", ServiceHTTPResponse: "200"}})

	if err := d.Send(ctx, msg); err != nil {
		t.Fatalf("first Send() returned error: %v", err)
	}
	expectHit(t, hits, "first Send()")

	// Backoff is a skip, not a failure: no error, no delivery.
	if err := d.Send(ctx, msg); err != nil {
		t.Errorf("second Send() should treat backoff as a skip, got error: %v", err)
	}
	expectNoHit(t, hits, "second Send()")

	// expectNoHit waited 100ms, so the 50ms window has expired.
	if err := d.Send(ctx, msg); err != nil {
		t.Fatalf("third Send() returned error: %v", err)
	}
	expectHit(t, hits, "third Send()")
}

// Only alerts are rate-limited: a clear inside the alert's backoff window
// must still go out, and must not start a window that blocks the next alert.
func TestBackoffOnlyAppliesToAlerts(t *testing.T) {
	url, hits := webhookServer(t, nil)
	d := newTestDispatcher(t, backoffConfig(url, "1h"))
	ctx := context.Background()

	if err := d.Send(ctx, alert(nil)); err != nil {
		t.Fatalf("alert Send() returned error: %v", err)
	}
	expectHit(t, hits, "alert")

	for _, m := range []triggers.Message{
		clearMsg,
		{Kind: triggers.KindInfo, Body: "restored"},
		{Kind: triggers.KindOffline},
		{Kind: triggers.KindReconnected},
	} {
		if err := d.Send(ctx, m); err != nil {
			t.Fatalf("%s Send() inside alert backoff returned error: %v", m.Kind, err)
		}
		expectHit(t, hits, string(m.Kind))
	}

	// The alert window is still active: a second alert is suppressed.
	if err := d.Send(ctx, alert(nil)); err != nil {
		t.Errorf("second alert: expected silent skip, got %v", err)
	}
	expectNoHit(t, hits, "second alert")
}

// A failed alert must not start the backoff window, or the retry next cycle
// would be suppressed. Only a delivered alert starts it.
func TestFailedAlertDoesNotStartBackoff(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	url, hits := webhookServer(t, &fail)
	d := newTestDispatcher(t, backoffConfig(url, "1h"))
	ctx := context.Background()

	if err := d.Send(ctx, alert(nil)); err == nil {
		t.Fatal("first alert: expected delivery error, got nil")
	}

	// Retry must be attempted (not backed off) and now succeeds.
	fail.Store(false)
	if err := d.Send(ctx, alert(nil)); err != nil {
		t.Fatalf("retry alert: expected success, got %v", err)
	}
	expectHit(t, hits, "retry alert")

	// The delivered alert started the window.
	if err := d.Send(ctx, alert(nil)); err != nil {
		t.Errorf("third alert: expected silent skip, got %v", err)
	}
	expectNoHit(t, hits, "third alert")
}
