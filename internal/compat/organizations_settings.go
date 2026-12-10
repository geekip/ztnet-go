// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"encoding/json"
	"strings"
)

var organizationNotificationKinds = []string{"nodeAdded", "nodeDeleted", "nodePermanentlyDeleted", "userAdded", "userRemoved", "permissionChanged", "networkCreated", "networkDeleted"}

func defaultOrganizationSettings(orgID string) Object {
	d := Object{"organizationId": orgID, "renameNodeGlobally": false, "networkConfigRole": "USER", "emailNotificationsEnabled": true}
	for _, k := range organizationNotificationKinds {
		d[k+"Notification"] = false
		d[k+"Template"] = nil
	}
	return d
}
func (a *App) organizationSettings(ctx context.Context, id string) (Object, error) {
	d, e := a.Doc(ctx, "organization_settings", id)
	if e != nil {
		return nil, e
	}
	return Merge(defaultOrganizationSettings(id), d), nil
}

func (a *App) registerOrganizationSettings() {
	a.Register("organization.addOrgWebhooks", true, "authenticated", a.saveOrganizationWebhook)
	a.Register("organization.deleteOrgWebhooks", true, "authenticated", a.deleteOrganizationWebhook)
	a.Register("organization.getOrganizationSettings", false, "authenticated", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		id := Str(in["organizationId"])
		if _, e := a.RequireOrg(ctx, actor, id, "ADMIN"); e != nil {
			return nil, e
		}
		return a.organizationSettings(ctx, id)
	})
	a.Register("organization.updateOrganizationSettings", true, "authenticated", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		return a.updateOrganizationSettings(ctx, actor, in, false)
	})
	a.Register("organization.updateOrganizationNotificationSettings", true, "authenticated", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		return a.updateOrganizationSettings(ctx, actor, in, true)
	})
	a.Register("organization.getOrganizationNotificationTemplate", false, "authenticated", a.getOrganizationTemplate)
	a.Register("organization.getDefaultOrganizationNotificationTemplate", true, "authenticated", func(_ context.Context, _ *Actor, in Object) (any, error) {
		return defaultOrganizationTemplate(Str(in["templateType"]))
	})
	a.Register("organization.updateOrganizationNotificationTemplate", true, "authenticated", a.saveOrganizationTemplate)
	a.Register("organization.sendTestOrganizationNotification", true, "authenticated", a.testOrganizationTemplate)
}

func (a *App) updateOrganizationSettings(ctx context.Context, actor *Actor, in Object, notifications bool) (any, error) {
	id := Str(in["organizationId"])
	if _, e := a.RequireOrg(ctx, actor, id, "ADMIN"); e != nil {
		return nil, e
	}
	d, e := a.organizationSettings(ctx, id)
	if e != nil {
		return nil, e
	}
	allowed := map[string]bool{"renameNodeGlobally": !notifications, "networkConfigRole": !notifications, "emailNotificationsEnabled": notifications}
	for _, k := range organizationNotificationKinds {
		allowed[k+"Notification"] = notifications
	}
	for k, v := range in {
		if k == "organizationId" {
			continue
		}
		if !allowed[k] {
			return nil, Fail(400, "BAD_REQUEST", "Unknown organization setting: "+k)
		}
		if k == "networkConfigRole" {
			role, e := validRole(v)
			if e != nil {
				return nil, e
			}
			if RoleLevel(role) < RoleLevel("USER") {
				return nil, Fail(400, "BAD_REQUEST", "Network configuration requires USER, MODERATOR, or ADMIN")
			}
			d[k] = role
		} else {
			b, ok := v.(bool)
			if !ok {
				return nil, Fail(400, "BAD_REQUEST", "Notification settings must be boolean")
			}
			d[k] = b
		}
	}
	if e = a.SaveDoc(ctx, "organization_settings", id, d); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "organization.updateSettings", id, id)
	return d, nil
}

