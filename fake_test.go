package pagath_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/athendat/pagath-sdk-go"
)

// reply answers one request sent through the fake transport.
type reply func(request *http.Request) (*http.Response, error)

// recordedRequest is what the fake transport saw of a request.
type recordedRequest struct {
	Method string
	// Path is the escaped path plus the query, without the origin.
	Path   string
	Header http.Header
	Body   string
}

// fakePagath is the scripted HTTP boundary shared by the unit tests and the contract
// replay: an http.RoundTripper that answers the API from a script and /oauth/token by
// itself, and records every request. Token requests issue token-1, token-2... unless an
// OAuth answer is scripted.
type fakePagath struct {
	mu            sync.Mutex
	api           []reply
	oauth         []reply
	tokenFailure  reply // answers every token request when set
	tokenLifetime int
	issued        int
	requests      []recordedRequest
	tokenRequests []recordedRequest
}

func newFake(replies ...reply) *fakePagath {
	return &fakePagath{api: replies, tokenLifetime: 900}
}

const (
	testClientID     = "client-id"
	testClientSecret = "client-secret"
)

// client returns a client of the sandbox that sends every request through the fake.
func (f *fakePagath) client(t testing.TB) *pagath.Client {
	t.Helper()
	return f.clientWith(t, pagath.Config{})
}

// clientWith completes config with the sandbox, test credentials and the fake transport.
func (f *fakePagath) clientWith(t testing.TB, config pagath.Config) *pagath.Client {
	t.Helper()
	if config.Environment == (pagath.Environment{}) {
		config.Environment = pagath.Sandbox
	}
	if config.ClientID == "" && config.TokenProvider == nil {
		config.ClientID, config.ClientSecret = testClientID, testClientSecret
	}
	if config.HTTPClient == nil {
		config.HTTPClient = &http.Client{}
	}
	config.HTTPClient.Transport = f
	client, err := pagath.NewClient(config)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return client
}

func (f *fakePagath) RoundTrip(request *http.Request) (*http.Response, error) {
	recorded := recordedRequest{Method: request.Method, Path: request.URL.EscapedPath(), Header: request.Header.Clone()}
	if request.URL.RawQuery != "" {
		recorded.Path += "?" + request.URL.RawQuery
	}
	if request.Body != nil {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		recorded.Body = string(body)
		request.Body = io.NopCloser(bytes.NewReader(body))
	}
	f.mu.Lock()
	var next reply
	if request.URL.Host == "auth-sandbox.pagath.cu" {
		f.tokenRequests = append(f.tokenRequests, recorded)
		if f.tokenFailure != nil {
			next = f.tokenFailure
		} else if len(f.oauth) > 0 {
			next, f.oauth = f.oauth[0], f.oauth[1:]
		} else {
			f.issued++
			next = jsonReply(200, map[string]any{"access_token": fmt.Sprintf("token-%d", f.issued), "token_type": "Bearer", "expires_in": f.tokenLifetime})
		}
	} else {
		f.requests = append(f.requests, recorded)
		if len(f.api) > 0 {
			next, f.api = f.api[0], f.api[1:]
		}
	}
	f.mu.Unlock()
	if next == nil {
		return nil, fmt.Errorf("no response scripted for %s %s", request.Method, request.URL)
	}
	return next(request)
}

// sent returns the API requests, without the token requests.
func (f *fakePagath) sent() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedRequest(nil), f.requests...)
}

// sentTokens returns the token requests.
func (f *fakePagath) sentTokens() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedRequest(nil), f.tokenRequests...)
}

// respond answers with a status, headers and an exact body text.
func respond(status int, header map[string]string, body string) reply {
	return func(request *http.Request) (*http.Response, error) {
		response := &http.Response{
			StatusCode: status, Status: fmt.Sprintf("%d %s", status, http.StatusText(status)),
			Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
			Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)),
			Request: request,
		}
		for name, value := range header {
			response.Header.Set(name, value)
		}
		return response, nil
	}
}

// jsonReply answers with a JSON body and the v1 API version.
func jsonReply(status int, body any) reply {
	text, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return respond(status, map[string]string{"Content-Type": "application/json; charset=utf-8", "API-Version": "v1"}, string(text))
}

// problemReply answers with Problem Details.
func problemReply(status int, code string) reply {
	text, _ := json.Marshal(map[string]any{"type": "https://athendat.site/problems/" + code, "title": "Problem", "status": status, "code": code, "detail": "Detail of " + code})
	return respond(status, map[string]string{"Content-Type": "application/problem+json", "API-Version": "v1"}, string(text))
}

// errNetwork is what the fake transport fails with when the network fails.
var errNetwork = errors.New("dial tcp: connection refused")

// failNetwork fails as the network does.
func failNetwork() reply {
	return func(*http.Request) (*http.Response, error) { return nil, errNetwork }
}

// hang never answers: the request ends only when its context is done, as when the
// HTTPClient timeout or the caller's context cancels it.
func hang() reply {
	return func(request *http.Request) (*http.Response, error) {
		<-request.Context().Done()
		return nil, request.Context().Err()
	}
}

// cancelCaller cancels the caller's context while the request is in flight.
func cancelCaller(cancel context.CancelFunc) reply {
	return func(request *http.Request) (*http.Response, error) {
		cancel()
		return hang()(request)
	}
}

// testOrder is an order as the API returns it.
func testOrder() map[string]any {
	return map[string]any{
		"id": "o-1", "reference": "R1", "gateway": "future-gateway", "amount": 12.5, "currency": "CUP",
		"creationStatus": "created", "paymentStatus": "pending", "webhookUrl": "https://app.test/hooks",
		"link": "https://pay.example/order", "qrCode": "payment-qr",
		"createdAt": "2026-11-01T12:00:00Z", "expiresAt": nil,
	}
}

// pagathError asserts that err is an *pagath.Error with the given code.
func pagathError(t testing.TB, err error, code pagath.ErrorCode) *pagath.Error {
	t.Helper()
	var failure *pagath.Error
	if !errors.As(err, &failure) {
		t.Fatalf("got %v (%T), want a *pagath.Error", err, err)
	}
	if failure.Code != code {
		t.Fatalf("got code %q (%v), want %q", failure.Code, err, code)
	}
	return failure
}
