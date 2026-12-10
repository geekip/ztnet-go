// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/geekip/ztnet-go/internal/store"
)

func (a *App) registerInvitations() {
	a.Register("admin.generateInviteLink", true, "admin", a.generateInviteLink)
	a.Register("admin.getInvitationLink", false, "admin", func(ctx context.Context, actor *Actor, _ Object) (any, error) {
		docs, e := a.Docs(ctx, "invitation")
		if e != nil {
			return nil, e
		}
		out := []Object{}
		for _, d := range docs {
			if Str(d["invitedById"]) != Str(actor.ID) || Str(d["organizationId"]) != "" {
				continue
			}
			x := numericDocument(d)
			x["groupName"] = nil
			if g := Str(d["groupId"]); g != "" {
				group, e := a.Doc(ctx, "user_group", g)
				if e != nil {
					return nil, e
				}
				x["groupName"] = group["name"]
			}
			out = append(out, x)
		}
		return out, nil
	})
	a.Register("admin.deleteInvitationLink", true, "admin", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		id := Str(in["id"])
		d, e := a.Doc(ctx, "invitation", id)
		if e != nil {
			return nil, e
		}
		if len(d) == 0 || Str(d["invitedById"]) != Str(actor.ID) || Str(d["organizationId"]) != "" {
			return nil, Fail(404, "NOT_FOUND", "Invitation not found")
		}
		if e = a.DeleteDoc(ctx, "invitation", id); e != nil {
			return nil, e
		}
		return numericDocument(d), nil
	})
	a.Register("organization.inviteUserByMail", true, "authenticated", a.inviteOrganizationUser)
	a.Register("organization.resendInvite", true, "authenticated", a.resendOrganizationInvite)
	a.Register("organization.getInvites", false, "authenticated", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		orgID := Str(in["organizationId"])
		if _, e := a.RequireOrg(ctx, actor, orgID, "ADMIN"); e != nil {
			return nil, e
		}
		return a.organizationInvites(ctx, orgID)
	})
	a.Register("organization.deleteInvite", true, "authenticated", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		orgID := Str(in["organizationId"])
		if _, e := a.RequireOrg(ctx, actor, orgID, "ADMIN"); e != nil {
			return nil, e
		}
		d, e := a.organizationInviteByID(ctx, orgID, Str(in["invitationId"]))
		if e != nil {
			return nil, e
		}
		if e = a.DeleteDoc(ctx, "invitation", Str(d["id"])); e != nil {
			return nil, e
		}
		return Object{"count": 1}, nil
	})
	// The upstream query consumes a bearer invitation. Serialize this unusual
	// query explicitly; ordinary mutations are serialized by the HTTP dispatcher.
	a.Register("organization.preValidateUserInvite", false, "public", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		a.WriteMu.Lock()
		defer a.WriteMu.Unlock()
		return a.preValidateInvite(ctx, actor, in)
	})
}

func (a *App) baseURL() string { return strings.TrimRight(a.Config.PublicURL, "/") }
func (a *App) requirePublicURL() error {
	u, e := url.Parse(a.Config.PublicURL)
	if e != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return Fail(400, "BAD_REQUEST", "Set http.public_url to the application's external origin before generating email links")
	}
	return nil
}

func (a *App) generateInviteLink(ctx context.Context, actor *Actor, in Object) (any, error) {
	minutes := Num(in["expireTime"])
	uses := Num(in["timesCanUse"])
	if uses == 0 {
		uses = 1
	}
	if minutes <= 0 || minutes > 5256000 || math.Trunc(minutes) != minutes || uses < 1 || uses > 1000000 || math.Trunc(uses) != uses {
		return nil, Fail(400, "BAD_REQUEST", "Invalid invitation lifetime or use count")
	}
	secret := Str(in["secret"])
	if len(secret) > 128 {
		return nil, Fail(400, "BAD_REQUEST", "Invitation code is too long")
	}
	group := Str(in["groupId"])
	if group != "" && group != "none" {
		g, e := a.Doc(ctx, "user_group", group)
		if e != nil {
			return nil, e
		}
		if len(g) == 0 {
			return nil, Fail(400, "BAD_REQUEST", "User group not found")
		}
	} else {
		group = ""
	}
	id, e := a.nextDocumentNumber(ctx, "invitation")
	if e != nil {
		return nil, e
	}
	token := ID() + ID()
	d := Object{"id": id, "token": token, "url": a.baseURL() + "/locale-redirect?invite=" + url.QueryEscape(token), "secret": secret, "groupId": group, "used": false, "timesCanUse": uses, "timesUsed": 0, "expiresAt": time.Now().Add(time.Duration(minutes) * time.Minute).UTC().Format(time.RFC3339Nano), "invitedById": Str(actor.ID), "createdAt": Now(), "role": "USER", "organizationId": ""}
	if e = a.SaveDoc(ctx, "invitation", id, d); e != nil {
		return nil, e
	}
	return token, nil
}

