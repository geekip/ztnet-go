// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"net/mail"
	"net/netip"
	"regexp"
	"sort"
	"strings"
)

var networkPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)
var memberPattern = regexp.MustCompile(`^[0-9a-f]{10}$`)

func networkID(v string) error {
	if !networkPattern.MatchString(v) {
		return Fail(400, "BAD_REQUEST", "Network ID must be 16 lowercase hexadecimal characters")
	}
	return nil
}
func memberID(v string) error {
	if !memberPattern.MatchString(v) {
		return Fail(400, "BAD_REQUEST", "Member ID must be 10 lowercase hexadecimal characters")
	}
	return nil
}
func networkNumber(v string) int64 {
	sum := sha256.Sum256([]byte(v))
	return int64(binary.BigEndian.Uint64(sum[:8]) & ((1 << 52) - 1))
}
func routeKey(nwid, target string) string {
	sum := sha256.Sum256([]byte(nwid + "/" + target))
	return hex.EncodeToString(sum[:12])
}

var networkCIDRs = []string{"10.121.15.0/24", "10.121.16.0/24", "10.121.17.0/24", "10.121.18.0/24", "10.121.19.0/24", "10.121.20.0/24", "10.121.21.0/24", "10.121.22.0/24", "10.121.23.0/24", "10.121.24.0/24", "172.25.25.0/24", "172.25.26.0/24", "172.25.27.0/24", "172.25.28.0/24", "172.25.29.0/24", "172.25.30.0/24"}

func (a *App) RequireNetwork(ctx context.Context, actor *Actor, nwid, minRole string) (Object, error) {
	if actor == nil {
		return nil, Fail(401, "UNAUTHORIZED", "Sign in required")
	}
	if err := networkID(nwid); err != nil {
		return nil, err
	}
	metadata, err := a.Doc(ctx, "network", nwid)
	if err != nil {
		return nil, err
	}
	if len(metadata) == 0 {
		return nil, Fail(404, "NOT_FOUND", "Network is not assigned to a user or organization")
	}
	if orgID := Str(metadata["organizationId"]); orgID != "" {
		if _, err := a.RequireOrg(ctx, actor, orgID, minRole); err != nil {
			return nil, err
		}
		return metadata, nil
	}
	if Str(metadata["authorId"]) != Str(actor.ID) {
		return nil, Fail(403, "FORBIDDEN", "You do not have access to this network")
	}
	if err := a.requirePersonalAccess(ctx, actor, RoleLevel(minRole) > RoleLevel("READ_ONLY")); err != nil {
		return nil, err
	}
	return metadata, nil
}

func (a *App) requirePersonalAccess(ctx context.Context, actor *Actor, write bool) error {
	if actor == nil {
		return Fail(401, "UNAUTHORIZED", "Sign in required")
	}
	if Str(actor.Profile["apiTokenId"]) != "" {
		allowed := false
		for _, scope := range Strings(actor.Profile["apiAuthorizationType"]) {
			if scope == "PERSONAL" {
				allowed = true
			}
		}
		if !allowed {
			return Fail(403, "FORBIDDEN", "This API token has no personal network scope")
		}
	}
	if !write || actor.Role == "ADMIN" {
		return nil
	}
	profile, err := a.Doc(ctx, "user", Str(actor.ID))
	if err != nil {
		return err
	}
	if groupID := Str(profile["userGroupId"]); groupID != "" {
		group, err := a.Doc(ctx, "user_group", groupID)
		if err != nil {
			return err
		}
		if access := Str(group["accessLevel"]); access == "READ_ONLY" || access == "READ" {
			return Fail(403, "FORBIDDEN", "Your user group has read-only network access")
		}
	}
	return nil
}

