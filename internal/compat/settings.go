// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
)

func DefaultSettings() Object {
	return Object{
		"id": 1, "siteName": "ZTNET Go", "enableRegistration": true, "firstUserRegistration": true, "enablePersonalNetworks": true,
		"memberStatusLogEnabled": false, "memberStatusLogRetentionDays": 30, "memberStatusLogSampleInterval": 60, "memberStatusLogConnectionChanges": false, "activityLogRetentionDays": nil,
		"smtpHost": "", "smtpPort": "587", "smtpEmail": "", "smtpFromName": "ZTNET Go", "smtpUsername": "", "smtpPassword": nil, "smtpUseSSL": false, "smtpSecure": false, "smtpRequireTLS": false, "smtpIgnoreTLS": false, "smtpEncryption": "STARTTLS", "smtpUseAuthentication": true,
		"userRegistrationNotification": false, "welcomeMessageEnabled": false, "welcomeMessageTitle": "Welcome to ZTNET", "welcomeMessageBody": "", "customPlanetUsed": false, "planetId": nil,
	}
}
func (a *App) Settings(ctx context.Context) (Object, error) {
	o, e := a.Doc(ctx, "settings", "global")
	if e != nil {
		return nil, e
	}
	r := Merge(DefaultSettings(), o)
	r["id"] = 1
	return r, nil
}
func selectFields(o Object, keys ...string) Object {
	r := Object{}
	for _, k := range keys {
		r[k] = o[k]
	}
	return r
}
func safeSettings(o Object) Object {
	r := Copy(o)
	r["hasSmtpPassword"] = Str(o["smtpPassword"]) != ""
	r["smtpPassword"] = nil
	return r
}
func (a *App) RegisterSettings() {
	a.Register("settings.getAllOptions", false, "authenticated", func(ctx context.Context, _ *Actor, _ Object) (any, error) {
		o, e := a.Settings(ctx)
		return selectFields(o, "siteName", "enablePersonalNetworks", "memberStatusLogEnabled", "memberStatusLogConnectionChanges"), e
	})
	a.Register("settings.getPublicOptions", false, "public", func(ctx context.Context, _ *Actor, _ Object) (any, error) {
		o, e := a.Settings(ctx)
		return selectFields(o, "siteName"), e
	})
	registration := func(ctx context.Context, _ *Actor, _ Object) (any, error) {
		o, e := a.Settings(ctx)
		return Object{"enableRegistration": o["enableRegistration"], "oauthExclusiveLogin": Bool(os.Getenv("OAUTH_EXCLUSIVE_LOGIN")), "oauthAllowNewUsers": strings.ToLower(os.Getenv("OAUTH_ALLOW_NEW_USERS")) != "false"}, e
	}
	a.Register("settings.getAdminOptions", false, "authenticated", registration)
	a.Register("public.registrationAllowed", false, "public", registration)
	a.Register("public.getWelcomeMessage", false, "public", func(ctx context.Context, _ *Actor, _ Object) (any, error) {
		o, e := a.Settings(ctx)
		return selectFields(o, "welcomeMessageTitle", "welcomeMessageBody"), e
	})
	a.Register("admin.getAllOptions", false, "admin", func(ctx context.Context, _ *Actor, _ Object) (any, error) {
		o, e := a.Settings(ctx)
		return safeSettings(o), e
	})
	a.Register("admin.updateGlobalOptions", true, "admin", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		allowed := map[string]int{"siteName": 30, "welcomeMessageTitle": 50, "welcomeMessageBody": 350, "enableRegistration": 0, "firstUserRegistration": 0, "enablePersonalNetworks": 0, "userRegistrationNotification": 0, "welcomeMessageEnabled": 0}
		patch := Object{}
		for key, value := range in {
			limit, ok := allowed[key]
			if !ok {
				return nil, Fail(400, "BAD_REQUEST", "Unknown option: "+key)
			}
			if limit > 0 {
				if len([]rune(Str(value))) > limit {
					return nil, Fail(400, "BAD_REQUEST", key+" is too long")
				}
			} else if _, ok := value.(bool); !ok {
				return nil, Fail(400, "BAD_REQUEST", key+" must be a boolean")
			}
			patch[key] = value
		}
		if e := a.PatchDoc(ctx, "settings", "global", patch); e != nil {
			return nil, e
		}
		a.Record(ctx, actor, "settings.updated", "global", "")
		o, e := a.Settings(ctx)
		return safeSettings(o), e
	})
	a.Register("admin.setMail", true, "admin", a.setMail)
	a.Register("admin.getMailTemplates", false, "admin", func(ctx context.Context, _ *Actor, in Object) (any, error) {
		return a.MailTemplate(ctx, Str(in["template"]))
	})
	a.Register("admin.getDefaultMailTemplate", true, "admin", func(_ context.Context, _ *Actor, in Object) (any, error) {
		return DefaultMailTemplate(Str(in["template"]))
	})
	a.Register("admin.setMailTemplates", true, "admin", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		name := Str(in["type"])
		if _, e := DefaultMailTemplate(name); e != nil {
			return nil, e
		}
		var template Object
		if err := json.Unmarshal([]byte(Str(in["template"])), &template); err != nil {
			return nil, Fail(400, "BAD_REQUEST", "Template must be JSON with subject and body")
		}
		if len(Str(template["subject"])) > 500 || len(Str(template["body"])) > 256000 {
			return nil, Fail(400, "BAD_REQUEST", "Template is too large")
		}
		if err := a.PatchDoc(ctx, "settings", "global", Object{name: template}); err != nil {
			return nil, err
		}
		a.Record(ctx, actor, "mail.template.updated", name, "")
		o, e := a.Settings(ctx)
		return safeSettings(o), e
	})
	a.Register("admin.sendTestMail", true, "admin", func(ctx context.Context, actor *Actor, in Object) (any, error) {
		data := Object{"toEmail": actor.Profile["email"], "toName": actor.Profile["name"], "fromName": actor.Profile["name"], "fromAdmin": actor.Profile["name"], "fromOrganization": "Test Organization", "invitationLink": a.Config.PublicURL, "forgotLink": a.Config.PublicURL, "verifyLink": a.Config.PublicURL, "notificationMessage": "This is a test notification message", "nwid": "8056c2e21c000001", "accessTime": Now(), "ipAddress": "127.0.0.1", "browserInfo": "ZTNET Go test", "accountPageUrl": a.Config.PublicURL + "/user-settings/account"}
		if e := a.SendTemplate(ctx, Str(actor.Profile["email"]), Str(in["type"]), data); e != nil {
			return nil, e
		}
		return Object{"success": true, "message": "Test email sent successfully"}, nil
	})
}
func (a *App) setMail(ctx context.Context, actor *Actor, in Object) (any, error) {
	allowed := map[string]bool{}
	for _, k := range []string{"smtpHost", "smtpPort", "smtpSecure", "smtpEmail", "smtpFromName", "smtpPassword", "smtpUsername", "smtpUseSSL", "smtpIgnoreTLS", "smtpRequireTLS", "smtpEncryption", "smtpUseAuthentication"} {
		allowed[k] = true
	}
	for k, v := range in {
		if !allowed[k] {
			return nil, Fail(400, "BAD_REQUEST", "Unknown mail setting")
		}
		if s, ok := v.(string); ok && (len(s) > 4096 || strings.ContainsAny(s, "\r\n")) {
			return nil, Fail(400, "BAD_REQUEST", "Invalid mail setting")
		}
	}
	if v, ok := in["smtpPort"]; ok {
		p := int(Num(v))
		if p < 1 || p > 65535 {
			return nil, Fail(400, "BAD_REQUEST", "Invalid SMTP port")
		}
	}
	if v, ok := in["smtpEncryption"]; ok {
		switch Str(v) {
		case "NONE", "SSL", "STARTTLS":
		default:
			return nil, Fail(400, "BAD_REQUEST", "Invalid SMTP encryption")
		}
	}
	if host := Str(in["smtpHost"]); host != "" {
		if strings.ContainsAny(host, "/@?#") {
			return nil, Fail(400, "BAD_REQUEST", "SMTP host must be a hostname or IP address")
		}
		if strings.Contains(host, ":") && net.ParseIP(host) == nil {
			return nil, Fail(400, "BAD_REQUEST", "Put the SMTP port in smtpPort")
		}
	}
	if e := a.PatchDoc(ctx, "settings", "global", in); e != nil {
		return nil, e
	}
	a.Record(ctx, actor, "mail.settings.updated", "global", "")
	o, e := a.Settings(ctx)
	return safeSettings(o), e
}

var ErrMailNotConfigured = errors.New("SMTP is not configured")
