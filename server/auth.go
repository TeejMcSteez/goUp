package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"goUp/config"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Admin sign-in through an OpenID Connect provider (issue #125 follow-up,
// proof of concept). GoUp never handles usernames or passwords: it sends
// people to the provider, verifies the signed ID token that comes back
// against the provider's published keys, checks the allow lists, and sets
// its own session cookie.
//
// With no `oidc` block in config GoUp behaves as before: the admin UI and API
// are open to anyone who can reach :8101. Share links (/share/...), the built
// assets they load and /health never need a sign-in.
//
// Session and flow cookies are HMAC-signed with a key made at startup, so a
// restart signs everyone out. That keeps the server stateless.

const (
	sessionCookie = "goup_session"
	flowCookie    = "goup_oidc_flow"
	sessionTTL    = 7 * 24 * time.Hour
	flowTTL       = 10 * time.Minute
	callbackPath  = "/oidc/callback"
)

type oidcAuth struct {
	cfg    config.OIDCConfig
	secret string
	key    []byte
	now    func() time.Time

	// The provider is discovered lazily and cached, so GoUp still starts
	// when the identity provider is briefly down.
	mu       sync.Mutex
	provider *oidc.Provider
}

// newOIDCAuth returns nil when cfg is nil, meaning sign-in is off.
func newOIDCAuth(cfg *config.OIDCConfig) (*oidcAuth, error) {
	if cfg == nil {
		return nil, nil
	}
	if cfg.Issuer == "" || cfg.Client_ID == "" || cfg.Redirect_URL == "" {
		return nil, errors.New("oidc: issuer, client_id and redirect_url are required")
	}
	if u, err := url.Parse(cfg.Redirect_URL); err != nil || u.Path != callbackPath {
		return nil, fmt.Errorf("oidc: redirect_url must end in %s", callbackPath)
	}
	if len(cfg.Allowed_Users)+len(cfg.Allowed_Groups)+len(cfg.Allowed_Domains) == 0 {
		return nil, errors.New("oidc: set at least one of allowed_users, allowed_groups or allowed_domains")
	}
	secret := os.Getenv("GOUP_OIDC_CLIENT_SECRET")
	if secret == "" && cfg.Client_Secret_Path != "" {
		b, err := os.ReadFile(cfg.Client_Secret_Path)
		if err != nil {
			return nil, fmt.Errorf("oidc: read client secret: %w", err)
		}
		secret = strings.TrimSpace(string(b))
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return &oidcAuth{cfg: *cfg.Clone(), secret: secret, key: key, now: time.Now}, nil
}

func (a *oidcAuth) getProvider(ctx context.Context) (*oidc.Provider, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.provider != nil {
		return a.provider, nil
	}
	p, err := oidc.NewProvider(ctx, a.cfg.Issuer)
	if err != nil {
		return nil, err
	}
	a.provider = p
	return p, nil
}

func (a *oidcAuth) oauth2Config(p *oidc.Provider) *oauth2.Config {
	scopes := a.cfg.Scopes
	if len(scopes) == 0 {
		scopes = []string{oidc.ScopeOpenID, "profile", "email"}
	}
	return &oauth2.Config{
		ClientID:     a.cfg.Client_ID,
		ClientSecret: a.secret,
		Endpoint:     p.Endpoint(),
		RedirectURL:  a.cfg.Redirect_URL,
		Scopes:       scopes,
	}
}

// --- signed cookies ------------------------------------------------------

// sealed is the payload of both cookies; Exp is unix seconds.
type sealed struct {
	Exp      int64  `json:"exp"`
	Sub      string `json:"sub,omitempty"`
	Email    string `json:"email,omitempty"`
	State    string `json:"state,omitempty"`
	Nonce    string `json:"nonce,omitempty"`
	Verifier string `json:"verifier,omitempty"`
	Next     string `json:"next,omitempty"`
}

func (a *oidcAuth) seal(v sealed) string {
	body, _ := json.Marshal(v)
	mac := hmac.New(sha256.New, a.key)
	mac.Write(body)
	return base64.RawURLEncoding.EncodeToString(body) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a *oidcAuth) open(s string) (sealed, bool) {
	var v sealed
	bodyB64, sigB64, ok := strings.Cut(s, ".")
	if !ok {
		return v, false
	}
	body, err1 := base64.RawURLEncoding.DecodeString(bodyB64)
	sig, err2 := base64.RawURLEncoding.DecodeString(sigB64)
	if err1 != nil || err2 != nil {
		return v, false
	}
	mac := hmac.New(sha256.New, a.key)
	mac.Write(body)
	if !hmac.Equal(mac.Sum(nil), sig) {
		return v, false
	}
	if json.Unmarshal(body, &v) != nil || a.now().Unix() >= v.Exp {
		return v, false
	}
	return v, true
}

func (a *oidcAuth) validSession(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	v, ok := a.open(c.Value)
	return ok && v.Sub != ""
}

func randString() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func secureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// setCookie uses SameSite=Lax: the callback arrives as a top-level
// navigation from the provider, and Strict cookies wouldn't be sent on it
// or on the redirect that follows. Lax still blocks cross-site POSTs and
// fetches to the API.
func setCookie(w http.ResponseWriter, r *http.Request, name, value string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", Expires: exp,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secureRequest(r),
	})
}

func clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

// --- routing -------------------------------------------------------------

// publicPath reports whether a route is reachable without signing in.
func publicPath(p string) bool {
	switch {
	case p == "/login", p == "/logout", p == callbackPath, p == "/health":
		return true
	case strings.HasPrefix(p, "/share/"), strings.HasPrefix(p, "/assets/"):
		return true
	}
	return false
}

// safeNext keeps the post-login redirect on this site.
func safeNext(n string) string {
	if n == "" || !strings.HasPrefix(n, "/") || strings.HasPrefix(n, "//") || strings.Contains(n, `\`) {
		return "/"
	}
	return n
}

// wrap guards next with the sign-in check.
func (a *oidcAuth) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			a.handleLogin(w, r)
			return
		case callbackPath:
			a.handleCallback(w, r)
			return
		case "/logout":
			clearCookie(w, sessionCookie)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprint(w, `<!doctype html><meta name="viewport" content="width=device-width,initial-scale=1"><title>Signed out</title><body style="font-family:system-ui;background:#0f172a;color:#e5e7eb;display:grid;place-items:center;min-height:100vh;margin:0"><p>Signed out of GoUp. <a style="color:#38bdf8" href="/login">Sign in again</a></p>`)
			return
		}
		if publicPath(r.URL.Path) || a.validSession(r) {
			next.ServeHTTP(w, r)
			return
		}
		// API, websocket and swagger callers get a plain 401; people go
		// to the provider.
		if strings.HasPrefix(r.URL.Path, "/api") || r.URL.Path == "/ws" || strings.HasPrefix(r.URL.Path, "/swagger") {
			http.Error(w, "sign-in required", http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
	})
}

// handleLogin starts the authorization code flow with PKCE, state and nonce,
// remembering all three in a short-lived signed cookie.
func (a *oidcAuth) handleLogin(w http.ResponseWriter, r *http.Request) {
	next := safeNext(r.URL.Query().Get("next"))
	if a.validSession(r) {
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}
	p, err := a.getProvider(r.Context())
	if err != nil {
		slog.Error("oidc provider discovery failed", "issuer", a.cfg.Issuer, "error", err)
		http.Error(w, "identity provider unavailable", http.StatusBadGateway)
		return
	}
	flow := sealed{
		Exp:      a.now().Add(flowTTL).Unix(),
		State:    randString(),
		Nonce:    randString(),
		Verifier: oauth2.GenerateVerifier(),
		Next:     next,
	}
	setCookie(w, r, flowCookie, a.seal(flow), a.now().Add(flowTTL))
	authURL := a.oauth2Config(p).AuthCodeURL(flow.State, oidc.Nonce(flow.Nonce), oauth2.S256ChallengeOption(flow.Verifier))
	http.Redirect(w, r, authURL, http.StatusFound)
}

// idClaims are the claims GoUp reads from the ID token.
type idClaims struct {
	Email         string   `json:"email"`
	EmailVerified *bool    `json:"email_verified"`
	Groups        []string `json:"groups"`
	Username      string   `json:"preferred_username"`
}

// allowed checks the allow lists. Email matches only count when the
// provider doesn't say the email is unverified.
func (a *oidcAuth) allowed(c idClaims) bool {
	email := strings.ToLower(c.Email)
	emailOK := email != "" && (c.EmailVerified == nil || *c.EmailVerified)
	if emailOK {
		for _, u := range a.cfg.Allowed_Users {
			if strings.EqualFold(u, email) {
				return true
			}
		}
		if _, domain, ok := strings.Cut(email, "@"); ok {
			for _, d := range a.cfg.Allowed_Domains {
				if strings.EqualFold(strings.TrimPrefix(d, "@"), domain) {
					return true
				}
			}
		}
	}
	for _, g := range a.cfg.Allowed_Groups {
		if slices.Contains(c.Groups, g) {
			return true
		}
	}
	return false
}

func (a *oidcAuth) handleCallback(w http.ResponseWriter, r *http.Request) {
	fc, err := r.Cookie(flowCookie)
	if err != nil {
		http.Error(w, "sign-in expired, start again at /login", http.StatusBadRequest)
		return
	}
	flow, ok := a.open(fc.Value)
	clearCookie(w, flowCookie)
	if !ok || flow.State == "" || !hmac.Equal([]byte(flow.State), []byte(r.URL.Query().Get("state"))) {
		http.Error(w, "sign-in state mismatch, start again at /login", http.StatusBadRequest)
		return
	}
	if e := r.URL.Query().Get("error"); e != "" {
		slog.Warn("oidc provider returned an error", "error", e)
		http.Error(w, "the identity provider refused the sign-in", http.StatusUnauthorized)
		return
	}
	p, err := a.getProvider(r.Context())
	if err != nil {
		http.Error(w, "identity provider unavailable", http.StatusBadGateway)
		return
	}
	tok, err := a.oauth2Config(p).Exchange(r.Context(), r.URL.Query().Get("code"), oauth2.VerifierOption(flow.Verifier))
	if err != nil {
		slog.Warn("oidc code exchange failed", "error", err)
		http.Error(w, "sign-in failed", http.StatusUnauthorized)
		return
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		http.Error(w, "sign-in failed: no id_token", http.StatusUnauthorized)
		return
	}
	idt, err := p.Verifier(&oidc.Config{ClientID: a.cfg.Client_ID}).Verify(r.Context(), raw)
	if err != nil || !hmac.Equal([]byte(idt.Nonce), []byte(flow.Nonce)) {
		slog.Warn("oidc id token rejected", "error", err)
		http.Error(w, "sign-in failed", http.StatusUnauthorized)
		return
	}
	var claims idClaims
	if err := idt.Claims(&claims); err != nil {
		http.Error(w, "sign-in failed", http.StatusUnauthorized)
		return
	}
	if !a.allowed(claims) {
		slog.Warn("oidc user not in allow lists", "subject", idt.Subject, "email", claims.Email)
		http.Error(w, "this account isn't allowed to use GoUp", http.StatusForbidden)
		return
	}
	exp := a.now().Add(sessionTTL)
	setCookie(w, r, sessionCookie, a.seal(sealed{Exp: exp.Unix(), Sub: idt.Issuer + "|" + idt.Subject, Email: claims.Email}), exp)
	slog.Info("admin signed in", "email", claims.Email)
	http.Redirect(w, r, safeNext(flow.Next), http.StatusSeeOther)
}
