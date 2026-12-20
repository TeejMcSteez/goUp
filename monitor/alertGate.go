package monitor

import (
	"goUp/config"
	"goUp/types"
	"sync"
)

// MissTracker counts consecutive failed scans per service so a scan that
// catches a service mid-stall doesn't alert on its own. A service is only
// confirmed down once it has failed its AlertAfter() scans in a row; any
// healthy scan resets its count. Real outages still alert, one scan
// interval later with the default of two.
type MissTracker struct {
	mu     sync.Mutex
	misses map[string]int
}

func NewMissTracker() *MissTracker {
	return &MissTracker{misses: map[string]int{}}
}

// Confirm records one scan's results and returns the services in down that
// have now failed enough scans in a row to alert. all is every service the
// scan fetched; services missing from it (disabled or removed from config)
// are forgotten, so they start from zero if they come back.
func (m *MissTracker) Confirm(cfg *config.Config, all, down []types.ServiceData) []types.ServiceData {
	m.mu.Lock()
	defer m.mu.Unlock()

	isDown := make(map[string]bool, len(down))
	for _, d := range down {
		isDown[d.ServiceName] = true
	}
	next := make(map[string]int, len(down))
	for _, sd := range all {
		if isDown[sd.ServiceName] {
			next[sd.ServiceName] = m.misses[sd.ServiceName] + 1
		}
	}
	m.misses = next

	var confirmed []types.ServiceData
	for _, d := range down {
		threshold := config.DefaultAlertAfter
		if cfg != nil {
			if svc, ok := cfg.Services[d.ServiceName]; ok {
				threshold = svc.AlertAfter()
			}
		}
		if next[d.ServiceName] >= threshold {
			confirmed = append(confirmed, d)
		}
	}
	return confirmed
}

// Misses returns how many scans in a row the service has failed.
func (m *MissTracker) Misses(name string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.misses[name]
}
