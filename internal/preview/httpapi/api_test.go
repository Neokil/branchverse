package httpapi_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"

	"github.com/Neokil/branchverse/internal/preview"
	"github.com/Neokil/branchverse/internal/preview/httpapi"
)

type fakePreviews struct {
	previews []preview.Preview
	state    preview.SyncState
	listErr  error
	resetErr error
	logsErr  error
	block    chan struct{}

	mu     sync.Mutex
	resets []string
	tail   int
}

func (f *fakePreviews) List(context.Context) ([]preview.Preview, error) { return f.previews, f.listErr }

func (f *fakePreviews) RequestReset(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resets = append(f.resets, name)
	return f.resetErr
}

func (f *fakePreviews) Logs(_ context.Context, _ string, tail int) (string, error) {
	f.mu.Lock()
	f.tail = tail
	f.mu.Unlock()
	if f.block != nil {
		<-f.block
	}
	return "line", f.logsErr
}

func (f *fakePreviews) URL(name string) string       { return "https://" + name + ".example.com" }
func (f *fakePreviews) SyncState() preview.SyncState { return f.state }

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func handler(previews *fakePreviews) http.Handler {
	return httpapi.New(httpapi.Options{
		Previews: previews, Repository: "acme/app", RepositoryURL: "https://github.com/acme/app", Logger: discard,
	})
}

func contract(t *testing.T) routers.Router {
	t.Helper()
	document, err := openapi3.NewLoader().LoadFromFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatalf("load contract: %v", err)
	}
	if err := document.Validate(context.Background()); err != nil {
		t.Fatalf("invalid contract: %v", err)
	}
	router, err := gorillamux.NewRouter(document)
	if err != nil {
		t.Fatal(err)
	}
	return router
}

// call performs a request and checks the response against the OpenAPI document.
func call(t *testing.T, router routers.Router, h http.Handler, method, target string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)

	route, params, err := router.FindRoute(request)
	if err != nil {
		t.Fatalf("%s %s is not in the contract: %v", method, target, err)
	}
	input := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: request, PathParams: params, Route: route},
		Status:                 response.Code,
		Header:                 response.Header(),
		Body:                   io.NopCloser(bytes.NewReader(response.Body.Bytes())),
		Options:                &openapi3filter.Options{IncludeResponseStatus: true},
	}
	if err := openapi3filter.ValidateResponse(context.Background(), input); err != nil {
		t.Errorf("%s %s (%d) violates the contract: %v", method, target, response.Code, err)
	}
	return response
}

func expect(t *testing.T, response *httptest.ResponseRecorder, status int, fragments ...string) {
	t.Helper()
	if response.Code != status {
		t.Errorf("status = %d, want %d: %s", response.Code, status, response.Body)
	}
	for _, fragment := range fragments {
		if !strings.Contains(response.Body.String(), fragment) {
			t.Errorf("body %s lacks %q", response.Body, fragment)
		}
	}
}

func TestList(t *testing.T) {
	router := contract(t)
	now := time.Now().UTC()
	previews := &fakePreviews{
		state: preview.SyncState{LastSuccess: &now, Error: "rate limit"},
		previews: []preview.Preview{
			{Target: preview.Target{Name: "latest", Kind: preview.KindLatest, Tag: "latest"}, Status: preview.StatusWaiting},
			{
				Target: preview.Target{Name: "feat", Kind: preview.KindPullRequest, Ref: "feat", Tag: "feat", PullRequest: 4, Title: "T", Commit: "c"},
				Status: preview.StatusRunning, WebPort: 80, DeployedAt: &now, DeployedCommit: "c",
			},
		},
	}
	response := call(t, router, handler(previews), http.MethodGet, "/api/previews")
	expect(t, response, 200,
		`"repository":"acme/app"`, `"error":"rate limit"`, `"url":"https://feat.example.com"`,
		`"url":"https://github.com/acme/app/pull/4"`, `"pullRequest":null`, `"deployedAt":null`, `"available":true`)

	expect(t, call(t, router, handler(&fakePreviews{}), http.MethodGet, "/api/previews"), 200,
		`"previews":[]`, `"lastSuccessAt":null`)
	expect(t, call(t, router, handler(&fakePreviews{listErr: errors.New("secret detail")}), http.MethodGet, "/api/previews"), 500,
		`"code":"internal"`)
}

