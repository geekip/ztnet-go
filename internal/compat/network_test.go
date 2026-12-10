// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/geekip/ztnet-go/internal/store"
	"github.com/geekip/ztnet-go/internal/zerotier"
)

const networkTestID = "8056c2e21c000001"
const networkTestOtherID = "8056c2e21c000002"
const networkTestNode = "aabbccddee"

type networkTestController struct {
	networks                             map[string]Object
	members                              map[string]map[string]Object
	peers                                []Object
	created, networkWrites, memberWrites int
	writeError, peersError               error
}

func networkClone(o Object) Object {
	raw, _ := json.Marshal(o)
	var c Object
	_ = json.Unmarshal(raw, &c)
	return c
}
func (c *networkTestController) Status(context.Context) (Object, error) {
	return Object{"address": "8056c2e21c", "online": true, "version": "1.16.2"}, nil
}
func (c *networkTestController) Peers(context.Context) ([]Object, error) {
	return c.peers, c.peersError
}
func (c *networkTestController) Networks(context.Context) ([]Object, error) {
	out := []Object{}
	for _, n := range c.networks {
		out = append(out, networkClone(n))
	}
	sort.Slice(out, func(i, j int) bool { return Str(out[i]["id"]) < Str(out[j]["id"]) })
	return out, nil
}
func (c *networkTestController) CreateNetwork(_ context.Context, p Object) (Object, error) {
	if c.writeError != nil {
		return nil, c.writeError
	}
	c.created++
	id := fmt.Sprintf("8056c2e21c%06x", c.created+100)
	n := Merge(p, Object{"id": id, "nwid": id})
	c.networks[id] = networkClone(n)
	c.members[id] = map[string]Object{}
	return networkClone(n), nil
}
func (c *networkTestController) Network(_ context.Context, id string) (Object, error) {
	v, ok := c.networks[id]
	if !ok {
		return nil, &zerotier.UpstreamError{StatusCode: 404, Message: "missing network"}
	}
	return networkClone(v), nil
}
func (c *networkTestController) UpdateNetwork(ctx context.Context, id string, p Object) (Object, error) {
	if c.writeError != nil {
		return nil, c.writeError
	}
	v, e := c.Network(ctx, id)
	if e != nil {
		return nil, e
	}
	c.networkWrites++
	c.networks[id] = Merge(v, networkClone(p))
	return networkClone(c.networks[id]), nil
}
func (c *networkTestController) DeleteNetwork(_ context.Context, id string) error {
	if c.writeError != nil {
		return c.writeError
	}
	delete(c.networks, id)
	delete(c.members, id)
	return nil
}
func (c *networkTestController) Members(_ context.Context, nwid string) ([]Object, error) {
	if _, ok := c.networks[nwid]; !ok {
		return nil, &zerotier.UpstreamError{StatusCode: 404, Message: "missing network"}
	}
	out := []Object{}
	for _, m := range c.members[nwid] {
		out = append(out, networkClone(m))
	}
	return out, nil
}
func (c *networkTestController) Member(_ context.Context, nwid, id string) (Object, error) {
	if m, ok := c.members[nwid][id]; ok {
		return networkClone(m), nil
	}
	return nil, &zerotier.UpstreamError{StatusCode: 404, Message: "missing member"}
}
func (c *networkTestController) UpdateMember(_ context.Context, nwid, id string, p Object) (Object, error) {
	if c.writeError != nil {
		return nil, c.writeError
	}
	if _, ok := c.networks[nwid]; !ok {
		return nil, &zerotier.UpstreamError{StatusCode: 404, Message: "missing network"}
	}
	if c.members[nwid] == nil {
		c.members[nwid] = map[string]Object{}
	}
	c.memberWrites++
	c.members[nwid][id] = Merge(c.members[nwid][id], networkClone(p), Object{"id": id, "nwid": nwid})
	return networkClone(c.members[nwid][id]), nil
}
func (c *networkTestController) DeleteMember(_ context.Context, nwid, id string) error {
	if c.writeError != nil {
		return c.writeError
	}
	if _, ok := c.members[nwid][id]; !ok {
		return &zerotier.UpstreamError{StatusCode: 404, Message: "missing member"}
	}
	delete(c.members[nwid], id)
	return nil
}

