package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"gopkg.in/yaml.v3"
)

type ConfigStore struct {
	cur         atomic.Pointer[Config] // readers: lock-free, always a consistent snapshot
	wmu         sync.Mutex             // serialized writers only
	path        string
	subs        []func(old, new *Config) // Setup, GC, scheduler reschedule, ws broadcast
	lastWritten [32]byte
}

func NewConfigStore(path string) *ConfigStore {
	return &ConfigStore{
		cur:         atomic.Pointer[Config]{},
		wmu:         sync.Mutex{},
		path:        path,
		subs:        []func(old, new *Config){},
		lastWritten: [32]byte{},
	}
}

// Path returns the config file this store reads from and writes to.
func (s *ConfigStore) Path() string { return s.path }

func defaultConfig(path string) *Config {
	defaultDB := "goup.db"
	defaultSize := "5mb"
	defaultPersist := true
	return &Config{
		ConfigPath:        path,
		Services:          make(map[string]Service),
		Database_Location: &defaultDB,
		Database_Max_Size: &defaultSize,
		Schedule:          &ScheduleState{Span: 30, Interval: "seconds"},
		Persist_db:        &defaultPersist,
	}
}

// configFormat maps a config path's extension to its on-disk format.
func configFormat(path string) (string, error) {
	switch ext := strings.ToLower(filepath.Ext(path)); ext {
	case ".json":
		return "json", nil
	case ".yaml", ".yml":
		return "yaml", nil
	default:
		return "", fmt.Errorf("unsupported config file extension %q (want .json, .yaml or .yml)", ext)
	}
}

// parseConfig unmarshals JSON or YAML (chosen by the path's extension) into
// a ready-to-publish Config: path set and service names filled from their
// map keys.
//
// JSON config files are decoded with the YAML decoder on purpose. The JSON
// format exists so users can generate config from tooling (e.g. Ansible's
// to_json) instead of YAML, so both formats must share ONE schema: the
// snake_case keys from the `yaml` struct tags (db_path, home_assistant,
// backoff, ...). The `json` tags can't be used for this because they define
// the HTTP API contract with the frontend (Go field names like Mqtt_broker,
// Backoff_Period) and must stay as they are.
//
// JSON is not fed to yaml.Unmarshal directly: the YAML decoder rejects some
// legal JSON escapes (`\/`, and UTF-16 surrogate pairs such as
// `😀`, both emitted by Python's json.dumps by default). Instead
// the JSON is parsed with encoding/json into a generic value, re-encoded as
// YAML, and that YAML is decoded into Config so the yaml tags still apply.
func parseConfig(path string, data []byte) (*Config, error) {
	format, err := configFormat(path)
	if err != nil {
		return nil, err
	}
	if format == "json" {
		var generic any
		if err := json.Unmarshal(data, &generic); err != nil {
			return nil, fmt.Errorf("parsing %s: file is not valid JSON: %w", path, err)
		}
		if data, err = yaml.Marshal(generic); err != nil {
			return nil, fmt.Errorf("parsing %s: %w", path, err)
		}
	}
	// KnownFields rejects unrecognised keys instead of silently dropping
	// them. Without it a file written with the API's key names (Services,
	// URL, ... as GET /api/config returns them) decodes to an empty Config,
	// which LoadFromFile would then persist over the user's file.
	cfg := new(Config)
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		// io.EOF = empty document; keep yaml.Unmarshal's behaviour of
		// treating it as an empty config.
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	cfg.ConfigPath = path
	for key, svc := range cfg.Services {
		svc.Name = key
		cfg.Services[key] = svc
	}
	return cfg, nil
}

