package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/openilink/openilink-hub/internal/api"
	appdelivery "github.com/openilink/openilink-hub/internal/app"
	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/bot"
	"github.com/openilink/openilink-hub/internal/builtin"
	"github.com/openilink/openilink-hub/internal/config"
	"github.com/openilink/openilink-hub/internal/daemon"
	"github.com/openilink/openilink-hub/internal/outbound"
	"github.com/openilink/openilink-hub/internal/push"
	"github.com/openilink/openilink-hub/internal/registry"
	"github.com/openilink/openilink-hub/internal/relay"
	"github.com/openilink/openilink-hub/internal/sink"
	"github.com/openilink/openilink-hub/internal/storage"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/postgres"
	"github.com/openilink/openilink-hub/internal/store/sqlite"

	// Register providers
	_ "github.com/openilink/openilink-hub/internal/provider/ilink"

	// Register builtin apps
	_ "github.com/openilink/openilink-hub/internal/builtin/bridge"
	_ "github.com/openilink/openilink-hub/internal/builtin/github"
	_ "github.com/openilink/openilink-hub/internal/builtin/mcpserver"
	_ "github.com/openilink/openilink-hub/internal/builtin/openclaw"
	_ "github.com/openilink/openilink-hub/internal/builtin/runner"
)

// Set by goreleaser ldflags.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func openStore(dsn string) (store.Store, error) {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		return postgres.Open(dsn)
	}
	return sqlite.Open(dsn)
}

func main() {
	if err := runMain(); err != nil {
		slog.Error("hub stopped", "err", err)
		os.Exit(1)
	}
}

func runMain() error {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version":
			fmt.Printf("oih (OpeniLink Hub) %s (%s, %s)\n", version, commit, date)
			return nil
		case "install":
			listen := ":9800"
			if runtime.GOOS == "windows" {
				listen = "127.0.0.1:9800"
			}
			if len(os.Args) > 2 {
				listen = os.Args[2]
			}
			return daemon.Install(listen, config.DataDir())
		case "uninstall":
			return daemon.Uninstall()
		case "service":
			if len(os.Args) < 3 {
				return errors.New("service requires an absolute installation data directory")
			}
			dataDir := os.Args[2]
			os.Args = append([]string{os.Args[0]}, os.Args[3:]...)
			return daemon.RunService(dataDir, func(ctx context.Context) error {
				return run(ctx, config.Parse())
			})
		}
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if err := daemon.LoadConsoleSecret(config.DataDir()); err != nil {
		return fmt.Errorf("load saved console key: %w", err)
	}
	return run(ctx, config.Parse())
}

// run owns the application lifetime for both console and SCM operation. All
// cleanup is synchronous; callers receive startup, serve, and shutdown errors.
func run(parent context.Context, cfg *config.Config) (result error) {
	if err := outbound.ValidateEnvironment(); err != nil {
		return fmt.Errorf("invalid App outbound configuration: %w", err)
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	if err := config.EnsureDatabaseDir(cfg.DBPath); err != nil {
		return fmt.Errorf("create database directory: %w", err)
	}

	// Database
	s, err := openStore(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("database open: %w", err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			result = errors.Join(result, fmt.Errorf("database close: %w", err))
		}
	}()

	// Seed builtin apps
	if err := builtin.SeedApps(s); err != nil {
		return fmt.Errorf("seed builtin apps: %w", err)
	}

	// WebAuthn
	wa, err := webauthn.New(&webauthn.Config{
		RPDisplayName: cfg.RPName,
		RPID:          cfg.RPID,
		RPOrigins:     []string{cfg.RPOrigin},
	})
	if err != nil {
		return fmt.Errorf("webauthn init: %w", err)
	}

	// Registry client
	regClient := registry.NewClient(0)
	registries, err := s.ListRegistries()
	if err != nil {
		slog.Warn("failed to load registry sources", "err", err)
	} else {
		enabledCount := 0
		for _, reg := range registries {
			if reg.Enabled {
				regClient.AddSource(reg.Name, reg.URL)
				enabledCount++
			}
		}
		if enabledCount > 0 {
			slog.Info("registry sources loaded", "count", enabledCount)
		}
	}

	// Server components
	srv := &api.Server{
		Store:        s,
		WebAuthn:     wa,
		SessionStore: auth.NewSessionStore(),
		Config:       cfg,
		OAuthStates:  api.SetupOAuth(cfg),
		Registry:     regClient,
		Version:      version,
	}

	// Storage (optional): S3 > local FS > proxy fallback
	var objStore storage.Store
	if cfg.StorageEndpoint != "" {
		publicURL := cfg.StoragePublicURL
		if publicURL == "" {
			publicURL = cfg.RPOrigin + "/api/v1/media"
		}
		var err error
		objStore, err = storage.NewS3(storage.S3Config{
			Endpoint:  cfg.StorageEndpoint,
			AccessKey: cfg.StorageAccessKey,
			SecretKey: cfg.StorageSecretKey,
			Bucket:    cfg.StorageBucket,
			UseSSL:    cfg.StorageSSL,
			PublicURL: publicURL,
		})
		if err != nil {
			return fmt.Errorf("storage init (s3): %w", err)
		}
		slog.Info("storage connected (s3)", "endpoint", cfg.StorageEndpoint, "bucket", cfg.StorageBucket)
	} else if cfg.StoragePath != "" {
		var err error
		objStore, err = storage.NewFS(cfg.StoragePath, cfg.RPOrigin+"/api/v1/media")
		if err != nil {
			return fmt.Errorf("storage init (fs): %w", err)
		}
		slog.Info("storage connected (fs)", "dir", cfg.StoragePath)
	} else {
		slog.Info("storage not configured, media will use CDN proxy")
	}
	if objStore != nil {
		srv.ObjectStore = objStore
	}

	hub := relay.NewHub(srv.SetupUpstreamHandler())
	appDisp := appdelivery.NewDispatcher(s)
	defer appDisp.Close()
	aiSink := &sink.AI{Store: s, AppDisp: appDisp, Storage: objStore}
	mgr := bot.NewManager(s, hub, aiSink, objStore, cfg.RPOrigin)
	aiSink.BotManager = mgr
	srv.BotManager = mgr
	srv.Hub = hub
	srv.AppWSHub = api.NewAppWSHub()
	srv.PushHub = push.NewHub()
	mgr.SetAppWSHub(srv.AppWSHub)
	mgr.SetPushHub(srv.PushHub)

	// Bind before starting workers so listen failures unwind without starting bots.
	listener, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("HTTP listen: %w", err)
	}
	defer listener.Close()

	// Periodic cleanup
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				auth.CleanExpiredSessions(s)
			}
		}
	}()
	defer func() {
		cancel()
		mgr.StopAll()
		<-cleanupDone
	}()
	// StopAll runs before the database-close defer, including on serve failures.
	mgr.StartAll(ctx)

	// HTTP server
	httpSrv := &http.Server{
		Addr:        cfg.ListenAddr,
		Handler:     srv.Handler(),
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	fmt.Printf("OpeniLink Hub %s (%s, %s) listening on %s\nOpen: %s\n", version, commit, date, listener.Addr(), cfg.RPOrigin)
	fmt.Printf("Data: %s\n", config.DataDir())
	return daemon.Serve(ctx, httpSrv, listener)
}
