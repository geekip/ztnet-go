// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

func (a *App) registerMFA() {
	validate := func(ctx context.Context, _ *Actor, in Object) (any, error) {
		_, p, e := a.resolveRecoveryToken(ctx, Str(in["token"]), "mfa")
		if e != nil || !Bool(p["twoFactorEnabled"]) {
			return Object{"error": "invalid-token"}, nil
		}
		return Object{"email": p["email"]}, nil
	}
	a.Register("mfaAuth.mfaValidateToken", false, "public", validate)
	a.Register("mfaAuth.validateRecoveryToken", true, "public", func(ctx context.Context, _ *Actor, in Object) (any, error) {
		_, p, e := a.resolveRecoveryToken(ctx, Str(in["token"]), "mfa")
		if e != nil {
			return nil, e
		}
		if !Bool(p["twoFactorEnabled"]) {
			return nil, Fail(400, "BAD_REQUEST", "invalid-token")
		}
		return Object{"email": p["email"]}, nil
	})
	a.Register("mfaAuth.mfaResetLink", true, "public", func(ctx context.Context, _ *Actor, in Object) (any, error) {
		return a.requestRecoveryLink(ctx, in, "mfa")
	})
	a.Register("mfaAuth.mfaResetValidation", true, "public", a.resetMFA)
}

func totpCode(secret string, step int64) (string, error) {
	key, e := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
	if e != nil {
		return "", e
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(counter[:])
	digest := mac.Sum(nil)
	off := digest[len(digest)-1] & 15
	n := binary.BigEndian.Uint32(digest[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", n%1000000), nil
}
func matchTOTP(secret, code string, now time.Time, lastStep int64) (int64, bool) {
	if len(code) != 6 {
		return 0, false
	}
	if _, e := strconv.Atoi(code); e != nil {
		return 0, false
	}
	current := now.Unix() / 30
	for _, delta := range []int64{0, -1, 1} {
		step := current + delta
		if step <= lastStep {
			continue
		}
		want, e := totpCode(secret, step)
		if e == nil && equalSecret(code, want) {
			return step, true
		}
	}
	return 0, false
}
func normalizeRecoveryCode(code string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
}

func (a *App) TOTPSetup(ctx context.Context, actor *Actor, password string) (Object, error) {
	if actor == nil {
		return nil, Fail(401, "UNAUTHORIZED", "not-authenticated")
	}
	if e := a.accountLimit("mfa-setup:"+Str(actor.ID), 10, 10*time.Minute); e != nil {
		return nil, e
	}
	if _, e := a.Store.Authenticate(ctx, actor.Username, password); e != nil {
		return nil, Fail(400, "BAD_REQUEST", "incorrect-password")
	}
	p, e := a.Profile(ctx, actor.ID)
	if e != nil {
		return nil, e
	}
	if Bool(p["twoFactorEnabled"]) {
		return nil, Fail(400, "BAD_REQUEST", "two-factor-already-enabled")
	}
	raw := make([]byte, 20)
	if _, e = rand.Read(raw); e != nil {
		return nil, e
	}
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	issuer := "ZTNET"
	uri := "otpauth://totp/" + url.PathEscape(issuer+":"+Str(p["email"])) + "?" + url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}.Encode()
	png, e := qrcode.Encode(uri, qrcode.Medium, 256)
	if e != nil {
		return nil, e
	}
	d := Object{"userId": Str(actor.ID), "pendingSecret": secret, "pendingUntil": time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339Nano), "enabled": false}
	if e = a.SaveDoc(ctx, "mfa", Str(actor.ID), d); e != nil {
		return nil, e
	}
	return Object{"secret": secret, "dataUri": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)}, nil
}

