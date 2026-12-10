// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

func (a *App) RegisterOrganizations() {
	a.Register("organization.createOrg", true, "admin", a.createOrganization)
	a.Register("organization.deleteOrg", true, "admin", a.deleteOrganization)
	a.Register("organization.updateMeta", true, "authenticated", a.updateOrganizationMeta)
	a.Register("organization.getOrgIdbyUserid", false, "authenticated", func(ctx context.Context, actor *Actor, _ Object) (any, error) {
		orgs, e := a.userOrganizations(ctx, Str(actor.ID))
		if e != nil {
			return nil, e
		}
		out := []Object{}
		for _, o := range orgs {
			out = append(out, Object{"id": o["id"], "orgName": o["orgName"]})
		}
		return out, nil
	})
	a.Register("organization.getAllOrg", false, "admin", func(ctx context.Context, actor *Actor, _ Object) (any, error) {
		orgs, e := a.Docs(ctx, "organization")
		if e != nil {
			return nil, e
		}
		out := []Object{}
		for _, org := range orgs {
			if Str(org["ownerId"]) == Str(actor.ID) {
				d, e := a.organizationDetails(ctx, actor, org)
				if e != nil {
					return nil, e
				}
				out = append(out, d)
			}
		}
		sort.Slice(out, func(i, j int) bool { return Str(out[i]["createdAt"]) > Str(out[j]["createdAt"]) })
		return out, nil
	})
	a.Register("organization.getOrgById", false, "authenticated", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		org, e := a.RequireOrg(ctx, actor, Str(in["organizationId"]), "READ_ONLY")
		if e != nil {
			return nil, e
		}
		return a.organizationDetails(ctx, actor, org)
	})
	a.Register("organization.getOrgUserRoleById", false, "authenticated", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		orgID := Str(in["organizationId"])
		if _, e := a.RequireOrg(ctx, actor, orgID, "READ_ONLY"); e != nil {
			return nil, e
		}
		d, e := a.Doc(ctx, "membership", orgID+":"+Str(in["userId"]))
		if len(d) == 0 {
			return nil, e
		}
		return d, e
	})
	a.Register("organization.getOrgUsers", false, "authenticated", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		orgID := Str(in["organizationId"])
		if _, e := a.RequireOrg(ctx, actor, orgID, "READ_ONLY"); e != nil {
			return nil, e
		}
		return a.organizationUsers(ctx, orgID)
	})
	a.Register("organization.getPlatformUsers", false, "authenticated", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		if _, e := a.RequireOrg(ctx, actor, Str(in["organizationId"]), "ADMIN"); e != nil {
			return nil, e
		}
		ids, e := a.allAccountIDs(ctx)
		if e != nil {
			return nil, e
		}
		out := []Object{}
		for _, id := range ids {
			p, e := a.Profile(ctx, id)
			if e != nil {
				return nil, e
			}
			out = append(out, shortUser(p))
		}
		return out, nil
	})
	a.Register("organization.changeUserRole", true, "authenticated", a.changeOrganizationRole)
	a.Register("organization.addUser", true, "authenticated", a.addOrganizationUser)
	a.Register("organization.leave", true, "authenticated", a.leaveOrganization)
	a.Register("organization.createOrgNetwork", true, "authenticated", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		orgID := Str(in["organizationId"])
		if _, e := a.RequireOrg(ctx, actor, orgID, "USER"); e != nil {
			return nil, e
		}
		input := Copy(in)
		if name := Str(in["networkName"]); name != "" {
			input["name"] = name
		}
		return a.createLocalNetwork(ctx, actor, input)
	})
	a.Register("organization.transferNetworkOwnership", true, "authenticated", a.transferNetworkToOrganization)
	a.Register("organization.getLogs", false, "authenticated", a.organizationLogs)
	a.registerOrganizationChat()
	a.registerOrganizationSettings()
	aliases := map[string]Procedure{}
	for name, p := range a.Procedures {
		if strings.HasPrefix(name, "organization.") {
			aliases["org."+strings.TrimPrefix(name, "organization.")] = p
		}
	}
	for name, p := range aliases {
		a.Register(name, p.Mutation, p.Access, p.Handler)
	}
}