func (a *App) networkAccess(ctx context.Context, actor *Actor, input Object, minRole string, configRole bool) (Object, error) {
	nwid := Str(input["nwid"])
	if err := networkID(nwid); err != nil {
		return nil, err
	}
	if Bool(input["central"]) {
		if err := a.requirePersonalAccess(ctx, actor, RoleLevel(minRole) > RoleLevel("READ_ONLY")); err != nil {
			return nil, err
		}
		return Object{"nwid": nwid, "authorId": Str(actor.ID)}, nil
	}
	metadata, err := a.RequireNetwork(ctx, actor, nwid, minRole)
	if err != nil {
		return nil, err
	}
	if configRole && Str(metadata["organizationId"]) != "" {
		orgID := Str(metadata["organizationId"])
		org, err := a.Doc(ctx, "organization", orgID)
		if err != nil {
			return nil, err
		}
		settings, err := a.Doc(ctx, "organization_settings", orgID)
		if err != nil {
			return nil, err
		}
		settings = Merge(Obj(org["settings"]), settings)
		role := Str(settings["networkConfigRole"])
		if role == "" {
			role = "USER"
		}
		if _, err := a.RequireOrg(ctx, actor, orgID, role); err != nil {
			return nil, err
		}
	}
	return metadata, nil
}

func (a *App) RegisterNetworks() {
	a.Register("network.getUserNetworks", false, "authenticated", a.listUserNetworks)
	a.Register("network.getNetworkById", false, "authenticated", a.networkByID)
	a.Register("network.getNetworkMembers", false, "authenticated", a.listNetworkMembers)
	a.Register("network.createNetwork", true, "authenticated", func(ctx context.Context, u *Actor, in Object) (any, error) { return a.createLocalNetwork(ctx, u, in) })
	a.Register("network.deleteNetwork", true, "authenticated", a.deleteNetworkCompat)
	for _, name := range []string{"ipv6", "enableIpv4AutoAssign", "managedRoutes", "easyIpAssignment", "advancedIpAssignment", "privatePublicNetwork", "networkName", "networkDescription", "dns", "mtu", "multiCast"} {
		name := name
		a.Register("network."+name, true, "authenticated", func(ctx context.Context, u *Actor, in Object) (any, error) { return a.changeNetwork(ctx, u, in, name) })
	}
	a.Register("network.inviteUserByMail", true, "authenticated", a.inviteNetworkMember)
	a.Register("network.addAnotation", true, "authenticated", a.addAnnotation)
	a.Register("network.getAnotation", false, "authenticated", a.listAnnotations)
	a.RegisterMembers()
	a.RegisterFlows()
	a.RegisterStatus()
}

func (a *App) networkChanged(ctx context.Context, actor *Actor, metadata Object, nwid string, changes Object) {
	orgID := Str(metadata["organizationId"])
	a.Record(ctx, actor, "network.update", nwid, orgID)
	a.Emit(ctx, "NETWORK_CONFIG_CHANGED", Object{"hookType": "NETWORK_CONFIG_CHANGED", "organizationId": orgID, "userId": Str(actor.ID), "userEmail": actor.Profile["email"], "networkId": nwid, "changes": changes})
}

func (a *App) networkSummary(ctx context.Context, actor *Actor, meta, core Object, central bool) (Object, error) {
	nwid := Str(core["id"])
	if nwid == "" {
		nwid = Str(meta["nwid"])
	}
	result := Merge(meta, core)
	result["id"] = nwid
	result["nwid"] = nwid
	for _, key := range []string{"description", "flowRule", "capabilitiesByName", "tagsByName"} {
		if v, ok := meta[key]; ok {
			result[key] = v
		}
	}
	if result["description"] == nil {
		result["description"] = ""
	}
	for _, key := range []string{"ipAssignmentPools", "routes", "rules", "capabilities", "tags"} {
		if result[key] == nil {
			result[key] = []any{}
		}
	}
	for _, key := range []string{"v4AssignMode", "v6AssignMode", "dns", "capabilitiesByName", "tagsByName"} {
		if result[key] == nil {
			result[key] = Object{}
		}
	}
	routes := []Object{}
	notes := Obj(meta["routeNotes"])
	for _, raw := range Arr(result["routes"]) {
		route := Copy(Obj(raw))
		target := Str(route["target"])
		route["id"] = routeKey(nwid, target)
		route["networkId"] = nwid
		route["notes"] = Str(notes[target])
		routes = append(routes, route)
	}
	result["routes"] = routes
	result["cidr"] = networkCIDRs
	duplicates := []Object{}
	if !central {
		others, err := a.Docs(ctx, "network")
		if err != nil {
			return nil, err
		}
		for _, other := range others {
			if Str(other["nwid"]) == nwid || Str(other["authorId"]) != Str(actor.ID) {
				continue
			}
			if _, err := a.RequireNetwork(ctx, actor, Str(other["nwid"]), "READ_ONLY"); err != nil {
				continue
			}
			dups := []string{}
			for _, r := range routes {
				for _, o := range Arr(other["routes"]) {
					if Str(r["target"]) == Str(Obj(o)["target"]) {
						dups = append(dups, Str(r["target"]))
					}
				}
			}
			if len(dups) > 0 {
				duplicates = append(duplicates, Merge(other, Object{"duplicatedIPs": dups}))
			}
		}
	}
	result["duplicateRoutes"] = duplicates
	return result, nil
}

