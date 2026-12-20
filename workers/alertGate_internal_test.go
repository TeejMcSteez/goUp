package workers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"goUp/config"
	"goUp/monitor"
	"goUp/store"
	"goUp/triggers"

	"gopkg.in/yaml.v3"
)

// webhookLog records what the scheduler sends to a webhook trigger: alert
// payloads are the down services' JSON array, recovery is {"message": ...}.
type webhookLog struct {
	mu     sync.Mutex
	alerts [][]string // service names per alert
	clears int
	srv    *httptest.Server
}

func newWebhookLog(t *testing.T) *webhookLog {
	l := &webhookLog{}
	l.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		l.mu.Lock()
		defer l.mu.Unlock()
		var down []struct {
			ServiceName string `json:"name"`
		}
		if json.Unmarshal(body, &down) == nil {
			var names []string
			for _, d := range down {
				names = append(names, d.ServiceName)
			}
			l.alerts = append(l.alerts, names)
		} else {
			l.clears++
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(l.srv.Close)
	return l
}

func (l *webhookLog) counts() (alerts [][]string, clears int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([][]string(nil), l.alerts...), l.clears
}

// gateHarness runs fetch cycles one at a time against a service whose
// health the test flips between cycles, the way StartScheduler would.
type gateHarness struct {
	t       *testing.T
	s       *Scheduler
	healthy atomic.Bool
	failed  bool
	hook    *webhookLog
	cycle   func()
}

func newGateHarness(t *testing.T, alertAfter *int) *gateHarness {
	t.Helper()
	prev := hostOnline
	hostOnline = func(context.Context, string) bool { return true } // no real network probe in tests
	t.Cleanup(func() { hostOnline = prev })

	h := &gateHarness{t: t, hook: newWebhookLog(t)}
	h.healthy.Store(true)
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.healthy.Load() {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(svc.Close)

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "gate.db")
	hookURL := h.hook.srv.URL
	cfg := &config.Config{
		Database_Location: &dbPath,
		Services:          map[string]config.Service{"web": {URL: svc.URL, Alert_After: alertAfter}},
		Triggers:          config.Trigger{Webhook: config.WebhookTrigger{Webhook_url: &hookURL}},
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	cfgStore := config.NewConfigStore(path)
	if err := cfgStore.LoadFromFile(); err != nil {
		t.Fatal(err)
	}
	db, err := store.InitDB(cfgStore.Get())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	h.s = &Scheduler{
		ctx:        t.Context(),
		cfgStore:   cfgStore,
		scanner:    monitor.NewScanner(),
		dispatcher: triggers.NewDispatcher(cfgStore),
		misses:     monitor.NewMissTracker(),
	}
	h.cycle = func() {
		res := h.s.runFetchCycle(t.Context(), db, cfgStore, h.failed, time.Time{}, 0, nil)
		h.failed = res.hasFailed
	}
	return h
}

func TestOneFailedScanDoesNotAlert(t *testing.T) {
	h := newGateHarness(t, nil)

	h.healthy.Store(false)
	h.cycle()
	h.healthy.Store(true)
	h.cycle()
	h.cycle()

	alerts, clears := h.hook.counts()
	if len(alerts) != 0 || clears != 0 {
		t.Errorf("a stall that cleared by the next scan sent %d alerts and %d recovery notices, want none", len(alerts), clears)
	}
}

func TestOutageAlertsOnSecondScanAndRecovers(t *testing.T) {
	h := newGateHarness(t, nil)

	h.healthy.Store(false)
	h.cycle()
	if alerts, _ := h.hook.counts(); len(alerts) != 0 {
		t.Fatalf("alerted after one failed scan: %v", alerts)
	}
	h.cycle()
	alerts, _ := h.hook.counts()
	if len(alerts) != 1 || len(alerts[0]) != 1 || alerts[0][0] != "web" {
		t.Fatalf("after two failed scans got alerts %v, want one for web", alerts)
	}

	h.healthy.Store(true)
	h.cycle()
	if _, clears := h.hook.counts(); clears != 1 {
		t.Errorf("recovery notices = %d, want 1", clears)
	}
}

func TestAlertAfterOneAlertsAtOnce(t *testing.T) {
	one := 1
	h := newGateHarness(t, &one)

	h.healthy.Store(false)
	h.cycle()
	if alerts, _ := h.hook.counts(); len(alerts) != 1 {
		t.Fatalf("alert_after: 1 sent %d alerts on the first failed scan, want 1", len(alerts))
	}
}
