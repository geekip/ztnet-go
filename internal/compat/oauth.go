// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

type oauthSettings struct {
	ClientID, ClientSecret, WellKnown, AuthorizationURL, TokenURL, UserInfoURL, Issuer, JWKSURL string
	Scopes                                                                                      []string
	AllowNew, Exclusive                                                                         bool
}

func (a *App) oauthValues(ctx context.Context) (oauthSettings, error) {
	s, e := a.Settings(ctx)
	if e != nil {
		return oauthSettings{}, e
	}
	pick := func(env, key string) string {
		if v := os.Getenv(env); v != "" {
			return v
		}
		return Str(s[key])
	}
	scope := pick("OAUTH_SCOPE", "oauthScope")
	if scope == "" {
		scope = "openid profile email"
	}
	allow := pick("OAUTH_ALLOW_NEW_USERS", "oauthAllowNewUsers")
	return oauthSettings{ClientID: pick("OAUTH_ID", "oauthId"), ClientSecret: pick("OAUTH_SECRET", "oauthSecret"), WellKnown: pick("OAUTH_WELLKNOWN", "oauthWellknown"), AuthorizationURL: pick("OAUTH_AUTHORIZATION_URL", "oauthAuthorizationUrl"), TokenURL: pick("OAUTH_ACCESS_TOKEN_URL", "oauthAccessTokenUrl"), UserInfoURL: pick("OAUTH_USER_INFO", "oauthUserInfo"), Scopes: strings.Fields(scope), AllowNew: !strings.EqualFold(allow, "false"), Exclusive: Bool(pick("OAUTH_EXCLUSIVE_LOGIN", "oauthExclusiveLogin"))}, nil
}
func (a *App) oauthExclusive(ctx context.Context) bool {
	s, e := a.oauthValues(ctx)
	return e == nil && s.Exclusive
}
func (a *App) OAuthEnabled(ctx context.Context) bool {
	s, e := a.oauthValues(ctx)
	return e == nil && s.ClientID != "" && s.ClientSecret != ""
}
func (a *App) OAuthExclusive(ctx context.Context) bool { return a.oauthExclusive(ctx) }