func organizationTemplateField(kind string) (string, error) {
	for _, k := range organizationNotificationKinds {
		if k == kind {
			return k + "Template", nil
		}
	}
	return "", Fail(400, "BAD_REQUEST", "Invalid organization notification template type")
}
func defaultOrganizationTemplate(kind string) (Object, error) {
	if _, e := organizationTemplateField(kind); e != nil {
		return nil, e
	}
	subjects := map[string]string{"nodeAdded": "New Node Added to {{organizationName}}", "nodeDeleted": "Node Deleted from {{organizationName}}", "nodePermanentlyDeleted": "Node Permanently Deleted from {{organizationName}}", "userAdded": "New User Added to {{organizationName}}", "userRemoved": "User Removed from {{organizationName}}", "permissionChanged": "User Permissions Changed in {{organizationName}}", "networkCreated": "New Network Created in {{organizationName}}", "networkDeleted": "Network Deleted from {{organizationName}}"}
	descriptions := map[string]string{"nodeAdded": "A new node has been added to the organization {{organizationName}}.", "nodeDeleted": "A node has been deleted from the organization {{organizationName}}.", "nodePermanentlyDeleted": "A node has been permanently deleted from the organization {{organizationName}}.", "userAdded": "A new user has been added to the organization {{organizationName}}.", "userRemoved": "A user has been removed from the organization {{organizationName}}.", "permissionChanged": "User permissions have been changed in the organization {{organizationName}}.", "networkCreated": "A new network has been created in the organization {{organizationName}}.", "networkDeleted": "A network has been deleted from the organization {{organizationName}}."}
	details := "Node Details:<br />- Name: {{nodeName}}<br />- ID: {{nodeId}}"
	if strings.HasPrefix(kind, "user") || kind == "permissionChanged" {
		details = "User Details:<br />- Name: {{userName}}<br />- Email: {{userEmail}}"
	}
	if kind == "permissionChanged" {
		details += "<br />- Old Role: {{oldRole}}<br />- New Role: {{newRole}}"
	}
	if strings.HasPrefix(kind, "network") {
		details = "Network Details:<br />- Name: {{networkName}}<br />- ID: {{networkId}}"
	}
	return Object{"subject": subjects[kind], "body": "Hello {{adminName}},<br /><br />" + descriptions[kind] + "<br /><br />" + details + "<br />- Timestamp: {{timestamp}}<br /><br />Best regards,<br />The ZTNet Team"}, nil
}
func (a *App) getOrganizationTemplate(ctx context.Context, actor *Actor, in Object) (any, error) {
	id := Str(in["organizationId"])
	if _, e := a.RequireOrg(ctx, actor, id, "ADMIN"); e != nil {
		return nil, e
	}
	return a.organizationTemplate(ctx, id, Str(in["templateType"]))
}
func (a *App) organizationTemplate(ctx context.Context, id, kind string) (Object, error) {
	field, e := organizationTemplateField(kind)
	if e != nil {
		return nil, e
	}
	d, e := a.organizationSettings(ctx, id)
	if e != nil {
		return nil, e
	}
	if custom := Obj(d[field]); len(custom) > 0 {
		return custom, nil
	}
	return defaultOrganizationTemplate(kind)
}
func (a *App) saveOrganizationTemplate(ctx context.Context, actor *Actor, in Object) (any, error) {
	id := Str(in["organizationId"])
	if _, e := a.RequireOrg(ctx, actor, id, "ADMIN"); e != nil {
		return nil, e
	}
	field, e := organizationTemplateField(Str(in["templateType"]))
	if e != nil {
		return nil, e
	}
	var template Object
	if e = json.Unmarshal([]byte(Str(in["template"])), &template); e != nil {
		return nil, Fail(400, "BAD_REQUEST", "Invalid template JSON")
	}
	subject, sok := template["subject"].(string)
	body, bok := template["body"].(string)
	if !sok || !bok || strings.TrimSpace(subject) == "" || len(subject) > 998 || strings.ContainsAny(subject, "\r\n") || len(body) > 200000 {
		return nil, Fail(400, "BAD_REQUEST", "Template needs a subject and body within the size limits")
	}
	d, e := a.organizationSettings(ctx, id)
	if e != nil {
		return nil, e
	}
	d[field] = Object{"subject": subject, "body": body}
	if e = a.SaveDoc(ctx, "organization_settings", id, d); e != nil {
		return nil, e
	}
	return d, nil
}
func (a *App) testOrganizationTemplate(ctx context.Context, actor *Actor, in Object) (any, error) {
	id := Str(in["organizationId"])
	org, e := a.RequireOrg(ctx, actor, id, "ADMIN")
	if e != nil {
		return nil, e
	}
	kind := Str(in["templateType"])
	template, e := a.organizationTemplate(ctx, id, kind)
	if e != nil {
		return nil, e
	}
	data := Object{"organizationId": id, "organizationName": org["orgName"], "adminName": actor.Profile["name"], "timestamp": Now(), "nodeName": "Test Node", "nodeId": "test123456", "userName": "Test User", "userEmail": "test@example.com", "oldRole": "USER", "newRole": "ADMIN", "networkName": "Test Network", "networkId": "nw123456789", "template": template}
	if e = a.SendTemplate(ctx, Str(actor.Profile["email"]), "organization:"+kind, data); e != nil {
		return nil, e
	}
	return Object{"success": true, "message": "Test notification sent successfully"}, nil
}

