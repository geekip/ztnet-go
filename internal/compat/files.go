// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

func atomicFile(path string, data []byte, mode fs.FileMode) error {
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return errors.New("refusing to replace a non-regular file")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".ztnet-write-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}

type fileState struct {
	data   []byte
	mode   fs.FileMode
	exists bool
}

// applyFiles rolls back the complete set when one write fails. Its returned
// rollback also allows a later database transaction failure to restore files.
func applyFiles(files map[string][]byte) (func(), error) {
	paths := make([]string, 0, len(files))
	before := map[string]fileState{}
	for path := range files {
		paths = append(paths, path)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			before[path] = fileState{}
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("refusing to replace a non-regular file")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		before[path] = fileState{data, info.Mode().Perm(), true}
	}
	sort.Strings(paths)
	changed := []string{}
	rollback := func() {
		for i := len(changed) - 1; i >= 0; i-- {
			path := changed[i]
			old := before[path]
			if old.exists {
				_ = atomicFile(path, old.data, old.mode)
			} else {
				_ = os.Remove(path)
			}
		}
	}
	for _, path := range paths {
		data := files[path]
		var err error
		if data == nil {
			err = os.Remove(path)
			if errors.Is(err, os.ErrNotExist) {
				err = nil
			}
		} else {
			mode := fs.FileMode(0600)
			if filepath.Base(path) == "planet" || filepath.Base(path) == "planet.custom" {
				mode = 0644
			}
			err = atomicFile(path, data, mode)
		}
		if err != nil {
			rollback()
			return nil, err
		}
		changed = append(changed, path)
	}
	return rollback, nil
}
