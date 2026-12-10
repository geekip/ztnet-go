// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func (a *App) loadSecretKey() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.secretKey) == 32 {
		return a.secretKey, nil
	}
	if a.Config.DataDir == "" {
		return nil, errors.New("data directory is required for encrypted settings")
	}
	if err := os.MkdirAll(a.Config.DataDir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(a.Config.DataDir, "master.key")
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		var count int
		if err := a.SQL.QueryRow("SELECT count(*) FROM compat_documents WHERE instr(data,'enc:v1:')>0").Scan(&count); err != nil {
			return nil, err
		}
		if count > 0 {
			return nil, errors.New("master.key is missing; restore the key together with the database")
		}
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			if errors.Is(e, os.ErrExist) {
				key, err = os.ReadFile(path)
			} else {
				return nil, e
			}
		} else {
			_, err = f.Write(key)
			if err == nil {
				err = f.Sync()
			}
			closeErr := f.Close()
			if err == nil {
				err = closeErr
			}
			if err != nil {
				_ = os.Remove(path)
				return nil, err
			}
			dir, e := os.Open(filepath.Dir(path))
			if e != nil {
				return nil, e
			}
			err = dir.Sync()
			closeErr = dir.Close()
			if err == nil {
				err = closeErr
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("master.key must contain exactly 32 bytes")
	}
	a.secretKey = key
	return key, nil
}
func (a *App) secret(value string, encrypt bool) (string, error) {
	if value == "" {
		return "", nil
	}
	if !encrypt && !strings.HasPrefix(value, "enc:v1:") {
		return value, nil
	}
	key, err := a.loadSecretKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if encrypt {
		nonce := make([]byte, gcm.NonceSize())
		if _, err = rand.Read(nonce); err != nil {
			return "", err
		}
		sealed := gcm.Seal(nonce, nonce, []byte(value), []byte("ztnet-go/settings/v1"))
		return "enc:v1:" + base64.RawStdEncoding.EncodeToString(sealed), nil
	}
	data, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(value, "enc:v1:"))
	if err != nil || len(data) < gcm.NonceSize() {
		return "", errors.New("invalid encrypted setting")
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], []byte("ztnet-go/settings/v1"))
	if err != nil {
		return "", errors.New("cannot decrypt settings; check master.key")
	}
	return string(plain), nil
}
func (a *App) transformSecrets(obj Object, encrypt bool) (Object, error) {
	out := Copy(obj)
	for k, v := range out {
		if nested, ok := v.(map[string]any); ok {
			n, err := a.transformSecrets(nested, encrypt)
			if err != nil {
				return nil, err
			}
			out[k] = n
			continue
		}
		switch k {
		case "smtpPassword", "ztCentralApiKey", "twoFactorSecret", "pendingTwoFactorSecret", "localControllerSecret", "oauthClientSecret", "oauthSecret", "secret", "pendingSecret", "clientSecret", "codeVerifier":
			if value, ok := v.(string); ok {
				result, err := a.secret(value, encrypt)
				if err != nil {
					return nil, err
				}
				out[k] = result
			}
		}
	}
	return out, nil
}
