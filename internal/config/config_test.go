// SPDX-License-Identifier: GPL-3.0-only
package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRelativePathsUseConfigDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"database":{"path":"state/app.db"},"zerotier":{"token_file":"keys/token"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.Path != filepath.Join(dir, "state/app.db") || cfg.ZeroTier.TokenFile != filepath.Join(dir, "keys/token") {
		t.Fatalf("paths resolved incorrectly: %+v", cfg)
	}
}

func TestRejectsConfigurationMistakes(t *testing.T) {
	for _, input := range []string{
		"null",
		`{"typo":true}`,
		`{} {}`,
		`{"http":{"listen":"missing-port"}}`,
		`{"database":{"path":""}}`,
		`{"zerotier":{"timeout_seconds":0}}`,
	} {
		t.Run(input, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(file, []byte(input), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(file); err == nil {
				t.Fatalf("accepted invalid config %q", input)
			}
		})
	}
}
