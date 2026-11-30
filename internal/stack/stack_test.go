package stack_test

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Neokil/branchverse/internal/stack"
)

var options = stack.Options{
	Variables: map[string]string{
		"BRANCHVERSE_APP_IMAGE": "acme/app:feature-login",
		"BRANCHVERSE_TAG":       "feature-login",
		"BRANCHVERSE_HOST":      "feature-login.example.com",
	},
	Alias:       "bv-feature-login",
	EdgeNetwork: "bv-feature-login-edge",
}

const valid = `
name: ignored
x-defaults: &defaults
  restart: unless-stopped
services:
  web:
    <<: *defaults
    image: ${BRANCHVERSE_APP_IMAGE}
    labels:
      branchverse.port: 8080
    environment:
      PUBLIC_HOST: $BRANCHVERSE_HOST
      PRICE: "5$$"
    depends_on: [db]
    volumes:
      - uploads:/uploads
      - type: tmpfs
        target: /cache
  worker:
    image: acme/worker:${BRANCHVERSE_TAG}
  db:
    image: postgres:17
    environment: ["POSTGRES_PASSWORD=preview"]
    networks: [backend]
    volumes: ["dbdata:/var/lib/postgresql/data"]
networks:
  backend:
    internal: true
volumes:
  uploads:
  dbdata: {driver: local}
`

type rendered struct {
	Name     string `json:"name"`
	Services map[string]struct {
		Image       string `json:"image"`
		Restart     string `json:"restart"`
		Environment any    `json:"environment"`
		Networks    any    `json:"networks"`
	} `json:"services"`
	Networks map[string]map[string]any `json:"networks"`
}

func TestRenderValidFile(t *testing.T) {
	result, err := stack.Render([]byte(valid), options)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if result.WebPort != 8080 {
		t.Errorf("WebPort = %d, want 8080", result.WebPort)
	}
	if !slices.Equal(result.AppServices, []string{"web", "worker"}) {
		t.Errorf("AppServices = %v, want [web worker]", result.AppServices)
	}

	var model rendered
	if err := json.Unmarshal(result.Config, &model); err != nil {
		t.Fatalf("decode rendered model: %v", err)
	}
	web := model.Services["web"]
	webNetworks, _ := web.Networks.(map[string]any)
	if web.Image != "acme/app:feature-login" || model.Services["worker"].Image != "acme/worker:feature-login" {
		t.Errorf("images = %q, %q", web.Image, model.Services["worker"].Image)
	}
	if web.Restart != "unless-stopped" {
		t.Errorf("merge key was not resolved, restart = %q", web.Restart)
	}
	env, _ := web.Environment.(map[string]any)
	if env["PUBLIC_HOST"] != "feature-login.example.com" || env["PRICE"] != "5$$" {
		t.Errorf("environment = %v", env)
	}
	if _, ok := webNetworks["default"]; !ok {
		t.Error("web service lost the default network")
	}
	if _, ok := webNetworks["branchverse-edge"]; !ok {
		t.Error("web service is not attached to the edge network")
	}
	if got := fmt.Sprint(model.Services["db"].Networks); got != "[backend]" {
		t.Errorf("db networks = %s, only the web service may join the edge network", got)
	}
	if model.Networks["branchverse-edge"]["name"] != "bv-feature-login-edge" {
		t.Errorf("edge network = %v", model.Networks["branchverse-edge"])
	}
	if model.Name != "" || strings.Contains(string(result.Config), "x-defaults") {
		t.Error("name and extension fields must be removed")
	}
}

func TestRenderKeepsDeclaredWebNetworks(t *testing.T) {
	file := `
services:
  web:
    image: ${BRANCHVERSE_APP_IMAGE}
    labels: ["branchverse.port=80"]
    networks: [front]
networks:
  front:
`
	result, err := stack.Render([]byte(file), options)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	var model rendered
	if err := json.Unmarshal(result.Config, &model); err != nil {
		t.Fatal(err)
	}
	networks, _ := model.Services["web"].Networks.(map[string]any)
	if _, ok := networks["default"]; ok || len(networks) != 2 {
		t.Errorf("networks = %v, want front and the edge network", networks)
	}
}

