// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/geekip/ztnet-go/internal/store"
	"github.com/geekip/ztnet-go/internal/zerotier"
)

const (
	integrationNetwork = "abcdef1234000001"
	integrationNode    = "1234567890"
	integrationSecret  = "controller-secret-must-never-reach-browser"
	integrationPass    = "initial-admin-password"
)

type controllerMock struct {
	mu           sync.Mutex
	calls        atomic.Int32
	forcedStatus atomic.Int32
	network      zerotier.Object
	member       zerotier.Object
	lastPatch    zerotier.Object
	lastPath     string
}

func (m *controllerMock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.calls.Add(1)
	if r.Header.Get("X-ZT1-Auth") != integrationSecret {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if code := m.forcedStatus.Load(); code != 0 {
		w.WriteHeader(int(code))
		fmt.Fprint(w, `{"error":"`+integrationSecret+`"}`)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	encode := func(value any) { _ = json.NewEncoder(w).Encode(value) }
	patch := func(target zerotier.Object) {
		var input zerotier.Object
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		m.lastPatch, m.lastPath = input, r.URL.Path
		for key, value := range input {
			target[key] = value
		}
		encode(target)
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /status":
		encode(zerotier.Object{"address": "abcdef1234", "version": "1.16.2", "online": true})
	case "GET /controller/network":
		encode([]string{integrationNetwork})
	case "GET /controller/network/" + integrationNetwork:
		encode(m.network)
	case "POST /controller/network/abcdef1234______":
		patch(m.network)
	case "POST /controller/network/" + integrationNetwork:
		patch(m.network)
	case "DELETE /controller/network/" + integrationNetwork:
		w.WriteHeader(http.StatusNoContent)
	case "GET /controller/network/" + integrationNetwork + "/member":
		encode(map[string]int{integrationNode: 1})
	case "GET /controller/network/" + integrationNetwork + "/member/" + integrationNode:
		encode(m.member)
	case "POST /controller/network/" + integrationNetwork + "/member/" + integrationNode:
		patch(m.member)
	case "DELETE /controller/network/" + integrationNetwork + "/member/" + integrationNode:
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
		encode(map[string]string{"error": "not found"})
	}
}

type integrationFixture struct {
	api        *httptest.Server
	upstream   *httptest.Server
	db         *store.Store
	dbPath     string
	controller *zerotier.Client
	mock       *controllerMock
	browser    *http.Client
	assets     fs.FS
	csrf       string
}

func newIntegrationFixture(t *testing.T) *integrationFixture {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CreateUser(context.Background(), "admin", integrationPass); err != nil {
		db.Close()
		t.Fatal(err)
	}
	mock := &controllerMock{
		network: zerotier.Object{
			"id": integrationNetwork, "name": "Office", "private": true,
			"enableBroadcast": true, "routes": []any{}, "ipAssignmentPools": []any{},
		},
		member: zerotier.Object{
			"id": integrationNode, "authorized": true, "ipAssignments": []string{"10.24.0.2"},
			"activeBridge": true, "noAutoAssignIps": true,
		},
	}
	upstream := httptest.NewServer(mock)
	tokenFile := filepath.Join(dir, "authtoken.secret")
	if err := os.WriteFile(tokenFile, []byte(integrationSecret), 0600); err != nil {
		t.Fatal(err)
	}
	controller, err := zerotier.New(upstream.URL, tokenFile, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	assets := fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte(`<!doctype html><title>ZTNET Go</title><div id="root"></div>`)},
		"assets/app.js": &fstest.MapFile{Data: []byte(`console.log("panel")`)},
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &integrationFixture{
		upstream: upstream, db: db, dbPath: filepath.Join(dir, "app.db"), controller: controller,
		mock: mock, assets: assets, browser: &http.Client{Jar: jar, Timeout: 5 * time.Second},
	}
	f.api = httptest.NewServer(New(db, controller, assets, false, "test-version"))
	t.Cleanup(func() {
		f.api.Close()
		f.upstream.Close()
		f.db.Close()
	})
	return f
}

func (f *integrationFixture) request(t *testing.T, method, path, body string, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, f.api.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	res, err := f.browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(integrationSecret)) || strings.Contains(fmt.Sprint(res.Header), integrationSecret) {
		t.Fatal("controller token leaked in HTTP response")
	}
	return res.StatusCode, res.Header.Clone(), data
}

func decodeObject(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("decode JSON %q: %v", data, err)
	}
	return result
}

