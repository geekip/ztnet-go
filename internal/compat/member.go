// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"time"

	"github.com/geekip/ztnet-go/internal/zerotier"
)

func (a *App) RegisterMembers() {
	a.Register("networkMember.getAll", false, "authenticated", func(ctx context.Context, actor *Actor, input Object) (any, error) {
		docs, err := a.Docs(ctx, "network")
		if err != nil {
			return nil, err
		}
		result := []Object{}
		for _, doc := range docs {
			if Str(doc["authorId"]) == Str(actor.ID) {
				if _, err := a.RequireNetwork(ctx, actor, Str(doc["nwid"]), "READ_ONLY"); err == nil {
					result = append(result, doc)
				}
			}
		}
		return result, nil
	})
	a.Register("networkMember.getMemberById", false, "authenticated", a.memberByID)
	a.Register("networkMember.create", true, "authenticated", a.createMember)
	a.Register("networkMember.Update", true, "authenticated", a.updateMemberCompat)
	a.Register("networkMember.Tags", true, "authenticated", a.updateMemberCompat)
	a.Register("networkMember.UpdateDatabaseOnly", true, "authenticated", a.updateMemberMetadata)
	a.Register("networkMember.stash", true, "authenticated", a.stashMember)
	a.Register("networkMember.delete", true, "authenticated", a.deleteMemberCompat)
	a.Register("networkMember.removePermanentlyDeleted", true, "authenticated", a.removePermanentMember)
	a.Register("networkMember.bulkDeleteStashed", true, "authenticated", a.bulkDeleteStashed)
	a.Register("networkMember.getNotedMemberIds", false, "authenticated", a.notedMemberIDs)
	a.Register("networkMember.getMemberNotes", false, "authenticated", a.getMemberNotes)
	a.Register("networkMember.updateMemberNotes", true, "authenticated", a.updateMemberNotes)
	a.Register("networkMember.getMemberAnotations", false, "authenticated", a.memberAnnotations)
	a.Register("networkMember.removeMemberAnotations", true, "authenticated", a.removeMemberAnnotation)
}

func (a *App) ensureMemberMetadata(ctx context.Context, nwid, nodeid string) (Object, error) {
	key := nwid + ":" + nodeid
	meta, err := a.Doc(ctx, "member", key)
	if err != nil {
		return nil, err
	}
	if len(meta) > 0 {
		return meta, nil
	}
	name := ""
	legacy, err := a.Store.MemberMetadata(ctx, nwid)
	if err != nil {
		return nil, err
	}
	if old, ok := legacy[nodeid]; ok {
		name = old.Name
		if old.Note != "" {
			if err := a.SaveDoc(ctx, "member-note", key, Object{"nwid": nwid, "memberId": nodeid, "notes": old.Note, "updatedAt": Now()}); err != nil {
				return nil, err
			}
		}
	}
	if name == "" {
		name, err = a.initialMemberName(ctx, nwid, nodeid)
		if err != nil {
			return nil, err
		}
	}
	meta = Object{"id": nodeid, "memberId": nodeid, "nwid": nwid, "nodeid": networkNumber(key), "name": name, "description": "", "deleted": false, "permanentlyDeleted": false, "present": true, "createdAt": Now(), "statusLogSince": Now()}
	raw, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	_, err = a.SQL.ExecContext(ctx, "INSERT INTO compat_documents(kind,id,data,updated_at) VALUES('member',?,?,?) ON CONFLICT(kind,id) DO NOTHING", key, string(raw), Now())
	if err != nil {
		return nil, err
	}
	return a.Doc(ctx, "member", key)
}

func (a *App) initialMemberName(ctx context.Context, nwid, nodeid string) (string, error) {
	network, err := a.Doc(ctx, "network", nwid)
	if err != nil {
		return "", err
	}
	orgID := Str(network["organizationId"])
	options := Object{}
	if orgID != "" {
		options, err = a.Doc(ctx, "organization_settings", orgID)
	} else {
		var user Object
		user, err = a.Doc(ctx, "user", Str(network["authorId"]))
		options = Obj(user["options"])
	}
	if err != nil {
		return "", err
	}
	if Bool(options["renameNodeGlobally"]) {
		members, err := a.Docs(ctx, "member")
		if err != nil {
			return "", err
		}
		for _, m := range members {
			if Str(m["memberId"]) != nodeid || Bool(m["deleted"]) || Str(m["name"]) == "" {
				continue
			}
			other, err := a.Doc(ctx, "network", Str(m["nwid"]))
			if err != nil {
				return "", err
			}
			if orgID != "" && Str(other["organizationId"]) == orgID || orgID == "" && Str(other["organizationId"]) == "" && Str(other["authorId"]) == Str(network["authorId"]) {
				return Str(m["name"]), nil
			}
		}
	}
	if Bool(options["addMemberIdAsName"]) {
		return nodeid, nil
	}
	return "", nil
}

