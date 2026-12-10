// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
)

// RESTUpdateNetwork validates the complete REST patch before sending one
// controller mutation. A late invalid field must never partially change a VPN.
func (a *App) RESTUpdateNetwork(ctx context.Context, actor *Actor, nwid string, body Object) (Object, error) {
	meta, err := a.RequireNetwork(ctx, actor, nwid, "USER")
	if err != nil {
		return nil, err
	}
	corePatch, metaPatch := Object{}, Object{}
	configChange := false
	for key, value := range body {
		switch key {
		case "name":
			v, ok := value.(string)
			if !ok || strings.TrimSpace(v) == "" || len(v) > 256 {
				return nil, Fail(400, "BAD_REQUEST", "Invalid network name")
			}
			corePatch[key] = v
			metaPatch[key] = v
		case "description":
			v, ok := value.(string)
			if !ok || len(v) > 16384 {
				return nil, Fail(400, "BAD_REQUEST", "Invalid network description")
			}
			metaPatch[key] = v
		case "flowRule":
			v, ok := value.(string)
			if !ok {
				return nil, Fail(400, "BAD_REQUEST", "Flow rules must be text")
			}
			compiled, e := compileFlowRules(ctx, v)
			if e != nil {
				return nil, e
			}
			corePatch = Merge(corePatch, compiled, Object{"rulesSource": "#"})
			metaPatch = Merge(metaPatch, Object{"flowRule": v, "capabilitiesByName": compiled["capabilitiesByName"], "tagsByName": compiled["tagsByName"]})
			configChange = true
		case "mtu":
			if v, ok := value.(string); ok {
				value = json.Number(v)
			}
			n, ok := networkInteger(value, 1280, 10000)
			if !ok {
				return nil, Fail(400, "BAD_REQUEST", "MTU must be an integer between 1280 and 10000")
			}
			corePatch[key] = int(n)
		case "private":
			v, ok := value.(bool)
			if !ok {
				return nil, Fail(400, "BAD_REQUEST", "Private setting must be boolean")
			}
			if !v {
				limit, e := a.networkMemberLimit(ctx, meta)
				if e != nil {
					return nil, e
				}
				if limit != nil {
					return nil, Fail(403, "FORBIDDEN", "An organization with a member cap cannot have public networks")
				}
			}
			corePatch[key] = v
		case "dns":
			dns, ok := value.(map[string]any)
			if !ok {
				return nil, Fail(400, "BAD_REQUEST", "DNS must be an object")
			}
			domain, ok := dns["domain"].(string)
			if !ok || len(domain) > 253 || strings.ContainsAny(domain, " /\\\r\n\t") {
				return nil, Fail(400, "BAD_REQUEST", "Invalid DNS domain")
			}
			servers, ok := networkArray(dns["servers"])
			if !ok {
				return nil, Fail(400, "BAD_REQUEST", "DNS servers must be an array")
			}
			addresses := []string{}
			for _, s := range servers {
				ip, e := netip.ParseAddr(Str(s))
				if e != nil || ip.Zone() != "" {
					return nil, Fail(400, "BAD_REQUEST", "Invalid DNS server")
				}
				addresses = append(addresses, ip.String())
			}
			corePatch[key] = Object{"domain": domain, "servers": addresses}
			configChange = true
		case "ipAssignmentPools":
			pools, _, e := validatedPools(value)
			if e != nil {
				return nil, e
			}
			corePatch[key] = pools
			configChange = true
		case "routes":
			routes, e := validatedRoutes(value)
			if e != nil {
				return nil, e
			}
			corePatch[key] = routes
			metaPatch[key] = routes
			configChange = true
		case "v4AssignMode", "v6AssignMode":
			mode, ok := value.(map[string]any)
			if !ok || len(mode) == 0 {
				return nil, Fail(400, "BAD_REQUEST", "IP assignment mode must be an object")
			}
			clean := Object{}
			for flag, value := range mode {
				if flag != "zt" && (key == "v4AssignMode" || flag != "6plane" && flag != "rfc4193") {
					return nil, Fail(400, "BAD_REQUEST", "Invalid IP assignment flag")
				}
				if _, ok := value.(bool); !ok {
					return nil, Fail(400, "BAD_REQUEST", "IP assignment flags must be boolean")
				}
				clean[flag] = value
			}
			corePatch[key] = clean
			configChange = true
		default:
			return nil, Fail(400, "BAD_REQUEST", "Unsupported network field: "+key)
		}
	}
	if len(corePatch)+len(metaPatch) == 0 {
		return nil, Fail(400, "BAD_REQUEST", "No network changes supplied")
	}
	if configChange {
		if _, err := a.networkAccess(ctx, actor, Object{"nwid": nwid}, "USER", true); err != nil {
			return nil, err
		}
	}
	core, err := a.Controller.Network(ctx, nwid)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{"v4AssignMode", "v6AssignMode"} {
		if v, ok := corePatch[key]; ok {
			corePatch[key] = Merge(Obj(core[key]), Obj(v))
		}
	}
	if len(corePatch) > 0 {
		core, err = a.Controller.UpdateNetwork(ctx, nwid, corePatch)
		if err != nil {
			return nil, err
		}
	}
	metaPatch["updatedAt"] = Now()
	if err = a.PatchDoc(ctx, "network", nwid, metaPatch); err != nil {
		return nil, Fail(500, "INTERNAL_SERVER_ERROR", "Controller update succeeded, but network metadata could not be saved")
	}
	a.networkChanged(ctx, actor, meta, nwid, body)
	return a.networkSummary(ctx, actor, Merge(meta, metaPatch), core, false)
}

