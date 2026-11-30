// Command branchverse runs a preview of every open pull request of a
// repository, next to its latest release and its default branch.
package main

import (
	"context"
	"errors"
	"flag"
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

// run starts the server with the configuration file named by the arguments.
func run(ctx context.Context, args []string, system config.System, stdout io.Writer) error {
	flags := flag.NewFlagSet("branchverse", flag.ContinueOnError)
	flags.SetOutput(stdout)
	path := flags.String("config", "",
		"configuration `file`; created if missing (default "+config.FileName+" next to the binary)")
	switch err := flags.Parse(args); {
	case errors.Is(err, flag.ErrHelp):
		return nil
	case err != nil:
		return fmt.Errorf("read arguments: %w", err)
	case flags.NArg() > 0:
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if *path == "" {
		executable, err := os.Executable()
		if err != nil {
			return fmt.Errorf("locate the binary: %w", err)
		}
		*path = filepath.Join(filepath.Dir(executable), config.FileName)
	}

	logger := slog.New(slog.NewJSONHandler(stdout, nil))
	created, err := config.Create(*path)
	if err != nil {
		return err
	}
	if created {
		logger.Info("created a configuration file with default values", "path", *path)
	}
	cfg, err := config.Load(system, *path)
	if err != nil {
		return fmt.Errorf("invalid configuration in %s:\n%w", *path, err)
	}
	return serve(ctx, cfg, logger)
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

	// Ends the work in the background, also when the server fails.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	engine := docker.New(cfg.DockerBinary, stacks, cfg.Container)
	hosts := preview.Hosts{Domain: cfg.Domain, Separator: cfg.PreviewSeparator}
	service := preview.NewService(ctx, preview.Config{
		Hosts: hosts, PublicScheme: cfg.PublicScheme, ComposeFile: cfg.ComposeFile, Image: cfg.Image,
		SharedVariables: cfg.SharedVariables,
		Persistent:      preview.PersistentPreviews(cfg.PersistentBranches), ManualPullRequests: cfg.ManualPullRequests,
		Interval: cfg.PollInterval, DeployTimeout: cfg.DeployTimeout, ImageCleanupAfter: cfg.ImageCleanupAfter,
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
			Hosts: hosts, PublicScheme: cfg.PublicScheme, Upstreams: service,
			Dashboard: dashboard, Health: httpapi.Health(store.Ping, logger), Logger: logger,
		}),
		// Otherwise "OPTIONS *" is answered for any host, before the gateway.
		DisableGeneralOptionsHandler: true,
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

	worker := make(chan struct{})
	go func() {
		defer close(worker)
		service.Run()
	}()
	serverError := make(chan error, 1)
	go func() { serverError <- server.Serve(listener) }()
	logger.Info("started", "version", version, "address", listener.Addr().String(),
		"domain", cfg.Domain, "preview_hosts", hosts.Host("<name>"), "repository", cfg.Repository)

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
