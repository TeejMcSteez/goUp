package config

import (
	"os"
	"testing"
)

func TestConfigCloneIsDeep(t *testing.T) {
	broker := "mqtt://old"
	desc := "old desc"
	codes := []string{"200"}
	backoff := "1m"
	orig := &Config{
		Services: map[string]Service{
			"a": {Name: "a", Description: &desc, Valid_Responses: &codes},
		},
		Triggers: Trigger{MQTT: MQTTTrigger{Mqtt_broker: &broker, Backoff: Backoff{Backoff_Period: &backoff}}},
	}

	c := orig.Clone()

	// mutate clone through every layer of pointers
	*c.Triggers.MQTT.Mqtt_broker = "mqtt://new"
	*c.Triggers.MQTT.Backoff_Period = "5m"
	*c.Services["a"].Description = "new desc"
	(*c.Services["a"].Valid_Responses)[0] = "500"

	if *orig.Triggers.MQTT.Mqtt_broker != "mqtt://old" {
		t.Errorf("trigger pointer shared: %s", *orig.Triggers.MQTT.Mqtt_broker)
	}
	if *orig.Services["a"].Description != "old desc" {
		t.Errorf("service pointer shared")
	}
	if codes[0] != "200" {
		t.Errorf("valid_responses backing array shared")
	}

	if *orig.Triggers.MQTT.Backoff_Period != "1m" {
		t.Errorf("trigger backoff pointer shared: %s", *orig.Triggers.MQTT.Backoff_Period)
	}
}

func TestReloadSkipsOwnWritesAndAppliesExternalEdits(t *testing.T) {
	path := t.TempDir() + "/cfg.yml"
	if err := os.WriteFile(path, []byte("db_path: a.db\nservices:\n  one:\n    url: https://one.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewConfigStore(path)
	if err := s.LoadFromFile(); err != nil {
		t.Fatal(err)
	}
	var fired int
	s.Subscribe(func(_, _ *Config) { fired++ })

	// the file now holds exactly what LoadFromFile wrote -> own echo
	if changed, err := s.Reload(); err != nil || changed {
		t.Fatalf("own write: changed=%v err=%v, want false/nil", changed, err)
	}

	// program write through Update is also an echo for the reloader
	if err := s.Update(func(c *Config) error {
		c.Services["two"] = Service{Name: "two", URL: "https://two.example.com"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fired = 0
	if changed, err := s.Reload(); err != nil || changed || fired != 0 {
		t.Fatalf("after Update: changed=%v err=%v fired=%d, want false/nil/0", changed, err, fired)
	}

	// external edit is published, names filled in, subscribers run
	if err := os.WriteFile(path, []byte("db_path: b.db\nservices:\n  ext:\n    url: https://ext.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := s.Reload()
	if err != nil || !changed {
		t.Fatalf("external edit: changed=%v err=%v, want true/nil", changed, err)
	}
	cfg := s.Get()
	if *cfg.Database_Location != "b.db" || cfg.Services["ext"].Name != "ext" || len(cfg.Services) != 1 {
		t.Errorf("reloaded config not applied: %+v", cfg)
	}
	if fired != 1 {
		t.Errorf("subscribers fired %d times, want 1", fired)
	}

	// broken YAML keeps the last good config
	if err := os.WriteFile(path, []byte("services: [::"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reload(); err == nil {
		t.Error("want parse error for invalid YAML")
	}
	if s.Get() != cfg {
		t.Error("invalid YAML replaced the published config")
	}
}

// Regression for #120: legal JSON escapes that the YAML decoder rejects
// (\/ and UTF-16 surrogate pairs, as written by Python's json.dumps).
func TestParseConfigJSONEscapes(t *testing.T) {
	data := []byte(`{"services": {"web": {"description": "a\/b 😀"}}}`)
	cfg, err := parseConfig("config.json", data)
	if err != nil {
		t.Fatalf("parseConfig: %v", err)
	}
	svc, ok := cfg.Services["web"]
	if !ok || svc.Description == nil {
		t.Fatalf("service web/description missing: %+v", cfg.Services)
	}
	if got, want := *svc.Description, "a/b 😀"; got != want {
		t.Fatalf("description = %q, want %q", got, want)
	}
	if svc.Name != "web" {
		t.Fatalf("name = %q, want web", svc.Name)
	}
}

// Regression for #120: a JSON file using the API's key names (as returned
// by GET /api/config) used to decode to an empty Config, which LoadFromFile
// then wrote over the file. It must now fail and leave the file untouched.
func TestLoadFromFileRejectsAPIKeyNames(t *testing.T) {
	path := t.TempDir() + "/config.json"
	orig := []byte(`{"Services": {"web": {"URL": "https://example.com"}}}`)
	if err := os.WriteFile(path, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewConfigStore(path)
	if err := s.LoadFromFile(); err == nil {
		t.Fatal("expected error for unknown keys, got nil")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(orig) {
		t.Fatalf("config file was overwritten:\n%s", got)
	}
}

func TestParseConfigRejectsUnknownYAMLKey(t *testing.T) {
	if _, err := parseConfig("config.yaml", []byte("services: {}\nbogus: 1\n")); err == nil {
		t.Fatal("expected error for unknown key in YAML")
	}
}

func TestParseConfigEmptyFile(t *testing.T) {
	for _, p := range []string{"config.yaml", "config.json"} {
		data := []byte("")
		if p == "config.json" {
			data = []byte("{}")
		}
		if _, err := parseConfig(p, data); err != nil {
			t.Errorf("%s: empty config rejected: %v", p, err)
		}
	}
}

func TestParseConfigRejectsYAMLInJSONFile(t *testing.T) {
	if _, err := parseConfig("config.json", []byte("services: {}\n")); err == nil {
		t.Fatal("expected error for YAML syntax in .json file")
	}
}
