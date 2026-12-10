// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/geekip/ztnet-go/internal/store"
	"github.com/geekip/ztnet-go/internal/zerotier"
)

const CookieName = "ztnet_session"

func New(db *store.Store, controller Controller, config Config) (*App, error) {
	if config.DataDir == "" {
		return nil, errors.New("application data directory is required")
	}
	if err := os.MkdirAll(config.DataDir, 0700); err != nil {
		return nil, err
	}
	a := &App{Store: db, SQL: db.SQL(), Controller: controller, Config: config, Procedures: map[string]Procedure{}, Started: time.Now(), attempts: map[string]loginAttempt{}, subscribers: map[chan Event]struct{}{}, HTTP: &http.Client{Timeout: 20 * time.Second}}
	if config.ZeroTierHome == "" {
		a.Config.ZeroTierHome = filepath.Dir(config.ControllerTokenFile)
	}
	if _, err := a.loadSecretKey(); err != nil {
		return nil, err
	}
	if err := a.InitializeController(context.Background()); err != nil {
		return nil, err
	}
	if err := a.ensureStatusSchema(context.Background()); err != nil {
		return nil, err
	}
	a.RegisterSettings()
	a.RegisterAdmin()
	a.RegisterAccounts()
	a.RegisterOrganizations()
	a.RegisterNetworks()
	a.RegisterBackups()
	a.RegisterPlanet()
	return a, nil
}

func (a *App) Register(name string, mutation bool, access string, handler Handler) {
	if _, ok := a.Procedures[name]; ok {
		panic("duplicate procedure " + name)
	}
	a.Procedures[name] = Procedure{Mutation: mutation, Access: access, Handler: handler}
}

func (a *App) Call(ctx context.Context, actor *Actor, name string, input Object) (any, error) {
	p, ok := a.Procedures[name]
	if !ok {
		return nil, Fail(404, "NOT_FOUND", "Unknown procedure: "+name)
	}
	if p.Access != "public" && actor == nil {
		return nil, Fail(401, "UNAUTHORIZED", "Please sign in")
	}
	if p.Access == "admin" && actor.Role != "ADMIN" {
		return nil, Fail(403, "FORBIDDEN", "Administrator access is required")
	}
	return p.Handler(ctx, actor, input)
}

func (a *App) Handles(path string) bool {
	return strings.HasPrefix(path, "/api/trpc/") || strings.HasPrefix(path, "/api/auth/") || strings.HasPrefix(path, "/api/v1/") || path == "/api/bootstrap" || path == "/api/events" || path == "/api/planet" || path == "/api/mkworld/config"
}

func (a *App) Actor(r *http.Request) (*Actor, error) {
	cookie, err := r.Cookie(CookieName)
	if err != nil {
		return nil, Fail(401, "UNAUTHORIZED", "Please sign in")
	}
	session, err := a.Store.LookupSession(r.Context(), cookie.Value)
	if err != nil {
		return nil, Fail(401, "UNAUTHORIZED", "Please sign in")
	}
	actor, err := a.UserActor(r.Context(), session.User.ID)
	if err != nil {
		return nil, err
	}
	actor.Session = session
	if device, e := r.Cookie(DeviceCookieName); e == nil {
		actor.Profile["currentDeviceId"] = device.Value
	}
	return actor, nil
}

func csrf(r *http.Request, actor *Actor) error {
	if actor == nil {
		return Fail(401, "UNAUTHORIZED", "Please sign in")
	}
	token := r.Header.Get("X-CSRF-Token")
	if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(actor.Session.CSRFToken)) != 1 {
		return Fail(403, "FORBIDDEN", "CSRF token is missing or invalid")
	}
	return nil
}

func ReadBody(w http.ResponseWriter, r *http.Request, limit int64) (Object, error) {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	var body Object
	if err := dec.Decode(&body); err != nil {
		return nil, Fail(400, "BAD_REQUEST", "Invalid JSON body")
	}
	if body == nil {
		return nil, Fail(400, "BAD_REQUEST", "A JSON object is required")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, Fail(400, "BAD_REQUEST", "Expected one JSON object")
	}
	return body, nil
}

