// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"sort"
	"strings"
)

func (a *App) registerOrganizationChat() {
	a.Register("organization.sendMessage", true, "authenticated", a.sendOrganizationMessage)
	a.Register("organization.getMessages", false, "authenticated", a.getOrganizationMessages)
	a.Register("organization.markMessagesAsRead", true, "authenticated", a.markOrganizationMessagesRead)
	a.Register("organization.getOrgNotifications", false, "authenticated", a.organizationNotifications)
}

func (a *App) messagesInOrganization(ctx context.Context, orgID string) ([]Object, error) {
	docs, e := a.Docs(ctx, "message")
	if e != nil {
		return nil, e
	}
	out := []Object{}
	for _, d := range docs {
		if Str(d["organizationId"]) == orgID {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return Num(out[i]["id"]) < Num(out[j]["id"]) })
	return out, nil
}

func (a *App) sendOrganizationMessage(ctx context.Context, actor *Actor, in Object) (any, error) {
	orgID := Str(in["organizationId"])
	if _, e := a.RequireOrg(ctx, actor, orgID, "READ_ONLY"); e != nil {
		return nil, e
	}
	content := strings.TrimSpace(Str(in["message"]))
	if len(content) == 0 || len(content) > 10000 {
		return nil, Fail(400, "BAD_REQUEST", "Message must contain 1 to 10000 bytes")
	}
	id, e := a.nextDocumentNumber(ctx, "message")
	if e != nil {
		return nil, e
	}
	d := Object{"id": id, "organizationId": orgID, "userId": Str(actor.ID), "content": content, "createdAt": Now()}
	read := Object{"userId": Str(actor.ID), "organizationId": orgID, "lastMessageId": Num(id)}
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = a.saveAccountDocTx(ctx, tx, "message", id, d); e != nil {
		return nil, e
	}
	if e = a.saveAccountDocTx(ctx, tx, "message_read", orgID+":"+Str(actor.ID), read); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	d = numericDocument(d)
	d["user"] = shortUser(actor.Profile)
	a.Emit(ctx, "organization-message", Object{"organizationId": orgID, "message": d})
	return d, nil
}

func (a *App) getOrganizationMessages(ctx context.Context, actor *Actor, in Object) (any, error) {
	orgID := Str(in["organizationId"])
	if _, e := a.RequireOrg(ctx, actor, orgID, "READ_ONLY"); e != nil {
		return nil, e
	}
	messages, e := a.messagesInOrganization(ctx, orgID)
	if e != nil {
		return nil, e
	}
	if len(messages) > 30 {
		messages = messages[len(messages)-30:]
	}
	last, e := a.Doc(ctx, "message_read", orgID+":"+Str(actor.ID))
	if e != nil {
		return nil, e
	}
	out := []Object{}
	for _, m := range messages {
		id, e := accountID(m["userId"])
		if e != nil {
			return nil, e
		}
		p, e := a.Profile(ctx, id)
		if e != nil {
			if missingAccount(e) {
				p = Object{"id": Str(id), "name": "Deleted user", "email": ""}
			} else {
				return nil, e
			}
		}
		d := numericDocument(m)
		d["user"] = shortUser(p)
		d["isRead"] = Num(d["id"]) <= Num(last["lastMessageId"])
		out = append(out, d)
	}
	return out, nil
}
func (a *App) markOrganizationMessagesRead(ctx context.Context, actor *Actor, in Object) (any, error) {
	orgID := Str(in["organizationId"])
	if _, e := a.RequireOrg(ctx, actor, orgID, "READ_ONLY"); e != nil {
		return nil, e
	}
	messages, e := a.messagesInOrganization(ctx, orgID)
	if e != nil {
		return nil, e
	}
	if len(messages) == 0 {
		return nil, nil
	}
	d := Object{"userId": Str(actor.ID), "organizationId": orgID, "lastMessageId": Num(messages[len(messages)-1]["id"])}
	if e = a.SaveDoc(ctx, "message_read", orgID+":"+Str(actor.ID), d); e != nil {
		return nil, e
	}
	return d, nil
}
func (a *App) organizationNotifications(ctx context.Context, actor *Actor, _ Object) (any, error) {
	orgs, e := a.userOrganizations(ctx, Str(actor.ID))
	if e != nil {
		return nil, e
	}
	out := Object{}
	for _, org := range orgs {
		id := Str(org["id"])
		if _, e = a.RequireOrg(ctx, actor, id, "READ_ONLY"); e != nil {
			continue
		}
		messages, e := a.messagesInOrganization(ctx, id)
		if e != nil {
			return nil, e
		}
		last, e := a.Doc(ctx, "message_read", id+":"+Str(actor.ID))
		if e != nil {
			return nil, e
		}
		unread := len(messages) > 0 && Num(messages[len(messages)-1]["id"]) > Num(last["lastMessageId"])
		out[id] = Object{"hasUnreadMessages": unread}
	}
	return out, nil
}