func (a *App) resolveInvitation(ctx context.Context, token string, organization bool) (Object, error) {
	if len(token) < 32 || len(token) > 1024 {
		return nil, Fail(400, "BAD_REQUEST", "Invalid or expired invitation")
	}
	docs, e := a.Docs(ctx, "invitation")
	if e != nil {
		return nil, e
	}
	for _, d := range docs {
		if !equalSecret(Str(d["token"]), token) {
			continue
		}
		if (Str(d["organizationId"]) != "") != organization || Bool(d["used"]) || expired(d["expiresAt"]) || Num(d["timesUsed"]) >= Num(d["timesCanUse"]) {
			break
		}
		if organization {
			org, e := a.Doc(ctx, "organization", Str(d["organizationId"]))
			if e != nil {
				return nil, e
			}
			if len(org) == 0 || !Bool(org["isActive"]) {
				break
			}
		}
		return d, nil
	}
	return nil, Fail(400, "BAD_REQUEST", "Invalid or expired invitation")
}

func (a *App) acceptOrganizationInvitation(ctx context.Context, invite Object, userID string) error {
	m, e := a.Doc(ctx, "membership", Str(invite["organizationId"])+":"+userID)
	if e != nil {
		return e
	}
	if len(m) > 0 {
		return Fail(409, "CONFLICT", "User is already a member of this organization")
	}
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = a.acceptOrganizationInvitationTx(ctx, tx, invite, userID); e != nil {
		return e
	}
	return tx.Commit()
}
func (a *App) acceptOrganizationInvitationTx(ctx context.Context, tx *sql.Tx, invite Object, userID string) error {
	orgID := Str(invite["organizationId"])
	role, e := validRole(invite["role"])
	if e != nil {
		return e
	}
	result, e := tx.ExecContext(ctx, "DELETE FROM compat_documents WHERE kind='invitation' AND id=?", Str(invite["id"]))
	if e != nil {
		return e
	}
	n, e := result.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return Fail(400, "BAD_REQUEST", "Invitation has already been consumed")
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM compat_documents WHERE kind='invitation' AND json_extract(data,'$.organizationId')=? AND lower(json_extract(data,'$.email'))=?", orgID, strings.ToLower(Str(invite["email"]))); e != nil {
		return e
	}
	return a.saveAccountDocTx(ctx, tx, "membership", orgID+":"+userID, Object{"organizationId": orgID, "userId": userID, "role": role})
}

func (a *App) preValidateInvite(ctx context.Context, _ *Actor, in Object) (any, error) {
	token := Str(in["token"])
	if e := a.accountLimit("invite:"+token, 50, 10*time.Minute); e != nil {
		return nil, e
	}
	d, e := a.resolveInvitation(ctx, token, true)
	if e != nil {
		return nil, e
	}
	u, e := a.findAccount(ctx, Str(d["email"]))
	if errors.Is(e, store.ErrNotFound) {
		return Object{}, nil
	}
	if e != nil {
		return nil, e
	}
	if e = a.acceptOrganizationInvitation(ctx, d, Str(u.ID)); e != nil {
		return nil, e
	}
	return Object{"organizationId": d["organizationId"]}, nil
}

func (a *App) organizationInviteByID(ctx context.Context, orgID, id string) (Object, error) {
	docs, e := a.Docs(ctx, "invitation")
	if e != nil {
		return nil, e
	}
	for _, d := range docs {
		if Str(d["organizationId"]) == orgID && (Str(d["orgInvitationId"]) == id || Str(d["id"]) == id) {
			return d, nil
		}
	}
	return nil, Fail(404, "NOT_FOUND", "Invitation not found")
}
func (a *App) organizationInvites(ctx context.Context, orgID string) ([]Object, error) {
	docs, e := a.Docs(ctx, "invitation")
	if e != nil {
		return nil, e
	}
	out := []Object{}
	for _, d := range docs {
		if Str(d["organizationId"]) != orgID {
			continue
		}
		sent, _ := time.Parse(time.RFC3339Nano, Str(d["mailSentAt"]))
		out = append(out, Object{"id": d["orgInvitationId"], "organizationId": orgID, "invitationId": Num(d["id"]), "invitation": numericDocument(d), "hasExpired": expired(d["expiresAt"]), "resendable": time.Since(sent) >= time.Minute, "tokenUrl": d["url"]})
	}
	return out, nil
}

