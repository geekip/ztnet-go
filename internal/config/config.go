// SPDX-License-Identifier: GPL-3.0-only
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	HTTP     HTTP     `json:"http"`
	Database Database `json:"database"`
	ZeroTier ZeroTier `json:"zerotier"`
}

type HTTP struct {
	Listen       string `json:"listen"`
	SecureCookie bool   `json:"secure_cookie"`
}

type Database struct {
	Path string `json:"path"`
}

type ZeroTier struct {
	URL            string `json:"url"`
	TokenFile      string `json:"token_file"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

func Load(path string) (Config, error) {
	cfg := Config{
		HTTP:     HTTP{Listen: "127.0.0.1:3000"},
		Database: Database{Path: "./data/ztnet.db"},
		ZeroTier: ZeroTier{
			URL: "http://127.0.0.1:9993", TokenFile: "/var/lib/zerotier-one/authtoken.secret",
			TimeoutSeconds: 10,
		},
	}
	file, err := os.Open(path)
	if err != nil {
		return cfg, fmt.Errorf("open configuration: %w", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, 1<<20))
	decoder.DisallowUnknownFields()
	object := &cfg
	if err := decoder.Decode(&object); err != nil {
		return cfg, fmt.Errorf("decode configuration: %w", err)
	}
	if object == nil {
		return cfg, errors.New("configuration must be a JSON object")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return cfg, errors.New("configuration must contain one JSON object")
	}
	if _, _, err := net.SplitHostPort(cfg.HTTP.Listen); err != nil {
		return cfg, fmt.Errorf("http.listen must be host:port: %w", err)
	}
	if strings.TrimSpace(cfg.Database.Path) == "" || strings.TrimSpace(cfg.ZeroTier.TokenFile) == "" {
		return cfg, errors.New("database.path and zerotier.token_file must not be empty")
	}
	if cfg.ZeroTier.TimeoutSeconds < 1 || cfg.ZeroTier.TimeoutSeconds > 120 {
		return cfg, errors.New("zerotier.timeout_seconds must be between 1 and 120")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return cfg, err
	}
	base := filepath.Dir(absolute)
	for _, value := range []*string{&cfg.Database.Path, &cfg.ZeroTier.TokenFile} {
		if !filepath.IsAbs(*value) {
			*value = filepath.Join(base, *value)
		}
	}
	return cfg, nil
}
