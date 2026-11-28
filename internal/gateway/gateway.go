// Package gateway is the single HTTP entry point. It sends requests for the
// domain to the overview page and requests for subdomains to the previews.
package gateway

import (
	"context"
	"errors"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/Neokil/branchverse/internal/preview"
)

// Upstreams finds the preview behind a subdomain.
type Upstreams interface {
	// Upstream returns an empty address while a preview cannot serve requests,
	// and preview.ErrNotFound for unknown names.
	Upstream(ctx context.Context, name string) (string, error)
}

// Options configure the gateway.
type Options struct {
	Domain       string
	PublicScheme string
	Upstreams    Upstreams
	// Dashboard serves the domain itself.
	Dashboard http.Handler
	// Health answers /healthz on every host that is not a preview.
	Health http.Handler
	Logger *slog.Logger
	// Transport reaches the previews; nil selects a suitable default.
	Transport http.RoundTripper
}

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

	name, isPreview := strings.CutSuffix(host, "."+g.options.Domain)
	switch {
	case isPreview && name != "" && !strings.Contains(name, "."):
		g.servePreview(w, r, name)
	case r.URL.Path == "/healthz":
		g.options.Health.ServeHTTP(w, r)
	case host == g.options.Domain:
		g.options.Dashboard.ServeHTTP(w, r)
	default:
		g.page(w, http.StatusNotFound, "Unknown address", "Nothing is served under this host name.", false)
	}
}

func (g *gateway) servePreview(w http.ResponseWriter, r *http.Request, name string) {
	address, err := g.options.Upstreams.Upstream(r.Context(), name)
	switch {
	case errors.Is(err, preview.ErrNotFound):
		g.page(w, http.StatusNotFound, "No such preview",
			"There is no preview named "+name+". Its pull request may have been closed.", false)
	case err != nil:
		g.options.Logger.Error("look up preview", "preview", name, "error", err)
		g.page(w, http.StatusInternalServerError, "Something went wrong", "The preview could not be looked up.", false)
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
	removeAccessToken(request.Out.Header)
}

// removeAccessToken keeps the Cloudflare Access session of the visitor away
// from the code of a preview, which could otherwise reuse it.
func removeAccessToken(header http.Header) {
	header.Del("Cf-Access-Jwt-Assertion")
	var kept []string
	for _, line := range header.Values("Cookie") {
		for cookie := range strings.SplitSeq(line, ";") {
			cookie = strings.TrimSpace(cookie)
			if cookie != "" && !strings.HasPrefix(cookie, "CF_Authorization") {
				kept = append(kept, cookie)
			}
		}
	}
	header.Del("Cookie")
	if len(kept) > 0 {
		header.Set("Cookie", strings.Join(kept, "; "))
	}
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
		"Overview": g.options.PublicScheme + "://" + g.options.Domain + "/",
	})
	if err != nil {
		g.options.Logger.Debug("write page", "error", err)
	}
}
