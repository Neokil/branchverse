package docker_test

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neokil/branchverse/internal/docker"
	"github.com/Neokil/branchverse/internal/preview"
)

// build compiles the fake Docker CLI and returns its path.
func build(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "docker")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	command := exec.Command("go", "build", "-o", binary, "../../tests/fakedocker")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build fake docker: %v\n%s", err, output)
	}
	return binary
}

func calls(t *testing.T, binary string) []string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(filepath.Dir(binary), "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(filepath.Dir(binary), "calls.log")); err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(content)), "\n")
}

func TestEngine(t *testing.T) {
	binary := build(t)
	dir := t.TempDir()
	engine := docker.New(binary, dir, "self")
	ctx := context.Background()
	t.Setenv("GITHUB_TOKEN", "secret")

	if err := engine.Write("bv-app", []byte(`{"services":{}}`)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	file := filepath.Join(dir, "bv-app", "compose.json")
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}

	t.Run("deploy", func(t *testing.T) {
		if err := engine.Pull(ctx, "bv-app", []string{"web", "worker"}); err != nil {
			t.Fatalf("Pull: %v", err)
		}
		if err := engine.Up(ctx, "bv-app", false); err != nil {
			t.Fatalf("Up: %v", err)
		}
		// The fake reports that the network is already connected.
		if err := engine.Attach(ctx, "bv-app-edge"); err != nil {
			t.Fatalf("Attach: %v", err)
		}
		ids, err := engine.ImageIDs(ctx, "bv-app")
		if err != nil || ids != "sha256:0123456789ab" {
			t.Fatalf("ImageIDs = %q, %v", ids, err)
		}
		recorded := calls(t, binary)
		prefix := "compose --ansi never --project-name bv-app --project-directory " +
			filepath.Dir(file) + " --file " + file + " "
		for i, want := range []string{
			prefix + "pull --quiet web worker\t",
			prefix + "up --detach --no-build --remove-orphans --wait --wait-timeout 300\t",
			"network connect bv-app-edge self\t",
			prefix + "images --quiet\t",
		} {
			if !strings.HasPrefix(recorded[i], want) {
				t.Errorf("call %d = %q, want prefix %q", i, recorded[i], want)
			}
			if strings.Contains(recorded[i], "GITHUB_TOKEN") {
				t.Errorf("secrets leaked into the Docker environment: %q", recorded[i])
			}
		}
	})

	t.Run("stop and recreate", func(t *testing.T) {
		if err := engine.Stop(ctx, "bv-app"); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if err := engine.Up(ctx, "bv-app", true); err != nil {
			t.Fatalf("Up: %v", err)
		}
		// A preview that never started has no model.
		if err := engine.Stop(ctx, "bv-new"); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		recorded := calls(t, binary)
		prefix := "compose --ansi never --project-name bv-app --project-directory " +
			filepath.Dir(file) + " --file " + file + " "
		for i, want := range []string{
			prefix + "stop\t",
			prefix + "up --detach --no-build --remove-orphans --wait --wait-timeout 300 --force-recreate\t",
			"compose --ansi never --project-name bv-new stop\t",
		} {
			if !strings.HasPrefix(recorded[i], want) {
				t.Errorf("call %d = %q, want prefix %q", i, recorded[i], want)
			}
		}
	})

	t.Run("image revision", func(t *testing.T) {
		for image, want := range map[string]string{"acme/app:edge": "0000000ffff", "acme/app:other": ""} {
			revision, err := engine.ImageRevision(ctx, image)
			if err != nil || revision != want {
				t.Errorf("ImageRevision(%s) = %q, %v; want %q", image, revision, err, want)
			}
			if recorded := calls(t, binary); !strings.HasPrefix(recorded[0],
				"image inspect --format {{json .Config.Labels}} -- "+image+"\t") {
				t.Errorf("call = %q", recorded[0])
			}
		}
	})

	t.Run("prune unused images", func(t *testing.T) {
		if err := engine.PruneImages(ctx, 168*time.Hour); err != nil {
			t.Fatalf("PruneImages: %v", err)
		}
		if recorded := calls(t, binary); !strings.HasPrefix(recorded[0],
			"image prune --all --force --filter until=168h0m0s\t") {
			t.Errorf("call = %q", recorded[0])
		}
	})

	t.Run("logs include both streams", func(t *testing.T) {
		logs, err := engine.Logs(ctx, "bv-app", 10)
		if err != nil || !strings.Contains(logs, "listening") || !strings.Contains(logs, "stderr") {
			t.Errorf("Logs = %q, %v", logs, err)
		}
		calls(t, binary)
	})

	t.Run("remove", func(t *testing.T) {
		if err := engine.Remove(ctx, "bv-app", "bv-app-edge"); err != nil {
			t.Fatalf("Remove: %v", err)
		}
		joined := strings.Join(calls(t, binary), "\n")
		for _, want := range []string{
			"network disconnect --force bv-app-edge self",
			"down --volumes --remove-orphans",
			"volume ls --quiet --filter label=com.docker.compose.project=bv-app",
			"volume rm ",
		} {
			if !strings.Contains(joined, want) {
				t.Errorf("missing call %q in\n%s", want, joined)
			}
		}
		if _, err := os.Stat(filepath.Dir(file)); !errors.Is(err, os.ErrNotExist) {
			t.Error("stack directory was not deleted")
		}
	})

	t.Run("failures", func(t *testing.T) {
		if err := engine.Pull(ctx, "bv-noimage", nil); !errors.Is(err, preview.ErrImageNotFound) {
			t.Errorf("Pull = %v, want ErrImageNotFound", err)
		}
		if err := engine.Up(ctx, "bv-broken", false); err == nil || !strings.Contains(err.Error(), "unhealthy") {
			t.Errorf("Up = %v", err)
		}
		if err := engine.Write("bv-slowrm", []byte("{}")); err != nil {
			t.Fatal(err)
		}
		if err := engine.Remove(ctx, "bv-slowrm", "n"); err == nil {
			t.Error("Remove hid the failure")
		}
		if _, err := os.Stat(filepath.Join(dir, "bv-slowrm", "compose.json")); err != nil {
			t.Error("the model must be kept until removal succeeds")
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if err := engine.Up(cancelled, "bv-app", false); !errors.Is(err, context.Canceled) {
			t.Errorf("Up with cancelled context = %v", err)
		}
	})

	t.Run("addresses exclude preview networks", func(t *testing.T) {
		calls(t, binary) // forget the earlier calls
		addresses, err := engine.Addresses(ctx)
		if err != nil {
			t.Fatalf("Addresses: %v", err)
		}
		want := []netip.Addr{netip.MustParseAddr("172.18.0.2"), netip.MustParseAddr("fd00::2")}
		if !slices.Equal(addresses, want) {
			t.Errorf("addresses = %v, want %v", addresses, want)
		}
		if recorded := calls(t, binary); !strings.HasPrefix(recorded[0],
			"container inspect --format {{json .NetworkSettings.Networks}} self	") {
			t.Errorf("call = %q", recorded[0])
		}
		// Without a network of its own nobody could reach Branchverse.
		if _, err := docker.New(binary, dir, "lonely").Addresses(ctx); err == nil {
			t.Error("Addresses accepted a container with preview networks only")
		}
		calls(t, binary)
	})

	t.Run("project names cannot escape the directory", func(t *testing.T) {
		for _, project := range []string{"../x", "bv-../x", "other", ""} {
			if err := engine.Write(project, nil); err == nil {
				t.Errorf("Write(%q) succeeded", project)
			}
			if err := engine.Remove(ctx, project, "n"); err == nil {
				t.Errorf("Remove(%q) succeeded", project)
			}
		}
	})
}
