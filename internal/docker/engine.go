// Package docker runs preview stacks with the Docker CLI and Compose plugin.
package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Neokil/branchverse/internal/preview"
)

const (
	composeFile    = "compose.json"
	maxOutput      = 512 * 1024
	maxErrorLines  = 6
	revisionLabel  = "org.opencontainers.image.revision"
	startupTimeout = 5 * time.Minute
)

var projectPattern = regexp.MustCompile(`^bv-[a-z0-9-]{1,63}$`)

// inheritedVariables are the only environment variables passed to Docker. The
// environment of Branchverse holds secrets that previews must never see.
var inheritedVariables = []string{
	"PATH", "HOME", "DOCKER_HOST", "DOCKER_CONFIG", "DOCKER_CERT_PATH", "DOCKER_TLS_VERIFY",
	"TMPDIR", "TEMP", "TMP", "SystemRoot", "USERPROFILE", "ProgramFiles", "ProgramData",
}

// Engine implements preview.Engine.
type Engine struct {
	binary string
	dir    string
	// self is the container Branchverse runs in; empty outside Docker.
	self string
}

var _ preview.Engine = (*Engine)(nil)

// New creates an engine that keeps its Compose models below dir.
func New(binary, dir, self string) *Engine {
	return &Engine{binary: binary, dir: dir, self: self}
}

// Addresses returns the addresses of the container Branchverse runs in, except
// those on networks of previews, whose names all start with "bv-".
func (e *Engine) Addresses(ctx context.Context) ([]netip.Addr, error) {
	output, err := e.run(ctx, "container", "inspect", "--format", "{{json .NetworkSettings.Networks}}", e.self)
	if err != nil {
		return nil, err
	}
	var networks map[string]struct {
		IPAddress         string
		GlobalIPv6Address string
	}
	if err := json.Unmarshal([]byte(output), &networks); err != nil {
		return nil, fmt.Errorf("decode the networks of %s: %w", e.self, err)
	}
	var addresses []netip.Addr
	for _, name := range slices.Sorted(maps.Keys(networks)) {
		if strings.HasPrefix(name, "bv-") {
			continue
		}
		for _, raw := range []string{networks[name].IPAddress, networks[name].GlobalIPv6Address} {
			if raw == "" {
				continue
			}
			address, err := netip.ParseAddr(raw)
			if err != nil {
				return nil, fmt.Errorf("address of %s on %s: %w", e.self, name, err)
			}
			addresses = append(addresses, address)
		}
	}
	if len(addresses) == 0 {
		return nil, fmt.Errorf("container %s has no network of its own", e.self)
	}
	return addresses, nil
}

// Write implements preview.Engine.
func (e *Engine) Write(project string, config []byte) error {
	dir, err := e.projectDir(project)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create stack directory: %w", err)
	}
	temporary := filepath.Join(dir, composeFile+".tmp")
	if err := os.WriteFile(temporary, config, 0o600); err != nil {
		return fmt.Errorf("write compose model: %w", err)
	}
	if err := os.Rename(temporary, filepath.Join(dir, composeFile)); err != nil {
		return fmt.Errorf("replace compose model: %w", err)
	}
	return nil
}

// Pull implements preview.Engine.
func (e *Engine) Pull(ctx context.Context, project string, services []string) error {
	args, err := e.composeArgs(project)
	if err != nil {
		return err
	}
	_, err = e.run(ctx, append(append(args, "pull", "--quiet"), services...)...)
	if err != nil && isMissingImage(err.Error()) {
		return fmt.Errorf("%w: %w", preview.ErrImageNotFound, err)
	}
	return err
}

// isMissingImage recognises the messages of both Docker image stores.
func isMissingImage(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "manifest unknown") ||
		strings.Contains(message, "manifest for ") && strings.Contains(message, "not found") ||
		strings.Contains(message, "failed to resolve reference") && strings.Contains(message, ": not found")
}

// Up implements preview.Engine.
func (e *Engine) Up(ctx context.Context, project string, recreate bool) error {
	args, err := e.composeArgs(project)
	if err != nil {
		return err
	}
	args = append(args, "up", "--detach", "--no-build", "--remove-orphans",
		"--wait", "--wait-timeout", strconv.Itoa(int(startupTimeout.Seconds())))
	if recreate {
		args = append(args, "--force-recreate")
	}
	_, err = e.run(ctx, args...)
	return err
}

// Stop implements preview.Engine.
func (e *Engine) Stop(ctx context.Context, project string) error {
	args, err := e.composeArgs(project)
	if err != nil {
		return err
	}
	_, err = e.run(ctx, append(args, "stop")...)
	return err
}

// Attach implements preview.Engine.
func (e *Engine) Attach(ctx context.Context, network string) error {
	if e.self == "" {
		return nil
	}
	_, err := e.run(ctx, "network", "connect", network, e.self)
	if err != nil && strings.Contains(err.Error(), "already exists in network") {
		return nil
	}
	return err
}