func oauthEndpoint(raw string) error {
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return Fail(400, "BAD_REQUEST", "Invalid OAuth endpoint")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		host := strings.ToLower(u.Hostname())
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return Fail(400, "BAD_REQUEST", "OAuth endpoints require HTTPS (HTTP is allowed only for loopback development)")
}
func (a *App) oauthClient() *http.Client {
	client := http.Client{Timeout: 20 * time.Second}
	if a.HTTP != nil {
		client = *a.HTTP
		client.Timeout = 20 * time.Second
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}
func oauthJSON(ctx context.Context, client *http.Client, raw, accessToken string) (Object, error) {
	if e := oauthEndpoint(raw); e != nil {
		return nil, e
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("Accept", "application/json")
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}
	resp, e := client.Do(req)
	if e != nil {
		return nil, Fail(502, "BAD_GATEWAY", "Cannot contact OAuth identity provider")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, Fail(502, "BAD_GATEWAY", "OAuth identity provider returned an error")
	}
	body, e := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if e != nil {
		return nil, e
	}
	if len(body) > 1<<20 {
		return nil, Fail(502, "BAD_GATEWAY", "OAuth response is too large")
	}
	var obj Object
	if e = json.Unmarshal(body, &obj); e != nil || obj == nil {
		return nil, Fail(502, "BAD_GATEWAY", "OAuth provider returned an invalid profile")
	}
	return obj, nil
}

func (a *App) oauthConfiguration(ctx context.Context) (oauthSettings, error) {
	s, e := a.oauthValues(ctx)
	if e != nil {
		return s, e
	}
	if s.ClientID == "" || s.ClientSecret == "" {
		return s, Fail(400, "BAD_REQUEST", "OAuth is not configured")
	}
	if s.WellKnown != "" {
		metadata, e := oauthJSON(ctx, a.oauthClient(), s.WellKnown, "")
		if e != nil {
			return s, e
		}
		s.Issuer = Str(metadata["issuer"])
		s.JWKSURL = Str(metadata["jwks_uri"])
		if s.AuthorizationURL == "" {
			s.AuthorizationURL = Str(metadata["authorization_endpoint"])
		}
		if s.TokenURL == "" {
			s.TokenURL = Str(metadata["token_endpoint"])
		}
		if s.UserInfoURL == "" {
			s.UserInfoURL = Str(metadata["userinfo_endpoint"])
		}
		if s.Issuer == "" || s.JWKSURL == "" {
			return s, Fail(400, "BAD_REQUEST", "OIDC discovery requires issuer and jwks_uri")
		}
		if e = oauthEndpoint(s.Issuer); e != nil {
			return s, e
		}
		if e = oauthEndpoint(s.JWKSURL); e != nil {
			return s, e
		}
	}
	for _, raw := range []string{s.AuthorizationURL, s.TokenURL} {
		if e = oauthEndpoint(raw); e != nil {
			return s, e
		}
	}
	if s.UserInfoURL != "" {
		if e = oauthEndpoint(s.UserInfoURL); e != nil {
			return s, e
		}
	}
	if s.WellKnown == "" && s.UserInfoURL == "" {
		return s, Fail(400, "BAD_REQUEST", "OAuth requires a user-info endpoint or OIDC discovery")
	}
	return s, nil
}
func oauthFingerprint(s oauthSettings) string {
	return tokenDigest(strings.Join([]string{s.ClientID, s.ClientSecret, s.WellKnown, s.AuthorizationURL, s.TokenURL, s.UserInfoURL, s.Issuer, s.JWKSURL}, "\x00"))
}

// OAuthStart persists a single-use state, PKCE verifier and OIDC nonce. The HTTP
// adapter additionally binds state to an HttpOnly browser cookie.
func (a *App) OAuthStart(ctx context.Context, provider, redirectURI string) (string, string, error) {
	if provider != "oauth" {
		return "", "", Fail(400, "BAD_REQUEST", "Unknown OAuth provider")
	}
	if e := oauthEndpoint(redirectURI); e != nil {
		return "", "", e
	}
	u, e := url.Parse(redirectURI)
	if e != nil || u.Path != "/api/auth/callback/oauth" || u.RawQuery != "" {
		return "", "", Fail(400, "BAD_REQUEST", "Invalid OAuth callback URL")
	}
	if a.Config.PublicURL != "" && !SameOriginURL(a.Config.PublicURL, redirectURI) {
		return "", "", Fail(400, "BAD_REQUEST", "OAuth callback must use the configured public origin")
	}
	s, e := a.oauthConfiguration(ctx)
	if e != nil {
		return "", "", e
	}
	state := ID() + ID()
	nonce := ID() + ID()
	verifier := oauth2.GenerateVerifier()
	config := oauth2.Config{ClientID: s.ClientID, ClientSecret: s.ClientSecret, Endpoint: oauth2.Endpoint{AuthURL: s.AuthorizationURL, TokenURL: s.TokenURL}, RedirectURL: redirectURI, Scopes: s.Scopes}
	authURL := config.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce))
	doc := Object{"provider": provider, "redirectURI": redirectURI, "codeVerifier": verifier, "nonce": nonce, "configuration": oauthFingerprint(s), "expiresAt": time.Now().Add(15 * time.Minute).UTC().Format(time.RFC3339Nano)}
	a.WriteMu.Lock()
	e = a.SaveDoc(ctx, "oauth_state", tokenDigest(state), doc)
	a.WriteMu.Unlock()
	if e != nil {
		return "", "", e
	}
	return authURL, state, nil
}