func assertStatus(t *testing.T, got, want int, body []byte) {
	t.Helper()
	if got != want {
		t.Fatalf("HTTP %d, want %d: %s", got, want, body)
	}
}

func (f *integrationFixture) login(t *testing.T, password string) http.Header {
	t.Helper()
	input, _ := json.Marshal(map[string]string{"username": "admin", "password": password})
	status, headers, body := f.request(t, "POST", "/api/auth/login", string(input), map[string]string{"Origin": f.api.URL})
	assertStatus(t, status, http.StatusOK, body)
	response := decodeObject(t, body)
	if response["authenticated"] != true {
		t.Fatal("login did not return authenticated session")
	}
	f.csrf, _ = response["csrfToken"].(string)
	if f.csrf == "" {
		t.Fatal("login did not return CSRF token")
	}
	return headers
}

func (f *integrationFixture) mutationHeaders() map[string]string {
	return map[string]string{"Origin": f.api.URL, "X-CSRF-Token": f.csrf}
}

func TestHTTPAuthenticationCSRFAndCrossOriginBoundaries(t *testing.T) {
	f := newIntegrationFixture(t)
	status, _, body := f.request(t, "GET", "/api/auth/session", "", nil)
	assertStatus(t, status, http.StatusOK, body)
	if decodeObject(t, body)["authenticated"] != false {
		t.Fatal("anonymous session is marked authenticated")
	}
	status, _, body = f.request(t, "GET", "/api/networks", "", nil)
	assertStatus(t, status, http.StatusUnauthorized, body)
	status, _, body = f.request(t, "PATCH", "/api/networks/"+integrationNetwork, `{"private":false}`, nil)
	assertStatus(t, status, http.StatusUnauthorized, body)
	status, _, body = f.request(t, "POST", "/api/auth/login", `{"username":"admin","password":"`+integrationPass+`"}`, map[string]string{"Origin": "https://unrelated.example"})
	assertStatus(t, status, http.StatusForbidden, body)
	status, _, body = f.request(t, "POST", "/api/auth/login", `{"username":"admin","password":"`+integrationPass+`"}`, map[string]string{"Sec-Fetch-Site": "cross-site"})
	assertStatus(t, status, http.StatusForbidden, body)
	if f.mock.calls.Load() != 0 {
		t.Fatal("authentication failures reached ZeroTier")
	}
	headers := f.login(t, integrationPass)
	response := &http.Response{Header: headers}
	var cookie *http.Cookie
	for _, candidate := range response.Cookies() {
		if candidate.Name == sessionCookie {
			cookie = candidate
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" || cookie.Value == "" || cookie.Value == f.csrf {
		t.Fatalf("unsafe session cookie: %+v", cookie)
	}
	status, _, body = f.request(t, "GET", "/api/auth/session", "", nil)
	assertStatus(t, status, http.StatusOK, body)
	if decodeObject(t, body)["csrfToken"] != f.csrf {
		t.Fatal("session restoration changed CSRF token unexpectedly")
	}
	for _, headers := range []map[string]string{
		{"Origin": f.api.URL},
		{"Origin": f.api.URL, "X-CSRF-Token": "incorrect"},
		{"Origin": "https://unrelated.example", "X-CSRF-Token": f.csrf},
	} {
		status, _, body = f.request(t, "PATCH", "/api/networks/"+integrationNetwork, `{"private":false}`, headers)
		assertStatus(t, status, http.StatusForbidden, body)
	}
	if f.mock.calls.Load() != 0 {
		t.Fatal("CSRF failures reached ZeroTier")
	}
	status, _, body = f.request(t, "PATCH", "/api/networks/"+integrationNetwork, `{"private":false}`, f.mutationHeaders())
	assertStatus(t, status, http.StatusOK, body)
	if f.mock.calls.Load() != 1 {
		t.Fatal("valid same-origin mutation did not reach controller exactly once")
	}
	status, headers, body = f.request(t, "POST", "/api/auth/logout", `{}`, f.mutationHeaders())
	assertStatus(t, status, http.StatusOK, body)
	if !strings.Contains(headers.Get("Set-Cookie"), "Max-Age=0") {
		t.Fatal("logout did not clear cookie")
	}
	status, _, body = f.request(t, "GET", "/api/networks", "", nil)
	assertStatus(t, status, http.StatusUnauthorized, body)
}

func TestHTTPRejectsInvalidPatchesBeforeCallingController(t *testing.T) {
	f := newIntegrationFixture(t)
	f.login(t, integrationPass)
	tests := []struct{ path, body string }{
		{"/api/networks/" + integrationNetwork, `{"unknown":true}`},
		{"/api/networks/" + integrationNetwork, `{"routes":[{"target":"invalid","via":null}]}`},
		{"/api/networks/" + integrationNetwork, `{"routes":[{"target":"10.0.0.0/24","via":"fd00::1"}]}`},
		{"/api/networks/" + integrationNetwork, `{"ipAssignmentPools":[{"ipRangeStart":"10.0.0.9","ipRangeEnd":"10.0.0.2"}]}`},
		{"/api/networks/" + integrationNetwork, `{"v4AssignMode":{"unexpected":true}}`},
		{"/api/networks/" + integrationNetwork, `{"mtu":10}`},
		{"/api/networks/" + integrationNetwork, `{"private":false} {"private":true}`},
		{"/api/networks/invalid-id", `{"name":"Office"}`},
		{"/api/networks/" + integrationNetwork + "/members/" + integrationNode, `{"ipAssignments":["not-an-IP"]}`},
		{"/api/networks/" + integrationNetwork + "/members/" + integrationNode, `{"ipAssignments":["10.0.0.2","10.0.0.2"]}`},
		{"/api/networks/" + integrationNetwork + "/members/" + integrationNode, `{"authorized":true,"identity":"injected"}`},
	}
	for _, test := range tests {
		t.Run(test.body, func(t *testing.T) {
			before := f.mock.calls.Load()
			status, _, body := f.request(t, "PATCH", test.path, test.body, f.mutationHeaders())
			assertStatus(t, status, http.StatusBadRequest, body)
			if f.mock.calls.Load() != before {
				t.Fatal("invalid patch reached controller")
			}
		})
	}
	headers := f.mutationHeaders()
	headers["Content-Type"] = "text/plain"
	status, _, body := f.request(t, "PATCH", "/api/networks/"+integrationNetwork, `{"private":false}`, headers)
	assertStatus(t, status, http.StatusUnsupportedMediaType, body)
}

func TestHTTPFalseEmptyArraysAndMetadataSurviveRestart(t *testing.T) {
	f := newIntegrationFixture(t)
	f.login(t, integrationPass)
	status, _, body := f.request(t, "PATCH", "/api/networks/"+integrationNetwork, `{"private":false,"enableBroadcast":false,"routes":[],"ipAssignmentPools":[],"v4AssignMode":{"zt":false}}`, f.mutationHeaders())
	assertStatus(t, status, http.StatusOK, body)
	f.mock.mu.Lock()
	patch := f.mock.lastPatch
	f.mock.mu.Unlock()
	if patch["private"] != false || patch["enableBroadcast"] != false || !reflect.DeepEqual(patch["routes"], []any{}) || !reflect.DeepEqual(patch["ipAssignmentPools"], []any{}) {
		t.Fatalf("false/empty network settings were dropped: %+v", patch)
	}
	status, _, body = f.request(t, "PATCH", "/api/networks/"+integrationNetwork+"/members/"+integrationNode, `{"authorized":false,"ipAssignments":[],"activeBridge":false,"noAutoAssignIps":false,"name":"Office Router","note":"rack 2"}`, f.mutationHeaders())
	assertStatus(t, status, http.StatusOK, body)
	f.mock.mu.Lock()
	patch = f.mock.lastPatch
	f.mock.mu.Unlock()
	if patch["authorized"] != false || patch["activeBridge"] != false || patch["noAutoAssignIps"] != false || !reflect.DeepEqual(patch["ipAssignments"], []any{}) {
		t.Fatalf("false/empty member settings were dropped: %+v", patch)
	}
	if _, ok := patch["name"]; ok {
		t.Fatal("UI-owned metadata was sent to controller")
	}
	if _, ok := patch["note"]; ok {
		t.Fatal("UI-owned note was sent to controller")
	}
	f.api.Close()
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	f.db, err = store.Open(f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	f.api = httptest.NewServer(New(f.db, f.controller, f.assets, false, "test-version"))
	status, _, body = f.request(t, "GET", "/api/networks/"+integrationNetwork+"/members", "", nil)
	assertStatus(t, status, http.StatusOK, body)
	response := decodeObject(t, body)
	members := response["members"].([]any)
	member := members[0].(map[string]any)
	if member["name"] != "Office Router" || member["note"] != "rack 2" || member["authorized"] != false {
		t.Fatalf("member data did not survive restart: %+v", member)
	}
	status, _, body = f.request(t, "GET", "/api/audit", "", nil)
	assertStatus(t, status, http.StatusOK, body)
	if len(decodeObject(t, body)["events"].([]any)) < 3 {
		t.Fatal("login and management actions were not audited")
	}
}

func TestHTTPPasswordChangeRevokesExistingSessions(t *testing.T) {
	f := newIntegrationFixture(t)
	f.login(t, integrationPass)
	status, _, body := f.request(t, "POST", "/api/auth/password", `{"currentPassword":"incorrect","newPassword":"replacement-admin-password"}`, f.mutationHeaders())
	assertStatus(t, status, http.StatusBadRequest, body)
	status, _, body = f.request(t, "GET", "/api/networks", "", nil)
	assertStatus(t, status, http.StatusOK, body)
	// Keep an independent client holding the old cookie to test server-side
	// revocation, not merely the browser honoring Set-Cookie deletion.
	oldBrowser := *f.browser
	oldJar, _ := cookiejar.New(nil)
	request, _ := http.NewRequest("GET", f.api.URL, nil)
	oldJar.SetCookies(request.URL, f.browser.Jar.Cookies(request.URL))
	oldBrowser.Jar = oldJar
	status, _, body = f.request(t, "POST", "/api/auth/password", `{"currentPassword":"`+integrationPass+`","newPassword":"replacement-admin-password"}`, f.mutationHeaders())
	assertStatus(t, status, http.StatusOK, body)
	f.browser = &oldBrowser
	status, _, body = f.request(t, "GET", "/api/networks", "", nil)
	assertStatus(t, status, http.StatusUnauthorized, body)
	f.login(t, "replacement-admin-password")
	status, _, body = f.request(t, "GET", "/api/networks", "", nil)
	assertStatus(t, status, http.StatusOK, body)
}

func TestHTTPUpstreamErrorsDoNotExposeControllerToken(t *testing.T) {
	f := newIntegrationFixture(t)
	f.login(t, integrationPass)
	for _, test := range []struct{ upstream, expected int }{{401, 502}, {403, 502}, {404, 404}, {500, 502}} {
		f.mock.forcedStatus.Store(int32(test.upstream))
		status, _, body := f.request(t, "GET", "/api/controller/status", "", nil)
		assertStatus(t, status, test.expected, body)
		if strings.Contains(string(body), integrationSecret) {
			t.Fatal("upstream error leaked controller token")
		}
	}
}

func TestHTTPStaticAssetsAndAPINotFound(t *testing.T) {
	f := newIntegrationFixture(t)
	for _, path := range []string{"/", "/networks", "/networks/" + integrationNetwork} {
		status, headers, body := f.request(t, "GET", path, "", nil)
		assertStatus(t, status, http.StatusOK, body)
		if !strings.HasPrefix(headers.Get("Content-Type"), "text/html") || !strings.Contains(string(body), `id="root"`) {
			t.Fatalf("SPA fallback failed for %s", path)
		}
		if headers.Get("X-Content-Type-Options") != "nosniff" || headers.Get("Content-Security-Policy") == "" {
			t.Fatal("security response headers are missing")
		}
	}
	status, headers, body := f.request(t, "GET", "/assets/app.js", "", nil)
	assertStatus(t, status, http.StatusOK, body)
	if !strings.Contains(headers.Get("Cache-Control"), "immutable") {
		t.Fatal("fingerprinted assets are not cached")
	}
	status, _, body = f.request(t, "HEAD", "/assets/app.js", "", nil)
	assertStatus(t, status, http.StatusOK, body)
	if len(body) != 0 {
		t.Fatal("HEAD returned a body")
	}
	status, headers, body = f.request(t, "GET", "/api/not-a-real-endpoint", "", nil)
	assertStatus(t, status, http.StatusNotFound, body)
	if headers.Get("Cache-Control") != "no-store" || !strings.HasPrefix(headers.Get("Content-Type"), "application/json") {
		t.Fatal("unknown API route fell back to SPA or became cacheable")
	}
	status, _, body = f.request(t, "GET", "/assets/missing.js", "", nil)
	assertStatus(t, status, http.StatusNotFound, body)
	status, _, body = f.request(t, "GET", "/.env", "", nil)
	assertStatus(t, status, http.StatusNotFound, body)
	status, _, body = f.request(t, "POST", "/", `{}`, nil)
	assertStatus(t, status, http.StatusMethodNotAllowed, body)
}
