// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAllUpstreamBrowserProceduresAreRegistered(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	raw, err := os.ReadFile("../../web/src/compat/procedure-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]map[string]string
	if err = json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	count := 0
	for group, procedures := range manifest {
		for name, kind := range procedures {
			count++
			path := group + "." + name
			p, ok := a.Procedures[path]
			if !ok {
				t.Errorf("missing original UI procedure %s", path)
				continue
			}
			if p.Mutation != (kind == "useMutation") {
				t.Errorf("%s method mismatches original UI", path)
			}
			if _, err := a.Call(context.Background(), nil, path, Object{}); p.Access != "public" && (err == nil || Normalize(err).Status != 401) {
				t.Errorf("%s is not protected", path)
			}
		}
	}
	if count < 130 {
		t.Fatal("unexpectedly incomplete original UI manifest", count)
	}
}

func TestTRPCBatchSessionCSRFAndDateWireContract(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	admin := newAccountActor(t, a, "admin@example.com", "ADMIN")
	server := httptest.NewServer(a)
	defer server.Close()
	login, err := http.Post(server.URL+"/api/auth/login", "application/json", strings.NewReader(`{"email":"admin@example.com","password":"`+accountTestPassword+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer login.Body.Close()
	if login.StatusCode != 200 {
		body, _ := io.ReadAll(login.Body)
		t.Fatal(login.StatusCode, string(body))
	}
	var authenticated Object
	if err = json.NewDecoder(login.Body).Decode(&authenticated); err != nil {
		t.Fatal(err)
	}
	if Str(Obj(authenticated["user"])["id"]) != Str(admin.ID) {
		t.Fatal(authenticated)
	}
	cookies := login.Cookies()
	csrfToken := Str(authenticated["csrfToken"])
	request := func(method, path, body, token string) (int, []Object) {
		t.Helper()
		r, _ := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		if token != "" {
			r.Header.Set("X-CSRF-Token", token)
		}
		response, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var output []Object
		if err = json.NewDecoder(response.Body).Decode(&output); err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, output
	}
	code, result := request("GET", "/api/trpc/auth.me,settings.getAllOptions?batch=1", "", "")
	if code != 200 || len(result) != 2 {
		t.Fatal(code, result)
	}
	data := Obj(Obj(result[0]["result"])["data"])
	if Obj(data["json"])["username"] == nil || Obj(Obj(data["meta"])["values"])["createdAt"] == nil {
		t.Fatal("missing user/date contract", data)
	}
	mutation := `{"0":{"json":{"siteName":"Changed"}}}`
	code, result = request("POST", "/api/trpc/admin.updateGlobalOptions?batch=1", mutation, "")
	if code != 207 || Str(Obj(Obj(Obj(result[0]["error"])["json"])["data"])["code"]) != "FORBIDDEN" {
		t.Fatal("mutation accepted without CSRF", code, result)
	}
	code, result = request("POST", "/api/trpc/admin.updateGlobalOptions?batch=1", mutation, csrfToken)
	if code != 200 || Str(Obj(Obj(Obj(result[0]["result"])["data"])["json"])["siteName"]) != "Changed" {
		t.Fatal(code, result)
	}
	devices, err := a.Docs(context.Background(), "device")
	if err != nil || len(devices) != 1 || len(Strings(devices[0]["sessionHashes"])) != 1 {
		t.Fatal("login device was not tracked", devices, err)
	}
}

func TestOAuthReturnURLCannotEscapeOrigin(t *testing.T) {
	base := "https://panel.example"
	for _, raw := range []string{"//evil.example", "https://evil.example/a", "https://panel.example//evil.example", "https://panel.example/%5cevil.example", "/%2foutside", "/\\outside"} {
		if got := safeReturnURL(base, raw); got != "/network" {
			t.Errorf("unsafe return URL %q accepted as %q", raw, got)
		}
	}
	if got := safeReturnURL(base, "https://panel.example/admin?tab=users"); got != "/admin?tab=users" {
		t.Fatal(got)
	}
}

func TestWorldMatchesOfficialZeroTierReference(t *testing.T) {
	raw, err := os.ReadFile("testdata/zerotier-world-1.16.2.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture Object
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	key, err := hex.DecodeString(Str(fixture["signingKeyHex"]))
	if err != nil {
		t.Fatal(err)
	}
	roots, err := normalizeRoots(fixture["roots"])
	if err != nil {
		t.Fatal(err)
	}
	world, err := encodeWorld(uint64(Num(fixture["id"])), uint64(Num(fixture["timestamp"])), roots, key, key)
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(world) != Str(fixture["expectedWorldHex"]) {
		t.Fatal("Go World serialization/signature differs from official ZeroTier One 1.16.2")
	}
	for _, endpoint := range []string{"127.0.0.1/0", "hostname/9993", "::/9993", "203.0.113.1/70000", "203.0.113.1/9993;id"} {
		if _, _, err = worldEndpoint(endpoint); err == nil {
			t.Error("accepted invalid endpoint", endpoint)
		}
	}
}

func TestPlanetUpdateAndResetPreserveIdentityAndSettings(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	actor := newAccountActor(t, a, "planet@example.com", "ADMIN")
	home := t.TempDir()
	a.Config.ZeroTierHome = home
	raw, _ := os.ReadFile("testdata/zerotier-world-1.16.2.json")
	var fixture Object
	_ = json.Unmarshal(raw, &fixture)
	roots := Arr(fixture["roots"])
	identity := Str(Obj(roots[0])["identity"])
	if err := os.WriteFile(filepath.Join(home, "identity.public"), []byte(identity), 0600); err != nil {
		t.Fatal(err)
	}
	original := []byte("original signed world")
	_ = os.WriteFile(filepath.Join(home, "planet"), original, 0644)
	local := []byte(`{"settings":{"allowManagementFrom":["127.0.0.1/32"],"primaryPort":9999},"custom":true}`)
	_ = os.WriteFile(filepath.Join(home, "local.conf"), local, 0600)
	result, err := a.installWorld(context.Background(), actor, Object{"plRecommend": true, "rootNodes": roots}, nil)
	if err != nil {
		t.Fatal(err)
	}
	first := Obj(result)
	result, err = a.installWorld(context.Background(), actor, Object{"plRecommend": true, "rootNodes": roots}, nil)
	if err != nil {
		t.Fatal(err)
	}
	second := Obj(result)
	if Num(first["plID"]) != Num(second["plID"]) || Num(second["plBirth"]) <= Num(first["plBirth"]) {
		t.Fatal("world identity or monotonic version was lost")
	}
	updated, _ := os.ReadFile(filepath.Join(home, "local.conf"))
	var conf Object
	_ = json.Unmarshal(updated, &conf)
	if !Bool(conf["custom"]) || len(Arr(Obj(conf["settings"])["allowManagementFrom"])) != 1 {
		t.Fatal("unrelated local.conf settings were overwritten")
	}
	if _, err = a.resetWorld(context.Background(), actor, Object{}); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(filepath.Join(home, "planet"))
	restoredLocal, _ := os.ReadFile(filepath.Join(home, "local.conf"))
	if !bytes.Equal(original, restored) || !bytes.Equal(local, restoredLocal) {
		t.Fatal("reset did not restore the exact original files")
	}
	if got, _ := os.ReadFile(filepath.Join(home, "identity.public")); string(got) != identity {
		t.Fatal("root identity was changed")
	}
}

func TestBackupRestoreTransactionAndSecretKeyPortability(t *testing.T) {
	ctx := context.Background()
	a, _ := newAccountsTestApp(t)
	actor := newAccountActor(t, a, "backup@example.com", "ADMIN")
	a.Config.Version = "v0.2.0-alpha.1"
	if err := a.PatchDoc(ctx, "settings", "global", Object{"smtpPassword": "sample-SMTP-secret", "siteName": "Snapshot"}); err != nil {
		t.Fatal(err)
	}
	backup, err := a.createBackup(ctx, actor, Object{"includeDatabase": true, "includeZerotier": false, "backupName": "portable"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := newAccountsTestApp(t)
	secondActor := newAccountActor(t, b, "old@example.com", "ADMIN")
	b.Config.Version = a.Config.Version
	data, err := os.ReadFile(Str(Obj(backup)["backupPath"]))
	if err != nil {
		t.Fatal(err)
	}
	destination, err := b.backupPath("portable.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(destination, data, 0600); err != nil {
		t.Fatal(err)
	}
	session, err := b.Store.NewSession(ctx, secondActor.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.restoreBackup(ctx, secondActor, Object{"fileName": "portable.tar.gz", "restoreDatabase": true, "restoreZerotier": false})
	if err != nil {
		t.Fatal(err)
	}
	settings, err := b.Settings(ctx)
	if err != nil || Str(settings["smtpPassword"]) != "sample-SMTP-secret" || Str(settings["siteName"]) != "Snapshot" {
		t.Fatal("portable encrypted settings were not restored", settings, err)
	}
	if _, err = b.Store.LookupSession(ctx, session.Token); err == nil {
		t.Fatal("restore retained old session")
	}
	if _, err = b.AuthenticateAccount(ctx, "backup@example.com", accountTestPassword, "", ""); err != nil {
		t.Fatal("restored account cannot sign in", err)
	}
	var stored string
	if err = b.SQL.QueryRowContext(ctx, "SELECT data FROM compat_documents WHERE kind='settings'").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "sample-SMTP-secret") || !strings.Contains(stored, "enc:v1:") {
		t.Fatal("settings stored in plaintext after restore")
	}
	otherKey, _ := os.ReadFile(filepath.Join(a.Config.DataDir, "master.key"))
	thisKey, _ := os.ReadFile(filepath.Join(b.Config.DataDir, "master.key"))
	if bytes.Equal(otherKey, thisKey) {
		t.Fatal("restore replaced the running installation key")
	}
}

func TestRestoreImmediatelySwitchesControllerConnection(t *testing.T) {
	ctx := context.Background()
	a, _ := newAccountsTestApp(t)
	actor := newAccountActor(t, a, "restore-controller@example.com", "ADMIN")
	server := func(address, token string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-ZT1-Auth") != token {
				w.WriteHeader(401)
				return
			}
			JSON(w, 200, Object{"address": address, "online": true})
		}))
	}
	first := server("aaaaaaaaaa", "first-token")
	defer first.Close()
	second := server("bbbbbbbbbb", "second-token")
	defer second.Close()
	set := func(url, secret string) {
		t.Helper()
		if err := a.SaveDoc(ctx, "controller", "local", Object{"url": url, "secret": secret}); err != nil {
			t.Fatal(err)
		}
		if err := a.InitializeController(ctx); err != nil {
			t.Fatal(err)
		}
	}
	set(first.URL, "first-token")
	snapshot, err := a.createBackup(ctx, actor, Object{"includeDatabase": true, "includeZerotier": false})
	if err != nil {
		t.Fatal(err)
	}
	set(second.URL, "second-token")
	before, err := a.Controller.Status(ctx)
	if err != nil || Str(before["address"]) != "bbbbbbbbbb" {
		t.Fatal(before, err)
	}
	if _, err = a.restoreBackup(ctx, actor, Object{"fileName": Obj(snapshot)["fileName"], "restoreDatabase": true, "restoreZerotier": false}); err != nil {
		t.Fatal(err)
	}
	after, err := a.Controller.Status(ctx)
	if err != nil || Str(after["address"]) != "aaaaaaaaaa" {
		t.Fatal("restored settings did not change the active controller", after, err)
	}
}

func TestRESTMemberCollectionIncludesStashButExcludesCacheOnly(t *testing.T) {
	a, controller, owner, _ := newNetworkTestApp(t)
	networkMember(t, a, controller, networkTestID, networkTestNode, true)
	networkCall(t, a, owner, "networkMember.stash", Object{"nwid": networkTestID, "id": networkTestNode})
	missing := "1122334455"
	networkSave(t, a, "member", networkTestID+":"+missing, Object{"id": missing, "memberId": missing, "nwid": networkTestID, "deleted": true, "permanentlyDeleted": true, "present": true})
	token := accountAPIToken(t, a, owner, "PERSONAL")
	response := restTestRequest(t, a, "GET", "/network/"+networkTestID+"/member", token, nil)
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	var members []Object
	if err := json.Unmarshal(response.Body.Bytes(), &members); err != nil {
		t.Fatal(err)
	}
	if len(members) != 1 || Str(members[0]["id"]) != networkTestNode || !Bool(members[0]["deleted"]) {
		t.Fatal("REST collection differs from current controller members", members)
	}
}

func TestBackupRejectsTraversalAndSymlinksBeforeChangingFiles(t *testing.T) {
	for _, test := range []struct {
		name string
		kind byte
	}{{"../outside", tar.TypeReg}, {"zerotier/identity.secret", tar.TypeSymlink}} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "bad.tar.gz")
			f, _ := os.Create(file)
			gz := gzip.NewWriter(f)
			tr := tar.NewWriter(gz)
			_ = tr.WriteHeader(&tar.Header{Name: test.name, Typeflag: test.kind, Size: 0, Mode: 0600, Linkname: "/etc/passwd"})
			_ = tr.Close()
			_ = gz.Close()
			_ = f.Close()
			if temp, _, err := extractBackup(file, dir); err == nil {
				os.RemoveAll(temp)
				t.Fatal("unsafe archive accepted")
			}
			entries, _ := os.ReadDir(dir)
			if len(entries) != 1 {
				t.Fatal("failed extraction left files behind")
			}
		})
	}
}

func TestMailTemplatesUseOriginalEJSAndBoundExecution(t *testing.T) {
	if got := renderOrganizationMail("Hi {{ adminName }}: {{organizationName}}", Object{"adminName": "A", "organizationName": "<team>"}, true); got != "Hi A: &lt;team&gt;" {
		t.Fatal("organization template variables were not escaped/substituted", got)
	}
	output, err := renderMail(`<%= toName %><% for (const n of numbers) { %>:<%= n %><% } %>`, Object{"toName": "<Alice>", "numbers": []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	if output != "&lt;Alice&gt;:1:2" {
		t.Fatal(output)
	}
	for _, name := range []string{"ForgotPassword", "VerifyEmail", "inviteUserTemplate"} {
		template, err := DefaultMailTemplate(name)
		if err != nil || Str(template["body"]) == "" {
			t.Fatal(name, err)
		}
	}
	if _, err = renderMail(`<% while(true){} %>`, Object{}); err == nil {
		t.Fatal("unbounded template was accepted")
	}
}
