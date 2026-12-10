// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/geekip/ztnet-go/internal/store"
	"github.com/geekip/ztnet-go/internal/zerotier"
)

const accountTestPassword = "Strong-passphrase-123"

type accountTestController struct {
	networks map[string]Object
	members  map[string][]Object
	created  int
}

func (c *accountTestController) Peers(context.Context) ([]Object, error) { return []Object{}, nil }
func (c *accountTestController) Status(context.Context) (Object, error) {
	return Object{"address": "8056c2e21c", "online": true, "version": "1.16.2"}, nil
}
func (c *accountTestController) Networks(context.Context) ([]Object, error) {
	out := []Object{}
	for _, n := range c.networks {
		out = append(out, Copy(n))
	}
	return out, nil
}
func (c *accountTestController) CreateNetwork(_ context.Context, patch Object) (Object, error) {
	c.created++
	id := fmt.Sprintf("8056c2e21c%06x", c.created)
	d := Merge(patch, Object{"id": id, "nwid": id})
	c.networks[id] = d
	return Copy(d), nil
}
func (c *accountTestController) Network(_ context.Context, id string) (Object, error) {
	d, ok := c.networks[id]
	if !ok {
		return nil, &zerotier.UpstreamError{StatusCode: 404, Message: "missing"}
	}
	return Copy(d), nil
}
func (c *accountTestController) UpdateNetwork(ctx context.Context, id string, p Object) (Object, error) {
	d, e := c.Network(ctx, id)
	if e != nil {
		return nil, e
	}
	d = Merge(d, p)
	c.networks[id] = d
	return Copy(d), nil
}
func (c *accountTestController) DeleteNetwork(_ context.Context, id string) error {
	delete(c.networks, id)
	return nil
}
func (c *accountTestController) Members(_ context.Context, id string) ([]Object, error) {
	return append([]Object{}, c.members[id]...), nil
}
func (c *accountTestController) Member(_ context.Context, nwid, id string) (Object, error) {
	for _, m := range c.members[nwid] {
		if Str(m["id"]) == id {
			return Copy(m), nil
		}
	}
	return nil, &zerotier.UpstreamError{StatusCode: 404, Message: "missing"}
}
func (c *accountTestController) UpdateMember(_ context.Context, nwid, id string, p Object) (Object, error) {
	d := Merge(p, Object{"id": id})
	for i, m := range c.members[nwid] {
		if Str(m["id"]) == id {
			d = Merge(m, d)
			c.members[nwid][i] = d
			return Copy(d), nil
		}
	}
	c.members[nwid] = append(c.members[nwid], d)
	return d, nil
}
func (c *accountTestController) DeleteMember(context.Context, string, string) error { return nil }