// Every case adds one dangerous or unsupported construct to a valid service.
func TestRenderRejectsUnsafeInput(t *testing.T) {
	base := "services:\n  web:\n    image: ${BRANCHVERSE_APP_IMAGE}\n    labels: {branchverse.port: 80}\n"
	cases := map[string]struct{ file, want string }{
		"privileged":              {base + "    privileged: true\n", "privileged is not allowed"},
		"host network":            {base + "    network_mode: host\n", "network_mode is not allowed"},
		"host pid":                {base + "    pid: host\n", "pid is not allowed"},
		"devices":                 {base + "    devices: [/dev/sda:/dev/sda]\n", "devices is not allowed"},
		"capabilities":            {base + "    cap_add: [SYS_ADMIN]\n", "cap_add is not allowed"},
		"published ports":         {base + "    ports: ['80:80']\n", "ports is not allowed"},
		"build":                   {base + "    build: .\n", "build is not allowed"},
		"env file":                {base + "    env_file: /run/secrets/token\n", "env_file is not allowed"},
		"extends":                 {base + "    extends: {file: /etc/x, service: a}\n", "extends is not allowed"},
		"container name":          {base + "    container_name: branchverse\n", "container_name is not allowed"},
		"unconfined":              {base + "    security_opt: ['seccomp:unconfined']\n", "only no-new-privileges"},
		"include":                 {base + "include: [/etc/passwd]\n", `"include" is not allowed`},
		"secrets":                 {base + "secrets: {a: {file: /etc/passwd}}\n", `"secrets" is not allowed`},
		"docker socket":           {base + "    volumes: ['/var/run/docker.sock:/var/run/docker.sock']\n", "host paths are not allowed"},
		"relative bind":           {base + "    volumes: ['./data:/data']\n", "host paths are not allowed"},
		"long bind":               {base + "    volumes: [{type: bind, source: /, target: /host}]\n", "only the types volume and tmpfs"},
		"undeclared volume":       {base + "    volumes: [{type: volume, source: other, target: /x}]\n", "is not declared"},
		"bind via driver":         {base + "volumes: {a: {driver_opts: {o: bind, device: /}}}\n", "driver_opts is not allowed"},
		"external volume":         {base + "volumes: {a: {external: true}}\n", "external is not allowed"},
		"named volume":            {base + "volumes: {a: {name: branchverse-data}}\n", "name is not allowed"},
		"external network":        {base + "networks: {a: {external: true}}\n", "external is not allowed"},
		"host driver":             {base + "networks: {a: {driver: host}}\n", "driver is not allowed"},
		"reserved network":        {base + "networks: {branchverse-edge: {}}\n", "reserved"},
		"unknown network":         {base + "    networks: [other]\n", "not declared"},
		"process variable":        {base + "    environment: {A: '${BRANCHVERSE_GITHUB_TOKEN}'}\n", "is not allowed"},
		"default syntax":          {base + "    environment: {A: '${HOME:-x}'}\n", "is not allowed"},
		"lone dollar":             {base + "    environment: {A: 'cost $ 5'}\n", "is not allowed"},
		"inherited env":           {base + "    environment: [HOME]\n", "NAME=value"},
		"inherited map env":       {base + "    environment: {HOME: }\n", "needs a value"},
		"dollar in key":           {base + "    environment: {'$HOME': x}\n", "keys must not contain"},
		"duplicate key":           {base + "    labels: {branchverse.port: 80, com.docker.compose.project: x}\n", "mapping key"},
		"reserved label":          {"services:\n  web:\n    image: ${BRANCHVERSE_APP_IMAGE}\n    labels: {branchverse.port: 80, com.docker.compose.project: x}\n", "is reserved"},
		"dotted service":          {base + "  api.github.com:\n    image: x\n", "reserved service name"},
		"reserved service":        {base + "  bv-other:\n    image: x\n", "reserved service name"},
		"front alias service":     {base + "  branchverse-front:\n    image: x\n", "reserved service name"},
		"reserved hostname":       {base + "    hostname: branchverse-front\n", "hostname is invalid or reserved"},
		"public hostname":         {base + "    hostname: api.github.com\n", "hostname is invalid or reserved"},
		"missing image":           {base + "  db: {}\n", "image is required"},
		"two web services":        {base + "  api:\n    image: x\n    labels: {branchverse.port: 81}\n", "only one service"},
		"no web service":          {"services:\n  web:\n    image: ${BRANCHVERSE_APP_IMAGE}\n", "none has it"},
		"bad port":                {"services:\n  web:\n    image: ${BRANCHVERSE_APP_IMAGE}\n    labels: {branchverse.port: http}\n", "must be a port number"},
		"fixed image":             {"services:\n  web:\n    image: app:latest\n    labels: {branchverse.port: 80}\n", "image: ${BRANCHVERSE_APP_IMAGE}"},
		"own image with the tag":  {"services:\n  web:\n    image: app:${BRANCHVERSE_TAG}\n    labels: {branchverse.port: 80}\n", "image: ${BRANCHVERSE_APP_IMAGE}"},
		"suffixed app image":      {"services:\n  web:\n    image: ${BRANCHVERSE_APP_IMAGE}-x\n    labels: {branchverse.port: 80}\n", "image: ${BRANCHVERSE_APP_IMAGE}"},
		"no services":             {"volumes: {a: }\n", "at least one service"},
		"empty":                   {"", "empty"},
		"not a mapping":           {"- a\n", "not a valid YAML mapping"},
		"second document":         {base + "---\nservices: {}\n", "exactly one YAML document"},
		"non-string key":          {base + "    environment: {1: a, true: b}\n", ""},
		"too large":               {base + "# " + strings.Repeat("x", stack.MaxFileSize) + "\n", "larger than"},
		"alias bomb is contained": {"a: &a [x,x,x,x,x,x,x,x,x]\nb: &b [*a,*a,*a,*a,*a,*a,*a,*a,*a]\nc: &c [*b,*b,*b,*b,*b,*b,*b,*b,*b]\nd: &d [*c,*c,*c,*c,*c,*c,*c,*c,*c]\ne: &e [*d,*d,*d,*d,*d,*d,*d,*d,*d]\nf: &f [*e,*e,*e,*e,*e,*e,*e,*e,*e]\ng: &g [*f,*f,*f,*f,*f,*f,*f,*f,*f]\n", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := stack.Render([]byte(tc.file), options)
			if err == nil {
				t.Fatal("Render accepted the file")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}

// Variables can hold anything the operator shares, so what they insert is
// checked like the rest of the file.
func TestRenderChecksInsertedValues(t *testing.T) {
	base := "services:\n  web:\n    image: ${BRANCHVERSE_APP_IMAGE}\n    labels: {branchverse.port: 80}\n"
	cases := map[string]struct{ value, file, want string }{
		"host path":     {"/var/run/docker.sock", base + "    volumes: ['${SHARED}:/x']\n", "host paths are not allowed"},
		"inherited env": {"HOME", base + "    environment: ['${SHARED}']\n", "NAME=value"},
		"unconfined":    {"seccomp:unconfined", base + "    security_opt: ['${SHARED}']\n", "only no-new-privileges"},
		"edge network":  {"branchverse-edge", base + "    networks: ['${SHARED}']\n", "reserved"},
		"hostname":      {"branchverse", base + "    hostname: ${SHARED}\n", "hostname is invalid or reserved"},
		"reserved label": {"com.docker.compose.project=x", "services:\n  web:\n    image: ${BRANCHVERSE_APP_IMAGE}\n" +
			"    labels: ['branchverse.port=80', '${SHARED}']\n", "is reserved"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			opts := options
			opts.Variables = map[string]string{"BRANCHVERSE_APP_IMAGE": "acme/app:edge", "SHARED": tc.value}
			_, err := stack.Render([]byte(tc.file), opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

// A value is inserted into the parsed file, so it cannot add keys to it.
func TestRenderKeepsInsertedValuesAsText(t *testing.T) {
	opts := options
	opts.Variables = map[string]string{"BRANCHVERSE_APP_IMAGE": "acme/app:edge", "SHARED": "x\n    privileged: true"}
	file := "services:\n  web:\n    image: ${BRANCHVERSE_APP_IMAGE}\n    labels: {branchverse.port: 80}\n" +
		"    environment:\n      A: ${SHARED}\n"
	result, err := stack.Render([]byte(file), opts)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	var model struct {
		Services map[string]map[string]any `json:"services"`
	}
	if err := json.Unmarshal(result.Config, &model); err != nil {
		t.Fatal(err)
	}
	if _, ok := model.Services["web"]["privileged"]; ok {
		t.Errorf("a value added a key: %s", result.Config)
	}
}

// The documented examples must stay valid.
func TestRenderExampleFile(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/compose.branchverse.example.yml")
	if err != nil {
		t.Fatal(err)
	}
	result, err := stack.Render(raw, stack.Options{
		Variables: map[string]string{
			"BRANCHVERSE_APP_IMAGE": "acme/app:edge", "BRANCHVERSE_URL": "https://edge.example.com",
		},
		Alias: "bv-edge", EdgeNetwork: "bv-edge-edge",
	})
	if err != nil || result.WebPort != 8080 {
		t.Errorf("Render = %+v, %v", result.WebPort, err)
	}
}
