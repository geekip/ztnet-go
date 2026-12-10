// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"strconv"
	"strings"
	"time"
)

func (a *App) registerAPITokens() {
	a.Register("auth.getApiToken", false, "authenticated", func(ctx context.Context, actor *Actor, _ Object) (any, error) {
		docs, e := a.Docs(ctx, "api_token")
		if e != nil {
			return nil, e
		}
		out := []Object{}
		for _, d := range docs {
			if Str(d["userId"]) == Str(actor.ID) {
				x := Copy(d)
				delete(x, "tokenHash")
				x["isActive"] = Bool(d["isActive"]) && !expired(d["expiresAt"])
				out = append(out, x)
			}
		}
		return out, nil
	})
	a.Register("auth.addApiToken", true, "authenticated", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		name := strings.TrimSpace(Str(in["name"]))
		if len(name) < 3 || len(name) > 50 {
			return nil, Fail(400, "BAD_REQUEST", "Token name must contain 3 to 50 characters")
		}
		scopes := Strings(in["apiAuthorizationType"])
		if len(scopes) == 0 || len(scopes) > 2 {
			return nil, Fail(400, "BAD_REQUEST", "Choose PERSONAL and/or ORGANIZATION authorization")
		}
		seen := map[string]bool{}
		for _, s := range scopes {
			if s != "PERSONAL" && s != "ORGANIZATION" || seen[s] {
				return nil, Fail(400, "BAD_REQUEST", "Invalid API authorization scope")
			}
			seen[s] = true
		}
		var expiry any
		days := Str(in["daysToExpire"])
		if days != "" && days != "never" {
			n, e := strconv.Atoi(days)
			if e != nil || n < 1 || n > 36500 {
				return nil, Fail(400, "BAD_REQUEST", "Token expiry must be positive days or never")
			}
			expiry = time.Now().Add(time.Duration(n) * 24 * time.Hour).UTC().Format(time.RFC3339Nano)
		}
		raw := "ztg_" + ID() + ID()
		id := ID()
		d := Object{"id": id, "name": name, "tokenHash": tokenDigest(raw), "userId": Str(actor.ID), "apiAuthorizationType": scopes, "createdAt": Now(), "expiresAt": expiry, "isActive": true}
		if e := a.SaveDoc(ctx, "api_token", id, d); e != nil {
			return nil, e
		}
		delete(d, "tokenHash")
		d["token"] = raw
		a.Record(ctx, actor, "auth.addApiToken", id, "")
		return d, nil
	})
	a.Register("auth.deleteApiToken", true, "authenticated", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		id := Str(in["id"])
		d, e := a.Doc(ctx, "api_token", id)
		if e != nil {
			return nil, e
		}
		if len(d) == 0 || Str(d["userId"]) != Str(actor.ID) {
			return nil, Fail(404, "NOT_FOUND", "API token not found")
		}
		if e = a.DeleteDoc(ctx, "api_token", id); e != nil {
			return nil, e
		}
		a.Record(ctx, actor, "auth.deleteApiToken", id, "")
		return Object{"success": true}, nil
	})
}

// AuthenticateAPIToken returns current account authorization, never the role
// captured when the token was minted. Callers must also check the token scopes.
func (a *App) AuthenticateAPIToken(ctx context.Context, raw string) (*Actor, error) {
	if len(raw) < 32 || len(raw) > 256 {
		return nil, Fail(401, "UNAUTHORIZED", "Invalid API token")
	}
	docs, e := a.Docs(ctx, "api_token")
	if e != nil {
		return nil, e
	}
	digest := tokenDigest(raw)
	for _, d := range docs {
		if !equalSecret(Str(d["tokenHash"]), digest) {
			continue
		}
		if !Bool(d["isActive"]) || expired(d["expiresAt"]) {
			break
		}
		id, e := accountID(d["userId"])
		if e != nil {
			return nil, e
		}
		actor, e := a.UserActor(ctx, id)
		if e != nil {
			return nil, e
		}
		actor.Profile["apiAuthorizationType"] = Strings(d["apiAuthorizationType"])
		actor.Profile["apiTokenId"] = d["id"]
		return actor, nil
	}
	return nil, Fail(401, "UNAUTHORIZED", "Invalid API token")
}
