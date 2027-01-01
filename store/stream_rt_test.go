package store_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"goUp/config"
	"goUp/store"
	"goUp/types"
)

func TestStreamRt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stream.db")
	db, err := store.InitDB(&config.Config{Database_Location: &path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	const base = 1_700_000_000
	// Non-UTC offset and fractional seconds, as the scheduler writes them
	zone := time.FixedZone("test", -5*60*60)
	insert := func(sec int, failed bool) {
		t.Helper()
		if err := store.InsertData(db, types.ServiceData{
			ServiceName:         "svc",
			ServiceResponseTime: int64(time.Duration(sec+1) * time.Millisecond),
			Timestamp:           time.Unix(int64(base+sec), 123456789).In(zone),
			Error:               failed,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 10 {
		insert(i, false)
	}
	insert(5, true) // failed checks are not plotted

	// Seconds 2..8 inclusive, 3 per page
	from, to := time.Unix(base+2, 0), time.Unix(base+8, 0)
	var got []uint32
	var sizes []int
	err = store.StreamRt(t.Context(), db, from, to, 3, func(p types.ResponseTimePayload) error {
		// Deadlocks on the single connection if the page query is still open
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		if err := db.PingContext(ctx); err != nil {
			t.Fatalf("database blocked during emit: %v", err)
		}
		wantTyp := types.FrameAppend
		if len(sizes) == 0 {
			wantTyp = types.FrameSnapshot
		}
		if p.Typ != wantTyp || p.Seq != uint32(len(sizes)) {
			t.Errorf("payload %d: typ %d seq %d", len(sizes), p.Typ, p.Seq)
		}
		for i, ts := range p.Ts {
			if want := (ts - base + 1) * 1000; p.Cols[0][i] != want {
				t.Errorf("value at %d = %d, want %d", ts, p.Cols[0][i], want)
			}
		}
		sizes = append(sizes, len(p.Ts))
		got = append(got, p.Ts...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sizes) != 3 || len(got) != 7 {
		t.Fatalf("page sizes %v, want [3 3 1]", sizes)
	}
	for i, ts := range got {
		if ts != uint32(base+2+i) {
			t.Errorf("ts[%d] = %d, want %d", i, ts, base+2+i)
		}
	}

	stop := errors.New("stop")
	calls := 0
	err = store.StreamRt(t.Context(), db, from, to, 3, func(types.ResponseTimePayload) error {
		calls++
		return stop
	})
	if !errors.Is(err, stop) || calls != 1 {
		t.Errorf("emit error: got %v after %d calls", err, calls)
	}
}
