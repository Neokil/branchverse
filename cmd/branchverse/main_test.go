package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Neokil/branchverse/internal/config"
)

func system() config.System {
	return config.System{
		Hostname: func() (string, error) { return "host", nil },
		InDocker: func() bool { return false },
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

func healthy(address string) bool {
	response, err := http.Get("http://" + address + "/healthz")
	if err != nil {
		return false
	}
	return response.Body.Close() == nil && response.StatusCode == http.StatusOK
}

func TestServeAndShutdown(t *testing.T) {
	githubAPI := httptest.NewServer(http.NotFoundHandler())
	defer githubAPI.Close()
	dir := t.TempDir()
	address := freeAddress(t)
	path := filepath.Join(dir, "branchverse.yaml")
	content := fmt.Sprintf("repository: acme/app\nimage: acme/app\ndomain: localhost\ndata_dir: data\n"+
		"listen_address: %q\ngithub_api_url: %q\n", address, githubAPI.URL)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"--config", path}, system(), io.Discard) }()

	deadline := time.Now().Add(10 * time.Second)
	for !healthy(address) {
		if time.Now().After(deadline) {
			t.Fatal("server did not become healthy")
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("run returned %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("server did not shut down")
	}
	if healthy(address) {
		t.Error("the server still answers")
	}
	if _, err := os.Stat(filepath.Join(dir, "data", databaseFile)); err != nil {
		t.Errorf("database: %v", err)
	}
}

func TestMissingConfigurationIsCreated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	var out bytes.Buffer
	err := run(context.Background(), []string{"-config=" + path}, system(), &out)
	if err == nil || !strings.Contains(err.Error(), "invalid configuration in "+path) {
		t.Errorf("run = %v", err)
	}
	if !strings.Contains(out.String(), "created a configuration file") {
		t.Errorf("output = %q", out.String())
	}
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
}

// The test binary stands in for the real one.
func TestDefaultConfigurationIsNextToTheBinary(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(executable), config.FileName)
	t.Cleanup(func() { _ = os.Remove(path) })

	err = run(context.Background(), nil, system(), io.Discard)
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("run = %v, want a problem with %s", err, path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
}

func TestArguments(t *testing.T) {
	ctx := context.Background()
	var out bytes.Buffer
	if err := run(ctx, []string{"--help"}, system(), &out); err != nil || !strings.Contains(out.String(), "config") {
		t.Errorf("help = %q, %v", out.String(), err)
	}
	for _, args := range [][]string{{"serve"}, {"version"}, {"--verbose"}, {"--config"}} {
		if err := run(ctx, args, system(), io.Discard); err == nil {
			t.Errorf("run(%v) succeeded", args)
		}
	}
}
