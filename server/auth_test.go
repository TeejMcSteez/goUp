package server

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"goUp/config"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeIdP is a minimal OpenID Connect provider: discovery, JWKS and a token
// endpoint that checks PKCE and returns an RS256-signed ID token.
type fakeIdP struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	claims map[string]any // extra claims for the next token

	mu    sync.Mutex
	codes map[string]struct{ challenge, nonce string }
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIdP{key: key, codes: map[string]struct{ challenge, nonce string }{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                f.srv.URL,
			"authorization_endpoint":                f.srv.URL + "/authorize",
			"token_endpoint":                        f.srv.URL + "/token",
			"jwks_uri":                              f.srv.URL + "/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
			"n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		c, ok := f.codes[r.PostForm.Get("code")]
		f.mu.Unlock()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || b64(sum[:]) != c.challenge {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		claims := map[string]any{
			"iss": f.srv.URL, "sub": "user-1", "aud": "goup", "nonce": c.nonce,
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		}
		for k, v := range f.claims {
			claims[k] = v
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at", "token_type": "Bearer", "expires_in": 3600, "id_token": f.sign(t, claims),
		})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIdP) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	h, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": "k1"})
	p, _ := json.Marshal(claims)
	input := b64(h) + "." + b64(p)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + b64(sig)
}

// authorize plays the user approving the sign-in: it takes GoUp's
// redirect to the provider and returns the callback URL with a code.
func (f *fakeIdP) authorize(t *testing.T, authURL string) string {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil || !strings.HasPrefix(authURL, f.srv.URL+"/authorize") {
		t.Fatalf("not sent to the provider: %s", authURL)
	}
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" {
		t.Fatalf("missing PKCE or nonce: %s", authURL)
	}
	code := "code-" + q.Get("state")[:8]
	f.mu.Lock()
	f.codes[code] = struct{ challenge, nonce string }{q.Get("code_challenge"), q.Get("nonce")}
	f.mu.Unlock()
	return q.Get("redirect_uri") + "?code=" + code + "&state=" + url.QueryEscape(q.Get("state"))
}

// goupWithOIDC serves a dummy admin app behind OIDC sign-in.
func goupWithOIDC(t *testing.T, idp *fakeIdP, mutate func(*config.OIDCConfig)) (*httptest.Server, *http.Client) {
	t.Helper()
	var handler http.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	cfg := &config.OIDCConfig{
		Issuer: idp.srv.URL, Client_ID: "goup", Redirect_URL: srv.URL + callbackPath,
		Allowed_Users: []string{"me@example.com"},
	}
	if mutate != nil {
		mutate(cfg)
	}
	a, err := newOIDCAuth(cfg)
	if err != nil {
		t.Fatal(err)
	}
	handler = a.wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return srv, client
}

func get(t *testing.T, c *http.Client, u string) *http.Response {
	t.Helper()
	res, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res
}

// signIn walks the whole flow and returns the callback's response.
func signIn(t *testing.T, idp *fakeIdP, srv *httptest.Server, c *http.Client) *http.Response {
	t.Helper()
	res := get(t, c, srv.URL+"/settings")
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/login") {
		t.Fatalf("page without session: want redirect to /login, got %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	res = get(t, c, srv.URL+res.Header.Get("Location"))
	if res.StatusCode != http.StatusFound {
		t.Fatalf("/login: want redirect to provider, got %d", res.StatusCode)
	}
	return get(t, c, idp.authorize(t, res.Header.Get("Location")))
}

func TestOIDC_ConfigValidation(t *testing.T) {
	if a, err := newOIDCAuth(nil); a != nil || err != nil {
		t.Fatal("nil config should turn sign-in off")
	}
	base := config.OIDCConfig{Issuer: "https://idp", Client_ID: "goup", Redirect_URL: "https://goup/oidc/callback"}
	if _, err := newOIDCAuth(&base); err == nil {
		t.Fatal("no allow lists should be refused")
	}
	bad := base
	bad.Allowed_Users = []string{"me@example.com"}
	bad.Redirect_URL = "https://goup/elsewhere"
	if _, err := newOIDCAuth(&bad); err == nil {
		t.Fatal("redirect_url not ending in /oidc/callback should be refused")
	}
}

func TestOIDC_SignInFlow(t *testing.T) {
	idp := newFakeIdP(t)
	idp.claims = map[string]any{"email": "Me@Example.com", "email_verified": true}
	srv, c := goupWithOIDC(t, idp, nil)

	if res := get(t, c, srv.URL+"/api/config"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("api without session: want 401, got %d", res.StatusCode)
	}
	for _, p := range []string{"/share/abc/", "/assets/x.js", "/health"} {
		if res := get(t, c, srv.URL+p); res.StatusCode != http.StatusOK {
			t.Fatalf("%s should stay public, got %d", p, res.StatusCode)
		}
	}

	res := signIn(t, idp, srv, c)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/settings" {
		t.Fatalf("callback: want redirect back to /settings, got %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if res := get(t, c, srv.URL+"/api/config"); res.StatusCode != http.StatusOK {
		t.Fatalf("api with session: want 200, got %d", res.StatusCode)
	}

	get(t, c, srv.URL+"/logout")
	if res := get(t, c, srv.URL+"/api/config"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("after logout: want 401, got %d", res.StatusCode)
	}
}

func TestOIDC_RejectsUnlistedAndUnverified(t *testing.T) {
	for name, claims := range map[string]map[string]any{
		"not in allow list": {"email": "someone@else.com", "email_verified": true},
		"unverified email":  {"email": "me@example.com", "email_verified": false},
	} {
		t.Run(name, func(t *testing.T) {
			idp := newFakeIdP(t)
			idp.claims = claims
			srv, c := goupWithOIDC(t, idp, nil)
			if res := signIn(t, idp, srv, c); res.StatusCode != http.StatusForbidden {
				t.Fatalf("want 403, got %d", res.StatusCode)
			}
			if res := get(t, c, srv.URL+"/api/config"); res.StatusCode != http.StatusUnauthorized {
				t.Fatalf("no session should be set, got %d", res.StatusCode)
			}
		})
	}
}

func TestOIDC_AllowedGroup(t *testing.T) {
	idp := newFakeIdP(t)
	idp.claims = map[string]any{"groups": []string{"homelab-admins"}}
	srv, c := goupWithOIDC(t, idp, func(o *config.OIDCConfig) {
		o.Allowed_Users = nil
		o.Allowed_Groups = []string{"homelab-admins"}
	})
	if res := signIn(t, idp, srv, c); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("group member: want sign-in, got %d", res.StatusCode)
	}
}

func TestOIDC_StateMismatch(t *testing.T) {
	idp := newFakeIdP(t)
	idp.claims = map[string]any{"email": "me@example.com"}
	srv, c := goupWithOIDC(t, idp, nil)
	res := get(t, c, srv.URL+"/login")
	cb := idp.authorize(t, res.Header.Get("Location"))
	cb = cb[:strings.Index(cb, "&state=")] + "&state=forged"
	if res := get(t, c, cb); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("forged state: want 400, got %d", res.StatusCode)
	}
}