func (a *App) listUserNetworks(ctx context.Context, actor *Actor, input Object) (any, error) {
	if Bool(input["central"]) {
		v, err := a.centralRequest(ctx, actor, http.MethodGet, "/network", nil)
		if err != nil {
			return nil, err
		}
		out := []Object{}
		for _, raw := range Arr(v) {
			out = append(out, flattenCentral(raw, false))
		}
		return out, nil
	}
	docs, err := a.Docs(ctx, "network")
	if err != nil {
		return nil, err
	}
	out := []Object{}
	for _, meta := range docs {
		if Str(meta["authorId"]) != Str(actor.ID) {
			continue
		}
		nwid := Str(meta["nwid"])
		if _, err := a.RequireNetwork(ctx, actor, nwid, "READ_ONLY"); err != nil {
			continue
		}
		core, err := a.getNetworkCore(ctx, actor, nwid, false)
		if err != nil {
			return nil, err
		}
		summary, err := a.networkSummary(ctx, actor, meta, core, false)
		if err != nil {
			return nil, err
		}
		members, err := a.networkMembers(ctx, actor, nwid, false)
		if err != nil {
			return nil, err
		}
		active, authorized := 0, 0
		for _, m := range members {
			if Bool(m["deleted"]) || Bool(m["permanentlyDeleted"]) {
				continue
			}
			active++
			if Bool(m["authorized"]) {
				authorized++
			}
		}
		summary["memberCounts"] = Object{"authorized": authorized, "total": active, "display": fmt.Sprintf("%d (%d)", authorized, active)}
		summary["networkMembers"] = members
		out = append(out, summary)
	}
	sort.Slice(out, func(i, j int) bool { return Str(out[i]["name"]) < Str(out[j]["name"]) })
	return out, nil
}

func (a *App) networkByID(ctx context.Context, actor *Actor, input Object) (any, error) {
	meta, err := a.networkAccess(ctx, actor, input, "READ_ONLY", false)
	if err != nil {
		return nil, err
	}
	nwid, central := Str(input["nwid"]), Bool(input["central"])
	core, err := a.getNetworkCore(ctx, actor, nwid, central)
	if err != nil {
		return nil, err
	}
	summary, err := a.networkSummary(ctx, actor, meta, core, central)
	if err != nil {
		return nil, err
	}
	members, err := a.networkMembers(ctx, actor, nwid, central)
	if err != nil {
		return nil, err
	}
	stashed, permanent := []Object{}, []Object{}
	count, authorized := 0, 0
	for _, m := range members {
		if Bool(m["permanentlyDeleted"]) {
			permanent = append(permanent, m)
		} else if Bool(m["deleted"]) {
			stashed = append(stashed, m)
		} else {
			count++
			if Bool(m["authorized"]) {
				authorized++
			}
		}
	}
	_, configErr := a.networkAccess(ctx, actor, input, "USER", true)
	_, removeErr := a.networkAccess(ctx, actor, input, "ADMIN", false)
	var limit any
	if orgID := Str(meta["organizationId"]); orgID != "" {
		org, err := a.Doc(ctx, "organization", orgID)
		if err != nil {
			return nil, err
		}
		limit = org["maxMembersPerNetwork"]
	}
	return Object{"network": summary, "memberCount": count, "authorizedMemberCount": authorized, "memberLimit": limit, "zombieMembers": stashed, "permanentlyDeletedMembers": permanent, "canChangeNetworkConfig": configErr == nil, "canRemovePermanentlyDeleted": !central && removeErr == nil}, nil
}

