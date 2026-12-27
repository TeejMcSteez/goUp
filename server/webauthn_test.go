package server

import (
	"encoding/json"
	"goUp/config"
	"goUp/store"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

/*
 * TODO:
 *
 * STILL MISSING tests for register/login, including passkey verifiction, and clone detection
 * To test these I would need to use something like . . .
 * https://github.com/descope/virtualwebauthn as a test-only dep. to actuate passkey auth
 *
 */

// newTestAuth returns a WebAuthn with one registered user and the routes it
// serves. "/api/test" stands in for the app's protected handlers.
func newTestAuth(t *testing.T) (*WebAuthn, http.Handler, int64) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "auth.db")
	db, err := store.InitDB(&config.Config{Database_Location: &dbPath})
	if err != nil {
		t.Fatalf("init db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	token, err := store.CreateReferral(t.Context(), db, nil, store.ReferralTTL)
	if err != nil {
		t.Fatalf("create referral: %v", err)
	}
	// The credential is never verified, sessions are seeded by signedIn.
	user := store.NewUser("tester")
	if err := store.RegisterUser(t.Context(), db, token, user, &webauthn.Credential{ID: []byte("test")}); err != nil {
		t.Fatalf("register user: %v", err)
	}

	a := &WebAuthn{
		DB: db,
		UI: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("ui " + r.URL.Path))
		}),
		Origin: defaultOrigin,
	}
	if err := a.setup(); err != nil {
		t.Fatalf("setup: %v", err)
	}
	routes := a.routes(map[string]func(http.ResponseWriter, *http.Request){
		"/api/test": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("protected"))
		},
	})
	return a, routes, user.ID
}

// signedIn returns a session cookie for userID, skipping the passkey ceremony.
func signedIn(a *WebAuthn, userID int64) *http.Cookie {
	return &http.Cookie{Name: sessionCookie, Value: a.sessions.put(userID)}
}

func serve(h http.Handler, method, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAuth_ProtectedRoutes(t *testing.T) {
	a, routes, userID := newTestAuth(t)

	expired := signedIn(a, userID)
	a.sessions.entries[expired.Value] = expiringEntry[int64]{value: userID, expires: time.Now().Add(-time.Second)}
	// a ceremony id must not be accepted as a session
	ceremonyID := a.ceremonies.put(ceremony{})

	rejected := map[string]*http.Cookie{
		"no cookie":       nil,
		"empty cookie":    {Name: sessionCookie, Value: ""},
		"unknown session": {Name: sessionCookie, Value: "made-up"},
		"expired session": expired,
		"ceremony id":     {Name: sessionCookie, Value: ceremonyID},
	}
	endpoints := []struct {
		method, path string
		want         int // when signed in
	}{
		{http.MethodGet, "/api/test", http.StatusOK},
		{http.MethodGet, "/api/auth/session", http.StatusNoContent},
		{http.MethodPost, "/api/auth/referral", http.StatusOK},
	}
	for _, e := range endpoints {
		for name, cookie := range rejected {
			t.Run(e.path+"/"+name, func(t *testing.T) {
				w := serve(routes, e.method, e.path, cookie)
				if w.Code != http.StatusUnauthorized {
					t.Errorf("got %d, want 401", w.Code)
				}
				if strings.Contains(w.Body.String(), "protected") {
					t.Error("protected handler ran without a session")
				}
			})
		}
		t.Run(e.path+"/signed in", func(t *testing.T) {
			if w := serve(routes, e.method, e.path, signedIn(a, userID)); w.Code != e.want {
				t.Errorf("got %d, want %d: %s", w.Code, e.want, w.Body)
			}
		})
	}
}

func TestAuth_UI(t *testing.T) {
	a, routes, userID := newTestAuth(t)

	w := serve(routes, http.MethodGet, "/", nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
		t.Errorf("signed out /: got %d to %q, want 303 to /login", w.Code, w.Header().Get("Location"))
	}
	if w := serve(routes, http.MethodGet, "/", signedIn(a, userID)); w.Code != http.StatusOK || w.Body.String() != "ui /" {
		t.Errorf("signed in /: got %d %q, want the UI", w.Code, w.Body)
	}
	// public: client side routes render index.html, static files are untouched
	for path, want := range map[string]string{
		"/login":         "ui /",
		"/signup":        "ui /",
		"/assets/app.js": "ui /assets/app.js",
	} {
		if w := serve(routes, http.MethodGet, path, nil); w.Code != http.StatusOK || w.Body.String() != want {
			t.Errorf("signed out %s: got %d %q, want 200 %q", path, w.Code, w.Body, want)
		}
	}
}

func TestAuth_CreateReferral(t *testing.T) {
	a, routes, userID := newTestAuth(t)

	w := serve(routes, http.MethodPost, "/api/auth/referral", signedIn(a, userID))
	if w.Code != http.StatusOK {
		t.Fatalf("got %d, want 200: %s", w.Code, w.Body)
	}
	var body struct {
		Link      string    `json:"link"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	token, ok := strings.CutPrefix(body.Link, store.ReferralLink(defaultOrigin, ""))
	if !ok {
		t.Fatalf("unexpected link %q", body.Link)
	}
	if err := store.CheckReferral(t.Context(), a.DB, token); err != nil {
		t.Errorf("returned referral is not usable: %v", err)
	}
	if !body.ExpiresAt.After(time.Now()) {
		t.Errorf("referral already expired at %v", body.ExpiresAt)
	}
	var createdBy int64
	if err := a.DB.QueryRow(`SELECT created_by FROM referrals WHERE created_by IS NOT NULL`).Scan(&createdBy); err != nil {
		t.Fatalf("read creator: %v", err)
	}
	if createdBy != userID {
		t.Errorf("created_by = %d, want %d", createdBy, userID)
	}
}
