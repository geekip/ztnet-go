// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (a *App) RegisterPlanet() {
	a.Register("admin.getIdentity", false, "admin", func(_ context.Context, _ *Actor, _ Object) (any, error) {
		identity, err := os.ReadFile(filepath.Join(a.Config.ZeroTierHome, "identity.public"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		ip := "External IP"
		if parsed, e := url.Parse(a.Config.PublicURL); e == nil {
			if addr, e := netip.ParseAddr(parsed.Hostname()); e == nil {
				ip = addr.String()
			}
		}
		return Object{"ip": ip, "identity": strings.TrimSpace(string(identity))}, nil
	})
	a.Register("admin.getPlanet", false, "admin", func(ctx context.Context, _ *Actor, _ Object) (any, error) {
		p, e := a.Doc(ctx, "planet", "1")
		if len(p) == 0 {
			return nil, e
		}
		return p, e
	})
	a.Register("admin.makeWorld", true, "admin", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		return a.installWorld(ctx, actor, in, nil)
	})
	a.Register("admin.resetWorld", true, "admin", a.resetWorld)
}

func readOptional(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

func (a *App) installWorld(ctx context.Context, actor *Actor, in Object, imported map[string][]byte) (any, error) {
	roots, err := normalizeRoots(in["rootNodes"])
	if err != nil {
		return nil, err
	}
	home := a.Config.ZeroTierHome
	if home == "" || !filepath.IsAbs(home) {
		return nil, Fail(400, "BAD_REQUEST", "Configure an absolute ZeroTier home directory")
	}
	identity, err := os.ReadFile(filepath.Join(home, "identity.public"))
	if err != nil {
		return nil, Fail(400, "BAD_REQUEST", "ZeroTier identity.public is missing or unreadable")
	}
	if _, err = publicIdentity(string(identity)); err != nil {
		return nil, err
	}
	previous, err := a.Doc(ctx, "planet", "1")
	if err != nil {
		return nil, err
	}
	id, birth := uint64(Num(in["plID"])), uint64(Num(in["plBirth"]))
	recommended := true
	if value, ok := in["plRecommend"]; ok {
		recommended = Bool(value)
	}
	if Num(in["plID"]) < 0 || Num(in["plBirth"]) < 0 || Num(in["plID"]) > 9007199254740991 || Num(in["plBirth"]) > 9007199254740991 {
		return nil, Fail(400, "BAD_REQUEST", "Planet ID and timestamp must be positive safe integers")
	}
	if recommended {
		if id == 0 {
			id = uint64(Num(previous["plID"]))
		}
		for id == 0 || id == 149604618 || id == 227883110 {
			var b [4]byte
			if _, err = rand.Read(b[:]); err != nil {
				return nil, err
			}
			id = uint64(binary.BigEndian.Uint32(b[:]))
		}
		if birth == 0 {
			birth = uint64(time.Now().UnixMilli())
		}
		if id == uint64(Num(previous["plID"])) && birth <= uint64(Num(previous["plBirth"])) {
			birth = uint64(Num(previous["plBirth"])) + 1
		}
	} else if id == 0 || birth == 0 {
		return nil, Fail(400, "BAD_REQUEST", "Manual Planet generation requires a nonzero ID and timestamp")
	}
	if len(previous) > 0 && id == uint64(Num(previous["plID"])) && birth <= uint64(Num(previous["plBirth"])) {
		return nil, Fail(400, "BAD_REQUEST", "The updated Planet timestamp must increase")
	}
	mkworld := filepath.Join(home, "zt-mkworld")
	current := imported["current.c25519"]
	signing := imported["previous.c25519"]
	if current == nil {
		current, err = readOptional(filepath.Join(mkworld, "current.c25519"))
		if err != nil {
			return nil, err
		}
	}
	if current == nil {
		current, err = newWorldKey()
		if err != nil {
			return nil, err
		}
	}
	if signing == nil {
		signing = current
	}
	world, err := encodeWorld(id, birth, roots, signing, current)
	if err != nil {
		return nil, err
	}
	config := Object{"id": 1, "plID": id, "plBirth": birth, "plRecommend": recommended, "rootNodes": roots, "signing": []string{"previous.c25519", "current.c25519"}, "output": "planet.custom"}
	encoded, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return nil, err
	}
	localPath := filepath.Join(home, "local.conf")
	localRaw, err := readOptional(localPath)
	if err != nil {
		return nil, err
	}
	local := Object{}
	if len(localRaw) > 0 {
		if err = json.Unmarshal(localRaw, &local); err != nil || local == nil {
			return nil, Fail(400, "BAD_REQUEST", "Existing ZeroTier local.conf is not a JSON object")
		}
	}
	ports := []uint16{}
	for _, root := range roots {
		if Str(root["identity"]) == strings.TrimSpace(string(identity)) {
			for _, endpoint := range Strings(root["endpoints"]) {
				_, port, _ := worldEndpoint(endpoint)
				found := false
				for _, p := range ports {
					if p == port {
						found = true
					}
				}
				if !found {
					ports = append(ports, port)
				}
			}
		}
	}
	files := map[string][]byte{filepath.Join(mkworld, "mkworld.config.json"): encoded, filepath.Join(mkworld, "previous.c25519"): signing, filepath.Join(mkworld, "current.c25519"): current, filepath.Join(mkworld, "planet.custom"): world, filepath.Join(home, "planet"): world}
	if len(ports) > 0 {
		settings := Copy(Obj(local["settings"]))
		settings["primaryPort"] = ports[0]
		if len(ports) > 1 {
			settings["secondaryPort"] = ports[1]
			settings["allowSecondaryPort"] = true
		}
		local["settings"] = settings
		files[localPath], err = json.MarshalIndent(local, "", "  ")
		if err != nil {
			return nil, err
		}
	}
	// Preserve the original state once, including the absence of a file.
	backupPath := filepath.Join(home, "planet_backup", "ztnet-original.json")
	backupRaw, err := readOptional(backupPath)
	if err != nil {
		return nil, err
	}
	if backupRaw == nil {
		planet, err := readOptional(filepath.Join(home, "planet"))
		if err != nil {
			return nil, err
		}
		snapshot := map[string][]byte{"planet": planet, "local.conf": localRaw}
		files[backupPath], err = json.Marshal(snapshot)
		if err != nil {
			return nil, err
		}
	}
	rollback, err := applyFiles(files)
	if err != nil {
		return nil, err
	}
	options, err := a.Settings(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	options["customPlanetUsed"] = true
	options["planetId"] = 1
	tx, err := a.SQL.BeginTx(ctx, nil)
	if err != nil {
		rollback()
		return nil, err
	}
	defer tx.Rollback()
	if err = a.saveAccountDocTx(ctx, tx, "planet", "1", config); err == nil {
		err = a.saveAccountDocTx(ctx, tx, "settings", "global", options)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		rollback()
		return nil, err
	}
	a.Record(ctx, actor, "planet.generated", Str(id), "")
	config["restartRequired"] = true
	return config, nil
}

func (a *App) resetWorld(ctx context.Context, actor *Actor, _ Object) (any, error) {
	home := a.Config.ZeroTierHome
	backup := filepath.Join(home, "planet_backup", "ztnet-original.json")
	data, err := os.ReadFile(backup)
	if err != nil {
		return nil, Fail(400, "BAD_REQUEST", "The original Planet backup is missing; restore it from your backup archive")
	}
	var original map[string][]byte
	if err = json.Unmarshal(data, &original); err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, name := range []string{"planet", "local.conf"} {
		value, ok := original[name]
		if !ok {
			return nil, errors.New("original Planet snapshot is incomplete")
		}
		files[filepath.Join(home, name)] = value
	}
	rollback, err := applyFiles(files)
	if err != nil {
		return nil, err
	}
	options, err := a.Settings(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	options["customPlanetUsed"] = false
	options["planetId"] = nil
	tx, err := a.SQL.BeginTx(ctx, nil)
	if err != nil {
		rollback()
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM compat_documents WHERE kind='planet' AND id='1'"); err == nil {
		err = a.saveAccountDocTx(ctx, tx, "settings", "global", options)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		rollback()
		return nil, err
	}
	// Keep signing keys and the recovery snapshot: a later update can reuse them.
	a.Record(ctx, actor, "planet.reset", "planet", "")
	return Object{"success": true, "message": "Original Planet restored. Restart ZeroTier to activate it.", "restartRequired": true}, nil
}

func (a *App) planetDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "HEAD" {
		HTTPError(w, Fail(405, "METHOD_NOT_SUPPORTED", "Use GET"))
		return
	}
	path := filepath.Join(a.Config.ZeroTierHome, "planet")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		HTTPError(w, Fail(404, "NOT_FOUND", "Planet file not found"))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename=planet")
	http.ServeFile(w, r, path)
}

func (a *App) planetConfig(w http.ResponseWriter, r *http.Request) {
	actor, err := a.Actor(r)
	if err != nil {
		HTTPError(w, err)
		return
	}
	if actor.Role != "ADMIN" {
		HTTPError(w, Fail(403, "FORBIDDEN", "Administrator access is required"))
		return
	}
	if r.Method == "GET" {
		a.WriteMu.Lock()
		defer a.WriteMu.Unlock()
		actor, err = a.Actor(r)
		if err != nil {
			HTTPError(w, err)
			return
		}
		if actor.Role != "ADMIN" {
			HTTPError(w, Fail(403, "FORBIDDEN", "Administrator access is required"))
			return
		}
		var buffer bytes.Buffer
		archive := zip.NewWriter(&buffer)
		for _, name := range []string{"mkworld.config.json", "previous.c25519", "current.c25519", "planet.custom"} {
			data, err := os.ReadFile(filepath.Join(a.Config.ZeroTierHome, "zt-mkworld", name))
			if err != nil {
				HTTPError(w, Fail(404, "NOT_FOUND", "Planet configuration or signing key is missing"))
				return
			}
			f, err := archive.Create(name)
			if err != nil {
				HTTPError(w, err)
				return
			}
			if _, err = f.Write(data); err != nil {
				HTTPError(w, err)
				return
			}
		}
		if err = archive.Close(); err != nil {
			HTTPError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", "attachment; filename=zt-mkworld.zip")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(buffer.Bytes())
		return
	}
	if r.Method != "POST" {
		HTTPError(w, Fail(405, "METHOD_NOT_SUPPORTED", "Use GET or POST"))
		return
	}
	if err = csrf(r, actor); err != nil {
		HTTPError(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	if err = r.ParseMultipartForm(4 << 20); err != nil {
		HTTPError(w, Fail(400, "BAD_REQUEST", "Upload a Planet configuration ZIP smaller than 4 MiB"))
		return
	}
	defer r.MultipartForm.RemoveAll()
	f, _, err := r.FormFile("file")
	if err != nil {
		HTTPError(w, Fail(400, "BAD_REQUEST", "Missing file upload"))
		return
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 4<<20))
	if err != nil {
		HTTPError(w, err)
		return
	}
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		HTTPError(w, Fail(400, "BAD_REQUEST", "Invalid ZIP archive"))
		return
	}
	files := map[string][]byte{}
	if len(archive.File) > 4 {
		HTTPError(w, Fail(400, "BAD_REQUEST", "Planet ZIP contains unexpected files"))
		return
	}
	for _, entry := range archive.File {
		switch entry.Name {
		case "mkworld.config.json", "previous.c25519", "current.c25519", "planet.custom":
		default:
			HTTPError(w, Fail(400, "BAD_REQUEST", "Planet ZIP contains an unexpected path"))
			return
		}
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 > 1<<20 || files[entry.Name] != nil {
			HTTPError(w, Fail(400, "BAD_REQUEST", "Invalid ZIP entry"))
			return
		}
		reader, err := entry.Open()
		if err != nil {
			HTTPError(w, err)
			return
		}
		body, err := io.ReadAll(io.LimitReader(reader, (1<<20)+1))
		reader.Close()
		if err != nil || len(body) > 1<<20 {
			HTTPError(w, Fail(400, "BAD_REQUEST", "ZIP entry is invalid or too large"))
			return
		}
		files[entry.Name] = body
	}
	var config Object
	if err = json.Unmarshal(files["mkworld.config.json"], &config); err != nil || config == nil {
		HTTPError(w, Fail(400, "BAD_REQUEST", "mkworld.config.json is missing or invalid"))
		return
	}
	if (files["current.c25519"] == nil) != (files["previous.c25519"] == nil) {
		HTTPError(w, Fail(400, "BAD_REQUEST", "Import both signing keys together"))
		return
	}
	a.WriteMu.Lock()
	defer a.WriteMu.Unlock()
	actor, err = a.Actor(r)
	if err != nil {
		HTTPError(w, err)
		return
	}
	if actor.Role != "ADMIN" {
		HTTPError(w, Fail(403, "FORBIDDEN", "Administrator access is required"))
		return
	}
	if err = csrf(r, actor); err != nil {
		HTTPError(w, err)
		return
	}
	result, err := a.installWorld(r.Context(), actor, config, files)
	if err != nil {
		HTTPError(w, err)
		return
	}
	JSON(w, 200, Object{"message": "Planet configuration imported. Restart ZeroTier to activate it.", "restartRequired": true, "planet": result})
}