// RequireOrg checks persisted membership and policy. The caller cannot grant
// itself access by supplying an organization ID or a forged browser role.
func (a *App) RequireOrg(ctx context.Context, actor *Actor, orgID, minRole string) (Object, error) {
	if actor == nil {
		return nil, Fail(401, "UNAUTHORIZED", "Please sign in")
	}
	if orgID == "" || len(orgID) > 128 || RoleLevel(minRole) == 0 {
		return nil, Fail(400, "BAD_REQUEST", "Invalid organization or required role")
	}
	if Str(actor.Profile["apiTokenId"]) != "" {
		has := false
		for _, s := range Strings(actor.Profile["apiAuthorizationType"]) {
			if s == "ORGANIZATION" {
				has = true
			}
		}
		if !has {
			return nil, Fail(403, "FORBIDDEN", "This API token has no organization scope")
		}
	}
	org, e := a.Doc(ctx, "organization", orgID)
	if e != nil {
		return nil, e
	}
	if len(org) == 0 {
		return nil, Fail(404, "NOT_FOUND", "Organization not found")
	}
	if active, ok := org["isActive"].(bool); ok && !active && actor.Role != "ADMIN" {
		return nil, Fail(403, "FORBIDDEN", "Organization is disabled")
	}
	if actor.Role == "ADMIN" {
		return org, nil
	}
	m, e := a.Doc(ctx, "membership", orgID+":"+Str(actor.ID))
	if e != nil {
		return nil, e
	}
	if RoleLevel(Str(m["role"])) < RoleLevel(minRole) {
		return nil, Fail(403, "FORBIDDEN", "Insufficient organization permissions")
	}
	if Bool(org["require2FA"]) && !Bool(actor.Profile["twoFactorEnabled"]) {
		return nil, Fail(403, "FORBIDDEN", "Enable two-factor authentication to access this organization")
	}
	return org, nil
}

func (a *App) addMembership(ctx context.Context, orgID, userID, role string) error {
	if _, e := validRole(role); e != nil {
		return e
	}
	id, e := accountID(userID)
	if e != nil {
		return e
	}
	if _, e = a.Profile(ctx, id); e != nil {
		return e
	}
	org, e := a.Doc(ctx, "organization", orgID)
	if e != nil {
		return e
	}
	if len(org) == 0 {
		return Fail(404, "NOT_FOUND", "Organization not found")
	}
	old, e := a.Doc(ctx, "membership", orgID+":"+userID)
	if e != nil {
		return e
	}
	if len(old) > 0 {
		return Fail(409, "CONFLICT", "User is already a member of this organization")
	}
	return a.SaveDoc(ctx, "membership", orgID+":"+userID, Object{"organizationId": orgID, "userId": userID, "role": role})
}
func (a *App) userOrganizations(ctx context.Context, userID string) ([]Object, error) {
	members, e := a.Docs(ctx, "membership")
	if e != nil {
		return nil, e
	}
	out := []Object{}
	for _, m := range members {
		if Str(m["userId"]) != userID {
			continue
		}
		org, e := a.Doc(ctx, "organization", Str(m["organizationId"]))
		if e != nil {
			return nil, e
		}
		if len(org) > 0 {
			out = append(out, org)
		}
	}
	return out, nil
}
func (a *App) organizationUsers(ctx context.Context, orgID string) ([]Object, error) {
	members, e := a.Docs(ctx, "membership")
	if e != nil {
		return nil, e
	}
	out := []Object{}
	for _, m := range members {
		if Str(m["organizationId"]) != orgID {
			continue
		}
		id, e := accountID(m["userId"])
		if e != nil {
			return nil, e
		}
		p, e := a.Profile(ctx, id)
		if e != nil {
			if missingAccount(e) {
				continue
			}
			return nil, e
		}
		out = append(out, Merge(shortUser(p), Object{"role": m["role"]}))
	}
	sort.Slice(out, func(i, j int) bool { return Str(out[i]["id"]) < Str(out[j]["id"]) })
	return out, nil
}