func (a *App) inviteOrganizationUser(ctx context.Context, actor *Actor, in Object) (any, error) {
	if e := a.requirePublicURL(); e != nil {
		return nil, e
	}
	orgID := Str(in["organizationId"])
	org, e := a.RequireOrg(ctx, actor, orgID, "ADMIN")
	if e != nil {
		return nil, e
	}
	email, e := accountEmail(in["email"])
	if e != nil {
		return nil, e
	}
	role, e := validRole(in["role"])
	if e != nil {
		return nil, e
	}
	if u, e := a.findAccount(ctx, email); e == nil {
		m, e := a.Doc(ctx, "membership", orgID+":"+Str(u.ID))
		if e != nil {
			return nil, e
		}
		if len(m) > 0 {
			return nil, Fail(409, "CONFLICT", "User is already a member of this organization")
		}
	} else if !missingAccount(e) {
		return nil, e
	}
	invites, e := a.Docs(ctx, "invitation")
	if e != nil {
		return nil, e
	}
	for _, d := range invites {
		if Str(d["organizationId"]) == orgID && strings.EqualFold(Str(d["email"]), email) && !expired(d["expiresAt"]) {
			return nil, Fail(409, "CONFLICT", "User already has a pending invitation")
		}
	}
	id, e := a.nextDocumentNumber(ctx, "invitation")
	if e != nil {
		return nil, e
	}
	token := ID() + ID()
	link := a.baseURL() + "/locale-redirect?organizationInvite=" + url.QueryEscape(token)
	d := Object{"id": id, "orgInvitationId": ID(), "organizationId": orgID, "token": token, "email": email, "url": link, "timesCanUse": 1, "timesUsed": 0, "used": false, "invitedById": Str(actor.ID), "expiresAt": time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339Nano), "createdAt": Now(), "mailSentAt": nil, "role": role}
	if e = a.SaveDoc(ctx, "invitation", id, d); e != nil {
		return nil, e
	}
	if e = a.SendTemplate(ctx, email, "InviteOrganization", Object{"toEmail": email, "fromAdmin": actor.Profile["name"], "fromOrganization": org["orgName"], "invitationLink": link}); e != nil {
		return nil, e
	}
	d["mailSentAt"] = Now()
	if e = a.SaveDoc(ctx, "invitation", id, d); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "organization.inviteUserByMail", email, orgID)
	return Object{"invitationLink": link, "encryptedToken": token}, nil
}

func (a *App) resendOrganizationInvite(ctx context.Context, actor *Actor, in Object) (any, error) {
	if e := a.requirePublicURL(); e != nil {
		return nil, e
	}
	orgID := Str(in["organizationId"])
	org, e := a.RequireOrg(ctx, actor, orgID, "ADMIN")
	if e != nil {
		return nil, e
	}
	d, e := a.organizationInviteByID(ctx, orgID, Str(in["invitationId"]))
	if e != nil {
		return nil, e
	}
	if expired(d["expiresAt"]) {
		return nil, Fail(400, "BAD_REQUEST", "Invitation has expired; create a new invitation")
	}
	if sent, e := time.Parse(time.RFC3339Nano, Str(d["mailSentAt"])); e == nil && time.Since(sent) < time.Minute {
		return nil, Fail(429, "TOO_MANY_REQUESTS", "Wait one minute before resending")
	}
	if e = a.SendTemplate(ctx, Str(d["email"]), "InviteOrganization", Object{"toEmail": d["email"], "fromAdmin": actor.Profile["name"], "fromOrganization": org["orgName"], "invitationLink": d["url"]}); e != nil {
		return nil, e
	}
	d["mailSentAt"] = Now()
	if e = a.SaveDoc(ctx, "invitation", Str(d["id"]), d); e != nil {
		return nil, e
	}
	return Object{"success": true, "message": "Invitation resent successfully."}, nil
}