func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func Normalize(err error) *Error {
	if errors.Is(err, ErrMailNotConfigured) {
		return &Error{400, "PRECONDITION_FAILED", "Configure an SMTP server before sending email"}
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	var upstream *zerotier.UpstreamError
	if errors.As(err, &upstream) {
		if upstream.StatusCode == 404 {
			return &Error{404, "NOT_FOUND", "The controller resource was not found"}
		}
		return &Error{502, "BAD_GATEWAY", "ZeroTier controller request failed; check its address and authentication"}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{504, "TIMEOUT", "The controller request timed out"}
	}
	slog.Error("ZTNET operation failed", "error", err)
	return &Error{500, "INTERNAL_SERVER_ERROR", "The operation could not be completed; check the service log"}
}
func HTTPError(w http.ResponseWriter, err error) {
	e := Normalize(err)
	JSON(w, e.Status, Object{"error": Object{"code": e.Code, "message": e.Message}, "message": e.Message})
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/trpc/"):
		a.serveTRPC(w, r)
	case r.URL.Path == "/api/bootstrap" || r.URL.Path == "/api/auth/session":
		a.bootstrap(w, r)
	case r.URL.Path == "/api/auth/login" || r.URL.Path == "/api/auth/sign-in/email":
		a.login(w, r)
	case r.URL.Path == "/api/auth/logout" || r.URL.Path == "/api/auth/sign-out":
		a.logout(w, r)
	case r.URL.Path == "/api/events":
		a.events(w, r)
	case r.URL.Path == "/api/planet":
		a.planetDownload(w, r)
	case r.URL.Path == "/api/mkworld/config":
		a.planetConfig(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/v1/"):
		a.serveV1(w, r)
	case strings.HasPrefix(r.URL.Path, "/api/auth/"):
		a.serveAuthExtra(w, r)
	default:
		HTTPError(w, Fail(404, "NOT_FOUND", "API endpoint not found"))
	}
}

func (a *App) bootstrap(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		HTTPError(w, Fail(405, "METHOD_NOT_SUPPORTED", "Use GET"))
		return
	}
	settings, err := a.Settings(r.Context())
	if err != nil {
		HTTPError(w, err)
		return
	}
	result := Object{"authenticated": false, "user": nil, "session": nil, "orgIds": []any{}, "oauthEnabled": a.OAuthEnabled(r.Context()), "oauthExclusiveLogin": a.OAuthExclusive(r.Context()), "enableRegistration": Bool(settings["enableRegistration"])}
	actor, err := a.Actor(r)
	if err == nil {
		orgIDs := []Object{}
		orgs, e := a.Docs(r.Context(), "organization")
		if e != nil {
			HTTPError(w, e)
			return
		}
		for _, org := range orgs {
			if _, e := a.RequireOrg(r.Context(), actor, Str(org["id"]), "READ_ONLY"); e == nil {
				orgIDs = append(orgIDs, Object{"id": org["id"]})
			}
		}
		result["authenticated"] = true
		result["user"] = actor.Profile
		result["csrfToken"] = actor.Session.CSRFToken
		result["orgIds"] = orgIDs
		result["session"] = Object{"user": actor.Profile, "expires": actor.Session.ExpiresAt.Format(time.RFC3339)}
	}
	JSON(w, 200, result)
}

func (a *App) rateAllowed(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, v := range a.attempts {
		if now.Sub(v.Started) > 5*time.Minute {
			delete(a.attempts, key)
		}
	}
	v := a.attempts[host]
	if v.Count >= 15 || len(a.attempts) >= 10000 && v.Count == 0 {
		return false
	}
	if v.Count == 0 {
		v.Started = now
	}
	v.Count++
	a.attempts[host] = v
	return true
}

func (a *App) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		HTTPError(w, Fail(405, "METHOD_NOT_SUPPORTED", "Use POST"))
		return
	}
	if !a.rateAllowed(r) {
		w.Header().Set("Retry-After", "300")
		HTTPError(w, Fail(429, "TOO_MANY_REQUESTS", "Too many login attempts"))
		return
	}
	body, err := ReadBody(w, r, 16384)
	if err != nil {
		HTTPError(w, err)
		return
	}
	login := Str(body["username"])
	if login == "" {
		login = Str(body["email"])
	}
	a.WriteMu.Lock()
	defer a.WriteMu.Unlock()
	totp := Str(body["totpCode"])
	if totp == "" {
		totp = r.Header.Get("x-totp-code")
	}
	actor, err := a.AuthenticateAccount(r.Context(), login, Str(body["password"]), totp, Str(body["recoveryCode"]))
	if err != nil {
		HTTPError(w, err)
		return
	}
	a.establishSession(w, r, actor)
}

func (a *App) establishSession(w http.ResponseWriter, r *http.Request, actor *Actor) {
	session, err := a.createBrowserSession(w, r, actor)
	if err != nil {
		HTTPError(w, err)
		return
	}
	JSON(w, 200, Object{"authenticated": true, "user": actor.Profile, "csrfToken": session.CSRFToken, "session": Object{"user": actor.Profile, "expires": session.ExpiresAt.Format(time.RFC3339)}})
}