func (a *App) createOrganization(ctx context.Context, actor *Actor, in Object) (any, error) {
	name, e := accountName(in["orgName"], 1)
	if e != nil {
		return nil, e
	}
	description := Str(in["orgDescription"])
	if len(description) > 10000 {
		return nil, Fail(400, "BAD_REQUEST", "Organization description is too long")
	}
	id := ID()
	org := Object{"id": id, "ownerId": Str(actor.ID), "orgName": name, "description": description, "createdAt": Now(), "isActive": true, "require2FA": false, "maxNetworks": nil, "maxMembersPerNetwork": nil}
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = a.saveAccountDocTx(ctx, tx, "organization", id, org); e != nil {
		return nil, e
	}
	if e = a.saveAccountDocTx(ctx, tx, "membership", id+":"+Str(actor.ID), Object{"organizationId": id, "userId": Str(actor.ID), "role": "ADMIN"}); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "organization.createOrg", id, id)
	return a.accountProfile(ctx, actor.ID)
}

func (a *App) deleteOrganization(ctx context.Context, actor *Actor, in Object) (any, error) {
	id := Str(in["organizationId"])
	org, e := a.RequireOrg(ctx, actor, id, "ADMIN")
	if e != nil {
		return nil, e
	}
	if Str(org["ownerId"]) != Str(actor.ID) {
		return nil, Fail(403, "FORBIDDEN", "Only the organization owner can delete it")
	}
	networks, e := a.Docs(ctx, "network")
	if e != nil {
		return nil, e
	}
	for _, nw := range networks {
		if Str(nw["organizationId"]) == id {
			if _, e = a.Call(ctx, actor, "network.deleteNetwork", Object{"nwid": nw["nwid"], "organizationId": id, "central": false}); e != nil {
				return nil, e
			}
		}
	}
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "DELETE FROM compat_documents WHERE (kind IN ('organization','organization_settings') AND id=?) OR (kind IN ('membership','invitation','message','message_read','webhook') AND json_extract(data,'$.organizationId')=?)", id, id); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "organization.deleteOrg", id, id)
	return Object{"count": 1}, nil
}

func (a *App) updateOrganizationMeta(ctx context.Context, actor *Actor, in Object) (any, error) {
	id := Str(in["organizationId"])
	org, e := a.RequireOrg(ctx, actor, id, "ADMIN")
	if e != nil {
		return nil, e
	}
	if v, ok := in["orgName"]; ok {
		org["orgName"], e = accountName(v, 3)
		if e != nil {
			return nil, e
		}
	}
	if v, ok := in["orgDescription"]; ok {
		if len(Str(v)) > 10000 {
			return nil, Fail(400, "BAD_REQUEST", "Description is too long")
		}
		org["description"] = Str(v)
	}
	if e = a.SaveDoc(ctx, "organization", id, org); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "organization.updateMeta", id, id)
	return org, nil
}

