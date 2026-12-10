// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/geekip/ztnet-go/internal/store"
	"math"
	"strconv"
	"strings"
	"time"
)

func (a *App) registerAccountAdmin() {
	a.Register("admin.createUser", true, "admin", a.adminCreateUser)
	a.Register("admin.updateUser", true, "admin", a.adminUpdateUser)
	a.Register("admin.deleteUser", true, "admin", a.adminDeleteUser)
	a.Register("admin.changeRole", true, "admin", a.adminChangeRole)
	a.Register("admin.getUser", false, "admin", func(ctx context.Context, _ *Actor, in Object) (any, error) {
		id, e := accountID(in["userId"])
		if e != nil {
			return nil, e
		}
		return a.accountProfile(ctx, id)
	})
	a.Register("admin.getUsers", false, "admin", func(ctx context.Context, _ *Actor, in Object) (any, error) {
		ids, e := a.allAccountIDs(ctx)
		if e != nil {
			return nil, e
		}
		out := []Object{}
		for _, id := range ids {
			p, e := a.accountProfile(ctx, id)
			if e != nil {
				return nil, e
			}
			if !Bool(in["isAdmin"]) || Str(p["role"]) == "ADMIN" {
				out = append(out, p)
			}
		}
		return out, nil
	})
	a.Register("admin.addUserGroup", true, "admin", a.saveUserGroup)
	a.Register("admin.getUserGroups", false, "admin", a.getUserGroups)
	a.Register("admin.deleteUserGroup", true, "admin", a.deleteUserGroup)
	a.Register("admin.assignUserGroup", true, "admin", a.assignUserGroup)
	a.Register("admin.getOrganizationQuotas", false, "admin", a.getOrganizationQuotas)
	a.Register("admin.updateOrganizationQuotas", true, "admin", a.updateOrganizationQuotas)
}

func (a *App) adminCreateUser(ctx context.Context, actor *Actor, in Object) (any, error) {
	email, e := accountEmail(in["email"])
	if e != nil {
		return nil, e
	}
	name, e := accountName(in["name"], 1)
	if e != nil {
		return nil, e
	}
	role := Str(in["role"])
	if role == "" {
		role = "READ_ONLY"
	}
	if _, e = validRole(role); e != nil {
		return nil, e
	}
	orgID := Str(in["organizationId"])
	orgRole := Str(in["organizationRole"])
	if orgRole == "" {
		orgRole = "USER"
	}
	if _, e = validRole(orgRole); e != nil {
		return nil, e
	}
	if orgID != "" {
		org, e := a.RequireOrg(ctx, actor, orgID, "ADMIN")
		if e != nil {
			return nil, e
		}
		if Str(org["ownerId"]) != Str(actor.ID) {
			return nil, Fail(403, "FORBIDDEN", "Only the organization owner can create accounts for it")
		}
	}
	extra := Object{"requestChangePassword": Bool(in["requestChangePassword"])}
	groupID := Str(in["userGroupId"])
	group := Object{}
	if groupID != "" {
		group, e = a.Doc(ctx, "user_group", groupID)
		if e != nil {
			return nil, e
		}
		if len(group) == 0 {
			return nil, Fail(400, "BAD_REQUEST", "User group not found")
		}
	} else {
		group, e = a.defaultGroup(ctx)
		if e != nil {
			return nil, e
		}
	}
	if len(group) > 0 && role != "ADMIN" {
		extra["userGroupId"] = Num(group["id"])
		extra["expiresAt"] = group["expiresAt"]
	}
	if days := Num(in["expiresAfterDays"]); days > 0 {
		if math.Trunc(days) != days || days > 36500 {
			return nil, Fail(400, "BAD_REQUEST", "Invalid account expiration")
		}
		if role != "ADMIN" {
			extra["expiresAt"] = time.Now().Add(time.Duration(days) * 24 * time.Hour).UTC().Format(time.RFC3339Nano)
		}
	}
	p, e := a.createAccountWith(ctx, email, Str(in["password"]), name, role, extra, func(tx *sql.Tx, u store.User) error {
		if orgID != "" {
			return a.saveAccountDocTx(ctx, tx, "membership", orgID+":"+Str(u.ID), Object{"organizationId": orgID, "userId": Str(u.ID), "role": orgRole})
		}
		return nil
	})
	if e != nil {
		return nil, e
	}

	a.Record(ctx, actor, "admin.createUser", Str(p["id"]), orgID)
	return p, nil
}