type networkPeerSource interface {
	Peers(context.Context) ([]zerotier.Object, error)
}

func (a *App) networkPeers(ctx context.Context) (map[string]Object, error) {
	source, ok := a.Controller.(networkPeerSource)
	if !ok {
		return nil, errors.New("The configured controller does not expose peer information")
	}
	peers, err := source.Peers(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]Object{}
	for _, p := range peers {
		out[Str(p["address"])] = p
	}
	return out, nil
}

func memberConnectionStatus(nwid, nodeid string, peer Object) int {
	if strings.HasPrefix(nwid, nodeid) {
		return 4
	}
	if len(peer) == 0 {
		return 0
	}
	if Num(peer["latency"]) == -1 || Num(peer["versionMajor"]) == -1 {
		return 1
	}
	for _, raw := range Arr(peer["paths"]) {
		p := Obj(raw)
		addr := strings.Split(Str(p["address"]), "/")[0]
		if ip, err := netip.ParseAddr(addr); err == nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
			return 2
		}
	}
	return 3
}

func (a *App) decorateMember(ctx context.Context, nwid string, raw, peer Object) (Object, error) {
	nodeid := Str(raw["id"])
	if nodeid == "" {
		nodeid = Str(raw["address"])
	}
	if err := memberID(nodeid); err != nil {
		return nil, err
	}
	meta, err := a.ensureMemberMetadata(ctx, nwid, nodeid)
	if err != nil {
		return nil, err
	}
	key := nwid + ":" + nodeid
	previous, err := a.Doc(ctx, "member-cache", key)
	if err != nil {
		return nil, err
	}
	result := Merge(meta, raw)
	result["id"] = nodeid
	result["memberId"] = nodeid
	result["nwid"] = nwid
	result["nodeid"] = meta["nodeid"]
	result["address"] = nodeid
	if Str(meta["name"]) != "" {
		result["name"] = meta["name"]
	}
	if result["name"] == nil {
		result["name"] = ""
	}
	result["description"] = Str(meta["description"])
	result["deleted"] = Bool(meta["deleted"])
	result["permanentlyDeleted"] = Bool(meta["permanentlyDeleted"])
	result["peers"] = peer
	result["conStatus"] = memberConnectionStatus(nwid, nodeid, peer)
	result["online"] = Num(result["conStatus"]) > 0
	for _, k := range []string{"ipAssignments", "tags", "capabilities"} {
		if result[k] == nil {
			result[k] = []any{}
		}
	}
	result["lastSeen"] = previous["lastSeen"]
	result["physicalAddress"] = previous["physicalAddress"]
	if Num(result["conStatus"]) > 0 {
		result["lastSeen"] = Now()
	}
	for _, p := range Arr(peer["paths"]) {
		path := Obj(p)
		if Bool(path["active"]) {
			result["physicalAddress"] = path["address"]
			if Bool(path["preferred"]) {
				break
			}
		}
	}
	if result["creationTime"] == nil {
		result["creationTime"] = meta["createdAt"]
	}
	links, err := a.memberAnnotationRows(ctx, nwid, Num(meta["nodeid"]))
	if err != nil {
		return nil, err
	}
	result["notations"] = links
	if err := a.SaveDoc(ctx, "member-cache", key, result); err != nil {
		return nil, err
	}
	ips, _ := json.Marshal(result["ipAssignments"])
	if _, err := a.SQL.ExecContext(ctx, "UPDATE compat_documents SET data=json_set(data,'$.authorized',?,'$.ipAssignments',json(?),'$.physicalAddress',?,'$.lastSeen',?,'$.conStatus',?) WHERE kind='member' AND id=?", Bool(result["authorized"]), string(ips), result["physicalAddress"], result["lastSeen"], result["conStatus"], key); err != nil {
		return nil, err
	}
	return result, nil
}

