package server

import (
	"context"
	"encoding/json"
	"goUp/config"
	"goUp/share"
	"goUp/store"
	"goUp/types"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestRedactLivePayload(t *testing.T) {
	in, _ := json.Marshal(types.ServiceResponse{
		AllServices:  []types.ServiceData{{ServiceName: "a", ServiceAPIResponse: "secret"}},
		DownServices: []types.ServiceData{{ServiceName: "a", ServiceAPIResponse: "secret"}},
	})
	out := redactLivePayload(in)
	if out == nil || strings.Contains(string(out), "secret") {
		t.Fatalf("API response not redacted: %s", out)
	}

	notice := []byte(`{"message": "configuration updated"}`)
	if got := redactLivePayload(notice); string(got) != string(notice) {
		t.Fatalf("non-live message changed: %s", got)
	}
}

// shareTestServer serves ShareRoute with one share link configured.
func shareTestServer(t *testing.T) (*httptest.Server, *config.ConfigStore, *share.Store, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "share.db")
	cfgPath := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(cfgPath, []byte("db_path: "+dbPath+"\nschedule:\n  span: 60\n  interval: seconds\nservices:\n  test_service:\n    url: http://example.com\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfgStore := config.NewConfigStore(cfgPath)
	if err := cfgStore.LoadFromFile(); err != nil {
		t.Fatalf("load config: %v", err)
	}
	shares, err := share.Open(filepath.Join(t.TempDir(), "share.db"))
	if err != nil {
		t.Fatalf("open share db: %v", err)
	}
	link, err := shares.Create(context.Background(), "test")
	if err != nil {
		t.Fatalf("add share link: %v", err)
	}
	db, err := store.InitDB(cfgStore.Get())
	if err != nil {
		t.Fatalf("init db: %v", err)
	}
	hub := NewHub()
	go hub.Run()
	s := &Server{db: db, hub: hub, cfgStore: cfgStore, shares: shares}
	ts := httptest.NewServer(http.HandlerFunc(s.ShareRoute))
	t.Cleanup(func() {
		ts.Close()
		_ = db.Close()
		_ = shares.Close()
	})
	return ts, cfgStore, shares, link.Token
}

func TestShareRoute_UnknownTokenIs404(t *testing.T) {
	ts, _, _, _ := shareTestServer(t)
	res, err := http.Get(ts.URL + "/share/not-a-token/")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("want 404, got %d", res.StatusCode)
	}
}

func TestShareWs_ReadOnly(t *testing.T) {
	ts, cfgStore, shares, token := shareTestServer(t)
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/share/" + token + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := conn.ReadMessage(); err != nil { // live data seed
		t.Fatalf("read seed: %v", err)
	}

	// Writes are refused.
	for _, req := range []string{
		`{"id":1,"type":"fire"}`,
		`{"id":2,"type":"ServiceUpsert","updateParams":{"name":"x","newService":{"URL":"http://x"}}}`,
	} {
		_, b := request(t, conn, req)
		if !strings.Contains(string(b), "read-only") {
			t.Fatalf("%s: want read-only error, got %s", req, b)
		}
	}
	if _, ok := cfgStore.Get().Services["x"]; ok {
		t.Fatal("share link must not be able to add a service")
	}

	// Reads still work.
	_, b := request(t, conn, `{"id":3,"type":"uptime","uptimeParams":{"range":"day"}}`)
	if strings.Contains(string(b), `"error"`) {
		t.Fatalf("uptime read failed: %s", b)
	}

	// Revoking the link cuts the connection off.
	if _, err := shares.Revoke(context.Background(), token); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"id":4,"type":"live"}`))
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, b, err := conn.ReadMessage(); err == nil {
		t.Fatalf("revoked link still got a reply: %s", b)
	}
}

func TestShareApi_CreateListRevoke(t *testing.T) {
	shares, err := share.Open(filepath.Join(t.TempDir(), "share.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = shares.Close() }()
	s := &Server{shares: shares}
	call := func(method, target, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ShareApi(w, httptest.NewRequest(method, target, strings.NewReader(body)))
		return w
	}

	w := call(http.MethodPost, "/api/share", `{"name":"phone"}`)
	var created share.Link
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &created) != nil || created.Name != "phone" {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var links []share.Link
	if w := call(http.MethodGet, "/api/share", ""); json.Unmarshal(w.Body.Bytes(), &links) != nil || len(links) != 1 {
		t.Fatalf("list: %s", w.Body)
	}
	if w := call(http.MethodDelete, "/api/share?token="+created.Token, ""); w.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", w.Code, w.Body)
	}
	if w := call(http.MethodDelete, "/api/share?token="+created.Token, ""); w.Code != http.StatusNotFound {
		t.Fatalf("second revoke: want 404, got %d", w.Code)
	}
	if w := call(http.MethodGet, "/api/share", ""); strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("list after revoke: want [], got %s", w.Body)
	}
}