func (a *App) adminUpdateUser(ctx context.Context, actor *Actor, in Object) (any, error) {
	id, e := accountID(in["id"])
	if e != nil {
		return nil, e
	}
	if actor.ID == id {
		return nil, Fail(400, "BAD_REQUEST", "You cannot change your own status")
	}
	p, e := a.Profile(ctx, id)
	if e != nil {
		return nil, e
	}
	if Str(p["role"]) == "ADMIN" {
		return nil, Fail(400, "BAD_REQUEST", "Administrator accounts cannot be disabled or expire")
	}
	params := Obj(in["params"])
	active := Bool(p["isActive"])
	expires := p["expiresAt"]
	for k, v := range params {
		switch k {
		case "isActive":
			b, ok := v.(bool)
			if !ok {
				return nil, Fail(400, "BAD_REQUEST", "isActive must be boolean")
			}
			active = b
		case "expiresAt":
			expires, e = optionalDate(v)
			if e != nil {
				return nil, e
			}
		default:
			return nil, Fail(400, "BAD_REQUEST", "Unknown account status field")
		}
	}
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "UPDATE users SET active=?,expires_at=?,updated_at=? WHERE id=?", active, expires, Now(), id); e != nil {
		return nil, e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=?", id); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "admin.updateUser", Str(id), "")
	return a.accountProfile(ctx, id)
}

func (a *App) adminChangeRole(ctx context.Context, actor *Actor, in Object) (any, error) {
	id, e := accountID(in["id"])
	if e != nil {
		return nil, e
	}
	if id == actor.ID {
		return nil, Fail(400, "BAD_REQUEST", "You cannot change your own role")
	}
	role, e := validRole(in["role"])
	if e != nil {
		return nil, e
	}
	p, e := a.Profile(ctx, id)
	if e != nil {
		return nil, e
	}
	if Str(p["role"]) == "ADMIN" && role != "ADMIN" {
		var count int
		if e = a.SQL.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE role='ADMIN' AND active=1").Scan(&count); e != nil {
			return nil, e
		}
		if count <= 1 {
			return nil, Fail(400, "BAD_REQUEST", "The last active administrator cannot be demoted")
		}
	}
	doc, e := a.Doc(ctx, "user", Str(id))
	if e != nil {
		return nil, e
	}
	if role == "ADMIN" {
		doc["userGroupId"] = nil
		doc["expiresAt"] = nil
	}
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	q := "UPDATE users SET role=?,updated_at=? WHERE id=?"
	if role == "ADMIN" {
		q = "UPDATE users SET role=?,active=1,expires_at=NULL,updated_at=? WHERE id=?"
	}
	if _, e = tx.ExecContext(ctx, q, role, Now(), id); e != nil {
		return nil, e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=?", id); e != nil {
		return nil, e
	}
	if e = a.saveAccountDocTx(ctx, tx, "user", Str(id), doc); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "admin.changeRole", Str(id), "")
	return a.accountProfile(ctx, id)
}

func (a *App) saveAccountDocTx(ctx context.Context, tx *sql.Tx, kind, id string, doc Object) error {
	o, e := a.transformSecrets(doc, true)
	if e != nil {
		return e
	}
	if _, ok := o["id"]; !ok {
		o["id"] = id
	}
	raw, e := json.Marshal(o)
	if e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, "INSERT INTO compat_documents(kind,id,data,updated_at) VALUES(?,?,?,?) ON CONFLICT(kind,id) DO UPDATE SET data=excluded.data,updated_at=excluded.updated_at", kind, id, string(raw), Now())
	return e
}

func (a *App) adminDeleteUser(ctx context.Context, actor *Actor, in Object) (any, error) {
	id, e := accountID(in["id"])
	if e != nil {
		return nil, e
	}
	if id == actor.ID {
		return nil, Fail(400, "BAD_REQUEST", "You cannot delete your own account")
	}
	p, e := a.accountProfile(ctx, id)
	if e != nil {
		return nil, e
	}
	if Str(p["role"]) == "ADMIN" {
		return nil, Fail(400, "BAD_REQUEST", "Demote administrator accounts before deleting them")
	}
	orgs, e := a.Docs(ctx, "organization")
	if e != nil {
		return nil, e
	}
	for _, org := range orgs {
		if Str(org["ownerId"]) == Str(id) {
			return nil, Fail(400, "BAD_REQUEST", "This account owns an organization; transfer or delete it first")
		}
	}
	networks, e := a.Docs(ctx, "network")
	if e != nil {
		return nil, e
	}
	for _, nw := range networks {
		if Str(nw["authorId"]) == Str(id) && Str(nw["organizationId"]) == "" {
			cleanupActor := &Actor{ID: id, Username: actor.Username, Role: "ADMIN", Profile: p}
			if _, e = a.Call(ctx, cleanupActor, "network.deleteNetwork", Object{"nwid": nw["nwid"], "central": false}); e != nil {
				return nil, e
			}
		}
	}
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "DELETE FROM users WHERE id=?", id); e != nil {
		return nil, e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM compat_documents WHERE (kind IN ('user','mfa') AND id=?) OR (kind IN ('membership','device','api_token','recovery_token','oauth_identity') AND json_extract(data,'$.userId')=?)", Str(id), Str(id)); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "admin.deleteUser", Str(id), "")
	return p, nil
}