func memberCounts(authorized, total int) Object {
	return Object{"authorized": authorized, "total": total, "display": fmt.Sprintf("%d (%d)", authorized, total)}
}
func (a *App) organizationDetails(ctx context.Context, actor *Actor, org Object) (Object, error) {
	id := Str(org["id"])
	result := Copy(org)
	users, e := a.organizationUsers(ctx, id)
	if e != nil {
		return nil, e
	}
	result["users"] = users
	roles := []Object{}
	for _, u := range users {
		roles = append(roles, Object{"userId": u["id"], "organizationId": id, "role": u["role"]})
	}
	result["userRoles"] = roles
	nets, e := a.Docs(ctx, "network")
	if e != nil {
		return nil, e
	}
	members, e := a.Docs(ctx, "member")
	if e != nil {
		return nil, e
	}
	out := []Object{}
	total, authorized := 0, 0
	for _, nw := range nets {
		if Str(nw["organizationId"]) != id {
			continue
		}
		d := Copy(nw)
		all := []Object{}
		t, auth := 0, 0
		for _, m := range members {
			if Str(m["nwid"]) != Str(nw["nwid"]) {
				continue
			}
			m = Copy(m)
			if Str(m["memberId"]) != "" {
				m["id"] = m["memberId"]
			}
			all = append(all, m)
			if Bool(m["deleted"]) || Bool(m["permanentlyDeleted"]) {
				continue
			}
			t++
			if Bool(m["authorized"]) {
				auth++
			}
		}
		d["networkMembers"] = all
		d["memberCounts"] = memberCounts(auth, t)
		total += t
		authorized += auth
		out = append(out, d)
	}
	result["networks"] = out
	result["memberCounts"] = memberCounts(authorized, total)
	result["webhooks"] = []Object{}
	result["invitations"] = []Object{}
	if _, e = a.RequireOrg(ctx, actor, id, "ADMIN"); e == nil {
		hooks, e := a.Docs(ctx, "webhook")
		if e != nil {
			return nil, e
		}
		mine := []Object{}
		for _, h := range hooks {
			if Str(h["organizationId"]) == id {
				h = Copy(h)
				delete(h, "secret")
				mine = append(mine, h)
			}
		}
		result["webhooks"] = mine
		result["invitations"], e = a.organizationInvites(ctx, id)
		if e != nil {
			return nil, e
		}
	}
	return result, nil
}

func (a *App) changeOrganizationRole(ctx context.Context, actor *Actor, in Object) (any, error) {
	orgID, userID := Str(in["organizationId"]), Str(in["userId"])
	org, e := a.RequireOrg(ctx, actor, orgID, "ADMIN")
	if e != nil {
		return nil, e
	}
	if userID == Str(actor.ID) {
		return nil, Fail(400, "BAD_REQUEST", "You cannot change your own role")
	}
	role, e := validRole(in["role"])
	if e != nil {
		return nil, e
	}
	if userID == Str(org["ownerId"]) && role != "ADMIN" {
		return nil, Fail(400, "BAD_REQUEST", "The organization owner must remain an administrator")
	}
	m, e := a.Doc(ctx, "membership", orgID+":"+userID)
	if e != nil {
		return nil, e
	}
	if len(m) == 0 {
		return nil, Fail(404, "NOT_FOUND", "Organization member not found")
	}
	old := m["role"]
	m["role"] = role
	if e = a.SaveDoc(ctx, "membership", orgID+":"+userID, m); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "organization.changeUserRole", userID, orgID)
	a.Emit(ctx, "PERMISSION_CHANGED", Object{"organizationId": orgID, "userId": Str(actor.ID), "targetUserId": userID, "oldRole": old, "newRole": role})
	a.notifyOrganizationChange(ctx, actor, "PERMISSION_CHANGED", orgID, userID, Object{"oldRole": old, "newRole": role})
	return m, nil
}

func (a *App) addOrganizationUser(ctx context.Context, actor *Actor, in Object) (any, error) {
	orgID := Str(in["organizationId"])
	org, e := a.RequireOrg(ctx, actor, orgID, "ADMIN")
	if e != nil {
		return nil, e
	}
	userID := Str(in["userId"])
	role, e := validRole(in["organizationRole"])
	if e != nil {
		return nil, e
	}
	if e = a.addMembership(ctx, orgID, userID, role); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "organization.addUser", userID, orgID)
	a.Emit(ctx, "USER_ADDED", Object{"organizationId": orgID, "userId": Str(actor.ID), "targetUserId": userID, "newRole": role})
	a.notifyOrganizationChange(ctx, actor, "USER_ADDED", orgID, userID, Object{"newRole": role})
	return a.organizationDetails(ctx, actor, org)
}
func (a *App) leaveOrganization(ctx context.Context, actor *Actor, in Object) (any, error) {
	orgID, userID := Str(in["organizationId"]), Str(in["userId"])
	minRole := "ADMIN"
	if userID == Str(actor.ID) {
		minRole = "READ_ONLY"
	}
	org, e := a.RequireOrg(ctx, actor, orgID, minRole)
	if e != nil {
		return nil, e
	}
	if Str(org["ownerId"]) == userID {
		return nil, Fail(400, "BAD_REQUEST", "The organization owner cannot leave or be removed")
	}
	m, e := a.Doc(ctx, "membership", orgID+":"+userID)
	if e != nil {
		return nil, e
	}
	if len(m) == 0 {
		return nil, Fail(404, "NOT_FOUND", "Organization member not found")
	}
	if e = a.DeleteDoc(ctx, "membership", orgID+":"+userID); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "organization.leave", userID, orgID)
	removedEmail := ""
	if id, e := accountID(userID); e == nil {
		if p, e := a.Profile(ctx, id); e == nil {
			removedEmail = Str(p["email"])
		}
	}
	a.Emit(ctx, "ORG_MEMBER_REMOVED", Object{"hookType": "ORG_MEMBER_REMOVED", "organizationId": orgID, "userId": Str(actor.ID), "userEmail": actor.Profile["email"], "removedUserId": userID, "removedUserEmail": removedEmail})
	a.Emit(ctx, "USER_REMOVED", Object{"organizationId": orgID, "userId": Str(actor.ID), "targetUserId": userID})
	a.notifyOrganizationChange(ctx, actor, "USER_REMOVED", orgID, userID, Object{})
	return Object{"success": true}, nil
}

