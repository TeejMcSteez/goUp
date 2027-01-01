package server

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"goUp/store"
	"goUp/types"

	"github.com/gorilla/websocket"
)

func TestWsPlotRt_Streams(t *testing.T) {
	conn, cfgStore := dialTestWs(t)
	db, err := store.InitDB(cfgStore.Get())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	const base = 1_700_000_000
	const samples = 2*plotPageSize + 10
	data := make([]types.ServiceData, samples)
	for i := range data {
		data[i] = types.ServiceData{
			ServiceName:         "svc",
			ServiceResponseTime: int64(time.Millisecond),
			Timestamp:           time.Unix(int64(base+i), 0),
		}
	}
	if err := store.PersistCycle(db, data, nil); err != nil {
		t.Fatal(err)
	}

	// plot reads one stream to its closing JSON reply
	plot := func(id uint32, from, to int) (frames, rows int, end wsReply) {
		t.Helper()
		req := fmt.Sprintf(`{"id":%d,"type":"plotRt","plotRt":{"from":%d,"to":%d}}`, id, from, to)
		typ, b := request(t, conn, req)
		for typ == websocket.BinaryMessage {
			if got := binary.LittleEndian.Uint32(b); got != id {
				t.Fatalf("frame id = %d, want %d", got, id)
			}
			f, err := DecodeFrame(b[4:])
			if err != nil {
				t.Fatal(err)
			}
			if f.Seq != uint32(frames) {
				t.Errorf("seq = %d, want %d", f.Seq, frames)
			}
			frames++
			rows += len(f.Ts)
			if typ, b, err = conn.ReadMessage(); err != nil {
				t.Fatal(err)
			}
		}
		if err := json.Unmarshal(b, &end); err != nil {
			t.Fatal(err)
		}
		if end.ID != id || end.Type != plotRt {
			t.Fatalf("unexpected closing reply %s", b)
		}
		return frames, rows, end
	}

	frames, rows, end := plot(1, base, base+samples)
	if frames != 3 || rows != samples || string(end.Data) != `{"frames":3}` || end.Error != "" {
		t.Errorf("got %d frames, %d rows, end %+v", frames, rows, end)
	}
	if frames, _, end := plot(2, 1, 2); frames != 0 || string(end.Data) != `{"frames":0}` {
		t.Errorf("empty range: %d frames, end %+v", frames, end)
	}
	if _, _, end := plot(3, base+1, base); end.Error == "" {
		t.Error("reversed range: want an error")
	}
}
