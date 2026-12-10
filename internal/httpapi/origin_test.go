// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geekip/ztnet-go/internal/compat"
)

func TestLoginBehindHTTPSProxy(t *testing.T) {
	f := newIntegrationFixture(t)
	app, err := compat.New(f.db, f.controller, compat.Config{
		DataDir: filepath.Dir(f.dbPath), ControllerURL: f.upstream.URL, SecureCookie: true,
		PublicURL: "https://panel.example.test",
	})
	if err != nil {
		t.Fatal(err)
	}
	server := New(f.db, f.controller, f.assets, true, "test").WithCompatibility(app)
	// An HTTP upstream may receive the proxy's backend address as Host.
	req := httptest.NewRequest("POST", "http://127.0.0.1:3000/api/auth/login",
		strings.NewReader(`{"username":"admin","password":"`+integrationPass+`"}`))
	req.Header.Set("Origin", app.Config.PublicURL)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	assertStatus(t, rec.Code, http.StatusOK, rec.Body.Bytes())
	body := decodeObject(t, rec.Body.Bytes())
	csrf, _ := body["csrfToken"].(string)
	if body["authenticated"] != true || csrf == "" {
		t.Fatal("missing authenticated session or CSRF token")
	}
	var session *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			session = c
		}
	}
	if session == nil || !session.Secure || !session.HttpOnly || session.SameSite != http.SameSiteStrictMode {
		t.Fatal("missing or unsafe session cookie")
	}
	for _, tc := range []struct {
		origin, token string
		status        int
	}{
		{"https://unrelated.example", csrf, 403},
		{app.Config.PublicURL, "", 403},
		{app.Config.PublicURL, csrf, 200},
	} {
		logout := httptest.NewRequest("POST", "http://127.0.0.1:3000/api/auth/logout", nil)
		logout.Header.Set("Origin", tc.origin)
		logout.Header.Set("X-CSRF-Token", tc.token)
		logout.AddCookie(session)
		out := httptest.NewRecorder()
		server.ServeHTTP(out, logout)
		assertStatus(t, out.Code, tc.status, out.Body.Bytes())
	}
}

func TestBrowserOriginBoundaries(t *testing.T) {
	const public = "https://panel.example.test"
	// POST to a GET-only endpoint reaches 405 only after the origin check.
	for _, tc := range []struct {
		name, configured, host, origin string
		block                          bool
	}{
		{"upstream host", public, "127.0.0.1:3000", public, false},
		{"preserved host", public, "panel.example.test", public, false},
		{"default TLS port", public + ":443/", "backend", "https://PANEL.example.test", false},
		{"explicit browser port", public, "backend", public + ":443", false},
		{"nondefault port", public + ":8443", "backend", public + ":8443", false},
		{"missing custom port", public + ":8443", "panel.example.test", public, true},
		{"different port", public, "backend", public + ":8443", true},
		{"ambiguous port", public + ":8443", "backend", public + ":8443:443", true},
		{"IPv6 with default port", "https://[2001:db8::1]", "backend", "https://[2001:db8::1]:443", false},
		{"downgrade", public, "panel.example.test", "http://panel.example.test", true},
		{"forged host", public, "attacker.example", "https://attacker.example", true},
		{"suffix", public, "backend", public + ".attacker.example", true},
		{"userinfo", public, "backend", "https://attacker@panel.example.test", true},
		{"path", public, "backend", public + "/login", true},
		{"query", public, "backend", public + "?x=1", true},
		{"fragment", public, "backend", public + "#data", true},
		{"opaque", public, "backend", "null", true},
		{"duplicate", public, "backend", public, true},
		{"cross-site", public, "backend", public, true},
		{"nonbrowser", public, "backend", "", false},
		{"no configured origin", "", "panel.example.test:443", public, false},
		{"untrusted forwarded host", "", "backend", public, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := &compat.App{Config: compat.Config{PublicURL: tc.configured, SecureCookie: true}}
			server := New(nil, nil, nil, true, "test").WithCompatibility(app)
			r := httptest.NewRequest("POST", "http://"+tc.host+"/api/auth/session", nil)
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			r.Header.Set("X-Forwarded-Host", strings.TrimPrefix(tc.origin, "https://"))
			r.Header.Set("X-Forwarded-Proto", "https")
			if tc.name == "duplicate" {
				r.Header.Add("Origin", "https://attacker.example")
			}
			if tc.name == "cross-site" {
				r.Header.Set("Sec-Fetch-Site", "cross-site")
			}
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, r)
			if tc.block {
				assertStatus(t, rec.Code, http.StatusForbidden, rec.Body.Bytes())
				if !strings.Contains(rec.Body.String(), "invalid_origin") {
					t.Fatal("expected origin rejection")
				}
			} else {
				assertStatus(t, rec.Code, http.StatusMethodNotAllowed, rec.Body.Bytes())
			}
		})
	}
}
