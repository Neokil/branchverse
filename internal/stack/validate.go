package stack

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The rules a Compose file has to follow. What is not listed here is rejected.
var (
	serviceKeys = set("cap_drop", "command", "cpus", "depends_on", "entrypoint", "environment",
		"expose", "healthcheck", "hostname", "image", "init", "labels", "mem_limit", "networks",
		"platform", "read_only", "restart", "security_opt", "shm_size", "stop_grace_period",
		"stop_signal", "tmpfs", "ulimits", "user", "volumes", "working_dir")
	topLevelKeys = set("name", "networks", "services", "version", "volumes")

	// Dots are excluded so a service name can never shadow a public host name.
	namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)
)

type validator struct {
	problems []string
}

func (v *validator) addf(format string, args ...any) {
	v.problems = append(v.problems, fmt.Sprintf(format, args...))
}

func (v *validator) err() error {
	if len(v.problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(v.problems, "; "))
}

// volumes accepts plain project-scoped volumes only. Driver options, external
// volumes and fixed names could all reach data outside the preview.
func (v *validator) volumes(value any) map[string]bool {
	return v.definitions("volumes", value, func(key string, option any) bool {
		return key == "driver" && option == "local" || key == "labels"
	})
}

func (v *validator) networks(value any) map[string]bool {
	declared := v.definitions("networks", value, func(key string, option any) bool {
		return key == "driver" && option == "bridge" || key == "internal" || key == "labels"
	})
	if declared[edgeNetwork] {
		v.addf("networks.%s is reserved", edgeNetwork)
	}
	declared[defaultNetwork] = true
	return declared
}

func (v *validator) definitions(kind string, value any, allowed func(key string, option any) bool) map[string]bool {
	declared := map[string]bool{}
	if value == nil {
		return declared
	}
	entries, ok := value.(map[string]any)
	if !ok {
		v.addf("%s must be a mapping", kind)
		return declared
	}
	for _, name := range sortedKeys(entries) {
		declared[name] = true
		if !namePattern.MatchString(name) {
			v.addf("%s.%s: invalid name", kind, name)
		}
		if entries[name] == nil {
			continue
		}
		options, ok := entries[name].(map[string]any)
		if !ok {
			v.addf("%s.%s must be a mapping", kind, name)
			continue
		}
		for _, key := range sortedKeys(options) {
			if !allowed(key, options[key]) {
				v.addf("%s.%s.%s is not allowed", kind, name, key)
			}
		}
	}
	return declared
}

func (v *validator) service(name string, value any, volumes, networks map[string]bool) (int, bool) {
	path := "services." + name
	if !validHostName(name) {
		v.addf("%s: invalid or reserved service name", path)
	}
	service, ok := value.(map[string]any)
	if !ok {
		v.addf("%s must be a mapping", path)
		return 0, false
	}
	for _, key := range sortedKeys(service) {
		if !serviceKeys[key] {
			v.addf("%s.%s is not allowed", path, key)
		}
	}
	if image, ok := service["image"].(string); !ok || image == "" {
		v.addf("%s.image is required", path)
	}
	if hostname, set := service["hostname"]; set {
		if text, ok := hostname.(string); !ok || !validHostName(text) {
			v.addf("%s.hostname is invalid or reserved", path)
		}
	}
	v.environment(path, service["environment"])
	v.serviceVolumes(path, service["volumes"], volumes)
	v.serviceNetworks(path, service["networks"], networks)
	v.securityOptions(path, service["security_opt"])
	return v.webPort(path, service["labels"])
}

// validHostName reports whether a preview may use a name that is resolvable on
// a network Branchverse joins. It must not shadow the names Branchverse uses.
func validHostName(name string) bool {
	return namePattern.MatchString(name) &&
		!strings.HasPrefix(name, "branchverse") && !strings.HasPrefix(name, "bv-")
}

// environment rejects entries without a value, which Compose would copy from
// the environment of the Branchverse process.
func (v *validator) environment(path string, value any) {
	switch typed := value.(type) {
	case nil:
	case map[string]any:
		for _, key := range sortedKeys(typed) {
			if typed[key] == nil {
				v.addf("%s.environment.%s needs a value", path, key)
			}
		}
	case []any:
		for _, entry := range typed {
			if text, ok := entry.(string); !ok || !strings.Contains(text, "=") {
				v.addf("%s.environment entry %v must have the form NAME=value", path, entry)
			}
		}
	default:
		v.addf("%s.environment must be a mapping or a list", path)
	}
}

func (v *validator) serviceVolumes(path string, value any, declared map[string]bool) {
	if value == nil {
		return
	}
	entries, ok := value.([]any)
	if !ok {
		v.addf("%s.volumes must be a list", path)
		return
	}
	for _, entry := range entries {
		switch typed := entry.(type) {
		case string:
			source, _, hasTarget := strings.Cut(typed, ":")
			// A single path without a colon is an anonymous volume.
			if hasTarget && !declared[source] {
				v.addf("%s.volumes: %q must use a volume declared under the top-level volumes key; host paths are not allowed", path, typed)
			}
		case map[string]any:
			source, _ := typed["source"].(string)
			switch typed["type"] {
			case "tmpfs":
			case "volume":
				if source != "" && !declared[source] {
					v.addf("%s.volumes: volume %q is not declared", path, source)
				}
			default:
				v.addf("%s.volumes: only the types volume and tmpfs are allowed", path)
			}
		default:
			v.addf("%s.volumes: unsupported entry", path)
		}
	}
}

func (v *validator) serviceNetworks(path string, value any, declared map[string]bool) {
	var names []string
	switch typed := value.(type) {
	case nil:
	case []any:
		for _, entry := range typed {
			name, ok := entry.(string)
			if !ok {
				v.addf("%s.networks: entries must be names", path)
				continue
			}
			names = append(names, name)
		}
	case map[string]any:
		names = sortedKeys(typed)
	default:
		v.addf("%s.networks must be a mapping or a list", path)
	}
	for _, name := range names {
		if name == edgeNetwork || !declared[name] {
			v.addf("%s.networks: network %q is not declared or is reserved", path, name)
		}
	}
}

func (v *validator) securityOptions(path string, value any) {
	if value == nil {
		return
	}
	entries, ok := value.([]any)
	if !ok {
		v.addf("%s.security_opt must be a list", path)
		return
	}
	for _, entry := range entries {
		if entry != "no-new-privileges:true" && entry != "no-new-privileges" {
			v.addf("%s.security_opt: only no-new-privileges is allowed", path)
		}
	}
}

func (v *validator) webPort(path string, value any) (int, bool) {
	labels := map[string]string{}
	switch typed := value.(type) {
	case nil:
	case map[string]any:
		for key, label := range typed {
			labels[key] = fmt.Sprint(label)
		}
	case []any:
		for _, entry := range typed {
			key, label, _ := strings.Cut(fmt.Sprint(entry), "=")
			labels[key] = label
		}
	default:
		v.addf("%s.labels must be a mapping or a list", path)
	}
	for _, key := range sortedKeys(labels) {
		if strings.HasPrefix(key, "com.docker.") {
			v.addf("%s.labels: %q is reserved", path, key)
		}
	}
	raw, ok := labels[PortLabel]
	if !ok {
		return 0, false
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		v.addf("%s.labels.%s must be a port number, got %q", path, PortLabel, raw)
	}
	return port, true
}

func set(values ...string) map[string]bool {
	result := make(map[string]bool, len(values))
	for _, value := range values {
		result[value] = true
	}
	return result
}
