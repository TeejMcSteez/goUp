package workers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"goUp/config"
	"goUp/monitor"
	"goUp/store"
	"goUp/triggers"
	"goUp/utils"
	"log/slog"
	"net"
	"reflect"
	"strings"
	"time"
)

type GetState struct {
	res chan config.ScheduleState
}

// Broadcaster pushes fresh bytes out to connected subscribers (e.g. the
// server's websocket hub). Declared here, the consumer, rather than in
// server, so workers doesn't need to import it — anything with a matching
// Broadcast method satisfies this interface.
type Broadcaster interface {
	Broadcast(b []byte)
}

type Scheduler struct {
	ctx        context.Context
	cancel     context.CancelFunc
	state      chan config.ScheduleState
	get        chan GetState
	stop       chan struct{}
	fire       chan struct{}
	pub        Broadcaster
	cfgStore   *config.ConfigStore
	scanner    *monitor.Scanner
	dispatcher *triggers.Dispatcher
	misses     *monitor.MissTracker // consecutive failed scans per service
	endpoint   string               // used for hostOnline check
}

type fetchResult struct {
	hasFailed bool
	offline   bool
	// owedOffline is offline time not yet reported by a restored notice
	// (0 = nothing owed). Accumulates across outages whose notice failed.
	owedOffline time.Duration
}

// handles send err return checking for non-fatal errors
//
// returns true for Go errors false for programmatic errors (ErrBackoff/ErrNoTriggers)
func handleSendErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, triggers.ErrBackoff) {
		return false
	}
	if errors.Is(err, triggers.ErrNoTriggers) {
		return false
	}
	// if is network error or anything else return true
	return true
}

func restoredNotice(offlineFor time.Duration) triggers.Message {
	return triggers.Message{
		Kind:  triggers.KindInfo,
		Title: "Host connection restored",
		Body:  fmt.Sprintf("offline %s; alerts may have been missed", offlineFor.Round(time.Second)),
	}
}

// maxScheduleDuration caps the fetch interval; also prevents Span*unit overflow.
const maxScheduleDuration = 60 * time.Hour

// computeDuration schedules the next run from the *current* Span/Interval.
// Interval is matched on its first letter (s/m/h), so "seconds", "min" and
// "h" all work. Invalid input falls back to 60s rather than producing a
// zero/negative timer or panicking on an empty string.
func computeDuration(Span int, Interval string) time.Duration {
	const fallback = 60 * time.Second
	if Span <= 0 {
		slog.Warn("invalid span, defaulting to 60 seconds", "span", Span)
		return fallback
	}
	if Interval == "" {
		slog.Warn("empty interval, defaulting to 60 seconds")
		return fallback
	}
	var unit time.Duration
	switch strings.ToLower(Interval)[0] {
	case 's':
		unit = time.Second
	case 'm':
		unit = time.Minute
	case 'h':
		unit = time.Hour
	default:
		slog.Warn("invalid interval, defaulting to 60 seconds", "span", Span, "interval", Interval)
		return fallback
	}
	// compare before multiplying so a huge Span can't overflow
	if Span > int(maxScheduleDuration/unit) {
		slog.Warn("schedule too long, capping", "span", Span, "interval", Interval, "max", maxScheduleDuration)
		return maxScheduleDuration
	}
	return time.Duration(Span) * unit
}

const defaultSpan = 30
const defaultInterval = "seconds"

func NewScheduler(ctx context.Context, db *sql.DB, dis *triggers.Dispatcher, cfgStore *config.ConfigStore, pub Broadcaster, scanner *monitor.Scanner, endpoint string) *Scheduler {
	ctx, cancel := context.WithCancel(ctx)
	span := defaultSpan
	interval := defaultInterval
	curr := cfgStore.Get()
	if curr != nil && curr.Schedule != nil {
		span = curr.Schedule.Span
		interval = curr.Schedule.Interval
	}

	s := &Scheduler{
		ctx:        ctx,
		cancel:     cancel,
		state:      make(chan config.ScheduleState),
		get:        make(chan GetState),
		stop:       make(chan struct{}),
		fire:       make(chan struct{}),
		pub:        pub,
		cfgStore:   cfgStore,
		scanner:    scanner,
		dispatcher: dis,
		misses:     monitor.NewMissTracker(),
	}

	// Any schedule change published to the store (API or hot reload) is
	// applied to the running loop. Scheduler.Update relies on this too.
	cfgStore.Subscribe(func(old, new *config.Config) {
		if new.Schedule != nil && !reflect.DeepEqual(old.Schedule, new.Schedule) {
			s.Reschedule(*new.Schedule)
		}
	})

	go s.StartScheduler(db, span, interval)

	return s
}

func (s *Scheduler) Reschedule(st config.ScheduleState) {
	select {
	case s.state <- st:
	case <-s.ctx.Done():
	}
}

// hostOnline is a var so tests can stub the network probe.
var hostOnline = probeHostOnline

