package httpapi_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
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
	previews   []preview.Preview
	state      preview.SyncState
	listErr    error
	requestErr error
	logsErr    error
	block      chan struct{}

	authErr    error
	refreshErr error
	keyErr     error
	key        *preview.APIKey

	mu        sync.Mutex
	requests  []string
	tail      int
	refreshed []string
	revoked   int
}

func (f *fakePreviews) RequestRefresh(_ context.Context, branch string) ([]string, error) {
	f.refreshed = append(f.refreshed, branch)
	return []string{"feat"}, f.refreshErr
}

func (f *fakePreviews) Authorize(_ context.Context, key string) error {
	if f.authErr == nil && key != "secret" {
		return preview.ErrUnauthorized
	}
	return f.authErr
}

func (f *fakePreviews) APIKey(context.Context) (*preview.APIKey, error) { return f.key, f.keyErr }

func (f *fakePreviews) CreateAPIKey(context.Context) (string, preview.APIKey, error) {
	return "secret", preview.APIKey{Hash: "hash", CreatedAt: time.Unix(1_800_000_000, 0).UTC()}, f.keyErr
}

func (f *fakePreviews) RevokeAPIKey(context.Context) error {
	f.revoked++
	return f.keyErr
}

func (f *fakePreviews) List(context.Context) ([]preview.Preview, error) { return f.previews, f.listErr }

func (f *fakePreviews) Request(_ context.Context, name string, action preview.Action) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, string(action)+" "+name)
	return f.requestErr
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
				ImageRevision: "0000000",
			},
		},
	}
	response := call(t, router, handler(previews), http.MethodGet, "/api/previews")
	expect(t, response, 200,
		`"repository":"acme/app"`, `"error":"rate limit"`, `"url":"https://feat.example.com"`,
		`"url":"https://github.com/acme/app/pull/4"`, `"pullRequest":null`, `"deployedAt":null`, `"available":true`,
		`"imageRevision":"0000000"`, `"imageOutdated":true`)

	expect(t, call(t, router, handler(&fakePreviews{}), http.MethodGet, "/api/previews"), 200,
		`"previews":[]`, `"lastSuccessAt":null`)
	expect(t, call(t, router, handler(&fakePreviews{listErr: errors.New("secret detail")}), http.MethodGet, "/api/previews"), 500,
		`"code":"internal"`)
}

func TestActions(t *testing.T) {
	router := contract(t)
	previews := &fakePreviews{}
	h := handler(previews)

	want := []string{"start feat", "stop feat", "restart feat", "delete feat"}
	for _, action := range []string{"start", "stop", "restart", "delete"} {
		expect(t, call(t, router, h, http.MethodPost, "/api/previews/feat/"+action), 202)
	}
	if !slices.Equal(previews.requests, want) {
		t.Fatalf("requests = %v, want %v", previews.requests, want)
	}
	expect(t, call(t, router, h, http.MethodPost, "/api/previews/feat/delete", "Sec-Fetch-Site", "same-origin"), 202)

	// Code running in a preview is on a sibling subdomain: same site, other origin.
	previews.requests = nil
	for _, headers := range [][]string{
		{"Sec-Fetch-Site", "same-site"},
		{"Sec-Fetch-Site", "cross-site"},
		{"Origin", "https://feat.example.com"},
		{"Origin", "https://feat-preview.example.com"},
	} {
		expect(t, call(t, router, h, http.MethodPost, "/api/previews/feat/delete", headers...), 403)
	}
	unknown := httptest.NewRecorder()
	h.ServeHTTP(unknown, httptest.NewRequest(http.MethodPost, "/api/previews/feat/explode", nil))
	expect(t, unknown, 404, `"not_found"`)
	if len(previews.requests) != 0 {
		t.Errorf("a refused request was executed: %v", previews.requests)
	}

	for err, status := range map[error]int{preview.ErrNotFound: 404, preview.ErrRemoving: 409, errors.New("x"): 500} {
		previews.requestErr = err
		expect(t, call(t, router, h, http.MethodPost, "/api/previews/feat/stop"), status, `"code"`)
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

func TestRefresh(t *testing.T) {
	router := contract(t)
	previews := &fakePreviews{}
	h := handler(previews)
	const target = "/api/hooks/refresh?branch=feature%2Flogin"

	expect(t, call(t, router, h, http.MethodPost, target), 401, `"unauthorized"`)
	expect(t, call(t, router, h, http.MethodPost, target, "X-API-Key", "wrong"), 401)
	expect(t, call(t, router, h, http.MethodPost, target, "Authorization", "Bearer secret"), 401)
	if len(previews.refreshed) != 0 {
		t.Fatalf("an unauthorized request was executed: %v", previews.refreshed)
	}

	expect(t, call(t, router, h, http.MethodPost, target, "X-API-Key", "secret"), 202,
		`"previews":[{"name":"feat","url":"https://feat.example.com"}]`)
	if len(previews.refreshed) != 1 || previews.refreshed[0] != "feature/login" {
		t.Errorf("refreshed = %v", previews.refreshed)
	}
	for _, bad := range []string{"/api/hooks/refresh", "/api/hooks/refresh?branch=",
		"/api/hooks/refresh?branch=" + strings.Repeat("a", 256)} {
		expect(t, call(t, router, h, http.MethodPost, bad, "X-API-Key", "secret"), 400, `"invalid_request"`)
	}
	// A preview page must not be able to use a key it got hold of.
	expect(t, call(t, router, h, http.MethodPost, target, "X-API-Key", "secret", "Sec-Fetch-Site", "same-site"), 403)

	for err, want := range map[error]struct {
		status int
		code   string
	}{
		preview.ErrUnknownBranch:     {404, "not_found"},
		preview.ErrSourceUnavailable: {502, "repository_unavailable"},
		errors.New("x"):              {500, "internal"},
	} {
		previews.refreshErr = err
		expect(t, call(t, router, h, http.MethodPost, target, "X-API-Key", "secret"), want.status, want.code)
	}
	previews.authErr = preview.ErrTooManyAttempts
	expect(t, call(t, router, h, http.MethodPost, target, "X-API-Key", "secret"), 429, `"too_many_requests"`)
	previews.authErr = errors.New("database")
	expect(t, call(t, router, h, http.MethodPost, target, "X-API-Key", "secret"), 500)
}

func TestAPIKeyManagement(t *testing.T) {
	router := contract(t)
	previews := &fakePreviews{}
	h := handler(previews)

	expect(t, call(t, router, h, http.MethodGet, "/api/api-key"), 200, `"createdAt":null`)
	previews.key = &preview.APIKey{Hash: "hash", CreatedAt: time.Unix(1_800_000_000, 0).UTC()}
	response := call(t, router, h, http.MethodGet, "/api/api-key")
	expect(t, response, 200, `"createdAt":"2027-01-15T08:00:00Z"`)
	if strings.Contains(response.Body.String(), "hash") {
		t.Errorf("the hash was returned: %s", response.Body)
	}
	expect(t, call(t, router, h, http.MethodPost, "/api/api-key"), 201, `"key":"secret"`)
	expect(t, call(t, router, h, http.MethodDelete, "/api/api-key"), 204)

	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		expect(t, call(t, router, h, method, "/api/api-key", "Sec-Fetch-Site", "same-site"), 403)
	}
	if previews.revoked != 1 {
		t.Errorf("revoked %d times", previews.revoked)
	}

	previews.keyErr = errors.New("database")
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		expect(t, call(t, router, h, method, "/api/api-key"), 500, `"internal"`)
	}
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