func newNetworkTestApp(t *testing.T) (*App, *networkTestController, *Actor, *Actor) {
	t.Helper()
	t.Setenv("ZT_ADDR", "")
	t.Setenv("ZT_SECRET", "")
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c := &networkTestController{networks: map[string]Object{}, members: map[string]map[string]Object{}, peers: []Object{}}
	a, err := New(db, c, Config{DataDir: dir, PublicURL: "https://panel.example.test", ControllerURL: "http://127.0.0.1:9993", ControllerTokenFile: filepath.Join(dir, "authtoken.secret")})
	if err != nil {
		t.Fatal(err)
	}
	makeActor := func(id int64, email, role string) *Actor {
		_, err := a.SQL.Exec("INSERT INTO users(id,username,password_salt,password_hash,password_iterations,created_at,updated_at,role) VALUES(?,?,?, ?,600000,?,?,?)", id, email, []byte("test-salt"), []byte("test-hash"), Now(), Now(), role)
		if err != nil {
			t.Fatal(err)
		}
		if err = a.SaveDoc(context.Background(), "user", Str(id), Object{"name": email, "email": email, "options": DefaultUserOptions()}); err != nil {
			t.Fatal(err)
		}
		actor, err := a.UserActor(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		return actor
	}
	owner := makeActor(1, "owner@example.test", "USER")
	other := makeActor(2, "other@example.test", "USER")
	for _, id := range []string{networkTestID, networkTestOtherID} {
		c.networks[id] = Object{"id": id, "nwid": id, "name": "test-" + id, "private": true, "mtu": 2800, "routes": []Object{{"target": "10.10.0.0/24", "via": nil}}, "ipAssignmentPools": []Object{{"ipRangeStart": "10.10.0.1", "ipRangeEnd": "10.10.0.254"}}, "v4AssignMode": Object{"zt": true}, "v6AssignMode": Object{"rfc4193": false, "6plane": false, "zt": false}}
		c.members[id] = map[string]Object{}
		if err = a.SaveDoc(context.Background(), "network", id, Object{"nwid": id, "authorId": Str(owner.ID), "organizationId": "", "name": c.networks[id]["name"], "routes": c.networks[id]["routes"]}); err != nil {
			t.Fatal(err)
		}
	}
	return a, c, owner, other
}
func networkCall(t *testing.T, a *App, u *Actor, path string, in Object) any {
	t.Helper()
	out, err := a.Call(context.Background(), u, path, in)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return out
}
func networkExpectStatus(t *testing.T, err error, status int) {
	t.Helper()
	var target *Error
	if !errors.As(err, &target) || target.Status != status {
		t.Fatalf("expected status %d, got %v", status, err)
	}
}
func networkSave(t *testing.T, a *App, kind, id string, data Object) {
	t.Helper()
	if err := a.SaveDoc(context.Background(), kind, id, data); err != nil {
		t.Fatal(err)
	}
}
func networkMember(t *testing.T, a *App, c *networkTestController, nwid, id string, authorized bool) Object {
	t.Helper()
	c.members[nwid][id] = Object{"id": id, "nwid": nwid, "authorized": authorized, "ipAssignments": []string{"10.10.0.2"}, "tags": []any{}, "capabilities": []any{}}
	meta, err := a.ensureMemberMetadata(context.Background(), nwid, id)
	if err != nil {
		t.Fatal(err)
	}
	return meta
}
func networkOrg(t *testing.T, a *App, owner, member *Actor, role string) {
	t.Helper()
	networkSave(t, a, "organization", "test-org", Object{"ownerId": Str(owner.ID), "orgName": "Test organization", "isActive": true, "maxMembersPerNetwork": 1})
	networkSave(t, a, "membership", "test-org:"+Str(owner.ID), Object{"organizationId": "test-org", "userId": Str(owner.ID), "role": "ADMIN"})
	networkSave(t, a, "membership", "test-org:"+Str(member.ID), Object{"organizationId": "test-org", "userId": Str(member.ID), "role": role})
	networkSave(t, a, "organization_settings", "test-org", Object{"networkConfigRole": "ADMIN"})
	networkSave(t, a, "network", networkTestID, Object{"nwid": networkTestID, "organizationId": "test-org", "authorId": nil, "name": "Organization VPN"})
}

func TestNetworkOwnershipAndCentralFlagCannotBypassLocalData(t *testing.T) {
	a, c, owner, other := newNetworkTestApp(t)
	networkMember(t, a, c, networkTestID, networkTestNode, true)
	_, err := a.Call(context.Background(), other, "network.getNetworkById", Object{"nwid": networkTestID, "organizationId": "forged"})
	networkExpectStatus(t, err, 403)
	for _, path := range []string{"networkMember.getMemberNotes", "networkMember.updateMemberNotes", "networkMember.getNotedMemberIds", "networkMember.bulkDeleteStashed", "networkMember.removePermanentlyDeleted", "network.getMemberStatusEvents", "network.getAnotation"} {
		_, err = a.Call(context.Background(), other, path, Object{"nwid": networkTestID, "central": true, "memberId": networkTestNode, "id": networkTestNode, "notes": "attack"})
		networkExpectStatus(t, err, 403)
	}
	networkCall(t, a, owner, "networkMember.updateMemberNotes", Object{"nwid": networkTestID, "memberId": networkTestNode, "notes": "Owner's private note"})
	networkOrg(t, a, owner, other, "READ_ONLY")
	listed := Obj(networkCall(t, a, other, "network.getNetworkMembers", Object{"nwid": networkTestID}))
	if len(Arr(listed["members"])) != 1 {
		t.Fatal(listed)
	}
	flags := Obj(networkCall(t, a, other, "networkMember.getNotedMemberIds", Object{"nwid": networkTestID}))
	if Bool(flags["canView"]) || len(Arr(flags["memberIds"])) != 0 {
		t.Fatal("read-only notes leaked", flags)
	}
	_, err = a.Call(context.Background(), other, "networkMember.Update", Object{"nwid": networkTestID, "memberId": networkTestNode, "updateParams": Object{"authorized": false}})
	networkExpectStatus(t, err, 403)
	_, err = a.Call(context.Background(), other, "networkMember.getMemberNotes", Object{"nwid": networkTestID, "memberId": networkTestNode})
	networkExpectStatus(t, err, 403)
}

func TestNetworkConfigRoleAndOrganizationQuota(t *testing.T) {
	a, c, owner, member := newNetworkTestApp(t)
	networkOrg(t, a, owner, member, "USER")
	networkMember(t, a, c, networkTestID, networkTestNode, true)
	networkMember(t, a, c, networkTestID, "aabbccddff", false)
	_, err := a.Call(context.Background(), member, "network.dns", Object{"nwid": networkTestID, "organizationId": "", "updateParams": Object{"dns": Object{"domain": "example.test", "servers": []string{"1.1.1.1"}}}})
	networkExpectStatus(t, err, 403)
	_, err = a.Call(context.Background(), member, "networkMember.Update", Object{"nwid": networkTestID, "memberId": "aabbccddff", "updateParams": Object{"authorized": true}})
	networkExpectStatus(t, err, 403)
	if c.memberWrites != 0 {
		t.Fatal("quota failure reached controller")
	}
	_, err = a.Call(context.Background(), owner, "network.privatePublicNetwork", Object{"nwid": networkTestID, "updateParams": Object{"private": false}})
	networkExpectStatus(t, err, 403)
	networkCall(t, a, member, "networkMember.stash", Object{"nwid": networkTestID, "id": networkTestNode})
	networkCall(t, a, member, "networkMember.Update", Object{"nwid": networkTestID, "memberId": "aabbccddff", "updateParams": Object{"authorized": true}})
	view := Obj(networkCall(t, a, member, "network.getNetworkById", Object{"nwid": networkTestID}))
	if Bool(view["canChangeNetworkConfig"]) || Bool(view["canRemovePermanentlyDeleted"]) || Num(view["authorizedMemberCount"]) != 1 {
		t.Fatal(view)
	}
	orgCreated := Obj(networkCall(t, a, owner, "network.createNetwork", Object{"organizationId": "test-org"}))
	meta, _ := a.Doc(context.Background(), "network", Str(orgCreated["id"]))
	if meta["authorId"] != nil {
		t.Fatal("organization network assigned to a personal owner")
	}
}

func TestNetworkMemberLifecycleKeepsNotesUntilFinalRemoval(t *testing.T) {
	a, c, owner, _ := newNetworkTestApp(t)
	networkMember(t, a, c, networkTestID, networkTestNode, true)
	networkCall(t, a, owner, "networkMember.updateMemberNotes", Object{"nwid": networkTestID, "memberId": networkTestNode, "notes": "Useful device notes"})
	networkCall(t, a, owner, "networkMember.stash", Object{"nwid": networkTestID, "id": networkTestNode})
	core := c.members[networkTestID][networkTestNode]
	if Bool(core["authorized"]) || len(Arr(core["ipAssignments"])) != 0 {
		t.Fatal("stash did not revoke access", core)
	}
	networkCall(t, a, owner, "networkMember.delete", Object{"nwid": networkTestID, "id": networkTestNode})
	meta, _ := a.Doc(context.Background(), "member", networkTestID+":"+networkTestNode)
	if !Bool(meta["deleted"]) || !Bool(meta["permanentlyDeleted"]) {
		t.Fatal(meta)
	}
	_, err := a.RESTUpdateMember(context.Background(), owner, networkTestID, networkTestNode, Object{"name": "forgot to restore"})
	networkExpectStatus(t, err, 409)
	updated, err := a.RESTUpdateMember(context.Background(), owner, networkTestID, networkTestNode, Object{"deleted": false, "name": "restored"})
	if err != nil {
		t.Fatal(err)
	}
	if Bool(updated["deleted"]) || Bool(updated["permanentlyDeleted"]) || Bool(updated["authorized"]) {
		t.Fatal(updated)
	}
	notes := Obj(networkCall(t, a, owner, "networkMember.getMemberNotes", Object{"nwid": networkTestID, "memberId": networkTestNode}))
	if notes["notes"] != "Useful device notes" {
		t.Fatal(notes)
	}
	networkCall(t, a, owner, "networkMember.stash", Object{"nwid": networkTestID, "id": networkTestNode})
	networkCall(t, a, owner, "networkMember.delete", Object{"nwid": networkTestID, "id": networkTestNode})
	networkCall(t, a, owner, "networkMember.removePermanentlyDeleted", Object{"nwid": networkTestID, "id": networkTestNode})
	for _, kind := range []string{"member", "member-note", "member-cache"} {
		doc, _ := a.Doc(context.Background(), kind, networkTestID+":"+networkTestNode)
		if len(doc) != 0 {
			t.Fatalf("%s survived removal: %v", kind, doc)
		}
	}
	if _, exists := c.members[networkTestID][networkTestNode]; exists {
		t.Fatal("controller member survived removal")
	}
}

func TestNetworkMutationValidationAndFailureDoNotClearState(t *testing.T) {
	a, c, owner, _ := newNetworkTestApp(t)
	networkMember(t, a, c, networkTestID, networkTestNode, true)
	for _, patch := range []Object{{"ipAssignments": "invalid"}, {"tags": nil}, {"capabilities": []any{"wrong"}}, {"authorized": "false"}} {
		_, err := a.Call(context.Background(), owner, "networkMember.Update", Object{"nwid": networkTestID, "memberId": networkTestNode, "updateParams": patch})
		networkExpectStatus(t, err, 400)
	}
	for _, patch := range []Object{{"name": "should not change", "routes": "bad"}, {"private": false, "mtu": "not a number"}, {"name": "changed", "flowRule": "nonexistentkeyword;"}} {
		_, err := a.RESTUpdateNetwork(context.Background(), owner, networkTestID, patch)
		networkExpectStatus(t, err, 400)
	}
	if c.networkWrites != 0 || c.memberWrites != 0 {
		t.Fatalf("invalid patch wrote to controller: %d %d", c.networkWrites, c.memberWrites)
	}
	c.writeError = errors.New("controller unavailable")
	_, err := a.Call(context.Background(), owner, "networkMember.stash", Object{"nwid": networkTestID, "id": networkTestNode})
	if err == nil {
		t.Fatal("failed controller reported success")
	}
	meta, _ := a.Doc(context.Background(), "member", networkTestID+":"+networkTestNode)
	if Bool(meta["deleted"]) {
		t.Fatal("failed stash hid member")
	}
	c.writeError = nil
	result := Obj(networkCall(t, a, owner, "network.networkDescription", Object{"nwid": networkTestID, "updateParams": Object{"description": "Complete cache response"}}))
	if result["id"] != networkTestID || result["description"] != "Complete cache response" || Num(result["mtu"]) != 2800 {
		t.Fatal("description returned incomplete network", result)
	}
	member := Obj(networkCall(t, a, owner, "networkMember.UpdateDatabaseOnly", Object{"nwid": networkTestID, "id": networkTestNode, "updateParams": Object{"description": "Metadata"}}))
	if Obj(member["member"])["description"] != "Metadata" {
		t.Fatal("metadata response has wrong contract", member)
	}
}

func TestNetworkMemberPagingSortAndAnnotationIsolation(t *testing.T) {
	a, c, owner, other := newNetworkTestApp(t)
	for i, ip := range []string{"10.10.0.100", "10.10.0.2", "10.10.0.20"} {
		id := fmt.Sprintf("aabbccdd%02x", i)
		meta := networkMember(t, a, c, networkTestID, id, i != 2)
		c.members[networkTestID][id]["ipAssignments"] = []string{ip}
		meta["name"] = fmt.Sprintf("Device %d", i)
		networkSave(t, a, "member", networkTestID+":"+id, meta)
	}
	page := Obj(networkCall(t, a, owner, "network.getNetworkMembers", Object{"nwid": networkTestID, "sortBy": "ipAssignments", "sortDir": "asc", "pageSize": 1, "page": 1}))
	if Str(Obj(Arr(page["members"])[0])["id"]) != "aabbccdd02" || Num(page["totalCount"]) != 3 || Num(page["authorizedCount"]) != 2 {
		t.Fatal(page)
	}
	search := Obj(networkCall(t, a, owner, "network.getNetworkMembers", Object{"nwid": networkTestID, "search": "DEVICE 1", "sortBy": "lastSeen"}))
	if len(Arr(search["members"])) != 1 || Num(search["authorizedCount"]) != 2 {
		t.Fatal(search)
	}
	meta, _ := a.Doc(context.Background(), "member", networkTestID+":aabbccdd00")
	label := Obj(networkCall(t, a, owner, "network.addAnotation", Object{"nwid": networkTestID, "nodeid": meta["nodeid"], "name": "production", "color": "#ffaa00"}))
	otherMeta := networkMember(t, a, c, networkTestOtherID, "1122334455", false)
	_, err := a.Call(context.Background(), owner, "networkMember.removeMemberAnotations", Object{"notationId": label["notationId"], "nodeid": otherMeta["nodeid"]})
	networkExpectStatus(t, err, 404)
	_, err = a.Call(context.Background(), other, "networkMember.removeMemberAnotations", Object{"notationId": label["notationId"], "nodeid": meta["nodeid"]})
	networkExpectStatus(t, err, 403)
	labels := Arr(networkCall(t, a, owner, "networkMember.getMemberAnotations", Object{"nwid": networkTestID, "nodeid": meta["nodeid"]}))
	if len(labels) != 1 {
		t.Fatal(labels)
	}
}

func TestNetworkIPConfigurationAndRoutesNotes(t *testing.T) {
	a, _, owner, _ := newNetworkTestApp(t)
	ipv6 := Obj(networkCall(t, a, owner, "network.ipv6", Object{"nwid": networkTestID, "v6AssignMode": Object{"rfc4193": true}}))
	if !Bool(Obj(ipv6["v6AssignMode"])["rfc4193"]) || Obj(ipv6["v6AssignMode"])["zt"] != false {
		t.Fatal(ipv6)
	}
	pool, err := ipv4Pool("10.12.34.99/24")
	if err != nil {
		t.Fatal(err)
	}
	if Str(Obj(Arr(pool["ipAssignmentPools"])[0])["ipRangeStart"]) != "10.12.34.1" {
		t.Fatal(pool)
	}
	networkCall(t, a, owner, "network.managedRoutes", Object{"nwid": networkTestID, "updateParams": Object{"note": "LAN segment", "routeId": routeKey(networkTestID, "10.10.0.0/24")}})
	view := Obj(networkCall(t, a, owner, "network.getNetworkById", Object{"nwid": networkTestID}))
	route := Obj(Arr(Obj(view["network"])["routes"])[0])
	if route["notes"] != "LAN segment" {
		t.Fatal(route)
	}
	_, err = a.Call(context.Background(), owner, "network.managedRoutes", Object{"nwid": networkTestID, "updateParams": Object{"note": "forged", "routeId": routeKey(networkTestOtherID, "10.10.0.0/24")}})
	networkExpectStatus(t, err, 404)
	valid, _, err := validatedPools([]Object{{"ipRangeStart": "fd00::1", "ipRangeEnd": "fd00::ff"}})
	if err != nil || len(valid) != 1 {
		t.Fatalf("IPv6 pools: %v %v", valid, err)
	}
}

func TestNetworkDeletionRemovesCanonicalMemberMetadataKeys(t *testing.T) {
	a, c, owner, _ := newNetworkTestApp(t)
	networkMember(t, a, c, networkTestID, networkTestNode, true)
	networkCall(t, a, owner, "networkMember.updateMemberNotes", Object{"nwid": networkTestID, "memberId": networkTestNode, "notes": "remove me"})
	networkCall(t, a, owner, "network.getNetworkMembers", Object{"nwid": networkTestID})
	networkCall(t, a, owner, "network.deleteNetwork", Object{"nwid": networkTestID})
	for _, kind := range []string{"member", "member-cache", "member-note"} {
		doc, err := a.Doc(context.Background(), kind, networkTestID+":"+networkTestNode)
		if err != nil || len(doc) != 0 {
			t.Fatalf("orphan %s: %v %v", kind, doc, err)
		}
	}
}

func TestNetworkStatusSortTreatsLANAndWANAsSameRank(t *testing.T) {
	now := time.Now()
	a := Object{"conStatus": 2, "lastSeen": now}
	b := Object{"conStatus": 3, "lastSeen": now}
	if memberStatusRank(a, false, now) != memberStatusRank(b, false, now) {
		t.Fatal("LAN/WAN sorting ranks diverged")
	}
}
