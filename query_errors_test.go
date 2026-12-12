package pagath_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/athendat/pagath-sdk-go"
)

func TestQueryErrorsFollowTheContractVocabulary(t *testing.T) {
	cases := []struct {
		name     string
		reply    reply
		code     pagath.ErrorCode
		sentinel error
		status   int
		problem  string
	}{
		{"404", problemReply(404, "resource_not_found"), pagath.CodeNotFound, pagath.ErrNotFound, 404, "resource_not_found"},
		{"403", problemReply(403, "forbidden"), pagath.CodeForbidden, pagath.ErrForbidden, 403, "forbidden"},
		{"500", problemReply(500, "internal_error"), pagath.CodeAPIError, pagath.ErrAPIError, 500, "internal_error"},
		{"unsupported version", respond(200, map[string]string{"API-Version": "v2", "Content-Type": "application/json"}, `{}`),
			pagath.CodeUnsupportedAPIVersion, pagath.ErrUnsupportedAPIVersion, 200, ""},
		{"malformed problem keeps the status", respond(404, map[string]string{"Content-Type": "application/problem+json"}, `{`),
			pagath.CodeNotFound, pagath.ErrNotFound, 404, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newFake(tc.reply).client(t).Orders.Get(context.Background(), "o-1")
			failure := pagathError(t, err, tc.code)
			if !errors.Is(err, tc.sentinel) {
				t.Fatalf("errors.Is(%v, sentinel) is false", err)
			}
			if failure.Status != tc.status || failure.Operation != "" || failure.Recovery != nil {
				t.Fatalf("got status %d operation %q recovery %v", failure.Status, failure.Operation, failure.Recovery)
			}
			if tc.problem != "" && (failure.Problem == nil || failure.Problem.Code != tc.problem || failure.Problem.Detail == "") {
				t.Fatalf("got problem %+v", failure.Problem)
			}
		})
	}
}

func TestSentinelsMatchOnlyTheirOwnCode(t *testing.T) {
	_, err := newFake(problemReply(404, "resource_not_found")).client(t).Orders.Get(context.Background(), "o-1")
	if errors.Is(err, pagath.ErrForbidden) || errors.Is(err, pagath.ErrTransport) {
		t.Fatalf("%v matches another sentinel", err)
	}
	other := &pagath.Error{Code: pagath.CodeNotFound}
	if errors.Is(err, other) {
		t.Fatal("an error that is not a sentinel matched")
	}
}

func TestQueryProblemKeepsFieldErrorsAndResource(t *testing.T) {
	body := `{"code":"validation_error","detail":"Invalid","errors":[{"code":"required","pointer":"/amount","detail":"Required"}],"resource":{"id":"o-1"}}`
	reply := respond(422, map[string]string{"Content-Type": "application/problem+json; charset=utf-8", "API-Version": "v1"}, body)
	_, err := newFake(reply).client(t).Orders.Get(context.Background(), "o-1")
	failure := pagathError(t, err, pagath.CodeValidation)
	if len(failure.Problem.Errors) != 1 || failure.Problem.Errors[0] != (pagath.FieldError{Code: "required", Pointer: "/amount", Detail: "Required"}) {
		t.Fatalf("errors %+v", failure.Problem.Errors)
	}
	if string(failure.Problem.Resource) != `{"id":"o-1"}` {
		t.Fatalf("resource %s", failure.Problem.Resource)
	}
}

func TestQueryNetworkFailureIsTransportAfterOneRequest(t *testing.T) {
	fake := newFake(failNetwork())
	_, err := fake.client(t).Orders.Get(context.Background(), "o-1")
	pagathError(t, err, pagath.CodeTransport)
	if !errors.Is(err, errNetwork) {
		t.Fatalf("%v does not keep the network failure", err)
	}
	if len(fake.sent()) != 1 {
		t.Fatalf("sent %d requests", len(fake.sent()))
	}
}

func TestQueryClientTimeoutIsTransport(t *testing.T) {
	fake := newFake(hang())
	client := fake.clientWith(t, pagath.Config{HTTPClient: &http.Client{Timeout: 20 * time.Millisecond}})
	_, err := client.Orders.Get(context.Background(), "o-1")
	pagathError(t, err, pagath.CodeTransport)
	if errors.Is(err, context.Canceled) || errors.Is(err, pagath.ErrCancelled) {
		t.Fatalf("a client timeout is not the caller's cancellation: %v", err)
	}
}

func TestCallerCancellationIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := newFake(cancelCaller(cancel))
	_, err := fake.client(t).Orders.Get(ctx, "o-1")
	pagathError(t, err, pagath.CodeCancelled)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, pagath.ErrCancelled) {
		t.Fatalf("%v does not match context.Canceled", err)
	}
}

func TestCallerDeadlineIsCancelled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := newFake(hang()).client(t).Orders.Get(ctx, "o-1")
	pagathError(t, err, pagath.CodeCancelled)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%v does not match context.DeadlineExceeded", err)
	}
}

func TestAlreadyCancelledContextSendsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fake := newFake()
	_, err := fake.client(t).Orders.Get(ctx, "o-1")
	pagathError(t, err, pagath.CodeCancelled)
	if len(fake.sent())+len(fake.sentTokens()) != 0 {
		t.Fatal("a cancelled call sent requests")
	}
}

func TestCancellationWhileObtainingTheTokenIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := newFake()
	fake.oauth = []reply{cancelCaller(cancel)}
	_, err := fake.client(t).Orders.Get(ctx, "o-1")
	pagathError(t, err, pagath.CodeCancelled)
	if !errors.Is(err, context.Canceled) || len(fake.sent()) != 0 {
		t.Fatalf("got %v after %d requests", err, len(fake.sent()))
	}
}
