// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/geekip/ztnet-go/internal/compat"
	"github.com/geekip/ztnet-go/internal/store"
	"github.com/geekip/ztnet-go/internal/zerotier"
)

const sessionCookie = "ztnet_session"

type Controller interface {
	Status(context.Context) (zerotier.Object, error)
	Networks(context.Context) ([]zerotier.Object, error)
	CreateNetwork(context.Context, zerotier.Object) (zerotier.Object, error)
	Network(context.Context, string) (zerotier.Object, error)
	UpdateNetwork(context.Context, string, zerotier.Object) (zerotier.Object, error)
	DeleteNetwork(context.Context, string) error
	Members(context.Context, string) ([]zerotier.Object, error)
	Member(context.Context, string, string) (zerotier.Object, error)
	UpdateMember(context.Context, string, string, zerotier.Object) (zerotier.Object, error)
	DeleteMember(context.Context, string, string) error
}

type Server struct {
	db            *store.Store
	controller    Controller
	assets        fs.FS
	secureCookie  bool
	version       string
	mux           *http.ServeMux
	limiter       loginLimiter
	compatibility *compat.App
}

func (s *Server) WithCompatibility(app *compat.App) *Server {
	s.compatibility = app
	s.controller = app.Controller
	return s
}

type authHandler func(http.ResponseWriter, *http.Request, store.Session)

func New(db *store.Store, controller Controller, assets fs.FS, secureCookie bool, version string) *Server {
	s := &Server{
		db: db, controller: controller, assets: assets, secureCookie: secureCookie, version: version,
		mux: http.NewServeMux(), limiter: loginLimiter{attempts: make(map[string]attempt)},
	}
	s.mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": s.version})
	})
	s.mux.HandleFunc("GET /api/auth/session", s.session)
	s.mux.HandleFunc("POST /api/auth/login", s.login)
	s.mux.HandleFunc("POST /api/auth/logout", s.authorized(s.logout))
	s.mux.HandleFunc("POST /api/auth/password", s.authorized(s.password))
	s.mux.HandleFunc("GET /api/controller/status", s.authorized(s.status))
	s.mux.HandleFunc("GET /api/networks", s.authorized(s.networks))
	s.mux.HandleFunc("POST /api/networks", s.authorized(s.createNetwork))
	s.mux.HandleFunc("GET /api/networks/{nwid}", s.authorized(s.network))
	s.mux.HandleFunc("PATCH /api/networks/{nwid}", s.authorized(s.updateNetwork))
	s.mux.HandleFunc("DELETE /api/networks/{nwid}", s.authorized(s.deleteNetwork))
	s.mux.HandleFunc("GET /api/networks/{nwid}/members", s.authorized(s.members))
	s.mux.HandleFunc("PATCH /api/networks/{nwid}/members/{nodeid}", s.authorized(s.updateMember))
	s.mux.HandleFunc("DELETE /api/networks/{nwid}/members/{nodeid}", s.authorized(s.deleteMember))
	s.mux.HandleFunc("GET /api/audit", s.authorized(s.audit))
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "API endpoint not found")
	})
	s.mux.HandleFunc("/", s.static)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; object-src 'none'; form-action 'self'")
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Cache-Control", "no-store")
	}
	// Same-origin validation also protects the login endpoint from login CSRF.
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
		if !s.validOrigin(r) {
			writeError(w, http.StatusForbidden, "invalid_origin", "Cross-origin requests are not allowed")
			return
		}
		if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
			writeError(w, http.StatusForbidden, "invalid_origin", "Cross-site requests are not allowed")
			return
		}
	}
	if s.compatibility != nil && s.compatibility.Handles(r.URL.Path) {
		s.compatibility.ServeHTTP(w, r)
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) validOrigin(r *http.Request) bool {
	values := r.Header.Values("Origin")
	if len(values) == 0 {
		return true // Non-browser clients may omit Origin.
	}
	if len(values) != 1 {
		return false
	}
	got := originKey(values[0])
	if got == "" {
		return false
	}
	scheme := "http"
	if s.secureCookie || r.TLS != nil {
		scheme = "https"
		if !strings.HasPrefix(got, "https://") {
			return false
		}
	}
	// The external origin is authoritative even when a proxy rewrites Host.
	// Never extend the allowlist with client-supplied forwarding headers.
	want := scheme + "://" + r.Host
	if s.compatibility != nil && s.compatibility.Config.PublicURL != "" {
		want = s.compatibility.Config.PublicURL
	}
	return strings.EqualFold(got, originKey(want))
}

