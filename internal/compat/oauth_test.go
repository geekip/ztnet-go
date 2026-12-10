// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func oidcTestJWT(t *testing.T, key *rsa.PrivateKey, claims Object) string {
	t.Helper()
	header, _ := json.Marshal(Object{"alg": "RS256", "kid": "test-key", "typ": "JWT"})
	payload, _ := json.Marshal(claims)
	signing := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	sum := sha256.Sum256([]byte(signing))
	sig, e := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if e != nil {
		t.Error(e)
		return ""
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestOIDCPKCEVerifiedIdentityStateAndNonce(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	ctx := context.Background()
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	issuer, nonce, challenge := "", "", ""
	badNonce := false
	var providerMu sync.RWMutex
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerMu.RLock()
		defer providerMu.RUnlock()
		if !a.WriteMu.TryLock() {
			t.Error("provider network I/O held the global write lock")
		} else {
			a.WriteMu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(Object{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "userinfo_endpoint": issuer + "/userinfo", "jwks_uri": issuer + "/jwks"})
		case "/jwks":
			_ = json.NewEncoder(w).Encode(Object{"keys": []Object{{"kty": "RSA", "kid": "test-key", "use": "sig", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": "AQAB"}}})
		case "/token":
			if e := r.ParseForm(); e != nil {
				t.Error(e)
				w.WriteHeader(400)
				return
			}
			verifier := r.Form.Get("code_verifier")
			sum := sha256.Sum256([]byte(verifier))
			if verifier == "" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
				t.Error("PKCE verifier missing or incorrect")
				w.WriteHeader(400)
				return
			}
			n := nonce
			if badNonce {
				n = "wrong-nonce"
			}
			idToken := oidcTestJWT(t, key, Object{"iss": issuer, "aud": "test-client", "sub": "provider-user-1", "exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(), "nonce": n, "email": "oauth@example.com", "email_verified": true, "name": "OAuth User"})
			_ = json.NewEncoder(w).Encode(Object{"access_token": "test-access-token", "token_type": "Bearer", "expires_in": 300, "id_token": idToken})
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer test-access-token" {
				t.Error("userinfo bearer token absent")
			}
			_ = json.NewEncoder(w).Encode(Object{"sub": "provider-user-1", "email": "oauth@example.com", "email_verified": true, "name": "OAuth User"})
		default:
			w.WriteHeader(404)
		}
	}))
	defer provider.Close()
	providerMu.Lock()
	issuer = provider.URL
	providerMu.Unlock()
	t.Setenv("OAUTH_ID", "test-client")
	t.Setenv("OAUTH_SECRET", "test-secret")
	t.Setenv("OAUTH_WELLKNOWN", issuer+"/.well-known/openid-configuration")
	t.Setenv("OAUTH_AUTHORIZATION_URL", "")
	t.Setenv("OAUTH_ACCESS_TOKEN_URL", "")
	t.Setenv("OAUTH_USER_INFO", "")
	t.Setenv("OAUTH_EXCLUSIVE_LOGIN", "false")
	a.Config.PublicURL = "http://127.0.0.1:12345"
	begin := func() string {
		t.Helper()
		authURL, state, e := a.OAuthStart(ctx, "oauth", a.Config.PublicURL+"/api/auth/callback/oauth")
		if e != nil {
			t.Fatal(e)
		}
		parsed, e := url.Parse(authURL)
		if e != nil {
			t.Fatal(e)
		}
		providerMu.Lock()
		nonce = parsed.Query().Get("nonce")
		challenge = parsed.Query().Get("code_challenge")
		providerMu.Unlock()
		if parsed.Query().Get("code_challenge_method") != "S256" || nonce == "" || challenge == "" {
			t.Fatal("OIDC authorization protections missing")
		}
		return state
	}
	state := begin()
	var stored string
	if e = a.SQL.QueryRowContext(ctx, "SELECT data FROM compat_documents WHERE kind='oauth_state' AND id=?", tokenDigest(state)).Scan(&stored); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(stored, "test-secret") || !strings.Contains(stored, "enc:v1:") {
		t.Fatal("OAuth state secrets are not protected")
	}
	actor, e := a.OAuthComplete(ctx, state, "authorization-code")
	if e != nil {
		t.Fatal(e)
	}
	if actor.Profile["email"] != "oauth@example.com" || !Bool(actor.Profile["emailVerified"]) {
		t.Fatalf("OAuth profile: %#v", actor.Profile)
	}
	_, e = a.OAuthComplete(ctx, state, "authorization-code")
	requireAccountError(t, e, 400)
	providerMu.Lock()
	badNonce = true
	providerMu.Unlock()
	state = begin()
	_, e = a.OAuthComplete(ctx, state, "authorization-code")
	requireAccountError(t, e, 401)
	providerMu.Lock()
	badNonce = false
	providerMu.Unlock()
	state = begin()
	actor2, e := a.OAuthComplete(ctx, state, "authorization-code")
	if e != nil {
		t.Fatal(e)
	}
	if actor2.ID != actor.ID {
		t.Fatal("same OIDC subject created a second account")
	}
	if _, _, e = a.OAuthStart(ctx, "oauth", "https://attacker.example/api/auth/callback/oauth"); e == nil {
		t.Fatal("external redirect URI accepted")
	}

	t.Run("HTTP state cookie and browser session", func(t *testing.T) {
		// Exercise the actual HTTP wrappers: nesting their locks around the
		// internally serialized OAuth methods would deadlock this request.
		serve := func(r *http.Request) *httptest.ResponseRecorder {
			t.Helper()
			requestCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			w := httptest.NewRecorder()
			done := make(chan struct{})
			go func() { a.ServeHTTP(w, r.WithContext(requestCtx)); close(done) }()
			select {
			case <-done:
				return w
			case <-requestCtx.Done():
				t.Fatal("OAuth HTTP request timed out; check for nested write locks")
				return nil
			}
		}
		start := httptest.NewRequest("POST", a.Config.PublicURL+"/api/auth/sign-in/social", strings.NewReader(`{"provider":"oauth","callbackURL":"/network"}`))
		start.Header.Set("Content-Type", "application/json")
		started := serve(start)
		if started.Code != http.StatusOK {
			t.Fatalf("HTTP start: %d %s", started.Code, started.Body.String())
		}
		var startedBody Object
		if e := json.Unmarshal(started.Body.Bytes(), &startedBody); e != nil {
			t.Fatal(e)
		}
		authorize, e := url.Parse(Str(startedBody["url"]))
		if e != nil {
			t.Fatal(e)
		}
		state := authorize.Query().Get("state")
		providerMu.Lock()
		nonce = authorize.Query().Get("nonce")
		challenge = authorize.Query().Get("code_challenge")
		providerMu.Unlock()
		var stateCookie *http.Cookie
		for _, cookie := range started.Result().Cookies() {
			if cookie.Name == oauthCookieName {
				stateCookie = cookie
			}
		}
		if stateCookie == nil || stateCookie.Value != state || !stateCookie.HttpOnly || stateCookie.SameSite != http.SameSiteLaxMode {
			t.Fatal("OAuth state cookie is missing or unsuitable for a provider callback")
		}
		callbackURL := a.Config.PublicURL + "/api/auth/callback/oauth?state=" + url.QueryEscape(state) + "&code=authorization-code"
		missingCookie := serve(httptest.NewRequest("GET", callbackURL, nil))
		if missingCookie.Code != http.StatusBadRequest {
			t.Fatalf("callback without browser state: %d %s", missingCookie.Code, missingCookie.Body.String())
		}
		wrongRequest := httptest.NewRequest("GET", callbackURL, nil)
		wrongRequest.AddCookie(&http.Cookie{Name: oauthCookieName, Value: "different-state"})
		if wrong := serve(wrongRequest); wrong.Code != http.StatusBadRequest {
			t.Fatal("mismatched browser state was accepted")
		}
		validRequest := httptest.NewRequest("GET", callbackURL, nil)
		validRequest.AddCookie(stateCookie)
		completed := serve(validRequest)
		if completed.Code != http.StatusSeeOther || completed.Header().Get("Location") != "/network" {
			t.Fatalf("callback completion: %d %s %s", completed.Code, completed.Header().Get("Location"), completed.Body.String())
		}
		var sessionCookie *http.Cookie
		for _, cookie := range completed.Result().Cookies() {
			if cookie.Name == CookieName {
				sessionCookie = cookie
			}
		}
		if sessionCookie == nil || sessionCookie.Value == "" || !sessionCookie.HttpOnly {
			t.Fatal("OAuth callback did not issue an authenticated session cookie")
		}
		session, e := a.Store.LookupSession(ctx, sessionCookie.Value)
		if e != nil || session.User.ID != actor.ID {
			t.Fatalf("OAuth session is not bound to the verified account: %#v %v", session, e)
		}
	})
}
