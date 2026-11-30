package preview_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Neokil/branchverse/internal/preview"
)

// secret contains characters that are written differently in the rendered model
// and in quoted messages.
const secret = `pa$word"with\quotes`

func share(variables map[string]string) func(*preview.Config) {
	return func(c *preview.Config) { c.SharedVariables = variables }
}

func TestSharedVariablesReachTheModel(t *testing.T) {
	f := newFixture(t, share(map[string]string{
		"API_KEY": "key-1234",
		"PRICE":   "5$",
		// The values of the preview cannot be replaced.
		"BRANCHVERSE_URL": "https://elsewhere.test",
	}))
	f.source.files = map[string]string{"c1": composeFile +
		"    environment: {KEY: '${API_KEY}', PRICE: $PRICE, URL: '${BRANCHVERSE_URL}'}\n"}
	f.sync(t)

	if p := f.get(t, "feat"); p.Status != preview.StatusRunning {
		t.Fatalf("preview = %s, %q", p.Status, p.Message)
	}
	model := f.engine.models["bv-feat"]
	for _, want := range []string{`"KEY": "key-1234"`, `"PRICE": "5$$"`, `"URL": "https://feat.example.com"`} {
		if !strings.Contains(model, want) {
			t.Errorf("model lacks %s:\n%s", want, model)
		}
	}
	// A variable is only passed on where the file uses it.
	if strings.Contains(f.engine.models["bv-edge"], "key-1234") {
		t.Error("a file without the variable received its value")
	}
}

func TestUnknownVariableIsRejected(t *testing.T) {
	f := newFixture(t, share(map[string]string{"API_KEY": "key-1234"}))
	f.source.files = map[string]string{"c1": composeFile + "    environment: {KEY: '${OTHER_KEY}'}\n"}
	f.sync(t)

	p := f.get(t, "feat")
	if p.Status != preview.StatusFailed || !strings.Contains(p.Message, "${OTHER_KEY}") ||
		!strings.Contains(p.Message, "API_KEY") || strings.Contains(p.Message, "key-1234") {
		t.Errorf("preview = %s, %q", p.Status, p.Message)
	}
}

func TestMessagesHideSharedValues(t *testing.T) {
	variables := map[string]string{"SECRET": secret, "LONGER": "x-" + secret + "-y", "SHORT": "1"}
	files := map[string]string{
		// Each of these messages repeats the value from the file.
		"volume":      composeFile + "    volumes: ['/${SECRET}:/data']\n",
		"environment": composeFile + "    environment: ['${SECRET}']\n",
		"longer":      composeFile + "    environment: ['${LONGER}']\n",
	}
	for name, file := range files {
		f := newFixture(t, share(variables))
		f.source.files = map[string]string{"c1": file}
		f.sync(t)

		p := f.get(t, "feat")
		if p.Status != preview.StatusFailed || !strings.Contains(p.Message, "***") ||
			strings.Contains(p.Message, "word") || strings.Contains(p.Message, "x-") {
			t.Errorf("%s: preview = %s, %q", name, p.Status, p.Message)
		}
	}

	f := newFixture(t, share(variables))
	f.engine.upErr["bv-feat"] = errors.New("invalid value " + secret + " in 1 service")
	f.sync(t)
	if p := f.get(t, "feat"); p.Message != "Starting failed: invalid value *** in 1 service" {
		t.Errorf("message = %q", p.Message)
	}
}