// marshalConfig serialises c in the format matching path's extension.
//
// JSON output goes through YAML first for the same reason parseConfig reads
// JSON with the YAML decoder: the file must use the snake_case `yaml` tag
// names, not the `json` tags (which belong to the frontend API). Marshalling
// to YAML applies the yaml tags (including ",inline" and "-"); decoding that
// back into a generic map and encoding it as JSON keeps those key names while
// producing standard JSON. json.Marshal sorts map keys, so output is stable
// and the store's echo hash stays consistent between writes.
func marshalConfig(path string, c *Config) ([]byte, error) {
	format, err := configFormat(path)
	if err != nil {
		return nil, err
	}
	yamlData, err := yaml.Marshal(c)
	if err != nil {
		return nil, err
	}
	if format == "yaml" {
		return yamlData, nil
	}

	var generic map[string]any
	if err := yaml.Unmarshal(yamlData, &generic); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(generic, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// LoadFromFile reads the config file (writing a default one if missing),
// normalises it back to disk and publishes it. Subscribers are NOT run;
// use Reload for that.
func (s *ConfigStore) LoadFromFile() error {
	s.wmu.Lock()
	defer s.wmu.Unlock()

	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		cfg := defaultConfig(s.path)
		if err := s.persist(cfg); err != nil {
			return fmt.Errorf("error creating default config: %w", err)
		}
		s.cur.Store(cfg)
		return nil
	}
	if err != nil {
		return err
	}

	cfg, err := parseConfig(s.path, data)
	if err != nil {
		return err
	}
	if err := s.persist(cfg); err != nil {
		return fmt.Errorf("failed to create config: %w", err)
	}
	s.cur.Store(cfg)
	return nil
}

// Reload re-reads the file after an external edit, publishes it and runs
// subscribers. Returns false without doing anything when the file content
// is exactly what this store last wrote (its own echo).
func (s *ConfigStore) Reload() (bool, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()

	data, err := os.ReadFile(s.path)
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(data)
	if sum == s.lastWritten {
		return false, nil
	}
	next, err := parseConfig(s.path, data)
	if err != nil {
		return false, err
	}
	s.lastWritten = sum
	old := s.cur.Load()
	s.cur.Store(next)
	if old == nil {
		return true, nil
	}
	for _, sub := range s.subs {
		sub(old, next)
	}
	return true, nil
}

// Observers subscribe handling there own changes from old->new
// Subscribers MUST not call Update as this will deadlock
// Subs are only readers
func (s *ConfigStore) Subscribe(fn func(old, new *Config)) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.subs = append(s.subs, fn)
}

// handles storing on disk and checksum gen
// ensuring future updates aren't duplicate
func (s *ConfigStore) persist(c *Config) error {
	data, err := marshalConfig(s.path, c)
	if err != nil {
		return err
	}

	// Write to a temp file in the same dir, then rename over the real one.
	// Rename is atomic on the same filesystem, so a reader sees either the
	// old file or the new one, never a half-written one.
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".config-*"+filepath.Ext(s.path))
	if err != nil {
		return err
	}
	defer func(tmp *os.File) {
		if err := os.Remove(tmp.Name()); err != nil && !os.IsNotExist(err) {
			slog.Error("failed to remove temp name persisting config", "ERROR", err)
		}
	}(tmp) // no-op after a successful rename

	if _, err := tmp.Write(data); err != nil {
		if err := tmp.Close(); err != nil {
			slog.Error("failed to close temp file persisting config", "ERROR", err)
		}
		return err
	}
	if err := tmp.Sync(); err != nil { // flush to disk before the rename
		if err := tmp.Close(); err != nil {
			slog.Error("failed to close temp file persisting config", "ERROR", err)
		}
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	err = os.Rename(tmp.Name(), s.path)
	if errors.Is(err, syscall.EBUSY) {
		// The file itself is a mount point (a single file Docker bind mount),
		// which can't be replaced, so write into it. Not atomic, but wmu keeps
		// this store from reading it half-written.
		err = os.WriteFile(s.path, data, 0o600)
	}
	if err != nil {
		return err
	}

	// Remember what we wrote so the hot reloader can skip its own echo.
	sum := sha256.Sum256(data)
	s.lastWritten = sum
	return nil
}

// clonePtr returns a pointer to a fresh copy of *p (nil-safe).
func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// cloneSlicePtr copies both the slice header AND its backing array.
func cloneSlicePtr[T any](p *[]T) *[]T {
	if p == nil {
		return nil
	}
	v := slices.Clone(*p)
	return &v
}

// Value receivers: `s` is already a shallow copy, so only pointer fields
// need replacing.

func (s Service) Clone() Service {
	s.Description = clonePtr(s.Description)
	s.API_URL = clonePtr(s.API_URL)
	s.API_KEY = clonePtr(s.API_KEY)
	s.Valid_Responses = cloneSlicePtr(s.Valid_Responses)
	s.Retry_Requests = clonePtr(s.Retry_Requests)
	s.Active = clonePtr(s.Active)
	s.SkipInsecure = clonePtr(s.SkipInsecure)
	return s
}