func (a *App) saveUserGroup(ctx context.Context, actor *Actor, in Object) (any, error) {
	name := strings.TrimSpace(Str(in["groupName"]))
	if name == "" || len(name) > 100 {
		return nil, Fail(400, "BAD_REQUEST", "Group name must contain 1 to 100 characters")
	}
	max, parseErr := strconv.ParseFloat(Str(in["maxNetworks"]), 64)
	if parseErr != nil || math.IsNaN(max) || math.IsInf(max, 0) || max < 0 || max > 1000000 || math.Trunc(max) != max || Str(in["maxNetworks"]) == "" {
		return nil, Fail(400, "BAD_REQUEST", "maxNetworks must be a non-negative integer")
	}
	isDefault, ok := in["isDefault"].(bool)
	if !ok {
		return nil, Fail(400, "BAD_REQUEST", "isDefault must be boolean")
	}
	expiry, e := optionalDate(in["expiresAt"])
	if e != nil {
		return nil, e
	}
	if expiry != nil {
		t, _ := time.Parse(time.RFC3339Nano, Str(expiry))
		t = time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 999000000, time.UTC)
		if t.Before(time.Now()) {
			return nil, Fail(400, "BAD_REQUEST", "Expiration cannot be in the past")
		}
		expiry = t.Format(time.RFC3339Nano)
	}
	groups, e := a.Docs(ctx, "user_group")
	if e != nil {
		return nil, e
	}
	id := Str(in["id"])
	if id == "" {
		id, e = a.nextDocumentNumber(ctx, "user_group")
		if e != nil {
			return nil, e
		}
	} else {
		if _, e = accountID(id); e != nil {
			return nil, e
		}
	}
	for _, g := range groups {
		if Str(g["id"]) != id && strings.EqualFold(Str(g["name"]), name) {
			return nil, Fail(409, "CONFLICT", "A user group with this name already exists")
		}
	}
	doc := Object{"id": id, "name": name, "description": nil, "maxNetworks": max, "accessLevel": "WRITE", "isDefault": isDefault, "expiresAt": expiry}
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if isDefault {
		for _, g := range groups {
			if Bool(g["isDefault"]) && Str(g["id"]) != id {
				g["isDefault"] = false
				if e = a.saveAccountDocTx(ctx, tx, "user_group", Str(g["id"]), g); e != nil {
					return nil, e
				}
			}
		}
	}
	if e = a.saveAccountDocTx(ctx, tx, "user_group", id, doc); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "admin.saveUserGroup", id, "")
	return numericDocument(doc), nil
}

func (a *App) getUserGroups(ctx context.Context, _ *Actor, _ Object) (any, error) {
	groups, e := a.Docs(ctx, "user_group")
	if e != nil {
		return nil, e
	}
	users, e := a.Docs(ctx, "user")
	if e != nil {
		return nil, e
	}
	out := []Object{}
	for _, g := range groups {
		d := numericDocument(g)
		count := 0
		for _, u := range users {
			if Str(u["userGroupId"]) == Str(g["id"]) {
				count++
			}
		}
		d["_count"] = Object{"users": count}
		out = append(out, d)
	}
	return out, nil
}

