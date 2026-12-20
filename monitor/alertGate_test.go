package monitor_test

import (
	"goUp/config"
	"goUp/monitor"
	"goUp/types"
	"testing"
)

func sds(names ...string) []types.ServiceData {
	out := make([]types.ServiceData, len(names))
	for i, n := range names {
		out[i] = types.ServiceData{ServiceName: n}
	}
	return out
}

func names(d []types.ServiceData) []string {
	out := make([]string, len(d))
	for i, s := range d {
		out[i] = s.ServiceName
	}
	return out
}

func gateCfg(alertAfter map[string]int) *config.Config {
	cfg := &config.Config{Services: map[string]config.Service{}}
	for _, n := range []string{"a", "b", "c"} {
		svc := config.Service{Name: n, URL: "http://" + n}
		if v, ok := alertAfter[n]; ok {
			svc.Alert_After = &v
		}
		cfg.Services[n] = svc
	}
	return cfg
}

func TestMissTrackerOneOffFailureNeverAlerts(t *testing.T) {
	m := monitor.NewMissTracker()
	cfg := gateCfg(nil)
	all := sds("a", "b")

	if got := m.Confirm(cfg, all, sds("a")); len(got) != 0 {
		t.Fatalf("first failed scan alerted: %v", names(got))
	}
	if got := m.Confirm(cfg, all, nil); len(got) != 0 {
		t.Fatalf("healthy scan alerted: %v", names(got))
	}
	if m.Misses("a") != 0 {
		t.Errorf("healthy scan didn't reset the count: %d", m.Misses("a"))
	}
	// a later single failure starts from scratch
	if got := m.Confirm(cfg, all, sds("a")); len(got) != 0 {
		t.Fatalf("failure after recovery alerted at once: %v", names(got))
	}
}

func TestMissTrackerRealOutageAlertsOnSecondScan(t *testing.T) {
	m := monitor.NewMissTracker()
	cfg := gateCfg(nil)
	all := sds("a", "b")

	m.Confirm(cfg, all, sds("a"))
	got := m.Confirm(cfg, all, sds("a"))
	if len(got) != 1 || got[0].ServiceName != "a" {
		t.Fatalf("second failed scan: got %v, want [a]", names(got))
	}
	// and it keeps alerting while the outage lasts (backoff limits resends)
	if got := m.Confirm(cfg, all, sds("a")); len(got) != 1 {
		t.Fatalf("third failed scan: got %v, want [a]", names(got))
	}
}

func TestMissTrackerPerServiceThreshold(t *testing.T) {
	m := monitor.NewMissTracker()
	cfg := gateCfg(map[string]int{"a": 1, "c": 3})
	all := sds("a", "b", "c")
	down := sds("a", "b", "c")

	want := [][]string{{"a"}, {"a", "b"}, {"a", "b", "c"}}
	for scan, w := range want {
		got := names(m.Confirm(cfg, all, down))
		if len(got) != len(w) {
			t.Fatalf("scan %d: got %v, want %v", scan+1, got, w)
		}
		for i := range w {
			if got[i] != w[i] {
				t.Fatalf("scan %d: got %v, want %v", scan+1, got, w)
			}
		}
	}
}

func TestMissTrackerForgetsServicesNotScanned(t *testing.T) {
	m := monitor.NewMissTracker()
	cfg := gateCfg(nil)

	m.Confirm(cfg, sds("a", "b"), sds("a"))
	// a is disabled (not fetched) for a scan, then comes back failing
	m.Confirm(cfg, sds("b"), nil)
	if m.Misses("a") != 0 {
		t.Fatalf("count kept for a service that wasn't scanned: %d", m.Misses("a"))
	}
	if got := m.Confirm(cfg, sds("a", "b"), sds("a")); len(got) != 0 {
		t.Errorf("stale count made a single failure alert: %v", names(got))
	}
}
