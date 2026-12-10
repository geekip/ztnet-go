// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/geekip/ztnet-go/internal/store"
)

func TestOrganizationInvitationRevocationAndEmailBinding(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	ctx := context.Background()
	admin := newAccountActor(t, a, "admin@example.com", "ADMIN")
	user := newAccountActor(t, a, "invited@example.com", "USER")
	orgID := createTestOrg(t, a, admin, "Invitation Org")
	token := ID() + ID()
	id, e := a.nextDocumentNumber(ctx, "invitation")
	if e != nil {
		t.Fatal(e)
	}
	invite := Object{"id": id, "organizationId": orgID, "orgInvitationId": ID(), "token": token, "email": "new@example.com", "role": "USER", "timesUsed": 0, "timesCanUse": 1, "expiresAt": time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)}
	if e = a.SaveDoc(ctx, "invitation", id, invite); e != nil {
		t.Fatal(e)
	}
	_, e = a.Call(ctx, nil, "auth.register", Object{"email": "wrong@example.com", "name": "Wrong Person", "password": accountTestPassword, "ztnetOrganizationToken": token})
	requireAccountError(t, e, 400)
	if _, e = a.findAccount(ctx, "wrong@example.com"); !errors.Is(e, store.ErrNotFound) {
		t.Fatal("email mismatch partially created account")
	}
	mustAccountCall(t, a, admin, "org.deleteInvite", Object{"organizationId": orgID, "invitationId": invite["orgInvitationId"]})
	_, e = a.Call(ctx, nil, "auth.register", Object{"email": "new@example.com", "name": "New Person", "password": accountTestPassword, "ztnetOrganizationToken": token})
	requireAccountError(t, e, 400)
	token = ID() + ID()
	id, e = a.nextDocumentNumber(ctx, "invitation")
	if e != nil {
		t.Fatal(e)
	}
	invite = Object{"id": id, "organizationId": orgID, "orgInvitationId": ID(), "token": token, "email": "invited@example.com", "role": "MODERATOR", "timesUsed": 0, "timesCanUse": 1, "expiresAt": time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)}
	if e = a.SaveDoc(ctx, "invitation", id, invite); e != nil {
		t.Fatal(e)
	}
	accepted := Obj(mustAccountCall(t, a, nil, "org.preValidateUserInvite", Object{"token": token}))
	if accepted["organizationId"] != orgID {
		t.Fatal("existing account invitation did not join")
	}
	if _, e = a.RequireOrg(ctx, user, orgID, "MODERATOR"); e != nil {
		t.Fatal(e)
	}
	_, e = a.Call(ctx, nil, "org.preValidateUserInvite", Object{"token": token})
	requireAccountError(t, e, 400)
}

func TestAccountMetadataFailureRollsBackUser(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	ctx := context.Background()
	_, e := a.createAccountWith(ctx, "rollback@example.com", accountTestPassword, "Rollback", "USER", Object{}, func(tx *sql.Tx, u store.User) error {
		if e := a.saveAccountDocTx(ctx, tx, "membership", "org:"+Str(u.ID), Object{"organizationId": "org", "userId": Str(u.ID), "role": "ADMIN"}); e != nil {
			return e
		}
		return fmt.Errorf("injected metadata failure")
	})
	if e == nil {
		t.Fatal("expected metadata failure")
	}
	if _, e = a.findAccount(ctx, "rollback@example.com"); !errors.Is(e, store.ErrNotFound) {
		t.Fatalf("partially registered user remains: %v", e)
	}
	docs, e := a.Docs(ctx, "membership")
	if e != nil {
		t.Fatal(e)
	}
	if len(docs) != 0 {
		t.Fatal("membership survived account rollback")
	}
}

func TestDeviceRemovalRevokesAllBoundSessions(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	ctx := context.Background()
	user := newAccountActor(t, a, "device@example.com", "USER")
	sessions := []store.Session{}
	deviceID := ""
	for i := 0; i < 2; i++ {
		s, e := a.Store.NewSession(ctx, user.ID, time.Hour)
		if e != nil {
			t.Fatal(e)
		}
		sessions = append(sessions, s)
		r := httptest.NewRequest("POST", "https://ztnet.example/api/auth/login", nil)
		r.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) Chrome/123.0")
		r.RemoteAddr = "192.0.2.123:34567"
		if deviceID != "" {
			r.AddCookie(&http.Cookie{Name: DeviceCookieName, Value: deviceID})
		}
		deviceID, e = a.TrackSessionDevice(ctx, user, r, s)
		if e != nil {
			t.Fatal(e)
		}
	}
	p := Obj(mustAccountCall(t, a, user, "auth.me", Object{}))
	for _, v := range Arr(p["UserDevice"]) {
		d := Obj(v)
		if _, ok := d["sessionHashes"]; ok {
			t.Fatal("session hashes leaked")
		}
		if _, ok := d["sessionHash"]; ok {
			t.Fatal("session hash leaked")
		}
	}
	mustAccountCall(t, a, user, "auth.deleteUserDevice", Object{"deviceId": deviceID})
	for _, s := range sessions {
		if _, e := a.Store.LookupSession(ctx, s.Token); !errors.Is(e, store.ErrNotFound) {
			t.Fatalf("device session survived: %v", e)
		}
	}
}

func TestOrganizationTemplateAndWebhookAuthorization(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	admin := newAccountActor(t, a, "admin@example.com", "ADMIN")
	user := newAccountActor(t, a, "user@example.com", "USER")
	orgID := createTestOrg(t, a, admin, "Template Org")
	mustAccountCall(t, a, admin, "org.addUser", Object{"organizationId": orgID, "userId": Str(user.ID), "organizationRole": "USER"})
	_, e := a.Call(context.Background(), user, "org.updateOrganizationNotificationTemplate", Object{"organizationId": orgID, "templateType": "nodeAdded", "template": "{}"})
	requireAccountError(t, e, 403)
	mustAccountCall(t, a, admin, "org.updateOrganizationNotificationTemplate", Object{"organizationId": orgID, "templateType": "nodeAdded", "template": "{\"subject\":\"Node {{nodeName}}\",\"body\":\"{{organizationName}}\"}"})
	template := Obj(mustAccountCall(t, a, admin, "org.getOrganizationNotificationTemplate", Object{"organizationId": orgID, "templateType": "nodeAdded"}))
	if template["subject"] != "Node {{nodeName}}" {
		t.Fatal("custom notification template not persisted")
	}
	_, e = a.Call(context.Background(), admin, "org.addOrgWebhooks", Object{"organizationId": orgID, "webhookName": "Private", "webhookUrl": "https://127.0.0.1/hook", "hookType": []any{"NETWORK_CREATED"}})
	requireAccountError(t, e, 400)
}
