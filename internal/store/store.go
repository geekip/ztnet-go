// Package store owns the management application's SQLite data. Controller
// configuration and identities remain owned by the ZeroTier service.
package store

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"modernc.org/sqlite"
)

var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrNotFound           = errors.New("not found")
	ErrUserExists         = errors.New("username already exists")
)

const passwordIterations = 600000

type Store struct{ db *sql.DB }

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type Session struct {
	Token     string
	CSRFToken string
	User      User
	ExpiresAt time.Time
}

type MemberMeta struct {
	Name string `json:"name"`
	Note string `json:"note"`
}

type AuditEvent struct {
	ID        int64  `json:"id"`
	Actor     string `json:"actor"`
	Action    string `json:"action"`
	Target    string `json:"target"`
	Details   string `json:"details"`
	CreatedAt string `json:"createdAt"`
}

// Open creates or opens a private SQLite database and applies versioned schema
// migrations. Connection-scoped pragmas are applied by the driver to every new
// connection, including replacement connections created by database/sql.
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("database path is required")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0700); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}
	f, err := os.OpenFile(abs, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("open database file: %w", err)
	}
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return nil, fmt.Errorf("set database permissions: %w", err)
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open SQLite: %w", err)
	}
	// This management workload favors short, serialized writes over a large
	// pool contending for SQLite's single writer.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{db: db}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 2 {
		return fmt.Errorf("database schema version %d is newer than this program supports", version)
	}
	if version == 0 {
		if _, err := tx.ExecContext(ctx, schemaV1); err != nil {
			return fmt.Errorf("apply schema version 1: %w", err)
		}
	}
	if version < 2 {
		if _, err := tx.ExecContext(ctx, schemaV2); err != nil {
			return fmt.Errorf("apply schema version 2: %w", err)
		}
	}
	return tx.Commit()
}

func validateUsername(username string) error {
	if len(username) < 1 || len(username) > 64 || !utf8.ValidString(username) || strings.TrimSpace(username) != username {
		return errors.New("username must be 1–64 bytes without surrounding whitespace")
	}
	for _, r := range username {
		if unicode.IsControl(r) {
			return errors.New("username must not contain control characters")
		}
	}
	return nil
}

func passwordHash(password string) (salt, hash []byte, err error) {
	if len(password) < 12 || len(password) > 128 {
		return nil, nil, errors.New("password must be 12–128 bytes")
	}
	salt = make([]byte, 32)
	if _, err = rand.Read(salt); err != nil {
		return nil, nil, err
	}
	hash, err = pbkdf2.Key(sha256.New, password, salt, passwordIterations, 32)
	return
}

func verifyPassword(password string, salt, expected []byte, iterations int) bool {
	if len(password) > 128 || iterations != passwordIterations || len(salt) != 32 || len(expected) != 32 {
		return false
	}
	hash, err := pbkdf2.Key(sha256.New, password, salt, iterations, len(expected))
	return err == nil && subtle.ConstantTimeCompare(hash, expected) == 1
}

func (s *Store) CreateUser(ctx context.Context, username, password string) error {
	_, err := s.CreateAccount(ctx, username, password, "ADMIN")
	return err
}

// CreateAccount creates a local account with an explicit platform role.
func (s *Store) CreateAccount(ctx context.Context, username, password, role string) (User, error) {
	return s.CreateAccountAtomic(ctx, username, password, role, nil)
}

