// Package contracttest checks HTTP responses in tests against the pinned
// alfred-protocol contract (api/openapi.yaml).
package contracttest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"

	"github.com/platteXDlol/alfred-server/api"
)

// NewServer starts a test server for h. Every response it sends is validated
// against the contract; a violation fails t. The server closes when t ends.
func NewServer(t testing.TB, h http.Handler) *httptest.Server {
	t.Helper()
	c := load(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Record the response first, validate it, then pass it on unchanged.
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		c.validate(t, r, rec.Result())
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(srv.Close)
	return srv
}

// contract is the parsed openapi.yaml, ready to match requests.
type contract struct {
	router   routers.Router
	basePath string // servers[0].url, e.g. "/api/v1"
}

func (c *contract) validate(t testing.TB, r *http.Request, res *http.Response) {
	// Contract paths are relative to basePath; the router matches them without it.
	req := r.Clone(context.Background())
	path, ok := strings.CutPrefix(r.URL.Path, c.basePath)
	req.URL.Scheme, req.URL.Host, req.URL.Path = "http", r.Host, path

	route, params, err := c.router.FindRoute(req)
	if !ok || err != nil {
		t.Errorf("%s %s is not in the contract: %v", r.Method, r.URL.Path, err)
		return
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Errorf("read response body: %v", err)
		return
	}
	err = openapi3filter.ValidateResponse(context.Background(), &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: req, PathParams: params, Route: route},
		Status:                 res.StatusCode,
		Header:                 res.Header,
		Body:                   io.NopCloser(bytes.NewReader(body)),
		Options:                &openapi3filter.Options{IncludeResponseStatus: true, MultiError: true},
	})
	if err != nil {
		t.Errorf("%s %s → %d breaks the contract:\n%v\nbody: %s", r.Method, r.URL.Path, res.StatusCode, err, body)
	}
}

var (
	loadOnce sync.Once
	loaded   contract
	loadErr  error
)

// load parses the contract once per test binary.
func load(t testing.TB) *contract {
	t.Helper()
	loadOnce.Do(func() {
		doc, err := openapi3.NewLoader().LoadFromData(api.OpenAPI)
		if err != nil {
			loadErr = err
			return
		}
		if err := doc.Validate(context.Background()); err != nil {
			loadErr = err
			return
		}
		if len(doc.Servers) != 1 || !strings.HasPrefix(doc.Servers[0].URL, "/") {
			loadErr = errors.New("contract must have exactly one relative server URL")
			return
		}
		loaded.basePath = doc.Servers[0].URL
		doc.Servers = nil // match paths without host or base path
		forbidUnknownFields(doc)
		loaded.router, loadErr = legacy.NewRouter(doc)
	})
	if loadErr != nil {
		t.Fatalf("load contract: %v", loadErr)
	}
	return &loaded
}

// forbidUnknownFields sets additionalProperties: false on every object schema
// that does not say otherwise, so a response field missing from the contract
// fails the test. In memory only: the contract itself stays tolerant.
func forbidUnknownFields(doc *openapi3.T) {
	seen := map[*openapi3.Schema]bool{}
	var walk func(*openapi3.SchemaRef)
	walk = func(ref *openapi3.SchemaRef) {
		if ref == nil || ref.Value == nil || seen[ref.Value] {
			return
		}
		s := ref.Value
		seen[s] = true
		if s.Type.Is(openapi3.TypeObject) && s.AdditionalProperties.Has == nil && s.AdditionalProperties.Schema == nil {
			no := false
			s.AdditionalProperties.Has = &no
		}
		for _, p := range s.Properties {
			walk(p)
		}
		for _, list := range [][]*openapi3.SchemaRef{s.OneOf, s.AnyOf, s.AllOf} {
			for _, sub := range list {
				walk(sub)
			}
		}
		walk(s.Items)
		walk(s.Not)
		walk(s.AdditionalProperties.Schema)
	}
	for _, ref := range doc.Components.Schemas {
		walk(ref)
	}
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			for _, res := range op.Responses.Map() {
				if res.Value == nil {
					continue
				}
				for _, mt := range res.Value.Content {
					walk(mt.Schema)
				}
			}
		}
	}
}