func (a *App) createBrowserSession(w http.ResponseWriter, r *http.Request, actor *Actor) (store.Session, error) {
	session, err := a.Store.NewSession(r.Context(), actor.ID, 12*time.Hour)
	if err != nil {
		return store.Session{}, err
	}
	deviceID, err := a.TrackSessionDevice(r.Context(), actor, r, session)
	if err != nil {
		_ = a.Store.DeleteSession(r.Context(), session.Token)
		return store.Session{}, err
	}
	if old, e := r.Cookie(CookieName); e == nil {
		_ = a.Store.DeleteSession(r.Context(), old.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: session.Token, Path: "/", HttpOnly: true, Secure: a.Config.SecureCookie, SameSite: http.SameSiteStrictMode, Expires: session.ExpiresAt, MaxAge: 43200})
	http.SetCookie(w, &http.Cookie{Name: DeviceCookieName, Value: deviceID, Path: "/", HttpOnly: true, Secure: a.Config.SecureCookie, SameSite: http.SameSiteStrictMode, MaxAge: 365 * 86400})
	actor.Profile["currentDeviceId"] = deviceID
	_ = a.PatchDoc(r.Context(), "user", Str(actor.ID), Object{"lastLogin": Now(), "lastseen": Now(), "online": true})
	a.Record(r.Context(), actor, "auth.login", Str(actor.ID), "")
	return session, nil
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) {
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
	cookie, _ := r.Cookie(CookieName)
	if err = a.Store.DeleteSession(r.Context(), cookie.Value); err != nil {
		HTTPError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: CookieName, Path: "/", HttpOnly: true, Secure: a.Config.SecureCookie, SameSite: http.SameSiteStrictMode, MaxAge: -1, Expires: time.Unix(1, 0)})
	JSON(w, 200, Object{"ok": true, "success": true})
}

func decodeWire(raw json.RawMessage) (Object, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return Object{}, nil
	}
	var envelope Object
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&envelope); err != nil {
		return nil, Fail(400, "BAD_REQUEST", "Invalid procedure input")
	}
	if value, ok := envelope["json"]; ok {
		if value == nil {
			return Object{}, nil
		}
		if obj, ok := value.(map[string]any); ok {
			return obj, nil
		}
		return Object{"value": value}, nil
	}
	return envelope, nil
}

func wireError(err error, path string) Object {
	e := Normalize(err)
	code := -32603
	switch e.Status {
	case 400:
		code = -32600
	case 401:
		code = -32001
	case 403:
		code = -32003
	case 404:
		code = -32004
	case 405:
		code = -32005
	case 409:
		code = -32009
	case 429:
		code = -32029
	}
	return Object{"error": Object{"json": Object{"message": e.Message, "code": code, "data": Object{"code": e.Code, "httpStatus": e.Status, "path": path}}}}
}

func wireResult(result any) Object { return Object{"result": Object{"data": superJSON(result)}} }

func (a *App) serveTRPC(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "POST" {
		HTTPError(w, Fail(405, "METHOD_NOT_SUPPORTED", "Use GET or POST"))
		return
	}
	names := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/trpc/"), ",")
	if len(names) > 64 {
		HTTPError(w, Fail(400, "BAD_REQUEST", "Too many batched procedures"))
		return
	}
	batched := r.URL.Query().Get("batch") == "1"
	bodyLimit := int64(16 << 20)
	if len(names) == 1 && names[0] == "admin.uploadBackup" && r.Method == "POST" {
		admin, e := a.Actor(r)
		if e != nil {
			HTTPError(w, e)
			return
		}
		if admin.Role != "ADMIN" {
			HTTPError(w, Fail(403, "FORBIDDEN", "Administrator access is required"))
			return
		}
		if e = csrf(r, admin); e != nil {
			HTTPError(w, e)
			return
		}
		bodyLimit = (maxBackupBytes * 4 / 3) + (2 << 20)
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Minute))
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(6 * time.Minute))
	}
	var raw []byte
	var err error
	if r.Method == "GET" {
		raw = []byte(r.URL.Query().Get("input"))
		if len(raw) > 1<<20 {
			HTTPError(w, Fail(413, "PAYLOAD_TOO_LARGE", "Request is too large"))
			return
		}
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, bodyLimit)
		raw, err = io.ReadAll(r.Body)
		if err != nil {
			HTTPError(w, Fail(413, "PAYLOAD_TOO_LARGE", "Request is too large"))
			return
		}
	}
	inputs := map[string]json.RawMessage{}
	if len(raw) > 0 {
		if batched {
			err = json.Unmarshal(raw, &inputs)
		} else {
			inputs["0"] = raw
		}
		if err != nil {
			HTTPError(w, Fail(400, "BAD_REQUEST", "Invalid procedure inputs"))
			return
		}
	}
	actor, actorErr := a.Actor(r)
	responses := make([]Object, 0, len(names))
	status := 200
	for i, name := range names {
		p, exists := a.Procedures[name]
		var result any
		if !exists {
			err = Fail(404, "NOT_FOUND", "Unknown procedure: "+name)
		} else if p.Access != "public" && actorErr != nil {
			err = actorErr
		} else if p.Mutation && r.Method != "POST" {
			err = Fail(405, "METHOD_NOT_SUPPORTED", "Mutations require POST")
		} else if p.Mutation && actor != nil {
			err = csrf(r, actor)
		} else {
			err = nil
		}
		if err == nil && p.Mutation && actor == nil && !a.rateAllowed(r) {
			err = Fail(429, "TOO_MANY_REQUESTS", "Too many requests")
		}
		var input Object
		if err == nil {
			input, err = decodeWire(inputs[strconv.Itoa(i)])
		}
		if err == nil {
			serialize := p.Mutation || strings.HasPrefix(name, "network.") || strings.HasPrefix(name, "networkMember.")
			if serialize {
				a.WriteMu.Lock()
			}
			// A previous item in the batch may revoke a session or change roles.
			actor, actorErr = a.Actor(r)
			if actorErr != nil && p.Access != "public" {
				err = actorErr
			} else if p.Mutation && actor != nil {
				err = csrf(r, actor)
			}
			if err == nil {
				result, err = a.Call(r.Context(), actor, name, input)
			}
			if serialize {
				a.WriteMu.Unlock()
			}
		}
		if err != nil {
			responses = append(responses, wireError(err, name))
			status = Normalize(err).Status
		} else {
			responses = append(responses, wireResult(result))
		}
	}
	if batched {
		if status != 200 {
			status = 207
		}
		JSON(w, status, responses)
	} else {
		JSON(w, status, responses[0])
	}
}

