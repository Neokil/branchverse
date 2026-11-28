package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Neokil/branchverse/internal/config"
)

func system(env map[string]string) config.System {
	return config.System{
		LookupEnv: func(name string) (string, bool) { value, ok := env[name]; return value, ok },
		ReadFile:  func(string) ([]byte, error) { return nil, nil },
		Hostname:  func() (string, error) { return "host", nil },
		InDocker:  func() bool { return false },
	}
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return address
}

func TestServeHealthcheckBackupAndShutdown(t *testing.T) {
	githubAPI := httptest.NewServer(http.NotFoundHandler())
	defer githubAPI.Close()
	dir := t.TempDir()
	env := system(map[string]string{
		"BRANCHVERSE_REPOSITORY":     "acme/app",
		"BRANCHVERSE_DOMAIN":         "localhost",
		"BRANCHVERSE_DATA_DIR":       dir,
		"BRANCHVERSE_LISTEN_ADDR":    freeAddress(t),
		"BRANCHVERSE_GITHUB_API_URL": githubAPI.URL,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, nil, env, io.Discard) }()

	deadline := time.Now().Add(10 * time.Second)
	for run(ctx, []string{"healthcheck"}, env, io.Discard) != nil {
		if time.Now().After(deadline) {
			t.Fatal("server did not become healthy")
		}
		time.Sleep(20 * time.Millisecond)
	}
	destination := filepath.Join(dir, "backup.db")
	if err := run(ctx, []string{"backup", destination}, env, io.Discard); err != nil {
		t.Errorf("backup: %v", err)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve returned %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("server did not shut down")
	}
	if err := run(context.Background(), []string{"healthcheck"}, env, io.Discard); err == nil {
		t.Error("healthcheck succeeded without a server")
	}
}

func TestCommands(t *testing.T) {
	ctx := context.Background()
	var out bytes.Buffer
	if err := run(ctx, []string{"version"}, system(nil), &out); err != nil || strings.TrimSpace(out.String()) != "dev" {
		t.Errorf("version = %q, %v", out.String(), err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"bogus"}, "unknown command"},
		{[]string{"backup"}, "unknown command"},
		{[]string{"serve"}, "invalid configuration"},
		{[]string{"version", "extra"}, "unknown command"},
		{[]string{"backup", "x"}, "find database"},
	} {
		err := run(ctx, tc.args, system(map[string]string{"BRANCHVERSE_DATA_DIR": t.TempDir()}), io.Discard)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("run(%v) = %v, want %q", tc.args, err, tc.want)
		}
	}
}
