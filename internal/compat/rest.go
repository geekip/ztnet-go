// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"net/http"
	"strings"
	"time"
)

func restError(w http.ResponseWriter, err error) {
	e := Normalize(err)
	JSON(w, e.Status, Object{"error": e.Message, "message": e.Message, "code": e.Code})
}
func requireTokenScope(actor *Actor, scope string) error {
	if actor == nil {
		return Fail(401, "UNAUTHORIZED", "API key is required")
	}
	for _, s := range Strings(actor.Profile["apiAuthorizationType"]) {
		if s == scope {
			return nil
		}
	}
	return Fail(403, "FORBIDDEN", "This API token requires "+scope+" authorization")
}

// serveV1 implements the upstream public REST surface with bearer credentials.
// Cookies never authorize REST requests, and URL organization/network ownership
// is checked independently before any controller request is issued.
func (a *App) serveV1(w http.ResponseWriter, r *http.Request) {
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/")
	parts := strings.Split(path, "/")
	if path == "" || len(parts) > 7 {
		restError(w, Fail(404, "NOT_FOUND", "API endpoint not found"))
		return
	}
	if r.Method != "GET" && r.Method != "POST" && r.Method != "PATCH" && r.Method != "DELETE" {
		restError(w, Fail(405, "METHOD_NOT_SUPPORTED", "Method Not Allowed"))
		return
	}
	// GET network/member routes refresh persisted controller caches too.
	// Serialize them with mutations and backup restore.
	a.WriteMu.Lock()
	defer a.WriteMu.Unlock()
	ctx := r.Context()
	raw := strings.TrimSpace(r.Header.Get("X-Ztnet-Auth"))
	authorization := r.Header.Get("Authorization")
	if authorization != "" {
		if !strings.HasPrefix(authorization, "Bearer ") {
			restError(w, Fail(401, "UNAUTHORIZED", "Use Bearer authentication"))
			return
		}
		bearer := strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
		if raw != "" && !equalSecret(raw, bearer) {
			restError(w, Fail(400, "BAD_REQUEST", "Conflicting API credentials"))
			return
		}
		raw = bearer
	}
	bootstrap := false
	if path == "user" && r.Method == "POST" {
		var n int
		if e := a.SQL.QueryRowContext(ctx, "SELECT count(*) FROM users").Scan(&n); e != nil {
			restError(w, e)
			return
		}
		bootstrap = n == 0
	}
	var actor *Actor
	var e error
	if !bootstrap {
		actor, e = a.AuthenticateAPIToken(ctx, raw)
		if e != nil {
			restError(w, e)
			return
		}
		if e = a.accountLimit("rest:"+Str(actor.Profile["apiTokenId"]), 600, time.Minute); e != nil {
			w.Header().Set("Retry-After", "60")
			restError(w, e)
			return
		}
	}
	input := Object{}
	if r.Method == "POST" || r.Method == "PATCH" {
		input, e = ReadBody(w, r, 1<<20)
		if e != nil {
			restError(w, e)
			return
		}
	}
	var result any
	status := http.StatusOK
	switch parts[0] {
	case "user":
		if len(parts) != 1 {
			e = Fail(404, "NOT_FOUND", "API endpoint not found")
		} else if r.Method != "POST" {
			e = Fail(405, "METHOD_NOT_SUPPORTED", "Use POST")
		} else {
			result, e = a.restCreateUser(ctx, actor, input, bootstrap)
		}
	case "stats":
		if len(parts) != 1 || r.Method != "GET" {
			e = Fail(405, "METHOD_NOT_SUPPORTED", "Use GET")
		} else if e = requireTokenScope(actor, "PERSONAL"); e == nil {
			if actor.Role != "ADMIN" {
				e = Fail(403, "FORBIDDEN", "Administrator access is required")
			} else {
				result, e = a.restStats(ctx)
			}
		}
	case "network":
		if e = requireTokenScope(actor, "PERSONAL"); e == nil {
			result, status, e = a.restNetwork(ctx, actor, "", parts[1:], r.Method, input)
		}
	case "org":
		if e = requireTokenScope(actor, "ORGANIZATION"); e == nil {
			result, status, e = a.restOrganization(ctx, actor, parts[1:], r.Method, input)
		}
	default:
		e = Fail(404, "NOT_FOUND", "API endpoint not found")
	}
	if e != nil {
		restError(w, e)
		return
	}
	if status == http.StatusNoContent {
		w.WriteHeader(status)
		return
	}
	JSON(w, status, result)
}

