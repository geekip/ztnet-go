// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"time"
)

func (a *App) RegisterAdmin() {
	a.Register("admin.getControllerOptions", false, "admin", a.getControllerOptions)
	a.Register("admin.setControllerOptions", true, "admin", a.setControllerOptions)
	a.Register("admin.getControllerStats", false, "admin", a.getControllerStats)
	a.Register("admin.unlinkedNetwork", false, "admin", a.unlinkedNetworks)
	a.Register("admin.assignNetworkToUser", true, "admin", a.assignNetwork)
	a.Register("admin.getActivityLog", false, "admin", a.getActivityLog)
	a.Register("admin.updateActivityLogSettings", true, "admin", a.updateActivityLogSettings)
	a.Register("admin.getActivityLogOrganizations", false, "admin", func(ctx context.Context, _ *Actor, _ Object) (any, error) {
		docs, err := a.Docs(ctx, "organization")
		if err != nil {
			return nil, err
		}
		out := []Object{}
		for _, doc := range docs {
			out = append(out, Object{"id": doc["id"], "orgName": doc["orgName"]})
		}
		sort.Slice(out, func(i, j int) bool { return Str(out[i]["orgName"]) < Str(out[j]["orgName"]) })
		return out, nil
	})
}

func (a *App) getControllerOptions(ctx context.Context, _ *Actor, _ Object) (any, error) {
	options, err := a.Doc(ctx, "controller", "local")
	if err != nil {
		return nil, err
	}
	defaultURL := a.Config.ControllerURL
	if defaultURL == "" {
		defaultURL = "http://127.0.0.1:9993"
	}
	var storedURL any
	if Str(options["url"]) != "" {
		storedURL = options["url"]
	}
	return Object{"localControllerUrl": storedURL, "defaultLocalControllerUrl": defaultURL, "hasLocalControllerSecret": Str(options["secret"]) != "", "urlFromEnv": os.Getenv("ZT_ADDR") != "", "secretFromEnv": os.Getenv("ZT_SECRET") != ""}, nil
}
func (a *App) setControllerOptions(ctx context.Context, actor *Actor, in Object) (any, error) {
	options, err := a.Doc(ctx, "controller", "local")
	if err != nil {
		return nil, err
	}
	for key, value := range in {
		v, ok := value.(string)
		if !ok {
			return nil, Fail(400, "BAD_REQUEST", "Controller settings must be text")
		}
		switch key {
		case "localControllerUrl":
			if os.Getenv("ZT_ADDR") != "" {
				return nil, Fail(400, "BAD_REQUEST", "Remove ZT_ADDR from the environment before changing the controller URL")
			}
			v, err = normalizeControllerURL(v)
			if err != nil {
				return nil, err
			}
			options["url"] = v
		case "localControllerSecret":
			if os.Getenv("ZT_SECRET") != "" {
				return nil, Fail(400, "BAD_REQUEST", "Remove ZT_SECRET from the environment before changing the controller secret")
			}
			if len(v) > 512 || strings.ContainsAny(v, "\r\n") {
				return nil, Fail(400, "BAD_REQUEST", "Invalid controller secret")
			}
			options["secret"] = strings.TrimSpace(v)
		default:
			return nil, Fail(400, "BAD_REQUEST", "Unknown controller setting")
		}
	}
	client, err := a.controllerForOptions(options)
	if err != nil {
		return nil, err
	}
	if err = a.SaveDoc(ctx, "controller", "local", options); err != nil {
		return nil, err
	}
	a.Controller.(*SwitchingController).replace(client)
	a.Record(ctx, actor, "controller.settings.updated", "local", "")
	return Object{"success": true}, nil
}
func (a *App) getControllerStats(ctx context.Context, _ *Actor, _ Object) (any, error) {
	networks, err := a.Controller.Networks(ctx)
	if err != nil {
		return nil, err
	}
	count := 0
	prefixes := map[string]bool{}
	for _, network := range networks {
		members, err := a.Controller.Members(ctx, Str(network["id"]))
		if err != nil {
			return nil, err
		}
		count += len(members)
		_, routes, err := validatedPools(network["ipAssignmentPools"])
		if err == nil {
			for _, route := range routes {
				prefixes[Str(route["target"])] = true
			}
		}
	}
	status, err := a.Controller.Status(ctx)
	if err != nil {
		return nil, err
	}
	ips := []string{}
	for ip := range prefixes {
		ips = append(ips, ip)
	}
	sort.Strings(ips)
	return Object{"networkCount": len(networks), "totalMembers": count, "controllerStatus": status, "assignedIPs": ips}, nil
}
func (a *App) unlinkedNetworks(ctx context.Context, _ *Actor, in Object) (any, error) {
	networks, err := a.Controller.Networks(ctx)
	if err != nil {
		return nil, err
	}
	docs, err := a.Docs(ctx, "network")
	if err != nil {
		return nil, err
	}
	assigned := map[string]bool{}
	for _, d := range docs {
		assigned[Str(d["nwid"])] = true
	}
	ids := []string{}
	details := []Object{}
	for _, network := range networks {
		nwid := Str(network["id"])
		if nwid == "" {
			nwid = Str(network["nwid"])
		}
		if assigned[nwid] {
			continue
		}
		ids = append(ids, nwid)
		if Bool(in["getDetails"]) {
			core, err := a.Controller.Network(ctx, nwid)
			if err != nil {
				return nil, err
			}
			members, err := a.Controller.Members(ctx, nwid)
			if err != nil {
				return nil, err
			}
			details = append(details, Object{"network": Merge(core, Object{"nwid": nwid}), "memberCount": len(members)})
		}
	}
	if Bool(in["getDetails"]) {
		return details, nil
	}
	sort.Strings(ids)
	return ids, nil
}
func (a *App) assignNetwork(ctx context.Context, actor *Actor, in Object) (any, error) {
	nwid := Str(in["nwid"])
	if err := networkID(nwid); err != nil {
		return nil, err
	}
	targetID, err := accountID(in["userId"])
	if err != nil {
		return nil, err
	}
	if _, err = a.Profile(ctx, targetID); err != nil {
		return nil, Fail(404, "NOT_FOUND", "Target account not found")
	}
	existing, err := a.Doc(ctx, "network", nwid)
	if err != nil {
		return nil, err
	}
	if len(existing) > 0 {
		return nil, Fail(409, "CONFLICT", "Network already has an owner")
	}
	core, err := a.Controller.Network(ctx, nwid)
	if err != nil {
		return nil, err
	}
	name := Str(core["name"])
	if name == "" {
		name = Str(in["nwname"])
	}
	metadata := Object{"nwid": nwid, "authorId": Str(targetID), "organizationId": "", "name": name, "description": "", "routes": core["routes"], "createdAt": Now(), "updatedAt": Now()}
	if err = a.SaveDoc(ctx, "network", nwid, metadata); err != nil {
		return nil, err
	}
	a.Record(ctx, actor, "network.assign", nwid, "")
	docs, err := a.Docs(ctx, "network")
	if err != nil {
		return nil, err
	}
	owned := []Object{}
	for _, d := range docs {
		if Str(d["authorId"]) == Str(targetID) {
			owned = append(owned, d)
		}
	}
	return Object{"network": owned}, nil
}

