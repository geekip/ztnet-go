// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const maxBackupBytes int64 = 256 << 20

var backupNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,179}\.tar\.gz$`)
var sqlIdentifierPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (a *App) backupPath(name string) (string, error) {
	if !backupNamePattern.MatchString(name) || strings.Contains(name, "..") {
		return "", Fail(400, "BAD_REQUEST", "Use a simple .tar.gz filename containing letters, numbers, dots, underscores or hyphens")
	}
	dir := filepath.Join(a.Config.DataDir, "backups")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	file := filepath.Join(dir, name)
	if info, err := os.Lstat(file); err == nil && !info.Mode().IsRegular() {
		return "", Fail(400, "BAD_REQUEST", "Backup path is not a regular file")
	}
	return file, nil
}

func defaultTrue(in Object, key string) bool { v, ok := in[key]; return !ok || Bool(v) }

func (a *App) RegisterBackups() {
	a.Register("admin.createBackup", true, "admin", a.createBackup)
	a.Register("admin.listBackups", false, "admin", func(_ context.Context, _ *Actor, _ Object) (any, error) {
		entries, err := os.ReadDir(filepath.Join(a.Config.DataDir, "backups"))
		if errors.Is(err, os.ErrNotExist) {
			return []Object{}, nil
		}
		if err != nil {
			return nil, err
		}
		out := []Object{}
		for _, entry := range entries {
			if entry.Type().IsRegular() && backupNamePattern.MatchString(entry.Name()) {
				info, e := entry.Info()
				if e != nil {
					return nil, e
				}
				out = append(out, Object{"fileName": entry.Name(), "size": info.Size(), "created": info.ModTime().UTC().Format(time.RFC3339Nano), "modified": info.ModTime().UTC().Format(time.RFC3339Nano)})
			}
		}
		sort.Slice(out, func(i, j int) bool { return Str(out[i]["created"]) > Str(out[j]["created"]) })
		return out, nil
	})
	a.Register("admin.downloadBackup", true, "admin", func(_ context.Context, _ *Actor, in Object) (any, error) {
		file, e := a.backupPath(Str(in["fileName"]))
		if e != nil {
			return nil, e
		}
		f, e := os.Open(file)
		if errors.Is(e, os.ErrNotExist) {
			return nil, Fail(404, "NOT_FOUND", "Backup not found")
		}
		if e != nil {
			return nil, e
		}
		defer f.Close()
		raw, e := io.ReadAll(io.LimitReader(f, maxBackupBytes+1))
		if e != nil {
			return nil, e
		}
		if int64(len(raw)) > maxBackupBytes {
			return nil, Fail(413, "PAYLOAD_TOO_LARGE", "Backup exceeds the download limit")
		}
		return Object{"fileName": in["fileName"], "size": len(raw), "data": base64.StdEncoding.EncodeToString(raw)}, nil
	})
	a.Register("admin.deleteBackup", true, "admin", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		file, e := a.backupPath(Str(in["fileName"]))
		if e != nil {
			return nil, e
		}
		if e = os.Remove(file); e != nil {
			return nil, e
		}
		a.Record(ctx, actor, "backup.deleted", Str(in["fileName"]), "")
		return Object{"success": true}, nil
	})
	a.Register("admin.uploadBackup", true, "admin", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		file, e := a.backupPath(Str(in["fileName"]))
		if e != nil {
			return nil, e
		}
		if _, e = os.Lstat(file); e == nil {
			return nil, Fail(409, "CONFLICT", "A backup with that filename already exists")
		}
		raw, e := base64.StdEncoding.DecodeString(Str(in["fileData"]))
		if e != nil || len(raw) == 0 || int64(len(raw)) > maxBackupBytes {
			return nil, Fail(400, "BAD_REQUEST", "Invalid backup data")
		}
		tmp, e := os.CreateTemp(a.Config.DataDir, ".backup-upload-*")
		if e != nil {
			return nil, e
		}
		tmpPath := tmp.Name()
		defer os.Remove(tmpPath)
		_, e = tmp.Write(raw)
		closeErr := tmp.Close()
		if e == nil {
			e = closeErr
		}
		if e != nil {
			return nil, e
		}
		dir, _, e := extractBackup(tmpPath, a.Config.DataDir)
		if e != nil {
			return nil, e
		}
		os.RemoveAll(dir)
		if e = atomicFile(file, raw, 0600); e != nil {
			return nil, e
		}
		a.Record(ctx, actor, "backup.uploaded", Str(in["fileName"]), "")
		return Object{"success": true, "fileName": in["fileName"], "size": len(raw), "uploaded": Now()}, nil
	})
	a.Register("admin.restoreBackup", true, "admin", a.restoreBackup)
}

func ztBackupPathAllowed(name string) bool {
	first := strings.Split(name, "/")[0]
	switch first {
	case "identity.public", "identity.secret", "authtoken.secret", "planet", "local.conf":
		return first == name
	case "controller.d", "moons.d", "networks.d", "peers.d", "zt-mkworld", "planet_backup":
		return true
	}
	return false
}

func (a *App) createBackup(ctx context.Context, actor *Actor, in Object) (any, error) {
	database, zerotier := defaultTrue(in, "includeDatabase"), defaultTrue(in, "includeZerotier")
	if !database && !zerotier {
		return nil, Fail(400, "BAD_REQUEST", "Select at least one backup component")
	}
	name := Str(in["backupName"])
	if name == "" {
		name = "ztnet-go-" + strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-", r) {
				return r
			}
			return '_'
		}, a.Config.Version) + "-" + time.Now().UTC().Format("20060102T150405.000000000Z")
	}
	name = strings.TrimSuffix(name, ".tar.gz") + ".tar.gz"
	file, err := a.backupPath(name)
	if err != nil {
		return nil, err
	}
	if _, err = os.Stat(file); err == nil {
		return nil, Fail(409, "CONFLICT", "Backup already exists")
	}
	tmp, err := os.MkdirTemp(a.Config.DataDir, ".backup-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if database {
		if _, err = a.SQL.ExecContext(ctx, "VACUUM INTO ?", filepath.Join(tmp, "database.sqlite")); err != nil {
			return nil, err
		}
		key, err := a.loadSecretKey()
		if err != nil {
			return nil, err
		}
		if err = os.WriteFile(filepath.Join(tmp, "master.key"), key, 0600); err != nil {
			return nil, err
		}
	}
	if zerotier {
		if _, err = os.Stat(a.Config.ZeroTierHome); err != nil {
			return nil, Fail(400, "BAD_REQUEST", "ZeroTier home directory is unavailable")
		}
		var total int64
		err = filepath.WalkDir(a.Config.ZeroTierHome, func(source string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, e := filepath.Rel(a.Config.ZeroTierHome, source)
			if e != nil {
				return e
			}
			if rel == "." {
				return nil
			}
			name := filepath.ToSlash(rel)
			if !ztBackupPathAllowed(name) {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.IsDir() {
				return nil
			}
			if !entry.Type().IsRegular() {
				return errors.New("ZeroTier backup contains a non-regular file")
			}
			info, e := entry.Info()
			if e != nil {
				return e
			}
			total += info.Size()
			if total > maxBackupBytes {
				return Fail(413, "PAYLOAD_TOO_LARGE", "ZeroTier backup is too large")
			}
			data, e := os.ReadFile(source)
			if e != nil {
				return e
			}
			return atomicFile(filepath.Join(tmp, "zerotier", rel), data, 0600)
		})
		if err != nil {
			return nil, err
		}
	}
	metadata := Object{"format": "ztnet-go-sqlite-v1", "created": Now(), "version": a.Config.Version, "schemaVersion": 2, "includeDatabase": database, "includeZerotier": zerotier, "docker": false}
	meta, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(tmp, "backup_metadata.json"), meta, 0600); err != nil {
		return nil, err
	}
	var expandedSize int64
	err = filepath.WalkDir(tmp, func(_ string, entry fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if entry.IsDir() {
			return nil
		}
		info, e := entry.Info()
		if e != nil {
			return e
		}
		expandedSize += info.Size()
		if expandedSize > maxBackupBytes {
			return Fail(413, "PAYLOAD_TOO_LARGE", "The combined database and ZeroTier snapshot exceeds the 256 MiB backup limit")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out, err := os.CreateTemp(filepath.Dir(file), ".archive-*")
	if err != nil {
		return nil, err
	}
	tempArchive := out.Name()
	defer os.Remove(tempArchive)
	gz := gzip.NewWriter(out)
	archive := tar.NewWriter(gz)
	err = filepath.WalkDir(tmp, func(source string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, e := entry.Info()
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(tmp, source)
		if e != nil {
			return e
		}
		header := &tar.Header{Name: filepath.ToSlash(rel), Mode: 0600, Size: info.Size(), ModTime: info.ModTime(), Typeflag: tar.TypeReg}
		if e = archive.WriteHeader(header); e != nil {
			return e
		}
		f, e := os.Open(source)
		if e != nil {
			return e
		}
		_, e = io.Copy(archive, f)
		f.Close()
		return e
	})
	for _, closeFn := range []func() error{archive.Close, gz.Close, out.Sync, out.Close} {
		if e := closeFn(); err == nil {
			err = e
		}
	}
	if err != nil {
		return nil, err
	}
	if info, e := os.Stat(tempArchive); e != nil {
		return nil, e
	} else if info.Size() > maxBackupBytes {
		return nil, Fail(413, "PAYLOAD_TOO_LARGE", "The compressed backup exceeds the 256 MiB download limit")
	}
	if err = os.Rename(tempArchive, file); err != nil {
		return nil, err
	}
	info, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	a.Record(ctx, actor, "backup.created", name, "")
	return Object{"success": true, "backupPath": file, "fileName": name, "size": info.Size(), "created": metadata["created"]}, nil
}

func extractBackup(file, base string) (string, Object, error) {
	tmp, err := os.MkdirTemp(base, ".restore-*")
	if err != nil {
		return "", nil, err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(tmp)
		}
	}()
	f, err := os.Open(file)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(io.LimitReader(f, maxBackupBytes+1))
	if err != nil {
		return "", nil, Fail(400, "BAD_REQUEST", "Invalid gzip backup")
	}
	defer gz.Close()
	archive := tar.NewReader(io.LimitReader(gz, maxBackupBytes+1))
	seen := map[string]bool{}
	var total int64
	for {
		header, e := archive.Next()
		if errors.Is(e, io.EOF) {
			break
		}
		if e != nil {
			return "", nil, Fail(400, "BAD_REQUEST", "Invalid tar backup")
		}
		name := strings.TrimPrefix(header.Name, "./")
		if name == "." && header.Typeflag == tar.TypeDir {
			continue
		}
		if name == "" || path.IsAbs(name) || path.Clean(name) != strings.TrimSuffix(name, "/") || strings.Contains(name, "\\") || strings.HasPrefix(name, "../") || seen[name] || len(seen) > 100000 {
			return "", nil, Fail(400, "BAD_REQUEST", "Unsafe or duplicate backup path")
		}
		seen[name] = true
		if header.Typeflag == tar.TypeDir {
			continue
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			return "", nil, Fail(400, "BAD_REQUEST", "Backup links and special files are not supported")
		}
		if name != "backup_metadata.json" && name != "database.sqlite" && name != "master.key" && !(strings.HasPrefix(name, "zerotier/") && ztBackupPathAllowed(strings.TrimPrefix(name, "zerotier/"))) {
			return "", nil, Fail(400, "BAD_REQUEST", "This archive is not a ZTNET Go backup; PostgreSQL dumps require an explicit data migration")
		}
		total += header.Size
		if header.Size < 0 || total > maxBackupBytes {
			return "", nil, Fail(413, "PAYLOAD_TOO_LARGE", "Expanded backup exceeds 256 MiB")
		}
		dest := filepath.Join(tmp, filepath.FromSlash(name))
		if e = os.MkdirAll(filepath.Dir(dest), 0700); e != nil {
			return "", nil, e
		}
		out, e := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return "", nil, e
		}
		_, e = io.CopyN(out, archive, header.Size)
		closeErr := out.Close()
		if e == nil {
			e = closeErr
		}
		if e != nil {
			return "", nil, e
		}
	}
	// Reading to EOF also verifies the gzip checksum, even if tar ended earlier.
	if _, err = io.Copy(io.Discard, io.LimitReader(gz, maxBackupBytes+1)); err != nil {
		return "", nil, Fail(400, "BAD_REQUEST", "Backup checksum is invalid")
	}
	meta, err := os.ReadFile(filepath.Join(tmp, "backup_metadata.json"))
	if err != nil {
		return "", nil, Fail(400, "BAD_REQUEST", "Backup metadata is missing")
	}
	var metadata Object
	if json.Unmarshal(meta, &metadata) != nil || Str(metadata["format"]) != "ztnet-go-sqlite-v1" {
		return "", nil, Fail(400, "BAD_REQUEST", "Unsupported backup format")
	}
	ok = true
	return tmp, metadata, nil
}

func (a *App) coreRunning(ctx context.Context) bool {
	if raw, err := os.ReadFile(filepath.Join(a.Config.ZeroTierHome, "zerotier-one.pid")); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && pid > 1 {
			if p, e := os.FindProcess(pid); e == nil && p.Signal(syscall.Signal(0)) == nil {
				return true
			}
		}
	}
	identity, err := os.ReadFile(filepath.Join(a.Config.ZeroTierHome, "identity.public"))
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	status, err := a.Controller.Status(ctx)
	return err == nil && strings.HasPrefix(string(identity), Str(status["address"])+":")
}

func (a *App) restoreBackup(ctx context.Context, actor *Actor, in Object) (any, error) {
	file, err := a.backupPath(Str(in["fileName"]))
	if err != nil {
		return nil, err
	}
	tmp, metadata, err := extractBackup(file, a.Config.DataDir)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if !Bool(in["confirmVersionMismatch"]) && Str(metadata["version"]) != "" && Str(metadata["version"]) != a.Config.Version {
		return Object{"success": false, "requiresConfirmation": true, "backupVersion": metadata["version"], "currentVersion": a.Config.Version}, nil
	}
	database, zerotier := defaultTrue(in, "restoreDatabase"), defaultTrue(in, "restoreZerotier")
	if !database && !zerotier {
		return nil, Fail(400, "BAD_REQUEST", "Select a restore component")
	}
	if database && !Bool(metadata["includeDatabase"]) || zerotier && !Bool(metadata["includeZerotier"]) {
		return nil, Fail(400, "BAD_REQUEST", "The selected component is not present in this backup")
	}
	if zerotier && a.coreRunning(ctx) {
		return nil, Fail(409, "CONFLICT", "Stop the ZeroTier service before restoring its files; keep ZTNET Go running. Start ZeroTier after the restore completes.")
	}
	var source *sql.DB
	var backupKey []byte
	if database {
		source, backupKey, err = openBackupDB(ctx, filepath.Join(tmp, "database.sqlite"), filepath.Join(tmp, "master.key"))
		if err != nil {
			return nil, err
		}
		defer source.Close()
	}
	files := map[string][]byte{}
	if zerotier {
		if !filepath.IsAbs(a.Config.ZeroTierHome) {
			return nil, errors.New("ZeroTier home must be absolute")
		}
		// Remove data absent from the snapshot as well as overwriting present data.
		err = filepath.WalkDir(a.Config.ZeroTierHome, func(p string, d fs.DirEntry, e error) error {
			if errors.Is(e, os.ErrNotExist) {
				return nil
			}
			if e != nil {
				return e
			}
			rel, e := filepath.Rel(a.Config.ZeroTierHome, p)
			if e != nil {
				return e
			}
			if d.IsDir() {
				return nil
			}
			if ztBackupPathAllowed(filepath.ToSlash(rel)) {
				files[p] = nil
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		err = filepath.WalkDir(filepath.Join(tmp, "zerotier"), func(p string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.IsDir() {
				return nil
			}
			rel, e := filepath.Rel(filepath.Join(tmp, "zerotier"), p)
			if e != nil {
				return e
			}
			raw, e := os.ReadFile(p)
			if e != nil {
				return e
			}
			files[filepath.Join(a.Config.ZeroTierHome, rel)] = raw
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	// Keep a complete recovery point before changing live data.
	if _, err = a.createBackup(ctx, actor, Object{"includeDatabase": database, "includeZerotier": zerotier, "backupName": "before-restore-" + time.Now().UTC().Format("20060102T150405.000000000Z")}); err != nil {
		return nil, err
	}
	rollback, err := applyFiles(files)
	if err != nil {
		return nil, err
	}
	if database {
		if err = a.restoreDatabase(ctx, source, backupKey); err != nil {
			rollback()
			return nil, err
		}
	}
	a.Record(ctx, actor, "backup.restored", Str(in["fileName"]), "")
	return Object{"success": true, "requiresConfirmation": false, "metadata": metadata, "restoredDatabase": database, "restoredZerotier": zerotier, "restartRequired": zerotier, "reauthenticate": database}, nil
}

func openBackupDB(ctx context.Context, file, keyFile string) (*sql.DB, []byte, error) {
	key, err := os.ReadFile(keyFile)
	if err != nil || len(key) != 32 {
		return nil, nil, Fail(400, "BAD_REQUEST", "Backup encryption key is missing or invalid")
	}
	url := url.URL{Scheme: "file", Path: file}
	query := url.Query()
	query.Set("mode", "ro")
	query.Set("immutable", "1")
	query.Add("_pragma", "query_only(1)")
	query.Add("_pragma", "trusted_schema(0)")
	url.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", url.String())
	if err != nil {
		return nil, nil, err
	}
	db.SetMaxOpenConns(1)
	fail := func(err error) (*sql.DB, []byte, error) { db.Close(); return nil, nil, err }
	var version int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fail(err)
	}
	if version != 2 {
		return fail(Fail(400, "BAD_REQUEST", "Backup database schema is incompatible with this release"))
	}
	var integrity string
	if err = db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		return fail(Fail(400, "BAD_REQUEST", "Backup SQLite integrity check failed"))
	}
	return db, key, nil
}

func (a *App) restoreDatabase(ctx context.Context, source *sql.DB, key []byte) error {
	oldSecrets := &App{secretKey: key}
	restoredOptions := Object{}
	var controllerRaw string
	controllerErr := source.QueryRowContext(ctx, "SELECT data FROM compat_documents WHERE kind='controller' AND id='local'").Scan(&controllerRaw)
	if controllerErr != nil && !errors.Is(controllerErr, sql.ErrNoRows) {
		return controllerErr
	}
	if controllerErr == nil {
		if err := json.Unmarshal([]byte(controllerRaw), &restoredOptions); err != nil {
			return err
		}
		decoded, err := oldSecrets.transformSecrets(restoredOptions, false)
		if err != nil {
			return err
		}
		restoredOptions = decoded
	}
	preparedController, err := a.controllerForOptions(restoredOptions)
	if err != nil {
		return err
	}
	rows, err := a.SQL.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		return err
	}
	tables := []string{}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		if !sqlIdentifierPattern.MatchString(name) {
			rows.Close()
			return errors.New("unexpected application table name")
		}
		tables = append(tables, name)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	// Validate all source table kinds before touching the current database.
	for _, table := range tables {
		var kind string
		err = source.QueryRowContext(ctx, "SELECT type FROM sqlite_master WHERE name=?", table).Scan(&kind)
		if err != nil || kind != "table" {
			return Fail(400, "BAD_REQUEST", "Backup database is missing a required table: "+table)
		}
	}
	tx, err := a.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "PRAGMA defer_foreign_keys=ON"); err != nil {
		return err
	}
	// Re-encrypt imported settings under this installation's key. The live key
	// never changes, so concurrent readers cannot observe mismatched ciphertext.
	for _, table := range tables {
		if _, err = tx.ExecContext(ctx, `DELETE FROM "`+table+`"`); err != nil {
			return err
		}
	}
	for _, table := range tables {
		if table == "sessions" {
			continue
		} // Explicit restore invalidates every login.
		current, err := tx.QueryContext(ctx, `SELECT * FROM "`+table+`" LIMIT 0`)
		if err != nil {
			return err
		}
		columns, err := current.Columns()
		current.Close()
		if err != nil {
			return err
		}
		quoted := make([]string, len(columns))
		placeholders := make([]string, len(columns))
		for i, name := range columns {
			if !sqlIdentifierPattern.MatchString(name) {
				return errors.New("invalid database column")
			}
			quoted[i] = `"` + name + `"`
			placeholders[i] = "?"
		}
		query := `SELECT ` + strings.Join(quoted, ",") + ` FROM "` + table + `"`
		incoming, err := source.QueryContext(ctx, query)
		if err != nil {
			return Fail(400, "BAD_REQUEST", "Backup table columns do not match this release")
		}
		insert := `INSERT INTO "` + table + `" (` + strings.Join(quoted, ",") + `) VALUES (` + strings.Join(placeholders, ",") + `)`
		for incoming.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err = incoming.Scan(pointers...); err != nil {
				incoming.Close()
				return err
			}
			if table == "compat_documents" {
				for i, name := range columns {
					if name == "data" {
						var doc Object
						raw := values[i]
						var text string
						switch v := raw.(type) {
						case []byte:
							text = string(v)
						case string:
							text = v
						default:
							incoming.Close()
							return errors.New("invalid backup document")
						}
						if err = json.Unmarshal([]byte(text), &doc); err != nil {
							incoming.Close()
							return err
						}
						doc, err = oldSecrets.transformSecrets(doc, false)
						if err == nil {
							doc, err = a.transformSecrets(doc, true)
						}
						if err != nil {
							incoming.Close()
							return err
						}
						encoded, e := json.Marshal(doc)
						if e != nil {
							incoming.Close()
							return e
						}
						values[i] = string(encoded)
					}
				}
			}
			if _, err = tx.ExecContext(ctx, insert, values...); err != nil {
				incoming.Close()
				return fmt.Errorf("restore %s: %w", table, err)
			}
		}
		err = incoming.Err()
		incoming.Close()
		if err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM compat_member_status_states"); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	a.Controller.(*SwitchingController).replace(preparedController)
	return nil
}
