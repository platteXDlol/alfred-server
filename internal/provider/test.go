package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	testTimeout   = 10 * time.Second
	maxBody       = 1 << 20 // per provider response
	maxModels     = 500
	maxVoiceProbe = 20 // models asked for their voices
	maxPages      = 10 // anthropic model list pages
)

// TestResult is the contract's ProviderTestResult. Failures are OK=false with a
// message for the owner; the message never contains the API key.
type TestResult struct {
	OK      bool     `json:"ok"`
	Message string   `json:"message"`
	Models  []string `json:"models"`
	Voices  []string `json:"voices"`
}

// statusError is a non-2xx answer from the provider.
type statusError struct{ code int }

func (e statusError) Error() string { return fmt.Sprintf("HTTP %d", e.code) }

var errTooLarge = errors.New("too large")

// Test connects to a provider and lists its models and voices.
// It returns ErrNotFound for an unknown id; provider failures are in the result.
func (s *Store) Test(ctx context.Context, id string) (TestResult, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return TestResult{}, err
	}
	key, err := s.apiKey(ctx, id)
	if errors.Is(err, errUndecryptable) {
		return TestResult{Message: "The stored API key cannot be decrypted (was secret.key replaced?). Please enter the API key again.",
			Models: []string{}, Voices: []string{}}, nil
	}
	if err != nil {
		return TestResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	c := client{http: s.client, base: p.BaseURL, kind: p.Kind, key: key}
	res := TestResult{Models: []string{}, Voices: []string{}}
	if p.Kind == Anthropic {
		res.Models, err = c.anthropicModels(ctx)
	} else {
		res.Models, err = c.openAIModels(ctx)
		if err == nil {
			res.Voices = c.voices(ctx, res.Models)
		}
	}
	if err != nil {
		return TestResult{Message: s.explain(err), Models: []string{}, Voices: []string{}}, nil
	}
	res.OK = true
	res.Message = fmt.Sprintf("Connected: %d models, %d voices.", len(res.Models), len(res.Voices))
	return res, nil
}

// explain turns a discovery error into a message for the owner.
func (s *Store) explain(err error) string {
	var se statusError
	var ue *url.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("No answer within %s.", s.timeout)
	case errors.As(err, &se) && (se.code == http.StatusUnauthorized || se.code == http.StatusForbidden):
		return fmt.Sprintf("The provider rejected the API key (%s).", se)
	case errors.As(err, &se) && se.code == http.StatusNotFound:
		return "No model list found (HTTP 404). Check the base URL."
	case errors.As(err, &se):
		return fmt.Sprintf("The provider answered %s.", se)
	case errors.Is(err, errTooLarge):
		return "The provider's answer is too large."
	case errors.Is(err, errTooManyModels):
		return fmt.Sprintf("The provider lists too many models (more than %d).", maxModels)
	case errors.As(err, &ue):
		return "Cannot reach the provider: " + ue.Err.Error()
	default:
		return "The provider's answer is not a valid model list."
	}
}

var errTooManyModels = errors.New("too many models")

// client talks to one provider.
type client struct {
	http *http.Client
	base string
	kind Kind
	key  string
}

// getJSON GETs path (e.g. "/v1/models?limit=100") and decodes the JSON answer into v.
func (c client) getJSON(ctx context.Context, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint(c.base, path), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if c.kind == Anthropic {
		req.Header.Set("anthropic-version", "2023-06-01")
		if c.key != "" {
			req.Header.Set("x-api-key", c.key)
		}
	} else if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return statusError{res.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		return err
	}
	if len(body) > maxBody {
		return errTooLarge
	}
	return json.Unmarshal(body, v)
}

type modelList struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
	HasMore bool   `json:"has_more"`
	LastID  string `json:"last_id"`
}

func (c client) openAIModels(ctx context.Context) ([]string, error) {
	var list modelList
	if err := c.getJSON(ctx, "/v1/models", &list); err != nil {
		return nil, err
	}
	return addModels(nil, list)
}

func (c client) anthropicModels(ctx context.Context) ([]string, error) {
	var models []string
	after := ""
	for range maxPages {
		q := url.Values{"limit": {"100"}}
		if after != "" {
			q.Set("after_id", after)
		}
		var list modelList
		if err := c.getJSON(ctx, "/v1/models?"+q.Encode(), &list); err != nil {
			return nil, err
		}
		var err error
		if models, err = addModels(models, list); err != nil {
			return nil, err
		}
		if !list.HasMore || list.LastID == "" || list.LastID == after {
			return models, nil
		}
		after = list.LastID
	}
	return nil, errTooManyModels
}

// addModels appends the ids of list to models, without empties and duplicates.
func addModels(models []string, list modelList) ([]string, error) {
	if list.Data == nil {
		return nil, errors.New("no data array")
	}
	for _, m := range list.Data {
		if m.ID != "" && !slices.Contains(models, m.ID) {
			models = append(models, m.ID)
		}
	}
	if len(models) > maxModels {
		return nil, errTooManyModels
	}
	if models == nil {
		models = []string{}
	}
	return models, nil
}

// voices asks the audio.cpp/Kokoro/Speaches extension GET /v1/audio/voices, first
// without and then per model (audio.cpp lists voices per model). Providers without
// the endpoint have no voices; voice errors never fail the test.
func (c client) voices(ctx context.Context, models []string) []string {
	voices := []string{}
	if !c.addVoices(ctx, "/v1/audio/voices", &voices) {
		return voices
	}
	for _, m := range models[:min(len(models), maxVoiceProbe)] {
		c.addVoices(ctx, "/v1/audio/voices?"+url.Values{"model": {m}}.Encode(), &voices)
	}
	return voices
}

// addVoices appends the voice ids at path to voices and reports whether the call worked.
// Voices may be strings or objects with an id.
func (c client) addVoices(ctx context.Context, path string, voices *[]string) bool {
	var list struct {
		Voices []json.RawMessage `json:"voices"`
	}
	if err := c.getJSON(ctx, path, &list); err != nil {
		return false
	}
	for _, raw := range list.Voices {
		var v string
		if json.Unmarshal(raw, &v) != nil {
			var obj struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(raw, &obj)
			v = obj.ID
		}
		if v != "" && !slices.Contains(*voices, v) && len(*voices) < maxModels {
			*voices = append(*voices, v)
		}
	}
	return true
}

// endpoint joins base and path; a base ending in /v1 does not get a second /v1.
func endpoint(base, path string) string {
	if strings.HasSuffix(base, "/v1") {
		return base + strings.TrimPrefix(path, "/v1")
	}
	return base + path
}
