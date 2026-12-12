package pagath_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/athendat/pagath-sdk-go"
)

// gated holds a token request until release is closed, and then answers with next
// (a shared token when next is nil). It fails as soon as the request is cancelled.
func gated(release <-chan struct{}, next reply) reply {
	return func(request *http.Request) (*http.Response, error) {
		select {
		case <-release:
		case <-request.Context().Done():
			return nil, request.Context().Err()
		}
		if next == nil {
			return jsonReply(200, map[string]any{"access_token": "shared-token", "token_type": "Bearer", "expires_in": 900})(request)
		}
		return next(request)
	}
}

// orderReplies answers n queries with the test order.
func orderReplies(n int) []reply {
	replies := make([]reply, n)
	for i := range replies {
		replies[i] = jsonReply(200, testOrder())
	}
	return replies
}

// getConcurrently starts n queries, each with the context ctxs returns for it, and
// returns a function that waits for them and gives their errors in order.
func getConcurrently(client *pagath.Client, n int, ctx func(i int) context.Context) func() []error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { _, errs[i] = client.Orders.Get(ctx(i), "o-1") })
	}
	return func() []error { wg.Wait(); return errs }
}

const concurrentCalls = 5

func TestConcurrentCallsShareOneTokenRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		fake := newFake(orderReplies(concurrentCalls)...)
		fake.oauth = []reply{gated(release, nil)}
		client := fake.client(t)
		wait := getConcurrently(client, concurrentCalls, func(int) context.Context { return context.Background() })
		synctest.Wait()
		close(release)
		for i, err := range wait() {
			if err != nil {
				t.Fatalf("call %d: %v", i, err)
			}
		}
		if got := len(fake.sentTokens()); got != 1 {
			t.Fatalf("%d token requests, want 1", got)
		}
		for _, authorization := range authorizations(fake.sent()) {
			if authorization != "Bearer shared-token" {
				t.Fatalf("sent %s", authorization)
			}
		}
	})
}

func TestFailedRenewalIsSharedAndTheNextCallRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		fake := newFake(jsonReply(200, testOrder()))
		fake.oauth = []reply{gated(release, failNetwork())}
		client := fake.client(t)
		wait := getConcurrently(client, concurrentCalls, func(int) context.Context { return context.Background() })
		synctest.Wait()
		close(release)
		errs := wait()
		first := pagathError(t, errs[0], pagath.CodeTransport)
		for i, err := range errs {
			if failure := pagathError(t, err, pagath.CodeTransport); failure != first || !errors.Is(err, errNetwork) {
				t.Fatalf("call %d got %v, want the shared failure %v", i, err, first)
			}
		}
		if got := len(fake.sentTokens()); got != 1 || len(fake.sent()) != 0 {
			t.Fatalf("%d token requests and %d API requests, want 1 and 0", got, len(fake.sent()))
		}
		if _, err := client.Orders.Get(context.Background(), "o-1"); err != nil {
			t.Fatalf("the next call: %v", err)
		}
		if got := len(fake.sentTokens()); got != 2 {
			t.Fatalf("%d token requests, want a new one after the failure", got)
		}
	})
}

func TestCancelledCallDoesNotAbortTheSharedRenewal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		fake := newFake(jsonReply(200, testOrder()))
		fake.oauth = []reply{gated(release, nil)}
		client := fake.client(t)
		// The cancelled call is the one that starts the renewal.
		ctx, cancel := context.WithCancel(context.Background())
		cancelledCall := getConcurrently(client, 1, func(int) context.Context { return ctx })
		synctest.Wait()
		waitingCall := getConcurrently(client, 1, func(int) context.Context { return context.Background() })
		synctest.Wait()
		cancel()
		err := cancelledCall()[0]
		pagathError(t, err, pagath.CodeCancelled)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("%v does not match context.Canceled", err)
		}
		close(release)
		if err := waitingCall()[0]; err != nil {
			t.Fatalf("the waiting call: %v", err)
		}
		if got := authorizations(fake.sent()); len(fake.sentTokens()) != 1 || !equal(got, []string{"Bearer shared-token"}) {
			t.Fatalf("%d token requests, sent %v", len(fake.sentTokens()), got)
		}
	})
}

func TestRenewalIsAbortedWhenNoCallWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		aborted := make(chan struct{})
		fake := newFake(jsonReply(200, testOrder()))
		fake.oauth = []reply{func(request *http.Request) (*http.Response, error) {
			<-request.Context().Done()
			close(aborted)
			return nil, request.Context().Err()
		}}
		client := fake.client(t)
		ctx, cancel := context.WithCancel(context.Background())
		call := getConcurrently(client, 1, func(int) context.Context { return ctx })
		synctest.Wait()
		cancel()
		pagathError(t, call()[0], pagath.CodeCancelled)
		synctest.Wait()
		select {
		case <-aborted:
		default:
			t.Fatal("the renewal kept running with nobody waiting")
		}
		if _, err := client.Orders.Get(context.Background(), "o-1"); err != nil {
			t.Fatalf("the next call: %v", err)
		}
		if got := len(fake.sentTokens()); got != 2 {
			t.Fatalf("%d token requests, want a new renewal", got)
		}
	})
}

func TestConfiguredRenewalMargin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newFake(orderReplies(3)...)
		fake.tokenLifetime = 900
		client := fake.clientWith(t, pagath.Config{TokenRenewalMargin: time.Minute})
		getAfter(t, client, fake, 0)
		if got := getAfter(t, client, fake, 839*time.Second); got != "Bearer token-1" {
			t.Fatalf("outside the margin sent %s", got)
		}
		if got := getAfter(t, client, fake, time.Second); got != "Bearer token-2" {
			t.Fatalf("inside the margin sent %s", got)
		}
	})
}

// A margin longer than half the lifetime still renews at half the lifetime.
func TestConfiguredMarginKeepsTheHalfLifeRule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newFake(orderReplies(3)...)
		fake.tokenLifetime = 120
		client := fake.clientWith(t, pagath.Config{TokenRenewalMargin: 100 * time.Second})
		getAfter(t, client, fake, 0)
		if got := getAfter(t, client, fake, 59*time.Second); got != "Bearer token-1" {
			t.Fatalf("before half its life sent %s", got)
		}
		if got := getAfter(t, client, fake, time.Second); got != "Bearer token-2" {
			t.Fatalf("at half its life sent %s", got)
		}
	})
}

// recordingProvider issues token-1, token-2... and moves to the next one when the
// current one is invalidated.
type recordingProvider struct {
	mu          sync.Mutex
	current     int
	calls       []string
	failure     error
	invalidated []string
}

func (p *recordingProvider) Token(context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, "Token")
	if p.failure != nil {
		return "", p.failure
	}
	return fmt.Sprintf("token-%d", p.current+1), nil
}

func (p *recordingProvider) InvalidateToken(_ context.Context, token string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, "InvalidateToken "+token)
	p.invalidated = append(p.invalidated, token)
	if token == fmt.Sprintf("token-%d", p.current+1) {
		p.current++
	}
	return nil
}

func TestTokenProviderOnUnauthorized(t *testing.T) {
	provider := &recordingProvider{}
	fake := newFake(problemReply(401, "unauthorized"), jsonReply(200, testOrder()))
	client := fake.clientWith(t, pagath.Config{TokenProvider: provider})
	if _, err := client.Orders.Get(context.Background(), "o-1"); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := authorizations(fake.sent()); !equal(got, []string{"Bearer token-1", "Bearer token-2"}) {
		t.Fatalf("sent %v", got)
	}
	if want := []string{"Token", "InvalidateToken token-1", "Token"}; !equal(provider.calls, want) {
		t.Fatalf("provider calls %v, want %v", provider.calls, want)
	}
	if len(fake.sentTokens()) != 0 {
		t.Fatal("the SDK requested an OAuth token despite the provider")
	}
}

