package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"goUp/store"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	defaultOrigin = "http://localhost:8101"

	sessionCookie  = "goup_session"
	ceremonyCookie = "goup_ceremony"

	sessionTTL  = 24 * time.Hour
	ceremonyTTL = 5 * time.Minute

	maxAuthBody    = 64 << 10
	maxUserNameLen = 64
)

// WebAuthn serves the app with every handler gated behind a passkey login.
type WebAuthn struct {
	DB *sql.DB
	// UI serves the frontend. Its static files are public, since the login
	// and sign-up pages need them, but "/" requires a session.
	UI http.Handler
	// Origin is the URL users open the app at, e.g. "https://goup.example.com".
	// Passkeys are bound to its hostname, which can't be an IP address.
	Origin string

	wa         *webauthn.WebAuthn
	secure     bool // Origin is https, so cookies can require it
	sessions   *expiringStore[int64]
	ceremonies *expiringStore[ceremony]
}

// ceremony is the server side state between the begin and finish step of a
// registration or login.
type ceremony struct {
	session webauthn.SessionData
	// only set for registrations
	user  *store.User
	token string
}

// Start serves handlers to signed in users only. Blocks until the server fails.
func (a *WebAuthn) Start(handlers map[string]func(http.ResponseWriter, *http.Request)) error {
	if err := a.setup(); err != nil {
		slog.Error("failed to set up passkey authentication", "ERROR", err)
		return err
	}

	server := &http.Server{
		Addr:           ":8101",
		Handler:        a.routes(handlers),
		MaxHeaderBytes: 1 << 20,
	}

	slog.Info("Starting passkey gated server", "address", a.Origin)
	if err := server.ListenAndServe(); err != nil {
		slog.Error("failed to start auth server", "ERROR", err)
		return err
	}

	return nil
}

// routes gates handlers behind a session and adds the auth endpoints and UI.
// setup must have been called.
func (a *WebAuthn) routes(handlers map[string]func(http.ResponseWriter, *http.Request)) http.Handler {
	mux := http.NewServeMux()
	for h, f := range handlers {
		mux.HandleFunc(h, a.requireAuth(f))
	}
	mux.HandleFunc("GET /api/auth/session", a.requireAuth(a.handleSession))
	mux.HandleFunc("POST /api/auth/referral", a.requireAuth(a.handleCreateReferral))
	// public, these are how a session is obtained
	mux.HandleFunc("POST /api/auth/register/begin", a.handleRegisterBegin)
	mux.HandleFunc("POST /api/auth/register/finish", a.handleRegisterFinish)
	mux.HandleFunc("POST /api/auth/login/begin", a.handleLoginBegin)
	mux.HandleFunc("POST /api/auth/login/finish", a.handleLoginFinish)
	mux.HandleFunc("/", a.serveUI)
	return mux
}

func (a *WebAuthn) setup() error {
	origin, err := url.Parse(a.Origin)
	if err != nil {
		return fmt.Errorf("invalid origin %q: %w", a.Origin, err)
	}
	// a path or an empty port means the URL is mangled, e.g. has two schemes
	if (origin.Scheme != "http" && origin.Scheme != "https") || origin.Hostname() == "" ||
		strings.Trim(origin.Path, "/") != "" || strings.HasSuffix(origin.Host, ":") {
		return fmt.Errorf("invalid origin %q: must look like https://goup.example.com", a.Origin)
	}
	a.Origin = origin.Scheme + "://" + origin.Host
	a.secure = origin.Scheme == "https"

	a.wa, err = webauthn.New(&webauthn.Config{
		RPDisplayName: "GoUp",
		RPID:          origin.Hostname(),
		RPOrigins:     []string{a.Origin},
		// The passkey is the only factor, so it has to be discoverable (there
		// is no username to type) and verify the user (PIN or biometrics).
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationRequired,
		},
	})
	if err != nil {
		return fmt.Errorf("failed to create webauthn config: %w", err)
	}
	a.sessions = newExpiringStore[int64](sessionTTL)
	a.ceremonies = newExpiringStore[ceremony](ceremonyTTL)

	return a.bootstrap()
}

// bootstrap logs a referral link while there are no users, as nobody could
// sign in to create one otherwise.
func (a *WebAuthn) bootstrap() error {
	ctx := context.Background()
	users, err := store.CountUsers(ctx, a.DB)
	if err != nil {
		return fmt.Errorf("failed to count users: %w", err)
	}
	if users > 0 {
		return nil
	}
	token, err := store.CreateReferral(ctx, a.DB, nil, store.ReferralTTL)
	if err != nil {
		return fmt.Errorf("failed to create first referral link: %w", err)
	}
	slog.Info("No users exist yet, open this one time link to register the first one", "link", store.ReferralLink(a.Origin, token), "valid_for", store.ReferralTTL)
	return nil
}

// currentUser returns the id of the signed in user.
func (a *WebAuthn) currentUser(r *http.Request) (int64, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return 0, false
	}
	return a.sessions.get(cookie.Value)
}

func (a *WebAuthn) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := a.currentUser(r); !ok {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (a *WebAuthn) serveUI(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/":
		if _, ok := a.currentUser(r); !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
	case "/login", "/signup":
		// client side routes, both are rendered by index.html
		r = r.Clone(r.Context())
		r.URL.Path = "/"
	}
	a.UI.ServeHTTP(w, r)
}