func TestReset(t *testing.T) {
	router := contract(t)
	previews := &fakePreviews{}
	h := handler(previews)

	expect(t, call(t, router, h, http.MethodPost, "/api/previews/feat/reset"), 202)
	expect(t, call(t, router, h, http.MethodPost, "/api/previews/feat/reset", "Sec-Fetch-Site", "same-origin"), 202)
	if len(previews.resets) != 2 || previews.resets[0] != "feat" {
		t.Fatalf("resets = %v", previews.resets)
	}

	// Code running in a preview is on a sibling subdomain: same site, other origin.
	for _, headers := range [][]string{
		{"Sec-Fetch-Site", "same-site"},
		{"Sec-Fetch-Site", "cross-site"},
		{"Origin", "https://feat.example.com"},
	} {
		expect(t, call(t, router, h, http.MethodPost, "/api/previews/feat/reset", headers...), 403)
	}
	if len(previews.resets) != 2 {
		t.Errorf("a cross-origin request was executed: %v", previews.resets)
	}

	for err, status := range map[error]int{preview.ErrNotFound: 404, preview.ErrRemoving: 409, errors.New("x"): 500} {
		previews.resetErr = err
		expect(t, call(t, router, h, http.MethodPost, "/api/previews/feat/reset"), status, `"code"`)
	}
}

func TestLogs(t *testing.T) {
	router := contract(t)
	previews := &fakePreviews{}
	h := handler(previews)

	expect(t, call(t, router, h, http.MethodGet, "/api/previews/feat/logs"), 200, `"logs":"line"`)
	if previews.tail != 200 {
		t.Errorf("default tail = %d", previews.tail)
	}
	expect(t, call(t, router, h, http.MethodGet, "/api/previews/feat/logs?tail=1000"), 200)
	for _, tail := range []string{"0", "1001", "all"} {
		expect(t, call(t, router, h, http.MethodGet, "/api/previews/feat/logs?tail="+tail), 400, `"invalid_request"`)
	}
	previews.logsErr = preview.ErrNotFound
	expect(t, call(t, router, h, http.MethodGet, "/api/previews/feat/logs"), 404)
	previews.logsErr = errors.New("daemon down")
	expect(t, call(t, router, h, http.MethodGet, "/api/previews/feat/logs"), 502, `"logs_unavailable"`)
}

func TestLogRequestsAreBounded(t *testing.T) {
	router := contract(t)
	previews := &fakePreviews{block: make(chan struct{})}
	h := handler(previews)

	var wg sync.WaitGroup
	statuses := make(chan int, 10)
	for range 10 {
		wg.Go(func() {
			response := httptest.NewRecorder()
			h.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/previews/feat/logs", nil))
			statuses <- response.Code
		})
	}
	// Six requests exceed the limit and return immediately.
	for range 6 {
		if status := <-statuses; status != http.StatusTooManyRequests {
			t.Errorf("status = %d, want 429", status)
		}
	}
	close(previews.block)
	wg.Wait()
	previews.block = nil
	expect(t, call(t, router, h, http.MethodGet, "/api/previews/feat/logs"), 200)
}

func TestUnknownPath(t *testing.T) {
	response := httptest.NewRecorder()
	handler(&fakePreviews{}).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/nothing", nil))
	expect(t, response, 404, `"not_found"`)
}

func TestHealth(t *testing.T) {
	router := contract(t)
	healthy := httpapi.Health(func(context.Context) error { return nil }, discard)
	expect(t, call(t, router, healthy, http.MethodGet, "/healthz"), 200, `"status":"ok"`)
	sick := httpapi.Health(func(context.Context) error { return errors.New("disk") }, discard)
	expect(t, call(t, router, sick, http.MethodGet, "/healthz"), 503, `"unavailable"`)
}
