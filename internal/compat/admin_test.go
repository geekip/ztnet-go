// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAdminControllerSwitchUsesEncryptedSecretAndRestoresDefault(t *testing.T) {
	a, _, admin, _ := newNetworkTestApp(t)
	admin.Role = "ADMIN"
	ctx := context.Background()
	if _, ok := a.Controller.(*SwitchingController); !ok {
		if err := a.InitializeController(ctx); err != nil {
			t.Fatal(err)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-ZT1-Auth") != "replacement-controller-token" {
			http.Error(w, "wrong token", 401)
			return
		}
		_ = json.NewEncoder(w).Encode(Object{"address": "9988776655", "online": true})
	}))
	defer server.Close()
	networkCall(t, a, admin, "admin.setControllerOptions", Object{"localControllerUrl": server.URL + "/", "localControllerSecret": "replacement-controller-token"})
	status, err := a.Controller.Status(ctx)
	if err != nil || status["address"] != "9988776655" {
		t.Fatalf("controller switch did not take effect: %v %v", status, err)
	}
	var raw string
	if err = a.SQL.QueryRow("SELECT data FROM compat_documents WHERE kind='controller' AND id='local'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "replacement-controller-token") || !strings.Contains(raw, "enc:v1:") {
		t.Fatal("controller secret was stored unencrypted")
	}
	options := Obj(networkCall(t, a, admin, "admin.getControllerOptions", Object{}))
	bytes, _ := json.Marshal(options)
	if strings.Contains(string(bytes), "replacement-controller-token") || !Bool(options["hasLocalControllerSecret"]) {
		t.Fatal("controller options exposed a secret", options)
	}
	a2, err := New(a.Store, a.Controller.(*SwitchingController).original, a.Config)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := a2.Controller.(*SwitchingController); !ok {
		if err = a2.InitializeController(ctx); err != nil {
			t.Fatal(err)
		}
	}
	status, err = a2.Controller.Status(ctx)
	if err != nil || status["address"] != "9988776655" {
		t.Fatal("saved controller options were not restored", status, err)
	}
	var group sync.WaitGroup
	for range 20 {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := a.Controller.Status(ctx); err != nil {
				t.Errorf("concurrent status: %v", err)
			}
		}()
	}
	networkCall(t, a, admin, "admin.setControllerOptions", Object{"localControllerUrl": "", "localControllerSecret": ""})
	group.Wait()
	status, err = a.Controller.Status(ctx)
	if err != nil || status["address"] != "8056c2e21c" {
		t.Fatal("default controller not restored", status, err)
	}
}

func TestAdminUnlinkedAssignmentAndStatisticsUseControllerTruth(t *testing.T) {
	a, c, admin, user := newNetworkTestApp(t)
	admin.Role = "ADMIN"
	ctx := context.Background()
	if err := a.DeleteDoc(ctx, "network", networkTestID); err != nil {
		t.Fatal(err)
	}
	c.members[networkTestID][networkTestNode] = Object{"id": networkTestNode, "authorized": true}
	ids := Strings(networkCall(t, a, admin, "admin.unlinkedNetwork", Object{}))
	if len(ids) != 1 || ids[0] != networkTestID {
		t.Fatal(ids)
	}
	details := Arr(networkCall(t, a, admin, "admin.unlinkedNetwork", Object{"getDetails": true}))
	if Num(Obj(details[0])["memberCount"]) != 1 || Obj(Obj(details[0])["network"])["nwid"] != networkTestID {
		t.Fatal(details)
	}
	networkCall(t, a, admin, "admin.assignNetworkToUser", Object{"nwid": networkTestID, "userId": Str(user.ID)})
	meta, _ := a.Doc(ctx, "network", networkTestID)
	if meta["authorId"] != Str(user.ID) {
		t.Fatal("assignment ignored selected account", meta)
	}
	_, err := a.Call(ctx, admin, "admin.assignNetworkToUser", Object{"nwid": networkTestID, "userId": Str(admin.ID)})
	networkExpectStatus(t, err, 409)
	stats := Obj(networkCall(t, a, admin, "admin.getControllerStats", Object{}))
	if Num(stats["networkCount"]) != 2 || Num(stats["totalMembers"]) != 1 {
		t.Fatal(stats)
	}
	_, err = a.Call(ctx, user, "admin.getControllerStats", Object{})
	networkExpectStatus(t, err, 403)
}

func TestAdminActivityFilteringPaginationAndRetention(t *testing.T) {
	a, _, admin, user := newNetworkTestApp(t)
	admin.Role = "ADMIN"
	ctx := context.Background()
	networkSave(t, a, "organization", "audit-org", Object{"orgName": "Audit Organization", "ownerId": Str(admin.ID)})
	stamps := []time.Time{time.Now().AddDate(0, 0, -60), time.Now().Add(-time.Hour), time.Now()}
	for i, stamp := range stamps {
		actor, action, org := admin.Username, "network.update", ""
		if i == 1 {
			actor = user.Username
			action = "member.update"
			org = "audit-org"
		}
		if _, err := a.SQL.Exec("INSERT INTO audit_events(actor,action,target,details,created_at) VALUES(?,?,?,?,?)", actor, action, networkTestID, org, stamp.UTC().Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	page := Obj(networkCall(t, a, admin, "admin.getActivityLog", Object{"pageSize": 1}))
	if Num(page["total"]) != 3 || page["nextCursor"] == nil {
		t.Fatal(page)
	}
	next := Obj(networkCall(t, a, admin, "admin.getActivityLog", Object{"pageSize": 1, "cursor": page["nextCursor"]}))
	if Obj(Arr(next["logs"])[0])["action"] != "member.update" {
		t.Fatal(next)
	}
	filtered := Obj(networkCall(t, a, admin, "admin.getActivityLog", Object{"organizationId": "audit-org", "userId": Str(user.ID), "actionType": "MEMBER", "search": "other"}))
	if Num(filtered["total"]) != 1 || Obj(Obj(Arr(filtered["logs"])[0])["organization"])["orgName"] != "Audit Organization" {
		t.Fatal(filtered)
	}
	pruned := Obj(networkCall(t, a, admin, "admin.updateActivityLogSettings", Object{"retentionDays": 30}))
	if Num(pruned["deleted"]) != 1 {
		t.Fatal(pruned)
	}
	settings, _ := a.Settings(ctx)
	if Num(settings["activityLogRetentionDays"]) != 30 {
		t.Fatal(settings)
	}
	networkCall(t, a, admin, "admin.updateActivityLogSettings", Object{"retentionDays": nil})
	settings, _ = a.Settings(ctx)
	if settings["activityLogRetentionDays"] != nil {
		t.Fatal("retention null did not disable pruning")
	}
}
