package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func authTestHandler(t *testing.T) (http.Handler, *adminAuth) {
	t.Helper()
	a, err := newAdminAuth("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	return a.wrap(ok), a
}

func do(h http.Handler, method, target string, body url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	var req *http.Request
	if body != nil {
		req = httptest.NewRequest(method, target, strings.NewReader(body.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestAdminAuth_Off(t *testing.T) {
	a, err := newAdminAuth("")
	if err != nil || a != nil {
		t.Fatalf("empty password should turn auth off, got %v %v", a, err)
	}
}

func TestAdminAuth_Flow(t *testing.T) {
	h, _ := authTestHandler(t)

	if w := do(h, "GET", "/api/config", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("api without session: want 401, got %d", w.Code)
	}
	if w := do(h, "GET", "/", nil); w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/login") {
		t.Fatalf("page without session: want redirect to login, got %d %s", w.Code, w.Header().Get("Location"))
	}
	for _, p := range []string{"/share/abc/", "/assets/x.js", "/health"} {
		if w := do(h, "GET", p, nil); w.Code != http.StatusOK {
			t.Fatalf("%s should stay public, got %d", p, w.Code)
		}
	}

	if w := do(h, "POST", "/login", url.Values{"password": {"nope"}}); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: want 401, got %d", w.Code)
	}
	w := do(h, "POST", "/login", url.Values{"password": {"hunter2"}, "next": {"//evil.example"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("login: want redirect to /, got %d %s", w.Code, w.Header().Get("Location"))
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("want a session cookie, got %v", cookies)
	}
	if w := do(h, "GET", "/api/config", nil, cookies[0]); w.Code != http.StatusOK {
		t.Fatalf("api with session: want 200, got %d", w.Code)
	}

	forged := *cookies[0]
	forged.Value = forged.Value[:len(forged.Value)-2] + "AA"
	if w := do(h, "GET", "/api/config", nil, &forged); w.Code != http.StatusUnauthorized {
		t.Fatalf("tampered cookie: want 401, got %d", w.Code)
	}
}

func TestAdminAuth_SessionExpires(t *testing.T) {
	h, a := authTestHandler(t)
	w := do(h, "POST", "/login", url.Values{"password": {"hunter2"}})
	c := w.Result().Cookies()[0]
	a.now = func() time.Time { return time.Now().Add(sessionTTL + time.Minute) }
	if w := do(h, "GET", "/api/config", nil, c); w.Code != http.StatusUnauthorized {
		t.Fatalf("expired session: want 401, got %d", w.Code)
	}
}

func TestAdminAuth_Lockout(t *testing.T) {
	h, _ := authTestHandler(t)
	for range maxFailures {
		do(h, "POST", "/login", url.Values{"password": {"nope"}})
	}
	if w := do(h, "POST", "/login", url.Values{"password": {"hunter2"}}); w.Code != http.StatusTooManyRequests {
		t.Fatalf("after %d failures: want 429 even with the right password, got %d", maxFailures, w.Code)
	}
}