func (a *App) createLocalNetwork(ctx context.Context, actor *Actor, input Object) (Object, error) {
	central := Bool(input["central"])
	orgID := Str(input["organizationId"])
	if orgID == "" || central {
		if err := a.requirePersonalAccess(ctx, actor, true); err != nil {
			return nil, err
		}
	}
	docs, err := a.Docs(ctx, "network")
	if err != nil {
		return nil, err
	}
	if !central {
		if orgID != "" {
			org, err := a.RequireOrg(ctx, actor, orgID, "USER")
			if err != nil {
				return nil, err
			}
			if limit, ok := org["maxNetworks"]; ok && limit != nil {
				count := 0
				for _, d := range docs {
					if Str(d["organizationId"]) == orgID {
						count++
					}
				}
				if float64(count) >= Num(limit) {
					return nil, Fail(403, "FORBIDDEN", "Organization network limit reached")
				}
			}
		} else {
			settings, err := a.Settings(ctx)
			if err != nil {
				return nil, err
			}
			if enabled, ok := settings["enablePersonalNetworks"]; ok && !Bool(enabled) {
				return nil, Fail(403, "FORBIDDEN", "Personal networks are disabled; create an organization network")
			}
			profile, err := a.Doc(ctx, "user", Str(actor.ID))
			if err != nil {
				return nil, err
			}
			group := Obj(actor.Profile["userGroup"])
			if groupID := Str(profile["userGroupId"]); groupID != "" {
				group, err = a.Doc(ctx, "user_group", groupID)
				if err != nil {
					return nil, err
				}
			}
			if limit, ok := group["maxNetworks"]; ok && limit != nil {
				count := 0
				for _, d := range docs {
					if Str(d["authorId"]) == Str(actor.ID) {
						count++
					}
				}
				if float64(count) >= Num(limit) {
					return nil, Fail(403, "FORBIDDEN", "Your user group network limit has been reached")
				}
			}
		}
	}
	name := strings.TrimSpace(Str(input["name"]))
	if name == "" {
		name = strings.TrimSpace(Str(input["networkName"]))
	}
	if name == "" {
		name = "network-" + ID()[:8]
	}
	if len(name) > 256 {
		return nil, Fail(400, "BAD_REQUEST", "Network name is too long")
	}
	used := map[string]int{}
	for _, d := range docs {
		if Str(d["authorId"]) == Str(actor.ID) {
			for _, r := range Arr(d["routes"]) {
				used[Str(Obj(r)["target"])]++
			}
		}
	}
	cidr := networkCIDRs[0]
	for _, candidate := range networkCIDRs {
		if used[candidate] < used[cidr] {
			cidr = candidate
		}
	}
	patch, err := ipv4Pool(cidr)
	if err != nil {
		return nil, err
	}
	patch["name"] = name
	patch["private"] = true
	var core Object
	if central {
		value, err := a.centralRequest(ctx, actor, http.MethodPost, "/network", Object{"config": patch, "description": "created with ztnet-go"})
		if err != nil {
			return nil, err
		}
		return flattenCentral(value, false), nil
	}
	core, err = a.Controller.CreateNetwork(ctx, patch)
	if err != nil {
		return nil, err
	}
	nwid := Str(core["id"])
	if err := networkID(nwid); err != nil {
		return nil, err
	}
	meta := Object{"nwid": nwid, "authorId": Str(actor.ID), "organizationId": orgID, "name": core["name"], "description": "", "routes": patch["routes"], "createdAt": Now(), "updatedAt": Now()}
	if orgID != "" {
		meta["authorId"] = nil
	}
	if err := a.SaveDoc(ctx, "network", nwid, meta); err != nil {
		return nil, Fail(500, "INTERNAL_SERVER_ERROR", "Controller created the network, but its ownership could not be saved; assign it from Unlinked Networks")
	}
	a.Record(ctx, actor, "network.create", nwid, orgID)
	a.Emit(ctx, "NETWORK_CREATED", Object{"hookType": "NETWORK_CREATED", "organizationId": orgID, "networkId": nwid, "userId": Str(actor.ID), "userEmail": actor.Profile["email"]})
	a.notifyNetworkOperation(ctx, actor, meta, "NETWORK_CREATED", Object{"networkName": core["name"], "networkId": nwid})
	return Merge(core, Object{"nwid": nwid}), nil
}