func (a *App) transferNetworkToOrganization(ctx context.Context, actor *Actor, in Object) (any, error) {
	orgID, nwid := Str(in["organizationId"]), Str(in["nwid"])
	org, e := a.RequireOrg(ctx, actor, orgID, "USER")
	if e != nil {
		return nil, e
	}
	nw, e := a.Doc(ctx, "network", nwid)
	if e != nil {
		return nil, e
	}
	if len(nw) == 0 || Str(nw["authorId"]) != Str(actor.ID) || Str(nw["organizationId"]) != "" {
		return nil, Fail(404, "NOT_FOUND", "Personal network not found")
	}
	nets, e := a.Docs(ctx, "network")
	if e != nil {
		return nil, e
	}
	count := 0
	for _, n := range nets {
		if Str(n["organizationId"]) == orgID {
			count++
		}
	}
	if cap := org["maxNetworks"]; cap != nil && float64(count) >= Num(cap) {
		return nil, Fail(403, "FORBIDDEN", "Organization network quota reached")
	}
	if cap := org["maxMembersPerNetwork"]; cap != nil {
		core, e := a.Controller.Network(ctx, nwid)
		if e != nil {
			return nil, e
		}
		if private, ok := core["private"].(bool); ok && !private {
			return nil, Fail(403, "FORBIDDEN", "A public network cannot be transferred into a member-capped organization")
		}
		members, e := a.Controller.Members(ctx, nwid)
		if e != nil {
			return nil, e
		}
		authorized := 0
		for _, m := range members {
			if Bool(m["authorized"]) {
				authorized++
			}
		}
		if float64(authorized) > Num(cap) {
			return nil, Fail(403, "FORBIDDEN", "Network exceeds the organization's member quota")
		}
	}
	nw["organizationId"] = orgID
	nw["authorId"] = nil
	if e = a.SaveDoc(ctx, "network", nwid, nw); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "organization.transferNetworkOwnership", nwid, orgID)
	return Object{"success": true}, nil
}

func (a *App) organizationLogs(ctx context.Context, actor *Actor, in Object) (any, error) {
	orgID := Str(in["organizationId"])
	if _, e := a.RequireOrg(ctx, actor, orgID, "READ_ONLY"); e != nil {
		return nil, e
	}
	rows, e := a.SQL.QueryContext(ctx, "SELECT id,actor,action,target,created_at FROM audit_events WHERE details=? ORDER BY id DESC LIMIT 100", orgID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Object{}
	for rows.Next() {
		var id int64
		var who, action, target, created string
		if e = rows.Scan(&id, &who, &action, &target, &created); e != nil {
			return nil, e
		}
		out = append(out, Object{"id": id, "action": strings.TrimSpace(action + " " + target), "createdAt": created, "organizationId": orgID, "performedBy": Object{"name": who}})
	}
	return out, rows.Err()
}