func (a *App) restCreateUser(ctx context.Context, actor *Actor, in Object, bootstrap bool) (any, error) {
	for k := range in {
		switch k {
		case "email", "password", "name", "expiresAt", "generateApiToken":
		default:
			return nil, Fail(400, "BAD_REQUEST", "Unknown user field: "+k)
		}
	}
	if !bootstrap {
		if e := requireTokenScope(actor, "PERSONAL"); e != nil {
			return nil, e
		}
		if actor.Role != "ADMIN" {
			return nil, Fail(403, "FORBIDDEN", "Administrator access is required")
		}
	}
	email, e := accountEmail(in["email"])
	if e != nil {
		return nil, e
	}
	name, e := accountName(in["name"], 3)
	if e != nil {
		return nil, e
	}
	expiry, e := optionalDate(in["expiresAt"])
	if e != nil {
		return nil, e
	}
	if bootstrap && expiry != nil {
		return nil, Fail(400, "BAD_REQUEST", "Administrator accounts cannot expire")
	}
	if v, ok := in["generateApiToken"]; ok {
		if _, ok = v.(bool); !ok {
			return nil, Fail(400, "BAD_REQUEST", "generateApiToken must be boolean")
		}
	}
	role := "USER"
	if bootstrap {
		role = "ADMIN"
	}
	extra := Object{"expiresAt": expiry}
	if !bootstrap {
		group, e := a.defaultGroup(ctx)
		if e != nil {
			return nil, e
		}
		if len(group) > 0 {
			extra["userGroupId"] = Num(group["id"])
			if expiry == nil {
				extra["expiresAt"] = group["expiresAt"]
			}
		}
	}
	p, e := a.createAccount(ctx, email, Str(in["password"]), name, role, extra)
	if e != nil {
		return nil, e
	}
	result := Object{"user": p}
	if Bool(in["generateApiToken"]) {
		id, _ := accountID(p["id"])
		created, e := a.UserActor(ctx, id)
		if e != nil {
			return nil, e
		}
		token, e := a.Call(ctx, created, "auth.addApiToken", Object{"name": "Generated Token via API", "apiAuthorizationType": []any{"PERSONAL", "ORGANIZATION"}, "daysToExpire": "1"})
		if e != nil {
			return nil, e
		}
		result["apiToken"] = Obj(token)["token"]
	}
	return result, nil
}