func (a *App) Emit(ctx context.Context, event string, data Object) {
	a.mu.Lock()
	for ch := range a.subscribers {
		select {
		case ch <- Event{event, Copy(data)}:
		default:
		}
	}
	a.mu.Unlock()
	a.deliverWebhooks(ctx, event, data)
}

func (a *App) events(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		HTTPError(w, Fail(405, "METHOD_NOT_SUPPORTED", "Use GET"))
		return
	}
	actor, err := a.Actor(r)
	if err != nil {
		HTTPError(w, err)
		return
	}
	nwid := r.URL.Query().Get("networkId")
	orgID := r.URL.Query().Get("organizationId")
	if nwid != "" {
		if _, err = a.RequireNetwork(r.Context(), actor, nwid, "READ_ONLY"); err != nil {
			HTTPError(w, err)
			return
		}
	}
	if orgID != "" {
		if _, err = a.RequireOrg(r.Context(), actor, orgID, "READ_ONLY"); err != nil {
			HTTPError(w, err)
			return
		}
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		HTTPError(w, Fail(500, "INTERNAL_SERVER_ERROR", "Streaming unavailable"))
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	_, _ = io.WriteString(w, ": connected\n\n")
	flusher.Flush()
	ch := make(chan Event, 32)
	a.mu.Lock()
	a.subscribers[ch] = struct{}{}
	a.mu.Unlock()
	defer func() { a.mu.Lock(); delete(a.subscribers, ch); a.mu.Unlock() }()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if _, err := a.Actor(r); err != nil {
				return
			}
			_, _ = io.WriteString(w, ": keepalive\n\n")
			flusher.Flush()
		case event := <-ch:
			current, err := a.Actor(r)
			if err != nil {
				return
			}
			n := Str(event.Data["nwid"])
			o := Str(event.Data["organizationId"])
			if nwid != "" && n != nwid || orgID != "" && o != orgID {
				continue
			}
			if n != "" {
				if _, err := a.RequireNetwork(r.Context(), current, n, "READ_ONLY"); err != nil {
					continue
				}
			} else if o != "" {
				if _, err := a.RequireOrg(r.Context(), current, o, "READ_ONLY"); err != nil {
					continue
				}
			} else if current.Role != "ADMIN" {
				continue
			}
			payload, _ := json.Marshal(event.Data)
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.Name, payload)
			flusher.Flush()
		}
	}
}

func (a *App) BaseURL(r *http.Request) string {
	if a.Config.PublicURL != "" {
		return strings.TrimRight(a.Config.PublicURL, "/")
	}
	scheme := "http"
	if a.Config.SecureCookie || r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func SameOriginURL(base, value string) bool {
	u, e := url.Parse(value)
	b, be := url.Parse(base)
	return e == nil && be == nil && u.User == nil && u.Scheme == b.Scheme && u.Host == b.Host
}
