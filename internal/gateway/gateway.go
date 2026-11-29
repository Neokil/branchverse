// Package gateway is the single HTTP entry point. It sends requests for the
// domain to the overview page and requests for preview hosts to the previews.
// Other hosts get an empty answer, because a wildcard DNS record may send any
// name here.
package gateway

import (
	"context"
	"errors"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/Neokil/branchverse/internal/preview"
)

// Upstreams finds the preview behind a name.
type Upstreams interface {
	// Upstream returns an empty address while a preview cannot serve requests,
	// preview.ErrStopped for one that a user stopped, and preview.ErrNotFound
	// for unknown names.
	Upstream(ctx context.Context, name string) (string, error)
}

// Options configure the gateway.
type Options struct {
	// Hosts tells which host belongs to which preview.
	Hosts        preview.Hosts
	PublicScheme string
	Upstreams    Upstreams
	// Dashboard serves the domain itself.
	Dashboard http.Handler
	// Health answers /healthz on the domain and on loopback hosts.
	Health http.Handler
	Logger *slog.Logger
	// Transport reaches the previews; nil selects a suitable default.
	Transport http.RoundTripper
}

const healthPath = "/healthz"

type targetKey struct{}

type gateway struct {
	options Options
	proxy   *httputil.ReverseProxy
}

// New creates the entry handler.
func New(options Options) http.Handler {
	if options.Transport == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		transport.DialContext = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
		transport.ResponseHeaderTimeout = 5 * time.Minute
		options.Transport = transport
	}
	g := &gateway{options: options}
	g.proxy = &httputil.ReverseProxy{
		Transport: options.Transport,
		Rewrite:   g.rewrite,
		ErrorLog:  slog.NewLogLogger(options.Logger.Handler(), slog.LevelDebug),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() == nil {
				options.Logger.Warn("preview request failed", "host", r.Host, "error", err)
			}
			g.page(w, http.StatusBadGateway, "Preview not reachable",
				"The preview is running but did not answer. Check its logs on the overview page.", true)
		},
	}
	return g
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if withoutPort, _, err := net.SplitHostPort(host); err == nil {
		host = withoutPort
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")

	name, isPreview := g.options.Hosts.Name(host)
	// The host decides first. Nothing else of a request for an unknown one is
	// looked at.
	switch {
	case isPreview:
		g.servePreview(w, r, name)
	case host == g.options.Hosts.Domain:
		if r.URL.Path == healthPath {
			g.options.Health.ServeHTTP(w, r)
			return
		}
		g.options.Dashboard.ServeHTTP(w, r)
	case isLoopback(host) && r.URL.Path == healthPath:
		g.options.Health.ServeHTTP(w, r)
	default:
		reject(w, http.StatusNotFound)
	}
}

// isLoopback reports whether a host names the machine itself, as in a health
// check that does not go through the proxy.
func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	address, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && address.IsLoopback()
}

// reject answers with a status only, which does not tell what runs here. Closing
// the connection lets the answer leave before any request body is read.
func reject(w http.ResponseWriter, status int) {
	w.Header().Set("Connection", "close")
	w.WriteHeader(status)
}

func (g *gateway) servePreview(w http.ResponseWriter, r *http.Request, name string) {
	address, err := g.options.Upstreams.Upstream(r.Context(), name)
	switch {
	case errors.Is(err, preview.ErrNotFound):
		reject(w, http.StatusNotFound)
	case errors.Is(err, preview.ErrStopped):
		g.page(w, http.StatusServiceUnavailable, "Preview stopped",
			"The preview "+name+" has been stopped. Start it on the overview page.", false)
	case err != nil:
		g.options.Logger.Error("look up preview", "preview", name, "error", err)
		// The name may not exist, so this must not reveal anything either.
		reject(w, http.StatusInternalServerError)
	case address == "":
		w.Header().Set("Retry-After", "5")
		g.page(w, http.StatusServiceUnavailable, "Preview not ready",
			"The preview "+name+" is not running yet. This page reloads automatically.", true)
	default:
		target := &url.URL{Scheme: "http", Host: address}
		g.proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), targetKey{}, target)))
	}
}

func (g *gateway) rewrite(request *httputil.ProxyRequest) {
	request.SetURL(request.In.Context().Value(targetKey{}).(*url.URL))
	request.Out.Host = request.In.Host
	request.Out.Header["X-Forwarded-For"] = request.In.Header["X-Forwarded-For"]
	request.SetXForwarded()
	// TLS ends at the proxy in front, so the connection itself does not tell.
	request.Out.Header.Set("X-Forwarded-Proto", g.options.PublicScheme)
}

var pageTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
{{if .Reload}}<meta http-equiv="refresh" content="5">{{end}}
<title>{{.Title}} · Branchverse</title>
</head>
<body>
<main>
<h1>{{.Title}}</h1>
<p>{{.Message}}</p>
<p><a href="{{.Overview}}">Go to the overview</a></p>
</main>
</body>
</html>
`))

func (g *gateway) page(w http.ResponseWriter, status int, title, message string, reload bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	err := pageTemplate.Execute(w, map[string]any{
		"Title": title, "Message": message, "Reload": reload,
		"Overview": g.options.PublicScheme + "://" + g.options.Hosts.Domain + "/",
	})
	if err != nil {
		g.options.Logger.Debug("write page", "error", err)
	}
}