func (a *App) restOrganization(ctx context.Context, actor *Actor, parts []string, method string, input Object) (any, int, error) {
	if len(parts) == 0 {
		if method != "GET" {
			return nil, 405, Fail(405, "METHOD_NOT_SUPPORTED", "Use GET")
		}
		orgs, e := a.userOrganizations(ctx, Str(actor.ID))
		return orgs, 200, e
	}
	orgID := parts[0]
	role := "READ_ONLY"
	if method != "GET" {
		role = "USER"
	}
	org, e := a.RequireOrg(ctx, actor, orgID, role)
	if e != nil {
		return nil, 0, e
	}
	if len(parts) == 1 {
		if method != "GET" {
			return nil, 0, Fail(405, "METHOD_NOT_SUPPORTED", "Use GET")
		}
		docs, e := a.Docs(ctx, "network")
		if e != nil {
			return nil, 0, e
		}
		networks := []Object{}
		for _, n := range docs {
			if Str(n["organizationId"]) == orgID {
				networks = append(networks, Object{"nwid": n["nwid"], "name": n["name"]})
			}
		}
		return Object{"id": orgID, "name": org["orgName"], "createdAt": org["createdAt"], "ownerId": org["ownerId"], "networks": networks}, 200, nil
	}
	switch parts[1] {
	case "network":
		return a.restNetwork(ctx, actor, orgID, parts[2:], method, input)
	case "user":
		if len(parts) != 2 {
			return nil, 0, Fail(404, "NOT_FOUND", "API endpoint not found")
		}
		if method != "GET" {
			return nil, 0, Fail(405, "METHOD_NOT_SUPPORTED", "Use GET")
		}
		users, e := a.organizationUsers(ctx, orgID)
		if e != nil {
			return nil, 0, e
		}
		out := []Object{}
		for _, u := range users {
			out = append(out, Object{"orgId": orgID, "userId": u["id"], "name": u["name"], "email": u["email"], "role": u["role"]})
		}
		return out, 200, nil
	default:
		return nil, 0, Fail(404, "NOT_FOUND", "API endpoint not found")
	}
}

func (a *App) restNetwork(ctx context.Context, actor *Actor, orgID string, parts []string, method string, input Object) (any, int, error) {
	if len(parts) == 0 {
		switch method {
		case "GET":
			docs, e := a.Docs(ctx, "network")
			if e != nil {
				return nil, 0, e
			}
			out := []Object{}
			for _, n := range docs {
				match := orgID != "" && Str(n["organizationId"]) == orgID || orgID == "" && Str(n["organizationId"]) == "" && Str(n["authorId"]) == Str(actor.ID)
				if !match {
					continue
				}
				if _, e = a.RequireNetwork(ctx, actor, Str(n["nwid"]), "READ_ONLY"); e != nil {
					return nil, 0, e
				}
				d, e := a.restNetworkSummary(ctx, actor, Str(n["nwid"]))
				if e != nil {
					return nil, 0, e
				}
				out = append(out, d)
			}
			return out, 200, nil
		case "POST":
			for k := range input {
				if k != "name" {
					return nil, 0, Fail(400, "BAD_REQUEST", "Unknown network creation field: "+k)
				}
			}
			if orgID != "" {
				result, e := a.Call(ctx, actor, "org.createOrgNetwork", Object{"organizationId": orgID, "networkName": input["name"], "orgName": "Created by Rest API"})
				return result, 200, e
			}
			result, e := a.Call(ctx, actor, "network.createNetwork", Object{"name": input["name"], "central": false})
			return result, 200, e
		default:
			return nil, 0, Fail(405, "METHOD_NOT_SUPPORTED", "Use GET or POST")
		}
	}
	nwid := parts[0]
	if e := networkID(nwid); e != nil {
		return nil, 0, e
	}
	meta, e := a.Doc(ctx, "network", nwid)
	if e != nil {
		return nil, 0, e
	}
	if len(meta) == 0 || orgID != "" && Str(meta["organizationId"]) != orgID || orgID == "" && (Str(meta["organizationId"]) != "" || Str(meta["authorId"]) != Str(actor.ID)) {
		return nil, 0, Fail(404, "NOT_FOUND", "Network not found or access denied")
	}
	role := "READ_ONLY"
	if method != "GET" {
		role = "USER"
	}
	if _, e = a.RequireNetwork(ctx, actor, nwid, role); e != nil {
		return nil, 0, e
	}
	if len(parts) == 1 {
		switch method {
		case "GET":
			result, e := a.restNetworkSummary(ctx, actor, nwid)
			return result, 200, e
		case "POST", "PATCH":
			if orgID == "" {
				return nil, 0, Fail(405, "METHOD_NOT_SUPPORTED", "Use GET for a personal network")
			}
			result, e := a.RESTUpdateNetwork(ctx, actor, nwid, input)
			return result, 200, e
		case "DELETE":
			if orgID == "" {
				return nil, 0, Fail(405, "METHOD_NOT_SUPPORTED", "Use GET for a personal network")
			}
			_, e := a.Call(ctx, actor, "network.deleteNetwork", Object{"nwid": nwid, "organizationId": orgID, "central": false})
			return nil, 204, e
		}
	}
	if len(parts) >= 2 && parts[1] == "member" {
		if len(parts) == 2 {
			if method != "GET" {
				return nil, 0, Fail(405, "METHOD_NOT_SUPPORTED", "Use GET")
			}
			result, e := a.networkMembers(ctx, actor, nwid, false)
			if e != nil {
				return nil, 0, e
			}
			present := []Object{}
			for _, member := range result {
				if Bool(member["present"]) {
					present = append(present, member)
				}
			}
			return present, 200, nil
		}
		if len(parts) != 3 {
			return nil, 0, Fail(404, "NOT_FOUND", "API endpoint not found")
		}
		nodeid := parts[2]
		if e := memberID(nodeid); e != nil {
			return nil, 0, e
		}
		args := Object{"nwid": nwid, "id": nodeid, "organizationId": orgID, "central": false}
		switch method {
		case "GET":
			result, e := a.Call(ctx, actor, "networkMember.getMemberById", args)
			return result, 200, e
		case "POST", "PATCH":
			if orgID == "" {
				for k := range input {
					switch k {
					case "name", "description", "authorized", "deleted":
					default:
						return nil, 0, Fail(400, "BAD_REQUEST", "Invalid personal member field: "+k)
					}
				}
			}
			result, e := a.RESTUpdateMember(ctx, actor, nwid, nodeid, input)
			return result, 200, e
		case "DELETE":
			result, e := a.Call(ctx, actor, "networkMember.stash", args)
			return result, 200, e
		}
	}
	return nil, 0, Fail(404, "NOT_FOUND", "API endpoint not found")
}

