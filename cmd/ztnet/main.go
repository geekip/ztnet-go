// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/geekip/ztnet-go/internal/compat"
	"github.com/geekip/ztnet-go/internal/config"
	"github.com/geekip/ztnet-go/internal/httpapi"
	"github.com/geekip/ztnet-go/internal/store"
	"github.com/geekip/ztnet-go/internal/webui"
	"github.com/geekip/ztnet-go/internal/zerotier"
	"golang.org/x/term"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.Error("ztnet-go", "error", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println("ztnet-go — Go / SQLite ZeroTier management")
		fmt.Println("Usage:")
		fmt.Println("  ztnet-go serve --config config.json")
		fmt.Println("  ztnet-go admin create --config config.json --username admin [--password-stdin]")
		fmt.Println("  ztnet-go admin reset-password --config config.json --username admin [--password-stdin]")
		fmt.Println("  ztnet-go version")
		return nil
	}
	switch args[0] {
	case "version", "--version", "-v":
		fmt.Printf("ztnet-go %s (commit %s, built %s)\n", version, commit, buildDate)
		return nil
	case "serve":
		return serve(args[1:])
	case "admin":
		return admin(args[1:])
	default:
		return fmt.Errorf("unknown command %q; use --help", args[0])
	}
}

func serve(args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	configPath := flags.String("config", "config.json", "configuration file")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	client, err := zerotier.New(cfg.ZeroTier.URL, cfg.ZeroTier.TokenFile, time.Duration(cfg.ZeroTier.TimeoutSeconds)*time.Second)
	if err != nil {
		return err
	}
	db, err := store.Open(cfg.Database.Path)
	if err != nil {
		return err
	}
	defer db.Close()
	app, err := compat.New(db, client, compat.Config{DataDir: filepath.Dir(cfg.Database.Path), ZeroTierHome: cfg.ZeroTier.Home, ControllerURL: cfg.ZeroTier.URL, ControllerTokenFile: cfg.ZeroTier.TokenFile, SecureCookie: cfg.HTTP.SecureCookie, Version: version, PublicURL: cfg.HTTP.PublicURL})
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr:              cfg.HTTP.Listen,
		Handler:           httpapi.New(db, client, webui.FS(), cfg.HTTP.SecureCookie, version).WithCompatibility(app),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 2*time.Minute + 10*time.Second, IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	app.StartNetworkSync(ctx)
	app.StartActivityLogPruner(ctx)
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	slog.Info("starting ztnet-go", "version", version, "listen", cfg.HTTP.Listen, "database", cfg.Database.Path)
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer stopCancel()
		if err := server.Shutdown(stopCtx); err != nil {
			_ = server.Close()
			return err
		}
		slog.Info("ztnet-go stopped")
		return nil
	}
}

func admin(args []string) error {
	if len(args) == 0 || (args[0] != "create" && args[0] != "reset-password") {
		return errors.New("use admin create or admin reset-password")
	}
	action := args[0]
	flags := flag.NewFlagSet("admin "+action, flag.ContinueOnError)
	configPath := flags.String("config", "config.json", "configuration file")
	username := flags.String("username", "admin", "administrator username")
	passwordStdin := flags.Bool("password-stdin", false, "read password from one stdin line")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	password, err := readPassword(*passwordStdin)
	if err != nil {
		return err
	}
	defer clear(password)
	db, err := store.Open(cfg.Database.Path)
	if err != nil {
		return err
	}
	defer db.Close()
	if action == "create" {
		err = db.CreateUser(context.Background(), *username, string(password))
	} else {
		err = db.ResetPassword(context.Background(), *username, string(password))
	}
	if err != nil {
		return err
	}
	if err := db.AddAudit(context.Background(), "cli", "admin."+action, *username, ""); err != nil {
		return fmt.Errorf("account updated, but audit write failed: %w", err)
	}
	fmt.Printf("Administrator %s: %s completed.\n", *username, action)
	return nil
}

func readPassword(fromStdin bool) ([]byte, error) {
	if fromStdin {
		reader := bufio.NewReader(io.LimitReader(os.Stdin, 1024))
		value, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		return []byte(strings.TrimSuffix(strings.TrimSuffix(value, "\n"), "\r")), nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return nil, errors.New("interactive password entry requires a terminal; use --password-stdin for automation")
	}
	fmt.Fprint(os.Stderr, "New password (12–128 bytes): ")
	first, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return nil, err
	}
	fmt.Fprint(os.Stderr, "Confirm password: ")
	second, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	defer clear(second)
	if err != nil {
		clear(first)
		return nil, err
	}
	if !bytes.Equal(first, second) {
		clear(first)
		return nil, errors.New("passwords do not match")
	}
	return first, nil
}
