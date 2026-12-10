// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"log"
	"sort"
	"strings"
	"time"
)

func (a *App) ensureStatusSchema(ctx context.Context) error {
	_, err := a.SQL.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS compat_member_status_states (
address TEXT PRIMARY KEY, status TEXT NOT NULL, physical_address TEXT,
pending_status TEXT, pending_since TEXT);
CREATE TABLE IF NOT EXISTS compat_member_status_events (
id INTEGER PRIMARY KEY AUTOINCREMENT, address TEXT NOT NULL,
from_status TEXT NOT NULL, to_status TEXT NOT NULL, physical_address TEXT, created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS compat_member_status_events_time ON compat_member_status_events(created_at DESC,id DESC);
CREATE INDEX IF NOT EXISTS compat_member_status_events_address ON compat_member_status_events(address,created_at DESC,id DESC);`)
	return err
}

func (a *App) RegisterStatus() {
	a.Register("network.getMemberStatusEvents", false, "authenticated", a.networkStatusEvents)
	a.Register("admin.getMemberStatusLog", false, "admin", a.adminStatusEvents)
	a.Register("admin.getMemberStatusLogNetworks", false, "admin", func(ctx context.Context, u *Actor, in Object) (any, error) {
		docs, err := a.Docs(ctx, "network")
		if err != nil {
			return nil, err
		}
		out := []Object{}
		for _, d := range docs {
			out = append(out, Object{"nwid": d["nwid"], "name": d["name"]})
		}
		sort.Slice(out, func(i, j int) bool { return Str(out[i]["name"]) < Str(out[j]["name"]) })
		return out, nil
	})
	a.Register("admin.updateMemberStatusLogSettings", true, "admin", a.updateStatusSettings)
	a.Register("admin.clearMemberStatusLog", true, "admin", func(ctx context.Context, u *Actor, in Object) (any, error) {
		if err := a.ensureStatusSchema(ctx); err != nil {
			return nil, err
		}
		r, err := a.SQL.ExecContext(ctx, "DELETE FROM compat_member_status_events")
		if err != nil {
			return nil, err
		}
		count, err := r.RowsAffected()
		if err != nil {
			return nil, err
		}
		a.Record(ctx, u, "member.status.clear", "all", "")
		return Object{"deleted": count}, nil
	})
}

func (a *App) updateStatusSettings(ctx context.Context, actor *Actor, input Object) (any, error) {
	if err := a.ensureStatusSchema(ctx); err != nil {
		return nil, err
	}
	patch := Object{}
	for _, field := range []struct {
		in, out  string
		min, max int
	}{{"retentionDays", "memberStatusLogRetentionDays", 1, 365}, {"sampleInterval", "memberStatusLogSampleInterval", 10, 3600}} {
		if value, ok := input[field.in]; ok {
			n := Num(value)
			if n < float64(field.min) || n > float64(field.max) || n != float64(int(n)) {
				return nil, Fail(400, "BAD_REQUEST", field.in+" is out of range")
			}
			patch[field.out] = int(n)
		}
	}
	for _, field := range []struct{ in, out string }{{"enabled", "memberStatusLogEnabled"}, {"logConnectionChanges", "memberStatusLogConnectionChanges"}} {
		if value, ok := input[field.in]; ok {
			if _, valid := value.(bool); !valid {
				return nil, Fail(400, "BAD_REQUEST", field.in+" must be boolean")
			}
			patch[field.out] = value
		}
	}
	if err := a.PatchDoc(ctx, "settings", "global", patch); err != nil {
		return nil, err
	}
	if (input["enabled"] != nil && !Bool(input["enabled"])) || input["logConnectionChanges"] != nil {
		if _, err := a.SQL.ExecContext(ctx, "DELETE FROM compat_member_status_states"); err != nil {
			return nil, err
		}
	}
	settings, err := a.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if _, ok := input["retentionDays"]; ok {
		if err := a.pruneStatusEvents(ctx, int(Num(settings["memberStatusLogRetentionDays"]))); err != nil {
			return nil, err
		}
	}
	a.Record(ctx, actor, "member.status.settings", "global", "")
	return Object{"memberStatusLogEnabled": Bool(settings["memberStatusLogEnabled"]), "memberStatusLogRetentionDays": settings["memberStatusLogRetentionDays"], "memberStatusLogSampleInterval": settings["memberStatusLogSampleInterval"], "memberStatusLogConnectionChanges": Bool(settings["memberStatusLogConnectionChanges"])}, nil
}

func emptyStatusPage(size int) Object {
	return Object{"events": []Object{}, "nextCursor": nil, "total": 0, "totalIsCapped": false, "pageSize": size}
}

func (a *App) networkStatusEvents(ctx context.Context, actor *Actor, input Object) (any, error) {
	if _, err := a.RequireNetwork(ctx, actor, Str(input["nwid"]), "READ_ONLY"); err != nil {
		return nil, err
	}
	settings, err := a.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if !Bool(settings["memberStatusLogEnabled"]) {
		return Merge(emptyStatusPage(25), Object{"enabled": false, "members": []Object{}}), nil
	}
	page, err := a.queryStatusEvents(ctx, input)
	if err != nil {
		return nil, err
	}
	docs, err := a.Docs(ctx, "member")
	if err != nil {
		return nil, err
	}
	members := []Object{}
	for _, doc := range docs {
		if Str(doc["nwid"]) == Str(input["nwid"]) && !Bool(doc["deleted"]) && !Bool(doc["permanentlyDeleted"]) && Bool(doc["present"]) {
			members = append(members, Object{"id": doc["memberId"], "name": doc["name"]})
		}
	}
	sort.Slice(members, func(i, j int) bool { return Str(members[i]["name"]) < Str(members[j]["name"]) })
	return Merge(page, Object{"enabled": true, "members": members}), nil
}

func (a *App) adminStatusEvents(ctx context.Context, actor *Actor, input Object) (any, error) {
	settings, err := a.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if !Bool(settings["memberStatusLogEnabled"]) {
		return Merge(emptyStatusPage(25), Object{"enabled": false, "members": Object{}, "hasEvents": false}), nil
	}
	page, err := a.queryStatusEvents(ctx, input)
	if err != nil {
		return nil, err
	}
	addresses := map[string]bool{}
	for _, event := range Arr(page["events"]) {
		addresses[Str(Obj(event)["address"])] = true
	}
	docs, err := a.Docs(ctx, "member")
	if err != nil {
		return nil, err
	}
	members := Object{}
	for _, m := range docs {
		address := Str(m["memberId"])
		if !addresses[address] || Bool(m["deleted"]) || Bool(m["permanentlyDeleted"]) || !Bool(m["present"]) {
			continue
		}
		network, err := a.Doc(ctx, "network", Str(m["nwid"]))
		if err != nil {
			return nil, err
		}
		members[address] = append(Arr(members[address]), Object{"name": m["name"], "nwid": m["nwid"], "networkName": network["name"], "organizationId": network["organizationId"]})
	}
	var count int
	if err := a.SQL.QueryRowContext(ctx, "SELECT COUNT(*) FROM (SELECT 1 FROM compat_member_status_events LIMIT 1)").Scan(&count); err != nil {
		return nil, err
	}
	return Merge(page, Object{"enabled": true, "members": members, "hasEvents": count > 0}), nil
}

func (a *App) queryStatusEvents(ctx context.Context, input Object) (Object, error) {
	if err := a.ensureStatusSchema(ctx); err != nil {
		return nil, err
	}
	size := 25
	if v, ok := input["pageSize"]; ok {
		n := Num(v)
		if n < 1 || n > 100 || n != float64(int(n)) {
			return nil, Fail(400, "BAD_REQUEST", "Status page size must be between 1 and 100")
		}
		size = int(n)
	}
	nwid := Str(input["nwid"])
	join, memberName := "", "NULL"
	args := []any{}
	conditions := []string{}
	if nwid != "" {
		if err := networkID(nwid); err != nil {
			return nil, err
		}
		join = ` JOIN compat_documents m ON m.kind='member' AND json_extract(m.data,'$.memberId')=e.address AND json_extract(m.data,'$.nwid')=? AND COALESCE(json_extract(m.data,'$.deleted'),0)=0 AND COALESCE(json_extract(m.data,'$.permanentlyDeleted'),0)=0 AND COALESCE(json_extract(m.data,'$.present'),1)=1 AND julianday(e.created_at)>=julianday(COALESCE(json_extract(m.data,'$.statusLogSince'),json_extract(m.data,'$.createdAt'))) `
		args = append(args, nwid)
		memberName = "json_extract(m.data,'$.name')"
	}
	if address := Str(input["memberId"]); address != "" {
		if err := memberID(address); err != nil {
			return nil, err
		}
		conditions = append(conditions, "e.address=?")
		args = append(args, address)
	}
	if term := strings.TrimSpace(Str(input["addressSearch"])); term != "" {
		if len(term) > 10 {
			return nil, Fail(400, "BAD_REQUEST", "Node address search is too long")
		}
		conditions = append(conditions, "instr(lower(e.address),?)>0")
		args = append(args, strings.ToLower(term))
	}
	if status := Str(input["status"]); status != "" {
		if status != "OFFLINE" && status != "DIRECT" && status != "RELAY" {
			return nil, Fail(400, "BAD_REQUEST", "Invalid connection status")
		}
		conditions = append(conditions, "e.to_status=?")
		args = append(args, status)
	}
	if !Bool(input["includeConnectionChanges"]) {
		conditions = append(conditions, "(e.from_status='OFFLINE' OR e.to_status='OFFLINE')")
	}
	where := func(c []string) string {
		if len(c) == 0 {
			return ""
		}
		return " WHERE " + strings.Join(c, " AND ")
	}
	var count int
	if err := a.SQL.QueryRowContext(ctx, "SELECT COUNT(*) FROM (SELECT 1 FROM compat_member_status_events e"+join+where(conditions)+" LIMIT 10001)", args...).Scan(&count); err != nil {
		return nil, err
	}
	pageConditions := append([]string{}, conditions...)
	pageArgs := append([]any{}, args...)
	if cursor := Obj(input["cursor"]); len(cursor) > 0 {
		created := memberDate(cursor["createdAt"])
		if created.IsZero() || Num(cursor["id"]) < 1 {
			return nil, Fail(400, "BAD_REQUEST", "Invalid status event cursor")
		}
		pageConditions = append(pageConditions, "(e.created_at < ? OR (e.created_at=? AND e.id<?))")
		formatted := statusTime(created)
		var stored string
		lookupErr := a.SQL.QueryRowContext(ctx, "SELECT created_at FROM compat_member_status_events WHERE id=?", int64(Num(cursor["id"]))).Scan(&stored)
		if lookupErr == nil {
			formatted = stored
		} else if lookupErr != sql.ErrNoRows {
			return nil, lookupErr
		}
		pageArgs = append(pageArgs, formatted, formatted, int64(Num(cursor["id"])))
	}
	pageArgs = append(pageArgs, size+1)
	rows, err := a.SQL.QueryContext(ctx, "SELECT e.id,e.address,e.from_status,e.to_status,e.physical_address,e.created_at,"+memberName+" FROM compat_member_status_events e"+join+where(pageConditions)+" ORDER BY e.created_at DESC,e.id DESC LIMIT ?", pageArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []Object{}
	for rows.Next() {
		var id int64
		var address, from, to, created string
		var physical, name sql.NullString
		if err := rows.Scan(&id, &address, &from, &to, &physical, &created, &name); err != nil {
			return nil, err
		}
		event := Object{"id": id, "address": address, "fromStatus": from, "toStatus": to, "createdAt": created, "physicalAddress": nil}
		if physical.Valid {
			event["physicalAddress"] = physical.String
		}
		if nwid != "" {
			event["memberName"] = nil
			if name.Valid {
				event["memberName"] = name.String
			}
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var next any
	if len(events) > size {
		events = events[:size]
		last := events[len(events)-1]
		next = Object{"createdAt": last["createdAt"], "id": last["id"]}
	}
	return Object{"events": events, "nextCursor": next, "total": min(count, 10000), "totalIsCapped": count > 10000, "pageSize": size}, nil
}

func statusTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000Z") }
func (a *App) pruneStatusEvents(ctx context.Context, days int) error {
	if days < 1 {
		days = 30
	}
	_, err := a.SQL.ExecContext(ctx, "DELETE FROM compat_member_status_events WHERE created_at<?", statusTime(time.Now().AddDate(0, 0, -days)))
	return err
}

type nodeStatusBaseline struct{ status, physical, pending, since string }

// sampleMemberStatuses is called while WriteMu is held, so disabling the log
// cannot race a sample and leave a stale baseline after it was cleared.
func (a *App) sampleMemberStatuses(ctx context.Context, settings Object) error {
	if err := a.ensureStatusSchema(ctx); err != nil {
		return err
	}
	if !Bool(settings["memberStatusLogEnabled"]) {
		_, err := a.SQL.ExecContext(ctx, "DELETE FROM compat_member_status_states")
		return err
	}
	docs, err := a.Docs(ctx, "member")
	if err != nil {
		return err
	}
	addresses := map[string]bool{}
	for _, d := range docs {
		if !Bool(d["deleted"]) && !Bool(d["permanentlyDeleted"]) && Bool(d["present"]) {
			addresses[Str(d["memberId"])] = true
		}
	}
	peers, err := a.networkPeers(ctx)
	if err != nil {
		return err
	}
	rows, err := a.SQL.QueryContext(ctx, "SELECT address,status,COALESCE(physical_address,''),COALESCE(pending_status,''),COALESCE(pending_since,'') FROM compat_member_status_states")
	if err != nil {
		return err
	}
	previous := map[string]nodeStatusBaseline{}
	for rows.Next() {
		var address string
		var b nodeStatusBaseline
		if err := rows.Scan(&address, &b.status, &b.physical, &b.pending, &b.since); err != nil {
			rows.Close()
			return err
		}
		previous[address] = b
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	tx, err := a.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := statusTime(time.Now())
	connectionChanges := Bool(settings["memberStatusLogConnectionChanges"])
	for address := range addresses {
		status := "OFFLINE"
		switch memberConnectionStatus("", address, peers[address]) {
		case 1:
			status = "RELAY"
		case 2, 3, 4:
			status = "DIRECT"
		}
		physical := ""
		for _, raw := range Arr(peers[address]["paths"]) {
			p := Obj(raw)
			if Bool(p["active"]) {
				physical = Str(p["address"])
				if Bool(p["preferred"]) {
					break
				}
			}
		}
		known, exists := previous[address]
		next := known
		if !exists {
			next = nodeStatusBaseline{status: status, physical: physical}
		} else {
			same := known.status == status || (!connectionChanges && (known.status == "OFFLINE") == (status == "OFFLINE"))
			if physical != "" {
				next.physical = physical
			}
			if same {
				next.pending = ""
				next.since = ""
			} else if known.pending == status {
				created := known.since
				if created == "" {
					created = now
				}
				if _, err := tx.ExecContext(ctx, "INSERT INTO compat_member_status_events(address,from_status,to_status,physical_address,created_at) VALUES(?,?,?,?,?)", address, known.status, status, next.physical, created); err != nil {
					return err
				}
				next.status = status
				next.pending = ""
				next.since = ""
			} else {
				next.pending = status
				next.since = now
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO compat_member_status_states(address,status,physical_address,pending_status,pending_since) VALUES(?,?,?,?,?) ON CONFLICT(address) DO UPDATE SET status=excluded.status,physical_address=excluded.physical_address,pending_status=excluded.pending_status,pending_since=excluded.pending_since", address, next.status, next.physical, next.pending, next.since); err != nil {
			return err
		}
	}
	for address := range previous {
		if !addresses[address] {
			if _, err := tx.ExecContext(ctx, "DELETE FROM compat_member_status_states WHERE address=?", address); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return a.pruneStatusEvents(ctx, int(Num(settings["memberStatusLogRetentionDays"])))
}

// StartNetworkSync keeps controller-backed views current without a Node process.
// It never changes controller configuration. Node statuses describe this server's
// links, and do not claim that every pair of remote nodes has a direct path.
func (a *App) StartNetworkSync(ctx context.Context) {
	go func() {
		a.WriteMu.Lock()
		if err := a.ensureStatusSchema(ctx); err != nil {
			a.WriteMu.Unlock()
			log.Printf("network sync schema: %v", err)
			return
		}
		_, err := a.SQL.ExecContext(ctx, "DELETE FROM compat_member_status_states")
		a.WriteMu.Unlock()
		if err != nil {
			log.Printf("network sync baseline: %v", err)
			return
		}
		hashes := map[string][32]byte{}
		lastSample := time.Time{}
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			if ctx.Err() != nil {
				return
			}
			settings, err := a.Settings(ctx)
			if err != nil {
				log.Printf("network sync settings: %v", err)
			} else {
				networks, err := a.Docs(ctx, "network")
				if err != nil {
					log.Printf("network sync networks: %v", err)
				} else {
					for _, network := range networks {
						nwid := Str(network["nwid"])
						members, exists, err := a.synchronizeNetwork(ctx, nwid)
						if err != nil {
							if ctx.Err() == nil {
								log.Printf("network sync %s: %v", nwid, err)
							}
							continue
						}
						if !exists {
							delete(hashes, nwid)
							continue
						}
						snapshot := []Object{}
						for _, m := range members {
							snapshot = append(snapshot, Object{"id": m["id"], "authorized": m["authorized"], "name": m["name"], "description": m["description"], "physicalAddress": m["physicalAddress"], "ipAssignments": m["ipAssignments"], "conStatus": m["conStatus"], "deleted": m["deleted"], "permanentlyDeleted": m["permanentlyDeleted"], "revision": m["revision"]})
						}
						encoded, _ := json.Marshal(snapshot)
						hash := sha256.Sum256(encoded)
						if previous, ok := hashes[nwid]; !ok || previous != hash {
							hashes[nwid] = hash
							a.Emit(ctx, "network-members", Object{"nwid": nwid, "networkId": nwid})
						}
					}
				}
				interval := int(Num(settings["memberStatusLogSampleInterval"]))
				if interval < 10 {
					interval = 60
				}
				if lastSample.IsZero() || time.Since(lastSample) >= time.Duration(interval)*time.Second || !Bool(settings["memberStatusLogEnabled"]) {
					a.WriteMu.Lock()
					fresh, e := a.Settings(ctx)
					if e == nil {
						e = a.sampleMemberStatuses(ctx, fresh)
					}
					a.WriteMu.Unlock()
					if e != nil {
						if ctx.Err() == nil {
							log.Printf("member status sample: %v", e)
						}
					} else {
						lastSample = time.Now()
					}
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// Recheck ownership under the same lock as the controller read and cache
// update. A queued sync must not resurrect documents removed by a delete or
// write an old pre-restore snapshot into a newly restored database.
func (a *App) synchronizeNetwork(ctx context.Context, nwid string) ([]Object, bool, error) {
	a.WriteMu.Lock()
	defer a.WriteMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	current, err := a.Doc(ctx, "network", nwid)
	if err != nil {
		return nil, false, err
	}
	if len(current) == 0 {
		return nil, false, nil
	}
	members, err := a.networkMembers(ctx, nil, nwid, false)
	return members, true, err
}
