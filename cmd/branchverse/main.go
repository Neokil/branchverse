// Command branchverse runs a preview of every open pull request of a
// repository, next to its latest release and its default branch.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Neokil/branchverse/internal/config"
	"github.com/Neokil/branchverse/internal/docker"
	"github.com/Neokil/branchverse/internal/gateway"
	"github.com/Neokil/branchverse/internal/github"
	"github.com/Neokil/branchverse/internal/preview"
	"github.com/Neokil/branchverse/internal/preview/httpapi"
	"github.com/Neokil/branchverse/internal/preview/storage"
	"github.com/Neokil/branchverse/internal/webui"
)

// version is set at build time.
var version = "dev"

const (
	databaseFile    = "branchverse.db"
	shutdownTimeout = 8 * time.Second
	usage           = `Usage: branchverse [command]

Commands:
  serve                 run the server (default)
  healthcheck           check the running server
  backup <destination>  copy the database to a new file
  version               print the version
`
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], config.OS(), os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "branchverse:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, system config.System, stdout io.Writer) error {
	command := "serve"
	if len(args) > 0 {
		command = args[0]
	}
	switch {
	case command == "serve" && len(args) <= 1:
		cfg, err := config.Load(system)
		if err != nil {
			return fmt.Errorf("invalid configuration:\n%w", err)
		}
		return serve(ctx, cfg, slog.New(slog.NewJSONHandler(stdout, nil)))
	case command == "healthcheck" && len(args) == 1:
		return healthcheck(ctx, system)
	case command == "backup" && len(args) == 2:
		return backup(ctx, system, args[1])
	case command == "version" && len(args) == 1:
		_, err := fmt.Fprintln(stdout, version)
		return err
	default:
		if _, err := io.WriteString(stdout, usage); err != nil {
			return fmt.Errorf("print usage: %w", err)
		}
		return errors.New("unknown command")
	}
}

func serve(ctx context.Context, cfg config.Config, logger *slog.Logger) (err error) {
	stacks := filepath.Join(cfg.DataDir, "stacks")
	if err := os.MkdirAll(stacks, 0o700); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}
	store, err := storage.Open(ctx, filepath.Join(cfg.DataDir, databaseFile))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()

	assets, err := webui.Assets()
	if err != nil {
		return fmt.Errorf("load frontend: %w", err)
	}
	if cfg.GitHubToken == "" {
		logger.Warn("no GitHub token set; only public repositories work and rate limits are low")
	}

	engine := docker.New(cfg.DockerBinary, stacks, cfg.Container)
	service := preview.NewService(preview.Config{
		Domain: cfg.Domain, PublicScheme: cfg.PublicScheme, ComposeFile: cfg.ComposeFile,
		Interval: cfg.PollInterval, DeployTimeout: cfg.DeployTimeout,
	},
		github.New(github.Options{
			APIURL: cfg.GitHubAPIURL, Repository: cfg.Repository, Token: cfg.GitHubToken, EdgeBranch: cfg.EdgeBranch,
		}),
		engine, store, logger)

	dashboard := http.NewServeMux()
	dashboard.Handle("/api/", httpapi.New(httpapi.Options{
		Previews: service, Repository: cfg.Repository, RepositoryURL: cfg.GitHubWebURL(), Logger: logger,
	}))
	dashboard.Handle("/", webui.Handler(assets))

	server := &http.Server{
		Handler: gateway.New(gateway.Options{
			Domain: cfg.Domain, PublicScheme: cfg.PublicScheme, Upstreams: service,
			Dashboard: dashboard, Health: httpapi.Health(store.Ping, logger), Logger: logger,
		}),
		// Read and write timeouts stay unset, because they would cut off
		// uploads, streams and websockets of the previews.
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	if cfg.Container != "" {
		if listener, err = restrict(ctx, listener, engine, logger); err != nil {
			return err
		}
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	worker := make(chan struct{})
	go func() {
		defer close(worker)
		service.Run(ctx)
	}()
	serverError := make(chan error, 1)
	go func() { serverError <- server.Serve(listener) }()
	logger.Info("started", "version", version, "address", listener.Addr().String(),
		"domain", cfg.Domain, "repository", cfg.Repository)

	select {
	case <-ctx.Done():
		logger.Info("shutting down")
	case err = <-serverError:
		err = fmt.Errorf("serve: %w", err)
	}
	cancel()

	shutdownCtx, stopWaiting := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer stopWaiting()
	if shutdownErr := server.Shutdown(shutdownCtx); shutdownErr != nil {
		// Long-running preview requests are cut off.
		err = errors.Join(err, server.Close())
	}
	<-worker
	return err
}

// restrict keeps previews from calling Branchverse over the networks it joins.
func restrict(ctx context.Context, listener net.Listener, engine *docker.Engine, logger *slog.Logger) (net.Listener, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	addresses, err := engine.Addresses(ctx)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("read own networks: %w", err), listener.Close())
	}
	return gateway.Restrict(listener, addresses, logger), nil
}

func healthcheck(ctx context.Context, system config.System) error {
	address := ":8080"
	if value, ok := system.LookupEnv("BRANCHVERSE_LISTEN_ADDR"); ok && value != "" {
		address = value
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("listen address: %w", err)
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/healthz", nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("server is not reachable: %w", err)
	}
	if err := response.Body.Close(); err != nil {
		return fmt.Errorf("close response: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("server reports %s", response.Status)
	}
	return nil
}

func backup(ctx context.Context, system config.System, destination string) error {
	dataDir := "/data"
	if value, ok := system.LookupEnv("BRANCHVERSE_DATA_DIR"); ok && value != "" {
		dataDir = value
	}
	source := filepath.Join(dataDir, databaseFile)
	if _, err := os.Stat(source); err != nil {
		return fmt.Errorf("find database: %w", err)
	}
	return storage.Backup(ctx, source, destination)
}
