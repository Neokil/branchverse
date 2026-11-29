package gateway_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Neokil/branchverse/internal/gateway"
	"github.com/Neokil/branchverse/internal/preview"
)

type upstreams map[string]string

func (u upstreams) Upstream(_ context.Context, name string) (string, error) {
	switch name {
	case "broken":
		return "", errors.New("database is gone")
	case "stopped":
		return "", preview.ErrStopped
	}
	address, ok := u[name]
	if !ok {
		return "", preview.ErrNotFound
	}
	return address, nil
}

func text(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body) })
}

var nested = preview.Hosts{Domain: "example.com", Separator: "."}

func newGateway(known upstreams) http.Handler { return newGatewayFor(nested, known) }

func newGatewayFor(hosts preview.Hosts, known upstreams) http.Handler {
	return gateway.New(gateway.Options{
		Hosts: hosts, PublicScheme: "https", Upstreams: known,
		Dashboard: text("dashboard"), Health: text("healthy"),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func TestRouting(t *testing.T) {
	app := httptest.NewServer(text("from preview"))
	defer app.Close()
	handler := newGateway(upstreams{
		"feat":    app.Listener.Addr().String(),
		"waiting": "",
		"dead":    "127.0.0.1:1",
	})

	cases := []struct {
		host, path string
		status     int
		body       string
	}{
		{"example.com", "/", 200, "dashboard"},
		{"EXAMPLE.com.:443", "/api/previews", 200, "dashboard"},
		{"example.com", "/healthz", 200, "healthy"},
		{"127.0.0.1:8080", "/healthz", 200, "healthy"},
		{"127.0.0.1:8080", "/", 404, "Unknown address"},
		{"evil.com", "/api/previews", 404, "Unknown address"},
		{"notexample.com", "/", 404, "Unknown address"},
		{"a.feat.example.com", "/", 404, "Unknown address"},
		{"feat.example.com", "/", 200, "from preview"},
		{"Feat.example.com:443", "/healthz", 200, "from preview"},
		{"feat.example.com", "/api/previews", 200, "from preview"},
		{"gone.example.com", "/", 404, "No such preview"},
		{"waiting.example.com", "/", 503, "Preview not ready"},
		{"dead.example.com", "/", 502, "Preview not reachable"},
		{"broken.example.com", "/", 500, "Something went wrong"},
		{"stopped.example.com", "/", 503, "Preview stopped"},
	}
	for _, tc := range cases {
		request := httptest.NewRequest(http.MethodGet, tc.path, nil)
		request.Host = tc.host
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != tc.status || !strings.Contains(response.Body.String(), tc.body) {
			t.Errorf("%s%s = %d %q, want %d %q", tc.host, tc.path, response.Code, response.Body.String(), tc.status, tc.body)
		}
	}
}

func TestRoutingWithJoinedNames(t *testing.T) {
	app := httptest.NewServer(text("from preview"))
	defer app.Close()
	hosts := preview.Hosts{Domain: "preview.example.com", Separator: "-"}
	handler := newGatewayFor(hosts, upstreams{"feat-x": app.Listener.Addr().String()})

	cases := []struct {
		host   string
		status int
		body   string
	}{
		{"preview.example.com", 200, "dashboard"},
		{"feat-x-preview.example.com", 200, "from preview"},
		{"Feat-X-Preview.example.com:443", 200, "from preview"},
		{"gone-preview.example.com", 404, "No such preview"},
		{"-preview.example.com", 404, "Unknown address"},
		{"feat-x.preview.example.com", 404, "Unknown address"},
		{"a.feat-x-preview.example.com", 404, "Unknown address"},
		{"feat-xpreview.example.com", 404, "Unknown address"},
		{"other.example.com", 404, "Unknown address"},
		{"example.com", 404, "Unknown address"},
	}
	for _, tc := range cases {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.Host = tc.host
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != tc.status || !strings.Contains(response.Body.String(), tc.body) {
			t.Errorf("%s = %d %q, want %d %q", tc.host, response.Code, response.Body.String(), tc.status, tc.body)
		}
	}
}

func TestForwardedRequest(t *testing.T) {
	var got *http.Request
	var body string
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		content, _ := io.ReadAll(r.Body)
		body = string(content)
	}))
	defer app.Close()
	handler := newGateway(upstreams{"feat": app.Listener.Addr().String()})

	request := httptest.NewRequest(http.MethodPost, "/path?q=1", strings.NewReader("payload"))
	request.Host = "feat.example.com"
	request.Header.Set("Cookie", "session=1; other=2")
	request.Header.Set("X-Forwarded-For", "203.0.113.7")
	request.RemoteAddr = "10.0.0.2:5555"
	handler.ServeHTTP(httptest.NewRecorder(), request)

	if got == nil {
		t.Fatal("preview received nothing")
	}
	checks := []struct{ name, got, want string }{
		{"method", got.Method, "POST"},
		{"url", got.URL.String(), "/path?q=1"},
		{"host", got.Host, "feat.example.com"},
		{"body", body, "payload"},
		{"cookie", got.Header.Get("Cookie"), "session=1; other=2"},
		{"forwarded for", got.Header.Get("X-Forwarded-For"), "203.0.113.7, 10.0.0.2"},
		{"forwarded proto", got.Header.Get("X-Forwarded-Proto"), "https"},
		{"forwarded host", got.Header.Get("X-Forwarded-Host"), "feat.example.com"},
	}
	for _, check := range checks {
		if check.got != check.want {
			t.Errorf("%s = %q, want %q", check.name, check.got, check.want)
		}
	}
}

func TestUpgradedConnections(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		connection, buffer, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer connection.Close()
		fmt.Fprint(buffer, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		_ = buffer.Flush()
		line, _ := buffer.ReadString('\n')
		fmt.Fprint(buffer, "echo "+line)
		_ = buffer.Flush()
	}))
	defer app.Close()
	front := httptest.NewServer(newGateway(upstreams{"feat": app.Listener.Addr().String()}))
	defer front.Close()

	connection, err := net.Dial("tcp", front.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	fmt.Fprint(connection, "GET /socket HTTP/1.1\r\nHost: feat.example.com\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	reader := bufio.NewReader(connection)
	response, err := http.ReadResponse(reader, nil)
	if err != nil || response.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("response = %v, %v", response, err)
	}
	fmt.Fprint(connection, "hello\n")
	if line, err := reader.ReadString('\n'); err != nil || line != "echo hello\n" {
		t.Errorf("line = %q, %v", line, err)
	}
}
