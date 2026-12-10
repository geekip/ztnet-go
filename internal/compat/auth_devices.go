// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"net"
	"net/http"
	"regexp"
	"strings"

	"github.com/geekip/ztnet-go/internal/store"
)

const DeviceCookieName = "next-auth.did-token"

// TrackSessionDevice records an authenticated browser and binds its sessions to
// the device for explicit revocation. Forwarded IP headers are deliberately not
// trusted; a reverse proxy should set RemoteAddr through trusted middleware.
func (a *App) TrackSessionDevice(ctx context.Context, actor *Actor, r *http.Request, session store.Session) (string, error) {
	deviceID := ""
	if c, e := r.Cookie(DeviceCookieName); e == nil && len(c.Value) == 32 {
		deviceID = c.Value
	}
	doc := Object{}
	var e error
	if deviceID != "" {
		doc, e = a.Doc(ctx, "device", deviceID)
		if e != nil {
			return "", e
		}
		if Str(doc["userId"]) != Str(actor.ID) {
			deviceID = ""
			doc = Object{}
		}
	}
	isNew := deviceID == ""
	if isNew {
		deviceID = ID()
		doc = Object{"id": deviceID, "deviceId": deviceID, "userId": Str(actor.ID), "createdAt": Now()}
	}
	ua := r.UserAgent()
	if len(ua) > 2048 {
		ua = ua[:2048]
	}
	ip, _, e := net.SplitHostPort(r.RemoteAddr)
	if e != nil {
		ip = r.RemoteAddr
	}
	oldIP := Str(doc["ipAddress"])
	osName, osVersion, browser, browserVersion, deviceType := parseDeviceUA(ua)
	hashes := Strings(doc["sessionHashes"])
	hashes = append(hashes, tokenDigest(session.Token))
	if len(hashes) > 32 {
		for _, hash := range hashes[:len(hashes)-32] {
			if _, e := a.SQL.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=? AND token_hash=?", actor.ID, hash); e != nil {
				return "", e
			}
		}
		hashes = hashes[len(hashes)-32:]
	}
	doc = Merge(doc, Object{"userAgent": ua, "deviceType": deviceType, "ipAddress": ip, "location": nil, "browser": browser, "browserVersion": browserVersion, "os": osName, "osVersion": osVersion, "lastActive": Now(), "isActive": true, "sessionHash": tokenDigest(session.Token), "sessionHashes": hashes})
	if e = a.SaveDoc(ctx, "device", deviceID, doc); e != nil {
		return "", e
	}
	stored, e := a.Doc(ctx, "user", Str(actor.ID))
	if e != nil {
		return "", e
	}
	options := Merge(DefaultUserOptions(), Obj(stored["options"]))
	if Str(stored["lastLogin"]) != "" {
		template := ""
		if isNew && Bool(options["newDeviceNotification"]) {
			template = "NewDeviceNotification"
		} else if oldIP != "" && oldIP != ip && Bool(options["deviceIpChangeNotification"]) {
			template = "DeviceIpChangeNotification"
		}
		if template != "" {
			_ = a.SendTemplate(ctx, Str(actor.Profile["email"]), template, Object{"toEmail": actor.Profile["email"], "accessTime": Now(), "ipAddress": ip, "browserInfo": ua, "accountPageUrl": a.baseURL() + "/user-settings/?tab=account"})
		}
	}
	return deviceID, nil
}

func parseDeviceUA(ua string) (osName, osVersion, browser, browserVersion, deviceType string) {
	osName, osVersion, browser, browserVersion, deviceType = "Unknown", "", "Unknown", "", "Desktop"
	lower := strings.ToLower(ua)
	switch {
	case strings.Contains(lower, "android"):
		osName = "Android"
		deviceType = "Mobile"
	case strings.Contains(lower, "iphone") || strings.Contains(lower, "ipad"):
		osName = "iOS"
		deviceType = "Mobile"
	case strings.Contains(lower, "windows"):
		osName = "Windows"
	case strings.Contains(lower, "mac os"):
		osName = "macOS"
	case strings.Contains(lower, "linux"):
		osName = "Linux"
	}
	for _, candidate := range []struct{ prefix, name string }{{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Version/", "Safari"}} {
		if i := strings.Index(ua, candidate.prefix); i >= 0 {
			browser = candidate.name
			v := ua[i+len(candidate.prefix):]
			browserVersion = regexp.MustCompile(`^[0-9.]+`).FindString(v)
			break
		}
	}
	return
}
