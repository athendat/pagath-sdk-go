package pagath_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"testing"
	"testing/synctest"
	"time"

	"github.com/athendat/pagath-sdk-go"
)

func authorizations(requests []recordedRequest) []string {
	var values []string
	for _, request := range requests {
		values = append(values, request.Header.Get("Authorization"))
	}
	return values
}

func equal(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestUnauthorizedRenewsTheTokenAndRetriesOnce(t *testing.T) {
	fake := newFake(problemReply(401, "unauthorized"), jsonReply(200, testOrder()))
	order, err := fake.client(t).Orders.Get(context.Background(), "o-1")
	if err != nil || order.ID != "o-1" {
		t.Fatalf("Get: %v", err)
	}
	if got := authorizations(fake.sent()); !equal(got, []string{"Bearer token-1", "Bearer token-2"}) {
		t.Fatalf("sent %v", got)
	}
	if len(fake.sentTokens()) != 2 {
		t.Fatalf("token requests %d", len(fake.sentTokens()))
	}
}

func TestSecondUnauthorizedIsAuthentication(t *testing.T) {
	fake := newFake(problemReply(401, "unauthorized"), problemReply(401, "unauthorized"), jsonReply(200, testOrder()))
	client := fake.client(t)
	_, err := client.Orders.Get(context.Background(), "o-1")
	failure := pagathError(t, err, pagath.CodeAuthentication)
	if failure.Status != 401 || failure.Problem.Code != "unauthorized" || len(fake.sent()) != 2 {
		t.Fatalf("got %+v after %d requests", failure, len(fake.sent()))
	}
	// The second rejected token was discarded too: the next call obtains another one.
	if _, err := client.Orders.Get(context.Background(), "o-1"); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := authorizations(fake.sent()); got[2] != "Bearer token-3" {
		t.Fatalf("sent %v", got)
	}
}

func TestOAuthErrorIsAuthenticationWithTheOAuthCode(t *testing.T) {
	fake := newFake()
	fake.oauth = []reply{respond(401, map[string]string{"Content-Type": "application/json; charset=utf-8"}, `{"error":"invalid_client","error_description":"Unknown client"}`)}
	_, err := fake.client(t).Orders.Get(context.Background(), "o-1")
	failure := pagathError(t, err, pagath.CodeAuthentication)
	if failure.Status != 401 || failure.Problem.Code != "invalid_client" || failure.Problem.Detail != "Unknown client" {
		t.Fatalf("got %+v", failure)
	}
	if len(fake.sent()) != 0 || len(fake.sentTokens()) != 1 {
		t.Fatal("an OAuth error was retried or reached the API")
	}
}

func TestAuthorizationServerFailureIsTransportNotAuthentication(t *testing.T) {
	for _, status := range []int{500, 502, 503, 522} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			fake := newFake()
			fake.oauth = []reply{respond(status, map[string]string{"Content-Type": "text/html"}, "<html>error</html>")}
			_, err := fake.client(t).Orders.Get(context.Background(), "o-1")
			failure := pagathError(t, err, pagath.CodeTransport)
			if failure.Status != status || errors.Is(err, pagath.ErrAuthentication) {
				t.Fatalf("got %+v", failure)
			}
			if len(fake.sent()) != 0 {
				t.Fatal("the API was called without a token")
			}
		})
	}
}

func TestTokenFailureIsTransportWithoutReachingTheAPI(t *testing.T) {
	for name, oauth := range map[string]reply{
		"network":    failNetwork(),
		"unreadable": jsonReply(200, map[string]any{"token_type": "Bearer"}),
	} {
		t.Run(name, func(t *testing.T) {
			fake := newFake()
			fake.oauth = []reply{oauth}
			_, err := fake.client(t).Orders.Get(context.Background(), "o-1")
			pagathError(t, err, pagath.CodeTransport)
			if len(fake.sent()) != 0 {
				t.Fatal("the API was called without a token")
			}
		})
	}
	fake := newFake()
	fake.oauth = []reply{failNetwork()}
	_, err := fake.client(t).Orders.Get(context.Background(), "o-1")
	if !errors.Is(err, errNetwork) {
		t.Fatalf("%v does not keep the network failure", err)
	}
}

func TestTokenRequestsTheConfiguredScopes(t *testing.T) {
	fake := newFake(jsonReply(200, testOrder()))
	client := fake.clientWith(t, pagath.Config{Scopes: []string{"payments:read", "payments:write"}})
	if _, err := client.Orders.Get(context.Background(), "o-1"); err != nil {
		t.Fatalf("Get: %v", err)
	}
	form, _ := url.ParseQuery(fake.sentTokens()[0].Body)
	if form.Get("grant_type") != "client_credentials" || form.Get("scope") != "payments:read payments:write" {
		t.Fatalf("form %v", form)
	}
}

// getAfter waits d and then queries an order, returning the token it sent.
func getAfter(t *testing.T, client *pagath.Client, fake *fakePagath, d time.Duration) string {
	t.Helper()
	time.Sleep(d)
	if _, err := client.Orders.Get(context.Background(), "o-1"); err != nil {
		t.Fatalf("Get: %v", err)
	}
	sent := fake.sent()
	return sent[len(sent)-1].Header.Get("Authorization")
}

func TestTokenIsRenewedThirtySecondsBeforeItExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newFake(jsonReply(200, testOrder()), jsonReply(200, testOrder()), jsonReply(200, testOrder()))
		fake.tokenLifetime = 900
		client := fake.client(t)
		if got := getAfter(t, client, fake, 0); got != "Bearer token-1" {
			t.Fatalf("first call sent %s", got)
		}
		if got := getAfter(t, client, fake, 869*time.Second); got != "Bearer token-1" {
			t.Fatalf("outside the margin sent %s", got)
		}
		if got := getAfter(t, client, fake, time.Second); got != "Bearer token-2" {
			t.Fatalf("inside the margin sent %s", got)
		}
	})
}

// The margin is the shorter of 30 s and half the lifetime, as in .NET and TypeScript.
func TestShortTokenIsRenewedAtHalfItsLife(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newFake(jsonReply(200, testOrder()), jsonReply(200, testOrder()), jsonReply(200, testOrder()))
		fake.tokenLifetime = 40
		client := fake.client(t)
		getAfter(t, client, fake, 0)
		if got := getAfter(t, client, fake, 19*time.Second); got != "Bearer token-1" {
			t.Fatalf("before half its life sent %s", got)
		}
		if got := getAfter(t, client, fake, time.Second); got != "Bearer token-2" {
			t.Fatalf("at half its life sent %s", got)
		}
	})
}
