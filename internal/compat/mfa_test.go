// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/geekip/ztnet-go/internal/store"
)

func TestMFAEnrollmentEncryptionReplayAndRecovery(t *testing.T) {
	a, _ := newAccountsTestApp(t)
	ctx := context.Background()
	user := newAccountActor(t, a, "mfa@example.com", "USER")
	if _, e := a.TOTPSetup(ctx, user, "wrong-password"); e == nil {
		t.Fatal("MFA enrollment accepted wrong password")
	}
	setup, e := a.TOTPSetup(ctx, user, accountTestPassword)
	if e != nil {
		t.Fatal(e)
	}
	secret := Str(setup["secret"])
	if !strings.HasPrefix(Str(setup["dataUri"]), "data:image/png;base64,") {
		t.Fatal("QR code missing")
	}
	var stored string
	if e = a.SQL.QueryRowContext(ctx, "SELECT data FROM compat_documents WHERE kind='mfa' AND id=?", Str(user.ID)).Scan(&stored); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(stored, secret) || !strings.Contains(stored, "enc:v1:") {
		t.Fatal("MFA pending secret was not encrypted")
	}
	now := time.Now()
	step := now.Unix() / 30
	code, e := totpCode(secret, step)
	if e != nil {
		t.Fatal(e)
	}
	enabled, e := a.TOTPEnable(ctx, user, code)
	if e != nil {
		t.Fatal(e)
	}
	codes := Strings(enabled["recoveryCodes"])
	if len(codes) != 10 {
		t.Fatal("recovery codes missing")
	}
	if _, e = a.AuthenticateAccount(ctx, "mfa@example.com", accountTestPassword, "", ""); e == nil || Normalize(e).Message != "second-factor-required" {
		t.Fatalf("missing MFA not rejected: %v", e)
	}
	if _, e = a.AuthenticateAccount(ctx, "mfa@example.com", accountTestPassword, code, ""); e == nil {
		t.Fatal("enrollment code replayed for login")
	}
	next, e := totpCode(secret, step+1)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.AuthenticateAccount(ctx, "mfa@example.com", accountTestPassword, next, ""); e != nil {
		t.Fatalf("next valid TOTP failed: %v", e)
	}
	if _, e = a.AuthenticateAccount(ctx, "mfa@example.com", accountTestPassword, next, ""); e == nil {
		t.Fatal("TOTP accepted twice")
	}
	if _, e = a.AuthenticateAccount(ctx, "mfa@example.com", accountTestPassword, "", codes[0]); e != nil {
		t.Fatal(e)
	}
	if _, e = a.AuthenticateAccount(ctx, "mfa@example.com", accountTestPassword, "", codes[0]); e == nil {
		t.Fatal("recovery code accepted twice")
	}
	p := Obj(mustAccountCall(t, a, user, "auth.me", Object{}))
	serialized := Str(p)
	if strings.Contains(serialized, secret) || strings.Contains(serialized, codes[0]) {
		t.Fatal("MFA secret leaked in user profile")
	}
	if e = a.SQL.QueryRowContext(ctx, "SELECT data FROM compat_documents WHERE kind='mfa' AND id=?", Str(user.ID)).Scan(&stored); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(stored, secret) || strings.Contains(stored, normalizeRecoveryCode(codes[1])) {
		t.Fatal("MFA secrets stored unprotected")
	}
	session, e := a.Store.NewSession(ctx, user.ID, time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	token, e := a.newRecoveryToken(ctx, user.ID, "mfa@example.com", "mfa")
	if e != nil {
		t.Fatal(e)
	}
	mustAccountCall(t, a, nil, "mfaAuth.mfaResetValidation", Object{"token": token, "email": "mfa@example.com", "password": accountTestPassword, "recoveryCode": codes[1]})
	if _, e = a.Store.LookupSession(ctx, session.Token); !errors.Is(e, store.ErrNotFound) {
		t.Fatal("MFA disable left old sessions valid")
	}
	if _, e = a.AuthenticateAccount(ctx, "mfa@example.com", accountTestPassword, "", ""); e != nil {
		t.Fatal(e)
	}
	_, e = a.Call(ctx, nil, "mfaAuth.mfaResetValidation", Object{"token": token, "email": "mfa@example.com", "password": accountTestPassword, "recoveryCode": codes[2]})
	requireAccountError(t, e, 400)
}

func TestTOTPRFCVector(t *testing.T) {
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	got, e := totpCode(secret, 1)
	if e != nil {
		t.Fatal(e)
	}
	if got != "287082" {
		t.Fatalf("RFC HOTP truncation: got %s", got)
	}
	if _, ok := matchTOTP(secret, "287082", time.Unix(59, 0), 0); !ok {
		t.Fatal("TOTP vector rejected")
	}
	if _, ok := matchTOTP(secret, "287082", time.Unix(59, 0), 1); ok {
		t.Fatal("replay accepted")
	}
	if _, ok := matchTOTP(secret, "287082", time.Unix(180, 0), 0); ok {
		t.Fatal("expired code accepted")
	}
}
