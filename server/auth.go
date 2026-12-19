package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Optional admin login (issue #125 follow-up, proof of concept).
//
// With no password configured GoUp behaves as before: the admin UI and API
// are open to anyone who can reach :8101. With one set (GOUP_ADMIN_PASSWORD),
// every admin route needs a session cookie from /login. Share links
// (/share/...), the built assets they load, /login and /health stay open.
//
// Sessions are HMAC-signed expiry times with a key made at startup, so a
// restart signs everyone out. That keeps it stateless and dependency free.

const (
	sessionCookie = "goup_session"
	sessionTTL    = 7 * 24 * time.Hour
	// After maxFailures wrong passwords within failWindow, logins are
	// refused until the window passes.
	maxFailures = 5
	failWindow  = time.Minute
)

type adminAuth struct {
	pwHash [32]byte
	key    []byte
	now    func() time.Time

	mu       sync.Mutex
	failures []time.Time
}

// newAdminAuth returns nil when password is empty, meaning auth is off.
func newAdminAuth(password string) (*adminAuth, error) {
	if password == "" {
		return nil, nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return &adminAuth{pwHash: sha256.Sum256([]byte(password)), key: key, now: time.Now}, nil
}

// publicPath reports whether a route is reachable without logging in.
func publicPath(p string) bool {
	switch {
	case p == "/login", p == "/logout", p == "/health":
		return true
	case strings.HasPrefix(p, "/share/"), strings.HasPrefix(p, "/assets/"):
		return true
	}
	return false
}

func (a *adminAuth) sign(exp int64) string {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(exp))
	mac := hmac.New(sha256.New, a.key)
	mac.Write(b)
	return base64.RawURLEncoding.EncodeToString(append(b, mac.Sum(nil)...))
}

func (a *adminAuth) validSession(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || len(raw) != 8+sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, a.key)
	mac.Write(raw[:8])
	if !hmac.Equal(mac.Sum(nil), raw[8:]) {
		return false
	}
	exp := int64(binary.BigEndian.Uint64(raw[:8]))
	return a.now().Unix() < exp
}

func (a *adminAuth) checkPassword(pw string) bool {
	h := sha256.Sum256([]byte(pw))
	return subtle.ConstantTimeCompare(h[:], a.pwHash[:]) == 1
}

// lockedOut records nothing; it reports whether too many recent failures
// mean this attempt should be refused outright.
func (a *adminAuth) lockedOut() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cutoff := a.now().Add(-failWindow)
	kept := a.failures[:0]
	for _, t := range a.failures {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	a.failures = kept
	return len(a.failures) >= maxFailures
}

func (a *adminAuth) recordFailure() {
	a.mu.Lock()
	a.failures = append(a.failures, a.now())
	a.mu.Unlock()
}

func secureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// wrap guards next with the login check.
func (a *adminAuth) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			a.handleLogin(w, r)
			return
		case "/logout":
			http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if publicPath(r.URL.Path) || a.validSession(r) {
			next.ServeHTTP(w, r)
			return
		}
		// API and websocket callers get a plain 401; people get the form.
		if strings.HasPrefix(r.URL.Path, "/api") || r.URL.Path == "/ws" || strings.HasPrefix(r.URL.Path, "/swagger") {
			http.Error(w, "login required", http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
	})
}

// safeNext keeps the post-login redirect on this site.
func safeNext(n string) string {
	if n == "" || !strings.HasPrefix(n, "/") || strings.HasPrefix(n, "//") || strings.Contains(n, `\`) {
		return "/"
	}
	return n
}

var loginPage = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>GoUp login</title>
<style>
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#0f172a;color:#e5e7eb;font-family:Inter,system-ui,sans-serif}
form{background:#1a1a1a;border:1px solid #27272a;border-radius:16px;padding:28px;width:min(340px,90vw);display:flex;flex-direction:column;gap:12px}
h1{margin:0 0 4px;font-size:22px;color:#38bdf8}
label{font-size:14px;color:#9ca3af}
input{padding:10px 12px;border-radius:8px;border:1px solid #3f3f46;background:#27272a;color:#e5e7eb;font-size:16px}
button{padding:10px;border-radius:8px;border:1px solid #38bdf8;background:#38bdf8;color:#0f172a;font-weight:600;font-size:16px;cursor:pointer}
p{margin:0;color:#f87171;font-size:14px}
</style></head><body>
<form method="post" action="/login">
<h1>GoUp</h1>
<label for="pw">Admin password</label>
<input id="pw" name="password" type="password" autocomplete="current-password" autofocus required>
<input type="hidden" name="next" value="{{.Next}}">
{{if .Error}}<p role="alert">{{.Error}}</p>{{end}}
<button type="submit">Log in</button>
</form></body></html>`))

func (a *adminAuth) renderLogin(w http.ResponseWriter, status int, next, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := loginPage.Execute(w, struct{ Next, Error string }{next, msg}); err != nil {
		slog.Error("failed to render login page", "error", err)
	}
}

func (a *adminAuth) handleLogin(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if a.validSession(r) {
			http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
			return
		}
		a.renderLogin(w, http.StatusOK, safeNext(r.URL.Query().Get("next")), "")
	case http.MethodPost:
		next := safeNext(r.PostFormValue("next"))
		if a.lockedOut() {
			a.renderLogin(w, http.StatusTooManyRequests, next, "Too many attempts. Try again in a minute.")
			return
		}
		if !a.checkPassword(r.PostFormValue("password")) {
			a.recordFailure()
			slog.Warn("failed admin login", "remote", r.RemoteAddr)
			a.renderLogin(w, http.StatusUnauthorized, next, "Wrong password.")
			return
		}
		exp := a.now().Add(sessionTTL)
		http.SetCookie(w, &http.Cookie{
			Name: sessionCookie, Value: a.sign(exp.Unix()), Path: "/", Expires: exp,
			HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: secureRequest(r),
		})
		http.Redirect(w, r, next, http.StatusSeeOther)
	default:
		http.Error(w, "Invalid method", http.StatusMethodNotAllowed)
	}
}
