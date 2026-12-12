package pagath_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/athendat/pagath-sdk-go"
)

var errStore = errors.New("store down")

// fakeStore is a shared token store written for the tests: it holds one token and
// records every call. A non-nil failure makes every call fail.
type fakeStore struct {
	mu      sync.Mutex
	token   pagath.AccessToken
	found   bool
	failure error
	loads   int
	saves   []pagath.AccessToken
	deletes []string
	// onLoad runs inside Load, before it answers, with the number of the call.
	onLoad func(ctx context.Context, call int)
}

func (s *fakeStore) Load(ctx context.Context) (pagath.AccessToken, bool, error) {
	s.mu.Lock()
	s.loads++
	call := s.loads
	hook := s.onLoad
	s.mu.Unlock()
	if hook != nil {
		hook(ctx, call)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failure != nil {
		return pagath.AccessToken{}, false, s.failure
	}
	return s.token, s.found, nil
}

func (s *fakeStore) Save(_ context.Context, token pagath.AccessToken) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saves = append(s.saves, token)
	if s.failure != nil {
		return s.failure
	}
	s.token, s.found = token, true
	return nil
}

// Delete is compare-and-delete: it removes the stored token only when it is the one given.
func (s *fakeStore) Delete(_ context.Context, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deletes = append(s.deletes, token)
	if s.failure != nil {
		return s.failure
	}
	if s.found && s.token.Value == token {
		s.token, s.found = pagath.AccessToken{}, false
	}
	return nil
}

func (s *fakeStore) put(value string, expiresIn time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token, s.found = pagath.AccessToken{Value: value, ExpiresAt: time.Now().Add(expiresIn)}, true
}

func (s *fakeStore) loadCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loads
}

// undeletable is a store whose Delete does nothing, so it keeps handing out a token the
// API rejected.
type undeletable struct{ *fakeStore }

func (undeletable) Delete(context.Context, string) error { return nil }

// contextAware is a store that, like a real one, fails Delete when its context is done.
type contextAware struct{ *fakeStore }

func (s contextAware) Delete(ctx context.Context, token string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.fakeStore.Delete(ctx, token)
}

func getOrder(t *testing.T, client *pagath.Client) {
	t.Helper()
	if _, err := client.Orders.Get(context.Background(), "o-1"); err != nil {
		t.Fatalf("Get: %v", err)
	}
}

func TestTokenFromAnotherReplicaIsReused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{}
		store.put("replica-token", 10*time.Minute)
		fake := newFake(jsonReply(200, testOrder()))
		getOrder(t, fake.clientWith(t, pagath.Config{TokenStore: store}))
		if got := authorizations(fake.sent()); !equal(got, []string{"Bearer replica-token"}) {
			t.Fatalf("sent %v", got)
		}
		if len(fake.sentTokens()) != 0 || len(store.saves) != 0 {
			t.Fatalf("%d token requests, %d saves", len(fake.sentTokens()), len(store.saves))
		}
	})
}

func TestEmptyStoreRenewsAndSavesTheToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{}
		fake := newFake(jsonReply(200, testOrder()))
		getOrder(t, fake.clientWith(t, pagath.Config{TokenStore: store}))
		want := pagath.AccessToken{Value: "token-1", ExpiresAt: time.Now().Add(900 * time.Second)}
		if len(store.saves) != 1 || store.saves[0] != want {
			t.Fatalf("saves %v, want [%v]", store.saves, want)
		}
	})
}

func TestStoredTokenInsideTheMarginIsRenewedAndSaved(t *testing.T) {
	for name, expiresIn := range map[string]time.Duration{"inside margin": 10 * time.Second, "expired": -time.Minute} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := &fakeStore{}
				store.put("old", expiresIn)
				fake := newFake(jsonReply(200, testOrder()))
				getOrder(t, fake.clientWith(t, pagath.Config{TokenStore: store}))
				if got := authorizations(fake.sent()); !equal(got, []string{"Bearer token-1"}) {
					t.Fatalf("sent %v", got)
				}
				if len(store.saves) != 1 || store.saves[0].Value != "token-1" {
					t.Fatalf("saves %v", store.saves)
				}
			})
		})
	}
}

func TestStoreIsNotConsultedOnEveryRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{}
		store.put("replica-token", 10*time.Minute)
		fake := newFake(orderReplies(3)...)
		client := fake.clientWith(t, pagath.Config{TokenStore: store})
		for range 3 {
			getOrder(t, client)
		}
		if got := store.loadCount(); got != 1 {
			t.Fatalf("%d loads, want 1", got)
		}
	})
}

func TestRejectedTokenIsDeletedAndTheStoreIsReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{}
		store.put("replica-token", 10*time.Minute)
		fake := newFake(problemReply(401, "unauthorized"), jsonReply(200, testOrder()))
		getOrder(t, fake.clientWith(t, pagath.Config{TokenStore: store}))
		if !slices.Equal(store.deletes, []string{"replica-token"}) {
			t.Fatalf("deletes %v", store.deletes)
		}
		if got := store.loadCount(); got != 2 {
			t.Fatalf("%d loads, want 2", got)
		}
		if got := authorizations(fake.sent()); !equal(got, []string{"Bearer replica-token", "Bearer token-1"}) {
			t.Fatalf("sent %v", got)
		}
	})
}