func ipv4Pool(cidr string) (Object, error) {
	p, err := netip.ParsePrefix(cidr)
	if err != nil || !p.Addr().Is4() || p.Bits() > 30 {
		return nil, Fail(400, "BAD_REQUEST", "Automatic IPv4 assignment requires an IPv4 CIDR between /0 and /30")
	}
	p = p.Masked()
	bytes := p.Addr().As4()
	start := binary.BigEndian.Uint32(bytes[:])
	end := start | uint32((uint64(1)<<uint(32-p.Bits()))-1)
	toIP := func(n uint32) string {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], n)
		return netip.AddrFrom4(b).String()
	}
	return Object{"ipAssignmentPools": []Object{{"ipRangeStart": toIP(start + 1), "ipRangeEnd": toIP(end - 1)}}, "routes": []Object{{"target": p.String(), "via": nil}}, "v4AssignMode": Object{"zt": true}}, nil
}

func (a *App) deleteNetworkCompat(ctx context.Context, actor *Actor, input Object) (any, error) {
	meta, err := a.networkAccess(ctx, actor, input, "USER", false)
	if err != nil {
		return nil, err
	}
	nwid, central := Str(input["nwid"]), Bool(input["central"])
	if central {
		_, err = a.centralRequest(ctx, actor, http.MethodDelete, "/network/"+nwid, nil)
	} else {
		err = a.Controller.DeleteNetwork(ctx, nwid)
	}
	if err != nil {
		return nil, err
	}
	if !central {
		for _, kind := range []string{"member", "member-cache", "member-note", "annotation", "annotation-link", "network-status-event"} {
			docs, err := a.Docs(ctx, kind)
			if err != nil {
				return nil, err
			}
			for _, d := range docs {
				if Str(d["nwid"]) == nwid {
					key := Str(d["id"])
					if kind == "member" || kind == "member-cache" || kind == "member-note" {
						key = nwid + ":" + Str(d["memberId"])
					}
					if err := a.DeleteDoc(ctx, kind, key); err != nil {
						return nil, err
					}
				}
			}
		}
		if err := a.DeleteDoc(ctx, "network", nwid); err != nil {
			return nil, err
		}
		if err := a.Store.DeleteNetworkMetadata(ctx, nwid); err != nil {
			return nil, err
		}
	}
	a.Record(ctx, actor, "network.delete", nwid, Str(meta["organizationId"]))
	a.Emit(ctx, "NETWORK_DELETED", Object{"hookType": "NETWORK_DELETED", "networkId": nwid, "organizationId": meta["organizationId"], "userId": Str(actor.ID), "userEmail": actor.Profile["email"]})
	if !central {
		a.notifyNetworkOperation(ctx, actor, meta, "NETWORK_DELETED", Object{"networkName": meta["name"], "networkId": nwid})
	}
	return true, nil
}