func (a *App) networkMembers(ctx context.Context, actor *Actor, nwid string, central bool) ([]Object, error) {
	if err := networkID(nwid); err != nil {
		return nil, err
	}
	if central {
		v, err := a.centralRequest(ctx, actor, http.MethodGet, "/network/"+nwid+"/member", nil)
		if err != nil {
			return nil, err
		}
		members := []Object{}
		for _, raw := range Arr(v) {
			m := flattenCentral(raw, true)
			m["nwid"] = nwid
			members = append(members, m)
		}
		return members, nil
	}
	raw, err := a.Controller.Members(ctx, nwid)
	if err != nil {
		return nil, err
	}
	peers, err := a.networkPeers(ctx)
	if err != nil {
		return nil, err
	}
	result := []Object{}
	seen := map[string]bool{}
	for _, item := range raw {
		nodeid := Str(item["id"])
		if nodeid == "" {
			nodeid = Str(item["address"])
		}
		seen[nodeid] = true
		m, err := a.decorateMember(ctx, nwid, item, peers[nodeid])
		if err != nil {
			return nil, err
		}
		if _, err := a.SQL.ExecContext(ctx, "UPDATE compat_documents SET data=json_set(data,'$.present',1) WHERE kind='member' AND id=?", nwid+":"+nodeid); err != nil {
			return nil, err
		}
		m["present"] = true
		if err := a.announceDiscoveredMember(ctx, nwid, nodeid, m); err != nil {
			return nil, err
		}
		result = append(result, m)
	}
	meta, err := a.Docs(ctx, "member")
	if err != nil {
		return nil, err
	}
	for _, m := range meta {
		nodeid := Str(m["memberId"])
		if Str(m["nwid"]) != nwid || seen[nodeid] {
			continue
		}
		if _, err := a.SQL.ExecContext(ctx, "UPDATE compat_documents SET data=json_set(data,'$.present',0) WHERE kind='member' AND id=?", nwid+":"+nodeid); err != nil {
			return nil, err
		}
		if !Bool(m["deleted"]) && !Bool(m["permanentlyDeleted"]) {
			continue
		}
		cached, err := a.Doc(ctx, "member-cache", nwid+":"+nodeid)
		if err != nil {
			return nil, err
		}
		row := Merge(cached, m, Object{"id": nodeid, "authorized": false, "conStatus": 0, "peers": Object{}, "present": false})
		result = append(result, row)
	}
	sort.Slice(result, func(i, j int) bool { return Str(result[i]["id"]) < Str(result[j]["id"]) })
	return result, nil
}

func (a *App) announceDiscoveredMember(ctx context.Context, nwid, nodeid string, member Object) error {
	if Bool(member["deleted"]) || Bool(member["permanentlyDeleted"]) {
		return nil
	}
	updated, err := a.SQL.ExecContext(ctx, "UPDATE compat_documents SET data=json_set(data,'$.joinNotified',1) WHERE kind='member' AND id=? AND COALESCE(json_extract(data,'$.joinNotified'),0)=0", nwid+":"+nodeid)
	if err != nil {
		return err
	}
	count, err := updated.RowsAffected()
	if err != nil || count == 0 {
		return err
	}
	network, err := a.Doc(ctx, "network", nwid)
	if err != nil {
		return err
	}
	a.Emit(ctx, "NETWORK_JOIN", Object{"hookType": "NETWORK_JOIN", "organizationId": network["organizationId"], "networkId": nwid, "memberId": nodeid, "changes": Object{}, "automatic": true})
	ownerID := int64(Num(network["authorId"]))
	if orgID := Str(network["organizationId"]); orgID != "" {
		org, err := a.Doc(ctx, "organization", orgID)
		if err != nil {
			return err
		}
		ownerID = int64(Num(org["ownerId"]))
	}
	profile, err := a.Profile(ctx, ownerID)
	if err == nil {
		actor := &Actor{ID: ownerID, Username: Str(profile["username"]), Role: Str(profile["role"]), Profile: profile}
		a.notifyNetworkOperation(ctx, actor, network, "NODE_ADDED", Object{"nodeId": nodeid, "nodeName": member["name"]})
	}
	return nil
}

