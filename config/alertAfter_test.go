package config

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestServiceAlertAfter(t *testing.T) {
	n := func(v int) *int { return &v }
	cases := []struct {
		name string
		set  *int
		want int
	}{
		{"unset uses default", nil, DefaultAlertAfter},
		{"one alerts on first failure", n(1), 1},
		{"three waits for three scans", n(3), 3},
		{"zero counts as one", n(0), 1},
		{"negative counts as one", n(-2), 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := (Service{Alert_After: tc.set}).AlertAfter(); got != tc.want {
				t.Errorf("AlertAfter() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestServiceAlertAfterYAMLAndClone(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("services:\n  web:\n    url: https://web.example.com\n    alert_after: 3\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	svc := cfg.Services["web"]
	if svc.Alert_After == nil || *svc.Alert_After != 3 {
		t.Fatalf("alert_after not parsed: %v", svc.Alert_After)
	}

	c := svc.Clone()
	*c.Alert_After = 1
	if *svc.Alert_After != 3 {
		t.Errorf("Clone shares Alert_After pointer: original now %d", *svc.Alert_After)
	}
}
