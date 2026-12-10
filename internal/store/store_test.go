package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "data", "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestCredentialsAndSessionRevocation(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	if err := s.CreateUser(ctx, "admin", "short"); err == nil {
		t.Fatal("accepted a short administrator password")
	}
	if err := s.CreateUser(ctx, "admin", "initial-password-123"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateUser(ctx, "admin", "different-password"); !errors.Is(err, ErrUserExists) {
		t.Fatalf("duplicate user: %v", err)
	}
	if _, err := s.Authenticate(ctx, "admin", "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := s.Authenticate(ctx, "unknown", "initial-password-123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown user: %v", err)
	}
	u, err := s.Authenticate(ctx, "admin", "initial-password-123")
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.NewSession(ctx, u.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Token) != 43 || session.Token == session.CSRFToken {
		t.Fatal("session and CSRF tokens must be independent random values")
	}
	var stored string
	if err := s.db.QueryRow(`SELECT token_hash FROM sessions`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == session.Token || stored != tokenHash(session.Token) {
		t.Fatal("raw session token was persisted")
	}
	lookedUp, err := s.LookupSession(ctx, session.Token)
	if err != nil || lookedUp.User != u || lookedUp.Token != "" || lookedUp.CSRFToken != session.CSRFToken {
		t.Fatalf("session lookup: %+v %v", lookedUp, err)
	}
	if err := s.ChangePassword(ctx, u.ID, "incorrect", "replacement-password-123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("incorrect current password: %v", err)
	}
	if _, err := s.LookupSession(ctx, session.Token); err != nil {
		t.Fatal("failed password change revoked a valid session")
	}
	if err := s.ChangePassword(ctx, u.ID, "initial-password-123", "replacement-password-123"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LookupSession(ctx, session.Token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("password change did not revoke sessions: %v", err)
	}
	if _, err := s.Authenticate(ctx, "admin", "initial-password-123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal("old password still authenticates")
	}
	if _, err := s.Authenticate(ctx, "admin", "replacement-password-123"); err != nil {
		t.Fatal(err)
	}
	session, err = s.NewSession(ctx, u.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ResetPassword(ctx, "admin", "recovery-password-123"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LookupSession(ctx, session.Token); !errors.Is(err, ErrNotFound) {
		t.Fatal("CLI password reset did not revoke sessions")
	}
	if _, err := s.Authenticate(ctx, "admin", "recovery-password-123"); err != nil {
		t.Fatal(err)
	}
}

func TestSessionExpiryAndDeletion(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	if err := s.CreateUser(ctx, "admin", "initial-password-123"); err != nil {
		t.Fatal(err)
	}
	u, err := s.Authenticate(ctx, "admin", "initial-password-123")
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.NewSession(ctx, u.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE sessions SET expires_at=?`, time.Now().Unix()-1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LookupSession(ctx, session.Token); !errors.Is(err, ErrNotFound) {
		t.Fatal("expired session was accepted")
	}
	session, err = s.NewSession(ctx, u.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(ctx, session.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LookupSession(ctx, session.Token); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted session was accepted")
	}
}

func TestMetadataAuditAndReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "data", "app.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetMemberMetadata(ctx, "abc1234567000001", "1234567890", "office", "first"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMemberMetadata(ctx, "abc1234567000001", "1234567890", "office", "updated"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMemberMetadata(ctx, "abc1234567000002", "1234567890", "home", "isolated"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddAudit(ctx, "admin", "member.update", "1234567890", `{"authorized":true}`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	meta, err := s.MemberMetadata(ctx, "abc1234567000001")
	if err != nil || len(meta) != 1 || meta["1234567890"].Note != "updated" {
		t.Fatalf("metadata did not persist: %+v %v", meta, err)
	}
	events, err := s.ListAudit(ctx, 50)
	if err != nil || len(events) != 1 || events[0].Actor != "admin" {
		t.Fatalf("audit did not persist: %+v %v", events, err)
	}
	if _, err := time.Parse(time.RFC3339Nano, events[0].CreatedAt); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNetworkMetadata(ctx, "abc1234567000001"); err != nil {
		t.Fatal(err)
	}
	meta, err = s.MemberMetadata(ctx, "abc1234567000002")
	if err != nil || len(meta) != 1 {
		t.Fatal("deleting one network affected another")
	}
	if err := s.DeleteMemberMetadata(ctx, "abc1234567000002", "1234567890"); err != nil {
		t.Fatal(err)
	}
	meta, err = s.MemberMetadata(ctx, "abc1234567000002")
	if err != nil || len(meta) != 0 {
		t.Fatal("member metadata was not removed")
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("database permissions: %v %v", info, err)
	}
}

func TestConnectionPragmasAndNewerSchema(t *testing.T) {
	s := openTestStore(t)
	s.db.SetMaxIdleConns(0)
	for range 2 {
		var fk int
		if err := s.db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
			t.Fatalf("new connection has no foreign key enforcement: %d %v", fk, err)
		}
	}
	var journal string
	if err := s.db.QueryRow(`PRAGMA journal_mode`).Scan(&journal); err != nil || !strings.EqualFold(journal, "wal") {
		t.Fatalf("unexpected journal mode %q: %v", journal, err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version=999`); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(context.Background()); err == nil {
		t.Fatal("accepted a schema from a newer application")
	}
}