func validateOrganizationWebhookURL(ctx context.Context, raw string) error {
	if e := validateWebhookTarget(ctx, raw); e != nil {
		return Fail(400, "BAD_REQUEST", e.Error())
	}
	return nil
}

func (a *App) saveOrganizationWebhook(ctx context.Context, actor *Actor, in Object) (any, error) {
	orgID := Str(in["organizationId"])
	if _, e := a.RequireOrg(ctx, actor, orgID, "ADMIN"); e != nil {
		return nil, e
	}
	name := strings.TrimSpace(Str(in["webhookName"]))
	if name == "" || len(name) > 100 {
		return nil, Fail(400, "BAD_REQUEST", "Webhook name must contain 1 to 100 characters")
	}
	raw := Str(in["webhookUrl"])
	if e := validateOrganizationWebhookURL(ctx, raw); e != nil {
		return nil, e
	}
	events := Strings(in["hookType"])
	if len(events) == 0 || len(events) > 7 {
		return nil, Fail(400, "BAD_REQUEST", "Select at least one webhook event")
	}
	allowed := map[string]bool{"NETWORK_JOIN": true, "NETWORK_CREATED": true, "NETWORK_CONFIG_CHANGED": true, "NETWORK_DELETED": true, "MEMBER_CONFIG_CHANGED": true, "MEMBER_DELETED": true, "ORG_MEMBER_REMOVED": true}
	for _, event := range events {
		if !allowed[event] {
			return nil, Fail(400, "BAD_REQUEST", "Invalid webhook event type")
		}
	}
	id := Str(in["webhookId"])
	doc := Object{}
	var e error
	if id != "" {
		doc, e = a.Doc(ctx, "webhook", id)
		if e != nil {
			return nil, e
		}
		if len(doc) == 0 || Str(doc["organizationId"]) != orgID {
			return nil, Fail(404, "NOT_FOUND", "Webhook not found in this organization")
		}
	} else {
		id = ID()
		doc = Object{"id": id, "organizationId": orgID, "userId": Str(actor.ID), "enabled": true, "createdAt": Now(), "secret": "", "lastDelivery": nil}
	}
	doc = Merge(doc, Object{"url": raw, "name": name, "description": "", "eventTypes": events})
	if e = a.SaveDoc(ctx, "webhook", id, doc); e != nil {
		return nil, e
	}
	safe := Copy(doc)
	delete(safe, "secret")
	return safe, nil
}
func (a *App) deleteOrganizationWebhook(ctx context.Context, actor *Actor, in Object) (any, error) {
	orgID := Str(in["organizationId"])
	if _, e := a.RequireOrg(ctx, actor, orgID, "ADMIN"); e != nil {
		return nil, e
	}
	id := Str(in["webhookId"])
	docs, e := a.Docs(ctx, "webhook")
	if e != nil {
		return nil, e
	}
	count := 0
	for _, d := range docs {
		if Str(d["organizationId"]) == orgID && (id == "" || Str(d["id"]) == id) {
			if e = a.DeleteDoc(ctx, "webhook", Str(d["id"])); e != nil {
				return nil, e
			}
			count++
		}
	}
	return Object{"count": count}, nil
}