func TestRereadAfter401UsesATokenAnotherReplicaStored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{}
		store.put("old", 10*time.Minute)
		store.onLoad = func(_ context.Context, call int) {
			if call == 2 { // the re-read after the 401: another replica has renewed
				store.put("fresh", 10*time.Minute)
			}
		}
		fake := newFake(problemReply(401, "unauthorized"), jsonReply(200, testOrder()))
		getOrder(t, fake.clientWith(t, pagath.Config{TokenStore: store}))
		if got := authorizations(fake.sent()); !equal(got, []string{"Bearer old", "Bearer fresh"}) {
			t.Fatalf("sent %v", got)
		}
		if len(fake.sentTokens()) != 0 {
			t.Fatal("renewed with OAuth instead of using the stored token")
		}
	})
}

func TestStoreThatStillHoldsTheRejectedTokenIsNotReused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{}
		store.put("old", 10*time.Minute)
		fake := newFake(problemReply(401, "unauthorized"), jsonReply(200, testOrder()))
		getOrder(t, fake.clientWith(t, pagath.Config{TokenStore: undeletable{store}}))
		if got := authorizations(fake.sent()); !equal(got, []string{"Bearer old", "Bearer token-1"}) {
			t.Fatalf("sent %v", got)
		}
	})
}

func TestStoreFailuresAreIgnored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{failure: errStore}
		fake := newFake(problemReply(401, "unauthorized"), jsonReply(200, testOrder()))
		client := fake.clientWith(t, pagath.Config{TokenStore: store})
		getOrder(t, client)
		if got := authorizations(fake.sent()); !equal(got, []string{"Bearer token-1", "Bearer token-2"}) {
			t.Fatalf("sent %v", got)
		}
		if len(store.saves) == 0 || len(store.deletes) == 0 {
			t.Fatalf("saves %d deletes %d: the store was not used", len(store.saves), len(store.deletes))
		}
		if err := client.Auth.RevokeToken(context.Background()); err != nil {
			t.Fatalf("RevokeToken: %v", err)
		}
	})
}

func TestCallerCancellationDuringLoadIsCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		store := &fakeStore{failure: errStore}
		store.onLoad = func(context.Context, int) {
			cancel()
			time.Sleep(time.Second) // let the caller notice before Load answers
		}
		fake := newFake(jsonReply(200, testOrder()))
		_, err := fake.clientWith(t, pagath.Config{TokenStore: store}).Orders.Get(ctx, "o-1")
		pagathError(t, err, pagath.CodeCancelled)
		time.Sleep(2 * time.Second) // the abandoned renewal ends
		if len(fake.sent()) != 0 {
			t.Fatal("the API was called")
		}
	})
}

func TestRevokeDeletesTheTokenFromTheStore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{}
		fake := newFake(orderReplies(2)...)
		client := fake.clientWith(t, pagath.Config{TokenStore: store})
		getOrder(t, client)
		if err := client.Auth.RevokeToken(context.Background()); err != nil {
			t.Fatalf("RevokeToken: %v", err)
		}
		if !slices.Equal(store.deletes, []string{"token-1"}) || store.found {
			t.Fatalf("deletes %v, found %v", store.deletes, store.found)
		}
		getOrder(t, client)
		if got := authorizations(fake.sent()); got[1] == "Bearer token-1" {
			t.Fatalf("the revoked token was reused: %v", got)
		}
	})
}

func TestRevokeDeletesEvenWhenRevocationFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{}
		fake := newFake(jsonReply(200, testOrder()))
		client := fake.clientWith(t, pagath.Config{TokenStore: store})
		getOrder(t, client)
		fake.oauth = []reply{failNetwork()}
		if err := client.Auth.RevokeToken(context.Background()); err == nil {
			t.Fatal("RevokeToken succeeded")
		}
		if !slices.Equal(store.deletes, []string{"token-1"}) {
			t.Fatalf("deletes %v", store.deletes)
		}
	})
}

func TestRevokeDeletesFromTheStoreEvenWhenTheContextExpiresDuringRevocation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &fakeStore{}
		fake := newFake(jsonReply(200, testOrder()))
		client := fake.clientWith(t, pagath.Config{TokenStore: contextAware{store}})
		getOrder(t, client)
		fake.oauth = []reply{hang()}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := client.Auth.RevokeToken(ctx); err == nil {
			t.Fatal("RevokeToken succeeded")
		}
		if !slices.Equal(store.deletes, []string{"token-1"}) {
			t.Fatalf("deletes %v", store.deletes)
		}
	})
}

func TestInvalidTokenStoreConfigurations(t *testing.T) {
	store := &fakeStore{}
	for name, config := range map[string]pagath.Config{
		"with provider":       {Environment: pagath.Sandbox, TokenStore: store, TokenProvider: fixedToken("t")},
		"without client id":   {Environment: pagath.Sandbox, TokenStore: store, ClientSecret: "s"},
		"without credentials": {Environment: pagath.Sandbox, TokenStore: store},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := pagath.NewClient(config)
			pagathError(t, err, pagath.CodeInvalidArgument)
		})
	}
	_, err := pagath.NewClient(pagath.Config{Environment: pagath.Sandbox, ClientID: "i", ClientSecret: "s", TokenStore: store, TokenRenewalMargin: time.Minute})
	if err != nil {
		t.Fatalf("store with margin: %v", err)
	}
}