func (a *App) restNetworkSummary(ctx context.Context, actor *Actor, nwid string) (Object, error) {
	v, e := a.Call(ctx, actor, "network.getNetworkById", Object{"nwid": nwid, "central": false})
	if e != nil {
		return nil, e
	}
	result := Copy(Obj(Obj(v)["network"]))
	result["memberCount"] = Obj(v)["memberCount"]
	return result, nil
}
func (a *App) restStats(ctx context.Context) (Object, error) {
	var users int
	if e := a.SQL.QueryRowContext(ctx, "SELECT count(*) FROM users").Scan(&users); e != nil {
		return nil, e
	}
	count := func(kind string) (int, error) {
		var n int
		e := a.SQL.QueryRowContext(ctx, "SELECT count(*) FROM compat_documents WHERE kind=?", kind).Scan(&n)
		return n, e
	}
	networks, e := count("network")
	if e != nil {
		return nil, e
	}
	members, e := count("member")
	if e != nil {
		return nil, e
	}
	invites, e := count("invitation")
	if e != nil {
		return nil, e
	}
	hooks, e := count("webhook")
	if e != nil {
		return nil, e
	}
	profiles, e := a.Docs(ctx, "user")
	if e != nil {
		return nil, e
	}
	recent := 0
	for _, p := range profiles {
		t, e := time.Parse(time.RFC3339Nano, Str(p["lastLogin"]))
		if e == nil && time.Since(t) < 24*time.Hour {
			recent++
		}
	}
	settings, e := a.Settings(ctx)
	if e != nil {
		return nil, e
	}
	return Object{"users": users, "networks": networks, "networkMembers": members, "appVersion": a.Config.Version, "loginsLast24h": recent, "pendingUserInvitations": invites, "activeWebhooks": hooks, "ztnetUptime": time.Since(a.Started).Seconds(), "registrationEnabled": Bool(settings["enableRegistration"]), "hasPrivatRoot": Bool(settings["customPlanetUsed"])}, nil
}
