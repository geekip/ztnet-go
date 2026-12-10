// SPDX-License-Identifier: GPL-3.0-only
package compat

// Independent Go encoder for the public ZeroTier World wire format documented
// in ZeroTierOne node/{World,Identity,InetAddress}.hpp and ECC.cpp (MPL-2.0).
// This does not depend on the separate AGPL ztmkworld implementation.
import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net/netip"
	"strconv"
	"strings"
)

func newWorldKey() ([]byte, error) {
	dh, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	key := make([]byte, 0, 128)
	key = append(key, dh.PublicKey().Bytes()...)
	key = append(key, pub...)
	key = append(key, dh.Bytes()...)
	key = append(key, priv.Seed()...)
	return key, nil
}

func checkWorldKey(key []byte) error {
	if len(key) != 128 {
		return Fail(400, "BAD_REQUEST", "Planet signing keys must contain 128 bytes")
	}
	dh, err := ecdh.X25519().NewPrivateKey(key[64:96])
	if err != nil {
		return err
	}
	pub := ed25519.NewKeyFromSeed(key[96:128]).Public().(ed25519.PublicKey)
	if !bytes.Equal(dh.PublicKey().Bytes(), key[:32]) || !bytes.Equal(pub, key[32:64]) {
		return Fail(400, "BAD_REQUEST", "Planet signing key public and private parts do not match")
	}
	return nil
}

func publicIdentity(raw string) ([]byte, error) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 3 || len(parts[0]) != 10 || parts[1] != "0" || len(parts[2]) != 128 {
		return nil, Fail(400, "BAD_REQUEST", "A public ZeroTier identity must have the form nodeid:0:publickey")
	}
	id, err := hex.DecodeString(parts[0])
	if err != nil || bytes.Equal(id, make([]byte, 5)) || id[0] == 255 {
		return nil, Fail(400, "BAD_REQUEST", "Invalid root node address")
	}
	pub, err := hex.DecodeString(parts[2])
	if err != nil {
		return nil, Fail(400, "BAD_REQUEST", "Invalid root public key")
	}
	result := append(append(append([]byte{}, id...), 0), pub...)
	return append(result, 0), nil
}

func worldEndpoint(raw string) (netip.Addr, uint16, error) {
	ipText, portText, ok := strings.Cut(strings.TrimSpace(raw), "/")
	if !ok {
		return netip.Addr{}, 0, Fail(400, "BAD_REQUEST", "Planet endpoints must use IP/port")
	}
	ip, err := netip.ParseAddr(strings.Trim(ipText, "[]"))
	if err != nil || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
		return netip.Addr{}, 0, Fail(400, "BAD_REQUEST", "Invalid Planet endpoint IP")
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return netip.Addr{}, 0, Fail(400, "BAD_REQUEST", "Invalid Planet endpoint port")
	}
	return ip.Unmap(), uint16(port), nil
}

func normalizeRoots(value any) ([]Object, error) {
	roots := Arr(value)
	if len(roots) < 1 || len(roots) > 4 {
		return nil, Fail(400, "BAD_REQUEST", "A Planet must contain between 1 and 4 root nodes")
	}
	out := make([]Object, 0, len(roots))
	seen := map[string]bool{}
	for _, item := range roots {
		root := Obj(item)
		identity := strings.TrimSpace(Str(root["identity"]))
		raw, err := publicIdentity(identity)
		if err != nil {
			return nil, err
		}
		id := hex.EncodeToString(raw[:5])
		if seen[id] {
			return nil, Fail(400, "BAD_REQUEST", "Root node identities must be unique")
		}
		seen[id] = true
		endpoints := []string{}
		endpointSeen := map[string]bool{}
		for _, entry := range Strings(root["endpoints"]) {
			for _, ep := range strings.Split(entry, ",") {
				ip, port, err := worldEndpoint(ep)
				if err != nil {
					return nil, err
				}
				canonical := ip.String() + "/" + strconv.Itoa(int(port))
				if !endpointSeen[canonical] {
					endpoints = append(endpoints, canonical)
					endpointSeen[canonical] = true
				}
			}
		}
		if len(endpoints) < 1 || len(endpoints) > 32 {
			return nil, Fail(400, "BAD_REQUEST", "Each root requires 1 to 32 endpoints")
		}
		if len(Str(root["comments"])) > 1000 {
			return nil, Fail(400, "BAD_REQUEST", "Root comments are too long")
		}
		out = append(out, Object{"identity": identity, "endpoints": endpoints, "comments": Str(root["comments"])})
	}
	return out, nil
}

func encodeWorld(id, birth uint64, roots []Object, signing, next []byte) ([]byte, error) {
	if id == 0 || birth == 0 {
		return nil, errors.New("world ID and timestamp must be positive")
	}
	if err := checkWorldKey(signing); err != nil {
		return nil, err
	}
	if err := checkWorldKey(next); err != nil {
		return nil, err
	}
	if len(roots) < 1 || len(roots) > 4 {
		return nil, errors.New("invalid world root count")
	}
	header := []byte{1}
	header = binary.BigEndian.AppendUint64(header, id)
	header = binary.BigEndian.AppendUint64(header, birth)
	header = append(header, next[:64]...)
	tail := []byte{byte(len(roots))}
	for _, root := range roots {
		identity, err := publicIdentity(Str(root["identity"]))
		if err != nil {
			return nil, err
		}
		tail = append(tail, identity...)
		endpoints := Strings(root["endpoints"])
		tail = append(tail, byte(len(endpoints)))
		for _, ep := range endpoints {
			ip, port, err := worldEndpoint(ep)
			if err != nil {
				return nil, err
			}
			family := byte(6)
			if ip.Is4() {
				family = 4
			}
			tail = append(tail, family)
			tail = append(tail, ip.AsSlice()...)
			tail = binary.BigEndian.AppendUint16(tail, port)
		}
	}
	preimage := bytes.Repeat([]byte{0x7f}, 8)
	preimage = append(preimage, header...)
	preimage = append(preimage, tail...)
	preimage = append(preimage, bytes.Repeat([]byte{0xf7}, 8)...)
	digest := sha512.Sum512(preimage)
	signature := ed25519.Sign(ed25519.NewKeyFromSeed(signing[96:]), digest[:32])
	signature = append(signature, digest[:32]...)
	return append(append(header, signature...), tail...), nil
}