func (e *Engine) detach(ctx context.Context, network string) error {
	if e.self == "" {
		return nil
	}
	_, err := e.run(ctx, "network", "disconnect", "--force", network, e.self)
	if err != nil {
		message := strings.ToLower(err.Error())
		if strings.Contains(message, "is not connected") || strings.Contains(message, "not found") ||
			strings.Contains(message, "no such network") {
			return nil
		}
	}
	return err
}

// Remove implements preview.Engine.
func (e *Engine) Remove(ctx context.Context, project, network string) error {
	args, err := e.composeArgs(project)
	if err != nil {
		return err
	}
	// A network cannot be removed while Branchverse is connected to it.
	if err := e.detach(ctx, network); err != nil {
		return err
	}
	if _, err := e.run(ctx, append(args, "down", "--volumes", "--remove-orphans")...); err != nil {
		return err
	}
	// Volumes that an earlier version of the file declared are unknown to
	// "down", so they are found by their project label.
	volumes, err := e.run(ctx, "volume", "ls", "--quiet", "--filter", "label=com.docker.compose.project="+project)
	if err != nil {
		return err
	}
	if names := strings.Fields(volumes); len(names) > 0 {
		if _, err := e.run(ctx, append([]string{"volume", "rm"}, names...)...); err != nil {
			return err
		}
	}
	dir, err := e.projectDir(project)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("delete stack directory: %w", err)
	}
	return nil
}

// ImageIDs implements preview.Engine.
func (e *Engine) ImageIDs(ctx context.Context, project string) (string, error) {
	args, err := e.composeArgs(project)
	if err != nil {
		return "", err
	}
	output, err := e.run(ctx, append(args, "images", "--quiet")...)
	if err != nil {
		return "", err
	}
	ids := strings.Fields(output)
	slices.Sort(ids)
	return strings.Join(slices.Compact(ids), ","), nil
}

// ImageRevision implements preview.Engine.
func (e *Engine) ImageRevision(ctx context.Context, image string) (string, error) {
	// The image name must not be mistaken for an option.
	output, err := e.run(ctx, "image", "inspect", "--format", "{{json .Config.Labels}}", "--", image)
	if err != nil {
		return "", err
	}
	var labels map[string]string
	if err := json.Unmarshal([]byte(output), &labels); err != nil {
		return "", fmt.Errorf("decode the labels of %s: %w", image, err)
	}
	return labels[revisionLabel], nil
}

// PruneImages implements preview.Engine. It affects every image on the host.
func (e *Engine) PruneImages(ctx context.Context, olderThan time.Duration) error {
	_, err := e.run(ctx, "image", "prune", "--all", "--force", "--filter", "until="+olderThan.String())
	return err
}

// Logs implements preview.Engine.
func (e *Engine) Logs(ctx context.Context, project string, tail int) (string, error) {
	args, err := e.composeArgs(project)
	if err != nil {
		return "", err
	}
	return e.run(ctx, append(args, "logs", "--no-color", "--tail", strconv.Itoa(tail))...)
}

func (e *Engine) projectDir(project string) (string, error) {
	if !projectPattern.MatchString(project) {
		return "", fmt.Errorf("invalid project name %q", project)
	}
	return filepath.Join(e.dir, project), nil
}

// composeArgs selects a project. Without a written model, Compose still finds
// the resources of a project by name.
func (e *Engine) composeArgs(project string) ([]string, error) {
	dir, err := e.projectDir(project)
	if err != nil {
		return nil, err
	}
	args := []string{"compose", "--ansi", "never", "--project-name", project}
	file := filepath.Join(dir, composeFile)
	switch _, err := os.Stat(file); {
	case err == nil:
		args = append(args, "--project-directory", dir, "--file", file)
	case !errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("check compose model: %w", err)
	}
	return args, nil
}

// run executes Docker and returns its standard output. Log output of
// containers arrives on both streams, so "logs" returns the two combined.
func (e *Engine) run(ctx context.Context, args ...string) (string, error) {
	command := exec.CommandContext(ctx, e.binary, args...) //nolint:gosec // arguments are validated and no shell is involved
	command.Env = environment()
	command.WaitDelay = 5 * time.Second
	stdout := &tailBuffer{limit: maxOutput}
	stderr := &tailBuffer{limit: maxOutput}
	command.Stdout, command.Stderr = stdout, stderr
	if slices.Contains(args, "logs") {
		command.Stderr = stdout
	}

	if err := command.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("docker was interrupted: %w", ctx.Err())
		}
		detail := lastLines(stderr.String())
		if detail == "" {
			detail = lastLines(stdout.String())
		}
		return "", fmt.Errorf("docker: %w: %s", err, detail)
	}
	return stdout.String(), nil
}

func environment() []string {
	var env []string
	for _, name := range inheritedVariables {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

func lastLines(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) > maxErrorLines {
		lines = lines[len(lines)-maxErrorLines:]
	}
	return strings.Join(lines, "\n")
}

// tailBuffer keeps the last bytes written to it.
type tailBuffer struct {
	limit int
	data  []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if excess := len(b.data) - b.limit; excess > 0 {
		b.data = append(b.data[:0], b.data[excess:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string { return strings.ToValidUTF8(string(b.data), "") }