// Return an empty key for malformed origins. Keep IPv6 brackets and distinguish
// non-default ports, but treat explicit HTTP :80 and HTTPS :443 as implicit.
func originKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") ||
		strings.ContainsAny(raw, "?#") || (u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	host := u.Host
	if u.Port() == "" {
		if u.Scheme == "https" {
			host += ":443"
		} else {
			host += ":80"
		}
	}
	return u.Scheme + "://" + host
}

func (s *Server) authorized(next authHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Alpha-1 routes have no organization parameters. Preserve them for
		// existing administrators while preventing a multi-user access bypass.
		if s.compatibility != nil {
			actor, err := s.compatibility.Actor(r)
			if err != nil {
				compat.HTTPError(w, err)
				return
			}
			if actor.Role != "ADMIN" {
				writeError(w, 403, "forbidden", "The legacy API requires administrator access; use /api/v1 with a scoped token")
				return
			}
		}
		session, err := s.readSession(r)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) || errors.Is(err, http.ErrNoCookie) {
				writeError(w, http.StatusUnauthorized, "unauthorized", "Please sign in")
			} else {
				internalError(w, err)
			}
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			token := r.Header.Get("X-CSRF-Token")
			if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(session.CSRFToken)) != 1 {
				writeError(w, http.StatusForbidden, "invalid_csrf", "CSRF token is missing or invalid")
				return
			}
		}
		if nwid := r.PathValue("nwid"); nwid != "" && !validID(nwid, 16) {
			writeError(w, http.StatusBadRequest, "invalid_network_id", "Network ID must be 16 lowercase hexadecimal characters")
			return
		}
		if nodeid := r.PathValue("nodeid"); nodeid != "" && !validID(nodeid, 10) {
			writeError(w, http.StatusBadRequest, "invalid_node_id", "Node ID must be 10 lowercase hexadecimal characters")
			return
		}
		next(w, r, session)
	}
}

func (s *Server) readSession(r *http.Request) (store.Session, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return store.Session{}, err
	}
	return s.db.LookupSession(r.Context(), cookie.Value)
}

func sessionResponse(session store.Session) map[string]any {
	return map[string]any{
		"authenticated": true, "user": map[string]string{"username": session.User.Username}, "csrfToken": session.CSRFToken,
	}
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	session, err := s.readSession(r)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, http.ErrNoCookie) {
		writeJSON(w, http.StatusOK, map[string]bool{"authenticated": false})
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sessionResponse(session))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if !s.limiter.allow(host, time.Now()) {
		w.Header().Set("Retry-After", "300")
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many login attempts; try again in five minutes")
		return
	}
	user, err := s.db.Authenticate(r.Context(), input.Username, input.Password)
	if errors.Is(err, store.ErrInvalidCredentials) {
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "Incorrect username or password")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	session, err := s.db.NewSession(r.Context(), user.ID, 12*time.Hour)
	if err != nil {
		internalError(w, err)
		return
	}
	if old, err := r.Cookie(sessionCookie); err == nil {
		if err := s.db.DeleteSession(r.Context(), old.Value); err != nil {
			slog.Warn("remove old login session", "error", err)
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: session.Token, Path: "/", HttpOnly: true, Secure: s.secureCookie,
		SameSite: http.SameSiteStrictMode, Expires: session.ExpiresAt, MaxAge: 12 * 60 * 60,
	})
	s.limiter.reset(host)
	s.record(r.Context(), user.Username, "auth.login", user.Username)
	writeJSON(w, http.StatusOK, sessionResponse(session))
}

