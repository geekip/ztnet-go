// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/geekip/ztnet-go/internal/store"
)

func (a *App) registerRecovery() {
	a.Register("auth.validateResetPasswordToken", false, "public", func(ctx context.Context, _ *Actor, in Object) (any, error) {
		_, p, e := a.resolveRecoveryToken(ctx, Str(in["token"]), "password")
		if e != nil {
			return Object{"error": "invalid-token"}, nil
		}
		return Object{"email": p["email"]}, nil
	})
	a.Register("auth.passwordResetLink", true, "public", func(ctx context.Context, _ *Actor, in Object) (any, error) {
		return a.requestRecoveryLink(ctx, in, "password")
	})
	a.Register("auth.changePasswordFromJwt", true, "public", a.changePasswordFromToken)
	a.Register("auth.sendVerificationEmail", true, "authenticated", a.sendVerification)
	a.Register("auth.validateEmailVerificationToken", false, "public", func(ctx context.Context, _ *Actor, in Object) (any, error) {
		a.WriteMu.Lock()
		defer a.WriteMu.Unlock()
		return a.verifyEmailToken(ctx, in)
	})
}

func (a *App) newRecoveryToken(ctx context.Context, userID int64, email, purpose string) (string, error) {
	raw := ID() + ID()
	d := Object{"userId": Str(userID), "email": strings.ToLower(email), "purpose": purpose, "createdAt": Now(), "expiresAt": time.Now().Add(15 * time.Minute).UTC().Format(time.RFC3339Nano)}
	if e := a.SaveDoc(ctx, "recovery_token", tokenDigest(raw), d); e != nil {
		return "", e
	}
	return raw, nil
}
func (a *App) resolveRecoveryToken(ctx context.Context, raw, purpose string) (Object, Object, error) {
	invalid := Fail(400, "BAD_REQUEST", "invalid-token")
	if len(raw) < 32 || len(raw) > 1024 {
		return nil, nil, invalid
	}
	d, e := a.Doc(ctx, "recovery_token", tokenDigest(raw))
	if e != nil {
		return nil, nil, e
	}
	if len(d) == 0 || Str(d["purpose"]) != purpose || expired(d["expiresAt"]) {
		return nil, nil, invalid
	}
	id, e := accountID(d["userId"])
	if e != nil {
		return nil, nil, invalid
	}
	p, e := a.Profile(ctx, id)
	if e != nil {
		return nil, nil, invalid
	}
	if !strings.EqualFold(Str(d["email"]), Str(p["email"])) || !Bool(p["isActive"]) {
		return nil, nil, invalid
	}
	return d, p, nil
}
func (a *App) revokeRecoveryTokens(ctx context.Context, id int64, purpose string) error {
	_, e := a.SQL.ExecContext(ctx, "DELETE FROM compat_documents WHERE kind='recovery_token' AND json_extract(data,'$.userId')=? AND json_extract(data,'$.purpose')=?", Str(id), purpose)
	return e
}

func (a *App) requestRecoveryLink(ctx context.Context, in Object, purpose string) (any, error) {
	if e := a.requirePublicURL(); e != nil {
		return nil, e
	}
	email, e := accountEmail(in["email"])
	if e != nil {
		return nil, e
	}
	if e = a.accountLimit("recovery:"+purpose+":"+email, 3, 10*time.Minute); e != nil {
		return nil, e
	}
	result := Object{"message": "If the email exists, a reset link has been sent."}
	u, e := a.findAccount(ctx, email)
	if errors.Is(e, store.ErrNotFound) {
		return result, nil
	}
	if e != nil {
		return nil, e
	}
	p, e := a.Profile(ctx, u.ID)
	if e != nil {
		return nil, e
	}
	if !Bool(p["isActive"]) || purpose == "mfa" && !Bool(p["twoFactorEnabled"]) {
		return result, nil
	}
	raw, e := a.newRecoveryToken(ctx, u.ID, email, purpose)
	if e != nil {
		return nil, e
	}
	path := "/auth/forgotPassword/reset"
	if purpose == "mfa" {
		path = "/auth/mfaRecovery/reset"
	}
	if e = a.SendTemplate(ctx, email, "ForgotPassword", Object{"toEmail": email, "forgotLink": a.baseURL() + path + "?token=" + url.QueryEscape(raw)}); e != nil {
		_ = a.DeleteDoc(ctx, "recovery_token", tokenDigest(raw))
		return nil, e
	}
	return result, nil
}

func (a *App) changePasswordFromToken(ctx context.Context, _ *Actor, in Object) (any, error) {
	raw := Str(in["token"])
	if e := a.accountLimit("reset:"+raw, 10, 15*time.Minute); e != nil {
		return nil, e
	}
	_, p, e := a.resolveRecoveryToken(ctx, raw, "password")
	if e != nil {
		return nil, e
	}
	password := Str(in["password"])
	if password != Str(in["newPassword"]) {
		return nil, Fail(400, "BAD_REQUEST", "Passwords do not match")
	}
	if e = validPassword(password); e != nil {
		return nil, e
	}
	id, _ := accountID(p["id"])
	if e = a.Store.ResetPassword(ctx, Str(p["username"]), password); e != nil {
		return nil, e
	}
	if e = a.revokeRecoveryTokens(ctx, id, "password"); e != nil {
		return nil, e
	}
	if e = a.PatchDoc(ctx, "user", Str(id), Object{"requestChangePassword": false, "oauthOnly": false}); e != nil {
		return nil, e
	}
	return a.accountProfile(ctx, id)
}

func (a *App) sendVerification(ctx context.Context, actor *Actor, _ Object) (any, error) {
	if e := a.requirePublicURL(); e != nil {
		return nil, e
	}
	if e := a.accountLimit("verify-mail:"+Str(actor.ID), 3, 10*time.Minute); e != nil {
		return nil, e
	}
	p, e := a.Profile(ctx, actor.ID)
	if e != nil {
		return nil, e
	}
	if Bool(p["emailVerified"]) {
		return Object{"message": "Email is already verified!"}, nil
	}
	email, e := accountEmail(p["email"])
	if e != nil {
		return nil, e
	}
	token, e := a.newRecoveryToken(ctx, actor.ID, email, "email")
	if e != nil {
		return nil, e
	}
	if e = a.SendTemplate(ctx, email, "VerifyEmail", Object{"toName": p["name"], "verifyLink": a.baseURL() + "/auth/verifyEmail?token=" + url.QueryEscape(token)}); e != nil {
		_ = a.DeleteDoc(ctx, "recovery_token", tokenDigest(token))
		return nil, e
	}
	return Object{"message": "Verification link has been sent."}, nil
}

func (a *App) verifyEmailToken(ctx context.Context, in Object) (any, error) {
	token := Str(in["token"])
	_, p, e := a.resolveRecoveryToken(ctx, token, "email")
	if e != nil || Bool(p["emailVerified"]) {
		return Object{"error": "invalid-token"}, nil
	}
	id, _ := accountID(p["id"])
	doc, e := a.Doc(ctx, "user", Str(id))
	if e != nil {
		return nil, e
	}
	doc["emailVerified"] = true
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = a.saveAccountDocTx(ctx, tx, "user", Str(id), doc); e != nil {
		return nil, e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM compat_documents WHERE kind='recovery_token' AND json_extract(data,'$.userId')=? AND json_extract(data,'$.purpose')='email'", Str(id)); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	return Object{"message": "Email verified successfully!"}, nil
}