func (a *App) OAuthComplete(ctx context.Context, state, code string) (*Actor, error) {
	if len(state) < 32 || len(state) > 256 || len(code) == 0 || len(code) > 8192 {
		return nil, Fail(400, "BAD_REQUEST", "Invalid OAuth response")
	}
	d, e := a.Doc(ctx, "oauth_state", tokenDigest(state))
	if e != nil {
		return nil, e
	}
	if len(d) == 0 || expired(d["expiresAt"]) {
		return nil, Fail(400, "BAD_REQUEST", "OAuth state is invalid or expired")
	}
	s, e := a.oauthConfiguration(ctx)
	if e != nil {
		return nil, e
	}
	d, e = a.consumeOAuthState(ctx, state, oauthFingerprint(s))
	if e != nil {
		return nil, e
	}

	client := a.oauthClient()
	ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
	ctx = oidc.ClientContext(ctx, client)
	config := oauth2.Config{ClientID: s.ClientID, ClientSecret: s.ClientSecret, Endpoint: oauth2.Endpoint{AuthURL: s.AuthorizationURL, TokenURL: s.TokenURL}, RedirectURL: Str(d["redirectURI"]), Scopes: s.Scopes}
	token, e := config.Exchange(ctx, code, oauth2.VerifierOption(Str(d["codeVerifier"])))
	if e != nil {
		return nil, Fail(401, "UNAUTHORIZED", "OAuth code exchange failed")
	}
	profile := Object{}
	subject := ""
	verified := false
	if s.WellKnown != "" {
		rawIDToken, _ := token.Extra("id_token").(string)
		if rawIDToken == "" {
			return nil, Fail(401, "UNAUTHORIZED", "OIDC provider did not return an ID token")
		}
		verifier := oidc.NewVerifier(s.Issuer, oidc.NewRemoteKeySet(ctx, s.JWKSURL), &oidc.Config{ClientID: s.ClientID})
		idToken, e := verifier.Verify(ctx, rawIDToken)
		if e != nil {
			return nil, Fail(401, "UNAUTHORIZED", "OIDC identity token could not be verified")
		}
		if !equalSecret(idToken.Nonce, Str(d["nonce"])) {
			return nil, Fail(401, "UNAUTHORIZED", "OIDC nonce did not match")
		}
		if e = idToken.Claims(&profile); e != nil {
			return nil, Fail(401, "UNAUTHORIZED", "Invalid OIDC identity claims")
		}
		subject = idToken.Subject
		verified = Bool(profile["email_verified"])
		if s.UserInfoURL != "" {
			userinfo, e := oauthJSON(ctx, client, s.UserInfoURL, token.AccessToken)
			if e != nil {
				return nil, e
			}
			if Str(userinfo["sub"]) != subject {
				return nil, Fail(401, "UNAUTHORIZED", "OIDC user-info identity does not match")
			}
			profile = Merge(profile, userinfo)
			verified = Bool(profile["email_verified"])
		}
	} else {
		profile, e = oauthJSON(ctx, client, s.UserInfoURL, token.AccessToken)
		if e != nil {
			return nil, e
		}
		subject = Str(profile["sub"])
		if subject == "" {
			subject = Str(profile["id"])
		}
		verified = Bool(profile["email_verified"]) || Bool(profile["verified"])
	}
	if subject == "" || len(subject) > 1024 {
		return nil, Fail(401, "UNAUTHORIZED", "OAuth provider did not return a stable account identifier")
	}
	email, e := accountEmail(profile["email"])
	if e != nil {
		return nil, Fail(401, "UNAUTHORIZED", "oauth-missing-email")
	}
	identityKey := tokenDigest(strings.Join([]string{s.Issuer, s.UserInfoURL, s.ClientID, subject}, "\x00"))
	// All provider I/O has completed. Serialize only local account/identity writes.
	a.WriteMu.Lock()
	defer a.WriteMu.Unlock()
	identity, e := a.Doc(ctx, "oauth_identity", identityKey)
	if e != nil {
		return nil, e
	}
	var userID int64
	if len(identity) > 0 {
		userID, e = accountID(identity["userId"])
		if e != nil {
			return nil, e
		}
	} else {
		existing, findErr := a.findAccount(ctx, email)
		if findErr == nil {
			if !verified {
				return nil, Fail(403, "FORBIDDEN", "Verify the email address at your identity provider before linking an existing account")
			}
			userID = existing.ID
		} else if !missingAccount(findErr) {
			return nil, findErr
		} else {
			if !s.AllowNew {
				return nil, Fail(403, "FORBIDDEN", "registration_disabled")
			}
			settings, e := a.Settings(ctx)
			if e != nil {
				return nil, e
			}
			if !s.Exclusive && !Bool(settings["enableRegistration"]) {
				return nil, Fail(403, "FORBIDDEN", "registration_disabled")
			}
			name := ""
			for _, key := range []string{"name", "login", "username"} {
				if v := Str(profile[key]); v != "" {
					name = v
					break
				}
			}
			if name == "" {
				name = strings.Split(email, "@")[0]
			}
			runes := []rune(name)
			if len(runes) > 40 {
				name = string(runes[:40])
			}
			ids, e := a.allAccountIDs(ctx)
			if e != nil {
				return nil, e
			}
			role := "USER"
			if len(ids) == 0 {
				role = "ADMIN"
			}
			extra := Object{"oauthOnly": true, "emailVerified": verified, "accounts": []Object{{"providerId": "oauth", "type": "oauth"}}}
			group, e := a.defaultGroup(ctx)
			if e != nil {
				return nil, e
			}
			if len(group) > 0 && role != "ADMIN" {
				extra["userGroupId"] = Num(group["id"])
				extra["expiresAt"] = group["expiresAt"]
			}
			p, e := a.createAccount(ctx, email, ID()+ID(), name, role, extra)
			if e != nil {
				return nil, e
			}
			userID, _ = accountID(p["id"])
		}
		identity = Object{"userId": Str(userID), "providerId": "oauth", "subject": subject, "issuer": s.Issuer, "createdAt": Now()}
		if e = a.SaveDoc(ctx, "oauth_identity", identityKey, identity); e != nil {
			return nil, e
		}
	}
	actor, e := a.UserActor(ctx, userID)
	if e != nil {
		return nil, e
	}
	patch := Object{"lastLogin": Now()}
	if verified && strings.EqualFold(email, Str(actor.Profile["email"])) {
		patch["emailVerified"] = true
	}
	accounts := Arr(actor.Profile["accounts"])
	hasOAuth := false
	for _, account := range accounts {
		if Str(Obj(account)["providerId"]) == "oauth" {
			hasOAuth = true
		}
	}
	if !hasOAuth {
		patch["accounts"] = append(accounts, Object{"providerId": "oauth", "type": "oauth"})
	}
	for _, key := range []string{"picture", "avatar_url", "image_url"} {
		if image := Str(profile[key]); image != "" {
			if u, e := url.Parse(image); e == nil && u.Scheme == "https" {
				patch["image"] = image
			}
			break
		}
	}
	if e = a.PatchDoc(ctx, "user", Str(userID), patch); e != nil {
		return nil, e
	}
	actor, e = a.UserActor(ctx, userID)
	if e != nil {
		return nil, e
	}
	return actor, nil
}

// consumeOAuthState takes a short database lock and re-reads the state after
// discovery, so expiry, replay and concurrent restore are checked at consumption.
func (a *App) consumeOAuthState(ctx context.Context, state, fingerprint string) (Object, error) {
	a.WriteMu.Lock()
	defer a.WriteMu.Unlock()
	d, e := a.Doc(ctx, "oauth_state", tokenDigest(state))
	if e != nil {
		return nil, e
	}
	if len(d) == 0 || expired(d["expiresAt"]) {
		return nil, Fail(400, "BAD_REQUEST", "OAuth state is invalid or expired")
	}
	if !equalSecret(Str(d["configuration"]), fingerprint) {
		return nil, Fail(400, "BAD_REQUEST", "OAuth configuration changed; sign in again")
	}
	result, e := a.SQL.ExecContext(ctx, "DELETE FROM compat_documents WHERE kind='oauth_state' AND id=?", tokenDigest(state))
	if e != nil {
		return nil, e
	}
	n, e := result.RowsAffected()
	if e != nil {
		return nil, e
	}
	if n != 1 {
		return nil, Fail(400, "BAD_REQUEST", "OAuth state has already been consumed")
	}
	return d, nil
}
