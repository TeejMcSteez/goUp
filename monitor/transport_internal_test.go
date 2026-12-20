package monitor

import (
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"goUp/config"
)

// freezableProxy forwards TCP to target. Freeze makes every connection open
// at that moment go silent in both directions without closing, the way a
// tunnel or NAT path that changed between scans looks to the client.
// Connections accepted afterwards forward normally.
type freezableProxy struct {
	ln       net.Listener
	target   string
	accepted atomic.Int32
	mu       sync.Mutex
	conns    []*atomic.Bool
}

func newFreezableProxy(t *testing.T, target string) *freezableProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &freezableProxy{ln: ln, target: target}
	t.Cleanup(func() { _ = ln.Close() })
	go p.serve()
	return p
}

func (p *freezableProxy) serve() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.accepted.Add(1)
		up, err := net.Dial("tcp", p.target)
		if err != nil {
			_ = c.Close()
			continue
		}
		frozen := &atomic.Bool{}
		p.mu.Lock()
		p.conns = append(p.conns, frozen)
		p.mu.Unlock()
		go pipe(up, c, frozen)
		go pipe(c, up, frozen)
	}
}

// pipe copies src to dst, dropping bytes while frozen is set.
func pipe(dst, src net.Conn, frozen *atomic.Bool) {
	defer func() { _ = dst.Close() }()
	buf := make([]byte, 32*1024)
	for {
		n, err := src.Read(buf)
		if n > 0 && !frozen.Load() {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (p *freezableProxy) Freeze() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, f := range p.conns {
		f.Store(true)
	}
}

// h2Client returns a client over newTransport that trusts srv's certificate.
func h2Client(srv *httptest.Server, tt transportTimeouts, timeout time.Duration) *http.Client {
	tr := newTransport(false, tt)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	tr.TLSClientConfig.RootCAs = pool
	return &http.Client{Transport: tr, Timeout: timeout}
}

func getOK(t *testing.T, c *http.Client, url string) *http.Response {
	t.Helper()
	res, err := c.Get(url)
	if err != nil {
		return &http.Response{StatusCode: 0, Status: err.Error(), Body: io.NopCloser(nil)}
	}
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	return res
}

func newH2Server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

// The verifying transport must still speak HTTP/2: the custom dialer would
// otherwise switch it to HTTP/1.1 silently.
func TestTransportKeepsHTTP2(t *testing.T) {
	srv := newH2Server(t)
	res := getOK(t, h2Client(srv, defaultTimeouts, 5*time.Second), srv.URL)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("request failed: %s", res.Status)
	}
	if res.ProtoMajor != 2 {
		t.Errorf("got HTTP/%d, want HTTP/2", res.ProtoMajor)
	}
}

func TestProductionTransportsSetPhaseTimeouts(t *testing.T) {
	for name, c := range map[string]*http.Client{"verifying": httpClient, "insecure": insecureHTTPClient} {
		tr := c.Transport.(*http.Transport)
		if tr.DialContext == nil {
			t.Errorf("%s: no dial timeout", name)
		}
		if tr.TLSHandshakeTimeout != defaultTimeouts.tlsHandshake {
			t.Errorf("%s: TLSHandshakeTimeout = %v", name, tr.TLSHandshakeTimeout)
		}
		if tr.HTTP2 == nil || tr.HTTP2.SendPingTimeout <= 0 || tr.HTTP2.PingTimeout <= 0 {
			t.Errorf("%s: HTTP/2 health pings not configured: %+v", name, tr.HTTP2)
		}
		if c.Timeout != clientTimeout {
			t.Errorf("%s: client Timeout = %v", name, c.Timeout)
		}
	}
	if !httpClient.Transport.(*http.Transport).ForceAttemptHTTP2 {
		t.Error("verifying transport lost HTTP/2")
	}
	if !insecureHTTPClient.Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify {
		t.Error("insecure transport verifies certificates")
	}
}

// A pooled HTTP/2 connection that dies quietly between scans must be noticed
// by the health ping and dropped, so the next check dials a fresh
// connection instead of hanging on the dead one until the client timeout.
// The control case shows that same next check failing with pings off.
func TestDeadHTTP2ConnectionIsDroppedBeforeNextCheck(t *testing.T) {
	fast := transportTimeouts{dial: time.Second, tlsHandshake: time.Second, pingAfter: 150 * time.Millisecond, pingTimeout: 150 * time.Millisecond}
	noPing := transportTimeouts{dial: time.Second, tlsHandshake: time.Second}

	for _, tc := range []struct {
		name    string
		tt      transportTimeouts
		wantOK  bool
		wantNew bool
	}{
		{"pings drop the dead connection", fast, true, true},
		{"without pings the check hangs", noPing, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newH2Server(t)
			proxy := newFreezableProxy(t, srv.Listener.Addr().String())
			client := h2Client(srv, tc.tt, time.Second)
			url := "https://" + proxy.ln.Addr().String() + "/"

			if res := getOK(t, client, url); res.StatusCode != http.StatusOK || res.ProtoMajor != 2 {
				t.Fatalf("first check: status %q proto %d", res.Status, res.ProtoMajor)
			}
			proxy.Freeze()
			time.Sleep(600 * time.Millisecond) // the gap between scans

			res := getOK(t, client, url)
			if got := res.StatusCode == http.StatusOK; got != tc.wantOK {
				t.Fatalf("second check ok = %v (%s), want %v", got, res.Status, tc.wantOK)
			}
			if gotNew := proxy.accepted.Load() > 1; gotNew != tc.wantNew {
				t.Errorf("new connection dialed = %v, want %v", gotNew, tc.wantNew)
			}
		})
	}
}

// Retries wait retryDelay before each attempt, so a retry doesn't land on
// the same stall that failed the first try.
func TestErrorRetryPausesBetweenAttempts(t *testing.T) {
	prev := retryDelay
	retryDelay = 150 * time.Millisecond
	t.Cleanup(func() { retryDelay = prev })

	var mu sync.Mutex
	var hits []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, time.Now())
		n := len(hits)
		mu.Unlock()
		if n < 3 {
			// drop the connection without a response: a network error
			hj, _ := w.(http.Hijacker)
			c, _, _ := hj.Hijack()
			_ = c.Close()
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	retries := 2
	svc := config.Service{Name: "flaky", URL: srv.URL, Retry_Requests: &retries}
	s := &Scanner{client: srv.Client(), insecure: srv.Client()}

	res, err := s.do(svc)
	if err == nil {
		t.Fatal("first attempt should fail")
	}
	res, err = s.ErrorRetry(svc, err)
	if err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	_ = res.Body.Close()

	mu.Lock()
	defer mu.Unlock()
	if len(hits) != 3 {
		t.Fatalf("got %d attempts, want 3", len(hits))
	}
	for i := 1; i < len(hits); i++ {
		if gap := hits[i].Sub(hits[i-1]); gap < retryDelay {
			t.Errorf("attempt %d came %v after the previous one, want at least %v", i+1, gap, retryDelay)
		}
	}
}

// With no retries configured the error comes straight back, with no pause.
func TestErrorRetryWithoutRetriesReturnsAtOnce(t *testing.T) {
	prev := retryDelay
	retryDelay = time.Hour
	t.Cleanup(func() { retryDelay = prev })

	want := errors.New("boom")
	start := time.Now()
	if _, err := NewScanner().ErrorRetry(config.Service{Name: "x", URL: "http://x"}, want); !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
	if time.Since(start) > time.Second {
		t.Error("ErrorRetry paused with no retries configured")
	}
}