func (a *App) RESTUpdateMember(ctx context.Context, actor *Actor, nwid, nodeid string, body Object) (Object, error) {
	network, err := a.RequireNetwork(ctx, actor, nwid, "USER")
	if err != nil {
		return nil, err
	}
	if err = memberID(nodeid); err != nil {
		return nil, err
	}
	params := Copy(body)
	restore := false
	if value, ok := params["deleted"]; ok {
		flag, valid := value.(bool)
		if !valid || flag {
			return nil, Fail(400, "BAD_REQUEST", "Only deleted:false is allowed; use the stash endpoint to hide a member")
		}
		restore = true
		delete(params, "deleted")
	}
	corePatch, metaPatch := Object{}, Object{}
	if len(params) > 0 {
		corePatch, metaPatch, err = validateMemberPatch(params)
		if err != nil {
			return nil, err
		}
	} else if !restore {
		return nil, Fail(400, "BAD_REQUEST", "No member changes supplied")
	}
	metadata, err := a.Doc(ctx, "member", nwid+":"+nodeid)
	if err != nil {
		return nil, err
	}
	if (Bool(metadata["deleted"]) || Bool(metadata["permanentlyDeleted"])) && !restore {
		return nil, Fail(409, "CONFLICT", "This member is stashed or permanently deleted; include deleted:false to restore it")
	}
	core, err := a.Controller.Member(ctx, nwid, nodeid)
	if err != nil {
		return nil, err
	}
	authorizing := Bool(corePatch["authorized"])
	if _, ok := corePatch["authorized"]; !ok && restore {
		authorizing = Bool(core["authorized"])
	}
	if authorizing {
		if err = a.checkMemberCap(ctx, actor, network, nwid, nodeid, restore); err != nil {
			return nil, err
		}
	}
	if len(corePatch) > 0 {
		core, err = a.Controller.UpdateMember(ctx, nwid, nodeid, corePatch)
		if err != nil {
			return nil, err
		}
	}
	if len(metadata) == 0 {
		metadata, err = a.ensureMemberMetadata(ctx, nwid, nodeid)
		if err != nil {
			return nil, err
		}
	}
	if restore {
		metaPatch = Merge(metaPatch, Object{"deleted": false, "permanentlyDeleted": false, "statusLogSince": Now()})
	}
	if err = a.SaveDoc(ctx, "member", nwid+":"+nodeid, Merge(metadata, metaPatch)); err != nil {
		return nil, Fail(500, "INTERNAL_SERVER_ERROR", "Controller update succeeded, but member metadata could not be saved")
	}
	if name, ok := metaPatch["name"]; ok {
		if err = a.renameMemberGlobally(ctx, actor, network, nwid, nodeid, Str(name)); err != nil {
			return nil, err
		}
	}
	a.memberChanged(ctx, actor, network, nwid, nodeid, "member.update", body)
	peers, err := a.networkPeers(ctx)
	if err != nil {
		return nil, err
	}
	return a.decorateMember(ctx, nwid, core, peers[nodeid])
}
