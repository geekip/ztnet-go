// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// Central credentials are per account. Never forward them to local controllers,
// redirects, private addresses, or an environment-provided HTTP proxy.
func (a *App) centralRequest(ctx context.Context, actor *Actor, method, path string, body any) (any, error) {
	doc, err := a.Doc(ctx, "user", Str(actor.ID))
	if err != nil {
		return nil, err
	}
	options := Merge(DefaultUserOptions(), Obj(doc["options"]))
	key := strings.TrimSpace(Str(options["ztCentralApiKey"]))
	if key == "" {
		return nil, Fail(400, "BAD_REQUEST", "Configure your ZeroTier Central API key in account settings")
	}
	u, err := url.Parse(Str(options["ztCentralApiUrl"]))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, Fail(400, "BAD_REQUEST", "ZeroTier Central URL must be an HTTPS URL without credentials, query or fragment")
	}
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "..") {
		return nil, errors.New("invalid Central API path")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	transport := &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 15 * time.Second}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, errors.New("Cannot resolve ZeroTier Central host")
		}
		for _, ip := range addresses {
			if !centralPublicIP(ip) {
				return nil, errors.New("ZeroTier Central host must resolve only to public addresses")
			}
		}
		var last error
		for _, ip := range addresses {
			connection, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return connection, nil
			}
			last = err
		}
		if last == nil {
			last = errors.New("ZeroTier Central host has no public address")
		}
		return nil, last
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(u.String(), "/")+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "token "+key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, Fail(502, "BAD_GATEWAY", "Cannot connect to ZeroTier Central")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, Fail(502, "BAD_GATEWAY", fmt.Sprintf("ZeroTier Central returned HTTP %d", resp.StatusCode))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (16<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 16<<20 {
		return nil, errors.New("Central response exceeds size limit")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return Object{}, nil
	}
	var result any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&result); err != nil {
		return nil, errors.New("Central returned invalid JSON")
	}
	return result, nil
}

func centralPublicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, raw := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32"} {
		if netip.MustParsePrefix(raw).Contains(ip) {
			return false
		}
	}
	return true
}

func flattenCentral(value any, member bool) Object {
	raw := Obj(value)
	result := Merge(Obj(raw["config"]), raw)
	delete(result, "config")
	if member {
		result["nodeId"] = raw["id"]
		if Str(Obj(raw["config"])["id"]) != "" {
			result["id"] = Obj(raw["config"])["id"]
		} else if Str(raw["nodeId"]) != "" {
			result["id"] = raw["nodeId"]
		}
	} else {
		result["nwid"] = raw["id"]
		result["id"] = raw["id"]
	}
	return result
}

func (a *App) getNetworkCore(ctx context.Context, actor *Actor, nwid string, central bool) (Object, error) {
	if err := networkID(nwid); err != nil {
		return nil, err
	}
	if !central {
		return a.Controller.Network(ctx, nwid)
	}
	v, err := a.centralRequest(ctx, actor, http.MethodGet, "/network/"+nwid, nil)
	if err != nil {
		return nil, err
	}
	return flattenCentral(v, false), nil
}

func (a *App) updateNetworkCore(ctx context.Context, actor *Actor, nwid string, central bool, patch Object) (Object, error) {
	if err := networkID(nwid); err != nil {
		return nil, err
	}
	if !central {
		return a.Controller.UpdateNetwork(ctx, nwid, patch)
	}
	config, extra := Object{}, Object{}
	for k, v := range patch {
		switch k {
		case "description", "rulesSource", "capabilitiesByName", "tagsByName":
			extra[k] = v
		default:
			config[k] = v
		}
	}
	if len(config) > 0 {
		extra["config"] = config
	}
	v, err := a.centralRequest(ctx, actor, http.MethodPost, "/network/"+nwid, extra)
	if err != nil {
		return nil, err
	}
	return flattenCentral(v, false), nil
}

func (a *App) getMemberCore(ctx context.Context, actor *Actor, nwid, nodeid string, central bool) (Object, error) {
	if err := networkID(nwid); err != nil {
		return nil, err
	}
	if err := memberID(nodeid); err != nil {
		return nil, err
	}
	if !central {
		return a.Controller.Member(ctx, nwid, nodeid)
	}
	v, err := a.centralRequest(ctx, actor, http.MethodGet, "/network/"+nwid+"/member/"+nodeid, nil)
	if err != nil {
		return nil, err
	}
	out := flattenCentral(v, true)
	out["id"] = nodeid
	out["nwid"] = nwid
	return out, nil
}

func (a *App) updateMemberCore(ctx context.Context, actor *Actor, nwid, nodeid string, central bool, patch Object) (Object, error) {
	if err := networkID(nwid); err != nil {
		return nil, err
	}
	if err := memberID(nodeid); err != nil {
		return nil, err
	}
	if !central {
		return a.Controller.UpdateMember(ctx, nwid, nodeid, patch)
	}
	config, extra := Object{}, Object{}
	for k, v := range patch {
		switch k {
		case "name", "description", "hidden":
			extra[k] = v
		default:
			config[k] = v
		}
	}
	if len(config) > 0 {
		extra["config"] = config
	}
	v, err := a.centralRequest(ctx, actor, http.MethodPost, "/network/"+nwid+"/member/"+nodeid, extra)
	if err != nil {
		return nil, err
	}
	out := flattenCentral(v, true)
	out["id"] = nodeid
	out["nwid"] = nwid
	return out, nil
}
