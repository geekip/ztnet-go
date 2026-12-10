// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/geekip/ztnet-go/internal/store"
)

func (a *App) RegisterAccounts() {
	a.Register("auth.register", true, "public", a.registerAccount)
	a.Register("auth.me", false, "authenticated", func(ctx context.Context, actor *Actor, _ Object) (any, error) {
		p, e := a.accountProfile(ctx, actor.ID)
		if e == nil {
			p["currentDeviceId"] = actor.Profile["currentDeviceId"]
		}
		return p, e
	})
	a.Register("auth.update", true, "authenticated", a.updateAccount)
	a.Register("auth.updateUserOptions", true, "authenticated", a.updateUserOptions)
	a.Register("auth.setZtApi", true, "authenticated", a.setCentralCredentials)
	a.Register("auth.deleteUserDevice", true, "authenticated", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		return a.InvalidateUserDevice(ctx, actor, in)
	})
	a.registerAccountAdmin()
	a.registerInvitations()
	a.registerRecovery()
	a.registerAPITokens()
	a.registerMFA()
}

func accountID(raw any) (int64, error) {
	id, e := strconv.ParseInt(Str(raw), 10, 64)
	if e != nil || id < 1 {
		return 0, Fail(400, "BAD_REQUEST", "Invalid user ID")
	}
	return id, nil
}
func accountEmail(raw any) (string, error) {
	s := strings.ToLower(strings.TrimSpace(Str(raw)))
	m, e := mail.ParseAddress(s)
	if e != nil || m.Address != s || len(s) > 254 || strings.ContainsAny(s, "\r\n") {
		return "", Fail(400, "BAD_REQUEST", "A valid email address is required")
	}
	return s, nil
}
func accountName(raw any, min int) (string, error) {
	s := strings.TrimSpace(Str(raw))
	if utf8.RuneCountInString(s) < min || utf8.RuneCountInString(s) > 40 {
		return "", Fail(400, "BAD_REQUEST", fmt.Sprintf("Name must contain %d to 40 characters", min))
	}
	return s, nil
}
func validRole(raw any) (string, error) {
	role := Str(raw)
	if RoleLevel(role) == 0 {
		return "", Fail(400, "BAD_REQUEST", "Invalid role")
	}
	return role, nil
}
func validPassword(password string) error {
	if len(password) < 12 || len(password) > 128 {
		return Fail(400, "BAD_REQUEST", "Password must contain 12 to 128 bytes")
	}
	return nil
}
func tokenDigest(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
func equalSecret(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
func optionalDate(v any) (any, error) {
	if v == nil || Str(v) == "" {
		return nil, nil
	}
	s := Str(v)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02"} {
		if d, e := time.Parse(layout, s); e == nil {
			return d.UTC().Format(time.RFC3339Nano), nil
		}
	}
	return nil, Fail(400, "BAD_REQUEST", "Invalid date")
}
func expired(raw any) bool {
	if raw == nil || Str(raw) == "" {
		return false
	}
	v, e := time.Parse(time.RFC3339Nano, Str(raw))
	return e != nil || !v.After(time.Now())
}
func shortUser(p Object) Object {
	return Object{"id": p["id"], "name": p["name"], "email": p["email"], "image": p["image"]}
}

func (a *App) findAccount(ctx context.Context, login string) (store.User, error) {
	login = strings.TrimSpace(login)
	if u, e := a.Store.FindUser(ctx, login); e == nil {
		return u, nil
	} else if !errors.Is(e, store.ErrNotFound) {
		return u, e
	}
	docs, e := a.Docs(ctx, "user")
	if e != nil {
		return store.User{}, e
	}
	for _, d := range docs {
		if strings.EqualFold(Str(d["email"]), login) {
			id, e := accountID(d["id"])
			if e != nil {
				return store.User{}, e
			}
			var u store.User
			e = a.SQL.QueryRowContext(ctx, "SELECT id,username FROM users WHERE id=?", id).Scan(&u.ID, &u.Username)
			return u, e
		}
	}
	return store.User{}, store.ErrNotFound
}

func (a *App) accountProfile(ctx context.Context, id int64) (Object, error) {
	p, e := a.Profile(ctx, id)
	if e != nil {
		return nil, e
	}
	uid := Str(id)
	orgs, e := a.Docs(ctx, "membership")
	if e != nil {
		return nil, e
	}
	members := []Object{}
	roles := []Object{}
	for _, m := range orgs {
		if Str(m["userId"]) != uid {
			continue
		}
		org, e := a.Doc(ctx, "organization", Str(m["organizationId"]))
		if e != nil {
			return nil, e
		}
		if len(org) > 0 {
			members = append(members, org)
			roles = append(roles, m)
		}
	}
	p["memberOfOrgs"] = members
	p["organizationRoles"] = roles
	if group := Str(p["userGroupId"]); group != "" {
		g, e := a.Doc(ctx, "user_group", group)
		if e != nil {
			return nil, e
		}
		p["userGroup"] = numericDocument(g)
	}
	devices, e := a.Docs(ctx, "device")
	if e != nil {
		return nil, e
	}
	mine := []Object{}
	for _, d := range devices {
		if Str(d["userId"]) == uid {
			x := Copy(d)
			delete(x, "sessionHash")
			delete(x, "sessionHashes")
			mine = append(mine, x)
		}
	}
	p["UserDevice"] = mine
	networks, e := a.Docs(ctx, "network")
	if e != nil {
		return nil, e
	}
	count := 0
	for _, n := range networks {
		if Str(n["authorId"]) == uid {
			count++
		}
	}
	p["_count"] = Object{"network": count}
	return p, nil
}

func numericDocument(doc Object) Object {
	out := Copy(doc)
	if n, e := strconv.ParseInt(Str(out["id"]), 10, 64); e == nil {
		out["id"] = n
	}
	return out
}
func (a *App) allAccountIDs(ctx context.Context) ([]int64, error) {
	rows, e := a.SQL.QueryContext(ctx, "SELECT id FROM users ORDER BY id")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if e := rows.Scan(&id); e != nil {
			return nil, e
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func (a *App) nextDocumentNumber(ctx context.Context, kind string) (string, error) {
	var id int64
	e := a.SQL.QueryRowContext(ctx, `INSERT INTO compat_documents(kind,id,data,updated_at)
 VALUES('sequence',?,json_object('value',(SELECT COALESCE(MAX(CAST(id AS INTEGER)),0)+1 FROM compat_documents WHERE kind=?)),?)
 ON CONFLICT(kind,id) DO UPDATE SET data=json_object('value',json_extract(compat_documents.data,'$.value')+1),updated_at=excluded.updated_at
 RETURNING json_extract(data,'$.value')`, kind, kind, Now()).Scan(&id)
	return Str(id), e
}

func (a *App) defaultGroup(ctx context.Context) (Object, error) {
	groups, e := a.Docs(ctx, "user_group")
	if e != nil {
		return nil, e
	}
	for _, g := range groups {
		if Bool(g["isDefault"]) {
			return g, nil
		}
	}
	return Object{}, nil
}

func (a *App) createAccount(ctx context.Context, email, password, name, role string, extra Object) (Object, error) {
	return a.createAccountWith(ctx, email, password, name, role, extra, nil)
}

func (a *App) createAccountWith(ctx context.Context, email, password, name, role string, extra Object, after func(*sql.Tx, store.User) error) (Object, error) {
	if _, e := a.findAccount(ctx, email); e == nil {
		return nil, Fail(409, "CONFLICT", "An account with this email already exists")
	} else if !errors.Is(e, store.ErrNotFound) {
		return nil, e
	}
	if e := validPassword(password); e != nil {
		return nil, e
	}
	username := email
	if len(username) > 64 {
		username = "user_" + ID()
	}
	doc := Merge(Object{"name": name, "email": email, "emailVerified": false, "createdAt": Now(), "lastLogin": nil, "options": DefaultUserOptions(), "twoFactorEnabled": false, "requestChangePassword": false}, extra)
	u, e := a.Store.CreateAccountAtomic(ctx, username, password, role, func(tx *sql.Tx, u store.User) error {
		if e := a.saveAccountDocTx(ctx, tx, "user", Str(u.ID), doc); e != nil {
			return e
		}
		if expiry := doc["expiresAt"]; expiry != nil {
			if _, e := tx.ExecContext(ctx, "UPDATE users SET expires_at=? WHERE id=?", expiry, u.ID); e != nil {
				return e
			}
		}
		if after != nil {
			return after(tx, u)
		}
		return nil
	})
	if errors.Is(e, store.ErrUserExists) {
		return nil, Fail(409, "CONFLICT", "An account with this email already exists")
	}
	if e != nil {
		return nil, e
	}
	return a.accountProfile(ctx, u.ID)
}

func (a *App) registerAccount(ctx context.Context, actor *Actor, in Object) (any, error) {
	email, e := accountEmail(in["email"])
	if e != nil {
		return nil, e
	}
	name, e := accountName(in["name"], 3)
	if e != nil {
		return nil, e
	}
	if e = a.accountLimit("register:"+email, 6, 15*time.Minute); e != nil {
		return nil, e
	}
	settings, e := a.Settings(ctx)
	if e != nil {
		return nil, e
	}
	ids, e := a.allAccountIDs(ctx)
	if e != nil {
		return nil, e
	}
	platformInvite, orgInvite := Object{}, Object{}
	if token := Str(in["token"]); token != "" {
		platformInvite, e = a.resolveInvitation(ctx, token, false)
		if e != nil {
			return nil, e
		}
		if !equalSecret(Str(platformInvite["secret"]), Str(in["ztnetInvitationCode"])) {
			return nil, Fail(400, "BAD_REQUEST", "Invalid invitation code")
		}
	}
	if token := Str(in["ztnetOrganizationToken"]); token != "" {
		orgInvite, e = a.resolveInvitation(ctx, token, true)
		if e != nil {
			return nil, e
		}
		if !strings.EqualFold(Str(orgInvite["email"]), email) {
			return nil, Fail(400, "BAD_REQUEST", "This invitation belongs to another email address")
		}
	}
	if len(ids) > 0 && !Bool(settings["enableRegistration"]) && len(platformInvite) == 0 && len(orgInvite) == 0 {
		return nil, Fail(403, "FORBIDDEN", "registration_disabled")
	}
	role := "USER"
	if len(ids) == 0 {
		role = "ADMIN"
	}
	extra := Object{}
	groupID := Str(platformInvite["groupId"])
	var group Object
	if groupID != "" {
		group, e = a.Doc(ctx, "user_group", groupID)
		if e != nil {
			return nil, e
		}
		if len(group) == 0 {
			return nil, Fail(400, "BAD_REQUEST", "Invitation user group no longer exists")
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
	p, e := a.createAccountWith(ctx, email, Str(in["password"]), name, role, extra, func(tx *sql.Tx, u store.User) error {
		if len(orgInvite) > 0 {
			if e := a.acceptOrganizationInvitationTx(ctx, tx, orgInvite, Str(u.ID)); e != nil {
				return e
			}
		}
		if len(platformInvite) > 0 {
			platformInvite["timesUsed"] = Num(platformInvite["timesUsed"]) + 1
			platformInvite["used"] = Num(platformInvite["timesUsed"]) >= Num(platformInvite["timesCanUse"])
			if e := a.saveAccountDocTx(ctx, tx, "invitation", Str(platformInvite["id"]), platformInvite); e != nil {
				return e
			}
		}
		return nil
	})
	if e != nil {
		return nil, e
	}

	id, _ := accountID(p["id"])
	p, e = a.accountProfile(ctx, id)
	if e != nil {
		return nil, e
	}
	a.Record(ctx, &Actor{ID: id, Username: email, Role: role, Profile: p}, "auth.register", Str(id), "")
	a.notifyAccountRegistration(ctx, p)
	if len(orgInvite) > 0 {
		orgID := Str(orgInvite["organizationId"])
		registered := &Actor{ID: id, Username: email, Role: role, Profile: p}
		a.Record(ctx, registered, "organization.invitation.accepted", Str(id), orgID)
		a.notifyOrganizationChange(ctx, registered, "USER_ADDED", orgID, Str(id), Object{"newRole": orgInvite["role"]})
	}
	return Object{"user": p}, nil
}

func (a *App) AuthenticateAccount(ctx context.Context, login, password, totp, recovery string) (*Actor, error) {
	if a.oauthExclusive(ctx) {
		return nil, Fail(403, "FORBIDDEN", "third-party-identity-provider-enabled")
	}
	u, e := a.findAccount(ctx, login)
	if e != nil {
		_, _ = a.Store.Authenticate(ctx, "!missing-account", password)
		return nil, Fail(401, "UNAUTHORIZED", "incorrect-username-password")
	}
	doc, e := a.Doc(ctx, "user", Str(u.ID))
	if e != nil {
		return nil, e
	}
	if Bool(doc["oauthOnly"]) {
		return nil, Fail(401, "UNAUTHORIZED", "incorrect-username-password")
	}
	if _, e = a.Store.Authenticate(ctx, u.Username, password); e != nil {
		return nil, Fail(401, "UNAUTHORIZED", "incorrect-username-password")
	}
	actor, e := a.UserActor(ctx, u.ID)
	if e != nil {
		return nil, e
	}
	if Bool(actor.Profile["twoFactorEnabled"]) {
		if totp == "" && recovery == "" {
			return nil, Fail(401, "UNAUTHORIZED", "second-factor-required")
		}
		if e = a.verifySecondFactor(ctx, actor.ID, totp, recovery); e != nil {
			return nil, e
		}
	}
	return actor, nil
}

func (a *App) updateAccount(ctx context.Context, actor *Actor, in Object) (any, error) {
	doc, e := a.Doc(ctx, "user", Str(actor.ID))
	if e != nil {
		return nil, e
	}
	patch := Object{}
	if v, ok := in["name"]; ok {
		patch["name"], e = accountName(v, 1)
		if e != nil {
			return nil, e
		}
	}
	if v, ok := in["email"]; ok {
		email, e := accountEmail(v)
		if e != nil {
			return nil, e
		}
		if !strings.EqualFold(email, Str(actor.Profile["email"])) {
			if u, e := a.findAccount(ctx, email); e == nil && u.ID != actor.ID {
				return nil, Fail(409, "CONFLICT", "An account with this email already exists")
			} else if e != nil && !errors.Is(e, store.ErrNotFound) {
				return nil, e
			}
			patch["email"] = email
			patch["emailVerified"] = false
		}
	}
	if password := Str(in["newPassword"]); password != "" {
		if password != Str(in["repeatNewPassword"]) {
			return nil, Fail(400, "BAD_REQUEST", "Passwords do not match")
		}
		if e = validPassword(password); e != nil {
			return nil, e
		}
		if Bool(doc["oauthOnly"]) {
			return nil, Fail(400, "BAD_REQUEST", "Set a password using a verified password reset link")
		}
		if e = a.Store.ChangePassword(ctx, actor.ID, Str(in["password"]), password); e != nil {
			if errors.Is(e, store.ErrInvalidCredentials) {
				return nil, Fail(400, "BAD_REQUEST", "incorrect-password")
			}
			return nil, e
		}
		patch["requestChangePassword"] = false
	}
	patch["updatedAt"] = Now()
	if e = a.SaveDoc(ctx, "user", Str(actor.ID), Merge(doc, patch)); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "auth.update", Str(actor.ID), "")
	return a.accountProfile(ctx, actor.ID)
}

func (a *App) updateUserOptions(ctx context.Context, actor *Actor, in Object) (any, error) {
	doc, e := a.Doc(ctx, "user", Str(actor.ID))
	if e != nil {
		return nil, e
	}
	options := Merge(DefaultUserOptions(), Obj(doc["options"]))
	allowed := map[string]bool{}
	for _, k := range []string{"useNotationColorAsBg", "showNotationMarkerInTableRow", "deAuthorizeWarning", "addMemberIdAsName", "renameNodeGlobally", "newDeviceNotification", "deviceIpChangeNotification", "apiRateLimitNotification", "failedLoginNotification"} {
		allowed[k] = true
	}
	for k, v := range in {
		if !allowed[k] {
			return nil, Fail(400, "BAD_REQUEST", "Unknown account option: "+k)
		}
		b, ok := v.(bool)
		if !ok {
			return nil, Fail(400, "BAD_REQUEST", "Account options must be boolean")
		}
		options[k] = b
	}
	doc["options"] = options
	if e = a.SaveDoc(ctx, "user", Str(actor.ID), doc); e != nil {
		return nil, e
	}
	return a.accountProfile(ctx, actor.ID)
}

func (a *App) setCentralCredentials(ctx context.Context, actor *Actor, in Object) (any, error) {
	doc, e := a.Doc(ctx, "user", Str(actor.ID))
	if e != nil {
		return nil, e
	}
	old := Copy(doc)
	options := Merge(DefaultUserOptions(), Obj(doc["options"]))
	if raw, ok := in["ztCentralApiKey"]; ok {
		if len(Str(raw)) > 4096 {
			return nil, Fail(400, "BAD_REQUEST", "API key is too long")
		}
		options["ztCentralApiKey"] = strings.TrimSpace(Str(raw))
	}
	if raw, ok := in["ztCentralApiUrl"]; ok {
		base := strings.TrimSpace(Str(raw))
		if base == "" {
			base = "https://api.zerotier.com/api/v1"
		}
		u, e := url.Parse(base)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(base) > 2048 {
			return nil, Fail(400, "BAD_REQUEST", "Central API URL must be HTTPS without credentials, query or fragment")
		}
		options["ztCentralApiUrl"] = base
	}
	doc["options"] = options
	if e = a.SaveDoc(ctx, "user", Str(actor.ID), doc); e != nil {
		return nil, e
	}
	if Str(options["ztCentralApiKey"]) != "" {
		if _, e = a.centralRequest(ctx, actor, "GET", "/status", nil); e != nil {
			_ = a.SaveDoc(ctx, "user", Str(actor.ID), old)
			return nil, e
		}
	}
	return Object{"status": "success"}, nil
}

func (a *App) accountLimit(key string, max int, window time.Duration) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.attempts == nil {
		a.attempts = map[string]loginAttempt{}
	}
	now := time.Now()
	for k, v := range a.attempts {
		if now.Sub(v.Started) > window {
			delete(a.attempts, k)
		}
	}
	key = "account:" + tokenDigest(key)
	v := a.attempts[key]
	if v.Count >= max || v.Count == 0 && len(a.attempts) > 10000 {
		return Fail(429, "TOO_MANY_REQUESTS", "Too many attempts; try again later")
	}
	if v.Count == 0 {
		v.Started = now
	}
	v.Count++
	a.attempts[key] = v
	return nil
}

func (a *App) InvalidateUserDevice(ctx context.Context, actor *Actor, in Object) (Object, error) {
	id := Str(in["deviceId"])
	if id == "" {
		id = Str(in["id"])
	}
	d, e := a.Doc(ctx, "device", id)
	if e != nil {
		return nil, e
	}
	if len(d) == 0 || Str(d["userId"]) != Str(actor.ID) {
		return nil, Fail(404, "NOT_FOUND", "Device not found")
	}
	hashes := Strings(d["sessionHashes"])
	if h := Str(d["sessionHash"]); h != "" {
		hashes = append(hashes, h)
	}
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	for _, hash := range hashes {
		if _, e = tx.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash=? AND user_id=?", hash, actor.ID); e != nil {
			return nil, e
		}
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM compat_documents WHERE kind='device' AND id=?", id); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}

	return Object{"success": true}, nil
}

func missingAccount(err error) bool {
	return errors.Is(err, store.ErrNotFound) || errors.Is(err, sql.ErrNoRows)
}