// handleSession lets the frontend tell an expired session from a server that
// is down, requireAuth has already answered 401 without one.
func (a *WebAuthn) handleSession(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func (a *WebAuthn) handleCreateReferral(w http.ResponseWriter, r *http.Request) {
	userID, ok := a.currentUser(r)
	if !ok {
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}
	token, err := store.CreateReferral(r.Context(), a.DB, &userID, store.ReferralTTL)
	if err != nil {
		slog.Error("failed to create referral", "ERROR", err)
		http.Error(w, "failed to create referral link", http.StatusInternalServerError)
		return
	}
	writeAuthJSON(w, map[string]any{
		"link":      store.ReferralLink(a.Origin, token),
		"expiresAt": time.Now().Add(store.ReferralTTL),
	})
}

func (a *WebAuthn) handleRegisterBegin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
		Name  string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAuthBody)).Decode(&body); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if err := store.CheckReferral(r.Context(), a.DB, body.Token); err != nil {
		writeReferralError(w, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > maxUserNameLen {
		http.Error(w, fmt.Sprintf("name must be 1 to %d characters", maxUserNameLen), http.StatusBadRequest)
		return
	}

	user := store.NewUser(name)
	creation, session, err := a.wa.BeginRegistration(user)
	if err != nil {
		slog.Error("failed to begin passkey registration", "ERROR", err)
		http.Error(w, "failed to begin registration", http.StatusInternalServerError)
		return
	}
	a.startCeremony(w, ceremony{session: *session, user: user, token: body.Token})
	writeAuthJSON(w, creation)
}

func (a *WebAuthn) handleRegisterFinish(w http.ResponseWriter, r *http.Request) {
	c, ok := a.finishCeremony(w, r)
	if !ok || c.user == nil {
		http.Error(w, "registration expired, try again", http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAuthBody)
	credential, err := a.wa.FinishRegistration(c.user, c.session, r)
	if err != nil {
		logCeremonyError("passkey registration rejected", err)
		http.Error(w, "passkey could not be verified", http.StatusBadRequest)
		return
	}
	if err := store.RegisterUser(r.Context(), a.DB, c.token, c.user, credential); err != nil {
		writeReferralError(w, err)
		return
	}
	slog.Info("registered new user", "id", c.user.ID, "name", c.user.Name)
	a.signIn(w, c.user.ID)
}

func (a *WebAuthn) handleLoginBegin(w http.ResponseWriter, _ *http.Request) {
	assertion, session, err := a.wa.BeginDiscoverableLogin()
	if err != nil {
		slog.Error("failed to begin passkey login", "ERROR", err)
		http.Error(w, "failed to begin login", http.StatusInternalServerError)
		return
	}
	a.startCeremony(w, ceremony{session: *session})
	writeAuthJSON(w, assertion)
}

func (a *WebAuthn) handleLoginFinish(w http.ResponseWriter, r *http.Request) {
	c, ok := a.finishCeremony(w, r)
	if !ok || c.user != nil {
		http.Error(w, "login expired, try again", http.StatusBadRequest)
		return
	}
	var user *store.User
	loadUser := func(_, handle []byte) (webauthn.User, error) {
		u, err := store.LoadUserByHandle(r.Context(), a.DB, handle)
		if err != nil {
			return nil, err
		}
		user = u
		return u, nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAuthBody)
	_, credential, err := a.wa.FinishPasskeyLogin(loadUser, c.session, r)
	if err != nil {
		logCeremonyError("passkey login rejected", err)
		http.Error(w, "passkey not recognized", http.StatusUnauthorized)
		return
	}
	// the sign count went backwards, so another copy of the key is in use
	if credential.Authenticator.CloneWarning {
		slog.Warn("passkey login rejected, credential may be cloned", "user", user.ID)
		http.Error(w, "passkey not recognized", http.StatusUnauthorized)
		return
	}
	if err := store.UpdateCredential(r.Context(), a.DB, credential); err != nil {
		slog.Error("failed to update credential after login", "ERROR", err)
		http.Error(w, "failed to log in", http.StatusInternalServerError)
		return
	}
	a.signIn(w, user.ID)
}

func (a *WebAuthn) signIn(w http.ResponseWriter, userID int64) {
	a.setCookie(w, sessionCookie, a.sessions.put(userID), sessionTTL)
	w.WriteHeader(http.StatusNoContent)
}

func (a *WebAuthn) startCeremony(w http.ResponseWriter, c ceremony) {
	a.setCookie(w, ceremonyCookie, a.ceremonies.put(c), ceremonyTTL)
}

// finishCeremony returns the state saved by startCeremony. Each challenge can
// only be answered once, whether or not the answer is valid.
func (a *WebAuthn) finishCeremony(w http.ResponseWriter, r *http.Request) (ceremony, bool) {
	cookie, err := r.Cookie(ceremonyCookie)
	if err != nil {
		return ceremony{}, false
	}
	a.setCookie(w, ceremonyCookie, "", -time.Second)
	return a.ceremonies.take(cookie.Value)
}

func (a *WebAuthn) setCookie(w http.ResponseWriter, name, value string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		Secure:   a.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func writeAuthJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("failed to encode auth response", "ERROR", err)
	}
}

func writeReferralError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrInvalidReferral) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	slog.Error("failed to register user", "ERROR", err)
	http.Error(w, "failed to register", http.StatusInternalServerError)
}

// logCeremonyError includes the library's DevInfo, its Error() alone is too
// generic to debug with (e.g. it omits the expected and received origin).
func logCeremonyError(msg string, err error) {
	var pErr *protocol.Error
	if errors.As(err, &pErr) {
		slog.Warn(msg, "ERROR", err, "info", pErr.DevInfo)
		return
	}
	slog.Warn(msg, "ERROR", err)
}