func (a *App) deleteUserGroup(ctx context.Context, actor *Actor, in Object) (any, error) {
	id := Str(in["id"])
	g, e := a.Doc(ctx, "user_group", id)
	if e != nil {
		return nil, e
	}
	if len(g) == 0 {
		return nil, Fail(404, "NOT_FOUND", "User group not found")
	}
	users, e := a.Docs(ctx, "user")
	if e != nil {
		return nil, e
	}
	affected := []Object{}
	for _, u := range users {
		if Str(u["userGroupId"]) == id {
			affected = append(affected, u)
		}
	}
	if len(affected) > 0 && !Bool(in["removeUsers"]) {
		return nil, Fail(400, "BAD_REQUEST", "Users are still assigned to this group")
	}
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	for _, u := range affected {
		u["userGroupId"] = nil
		u["expiresAt"] = nil
		if e = a.saveAccountDocTx(ctx, tx, "user", Str(u["id"]), u); e != nil {
			return nil, e
		}
		if _, e = tx.ExecContext(ctx, "UPDATE users SET expires_at=NULL WHERE id=?", u["id"]); e != nil {
			return nil, e
		}
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM compat_documents WHERE kind='user_group' AND id=?", id); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "admin.deleteUserGroup", id, "")
	return Object{"message": "User group successfully deleted."}, nil
}

func (a *App) assignUserGroup(ctx context.Context, actor *Actor, in Object) (any, error) {
	id, e := accountID(in["userid"])
	if e != nil {
		return nil, e
	}
	if id == actor.ID {
		return nil, Fail(400, "BAD_REQUEST", "You cannot change your own user group")
	}
	p, e := a.Profile(ctx, id)
	if e != nil {
		return nil, e
	}
	groupID := Str(in["userGroupId"])
	if groupID == "none" {
		groupID = ""
	}
	var group any
	var expiry any
	if groupID != "" {
		if Str(p["role"]) == "ADMIN" {
			return nil, Fail(400, "BAD_REQUEST", "Administrators cannot belong to user groups")
		}
		g, e := a.Doc(ctx, "user_group", groupID)
		if e != nil {
			return nil, e
		}
		if len(g) == 0 {
			return nil, Fail(404, "NOT_FOUND", "User group not found")
		}
		group = Num(g["id"])
		expiry = g["expiresAt"]
	}
	doc, e := a.Doc(ctx, "user", Str(id))
	if e != nil {
		return nil, e
	}
	doc["userGroupId"] = group
	doc["expiresAt"] = expiry
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = a.saveAccountDocTx(ctx, tx, "user", Str(id), doc); e != nil {
		return nil, e
	}
	if _, e = tx.ExecContext(ctx, "UPDATE users SET expires_at=? WHERE id=?", expiry, id); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "admin.assignUserGroup", Str(id), "")
	return a.accountProfile(ctx, id)
}

func quotaValue(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	n, parseErr := strconv.ParseFloat(Str(v), 64)
	if parseErr != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > 1000000 || math.Trunc(n) != n || Str(v) == "" {
		return nil, Fail(400, "BAD_REQUEST", "Quota must be a non-negative integer or null")
	}
	return n, nil
}
func (a *App) orgQuotaDetails(ctx context.Context, org Object) (Object, error) {
	networks, e := a.Docs(ctx, "network")
	if e != nil {
		return nil, e
	}
	public, unchecked := []Object{}, []Object{}
	count, largest, over := 0, 0, 0
	cap := org["maxMembersPerNetwork"]
	for _, nw := range networks {
		if Str(nw["organizationId"]) != Str(org["id"]) {
			continue
		}
		count++
		members, e := a.Controller.Members(ctx, Str(nw["nwid"]))
		if e != nil {
			unchecked = append(unchecked, Object{"nwid": nw["nwid"], "name": nw["name"]})
			continue
		}
		authorized := 0
		for _, m := range members {
			if Bool(m["authorized"]) {
				authorized++
			}
		}
		if authorized > largest {
			largest = authorized
		}
		if cap != nil && float64(authorized) > Num(cap) {
			over++
		}
		if cap != nil {
			core, e := a.Controller.Network(ctx, Str(nw["nwid"]))
			if e != nil {
				unchecked = append(unchecked, Object{"nwid": nw["nwid"], "name": nw["name"]})
			} else if private, ok := core["private"].(bool); ok && !private {
				public = append(public, Object{"nwid": nw["nwid"], "name": nw["name"]})
			}
		}
	}
	return Merge(org, Object{"networkCount": count, "largestNetworkMembers": largest, "networksOverMemberCap": over, "publicNetworks": public, "uncheckedNetworks": unchecked}), nil
}
func (a *App) getOrganizationQuotas(ctx context.Context, _ *Actor, _ Object) (any, error) {
	orgs, e := a.Docs(ctx, "organization")
	if e != nil {
		return nil, e
	}
	out := []Object{}
	for _, org := range orgs {
		d, e := a.orgQuotaDetails(ctx, org)
		if e != nil {
			return nil, e
		}
		out = append(out, d)
	}
	return out, nil
}
func (a *App) updateOrganizationQuotas(ctx context.Context, actor *Actor, in Object) (any, error) {
	id := Str(in["organizationId"])
	org, e := a.Doc(ctx, "organization", id)
	if e != nil {
		return nil, e
	}
	if len(org) == 0 {
		return nil, Fail(404, "NOT_FOUND", "Organization not found")
	}
	for _, k := range []string{"maxNetworks", "maxMembersPerNetwork"} {
		v, ok := in[k]
		if !ok {
			return nil, Fail(400, "BAD_REQUEST", k+" is required")
		}
		org[k], e = quotaValue(v)
		if e != nil {
			return nil, e
		}
	}
	if e = a.SaveDoc(ctx, "organization", id, org); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "admin.updateOrganizationQuotas", id, id)
	return a.orgQuotaDetails(ctx, org)
}
