// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"errors"
	"log/slog"
)

func (a *App) notifyOrganizationChange(ctx context.Context, actor *Actor, event, orgID, userID string, changes Object) {
	data := Merge(Object{"organizationId": orgID, "userId": Str(actor.ID), "targetUserId": userID, "actorName": actor.Profile["name"], "actorEmail": actor.Profile["email"]}, changes)
	if e := a.NotifyOrganization(ctx, event, data); e != nil {
		slog.Warn("Organization notification delivery failed", "event", event, "organizationId", orgID, "error", e)
	}
}

// NotifyOrganization sends enabled event notifications to current organization
// administrators. Delivery errors are returned so the caller can log them
// without pretending mail was sent or rolling back a successful network action.
func (a *App) NotifyOrganization(ctx context.Context, event string, payload Object) error {
	kinds := map[string]string{"NODE_ADDED": "nodeAdded", "NODE_DELETED": "nodeDeleted", "NODE_PERMANENTLY_DELETED": "nodePermanentlyDeleted", "NETWORK_CREATED": "networkCreated", "NETWORK_DELETED": "networkDeleted", "USER_ADDED": "userAdded", "USER_REMOVED": "userRemoved", "PERMISSION_CHANGED": "permissionChanged"}
	kind := kinds[event]
	orgID := Str(payload["organizationId"])
	if kind == "" || orgID == "" {
		return nil
	}
	settings, e := a.organizationSettings(ctx, orgID)
	if e != nil {
		return e
	}
	if !Bool(settings["emailNotificationsEnabled"]) || !Bool(settings[kind+"Notification"]) {
		return nil
	}
	org, e := a.Doc(ctx, "organization", orgID)
	if e != nil {
		return e
	}
	if len(org) == 0 {
		return nil
	}
	template, e := a.organizationTemplate(ctx, orgID, kind)
	if e != nil {
		return e
	}
	data := Merge(Object{"organizationId": orgID, "organizationName": org["orgName"], "timestamp": Now(), "template": template}, payload)
	if Str(data["userName"]) == "" {
		data["userName"] = payload["targetName"]
	}
	if Str(data["userEmail"]) == "" {
		data["userEmail"] = payload["targetEmail"]
	}
	if userID := Str(payload["targetUserId"]); userID != "" {
		id, e := accountID(userID)
		if e == nil {
			p, e := a.Profile(ctx, id)
			if e == nil {
				data["userName"] = p["name"]
				data["userEmail"] = p["email"]
			}
		}
	}
	users, e := a.organizationUsers(ctx, orgID)
	if e != nil {
		return e
	}
	failures := []error{}
	for _, u := range users {
		if Str(u["role"]) != "ADMIN" {
			continue
		}
		to := Str(u["email"])
		if _, e := accountEmail(to); e != nil {
			continue
		}
		vars := Merge(data, Object{"adminName": u["name"]})
		if e = a.SendTemplate(ctx, to, "organization:"+kind, vars); e != nil {
			failures = append(failures, e)
		}
	}
	return errors.Join(failures...)
}