func TestTokenProviderIsCalledBeforeEveryRequest(t *testing.T) {
	provider := &recordingProvider{}
	fake := newFake(orderReplies(2)...)
	client := fake.clientWith(t, pagath.Config{TokenProvider: provider})
	for range 2 {
		if _, err := client.Orders.Get(context.Background(), "o-1"); err != nil {
			t.Fatalf("Get: %v", err)
		}
	}
	if !equal(provider.calls, []string{"Token", "Token"}) {
		t.Fatalf("provider calls %v", provider.calls)
	}
}

func TestTokenProviderFailureIsTransportWithoutReachingTheAPI(t *testing.T) {
	provider := &recordingProvider{failure: errNetwork}
	fake := newFake(jsonReply(200, testOrder()))
	_, err := fake.clientWith(t, pagath.Config{TokenProvider: provider}).Orders.Get(context.Background(), "o-1")
	pagathError(t, err, pagath.CodeTransport)
	if !errors.Is(err, errNetwork) || len(fake.sent()) != 0 {
		t.Fatalf("got %v after %d API requests", err, len(fake.sent()))
	}
}

func TestRevokeTokenRevokesAndDiscardsTheToken(t *testing.T) {
	fake := newFake(orderReplies(2)...)
	fake.oauth = []reply{
		jsonReply(200, map[string]any{"access_token": "token-1", "token_type": "Bearer", "expires_in": 900}),
		respond(200, map[string]string{"Cache-Control": "no-store"}, ""),
	}
	client := fake.client(t)
	getAfter(t, client, fake, 0)
	if err := client.Auth.RevokeToken(context.Background()); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	revocation := fake.sentTokens()[1]
	form, _ := url.ParseQuery(revocation.Body)
	if revocation.Path != "/oauth/revoke" || form.Get("token") != "token-1" || form.Get("token_type_hint") != "access_token" {
		t.Fatalf("revocation %s %v", revocation.Path, form)
	}
	if user, secret, ok := (&http.Request{Header: revocation.Header}).BasicAuth(); !ok || user != testClientID || secret != testClientSecret {
		t.Fatal("the revocation was not authenticated with the client credentials")
	}
	if got := getAfter(t, client, fake, 0); got != "Bearer token-1" || len(fake.sentTokens()) != 3 {
		t.Fatalf("after revoking sent %s with %d token requests, want a new token", got, len(fake.sentTokens()))
	}
}

func TestFailedRevocationStillDiscardsTheToken(t *testing.T) {
	fake := newFake(orderReplies(2)...)
	fake.oauth = []reply{
		jsonReply(200, map[string]any{"access_token": "old-token", "token_type": "Bearer", "expires_in": 900}),
		failNetwork(),
	}
	client := fake.client(t)
	getAfter(t, client, fake, 0)
	err := client.Auth.RevokeToken(context.Background())
	pagathError(t, err, pagath.CodeTransport)
	if got := getAfter(t, client, fake, 0); got != "Bearer token-1" {
		t.Fatalf("after a failed revocation sent %s, want a new token", got)
	}
}

func TestRevokeTokenWithoutTokenDoesNothing(t *testing.T) {
	fake := newFake()
	if err := fake.client(t).Auth.RevokeToken(context.Background()); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if len(fake.sentTokens()) != 0 {
		t.Fatal("a request was sent without a token to revoke")
	}
}

func TestRevokeTokenWithProviderIsAnExplanatoryError(t *testing.T) {
	fake := newFake()
	err := fake.clientWith(t, pagath.Config{TokenProvider: &recordingProvider{}}).Auth.RevokeToken(context.Background())
	pagathError(t, err, pagath.CodeInvalidArgument)
	if !strings.Contains(err.Error(), "TokenProvider") {
		t.Fatalf("%v does not explain that the provider owns revocation", err)
	}
}

func TestRevokeTokenWithCancelledContextIsCancelled(t *testing.T) {
	fake := newFake(jsonReply(200, testOrder()))
	client := fake.client(t)
	getAfter(t, client, fake, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := client.Auth.RevokeToken(ctx)
	pagathError(t, err, pagath.CodeCancelled)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("%v does not match context.Canceled", err)
	}
}