// CreateAccountAtomic persists the account and its feature metadata in one transaction.
// The callback must only use tx, never the store's single-connection pool.
func (s *Store) CreateAccountAtomic(ctx context.Context, username, password, role string, write func(*sql.Tx, User) error) (User, error) {
	switch role {
	case "READ_ONLY", "USER", "MODERATOR", "ADMIN":
	default:
		return User{}, errors.New("invalid account role")
	}
	if err := validateUsername(username); err != nil {
		return User{}, err
	}
	salt, hash, err := passwordHash(password)
	if err != nil {
		return User{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO users(username,password_salt,password_hash,password_iterations,created_at,updated_at,role) VALUES(?,?,?,?,?,?,?)`, username, salt, hash, passwordIterations, time.Now().UTC().Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano), role)
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == 19 {
		return User{}, ErrUserExists
	}
	if err != nil {
		return User{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return User{}, err
	}
	u := User{ID: id, Username: username}
	if write != nil {
		if err := write(tx, u); err != nil {
			return User{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	return u, nil
}

// SQL exposes the application's single connection pool to versioned feature
// repositories. Callers must preserve the store's transaction boundaries.
func (s *Store) SQL() *sql.DB { return s.db }

func (s *Store) FindUser(ctx context.Context, username string) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, "SELECT id,username FROM users WHERE username=?", username).Scan(&u.ID, &u.Username)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) Authenticate(ctx context.Context, username, password string) (User, error) {
	var u User
	var salt, hash []byte
	var iterations int
	err := s.db.QueryRowContext(ctx, `SELECT id,username,password_salt,password_hash,password_iterations FROM users WHERE username=?`, username).Scan(&u.ID, &u.Username, &salt, &hash, &iterations)
	if errors.Is(err, sql.ErrNoRows) {
		// Keep unknown-user authentication on the same expensive derivation path.
		verifyPassword(password, make([]byte, 32), make([]byte, 32), passwordIterations)
		return User{}, ErrInvalidCredentials
	}
	if err != nil {
		return User{}, err
	}
	if !verifyPassword(password, salt, hash, iterations) {
		return User{}, ErrInvalidCredentials
	}
	return u, nil
}

func (s *Store) ResetPassword(ctx context.Context, username, password string) error {
	salt, hash, err := passwordHash(password)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	if err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE username=?`, username).Scan(&id); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE users SET password_salt=?,password_hash=?,password_iterations=?,updated_at=? WHERE id=?`, salt, hash, passwordIterations, time.Now().UTC().Format(time.RFC3339Nano), id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ChangePassword(ctx context.Context, userID int64, current, newPassword string) error {
	var salt, previousHash []byte
	var iterations int
	err := s.db.QueryRowContext(ctx, `SELECT password_salt,password_hash,password_iterations FROM users WHERE id=?`, userID).Scan(&salt, &previousHash, &iterations)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalidCredentials
	}
	if err != nil {
		return err
	}
	if !verifyPassword(current, salt, previousHash, iterations) {
		return ErrInvalidCredentials
	}
	salt, hash, err := passwordHash(newPassword)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE users SET password_salt=?,password_hash=?,password_iterations=?,updated_at=? WHERE id=? AND password_hash=?`, salt, hash, passwordIterations, time.Now().UTC().Format(time.RFC3339Nano), userID, previousHash)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrInvalidCredentials
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id=?`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

func randomToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func tokenHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (s *Store) NewSession(ctx context.Context, userID int64, ttl time.Duration) (Session, error) {
	if ttl <= 0 {
		return Session{}, errors.New("session lifetime must be positive")
	}
	token, err := randomToken()
	if err != nil {
		return Session{}, err
	}
	csrf, err := randomToken()
	if err != nil {
		return Session{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	var u User
	if err := tx.QueryRowContext(ctx, `SELECT id,username FROM users WHERE id=?`, userID).Scan(&u.ID, &u.Username); errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	} else if err != nil {
		return Session{}, err
	}
	now := time.Now().UTC()
	expires := now.Add(ttl).Truncate(time.Second)
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at<=?`, now.Unix()); err != nil {
		return Session{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sessions(token_hash,user_id,csrf_token,expires_at) VALUES(?,?,?,?)`, tokenHash(token), userID, csrf, expires.Unix()); err != nil {
		return Session{}, err
	}
	if err := tx.Commit(); err != nil {
		return Session{}, err
	}
	return Session{Token: token, CSRFToken: csrf, User: u, ExpiresAt: expires}, nil
}

func (s *Store) LookupSession(ctx context.Context, rawToken string) (Session, error) {
	if len(rawToken) != 43 {
		return Session{}, ErrNotFound
	}
	var session Session
	var expiry int64
	err := s.db.QueryRowContext(ctx, `SELECT u.id,u.username,s.csrf_token,s.expires_at FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=? AND s.expires_at>?`, tokenHash(rawToken), time.Now().Unix()).Scan(&session.User.ID, &session.User.Username, &session.CSRFToken, &expiry)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}
	session.ExpiresAt = time.Unix(expiry, 0).UTC()
	return session, nil
}

func (s *Store) DeleteSession(ctx context.Context, rawToken string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=?`, tokenHash(rawToken))
	return err
}

func (s *Store) MemberMetadata(ctx context.Context, nwid string) (map[string]MemberMeta, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT node_id,name,note FROM member_metadata WHERE network_id=?`, nwid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]MemberMeta)
	for rows.Next() {
		var id string
		var meta MemberMeta
		if err := rows.Scan(&id, &meta.Name, &meta.Note); err != nil {
			return nil, err
		}
		result[id] = meta
	}
	return result, rows.Err()
}

func (s *Store) SetMemberMetadata(ctx context.Context, nwid, nodeid, name, note string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO member_metadata(network_id,node_id,name,note) VALUES(?,?,?,?) ON CONFLICT(network_id,node_id) DO UPDATE SET name=excluded.name,note=excluded.note`, nwid, nodeid, name, note)
	return err
}

func (s *Store) DeleteMemberMetadata(ctx context.Context, nwid, nodeid string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM member_metadata WHERE network_id=? AND node_id=?`, nwid, nodeid)
	return err
}

func (s *Store) DeleteNetworkMetadata(ctx context.Context, nwid string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM member_metadata WHERE network_id=?`, nwid)
	return err
}

func (s *Store) AddAudit(ctx context.Context, actor, action, target, details string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO audit_events(actor,action,target,details,created_at) VALUES(?,?,?,?,?)`, actor, action, target, details, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) ListAudit(ctx context.Context, limit int) ([]AuditEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,actor,action,target,details,created_at FROM audit_events ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]AuditEvent, 0)
	for rows.Next() {
		var e AuditEvent
		if err := rows.Scan(&e.ID, &e.Actor, &e.Action, &e.Target, &e.Details, &e.CreatedAt); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