func (a *App) changeNetwork(ctx context.Context, actor *Actor, input Object, operation string) (any, error) {
	configRole := operation == "ipv6" || operation == "enableIpv4AutoAssign" || operation == "managedRoutes" || operation == "easyIpAssignment" || operation == "advancedIpAssignment" || operation == "dns"
	meta, err := a.networkAccess(ctx, actor, input, "USER", configRole)
	if err != nil {
		return nil, err
	}
	nwid, central := Str(input["nwid"]), Bool(input["central"])
	params := Obj(input["updateParams"])
	patch := Object{}
	core, err := a.getNetworkCore(ctx, actor, nwid, central)
	if err != nil {
		return nil, err
	}
	switch operation {
	case "ipv6":
		mode := Obj(input["v6AssignMode"])
		if len(mode) == 0 {
			return nil, Fail(400, "BAD_REQUEST", "IPv6 assignment mode is required")
		}
		combined := Copy(Obj(core["v6AssignMode"]))
		for _, k := range []string{"6plane", "rfc4193", "zt"} {
			if v, ok := mode[k]; ok {
				if _, valid := v.(bool); !valid {
					return nil, Fail(400, "BAD_REQUEST", "IPv6 flags must be boolean")
				}
				combined[k] = v
			}
		}
		patch["v6AssignMode"] = combined
	case "enableIpv4AutoAssign":
		v, ok := Obj(params["v4AssignMode"])["zt"].(bool)
		if !ok {
			return nil, Fail(400, "BAD_REQUEST", "IPv4 assignment mode must be boolean")
		}
		patch["v4AssignMode"] = Object{"zt": v}
	case "networkName":
		name := strings.TrimSpace(Str(params["name"]))
		if name == "" || len(name) > 256 {
			return nil, Fail(400, "BAD_REQUEST", "Network name must contain 1–256 bytes")
		}
		patch["name"] = name
	case "networkDescription":
		desc, ok := params["description"].(string)
		if !ok || len(desc) > 16384 {
			return nil, Fail(400, "BAD_REQUEST", "Description must be text of at most 16384 bytes")
		}
		patch["description"] = desc
		if !central {
			if err := a.PatchDoc(ctx, "network", nwid, Object{"description": desc, "updatedAt": Now()}); err != nil {
				return nil, err
			}
			a.networkChanged(ctx, actor, meta, nwid, patch)
			return a.networkSummary(ctx, actor, Merge(meta, Object{"description": desc}), core, false)
		}
	case "privatePublicNetwork":
		value, ok := params["private"].(bool)
		if !ok {
			return nil, Fail(400, "BAD_REQUEST", "Private setting must be boolean")
		}
		if !value && !central {
			if limit, err := a.networkMemberLimit(ctx, meta); err != nil {
				return nil, err
			} else if limit != nil {
				return nil, Fail(403, "FORBIDDEN", "An organization with a member cap cannot have public networks")
			}
		}
		patch["private"] = value
	case "mtu":
		value, valid := networkInteger(params["mtu"], 1280, 10000)
		if !valid {
			return nil, Fail(400, "BAD_REQUEST", "MTU must be an integer between 1280 and 10000")
		}
		patch["mtu"] = int(value)
	case "multiCast":
		if value, ok := params["multicastLimit"]; ok {
			n, valid := networkInteger(value, 0, 65535)
			if !valid {
				return nil, Fail(400, "BAD_REQUEST", "Invalid multicast limit")
			}
			patch["multicastLimit"] = int(n)
		}
		if value, ok := params["enableBroadcast"]; ok {
			if _, valid := value.(bool); !valid {
				return nil, Fail(400, "BAD_REQUEST", "Broadcast setting must be boolean")
			}
			patch["enableBroadcast"] = value
		}
	case "dns":
		if Bool(params["clearDns"]) {
			patch["dns"] = Object{"domain": "", "servers": []string{}}
		} else {
			dns := Obj(params["dns"])
			domain := strings.TrimSpace(Str(dns["domain"]))
			if domain == "" || len(domain) > 253 || strings.ContainsAny(domain, " /\\\r\n\t") {
				return nil, Fail(400, "BAD_REQUEST", "Invalid DNS domain")
			}
			servers := Strings(dns["servers"])
			for _, server := range servers {
				ip, err := netip.ParseAddr(server)
				if err != nil || ip.Zone() != "" {
					return nil, Fail(400, "BAD_REQUEST", "Invalid DNS server")
				}
			}
			patch["dns"] = Object{"domain": domain, "servers": servers}
		}
	case "easyIpAssignment":
		routes := Arr(params["routes"])
		if len(routes) == 0 {
			return nil, Fail(400, "BAD_REQUEST", "An IPv4 CIDR route is required")
		}
		patch, err = ipv4Pool(Str(Obj(routes[0])["target"]))
		if err != nil {
			return nil, err
		}
	case "advancedIpAssignment":
		pools, added, err := validatedPools(params["ipAssignmentPools"])
		if err != nil {
			return nil, err
		}
		patch["ipAssignmentPools"] = pools
		routes := []Object{}
		seen := map[string]bool{}
		for _, raw := range append(Arr(core["routes"]), objectsAsAny(added)...) {
			r := Obj(raw)
			target := Str(r["target"])
			if !seen[target] {
				seen[target] = true
				routes = append(routes, Object{"target": target, "via": r["via"]})
			}
		}
		patch["routes"] = routes
	case "managedRoutes":
		if note, ok := params["note"].(string); ok {
			if len(note) > 4096 {
				return nil, Fail(400, "BAD_REQUEST", "Route note is too long")
			}
			target := ""
			for _, r := range Arr(core["routes"]) {
				t := Str(Obj(r)["target"])
				if routeKey(nwid, t) == Str(params["routeId"]) {
					target = t
				}
			}
			if target == "" {
				return nil, Fail(404, "NOT_FOUND", "Route does not belong to this network")
			}
			notes := Copy(Obj(meta["routeNotes"]))
			notes[target] = note
			if central {
				return nil, Fail(400, "BAD_REQUEST", "Central does not support local route notes")
			}
			if err := a.PatchDoc(ctx, "network", nwid, Object{"routeNotes": notes}); err != nil {
				return nil, err
			}
			meta["routeNotes"] = notes
		}
		if raw, ok := params["routes"]; ok {
			routes, err := validatedRoutes(raw)
			if err != nil {
				return nil, err
			}
			patch["routes"] = routes
		}
		if via, present := params["via"]; present && Str(params["routeId"]) != "" {
			routes := []Object{}
			found := false
			for _, r := range Arr(core["routes"]) {
				route := Object{"target": Obj(r)["target"], "via": Obj(r)["via"]}
				if routeKey(nwid, Str(route["target"])) == Str(params["routeId"]) {
					route["via"] = via
					found = true
				}
				routes = append(routes, route)
			}
			if !found {
				return nil, Fail(404, "NOT_FOUND", "Route not found")
			}
			valid, err := validatedRoutes(routes)
			if err != nil {
				return nil, err
			}
			patch["routes"] = valid
		}
		if len(patch) == 0 {
			if _, ok := params["note"]; !ok {
				return nil, Fail(400, "BAD_REQUEST", "No route changes supplied")
			}
			a.networkChanged(ctx, actor, meta, nwid, params)
			return a.networkSummary(ctx, actor, meta, core, central)
		}
	}
	if len(patch) == 0 {
		return nil, Fail(400, "BAD_REQUEST", "No network changes supplied")
	}
	updated, err := a.updateNetworkCore(ctx, actor, nwid, central, patch)
	if err != nil {
		return nil, err
	}
	if !central {
		cache := Object{"updatedAt": Now()}
		for _, k := range []string{"name", "routes"} {
			if v, ok := patch[k]; ok {
				cache[k] = v
			}
		}
		if err := a.PatchDoc(ctx, "network", nwid, cache); err != nil {
			return nil, Fail(500, "INTERNAL_SERVER_ERROR", "Controller changed successfully, but metadata could not be saved")
		}
	}
	a.networkChanged(ctx, actor, meta, nwid, patch)
	return updated, nil
}

