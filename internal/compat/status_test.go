// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"errors"
	"testing"
	"time"
)

func networkStatusCount(t *testing.T, a *App, table string) int {
	t.Helper()
	var n int
	if err := a.SQL.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func TestStatusSamplingDebounceBlipsFailuresAndDisable(t *testing.T) {
	a, c, owner, _ := newNetworkTestApp(t)
	networkMember(t, a, c, networkTestID, networkTestNode, true)
	settings := Object{"memberStatusLogEnabled": true, "memberStatusLogConnectionChanges": false, "memberStatusLogRetentionDays": 30}
	sample := func() {
		t.Helper()
		if err := a.sampleMemberStatuses(context.Background(), settings); err != nil {
			t.Fatal(err)
		}
	}
	sample()
	if n := networkStatusCount(t, a, "compat_member_status_events"); n != 0 {
		t.Fatal("first sample must only establish baseline")
	}
	direct := Object{"address": networkTestNode, "latency": 20, "versionMajor": 1, "paths": []Object{{"active": true, "preferred": true, "address": "203.0.113.9/9993"}}}
	c.peers = []Object{direct}
	sample()
	if n := networkStatusCount(t, a, "compat_member_status_events"); n != 0 {
		t.Fatal("single changed sample wrote event")
	}
	c.peers = nil
	sample()
	c.peers = []Object{direct}
	sample()
	sample()
	if n := networkStatusCount(t, a, "compat_member_status_events"); n != 1 {
		t.Fatalf("expected one confirmed online transition, got %d", n)
	}
	c.peers = []Object{{"address": networkTestNode, "latency": -1, "versionMajor": 1}}
	sample()
	sample()
	if n := networkStatusCount(t, a, "compat_member_status_events"); n != 1 {
		t.Fatal("Direct/Relay recorded while disabled")
	}
	c.peersError = errors.New("unreachable controller")
	if err := a.sampleMemberStatuses(context.Background(), settings); err == nil {
		t.Fatal("failed peers request accepted")
	}
	c.peersError = nil
	if n := networkStatusCount(t, a, "compat_member_status_events"); n != 1 {
		t.Fatal("controller error fabricated offline event")
	}
	c.peers = nil
	sample()
	sample()
	if n := networkStatusCount(t, a, "compat_member_status_events"); n != 2 {
		t.Fatal("offline transition not recorded")
	}
	owner.Role = "ADMIN"
	networkCall(t, a, owner, "admin.updateMemberStatusLogSettings", Object{"enabled": false})
	if n := networkStatusCount(t, a, "compat_member_status_states"); n != 0 {
		t.Fatal("disable left stale baseline")
	}
	c.peers = []Object{direct}
	sample()
	if n := networkStatusCount(t, a, "compat_member_status_events"); n != 2 {
		t.Fatal("new baseline compared with disabled state")
	}
}

func TestStatusHistoryIsFencedByNetworkMembershipAndCursor(t *testing.T) {
	a, c, owner, other := newNetworkTestApp(t)
	ctx := context.Background()
	networkMember(t, a, c, networkTestID, networkTestNode, true)
	networkMember(t, a, c, networkTestOtherID, networkTestNode, true)
	networkSave(t, a, "network", networkTestOtherID, Object{"nwid": networkTestOtherID, "authorId": Str(other.ID)})
	old := time.Now().Add(-2 * time.Hour)
	if err := a.PatchDoc(ctx, "member", networkTestID+":"+networkTestNode, Object{"statusLogSince": statusTime(old)}); err != nil {
		t.Fatal(err)
	}
	if err := a.PatchDoc(ctx, "member", networkTestOtherID+":"+networkTestNode, Object{"statusLogSince": statusTime(time.Now().Add(-30 * time.Minute))}); err != nil {
		t.Fatal(err)
	}
	networkSave(t, a, "settings", "global", Object{"memberStatusLogEnabled": true})
	if err := a.ensureStatusSchema(ctx); err != nil {
		t.Fatal(err)
	}
	for i, stamp := range []time.Time{time.Now().Add(-90 * time.Minute), time.Now().Add(-time.Minute), time.Now()} {
		if _, err := a.SQL.Exec("INSERT INTO compat_member_status_events(address,from_status,to_status,created_at) VALUES(?,?,?,?)", networkTestNode, "OFFLINE", "DIRECT", statusTime(stamp.Add(time.Duration(i)*time.Nanosecond))); err != nil {
			t.Fatal(err)
		}
	}
	first := Obj(networkCall(t, a, owner, "network.getMemberStatusEvents", Object{"nwid": networkTestID, "pageSize": 1}))
	if Num(first["total"]) != 3 || len(Arr(first["events"])) != 1 || first["nextCursor"] == nil {
		t.Fatal(first)
	}
	cursor := Copy(Obj(first["nextCursor"]))
	cursor["createdAt"] = memberDate(cursor["createdAt"]).UTC().Format("2006-01-02T15:04:05.000Z")
	second := Obj(networkCall(t, a, owner, "network.getMemberStatusEvents", Object{"nwid": networkTestID, "pageSize": 1, "cursor": cursor}))
	if Num(Obj(Arr(first["events"])[0])["id"]) == Num(Obj(Arr(second["events"])[0])["id"]) {
		t.Fatal("cursor returned duplicate event")
	}
	later := Obj(networkCall(t, a, other, "network.getMemberStatusEvents", Object{"nwid": networkTestOtherID}))
	if Num(later["total"]) != 2 {
		t.Fatal("new network membership leaked old node history", later)
	}
	_, err := a.Call(ctx, other, "network.getMemberStatusEvents", Object{"nwid": networkTestID, "central": true})
	networkExpectStatus(t, err, 403)
	if err = a.PatchDoc(ctx, "member", networkTestOtherID+":"+networkTestNode, Object{"deleted": true}); err != nil {
		t.Fatal(err)
	}
	hidden := Obj(networkCall(t, a, other, "network.getMemberStatusEvents", Object{"nwid": networkTestOtherID}))
	if Num(hidden["total"]) != 0 {
		t.Fatal("stashed member status remained exposed")
	}
}

func TestStatusConnectionChangesRequireTwoSamples(t *testing.T) {
	a, c, _, _ := newNetworkTestApp(t)
	networkMember(t, a, c, networkTestID, networkTestNode, true)
	ctx := context.Background()
	settings := Object{"memberStatusLogEnabled": true, "memberStatusLogConnectionChanges": true, "memberStatusLogRetentionDays": 30}
	c.peers = []Object{{"address": networkTestNode, "latency": 1, "versionMajor": 1}}
	if err := a.sampleMemberStatuses(ctx, settings); err != nil {
		t.Fatal(err)
	}
	c.peers = []Object{{"address": networkTestNode, "latency": -1, "versionMajor": 1}}
	if err := a.sampleMemberStatuses(ctx, settings); err != nil {
		t.Fatal(err)
	}
	if n := networkStatusCount(t, a, "compat_member_status_events"); n != 0 {
		t.Fatal("first relay sample emitted")
	}
	if err := a.sampleMemberStatuses(ctx, settings); err != nil {
		t.Fatal(err)
	}
	page, err := a.queryStatusEvents(ctx, Object{"includeConnectionChanges": true})
	if err != nil {
		t.Fatal(err)
	}
	event := Obj(Arr(page["events"])[0])
	if event["fromStatus"] != "DIRECT" || event["toStatus"] != "RELAY" {
		t.Fatal(page)
	}
	page, err = a.queryStatusEvents(ctx, Object{})
	if err != nil || Num(page["total"]) != 0 {
		t.Fatalf("default query included connection-type events: %v %v", page, err)
	}
}

func TestNetworkSyncRechecksDeletionBeforeRecreatingCache(t *testing.T) {
	a, c, _, _ := newNetworkTestApp(t)
	c.members[networkTestID][networkTestNode] = Object{"id": networkTestNode, "authorized": false}
	a.WriteMu.Lock()
	finished := make(chan error, 1)
	go func() { _, _, err := a.synchronizeNetwork(context.Background(), networkTestID); finished <- err }()
	if err := a.DeleteDoc(context.Background(), "network", networkTestID); err != nil {
		a.WriteMu.Unlock()
		t.Fatal(err)
	}
	a.WriteMu.Unlock()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sync lock did not finish")
	}
	doc, err := a.Doc(context.Background(), "member", networkTestID+":"+networkTestNode)
	if err != nil || len(doc) > 0 {
		t.Fatalf("sync recreated metadata after ownership was removed: %v %v", doc, err)
	}
}
