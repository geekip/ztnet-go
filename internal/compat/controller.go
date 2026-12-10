// SPDX-License-Identifier: GPL-3.0-only
package compat

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/geekip/ztnet-go/internal/zerotier"
)

// SwitchingController keeps a stable interface pointer shared by HTTP handlers
// and background jobs. In-flight requests complete on their original client;
// subsequent calls observe the newly configured client.
type SwitchingController struct {
	mu       sync.RWMutex
	active   Controller
	original Controller
}

func (c *SwitchingController) current() Controller {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.active
}
func (c *SwitchingController) replace(next Controller) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active = next
}
func (c *SwitchingController) Status(ctx context.Context) (Object, error) {
	return c.current().Status(ctx)
}
func (c *SwitchingController) Networks(ctx context.Context) ([]Object, error) {
	return c.current().Networks(ctx)
}
func (c *SwitchingController) CreateNetwork(ctx context.Context, o Object) (Object, error) {
	return c.current().CreateNetwork(ctx, o)
}
func (c *SwitchingController) Network(ctx context.Context, id string) (Object, error) {
	return c.current().Network(ctx, id)
}
func (c *SwitchingController) UpdateNetwork(ctx context.Context, id string, o Object) (Object, error) {
	return c.current().UpdateNetwork(ctx, id, o)
}
func (c *SwitchingController) DeleteNetwork(ctx context.Context, id string) error {
	return c.current().DeleteNetwork(ctx, id)
}
func (c *SwitchingController) Members(ctx context.Context, id string) ([]Object, error) {
	return c.current().Members(ctx, id)
}
func (c *SwitchingController) Member(ctx context.Context, n, id string) (Object, error) {
	return c.current().Member(ctx, n, id)
}
func (c *SwitchingController) UpdateMember(ctx context.Context, n, id string, o Object) (Object, error) {
	return c.current().UpdateMember(ctx, n, id, o)
}
func (c *SwitchingController) DeleteMember(ctx context.Context, n, id string) error {
	return c.current().DeleteMember(ctx, n, id)
}
func (c *SwitchingController) Peers(ctx context.Context) ([]Object, error) {
	if p, ok := c.current().(networkPeerSource); ok {
		return p.Peers(ctx)
	}
	return nil, errors.New("Controller does not expose peer information")
}
func (c *SwitchingController) ControllerStatus(ctx context.Context) (Object, error) {
	if p, ok := c.current().(interface {
		ControllerStatus(context.Context) (Object, error)
	}); ok {
		return p.ControllerStatus(ctx)
	}
	return nil, errors.New("Controller does not expose controller status")
}

// InitializeController must run once in New, before HTTP or sync goroutines.
func (a *App) InitializeController(ctx context.Context) error {
	if _, ok := a.Controller.(*SwitchingController); !ok {
		a.Controller = &SwitchingController{active: a.Controller, original: a.Controller}
	}
	options, err := a.Doc(ctx, "controller", "local")
	if err != nil {
		return err
	}
	client, err := a.controllerForOptions(options)
	if err != nil {
		return err
	}
	a.Controller.(*SwitchingController).replace(client)
	return nil
}

func normalizeControllerURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if len(value) > 2048 {
		return "", Fail(400, "BAD_REQUEST", "Controller URL is too long")
	}
	u, err := url.Parse(value)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return "", Fail(400, "BAD_REQUEST", "Controller URL must be absolute HTTP or HTTPS without credentials, query, or fragment")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func (a *App) controllerForOptions(options Object) (Controller, error) {
	wrapper, ok := a.Controller.(*SwitchingController)
	if !ok {
		return nil, errors.New("controller switching has not been initialized")
	}
	address, secret := Str(options["url"]), Str(options["secret"])
	if env := strings.TrimSpace(os.Getenv("ZT_ADDR")); env != "" {
		address = env
	}
	if env := strings.TrimSpace(os.Getenv("ZT_SECRET")); env != "" {
		secret = env
	}
	if address == "" && secret == "" {
		return wrapper.original, nil
	}
	if address == "" {
		address = a.Config.ControllerURL
	}
	if address == "" {
		address = "http://127.0.0.1:9993"
	}
	var err error
	address, err = normalizeControllerURL(address)
	if err != nil {
		return nil, err
	}
	if secret != "" {
		return zerotier.NewWithToken(address, func() (string, error) { return secret, nil }, 15*time.Second)
	}
	return zerotier.New(address, a.Config.ControllerTokenFile, 15*time.Second)
}