func (a *App) listNetworkMembers(ctx context.Context, actor *Actor, input Object) (any, error) {
	if _, err := a.networkAccess(ctx, actor, input, "READ_ONLY", false); err != nil {
		return nil, err
	}
	members, err := a.networkMembers(ctx, actor, Str(input["nwid"]), Bool(input["central"]))
	if err != nil {
		return nil, err
	}
	search := strings.ToLower(strings.TrimSpace(Str(input["search"])))
	filtered := []Object{}
	authorized := 0
	for _, m := range members {
		if Bool(m["deleted"]) || Bool(m["permanentlyDeleted"]) || Bool(m["hidden"]) {
			continue
		}
		if Bool(m["authorized"]) {
			authorized++
		}
		haystack := strings.ToLower(strings.Join([]string{Str(m["id"]), Str(m["name"]), Str(m["description"]), Str(m["physicalAddress"]), strings.Join(Strings(m["ipAssignments"]), " ")}, " "))
		if search == "" || strings.Contains(haystack, search) {
			filtered = append(filtered, m)
		}
	}
	sortBy := Str(input["sortBy"])
	if sortBy == "" {
		sortBy = "id"
	}
	switch sortBy {
	case "id", "name", "authorized", "online", "physicalAddress", "ipAssignments", "lastSeen", "creationTime", "conStatus":
	default:
		return nil, Fail(400, "BAD_REQUEST", "Unsupported member sorting column")
	}
	direction := Str(input["sortDir"])
	if direction != "" && direction != "asc" && direction != "desc" {
		return nil, Fail(400, "BAD_REQUEST", "Invalid member sort direction")
	}
	desc := direction == "desc"
	now := time.Now()
	sort.SliceStable(filtered, func(i, j int) bool {
		left, right := filtered[i], filtered[j]
		comparison := 0
		if sortBy == "authorized" || sortBy == "conStatus" || sortBy == "online" || sortBy == "lastSeen" || sortBy == "creationTime" {
			l, r := Num(left[sortBy]), Num(right[sortBy])
			if sortBy == "lastSeen" || sortBy == "creationTime" {
				l = float64(memberDate(left[sortBy]).UnixMilli())
				r = float64(memberDate(right[sortBy]).UnixMilli())
			}
			if sortBy == "conStatus" {
				l = memberStatusRank(left, Bool(input["central"]), now)
				r = memberStatusRank(right, Bool(input["central"]), now)
			}
			if sortBy == "authorized" || sortBy == "online" {
				if Bool(left[sortBy]) {
					l = 1
				}
				if Bool(right[sortBy]) {
					r = 1
				}
			}
			if l < r {
				comparison = -1
			} else if l > r {
				comparison = 1
			}
			if comparison == 0 && sortBy == "conStatus" {
				comparison = memberDate(left["lastSeen"]).Compare(memberDate(right["lastSeen"]))
			}
		} else if sortBy == "ipAssignments" {
			comparison = compareMemberIP(left, right)
		} else {
			l, r := Str(left[sortBy]), Str(right[sortBy])
			comparison = strings.Compare(strings.ToLower(l), strings.ToLower(r))
		}
		if comparison == 0 {
			comparison = strings.Compare(Str(left["id"]), Str(right["id"]))
		}
		if desc {
			return comparison > 0
		}
		return comparison < 0
	})
	page, size := float64(0), float64(50)
	if value, ok := input["page"]; ok {
		var valid bool
		page, valid = networkInteger(value, 0, 9007199254740991)
		if !valid {
			return nil, Fail(400, "BAD_REQUEST", "Invalid member page")
		}
	}
	if value, ok := input["pageSize"]; ok {
		var valid bool
		size, valid = networkInteger(value, 1, 100000)
		if !valid {
			return nil, Fail(400, "BAD_REQUEST", "Invalid member page size")
		}
	}
	start := len(filtered)
	if page*size < float64(len(filtered)) {
		start = int(page * size)
	}
	end := min(start+int(size), len(filtered))
	return Object{"members": filtered[start:end], "totalCount": len(filtered), "authorizedCount": authorized}, nil
}

func memberStatusRank(member Object, central bool, now time.Time) float64 {
	if central {
		if memberDate(member["lastSeen"]).After(now.Add(-5 * time.Minute)) {
			return 1
		}
		return 0
	}
	switch int(Num(member["conStatus"])) {
	case 4:
		return 3
	case 2, 3:
		return 2
	case 1:
		return 1
	}
	return 0
}
func compareMemberIP(a, b Object) int {
	ip := func(m Object) netip.Addr {
		ips := Strings(m["ipAssignments"])
		if len(ips) == 0 {
			return netip.Addr{}
		}
		p, _ := netip.ParseAddr(strings.Split(ips[0], "/")[0])
		return p
	}
	left, right := ip(a), ip(b)
	if !left.IsValid() || !right.IsValid() {
		if left.IsValid() {
			return 1
		}
		if right.IsValid() {
			return -1
		}
		return 0
	}
	// Zero-extend IPv4 like upstream's numeric BigInt comparison.
	key := func(p netip.Addr) [16]byte {
		if p.Is4() {
			var b [16]byte
			v := p.As4()
			copy(b[12:], v[:])
			return b
		}
		return p.As16()
	}
	l, r := key(left), key(right)
	for i := range l {
		if l[i] < r[i] {
			return -1
		}
		if l[i] > r[i] {
			return 1
		}
	}
	return 0
}

func (a *App) memberByID(ctx context.Context, actor *Actor, input Object) (any, error) {
	if _, err := a.networkAccess(ctx, actor, input, "READ_ONLY", false); err != nil {
		return nil, err
	}
	nwid, nodeid, central := Str(input["nwid"]), strings.ToLower(Str(input["id"])), Bool(input["central"])
	raw, err := a.getMemberCore(ctx, actor, nwid, nodeid, central)
	if err != nil {
		return nil, err
	}
	if central {
		return raw, nil
	}
	peers, err := a.networkPeers(ctx)
	if err != nil {
		return nil, err
	}
	return a.decorateMember(ctx, nwid, raw, peers[nodeid])
}