func objectsAsAny(objects []Object) []any {
	out := make([]any, len(objects))
	for i, o := range objects {
		out[i] = o
	}
	return out
}

func validatedRoutes(raw any) ([]Object, error) {
	rows, valid := networkArray(raw)
	if !valid {
		return nil, Fail(400, "BAD_REQUEST", "Managed routes must be an array")
	}
	if len(rows) > 1024 {
		return nil, Fail(400, "BAD_REQUEST", "Too many managed routes")
	}
	out := []Object{}
	seen := map[string]bool{}
	for _, r := range rows {
		route := Obj(r)
		p, err := netip.ParsePrefix(strings.TrimSpace(Str(route["target"])))
		if err != nil {
			return nil, Fail(400, "BAD_REQUEST", "Route target must use CIDR notation")
		}
		via := strings.TrimSpace(Str(route["via"]))
		var next any
		if via != "" && via != "lan" {
			ip, err := netip.ParseAddr(via)
			if err != nil || ip.Zone() != "" || ip.Is4() != p.Addr().Is4() {
				return nil, Fail(400, "BAD_REQUEST", "Route gateway must be an address in the same IP family")
			}
			next = ip.String()
		}
		target := p.Masked().String()
		key := target + "/" + Str(next)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, Object{"target": target, "via": next})
	}
	return out, nil
}