func newAccountsTestApp(t *testing.T) (*App, *accountTestController) {
	t.Helper()
	dir := t.TempDir()
	db, e := store.Open(filepath.Join(dir, "app.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = db.Close() })
	controller := &accountTestController{networks: map[string]Object{}, members: map[string][]Object{}}
	a, e := New(db, controller, Config{DataDir: dir, PublicURL: "https://ztnet.example", ControllerURL: "http://127.0.0.1:9993"})
	if e != nil {
		t.Fatal(e)
	}
	return a, controller
}
func newAccountActor(t *testing.T, a *App, email, role string) *Actor {
	t.Helper()
	p, e := a.createAccount(context.Background(), email, accountTestPassword, strings.Split(email, "@")[0], role, Object{})
	if e != nil {
		t.Fatal(e)
	}
	id, _ := accountID(p["id"])
	actor, e := a.UserActor(context.Background(), id)
	if e != nil {
		t.Fatal(e)
	}
	return actor
}
func mustAccountCall(t *testing.T, a *App, actor *Actor, path string, input Object) any {
	t.Helper()
	v, e := a.Call(context.Background(), actor, path, input)
	if e != nil {
		t.Fatalf("%s: %v", path, e)
	}
	return v
}
func requireAccountError(t *testing.T, err error, status int) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Status != status {
		t.Fatalf("expected HTTP %d error, got %v", status, err)
	}
}
func createTestOrg(t *testing.T, a *App, admin *Actor, name string) string {
	t.Helper()
	mustAccountCall(t, a, admin, "organization.createOrg", Object{"orgName": name})
	orgs, e := a.Docs(context.Background(), "organization")
	if e != nil {
		t.Fatal(e)
	}
	for _, org := range orgs {
		if Str(org["orgName"]) == name {
			return Str(org["id"])
		}
	}
	t.Fatal("organization missing")
	return ""
}

func TestAccountsRegistrationAndAdministrativeBoundaries(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	ctx := context.Background()
	result := Obj(mustAccountCall(t, a, nil, "auth.register", Object{"email": " FIRST@Example.COM ", "name": "First Admin", "password": accountTestPassword, "role": "READ_ONLY"}))
	first := Obj(result["user"])
	if first["role"] != "ADMIN" || first["email"] != "first@example.com" {
		t.Fatalf("first account: %#v", first)
	}
	id, _ := accountID(first["id"])
	admin, e := a.UserActor(ctx, id)
	if e != nil {
		t.Fatal(e)
	}
	user := newAccountActor(t, a, "ordinary@example.com", "USER")
	_, e = a.Call(ctx, user, "admin.createUser", Object{"email": "attack@example.com", "name": "Attack", "password": accountTestPassword, "role": "ADMIN"})
	requireAccountError(t, e, 403)
	mustAccountCall(t, a, user, "auth.update", Object{"name": "Updated", "role": "ADMIN", "isActive": false})
	p, e := a.Profile(ctx, user.ID)
	if e != nil {
		t.Fatal(e)
	}
	if p["role"] != "USER" || !Bool(p["isActive"]) {
		t.Fatalf("profile update escalated authority: %#v", p)
	}
	if e = a.PatchDoc(ctx, "settings", "global", Object{"enableRegistration": false}); e != nil {
		t.Fatal(e)
	}
	_, e = a.Call(ctx, nil, "auth.register", Object{"email": "closed@example.com", "name": "Closed", "password": accountTestPassword})
	requireAccountError(t, e, 403)
	token := Str(mustAccountCall(t, a, admin, "admin.generateInviteLink", Object{"secret": "invite-code", "expireTime": "10", "timesCanUse": "1"}))
	_, e = a.Call(ctx, nil, "auth.register", Object{"email": "invited@example.com", "name": "Invited", "password": accountTestPassword, "token": token, "ztnetInvitationCode": "wrong"})
	requireAccountError(t, e, 400)
	joined := Obj(mustAccountCall(t, a, nil, "auth.register", Object{"email": "invited@example.com", "name": "Invited", "password": accountTestPassword, "token": token, "ztnetInvitationCode": "invite-code", "role": "ADMIN"}))
	if Obj(joined["user"])["role"] != "USER" {
		t.Fatal("invitation elevated role")
	}
	_, e = a.Call(ctx, nil, "auth.register", Object{"email": "replay@example.com", "name": "Replay", "password": accountTestPassword, "token": token, "ztnetInvitationCode": "invite-code"})
	requireAccountError(t, e, 400)
	_, e = a.Call(ctx, admin, "admin.deleteUser", Object{"id": Str(admin.ID)})
	requireAccountError(t, e, 400)
	_, e = a.Call(ctx, admin, "admin.changeRole", Object{"id": Str(admin.ID), "role": "USER"})
	requireAccountError(t, e, 400)
}

func TestOrganizationAuthorizationChatAndOwnership(t *testing.T) {
	a, controller := newAccountsTestApp(t)
	ctx := context.Background()
	admin := newAccountActor(t, a, "admin@example.com", "ADMIN")
	reader := newAccountActor(t, a, "reader@example.com", "USER")
	writer := newAccountActor(t, a, "writer@example.com", "USER")
	outsider := newAccountActor(t, a, "outsider@example.com", "USER")
	orgID := createTestOrg(t, a, admin, "Test Organization")
	mustAccountCall(t, a, admin, "organization.addUser", Object{"organizationId": orgID, "userId": Str(reader.ID), "userName": "reader", "organizationRole": "READ_ONLY"})
	mustAccountCall(t, a, admin, "organization.addUser", Object{"organizationId": orgID, "userId": Str(writer.ID), "userName": "writer", "organizationRole": "USER"})
	if _, e := a.RequireOrg(ctx, outsider, orgID, "READ_ONLY"); e == nil {
		t.Fatal("outsider read organization")
	}
	_, e := a.Call(ctx, reader, "organization.updateMeta", Object{"organizationId": orgID, "orgName": "Hijacked"})
	requireAccountError(t, e, 403)
	_, e = a.Call(ctx, writer, "organization.addUser", Object{"organizationId": orgID, "userId": Str(outsider.ID), "organizationRole": "ADMIN"})
	requireAccountError(t, e, 403)
	message := Obj(mustAccountCall(t, a, reader, "organization.sendMessage", Object{"organizationId": orgID, "message": "hello team"}))
	if Num(message["id"]) < 1 || Str(Obj(message["user"])["id"]) != Str(reader.ID) {
		t.Fatalf("message: %#v", message)
	}
	notifications := Obj(mustAccountCall(t, a, writer, "organization.getOrgNotifications", Object{}))
	if !Bool(Obj(notifications[orgID])["hasUnreadMessages"]) {
		t.Fatal("unread message not detected")
	}
	mustAccountCall(t, a, writer, "organization.markMessagesAsRead", Object{"organizationId": orgID})
	messages := Arr(mustAccountCall(t, a, writer, "organization.getMessages", Object{"organizationId": orgID}))
	if len(messages) != 1 || !Bool(Obj(messages[0])["isRead"]) {
		t.Fatalf("read marker lost: %#v", messages)
	}
	_, e = a.Call(ctx, admin, "organization.leave", Object{"organizationId": orgID, "userId": Str(admin.ID)})
	requireAccountError(t, e, 400)
	mustAccountCall(t, a, admin, "admin.updateOrganizationQuotas", Object{"organizationId": orgID, "maxNetworks": 0, "maxMembersPerNetwork": 1})
	_, e = a.Call(ctx, writer, "organization.createOrgNetwork", Object{"organizationId": orgID, "networkName": "Blocked"})
	requireAccountError(t, e, 403)
	if controller.created != 0 {
		t.Fatal("quota rejection called controller")
	}
	mustAccountCall(t, a, admin, "admin.updateOrganizationQuotas", Object{"organizationId": orgID, "maxNetworks": 1, "maxMembersPerNetwork": 1})
	nw := Obj(mustAccountCall(t, a, writer, "organization.createOrgNetwork", Object{"organizationId": orgID, "networkName": "Named network"}))
	if Str(nw["name"]) != "Named network" {
		t.Fatalf("networkName not adapted: %#v", nw)
	}
	personalID := "8056c2e21cabcdef"
	controller.networks[personalID] = Object{"id": personalID, "private": true}
	if e = a.SaveDoc(ctx, "network", personalID, Object{"nwid": personalID, "authorId": Str(outsider.ID), "organizationId": ""}); e != nil {
		t.Fatal(e)
	}
	_, e = a.Call(ctx, writer, "organization.transferNetworkOwnership", Object{"organizationId": orgID, "nwid": personalID})
	requireAccountError(t, e, 404)
	mustAccountCall(t, a, admin, "organization.leave", Object{"organizationId": orgID, "userId": Str(writer.ID)})
	_, e = a.Call(ctx, writer, "organization.getMessages", Object{"organizationId": orgID})
	requireAccountError(t, e, 403)
}

func TestAPITokensAreHashedScopedAndRevocable(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	ctx := context.Background()
	admin := newAccountActor(t, a, "admin@example.com", "ADMIN")
	user := newAccountActor(t, a, "user@example.com", "USER")
	orgID := createTestOrg(t, a, admin, "API Test")
	mustAccountCall(t, a, admin, "organization.addUser", Object{"organizationId": orgID, "userId": Str(user.ID), "organizationRole": "USER"})
	d := Obj(mustAccountCall(t, a, user, "auth.addApiToken", Object{"name": "Personal API", "daysToExpire": "never", "apiAuthorizationType": []any{"PERSONAL"}}))
	raw := Str(d["token"])
	if raw == "" {
		t.Fatal("missing one-time token")
	}
	var persisted string
	if e := a.SQL.QueryRowContext(ctx, "SELECT data FROM compat_documents WHERE kind='api_token' AND id=?", d["id"]).Scan(&persisted); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(persisted, raw) {
		t.Fatal("raw API token persisted")
	}
	apiActor, e := a.AuthenticateAPIToken(ctx, raw)
	if e != nil {
		t.Fatal(e)
	}
	_, e = a.RequireOrg(ctx, apiActor, orgID, "READ_ONLY")
	requireAccountError(t, e, 403)
	tokens := Arr(mustAccountCall(t, a, user, "auth.getApiToken", Object{}))
	if _, ok := Obj(tokens[0])["tokenHash"]; ok {
		t.Fatal("token hash exposed")
	}
	_, e = a.Call(ctx, admin, "auth.deleteApiToken", Object{"id": d["id"]})
	requireAccountError(t, e, 404)
	mustAccountCall(t, a, user, "auth.deleteApiToken", Object{"id": d["id"]})
	_, e = a.AuthenticateAPIToken(ctx, raw)
	requireAccountError(t, e, 401)
	d = Obj(mustAccountCall(t, a, user, "auth.addApiToken", Object{"name": "Organization API", "daysToExpire": "7", "apiAuthorizationType": []any{"ORGANIZATION"}}))
	apiActor, e = a.AuthenticateAPIToken(ctx, Str(d["token"]))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.RequireOrg(ctx, apiActor, orgID, "USER"); e != nil {
		t.Fatal(e)
	}
	mustAccountCall(t, a, admin, "admin.updateUser", Object{"id": Str(user.ID), "params": Object{"isActive": false}})
	_, e = a.AuthenticateAPIToken(ctx, Str(d["token"]))
	requireAccountError(t, e, 403)
}

func TestPasswordRecoveryIsBoundSingleUseAndRevokesSessions(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	ctx := context.Background()
	user := newAccountActor(t, a, "reset@example.com", "USER")
	session, e := a.Store.NewSession(ctx, user.ID, time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	token, e := a.newRecoveryToken(ctx, user.ID, Str(user.Profile["email"]), "password")
	if e != nil {
		t.Fatal(e)
	}
	result := Obj(mustAccountCall(t, a, nil, "auth.validateResetPasswordToken", Object{"token": token}))
	if result["email"] != "reset@example.com" {
		t.Fatal(result)
	}
	password := "A-different-password-456"
	mustAccountCall(t, a, nil, "auth.changePasswordFromJwt", Object{"token": token, "password": password, "newPassword": password})
	if _, e = a.Store.LookupSession(ctx, session.Token); !errors.Is(e, store.ErrNotFound) {
		t.Fatalf("old session survived: %v", e)
	}
	if _, e = a.AuthenticateAccount(ctx, "reset@example.com", password, "", ""); e != nil {
		t.Fatal(e)
	}
	_, e = a.Call(ctx, nil, "auth.changePasswordFromJwt", Object{"token": token, "password": password, "newPassword": password})
	requireAccountError(t, e, 400)
	token, e = a.newRecoveryToken(ctx, user.ID, "reset@example.com", "password")
	if e != nil {
		t.Fatal(e)
	}
	if e = a.PatchDoc(ctx, "user", Str(user.ID), Object{"email": "changed@example.com"}); e != nil {
		t.Fatal(e)
	}
	result = Obj(mustAccountCall(t, a, nil, "auth.validateResetPasswordToken", Object{"token": token}))
	if result["error"] != "invalid-token" {
		t.Fatal("recovery token survived email change")
	}
}

func TestGroupDefaultExpiryAndQuotaPersistence(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	ctx := context.Background()
	admin := newAccountActor(t, a, "admin@example.com", "ADMIN")
	g := Obj(mustAccountCall(t, a, admin, "admin.addUserGroup", Object{"groupName": "Limited", "maxNetworks": "0", "isDefault": true}))
	u := Obj(mustAccountCall(t, a, admin, "admin.createUser", Object{"name": "Limited User", "email": "limited@example.com", "password": accountTestPassword, "role": "USER"}))
	if Num(u["userGroupId"]) != Num(g["id"]) {
		t.Fatalf("default group not assigned: %#v", u)
	}
	id, _ := accountID(u["id"])
	actor, e := a.UserActor(ctx, id)
	if e != nil {
		t.Fatal(e)
	}
	_, e = a.Call(ctx, actor, "network.createNetwork", Object{"name": "Blocked"})
	requireAccountError(t, e, 403)
	_, e = a.Call(ctx, admin, "admin.deleteUserGroup", Object{"id": g["id"]})
	requireAccountError(t, e, 400)
	mustAccountCall(t, a, admin, "admin.deleteUserGroup", Object{"id": g["id"], "removeUsers": true})
	p, e := a.accountProfile(ctx, id)
	if e != nil {
		t.Fatal(e)
	}
	if p["userGroupId"] != nil {
		t.Fatal("group link survived deletion")
	}
}