func probeHostOnline(ctx context.Context, endpoint string) bool {
	d := net.Dialer{Timeout: 3 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", "1.1.1.1:53")
	if err != nil {
		return false
	}
	if err := conn.Close(); err != nil {
		slog.Error("error closing connection testing host network", "ERROR", err)
	}
	return true
}

// runFetchCycle fetches current service data, persists it, and fires any
// triggers for newly-down services. Split out of StartScheduler's select loop
// so it can run on its own goroutine — service checks can block for a while
// (slow endpoints, retries), and the select loop must stay free to service
// s.get/s.state/s.stop the whole time, or callers like GET/POST /api/schedule
// would hang until the fetch finishes.
func (s *Scheduler) runFetchCycle(ctx context.Context, db *sql.DB, cfgStore *config.ConfigStore, wasFailed bool, offlineSince time.Time, owedOffline time.Duration, pub Broadcaster) fetchResult {
	// owedOffline > 0 means a restored notice failed to send last cycle;
	// retry it before anything else. On failure keep it owed and carry on
	// with the fetch rather than returning, so a broken trigger can't halt
	// monitoring. Skipped while offlineSince is set: the host dropped again
	// before the notice went out, so the owed time rolls into the next
	// restored notice below instead.
	// one snapshot for the whole cycle so endpoints, Check and triggers agree
	cfg := cfgStore.Get()
	if owedOffline > 0 && offlineSince.IsZero() {
		if err := s.dispatcher.Send(ctx, restoredNotice(owedOffline)); handleSendErr(err) {
			slog.Error("failed to send restored notice", "ERROR", err)
		} else {
			owedOffline = 0
		}
	}
	data, err := s.scanner.GetServiceData(cfg)
	if err != nil {
		slog.Error("Failed fetching service data in scheduler", "error", err)
		// probe instead of defaulting offline to false, which would clear
		// offlineSince and log a false "host back online"
		online := hostOnline(ctx, s.endpoint)
		// Host came back but the fetch failed, so the restored notice below
		// won't run this cycle. StartScheduler clears offlineSince on
		// offline=false, so roll this outage into owedOffline or it's lost;
		// the owed retry at the top of the next cycle sends it.
		if online && !offlineSince.IsZero() {
			owedOffline += time.Since(offlineSince)
		}
		return fetchResult{hasFailed: wasFailed, offline: !online, owedOffline: owedOffline}
	}

	// Down services + no host network means the outage is ours, not theirs.
	// Skip persist/broadcast/send so the DB isn't filled with false downs;
	// the resulting gap in history marks the connectivity loss. hasFailed is
	// left as-is so a real outage is alerted on once the host is back.
	if len(data.DownServices) > 0 && !hostOnline(ctx, s.endpoint) {
		slog.Warn("services unreachable and host offline, skipping cycle")
		return fetchResult{hasFailed: wasFailed, offline: true, owedOffline: owedOffline}
	}

	// Past the guard the host is confirmed online. If it was offline coming
	// in, send the restored notice now so it lands before any alert/recovery
	// this cycle sends. The notice reports this outage plus any earlier
	// unreported ones; on failure the running total stays owed.
	if !offlineSince.IsZero() {
		total := owedOffline + time.Since(offlineSince)
		if err := s.dispatcher.Send(ctx, restoredNotice(total)); handleSendErr(err) {
			slog.Error("failed to send restored notice", "ERROR", err)
			owedOffline = total
		} else {
			owedOffline = 0
		}
	}

	if err := store.PersistCycle(db, data.AllServices, data.TlsData); err != nil {
		slog.Error("failed to persist fetch cycle in database", "error", err)
	}

	if pub != nil {
		broadcastLiveData(db, cfg, pub)
	}
	// Fire only for services that have failed enough scans in a row
	// (alert_after, default 2), so a stall that clears by the next scan
	// is recorded in history but never alerts.
	if confirmed := s.misses.Confirm(cfg, data.AllServices, data.DownServices); len(confirmed) > 0 {
		if err := s.dispatcher.Send(ctx, triggers.Message{
			Kind:     triggers.KindAlert,
			Title:    "Services are down",
			Body:     "",
			Services: confirmed,
		}); err != nil {
			slog.Error("error sending notification for failure", "ERROR", err)
			return fetchResult{hasFailed: handleSendErr(err), offline: !hostOnline(ctx, s.endpoint), owedOffline: owedOffline}
		}
		return fetchResult{hasFailed: true, offline: false, owedOffline: owedOffline}
	}
	// Down but not yet confirmed: hold the alert, and hold any recovery
	// notice too, since not everything is back up. hasFailed carries over
	// so an earlier alert still gets its recovery notice later.
	if len(data.DownServices) > 0 {
		for _, d := range data.DownServices {
			slog.Warn("service failed scan, waiting for confirmation before alerting",
				"service", d.ServiceName, "failed_scans", s.misses.Misses(d.ServiceName), "response", d.ServiceHTTPResponse)
		}
		return fetchResult{hasFailed: wasFailed, offline: false, owedOffline: owedOffline}
	}
	// Only fires on past errors with no new failures
	if wasFailed {
		if err := s.dispatcher.Send(ctx, triggers.Message{
			Kind:     triggers.KindClear,
			Title:    "Services have recovered",
			Body:     "All services are back online",
			Services: data.AllServices,
		}); err != nil {
			slog.Error("error sending notification for recovery", "ERROR", err)
			return fetchResult{hasFailed: handleSendErr(err), offline: !hostOnline(ctx, s.endpoint), owedOffline: owedOffline}
		}
	}

	slog.Info("Scheduler fetched service data successfully")
	return fetchResult{hasFailed: false, offline: false, owedOffline: owedOffline}
}

// broadcastLiveData pushes the freshly persisted state read back from the DB
// rather than the raw fetch result, so the payload matches what the REST
// endpoints return (formatted response times, inactive services, stored TLS).
func broadcastLiveData(db *sql.DB, cfg *config.Config, pub Broadcaster) {
	live, err := monitor.GetLiveData(db, cfg)
	if err != nil {
		slog.Error("failed to read live data for broadcast", "error", err)
		return
	}
	b, err := json.Marshal(live)
	if err != nil {
		slog.Error("failed to marshal service data for broadcast", "error", err)
		return
	}
	pub.Broadcast(b)
}

func (s *Scheduler) StartScheduler(db *sql.DB, Span int, Interval string) {
	slog.Info("Starting service data scheduler")

	dur := computeDuration(Span, Interval)
	timer := time.NewTimer(dur)
	fetching := false
	hasFailed := false
	var offlineSince time.Time
	var owedOffline time.Duration
	fetchDone := make(chan fetchResult, 1) // buffered goroutine never blocks on send
	// starts fetchCycle
	startFetch := func() {
		if fetching {
			slog.Info("Previous service data fetch still running, skipping this tick")
			return
		}
		fetching = true
		go func(wasFailed bool, offlineSince time.Time, owedOffline time.Duration) {
			fetchDone <- s.runFetchCycle(s.ctx, db, s.cfgStore, wasFailed, offlineSince, owedOffline, s.pub)
		}(hasFailed, offlineSince, owedOffline) // snapshot loop-owned state
	}

	for {
		select {
		case <-s.stop:
			utils.DrainTimer(timer)
			slog.Info("Scheduler stopped")
			return

		case upd := <-s.state:
			// update schedule parameters
			Span = upd.Span
			Interval = upd.Interval
			// compute new duration
			dur = computeDuration(Span, Interval)
			utils.DrainTimer(timer)
			timer.Reset(dur)
			slog.Info("Schedule updated", "span", Span, "interval", Interval)
		case req := <-s.get:
			req.res <- config.ScheduleState{Span: Span, Interval: Interval}
		case res := <-fetchDone:
			fetching = false
			hasFailed = res.hasFailed
			owedOffline = res.owedOffline
			switch {
			case res.offline && offlineSince.IsZero():
				offlineSince = time.Now()
				slog.Warn("host appears offline", "since", offlineSince)
			case !res.offline && !offlineSince.IsZero():
				timeOffline := time.Since(offlineSince)
				offlineSince = time.Time{}
				// restored notice is sent by runFetchCycle
				slog.Info("host back online", "down for", timeOffline)
			}
		case <-s.fire:
			utils.DrainTimer(timer)
			hasFailed = false
			startFetch()
			dur = computeDuration(Span, Interval)
			timer.Reset(dur)
		case <-timer.C:
			startFetch()
			dur = computeDuration(Span, Interval)
			timer.Reset(dur)
		}
	}
}

func (s *Scheduler) Update(state config.ScheduleState) bool {
	if state.Span < 1 || state.Span > 60 {
		return false
	}

	low := strings.ToLower(state.Interval)
	if len(low) == 0 {
		return false
	}

	first := low[0]
	if first != 's' && first != 'm' && first != 'h' {
		return false
	}

	st := config.ScheduleState{Span: state.Span, Interval: state.Interval}
	// On success the store subscriber registered in NewScheduler delivers
	// the change to the loop; only push directly if persisting failed.
	if err := s.cfgStore.Update(func(c *config.Config) error {
		_, err := config.UpdateConfigSchedule(c, st)
		return err
	}); err != nil {
		slog.Error("Failed to persist schedule to config", "error", err)
		s.Reschedule(st)
	}

	return true
}

func (s *Scheduler) Fire() {
	s.fire <- struct{}{}
}

func (s *Scheduler) Get() config.ScheduleState {
	res := make(chan config.ScheduleState)
	s.get <- GetState{res: res}
	return <-res
}

func (s *Scheduler) Stop() {
	s.cancel()
	close(s.stop)
}
