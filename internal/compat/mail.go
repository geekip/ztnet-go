// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"bytes"
	"context"
	"crypto/tls"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
)

// These template bodies are retained from the pinned GPL-3.0 ZTNET source.
//
//go:embed assets/mail-defaults.json
var defaultMailJSON []byte

// EJS is used inside an isolated JS runtime with no filesystem/network bindings.
// Its Apache-2.0 license is distributed in assets/EJS-LICENSE and release notices.
//
//go:embed assets/ejs.js
var ejsSource string

var ejsProgram *goja.Program
var ejsCompileErr error
var ejsOnce sync.Once
var organizationMailVariable = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_]+)\s*\}\}`)

func renderOrganizationMail(template string, data Object, escapeHTML bool) string {
	return organizationMailVariable.ReplaceAllStringFunc(template, func(match string) string {
		parts := organizationMailVariable.FindStringSubmatch(match)
		value := Str(data[parts[1]])
		if escapeHTML {
			return html.EscapeString(value)
		}
		return strings.NewReplacer("\r", " ", "\n", " ").Replace(value)
	})
}

func templateKey(name string) string {
	aliases := map[string]string{"InviteUser": "inviteUserTemplate", "ForgotPassword": "forgotPasswordTemplate", "VerifyEmail": "verifyEmailTemplate", "Notification": "notificationTemplate", "InviteOrganization": "inviteOrganizationTemplate", "NewDeviceNotification": "newDeviceNotificationTemplate", "DeviceIpChangeNotification": "deviceIpChangeNotificationTemplate"}
	if key, ok := aliases[name]; ok {
		return key
	}
	return name
}

func DefaultMailTemplate(name string) (Object, error) {
	var defaults map[string]Object
	if err := json.Unmarshal(defaultMailJSON, &defaults); err != nil {
		return nil, err
	}
	value, ok := defaults[templateKey(name)]
	if !ok {
		return nil, Fail(400, "BAD_REQUEST", "Unknown email template")
	}
	return value, nil
}

func (a *App) MailTemplate(ctx context.Context, name string) (Object, error) {
	key := templateKey(name)
	def, err := DefaultMailTemplate(key)
	if err != nil {
		return nil, err
	}
	options, err := a.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if s, ok := options[key].(string); ok && s != "" {
		var custom Object
		if err := json.Unmarshal([]byte(s), &custom); err != nil {
			return nil, Fail(400, "BAD_REQUEST", "Saved email template is invalid JSON")
		}
		return custom, nil
	}
	if custom := Obj(options[key]); len(custom) > 0 {
		return custom, nil
	}
	return def, nil
}

func renderMail(template string, data Object) (string, error) {
	ejsOnce.Do(func() { ejsProgram, ejsCompileErr = goja.Compile("ejs.js", ejsSource, false) })
	if ejsCompileErr != nil {
		return "", ejsCompileErr
	}
	vm := goja.New()
	timer := time.AfterFunc(time.Second, func() { vm.Interrupt("Email template exceeded execution limit") })
	defer timer.Stop()
	if _, err := vm.RunProgram(ejsProgram); err != nil {
		return "", err
	}
	render, ok := goja.AssertFunction(vm.Get("ejs").ToObject(vm).Get("render"))
	if !ok {
		return "", errors.New("EJS renderer is unavailable")
	}
	result, err := render(goja.Undefined(), vm.ToValue(template), vm.ToValue(data))
	if err != nil {
		return "", Fail(400, "BAD_REQUEST", "Email template could not be rendered; check its variables and EJS syntax")
	}
	if len(result.String()) > 1<<20 {
		return "", Fail(400, "BAD_REQUEST", "Rendered email is too large")
	}
	return result.String(), nil
}

func (a *App) SendTemplate(ctx context.Context, to, name string, data Object) error {
	settings, err := a.Settings(ctx)
	if err != nil {
		return err
	}
	host := Str(settings["smtpHost"])
	if host == "" {
		return ErrMailNotConfigured
	}
	var template Object
	if strings.HasPrefix(name, "organization:") {
		template = Obj(data["template"])
		if len(template) == 0 {
			return Fail(400, "BAD_REQUEST", "Organization notification template is missing")
		}
	} else {
		template, err = a.MailTemplate(ctx, name)
		if err != nil {
			return err
		}
	}
	data = Copy(data)
	if _, ok := data["toEmail"]; !ok {
		data["toEmail"] = to
	}
	data["siteName"] = settings["siteName"]
	var subject, body string
	if strings.HasPrefix(name, "organization:") {
		subject = renderOrganizationMail(Str(template["subject"]), data, false)
		body = renderOrganizationMail(Str(template["body"]), data, true)
		return sendSMTP(ctx, settings, to, subject, body)
	}
	subject, err = renderMail(Str(template["subject"]), data)
	if err != nil {
		return err
	}
	body, err = renderMail(Str(template["body"]), data)
	if err != nil {
		return err
	}
	return sendSMTP(ctx, settings, to, subject, body)
}

func sendSMTP(ctx context.Context, settings Object, to, subject, body string) error {
	if strings.ContainsAny(subject, "\r\n") || strings.ContainsAny(to, "\r\n") {
		return Fail(400, "BAD_REQUEST", "Invalid email header")
	}
	recipient, err := mail.ParseAddress(to)
	if err != nil {
		return Fail(400, "BAD_REQUEST", "A valid recipient email address is required")
	}
	from, err := mail.ParseAddress(Str(settings["smtpEmail"]))
	if err != nil {
		return Fail(400, "BAD_REQUEST", "A valid SMTP sender email is required")
	}
	from.Name = Str(settings["smtpFromName"])
	if strings.ContainsAny(from.Name, "\r\n") {
		return Fail(400, "BAD_REQUEST", "Invalid sender name")
	}
	host := Str(settings["smtpHost"])
	port := Str(settings["smtpPort"])
	if port == "" {
		port = "587"
	}
	if host == "" {
		return ErrMailNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return fmt.Errorf("connect SMTP: %w", err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	tlsConfig := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	encryption := Str(settings["smtpEncryption"])
	if encryption == "" {
		encryption = "STARTTLS"
		if Bool(settings["smtpSecure"]) || Bool(settings["smtpUseSSL"]) {
			encryption = "SSL"
		} else if Bool(settings["smtpIgnoreTLS"]) {
			encryption = "NONE"
		}
	}
	if encryption == "SSL" {
		secure := tls.Client(conn, tlsConfig)
		if err = secure.HandshakeContext(ctx); err != nil {
			return fmt.Errorf("SMTP TLS: %w", err)
		}
		conn = secure
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("SMTP greeting: %w", err)
	}
	defer client.Close()
	if encryption == "STARTTLS" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return Fail(502, "BAD_GATEWAY", "SMTP server does not offer the required STARTTLS")
		}
		if err = client.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("SMTP STARTTLS: %w", err)
		}
	}
	if Bool(settings["smtpUseAuthentication"]) {
		username := Str(settings["smtpUsername"])
		if username == "" {
			username = from.Address
		}
		if err = client.Auth(smtp.PlainAuth("", username, Str(settings["smtpPassword"]), host)); err != nil {
			return fmt.Errorf("SMTP authentication: %w", err)
		}
	}
	if err = client.Mail(from.Address); err != nil {
		return err
	}
	if err = client.Rcpt(recipient.Address); err != nil {
		return err
	}
	writer, err := client.Data()
	if err != nil {
		return err
	}
	var msg bytes.Buffer
	fmt.Fprintf(&msg, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", from.String(), recipient.String(), mime.QEncoding.Encode("UTF-8", subject), time.Now().Format(time.RFC1123Z), ID(), host)
	encoded := quotedprintable.NewWriter(&msg)
	_, err = encoded.Write([]byte(body))
	if closeErr := encoded.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if _, err = writer.Write(msg.Bytes()); err != nil {
		return err
	}
	if err = writer.Close(); err != nil {
		return err
	}
	return client.Quit()
}