func (a *App) getActivityLog(ctx context.Context, _ *Actor, in Object) (any, error) {
	size := 25
	if v, ok := in["pageSize"]; ok {
		n, valid := networkInteger(v, 1, 100)
		if !valid {
			return nil, Fail(400, "BAD_REQUEST", "Page size must be between 1 and 100")
		}
		size = int(n)
	}
	search := strings.TrimSpace(Str(in["search"]))
	if len([]rune(search)) > 100 {
		return nil, Fail(400, "BAD_REQUEST", "Search is too long")
	}
	join := ` FROM audit_events e LEFT JOIN users u ON u.username=e.actor LEFT JOIN compat_documents p ON p.kind='user' AND p.id=CAST(u.id AS TEXT) LEFT JOIN compat_documents o ON o.kind='organization' AND o.id=e.details `
	conditions := []string{}
	args := []any{}
	if org, ok := in["organizationId"]; ok {
		if org == nil {
			conditions = append(conditions, "o.id IS NULL")
		} else {
			conditions = append(conditions, "e.details=?")
			args = append(args, Str(org))
		}
	}
	if id := Str(in["userId"]); id != "" {
		conditions = append(conditions, "CAST(u.id AS TEXT)=?")
		args = append(args, id)
	}
	switch Str(in["actionType"]) {
	case "":
	case "NETWORK":
		conditions = append(conditions, "instr(lower(e.action),'network')>0 AND instr(lower(e.action),'member')=0")
	case "MEMBER":
		conditions = append(conditions, "instr(lower(e.action),'member')>0")
	case "ORGANIZATION":
		conditions = append(conditions, "instr(lower(e.action),'organization')>0")
	default:
		return nil, Fail(400, "BAD_REQUEST", "Unknown activity type")
	}
	for _, field := range []struct{ key, op string }{{"from", ">="}, {"to", "<"}} {
		if value, ok := in[field.key]; ok {
			t := memberDate(value)
			if t.IsZero() {
				return nil, Fail(400, "BAD_REQUEST", "Invalid activity date")
			}
			conditions = append(conditions, "julianday(e.created_at)"+field.op+"julianday(?)")
			args = append(args, t.UTC().Format(time.RFC3339Nano))
		}
	}
	if search != "" {
		conditions = append(conditions, "(instr(lower(e.action),?)>0 OR instr(lower(COALESCE(json_extract(p.data,'$.name'),e.actor)),?)>0 OR instr(lower(COALESCE(json_extract(p.data,'$.email'),e.actor)),?)>0)")
		for range 3 {
			args = append(args, strings.ToLower(search))
		}
	}
	where := func(rows []string) string {
		if len(rows) == 0 {
			return ""
		}
		return " WHERE " + strings.Join(rows, " AND ")
	}
	var total int
	if err := a.SQL.QueryRowContext(ctx, "SELECT count(*)"+join+where(conditions), args...).Scan(&total); err != nil {
		return nil, err
	}
	if cursor := Obj(in["cursor"]); len(cursor) > 0 {
		date := memberDate(cursor["createdAt"])
		id, valid := networkInteger(cursor["id"], 1, 9007199254740991)
		if date.IsZero() || !valid {
			return nil, Fail(400, "BAD_REQUEST", "Invalid activity cursor")
		}
		stamp := Str(cursor["createdAt"])
		var stored string
		err := a.SQL.QueryRowContext(ctx, "SELECT created_at FROM audit_events WHERE id=?", int64(id)).Scan(&stored)
		if err == nil {
			stamp = stored
		} else if err != sql.ErrNoRows {
			return nil, err
		}
		conditions = append(conditions, "(e.created_at<? OR (e.created_at=? AND e.id<?))")
		args = append(args, stamp, stamp, int64(id))
	}
	args = append(args, size+1)
	rows, err := a.SQL.QueryContext(ctx, `SELECT e.id,e.action,e.target,e.created_at,CAST(u.id AS TEXT),COALESCE(json_extract(p.data,'$.name'),e.actor),COALESCE(json_extract(p.data,'$.email'),e.actor),o.id,json_extract(o.data,'$.orgName')`+join+where(conditions)+" ORDER BY e.created_at DESC,e.id DESC LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	logs := []Object{}
	for rows.Next() {
		var id int64
		var action, target, stamp, name, email string
		var uid, orgID, orgName sql.NullString
		if err = rows.Scan(&id, &action, &target, &stamp, &uid, &name, &email, &orgID, &orgName); err != nil {
			return nil, err
		}
		var user, org any
		if uid.Valid {
			user = Object{"id": uid.String, "name": name, "email": email}
		}
		if orgID.Valid {
			org = Object{"id": orgID.String, "orgName": orgName.String}
		}
		logs = append(logs, Object{"id": id, "action": action, "target": target, "createdAt": stamp, "performedBy": user, "organization": org})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	var next any
	if len(logs) > size {
		logs = logs[:size]
		last := logs[len(logs)-1]
		next = Object{"createdAt": last["createdAt"], "id": last["id"]}
	}
	return Object{"logs": logs, "total": total, "nextCursor": next}, nil
}

func (a *App) updateActivityLogSettings(ctx context.Context, actor *Actor, in Object) (any, error) {
	value, ok := in["retentionDays"]
	if !ok {
		return nil, Fail(400, "BAD_REQUEST", "Retention days is required; use null to keep every row")
	}
	var retention any
	action := "Set activity log retention to keep every entry"
	if value != nil {
		n, valid := networkInteger(value, 1, 3650)
		if !valid {
			return nil, Fail(400, "BAD_REQUEST", "Retention days must be between 1 and 3650")
		}
		retention = int(n)
		action = fmt.Sprintf("Set activity log retention to %d days", int(n))
	}
	// Keep the setting and its audit record in the same SQLite transaction.
	settings, err := a.Doc(ctx, "settings", "global")
	if err != nil {
		return nil, err
	}
	settings["activityLogRetentionDays"] = retention
	tx, err := a.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = a.saveAccountDocTx(ctx, tx, "settings", "global", settings); err != nil {
		return nil, err
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO audit_events(actor,action,target,details,created_at) VALUES(?,?,?,?,?)", actor.Username, action, "global", "", Now())
	if err != nil {
		return nil, err
	}
	auditID, err := result.LastInsertId()
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	deleted, err := a.pruneActivityLog(ctx, retention)
	if err != nil {
		return nil, err
	}
	if retention != nil {
		if _, err = a.SQL.ExecContext(ctx, "UPDATE audit_events SET action=? WHERE id=?", fmt.Sprintf("%s, deleted %d older entries", action, deleted), auditID); err != nil {
			return nil, err
		}
	}
	return Object{"retentionDays": retention, "deleted": deleted}, nil
}
func (a *App) pruneActivityLog(ctx context.Context, retention any) (int64, error) {
	if retention == nil {
		return 0, nil
	}
	n, valid := networkInteger(retention, 1, 3650)
	if !valid {
		return 0, Fail(500, "INTERNAL_SERVER_ERROR", "Invalid persisted activity retention")
	}
	result, err := a.SQL.ExecContext(ctx, "DELETE FROM audit_events WHERE julianday(created_at)<julianday(?)", time.Now().UTC().AddDate(0, 0, -int(n)).Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
func (a *App) StartActivityLogPruner(ctx context.Context) {
	go func() {
		timer := time.NewTicker(24 * time.Hour)
		defer timer.Stop()
		for {
			a.WriteMu.Lock()
			options, err := a.Settings(ctx)
			if err == nil {
				_, err = a.pruneActivityLog(ctx, options["activityLogRetentionDays"])
			}
			a.WriteMu.Unlock()
			if err != nil && ctx.Err() == nil {
				log.Printf("activity log retention: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
	}()
}