func (a *App) memberChanged(ctx context.Context, actor *Actor, meta Object, nwid, nodeid, action string, changes Object) {
	a.Record(ctx, actor, action, nwid+"/"+nodeid, Str(meta["organizationId"]))
	event := "MEMBER_CONFIG_CHANGED"
	if action == "member.create" {
		event = "NETWORK_JOIN"
	}
	if action == "member.delete" || action == "member.remove" {
		event = "MEMBER_DELETED"
	}
	a.Emit(ctx, event, Object{"hookType": event, "organizationId": meta["organizationId"], "networkId": nwid, "memberId": nodeid, "deletedMemberId": nodeid, "changes": changes, "userId": Str(actor.ID), "userEmail": actor.Profile["email"]})
	notification := ""
	if action == "member.create" {
		notification = "NODE_ADDED"
	}
	if (action == "member.update" && changes["authorized"] == false) || action == "member.stash" {
		notification = "NODE_DELETED"
	}
	if action == "member.delete" || action == "member.remove" {
		notification = "NODE_PERMANENTLY_DELETED"
	}
	if notification != "" {
		name := nodeid
		if member, err := a.Doc(ctx, "member", nwid+":"+nodeid); err == nil && Str(member["name"]) != "" {
			name = Str(member["name"])
		}
		a.notifyNetworkOperation(ctx, actor, meta, notification, Object{"nodeId": nodeid, "nodeName": name})
	}
}

func (a *App) checkMemberCap(ctx context.Context, actor *Actor, metadata Object, nwid, nodeid string, restoring bool) error {
	limit, err := a.networkMemberLimit(ctx, metadata)
	if err != nil || limit == nil {
		return err
	}
	members, err := a.networkMembers(ctx, actor, nwid, false)
	if err != nil {
		return err
	}
	count := 0
	for _, m := range members {
		hidden := Bool(m["deleted"]) || Bool(m["permanentlyDeleted"])
		if Str(m["id"]) == nodeid {
			if hidden && !restoring {
				return Fail(403, "FORBIDDEN", "Restore this deleted member before authorizing it")
			}
			if Bool(m["authorized"]) && !hidden {
				return nil
			}
		}
		if Bool(m["authorized"]) && !hidden {
			count++
		}
	}
	if count >= *limit {
		return Fail(403, "FORBIDDEN", fmt.Sprintf("Organization limit of %d authorized members has been reached", *limit))
	}
	return nil
}

func (a *App) createMember(ctx context.Context, actor *Actor, input Object) (any, error) {
	meta, err := a.networkAccess(ctx, actor, input, "USER", false)
	if err != nil {
		return nil, err
	}
	nwid, nodeid, central := Str(input["nwid"]), strings.ToLower(Str(input["id"])), Bool(input["central"])
	if err := memberID(nodeid); err != nil {
		return nil, err
	}
	if central {
		return a.updateMemberCore(ctx, actor, nwid, nodeid, true, Object{"hidden": false})
	}
	raw, err := a.Controller.Member(ctx, nwid, nodeid)
	if err != nil {
		var upstream *zerotier.UpstreamError
		if !errors.As(err, &upstream) || upstream.StatusCode != 404 {
			return nil, err
		}
		raw, err = a.Controller.UpdateMember(ctx, nwid, nodeid, Object{"authorized": false})
		if err != nil {
			return nil, err
		}
	}
	metadata, err := a.ensureMemberMetadata(ctx, nwid, nodeid)
	if err != nil {
		return nil, err
	}
	if Bool(raw["authorized"]) && (Bool(metadata["deleted"]) || Bool(metadata["permanentlyDeleted"])) {
		if err := a.checkMemberCap(ctx, actor, meta, nwid, nodeid, true); err != nil {
			return nil, err
		}
	}
	metadata["deleted"] = false
	metadata["permanentlyDeleted"] = false
	metadata["joinNotified"] = true
	metadata["statusLogSince"] = Now()
	options := Obj(actor.Profile["options"])
	if Bool(options["addMemberIdAsName"]) && Str(metadata["name"]) == "" {
		metadata["name"] = nodeid
	}
	if err := a.SaveDoc(ctx, "member", nwid+":"+nodeid, metadata); err != nil {
		return nil, err
	}
	a.memberChanged(ctx, actor, meta, nwid, nodeid, "member.create", Object{})
	peers, err := a.networkPeers(ctx)
	if err != nil {
		return nil, err
	}
	return a.decorateMember(ctx, nwid, raw, peers[nodeid])
}

