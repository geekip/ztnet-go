// SPDX-License-Identifier: GPL-3.0-only
// Package compat implements the ZTNET browser application's procedure contract.
package compat

import (
	"context"
	"database/sql"
	"net/http"
	"sync"
	"time"

	"github.com/geekip/ztnet-go/internal/store"
	"github.com/geekip/ztnet-go/internal/zerotier"
)

type Object = map[string]any

type Controller interface {
	Status(context.Context) (zerotier.Object, error)
	Networks(context.Context) ([]zerotier.Object, error)
	CreateNetwork(context.Context, zerotier.Object) (zerotier.Object, error)
	Network(context.Context, string) (zerotier.Object, error)
	UpdateNetwork(context.Context, string, zerotier.Object) (zerotier.Object, error)
	DeleteNetwork(context.Context, string) error
	Members(context.Context, string) ([]zerotier.Object, error)
	Member(context.Context, string, string) (zerotier.Object, error)
	UpdateMember(context.Context, string, string, zerotier.Object) (zerotier.Object, error)
	DeleteMember(context.Context, string, string) error
}

type Actor struct {
	ID       int64
	Username string
	Role     string
	Profile  Object
	Session  store.Session
}

type Handler func(context.Context, *Actor, Object) (any, error)
type Procedure struct {
	Mutation bool
	Access   string // public, authenticated, or admin
	Handler  Handler
}

type Config struct {
	DataDir             string
	ZeroTierHome        string
	ZeroTierBinary      string
	ControllerURL       string
	ControllerTokenFile string
	SecureCookie        bool
	Version             string
	PublicURL           string
}

type App struct {
	Store          *store.Store
	SQL            *sql.DB
	Controller     Controller
	Config         Config
	Procedures     map[string]Procedure
	WriteMu        sync.Mutex
	HTTP           *http.Client
	Started        time.Time
	mu             sync.Mutex
	attempts       map[string]loginAttempt
	subscribers    map[chan Event]struct{}
	secretKey      []byte
	webhookMu      sync.Mutex
	webhookQueue   chan webhookJob
	webhookWorkers int
}

type Event struct {
	Name string
	Data Object
}

type loginAttempt struct {
	Started time.Time
	Count   int
}

type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string                    { return e.Message }
func Fail(status int, code, message string) error { return &Error{status, code, message} }

// The concrete helpers are implemented in app.go/storage.go and shared by the
// independently ported feature modules. All procedure mutations are serialized.
// Doc returns an empty object and nil for a missing document. Docs returns a
// non-nil slice. SaveDoc injects id and preserves all fields provided by callers.
// Profile returns a safe user profile with string id, name, email, role, options.
// RequireNetwork/RequireOrg enforce ownership/membership from SQLite, never from
// the organizationId supplied by a browser. Their minRole uses upstream roles.