func (a *App) TOTPEnable(ctx context.Context, actor *Actor, code string) (Object, error) {
	if actor == nil {
		return nil, Fail(401, "UNAUTHORIZED", "not-authenticated")
	}
	if e := a.accountLimit("mfa-enable:"+Str(actor.ID), 10, 10*time.Minute); e != nil {
		return nil, e
	}
	d, e := a.Doc(ctx, "mfa", Str(actor.ID))
	if e != nil {
		return nil, e
	}
	if Bool(d["enabled"]) {
		return nil, Fail(400, "BAD_REQUEST", "two-factor-already-enabled")
	}
	if Str(d["pendingSecret"]) == "" || expired(d["pendingUntil"]) {
		return nil, Fail(400, "BAD_REQUEST", "two-factor-setup-required")
	}
	step, ok := matchTOTP(Str(d["pendingSecret"]), code, time.Now(), 0)
	if !ok {
		return nil, Fail(400, "BAD_REQUEST", "incorrect-two-factor-code")
	}
	codes, hashes := []string{}, []string{}
	for i := 0; i < 10; i++ {
		raw := ID()[:20]
		codes = append(codes, raw[:5]+"-"+raw[5:10]+"-"+raw[10:15]+"-"+raw[15:])
		hashes = append(hashes, tokenDigest(raw))
	}
	d["secret"] = d["pendingSecret"]
	delete(d, "pendingSecret")
	delete(d, "pendingUntil")
	d["enabled"] = true
	d["lastStep"] = step
	d["recoveryHashes"] = hashes
	profile, e := a.Doc(ctx, "user", Str(actor.ID))
	if e != nil {
		return nil, e
	}
	profile["twoFactorEnabled"] = true
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = a.saveAccountDocTx(ctx, tx, "mfa", Str(actor.ID), d); e != nil {
		return nil, e
	}
	if e = a.saveAccountDocTx(ctx, tx, "user", Str(actor.ID), profile); e != nil {
		return nil, e
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "auth.mfa.enable", Str(actor.ID), "")
	return Object{"success": true, "recoveryCodes": codes}, nil
}

func (a *App) verifySecondFactor(ctx context.Context, id int64, code, recovery string) error {
	if e := a.accountLimit("second-factor:"+Str(id), 15, 5*time.Minute); e != nil {
		return e
	}
	d, e := a.Doc(ctx, "mfa", Str(id))
	if e != nil {
		return e
	}
	if !Bool(d["enabled"]) {
		return Fail(401, "UNAUTHORIZED", "two-factor-setup-required")
	}
	valid := false
	if recovery != "" {
		digest := tokenDigest(normalizeRecoveryCode(recovery))
		hashes := Strings(d["recoveryHashes"])
		kept := []string{}
		for _, hash := range hashes {
			if !valid && equalSecret(hash, digest) {
				valid = true
				continue
			}
			kept = append(kept, hash)
		}
		if valid {
			d["recoveryHashes"] = kept
		}
	} else {
		step, ok := matchTOTP(Str(d["secret"]), code, time.Now(), int64(Num(d["lastStep"])))
		if ok {
			valid = true
			d["lastStep"] = step
		}
	}
	if !valid {
		return Fail(401, "UNAUTHORIZED", "incorrect-two-factor-code")
	}
	return a.SaveDoc(ctx, "mfa", Str(id), d)
}

func (a *App) disableMFA(ctx context.Context, id int64) error {
	profile, e := a.Doc(ctx, "user", Str(id))
	if e != nil {
		return e
	}
	profile["twoFactorEnabled"] = false
	tx, e := a.SQL.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = a.saveAccountDocTx(ctx, tx, "user", Str(id), profile); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM compat_documents WHERE (kind='mfa' AND id=?) OR (kind='recovery_token' AND json_extract(data,'$.userId')=? AND json_extract(data,'$.purpose')='mfa')", Str(id), Str(id)); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=?", id); e != nil {
		return e
	}
	return tx.Commit()
}
func (a *App) TOTPDisable(ctx context.Context, actor *Actor, code string) (Object, error) {
	if actor == nil {
		return nil, Fail(401, "UNAUTHORIZED", "not-authenticated")
	}
	if e := a.verifySecondFactor(ctx, actor.ID, code, ""); e != nil {
		return nil, e
	}
	if e := a.disableMFA(ctx, actor.ID); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "auth.mfa.disable", Str(actor.ID), "")
	return Object{"success": true}, nil
}
func (a *App) resetMFA(ctx context.Context, _ *Actor, in Object) (any, error) {
	token := Str(in["token"])
	if e := a.accountLimit("mfa-reset:"+token, 5, 15*time.Minute); e != nil {
		return nil, e
	}
	_, p, e := a.resolveRecoveryToken(ctx, token, "mfa")
	if e != nil {
		return nil, e
	}
	if !strings.EqualFold(Str(in["email"]), Str(p["email"])) || !Bool(p["twoFactorEnabled"]) {
		return nil, Fail(400, "BAD_REQUEST", "invalid-token")
	}
	if _, e = a.Store.Authenticate(ctx, Str(p["username"]), Str(in["password"])); e != nil {
		return nil, Fail(400, "BAD_REQUEST", "incorrect-password")
	}
	id, _ := accountID(p["id"])
	if Str(in["recoveryCode"]) == "" {
		return nil, Fail(400, "BAD_REQUEST", "incorrect-two-factor-code")
	}
	if e = a.verifySecondFactor(ctx, id, "", Str(in["recoveryCode"])); e != nil {
		return nil, e
	}
	if e = a.disableMFA(ctx, id); e != nil {
		return nil, e
	}
	return Object{"success": true, "message": "2FA has been successfully disabled"}, nil
}