func validateMemberPatch(params Object) (Object, Object, error) {
	core, meta := Object{}, Object{}
	for k, v := range params {
		switch k {
		case "name", "description":
			if _, ok := v.(string); !ok || len(Str(v)) > 16384 {
				return nil, nil, Fail(400, "BAD_REQUEST", "Member name and description must be text")
			}
			meta[k] = v
			if k == "name" {
				core[k] = v
			}
		case "authorized", "activeBridge", "noAutoAssignIps", "ssoExempt":
			if _, ok := v.(bool); !ok {
				return nil, nil, Fail(400, "BAD_REQUEST", k+" must be boolean")
			}
			core[k] = v
		case "ipAssignments":
			addresses := []string{}
			seen := map[string]bool{}
			rows, valid := networkArray(v)
			if !valid {
				return nil, nil, Fail(400, "BAD_REQUEST", "Member IP addresses must be an array")
			}
			if len(rows) > 128 {
				return nil, nil, Fail(400, "BAD_REQUEST", "Too many member addresses")
			}
			for _, raw := range rows {
				ip, err := netip.ParseAddr(Str(raw))
				if err != nil || ip.Zone() != "" {
					return nil, nil, Fail(400, "BAD_REQUEST", "Invalid member IP address")
				}
				if !seen[ip.String()] {
					addresses = append(addresses, ip.String())
					seen[ip.String()] = true
				}
			}
			core[k] = addresses
		case "capabilities":
			values := []int64{}
			rows, valid := networkArray(v)
			if !valid {
				return nil, nil, Fail(400, "BAD_REQUEST", "Capabilities must be an array")
			}
			for _, raw := range rows {
				n, valid := networkInteger(raw, 0, math.MaxUint32)
				if !valid {
					return nil, nil, Fail(400, "BAD_REQUEST", "Invalid capability ID")
				}
				values = append(values, int64(n))
			}
			core[k] = values
		case "tags":
			values := [][]int64{}
			rows, valid := networkArray(v)
			if !valid {
				return nil, nil, Fail(400, "BAD_REQUEST", "Tags must be an array")
			}
			for _, raw := range rows {
				pair, valid := networkArray(raw)
				if !valid || len(pair) != 2 {
					return nil, nil, Fail(400, "BAD_REQUEST", "Tags must be ID/value pairs")
				}
				p := []int64{}
				for _, entry := range pair {
					n, valid := networkInteger(entry, 0, math.MaxUint32)
					if !valid {
						return nil, nil, Fail(400, "BAD_REQUEST", "Invalid tag ID or value")
					}
					p = append(p, int64(n))
				}
				values = append(values, p)
			}
			core[k] = values
		default:
			return nil, nil, Fail(400, "BAD_REQUEST", "Unsupported member field: "+k)
		}
	}
	if len(core)+len(meta) == 0 {
		return nil, nil, Fail(400, "BAD_REQUEST", "No member changes supplied")
	}
	return core, meta, nil
}

func (a *App) updateMemberCompat(ctx context.Context, actor *Actor, input Object) (any, error) {
	metadata, err := a.networkAccess(ctx, actor, input, "USER", false)
	if err != nil {
		return nil, err
	}
	nwid, nodeid, central := Str(input["nwid"]), strings.ToLower(Str(input["memberId"])), Bool(input["central"])
	if nodeid == "" {
		nodeid = strings.ToLower(Str(input["id"]))
	}
	if err := memberID(nodeid); err != nil {
		return nil, err
	}
	corePatch, metaPatch, err := validateMemberPatch(Obj(input["updateParams"]))
	if err != nil {
		return nil, err
	}
	if central {
		return a.updateMemberCore(ctx, actor, nwid, nodeid, true, Merge(corePatch, metaPatch))
	}
	if Bool(corePatch["authorized"]) {
		if err := a.checkMemberCap(ctx, actor, metadata, nwid, nodeid, false); err != nil {
			return nil, err
		}
	}
	var raw Object
	if len(corePatch) > 0 {
		raw, err = a.Controller.UpdateMember(ctx, nwid, nodeid, corePatch)
	} else {
		raw, err = a.Controller.Member(ctx, nwid, nodeid)
	}
	if err != nil {
		return nil, err
	}
	memberMeta, err := a.ensureMemberMetadata(ctx, nwid, nodeid)
	if err != nil {
		return nil, err
	}
	if len(metaPatch) > 0 {
		memberMeta = Merge(memberMeta, metaPatch)
		if err := a.SaveDoc(ctx, "member", nwid+":"+nodeid, memberMeta); err != nil {
			return nil, Fail(500, "INTERNAL_SERVER_ERROR", "Controller update succeeded, but member metadata could not be saved")
		}
	}
	if _, changed := metaPatch["name"]; changed {
		if err := a.renameMemberGlobally(ctx, actor, metadata, nwid, nodeid, Str(metaPatch["name"])); err != nil {
			return nil, err
		}
	}
	a.memberChanged(ctx, actor, metadata, nwid, nodeid, "member.update", Merge(corePatch, metaPatch))
	peers, err := a.networkPeers(ctx)
	if err != nil {
		return nil, err
	}
	return a.decorateMember(ctx, nwid, raw, peers[nodeid])
}

