package pagath_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/athendat/pagath-sdk-go"
)

func TestCompleteAndCancelPostToTheOrderActionWithoutBody(t *testing.T) {
	cases := map[string]struct {
		path string
		call func(client *pagath.Client, id string) (*pagath.Result[pagath.Order], error)
	}{
		"complete": {"/v1/payments/order/o-1/complete", func(c *pagath.Client, id string) (*pagath.Result[pagath.Order], error) {
			return c.Orders.Complete(context.Background(), id)
		}},
		"cancel": {"/v1/payments/order/o-1/cancel", func(c *pagath.Client, id string) (*pagath.Result[pagath.Order], error) {
			return c.Orders.Cancel(context.Background(), id)
		}},
	}
	for name, tc := range cases {
		fake := newFake(jsonReply(200, testOrder()))
		result, err := tc.call(fake.client(t), "o-1")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if result.Outcome != pagath.Existing || result.Resource.ID != "o-1" || result.Location != "" {
			t.Fatalf("%s: got %+v", name, result)
		}
		sent := fake.sent()
		if len(sent) != 1 || sent[0].Method != "POST" || sent[0].Path != tc.path {
			t.Fatalf("%s: sent %+v", name, sent)
		}
		if sent[0].Body != "" || sent[0].Header.Get("Content-Type") != "" || sent[0].Header.Get("Idempotency-Key") != "" {
			t.Fatalf("%s: sent body %q with headers %v", name, sent[0].Body, sent[0].Header)
		}
	}
}

func TestCompleteAndCancelEscapeTheOrderID(t *testing.T) {
	fake := newFake(jsonReply(200, testOrder()), jsonReply(200, testOrder()))
	client := fake.client(t)
	if _, err := client.Orders.Complete(context.Background(), "a/b c"); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if _, err := client.Orders.Cancel(context.Background(), "a/b c"); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	sent := fake.sent()
	if sent[0].Path != "/v1/payments/order/a%2Fb%20c/complete" || sent[1].Path != "/v1/payments/order/a%2Fb%20c/cancel" {
		t.Fatalf("paths %q and %q", sent[0].Path, sent[1].Path)
	}
}

func TestCompleteAndCancelWithAnUnknownOutcomeNameTheOperationAndTheOrder(t *testing.T) {
	cases := map[string]struct {
		operation pagath.Operation
		call      func(client *pagath.Client) (*pagath.Result[pagath.Order], error)
	}{
		"complete": {pagath.OperationCompleteOrder, func(c *pagath.Client) (*pagath.Result[pagath.Order], error) {
			return c.Orders.Complete(context.Background(), "o-1")
		}},
		"cancel": {pagath.OperationCancelOrder, func(c *pagath.Client) (*pagath.Result[pagath.Order], error) {
			return c.Orders.Cancel(context.Background(), "o-1")
		}},
	}
	for name, tc := range cases {
		fake := newFake(respond(http.StatusGatewayTimeout, nil, ""))
		_, err := tc.call(fake.client(t))
		failure := pagathError(t, err, pagath.CodeOutcomeUnknown)
		if failure.Operation != tc.operation || failure.Recovery == nil || failure.Recovery.ResourceID != "o-1" {
			t.Fatalf("%s: got operation %q and recovery %+v", name, failure.Operation, failure.Recovery)
		}
		if failure.Status != http.StatusGatewayTimeout || failure.Unwrap() != nil {
			t.Fatalf("%s: status %d and cause %v, want 504 without cause", name, failure.Status, failure.Unwrap())
		}
		if failure.Recovery.Reference != "" || failure.Recovery.IdempotencyKey != "" {
			t.Fatalf("%s: recovery %+v names more than the id", name, failure.Recovery)
		}
	}
}
