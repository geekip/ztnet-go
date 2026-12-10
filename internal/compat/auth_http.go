// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"crypto/subtle"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const oauthCookieName = "ztnet_oauth_state"

func (a *App) serveAuthExtra(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/auth/callback/oauth" {
		a.oauthCallback(w, r)
		return
	}
	if r.URL.Path == "/api/auth/sign-in/social" {
		a.oauthBegin(w, r)
		return
	}
	if r.Method != "POST" {
		HTTPError(w, Fail(405, "METHOD_NOT_SUPPORTED", "Use POST"))
		return
	}
	actor, err := a.Actor(r)
	if err != nil {
		HTTPError(w, err)
		return
	}
	if err = csrf(r, actor); err != nil {
		HTTPError(w, err)
		return
	}
	if r.URL.Path == "/api/auth/user/invalidateUserDevice" {
		http.SetCookie(w, &http.Cookie{Name: DeviceCookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.Config.SecureCookie, SameSite: http.SameSiteStrictMode})
		JSON(w, 200, Object{"success": true})
		return
	}
	in, err := ReadBody(w, r, 16384)
	if err != nil {
		HTTPError(w, err)
		return
	}
	a.WriteMu.Lock()
	defer a.WriteMu.Unlock()
	actor, err = a.Actor(r)
	if err != nil {
		HTTPError(w, err)
		return
	}
	if err = csrf(r, actor); err != nil {
		HTTPError(w, err)
		return
	}
	var result Object
	code := Str(in["totpCode"])
	if code == "" {
		code = Str(in["code"])
	}
	switch r.URL.Path {
	case "/api/auth/two-factor/totp/setup":
		result, err = a.TOTPSetup(r.Context(), actor, Str(in["password"]))
	case "/api/auth/two-factor/totp/enable":
		result, err = a.TOTPEnable(r.Context(), actor, code)
	case "/api/auth/two-factor/totp/disable":
		result, err = a.TOTPDisable(r.Context(), actor, code)
	case "/api/auth/password":
		err = a.Store.ChangePassword(r.Context(), actor.ID, Str(in["currentPassword"]), Str(in["newPassword"]))
		result = Object{"ok": err == nil}
	default:
		err = Fail(404, "NOT_FOUND", "Authentication endpoint not found")
	}
	if err != nil {
		if strings.HasPrefix(r.URL.Path, "/api/auth/two-factor/") {
			e := Normalize(err)
			JSON(w, e.Status, Object{"error": e.Message, "message": e.Message})
		} else {
			HTTPError(w, err)
		}
		return
	}
	JSON(w, 200, result)
}

func safeReturnURL(base, raw string) string {
	if raw == "" {
		return "/network"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "/network"
	}
	validPath := strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "//") && !strings.Contains(u.Path, "\\")
	if !u.IsAbs() && u.Host == "" && validPath {
		return u.String()
	}
	if SameOriginURL(base, raw) && validPath {
		return u.RequestURI()
	}
	return "/network"
}

func (a *App) oauthBegin(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		HTTPError(w, Fail(405, "METHOD_NOT_SUPPORTED", "Use POST"))
		return
	}
	if !a.rateAllowed(r) {
		HTTPError(w, Fail(429, "TOO_MANY_REQUESTS", "Too many login attempts"))
		return
	}
	in, err := ReadBody(w, r, 16384)
	if err != nil {
		HTTPError(w, err)
		return
	}
	base := a.BaseURL(r)
	authURL, state, err := a.OAuthStart(r.Context(), Str(in["provider"]), base+"/api/auth/callback/oauth")
	if err != nil {
		HTTPError(w, err)
		return
	}
	a.WriteMu.Lock()
	err = a.PatchDoc(r.Context(), "oauth_state", tokenDigest(state), Object{"returnURL": safeReturnURL(base, Str(in["callbackURL"]))})
	a.WriteMu.Unlock()
	if err != nil {
		HTTPError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: oauthCookieName, Value: state, Path: "/api/auth/", HttpOnly: true, Secure: a.Config.SecureCookie, SameSite: http.SameSiteLaxMode, MaxAge: 900})
	JSON(w, 200, Object{"url": authURL, "redirect": true})
}

func (a *App) oauthCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		HTTPError(w, Fail(405, "METHOD_NOT_SUPPORTED", "Use GET"))
		return
	}
	state := r.URL.Query().Get("state")
	cookie, err := r.Cookie(oauthCookieName)
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) != 1 {
		HTTPError(w, Fail(400, "BAD_REQUEST", "OAuth browser state did not match; restart sign in"))
		return
	}
	http.SetCookie(w, &http.Cookie{Name: oauthCookieName, Path: "/api/auth/", HttpOnly: true, Secure: a.Config.SecureCookie, SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(1, 0)})
	saved, err := a.Doc(r.Context(), "oauth_state", tokenDigest(state))
	if err != nil {
		HTTPError(w, err)
		return
	}
	actor, err := a.OAuthComplete(r.Context(), state, r.URL.Query().Get("code"))
	if err != nil {
		e := Normalize(err)
		http.Redirect(w, r, "/auth/login?error="+url.QueryEscape(e.Message), http.StatusSeeOther)
		return
	}
	a.WriteMu.Lock()
	defer a.WriteMu.Unlock()
	actor, err = a.UserActor(r.Context(), actor.ID)
	if err != nil {
		HTTPError(w, err)
		return
	}
	if _, err = a.createBrowserSession(w, r, actor); err != nil {
		HTTPError(w, err)
		return
	}
	http.Redirect(w, r, safeReturnURL(a.BaseURL(r), Str(saved["returnURL"])), http.StatusSeeOther)
}
