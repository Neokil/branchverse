// Package httpapi exposes previews as the HTTP API of api/openapi.yaml.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Neokil/branchverse/internal/preview"
)

const (
	defaultTail    = 200
	maxTail        = 1000
	maxLogRequests = 4
	maxBodySize    = 1024
	requestTimeout = 20 * time.Second
)

// Previews is what the API needs from the preview service.
type Previews interface {
	List(ctx context.Context) ([]preview.Preview, error)
	RequestReset(ctx context.Context, name string) error
	Logs(ctx context.Context, name string, tail int) (string, error)
	URL(name string) string
	SyncState() preview.SyncState
}

// Options configure the API.
type Options struct {
	Previews      Previews
	Repository    string
	RepositoryURL string
	Logger        *slog.Logger
}

type api struct {
	options  Options
	logSlots chan struct{}
}

type overviewResponse struct {
	Repository    string            `json:"repository"`
	RepositoryURL string            `json:"repositoryUrl"`
	Sync          syncResponse      `json:"sync"`
	Previews      []previewResponse `json:"previews"`
}

type syncResponse struct {
	LastSuccessAt *time.Time `json:"lastSuccessAt"`
	Error         string     `json:"error"`
}

type previewResponse struct {
	Name           string               `json:"name"`
	Kind           preview.Kind         `json:"kind"`
	Ref            string               `json:"ref"`
	ImageTag       string               `json:"imageTag"`
	URL            string               `json:"url"`
	Status         preview.Status       `json:"status"`
	Message        string               `json:"message"`
	Available      bool                 `json:"available"`
	ResetPending   bool                 `json:"resetPending"`
	Commit         string               `json:"commit"`
	DeployedCommit string               `json:"deployedCommit"`
	DeployedAt     *time.Time           `json:"deployedAt"`
	PullRequest    *pullRequestResponse `json:"pullRequest"`
}

type pullRequestResponse struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
}

type logsResponse struct {
	Name string `json:"name"`
	Logs string `json:"logs"`
}

type errorResponse struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// New returns the handler for the paths below /api/. Browsers may only change
// state from the same origin; sibling preview subdomains are rejected.
func New(options Options) http.Handler {
	a := &api{options: options, logSlots: make(chan struct{}, maxLogRequests)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/previews", a.list)
	mux.HandleFunc("POST /api/previews/{name}/reset", a.reset)
	mux.HandleFunc("GET /api/previews/{name}/logs", a.logs)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		a.fail(w, http.StatusNotFound, "not_found", "Unknown API path.")
	})

	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBodySize)
		ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
		defer cancel()
		w.Header().Set("Cache-Control", "no-store")
		protected.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *api) list(w http.ResponseWriter, r *http.Request) {
	previews, err := a.options.Previews.List(r.Context())
	if err != nil {
		a.internal(w, "list previews", err)
		return
	}
	state := a.options.Previews.SyncState()
	response := overviewResponse{
		Repository:    a.options.Repository,
		RepositoryURL: a.options.RepositoryURL,
		Sync:          syncResponse{LastSuccessAt: state.LastSuccess, Error: state.Error},
		Previews:      make([]previewResponse, 0, len(previews)),
	}
	for _, p := range previews {
		item := previewResponse{
			Name: p.Name, Kind: p.Kind, Ref: p.Ref, ImageTag: p.Tag, URL: a.options.Previews.URL(p.Name),
			Status: p.Status, Message: p.Message,
			Available:    p.WebPort != 0 && p.Status != preview.StatusRemoving,
			ResetPending: p.ResetRequested, Commit: p.Commit, DeployedCommit: p.DeployedCommit,
			DeployedAt: p.DeployedAt,
		}
		if p.PullRequest != 0 {
			item.PullRequest = &pullRequestResponse{
				Number: p.PullRequest, Title: p.Title,
				URL: a.options.RepositoryURL + "/pull/" + strconv.Itoa(p.PullRequest),
			}
		}
		response.Previews = append(response.Previews, item)
	}
	a.respond(w, http.StatusOK, response)
}

func (a *api) reset(w http.ResponseWriter, r *http.Request) {
	switch err := a.options.Previews.RequestReset(r.Context(), r.PathValue("name")); {
	case errors.Is(err, preview.ErrNotFound):
		a.notFound(w)
	case errors.Is(err, preview.ErrRemoving):
		a.fail(w, http.StatusConflict, "removing", "The preview is being removed.")
	case err != nil:
		a.internal(w, "request reset", err)
	default:
		a.options.Logger.Info("reset requested", "preview", r.PathValue("name"),
			"user", r.Header.Get("Cf-Access-Authenticated-User-Email"))
		w.WriteHeader(http.StatusAccepted)
	}
}

func (a *api) logs(w http.ResponseWriter, r *http.Request) {
	tail := defaultTail
	if raw := r.URL.Query().Get("tail"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > maxTail {
			a.fail(w, http.StatusBadRequest, "invalid_request", "tail must be a number from 1 to 1000.")
			return
		}
		tail = value
	}
	select {
	case a.logSlots <- struct{}{}:
		defer func() { <-a.logSlots }()
	default:
		a.fail(w, http.StatusTooManyRequests, "too_many_requests", "Too many log requests are running. Try again.")
		return
	}

	name := r.PathValue("name")
	logs, err := a.options.Previews.Logs(r.Context(), name, tail)
	switch {
	case errors.Is(err, preview.ErrNotFound):
		a.notFound(w)
	case err != nil:
		a.options.Logger.Warn("read logs", "preview", name, "error", err)
		a.fail(w, http.StatusBadGateway, "logs_unavailable", "Docker could not provide the logs.")
	default:
		a.respond(w, http.StatusOK, logsResponse{Name: name, Logs: logs})
	}
}

func (a *api) notFound(w http.ResponseWriter) {
	a.fail(w, http.StatusNotFound, "not_found", "There is no such preview.")
}

func (a *api) internal(w http.ResponseWriter, action string, err error) {
	a.options.Logger.Error(action, "error", err)
	a.fail(w, http.StatusInternalServerError, "internal", "The request could not be completed.")
}

func (a *api) fail(w http.ResponseWriter, status int, code, message string) {
	a.respond(w, status, errorResponse{Error: errorDetail{Code: code, Message: message}})
}

func (a *api) respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		a.options.Logger.Debug("write response", "error", err)
	}
}

// Health reports whether the check succeeds.
func Health(check func(context.Context) error, logger *slog.Logger) http.Handler {
	a := &api{options: Options{Logger: logger}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := check(ctx); err != nil {
			logger.Error("health check", "error", err)
			a.fail(w, http.StatusServiceUnavailable, "unavailable", "The database cannot be used.")
			return
		}
		a.respond(w, http.StatusOK, map[string]string{"status": "ok"})
	})
}
