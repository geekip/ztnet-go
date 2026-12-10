// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

func Str(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	return fmt.Sprint(v)
}
func Num(v any) float64 { n, _ := strconv.ParseFloat(Str(v), 64); return n }
func Bool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	s := strings.ToLower(Str(v))
	return s == "true" || s == "1"
}
func Obj(v any) Object {
	if m, ok := v.(map[string]any); ok && m != nil {
		return m
	}
	return Object{}
}
func Arr(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case []Object:
		r := make([]any, len(x))
		for i, v := range x {
			r[i] = v
		}
		return r
	case []string:
		r := make([]any, len(x))
		for i, v := range x {
			r[i] = v
		}
		return r
	}
	return []any{}
}
func Strings(v any) []string {
	out := []string{}
	for _, x := range Arr(v) {
		out = append(out, Str(x))
	}
	return out
}
func Copy(m Object) Object {
	r := Object{}
	for k, v := range m {
		r[k] = v
	}
	return r
}
func Merge(ms ...Object) Object {
	r := Object{}
	for _, m := range ms {
		for k, v := range m {
			r[k] = v
		}
	}
	return r
}
func ID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (a *App) Doc(ctx context.Context, kind, id string) (Object, error) {
	var raw string
	err := a.SQL.QueryRowContext(ctx, "SELECT data FROM compat_documents WHERE kind=? AND id=?", kind, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Object{}, nil
	}
	if err != nil {
		return nil, err
	}
	var obj Object
	err = json.Unmarshal([]byte(raw), &obj)
	if err != nil {
		return nil, err
	}
	if obj == nil {
		obj = Object{}
	}
	return a.transformSecrets(obj, false)
}
func (a *App) Docs(ctx context.Context, kind string) ([]Object, error) {
	rows, err := a.SQL.QueryContext(ctx, "SELECT data FROM compat_documents WHERE kind=? ORDER BY id", kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Object{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var o Object
		if err := json.Unmarshal([]byte(raw), &o); err != nil {
			return nil, err
		}
		result = append(result, o)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i, o := range result {
		decoded, err := a.transformSecrets(o, false)
		if err != nil {
			return nil, err
		}
		result[i] = decoded
	}
	return result, nil
}
func (a *App) SaveDoc(ctx context.Context, kind, id string, obj Object) error {
	if kind == "" || id == "" {
		return errors.New("document kind and id are required")
	}
	o, err := a.transformSecrets(obj, true)
	if err != nil {
		return err
	}
	if _, ok := o["id"]; !ok {
		o["id"] = id
	}
	raw, err := json.Marshal(o)
	if err != nil {
		return err
	}
	_, err = a.SQL.ExecContext(ctx, "INSERT INTO compat_documents(kind,id,data,updated_at) VALUES(?,?,?,?) ON CONFLICT(kind,id) DO UPDATE SET data=excluded.data,updated_at=excluded.updated_at", kind, id, string(raw), Now())
	return err
}
func (a *App) PatchDoc(ctx context.Context, kind, id string, patch Object) error {
	doc, err := a.Doc(ctx, kind, id)
	if err != nil {
		return err
	}
	return a.SaveDoc(ctx, kind, id, Merge(doc, patch))
}
func (a *App) DeleteDoc(ctx context.Context, kind, id string) error {
	_, err := a.SQL.ExecContext(ctx, "DELETE FROM compat_documents WHERE kind=? AND id=?", kind, id)
	return err
}

func DefaultUserOptions() Object {
	return Object{
		"useNotationColorAsBg": false, "showNotationMarkerInTableRow": true, "ztCentralApiKey": "", "ztCentralApiUrl": "https://api.zerotier.com/api/v1",
		"deAuthorizeWarning": false, "addMemberIdAsName": false, "renameNodeGlobally": false, "newDeviceNotification": true, "deviceIpChangeNotification": true, "apiRateLimitNotification": true, "failedLoginNotification": true,
	}
}

func (a *App) Profile(ctx context.Context, id int64) (Object, error) {
	var username, role, created, updated string
	var active bool
	var expires sql.NullString
	err := a.SQL.QueryRowContext(ctx, "SELECT username,role,active,expires_at,created_at,updated_at FROM users WHERE id=?", id).Scan(&username, &role, &active, &expires, &created, &updated)
	if err != nil {
		return nil, err
	}
	doc, err := a.Doc(ctx, "user", Str(id))
	if err != nil {
		return nil, err
	}
	profile := Merge(Object{"name": username, "email": username, "emailVerified": false, "image": nil, "firstTime": false, "twoFactorEnabled": false, "requestChangePassword": false, "createdAt": created, "updatedAt": updated, "lastLogin": nil, "lastseen": nil, "online": false, "expiresAt": nil, "userGroup": nil, "userGroupId": nil, "UserDevice": []any{}, "accounts": []any{}, "memberOfOrgs": []any{}, "organizationRoles": []any{}}, doc)
	profile["id"] = Str(id)
	profile["username"] = username
	profile["role"] = role
	profile["isActive"] = active
	if expires.Valid && expires.String != "" {
		profile["expiresAt"] = expires.String
	} else {
		profile["expiresAt"] = nil
	}
	options := Merge(DefaultUserOptions(), Obj(profile["options"]))
	options["hasZtCentralApiKey"] = Str(options["ztCentralApiKey"]) != ""
	options["ztCentralApiKey"] = ""
	delete(options, "localControllerSecret")
	profile["options"] = options
	for _, k := range []string{"hash", "password", "passwordHash", "password_salt", "password_hash", "twoFactorSecret", "twoFactorRecoveryCodes", "tempPassword", "oauthTokens"} {
		delete(profile, k)
	}
	return profile, nil
}

func (a *App) UserActor(ctx context.Context, id int64) (*Actor, error) {
	p, err := a.Profile(ctx, id)
	if err != nil {
		return nil, err
	}
	if !Bool(p["isActive"]) {
		return nil, Fail(403, "FORBIDDEN", "This account is disabled")
	}
	if expired(p["expiresAt"]) {
		return nil, Fail(403, "FORBIDDEN", "This account has expired")
	}
	if groupID := Str(p["userGroupId"]); groupID != "" {
		group, e := a.Doc(ctx, "user_group", groupID)
		if e != nil {
			return nil, e
		}
		if len(group) > 0 {
			p["userGroup"] = numericDocument(group)
			if Str(p["role"]) != "ADMIN" && expired(group["expiresAt"]) {
				return nil, Fail(403, "FORBIDDEN", "This account's user group has expired")
			}
		}
	}
	return &Actor{ID: id, Username: Str(p["username"]), Role: Str(p["role"]), Profile: p}, nil
}

func RoleLevel(role string) int {
	switch role {
	case "READ_ONLY":
		return 1
	case "USER":
		return 2
	case "MODERATOR":
		return 3
	case "ADMIN":
		return 4
	}
	return 0
}
func (a *App) Record(ctx context.Context, actor *Actor, action, target, orgID string) {
	if actor == nil {
		return
	}
	if err := a.Store.AddAudit(ctx, actor.Username, action, target, orgID); err != nil {
		slog.Error("audit write after completed operation", "action", action, "target", target, "error", err)
	}
}