func validatedPools(raw any) ([]Object, []Object, error) {
	rows, valid := networkArray(raw)
	if !valid {
		return nil, nil, Fail(400, "BAD_REQUEST", "Address pools must be an array")
	}
	if len(rows) > 128 {
		return nil, nil, Fail(400, "BAD_REQUEST", "Too many address pools")
	}
	pools, routes := []Object{}, []Object{}
	for _, r := range rows {
		row := Obj(r)
		start, e1 := netip.ParseAddr(strings.TrimSpace(Str(row["ipRangeStart"])))
		end, e2 := netip.ParseAddr(strings.TrimSpace(Str(row["ipRangeEnd"])))
		if e1 != nil || e2 != nil || start.Zone() != "" || end.Zone() != "" || start.Is4() != end.Is4() || start.Compare(end) > 0 {
			return nil, nil, Fail(400, "BAD_REQUEST", "Address pools must be ordered ranges in the same IP family")
		}
		pools = append(pools, Object{"ipRangeStart": start.String(), "ipRangeEnd": end.String()})
		bits := start.BitLen()
		for bits > 0 && !netip.PrefixFrom(start, bits).Masked().Contains(end) {
			bits--
		}
		routes = append(routes, Object{"target": netip.PrefixFrom(start, bits).Masked().String(), "via": nil})
	}
	return pools, routes, nil
}

func (a *App) networkMemberLimit(ctx context.Context, metadata Object) (*int, error) {
	orgID := Str(metadata["organizationId"])
	if orgID == "" {
		return nil, nil
	}
	org, err := a.Doc(ctx, "organization", orgID)
	if err != nil {
		return nil, err
	}
	raw, exists := org["maxMembersPerNetwork"]
	if !exists || raw == nil {
		return nil, nil
	}
	n := int(Num(raw))
	return &n, nil
}

func (a *App) inviteNetworkMember(ctx context.Context, actor *Actor, input Object) (any, error) {
	meta, err := a.networkAccess(ctx, actor, input, "USER", false)
	if err != nil {
		return nil, err
	}
	email := strings.TrimSpace(Str(input["email"]))
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email {
		return nil, Fail(400, "BAD_REQUEST", "Invalid email address")
	}
	if err := a.SendTemplate(ctx, email, "inviteUserTemplate", Object{"toEmail": email, "fromName": actor.Profile["name"], "nwid": input["nwid"]}); err != nil {
		return nil, err
	}
	a.Record(ctx, actor, "network.invite", Str(input["nwid"]), Str(meta["organizationId"]))
	return nil, nil
}

// The controller operation already succeeded when this is called. Notification
// failures are logged instead of misleading the caller into retrying the write.
func (a *App) notifyNetworkOperation(ctx context.Context, actor *Actor, network Object, event string, payload Object) {
	if actor == nil || Str(network["organizationId"]) == "" {
		return
	}
	data := Merge(Object{"organizationId": network["organizationId"], "networkId": network["nwid"], "networkName": network["name"], "actorName": actor.Profile["name"], "actorEmail": actor.Profile["email"]}, payload)
	if err := a.NotifyOrganization(ctx, event, data); err != nil {
		log.Printf("organization network notification %s: %v", event, err)
	}
}