func (m MQTTTrigger) clone() MQTTTrigger {
	m.Mqtt_broker = clonePtr(m.Mqtt_broker)
	m.Mqtt_username = clonePtr(m.Mqtt_username)
	m.Mqtt_key = clonePtr(m.Mqtt_key)
	m.Backoff_Period = clonePtr(m.Backoff_Period)
	return m
}

func (w WebhookTrigger) clone() WebhookTrigger {
	w.Webhook_url = clonePtr(w.Webhook_url)
	w.Webhook_key_string = clonePtr(w.Webhook_key_string)
	w.Custom_message = clonePtr(w.Custom_message)
	w.Backoff_Period = clonePtr(w.Backoff_Period)
	return w
}

func (e SMTPTrigger) clone() SMTPTrigger {
	e.Email = clonePtr(e.Email)
	e.App_Password = clonePtr(e.App_Password)
	e.SMTPServer = clonePtr(e.SMTPServer)
	e.Backoff_Period = clonePtr(e.Backoff_Period)
	return e
}

func (g GotifyTrigger) clone() GotifyTrigger {
	g.Gotify_Server = clonePtr(g.Gotify_Server)
	g.Gotify_Token = clonePtr(g.Gotify_Token)
	g.Gotify_Application = clonePtr(g.Gotify_Application)
	g.Gotify_Title = clonePtr(g.Gotify_Title)
	g.Gotify_Priority = clonePtr(g.Gotify_Priority)
	g.Backoff_Period = clonePtr(g.Backoff_Period)
	return g
}

func (s SlackTrigger) clone() SlackTrigger {
	s.Slack_Token = clonePtr(s.Slack_Token)
	s.Slack_Channel = clonePtr(s.Slack_Channel)
	s.Bot_Username = clonePtr(s.Bot_Username)
	s.Backoff_Period = clonePtr(s.Backoff_Period)
	return s
}

func (t TelegramTrigger) clone() TelegramTrigger {
	t.Telegram_Token = clonePtr(t.Telegram_Token)
	t.Telegram_Channel_Id = clonePtr(t.Telegram_Channel_Id)
	t.Backoff_Period = clonePtr(t.Backoff_Period)
	return t
}

func (h HATrigger) clone() HATrigger {
	h.HA_Token = clonePtr(h.HA_Token)
	h.HA_URL = clonePtr(h.HA_URL)
	h.Backoff_Period = clonePtr(h.Backoff_Period)
	return h
}

func (d DiscordTrigger) clone() DiscordTrigger {
	d.Discord_Auth = clonePtr(d.Discord_Auth)
	d.Discord_Channel = clonePtr(d.Discord_Channel)
	d.Backoff_Period = clonePtr(d.Backoff_Period)
	return d
}

// clone deep-copies every sub-trigger.
func (t Trigger) clone() Trigger {
	t.MQTT = t.MQTT.clone()
	t.Webhook = t.Webhook.clone()
	t.SMTP = t.SMTP.clone()
	t.Gotify = t.Gotify.clone()
	t.Slack = t.Slack.clone()
	t.Telegram = t.Telegram.clone()
	t.HA = t.HA.clone()
	t.Discord = t.Discord.clone()
	t.Backoff_Period = clonePtr(t.Backoff_Period)
	return t
}

// Deep-copy current config returned as a pointer to config.
// Mutating the clone must never be visible through the original.
func (s *Config) Clone() *Config {
	n := *s
	n.Renames = nil // per-change hint; must not carry into the next Update
	n.Database_Location = clonePtr(s.Database_Location)
	n.Database_Max_Size = clonePtr(s.Database_Max_Size)
	n.Persist_db = clonePtr(s.Persist_db)
	n.Schedule = clonePtr(s.Schedule)

	if s.Services != nil {
		n.Services = make(map[string]Service, len(s.Services))
		for k, svc := range s.Services {
			n.Services[k] = svc.Clone()
		}
	}

	n.Triggers = s.Triggers.clone()
	return &n
}

// return current config (atomic operation)
func (s *ConfigStore) Get() *Config { return s.cur.Load() }

func (s *ConfigStore) Update(fn func(c *Config) error) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()

	old := s.cur.Load()
	if old == nil {
		return fmt.Errorf("config store not loaded")
	}
	next := old.Clone()
	if err := fn(next); err != nil {
		return err
	}
	if err := s.persist(next); err != nil {
		return err
	}
	s.cur.Store(next)
	for _, sub := range s.subs {
		sub(old, next)
	}
	return nil
}