func (s *Server) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: s.secureCookie,
		SameSite: http.SameSiteStrictMode, MaxAge: -1, Expires: time.Unix(1, 0),
	})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, session store.Session) {
	cookie, _ := r.Cookie(sessionCookie)
	if err := s.db.DeleteSession(r.Context(), cookie.Value); err != nil {
		internalError(w, err)
		return
	}
	s.clearCookie(w)
	s.record(r.Context(), session.User.Username, "auth.logout", session.User.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) password(w http.ResponseWriter, r *http.Request, session store.Session) {
	var input struct {
		Current string `json:"currentPassword"`
		New     string `json:"newPassword"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if len(input.New) < 12 || len(input.New) > 128 {
		writeError(w, http.StatusBadRequest, "invalid_password", "Password must be 12–128 bytes")
		return
	}
	err := s.db.ChangePassword(r.Context(), session.User.ID, input.Current, input.New)
	if errors.Is(err, store.ErrInvalidCredentials) {
		writeError(w, http.StatusBadRequest, "invalid_credentials", "Current password is incorrect")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	s.clearCookie(w)
	s.record(r.Context(), session.User.Username, "auth.password_changed", session.User.Username)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) status(w http.ResponseWriter, r *http.Request, _ store.Session) {
	result, err := s.controller.Status(r.Context())
	if err != nil {
		upstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connected": true, "controller": result})
}

func (s *Server) audit(w http.ResponseWriter, r *http.Request, _ store.Session) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 200 {
			writeError(w, http.StatusBadRequest, "invalid_limit", "Limit must be between 1 and 200")
			return
		}
		limit = value
	}
	events, err := s.db.ListAudit(r.Context(), limit)
	if err != nil {
		internalError(w, err)
		return
	}
	if events == nil {
		events = []store.AuditEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) record(ctx context.Context, actor, action, target string) {
	if err := s.db.AddAudit(ctx, actor, action, target, ""); err != nil {
		slog.Error("write audit event after completed operation", "action", action, "target", target, "error", err)
	}
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed")
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	if strings.HasPrefix(name, ".") || strings.Contains(name, "/.") {
		http.NotFound(w, r)
		return
	}
	content, err := fs.ReadFile(s.assets, name)
	if err != nil && path.Ext(name) == "" {
		name = "index.html"
		content, err = fs.ReadFile(s.assets, name)
	}
	if err != nil {
		if name == "index.html" {
			writeError(w, http.StatusServiceUnavailable, "frontend_not_built", "Build the frontend with scripts/build.sh before serving the UI")
		} else {
			http.NotFound(w, r)
		}
		return
	}
	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" {
		contentType = http.DetectContentType(content)
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(content)
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "invalid_content_type", "Use Content-Type: application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON body or unknown field")
		return false
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid_json", "Request must contain one JSON object")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Debug("write response", "error", err)
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func internalError(w http.ResponseWriter, err error) {
	slog.Error("request failed", "error", err)
	writeError(w, http.StatusInternalServerError, "internal_error", "The operation could not be completed")
}

func upstreamError(w http.ResponseWriter, err error) {
	var upstream *zerotier.UpstreamError
	if errors.As(err, &upstream) {
		if upstream.StatusCode == http.StatusNotFound {
			writeError(w, http.StatusNotFound, "not_found", "The network or member was not found")
			return
		}
		if upstream.StatusCode == http.StatusUnauthorized || upstream.StatusCode == http.StatusForbidden {
			writeError(w, http.StatusBadGateway, "controller_auth_failed", "ZeroTier rejected authentication; check the configured token file and management access")
			return
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		writeError(w, http.StatusGatewayTimeout, "controller_timeout", "The ZeroTier controller timed out")
		return
	}
	slog.Warn("controller request failed", "error", err)
	writeError(w, http.StatusBadGateway, "controller_unavailable", "Cannot complete the ZeroTier request; check the controller address, token file, and service logs")
}

func validID(id string, length int) bool {
	if len(id) != length {
		return false
	}
	for _, ch := range id {
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			return false
		}
	}
	return true
}

type attempt struct {
	start time.Time
	count int
}

type loginLimiter struct {
	mu       sync.Mutex
	attempts map[string]attempt
}

func (l *loginLimiter) allow(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, item := range l.attempts {
		if now.Sub(item.start) >= 5*time.Minute {
			delete(l.attempts, key)
		}
	}
	item := l.attempts[ip]
	if item.count >= 10 {
		return false
	}
	if len(l.attempts) >= 10000 && item.count == 0 {
		return false
	}
	if item.count == 0 {
		item.start = now
	}
	item.count++
	l.attempts[ip] = item
	return true
}

func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	delete(l.attempts, ip)
	l.mu.Unlock()
}

func invalidInput(w http.ResponseWriter, err error) {
	writeError(w, http.StatusBadRequest, "invalid_input", fmt.Sprint(err))
}
