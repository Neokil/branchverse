package config_test

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neokil/branchverse/internal/config"
)

// load reads a configuration whose shared_env_file "shared.env" has the content.
func load(t *testing.T, content string) (config.Config, error) {
	t.Helper()
	path := write(t, "shared_env_file: shared.env")
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "shared.env"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return config.Load(system(false), path)
}

func TestSharedVariables(t *testing.T) {
	cfg, err := load(t, "\ufeff# comment\r\n\r\n  # indented comment\nAPI_KEY=a=b#c\r\n"+
		"quoted=\"kept\"\n_dollar=${HOME}$$\nSPACED= both sides \nEMPTY=\n   \nLAST=x")
	want := map[string]string{
		"API_KEY": "a=b#c", "quoted": `"kept"`, "_dollar": "${HOME}$$", "SPACED": " both sides ", "EMPTY": "",
		"LAST": "x",
	}
	if err != nil || !maps.Equal(cfg.SharedVariables, want) {
		t.Errorf("variables = %q, %v; want %q", cfg.SharedVariables, err, want)
	}
}

func TestNoSharedVariablesByDefault(t *testing.T) {
	cfg, err := config.Load(system(false), write(t))
	if err != nil || len(cfg.SharedVariables) != 0 {
		t.Errorf("variables = %q, %v", cfg.SharedVariables, err)
	}
	if cfg, err := load(t, ""); err != nil || len(cfg.SharedVariables) != 0 {
		t.Errorf("empty file = %q, %v", cfg.SharedVariables, err)
	}
}

// Every invalid line is reported, without repeating any of its content.
func TestInvalidSharedVariables(t *testing.T) {
	cases := map[string]struct{ line, want string }{
		"no equals sign":  {"hunter2", "NAME=value"},
		"no name":         {"=hunter2", "NAME=value"},
		"space in name":   {"hunter2 =x", "NAME=value"},
		"leading space":   {" hunter2=x", "NAME=value"},
		"export":          {"export hunter2=x", "NAME=value"},
		"dash in name":    {"hunter-2=x", "NAME=value"},
		"digit first":     {"2hunter=x", "NAME=value"},
		"reserved":        {"BRANCHVERSE_URL=hunter2", "reserved"},
		"duplicate":       {"A=hunter2", "already defined"},
		"not UTF-8":       {"B=hunter2\xff", "UTF-8"},
		"zero byte":       {"B=hunter2\x00", "UTF-8"},
		"continued value": {"hunter2/abc+def==", "NAME=value"},
	}
	for name, tc := range cases {
		_, err := load(t, "A=1\n"+tc.line+"\n")
		if err == nil || !strings.Contains(err.Error(), "shared_env_file: line 2: ") ||
			!strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want %q", name, err, tc.want)
			continue
		}
		if strings.Contains(err.Error(), "hunter") {
			t.Errorf("%s: the error repeats the line: %v", name, err)
		}
	}

	_, err := load(t, "first\nsecond\n")
	if err == nil || !strings.Contains(err.Error(), "line 1") || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("not all lines are reported: %v", err)
	}
	if _, err := config.Load(system(false), write(t, "shared_env_file: missing")); err == nil ||
		!strings.Contains(err.Error(), "shared_env_file") {
		t.Errorf("a missing file was accepted: %v", err)
	}
}