func (a *App) renameMemberGlobally(ctx context.Context, actor *Actor, network Object, nwid, nodeid, name string) error {
	orgID := Str(network["organizationId"])
	enabled := Bool(Obj(actor.Profile["options"])["renameNodeGlobally"])
	if orgID != "" {
		settings, err := a.Doc(ctx, "organization_settings", orgID)
		if err != nil {
			return err
		}
		enabled = Bool(settings["renameNodeGlobally"])
	}
	if !enabled {
		return nil
	}
	docs, err := a.Docs(ctx, "network")
	if err != nil {
		return err
	}
	for _, n := range docs {
		other := Str(n["nwid"])
		if other == nwid {
			continue
		}
		if orgID != "" {
			if Str(n["organizationId"]) != orgID {
				continue
			}
		} else if Str(n["organizationId"]) != "" || Str(n["authorId"]) != Str(actor.ID) {
			continue
		}
		if _, err := a.RequireNetwork(ctx, actor, other, "USER"); err != nil {
			continue
		}
		meta, err := a.Doc(ctx, "member", other+":"+nodeid)
		if err != nil {
			return err
		}
		if len(meta) == 0 || Bool(meta["deleted"]) {
			continue
		}
		if _, err := a.Controller.UpdateMember(ctx, other, nodeid, Object{"name": name}); err != nil {
			return err
		}
		if err := a.PatchDoc(ctx, "member", other+":"+nodeid, Object{"name": name}); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) updateMemberMetadata(ctx context.Context, actor *Actor, input Object) (any, error) {
	network, err := a.networkAccess(ctx, actor, input, "USER", false)
	if err != nil {
		return nil, err
	}
	if Bool(input["central"]) {
		return nil, Fail(400, "BAD_REQUEST", "Local metadata operations do not apply to Central")
	}
	nwid, nodeid := Str(input["nwid"]), Str(input["id"])
	if err := memberID(nodeid); err != nil {
		return nil, err
	}
	metadata, err := a.Doc(ctx, "member", nwid+":"+nodeid)
	if err != nil {
		return nil, err
	}
	if len(metadata) == 0 {
		return nil, Fail(404, "NOT_FOUND", "Member not found")
	}
	params := Obj(input["updateParams"])
	patch := Object{}
	if description, ok := params["description"].(string); ok {
		if len(description) > 16384 {
			return nil, Fail(400, "BAD_REQUEST", "Member description is too long")
		}
		patch["description"] = description
	}
	if deleted, ok := params["deleted"].(bool); ok {
		raw, err := a.Controller.Member(ctx, nwid, nodeid)
		if err != nil {
			return nil, err
		}
		if deleted && Bool(raw["authorized"]) {
			return nil, Fail(403, "FORBIDDEN", "Deauthorize the member before hiding it")
		}
		if !deleted && Bool(raw["authorized"]) {
			if err := a.checkMemberCap(ctx, actor, network, nwid, nodeid, true); err != nil {
				return nil, err
			}
		}
		patch["deleted"] = deleted
		if !deleted {
			patch["permanentlyDeleted"] = false
			patch["statusLogSince"] = Now()
		}
	}
	if len(patch) == 0 {
		return nil, Fail(400, "BAD_REQUEST", "No member metadata changes supplied")
	}
	if err := a.PatchDoc(ctx, "member", nwid+":"+nodeid, patch); err != nil {
		return nil, err
	}
	a.memberChanged(ctx, actor, network, nwid, nodeid, "member.metadata", patch)
	updated, err := a.memberByID(ctx, actor, input)
	if err != nil {
		return nil, err
	}
	return Object{"member": updated}, nil
}

func (a *App) stashMember(ctx context.Context, actor *Actor, input Object) (any, error) {
	network, err := a.networkAccess(ctx, actor, input, "USER", false)
	if err != nil {
		return nil, err
	}
	nwid, nodeid := Str(input["nwid"]), Str(input["id"])
	if err := memberID(nodeid); err != nil {
		return nil, err
	}
	if Bool(input["central"]) {
		return nil, Fail(400, "BAD_REQUEST", "Stashing is available for local controller members")
	}
	patch := Object{"authorized": false, "ipAssignments": []string{}, "tags": []any{}, "capabilities": []any{}}
	raw, err := a.Controller.UpdateMember(ctx, nwid, nodeid, patch)
	if err != nil {
		return nil, err
	}
	if Bool(raw["authorized"]) {
		return nil, Fail(502, "BAD_GATEWAY", "Controller did not deauthorize the member")
	}
	if _, err := a.ensureMemberMetadata(ctx, nwid, nodeid); err != nil {
		return nil, err
	}
	if err := a.PatchDoc(ctx, "member", nwid+":"+nodeid, Object{"deleted": true, "permanentlyDeleted": false}); err != nil {
		return nil, err
	}
	if err := a.SaveDoc(ctx, "member-cache", nwid+":"+nodeid, Merge(raw, Object{"nwid": nwid, "memberId": nodeid})); err != nil {
		return nil, err
	}
	a.memberChanged(ctx, actor, network, nwid, nodeid, "member.stash", patch)
	return raw, nil
}

func (a *App) deleteMemberCompat(ctx context.Context, actor *Actor, input Object) (any, error) {
	network, err := a.networkAccess(ctx, actor, input, "USER", false)
	if err != nil {
		return nil, err
	}
	nwid, nodeid := Str(input["nwid"]), Str(input["id"])
	if err := memberID(nodeid); err != nil {
		return nil, err
	}
	if Bool(input["central"]) {
		_, err := a.centralRequest(ctx, actor, http.MethodDelete, "/network/"+nwid+"/member/"+nodeid, nil)
		return Object{"deleted": err == nil}, err
	}
	metadata, err := a.ensureMemberMetadata(ctx, nwid, nodeid)
	if err != nil {
		return nil, err
	}
	if Bool(metadata["deleted"]) {
		raw, err := a.Controller.Member(ctx, nwid, nodeid)
		if err != nil {
			return nil, err
		}
		if Bool(raw["authorized"]) {
			return nil, Fail(403, "FORBIDDEN", "Deauthorize this member before deleting it")
		}
		if err := a.PatchDoc(ctx, "member", nwid+":"+nodeid, Object{"permanentlyDeleted": true}); err != nil {
			return nil, err
		}
	} else {
		if err := a.Controller.DeleteMember(ctx, nwid, nodeid); err != nil {
			return nil, err
		}
		if err := a.eraseMemberMetadata(ctx, nwid, nodeid); err != nil {
			return nil, err
		}
	}
	a.memberChanged(ctx, actor, network, nwid, nodeid, "member.delete", Object{})
	return Object{"deleted": true}, nil
}

func (a *App) removePermanentMember(ctx context.Context, actor *Actor, input Object) (any, error) {
	network, err := a.RequireNetwork(ctx, actor, Str(input["nwid"]), "ADMIN")
	if err != nil {
		return nil, err
	}
	nwid, nodeid := Str(input["nwid"]), Str(input["id"])
	if err := memberID(nodeid); err != nil {
		return nil, err
	}
	metadata, err := a.Doc(ctx, "member", nwid+":"+nodeid)
	if err != nil {
		return nil, err
	}
	if !Bool(metadata["permanentlyDeleted"]) {
		return nil, Fail(404, "NOT_FOUND", "Member is not permanently deleted")
	}
	if err := a.Controller.DeleteMember(ctx, nwid, nodeid); err != nil {
		var upstream *zerotier.UpstreamError
		if !errors.As(err, &upstream) || upstream.StatusCode != 404 {
			return nil, err
		}
	}
	if err := a.eraseMemberMetadata(ctx, nwid, nodeid); err != nil {
		return nil, err
	}
	a.memberChanged(ctx, actor, network, nwid, nodeid, "member.remove", Object{})
	return Object{"removed": true}, nil
}

func (a *App) eraseMemberMetadata(ctx context.Context, nwid, nodeid string) error {
	key := nwid + ":" + nodeid
	meta, err := a.Doc(ctx, "member", key)
	if err != nil {
		return err
	}
	links, err := a.Docs(ctx, "annotation-link")
	if err != nil {
		return err
	}
	for _, link := range links {
		if Str(link["nwid"]) == nwid && Num(link["nodeid"]) == Num(meta["nodeid"]) {
			if err := a.DeleteDoc(ctx, "annotation-link", Str(link["id"])); err != nil {
				return err
			}
		}
	}
	for _, kind := range []string{"member", "member-note", "member-cache"} {
		if err := a.DeleteDoc(ctx, kind, key); err != nil {
			return err
		}
	}
	return a.Store.DeleteMemberMetadata(ctx, nwid, nodeid)
}

func (a *App) bulkDeleteStashed(ctx context.Context, actor *Actor, input Object) (any, error) {
	network, err := a.RequireNetwork(ctx, actor, Str(input["nwid"]), "USER")
	if err != nil {
		return nil, err
	}
	nwid := Str(input["nwid"])
	members, err := a.networkMembers(ctx, actor, nwid, false)
	if err != nil {
		return nil, err
	}
	count := 0
	for _, m := range members {
		if !Bool(m["deleted"]) || Bool(m["permanentlyDeleted"]) {
			continue
		}
		if Bool(m["authorized"]) {
			return nil, Fail(403, "FORBIDDEN", "A stashed member is still authorized; deauthorize it before deleting")
		}
	}
	for _, m := range members {
		if !Bool(m["deleted"]) || Bool(m["permanentlyDeleted"]) {
			continue
		}
		if err := a.PatchDoc(ctx, "member", nwid+":"+Str(m["id"]), Object{"permanentlyDeleted": true}); err != nil {
			return nil, err
		}
		count++
	}
	a.memberChanged(ctx, actor, network, nwid, "bulk", "member.delete", Object{"count": count})
	return Object{"deletedCount": count, "message": fmt.Sprintf("Marked %d stashed members as permanently deleted", count)}, nil
}

func memberDate(v any) time.Time {
	if t, ok := v.(time.Time); ok {
		return t
	}
	if n := Num(v); n > 0 {
		return time.UnixMilli(int64(n))
	}
	t, _ := time.Parse(time.RFC3339Nano, Str(v))
	return t
}
