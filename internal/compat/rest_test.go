// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func restTestRequest(t *testing.T, a *App, method, path, token string, body Object) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if e := json.NewEncoder(&buf).Encode(body); e != nil {
			t.Fatal(e)
		}
	}
	r := httptest.NewRequest(method, "https://ztnet.example/api/v1"+path, &buf)
	if token != "" {
		r.Header.Set("x-ztnet-auth", token)
	}
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	return w
}
func accountAPIToken(t *testing.T, a *App, actor *Actor, scope string) string {
	t.Helper()
	v := Obj(mustAccountCall(t, a, actor, "auth.addApiToken", Object{"name": "Test REST API", "daysToExpire": "never", "apiAuthorizationType": []any{scope}}))
	return Str(v["token"])
}

func TestRESTTokenScopesAndOrganizationNetworkBinding(t *testing.T) {
	a, controller := newAccountsTestApp(t)
	ctx := context.Background()
	admin := newAccountActor(t, a, "admin@example.com", "ADMIN")
	user := newAccountActor(t, a, "user@example.com", "USER")
	orgA := createTestOrg(t, a, admin, "Org Alpha")
	orgB := createTestOrg(t, a, admin, "Org Beta")
	mustAccountCall(t, a, admin, "org.addUser", Object{"organizationId": orgA, "userId": Str(user.ID), "organizationRole": "USER"})
	mustAccountCall(t, a, admin, "org.addUser", Object{"organizationId": orgB, "userId": Str(user.ID), "organizationRole": "READ_ONLY"})
	personal := accountAPIToken(t, a, user, "PERSONAL")
	orgToken := accountAPIToken(t, a, user, "ORGANIZATION")
	if w := restTestRequest(t, a, "GET", "/network", "", nil); w.Code != 401 {
		t.Fatalf("missing token: %d %s", w.Code, w.Body.String())
	}
	if w := restTestRequest(t, a, "GET", "/org", personal, nil); w.Code != 403 {
		t.Fatalf("personal scope read orgs: %d %s", w.Code, w.Body.String())
	}
	if w := restTestRequest(t, a, "POST", "/network", orgToken, Object{"name": "Wrong scope"}); w.Code != 403 {
		t.Fatalf("org scope created personal network: %d %s", w.Code, w.Body.String())
	}
	created := Obj(mustAccountCall(t, a, user, "org.createOrgNetwork", Object{"organizationId": orgA, "networkName": "Alpha network"}))
	nwid := Str(created["nwid"])
	if nwid == "" {
		nwid = Str(created["id"])
	}
	if w := restTestRequest(t, a, "GET", "/org/"+orgB+"/network/"+nwid, orgToken, nil); w.Code != 404 {
		t.Fatalf("org/network path confusion: %d %s", w.Code, w.Body.String())
	}
	if w := restTestRequest(t, a, "POST", "/org/"+orgB+"/network", orgToken, Object{"name": "Denied"}); w.Code != 403 {
		t.Fatalf("read-only organization member wrote: %d %s", w.Code, w.Body.String())
	}
	if w := restTestRequest(t, a, "POST", "/org/"+orgA+"/network/"+nwid, orgToken, Object{"isAdmin": true}); w.Code != 400 {
		t.Fatalf("unknown network field: %d %s", w.Code, w.Body.String())
	}
	controller.members[nwid] = []Object{{"id": "0123456789", "authorized": true, "ipAssignments": []any{"10.0.0.2"}}}
	if _, e := a.ensureMemberMetadata(ctx, nwid, "0123456789"); e != nil {
		t.Fatal(e)
	}
	w := restTestRequest(t, a, "POST", "/org/"+orgA+"/network/"+nwid+"/member/0123456789", orgToken, Object{"authorized": false, "ipAssignments": []any{}})
	if w.Code != 200 {
		t.Fatalf("false/empty member patch: %d %s", w.Code, w.Body.String())
	}
	var m Object
	if e := json.Unmarshal(w.Body.Bytes(), &m); e != nil {
		t.Fatal(e)
	}
	if Bool(m["authorized"]) || len(Arr(m["ipAssignments"])) != 0 {
		t.Fatalf("false or empty patch lost: %#v", m)
	}
	if w = restTestRequest(t, a, "GET", "/stats", personal, nil); w.Code != 403 {
		t.Fatalf("non-admin stats allowed: %d", w.Code)
	}
}

func TestRESTFirstAccountBootstrapAndNoCookieAuthority(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	w := restTestRequest(t, a, "POST", "/user", "", Object{"email": "bootstrap@example.com", "name": "Bootstrap", "password": accountTestPassword, "generateApiToken": true})
	if w.Code != 200 {
		t.Fatalf("bootstrap: %d %s", w.Code, w.Body.String())
	}
	var result Object
	if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
		t.Fatal(e)
	}
	if Obj(result["user"])["role"] != "ADMIN" || Str(result["apiToken"]) == "" {
		t.Fatalf("bootstrap result: %#v", result)
	}
	w = restTestRequest(t, a, "POST", "/user", "", Object{"email": "another@example.com", "name": "Another", "password": accountTestPassword})
	if w.Code != 401 {
		t.Fatalf("second anonymous account creation allowed: %d", w.Code)
	}
	w = restTestRequest(t, a, "GET", "/stats", Str(result["apiToken"]), nil)
	if w.Code != 200 {
		t.Fatalf("admin stats: %d %s", w.Code, w.Body.String())
	}
	id, _ := accountID(Obj(result["user"])["id"])
	session, e := a.Store.NewSession(context.Background(), id, 3600000000000)
	if e != nil {
		t.Fatal(e)
	}
	r := httptest.NewRequest("GET", "https://ztnet.example/api/v1/stats", nil)
	r.AddCookie(&http.Cookie{Name: CookieName, Value: session.Token})
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, r)
	if rec.Code != 401 {
		t.Fatalf("REST authenticated using a browser cookie: %d", rec.Code)
	}
}
