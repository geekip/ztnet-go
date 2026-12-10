// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"fmt"
	"log/slog"
)

func (a *App) notifyAccountRegistration(ctx context.Context, registered Object) {
	settings, e := a.Settings(ctx)
	if e != nil || !Bool(settings["userRegistrationNotification"]) {
		return
	}
	ids, e := a.allAccountIDs(ctx)
	if e != nil {
		slog.Warn("Load registration notification recipients", "error", e)
		return
	}
	for _, id := range ids {
		admin, e := a.Profile(ctx, id)
		if e != nil || Str(admin["role"]) != "ADMIN" || !Bool(admin["isActive"]) {
			continue
		}
		if _, e := accountEmail(admin["email"]); e != nil {
			continue
		}
		data := Object{"toName": admin["name"], "notificationMessage": fmt.Sprintf("A new user with the name %s and email %s has just registered!", Str(registered["name"]), Str(registered["email"]))}
		if e = a.SendTemplate(ctx, Str(admin["email"]), "Notification", data); e != nil {
			slog.Warn("Registration notification delivery failed", "userId", Str(id), "error", e)
		}
	}
}
