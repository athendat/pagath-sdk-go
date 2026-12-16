package pagath_test

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/athendat/pagath-sdk-go"
)

func testRefund() map[string]any {
	return map[string]any{
		"id": "r-1", "reference": "RF1", "gateway": "future-gateway", "amount": 5.5, "currency": "CUP",
		"refundType": "partial", "creationStatus": "created", "refundStatus": "pending", "paymentStatus": "paid",
		"description": "Devolución parcial", "createdAt": "2026-11-01T12:00:00Z",
	}
}

func refundRequest() pagath.CreateRefundRequest {
	return pagath.CreateRefundRequest{Reference: "RF1", Amount: pagath.MustParseAmount("5.50"), Description: "Devolución parcial"}
}

func TestRefundsCreateSendsTheRequestWithTheIdempotencyKey(t *testing.T) {
	fake := newFake(jsonReply(201, testRefund()))
	result, err := fake.client(t).Refunds.Create(context.Background(), refundRequest(), "refund-key-1")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	refund := result.Resource
	if result.Outcome != pagath.Created || refund.ID != "r-1" || refund.RefundType != pagath.RefundTypePartial ||
		refund.RefundStatus != pagath.RefundStatusPending || refund.CreationStatus != pagath.CreationStatusCreated ||
		refund.PaymentStatus != pagath.PaymentStatusPaid || refund.Description != "Devolución parcial" ||
		!refund.Amount.Equal(pagath.MustParseAmount("5.5")) || !refund.CreatedAt.Equal(time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("got %+v", refund)
	}
	sent := fake.sent()
	if len(sent) != 1 || sent[0].Method != "POST" || sent[0].Path != "/v1/payments/refund" {
		t.Fatalf("sent %+v", sent)
	}
	if got, want := sent[0].Body, `{"reference":"RF1","amount":5.50,"description":"Devolución parcial"}`; got != want {
		t.Fatalf("body %s, want %s", got, want)
	}
	if got := sent[0].Header.Get("Idempotency-Key"); got != "refund-key-1" {
		t.Fatalf("Idempotency-Key %q", got)
	}
}

func TestRefundsCreateOmitsTheDescriptionWhenNotSet(t *testing.T) {
	fake := newFake(jsonReply(201, testRefund()))
	request := pagath.CreateRefundRequest{Reference: "RF1", Amount: pagath.MustParseAmount("1")}
	if _, err := fake.client(t).Refunds.Create(context.Background(), request, "k"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got, want := fake.sent()[0].Body, `{"reference":"RF1","amount":1}`; got != want {
		t.Fatalf("body %s, want %s", got, want)
	}
}

func TestRefundsCreateRejectsInvalidInputBeforeSending(t *testing.T) {
	cases := map[string]struct {
		request pagath.CreateRefundRequest
		key     string
	}{
		"empty key":      {refundRequest(), ""},
		"invalid key":    {refundRequest(), "not a valid key!"},
		"too long key":   {refundRequest(), strings.Repeat("a", 256)},
		"no reference":   {pagath.CreateRefundRequest{Amount: pagath.MustParseAmount("1")}, "k"},
		"no amount":      {pagath.CreateRefundRequest{Reference: "RF1"}, "k"},
		"non-ASCII key":  {refundRequest(), "clavé"},
		"newline in key": {refundRequest(), "k\n"},
	}
	for name, c := range cases {
		fake := newFake()
		_, err := fake.client(t).Refunds.Create(context.Background(), c.request, c.key)
		pagathError(t, err, pagath.CodeInvalidArgument)
		if len(fake.sent()) != 0 {
			t.Fatalf("%s: sent %+v", name, fake.sent())
		}
	}
}

func TestRefundsCreateAcceptsTheLongestKeyAndEveryAllowedCharacter(t *testing.T) {
	for _, key := range []string{strings.Repeat("a", 255), "A.b_c:d-1"} {
		if _, err := newFake(jsonReply(201, testRefund())).client(t).Refunds.Create(context.Background(), refundRequest(), key); err != nil {
			t.Fatalf("key %q: %v", key, err)
		}
	}
}

func TestRefundsCreateWithAnUnavailableServiceHasAnUnknownOutcome(t *testing.T) {
	fake := newFake(problemReply(503, "service_unavailable"))
	_, err := fake.client(t).Refunds.Create(context.Background(), refundRequest(), "refund-key-1")
	failure := pagathError(t, err, pagath.CodeOutcomeUnknown)
	if failure.Operation != pagath.OperationCreateRefund || failure.Recovery == nil ||
		failure.Recovery.IdempotencyKey != "refund-key-1" || failure.Recovery.Reference != "RF1" {
		t.Fatalf("got %+v recovery %+v", failure, failure.Recovery)
	}
	if failure.Status != 503 {
		t.Fatalf("status %d, want 503", failure.Status)
	}
	var cause *pagath.Error
	if !errors.As(failure.Unwrap(), &cause) || cause.Status != 503 {
		t.Fatalf("cause %v", failure.Unwrap())
	}
}

func TestRefundsCreateWithAGatewayTimeoutHasAnUnknownOutcomeWithoutCause(t *testing.T) {
	fake := newFake(respond(http.StatusGatewayTimeout, nil, ""))
	_, err := fake.client(t).Refunds.Create(context.Background(), refundRequest(), "refund-key-1")
	failure := pagathError(t, err, pagath.CodeOutcomeUnknown)
	if failure.Status != http.StatusGatewayTimeout || failure.Unwrap() != nil {
		t.Fatalf("status %d and cause %v, want 504 without cause", failure.Status, failure.Unwrap())
	}
}

func TestRefundsCreateWithAnUnsupportedGatewayIsOperationNotSupported(t *testing.T) {
	fake := newFake(problemReply(422, "operation_not_supported"))
	_, err := fake.client(t).Refunds.Create(context.Background(), refundRequest(), "k")
	pagathError(t, err, pagath.CodeOperationNotSupported)
}

func TestRefundsGetReturnsTheRefund(t *testing.T) {
	fake := newFake(jsonReply(200, testRefund()))
	refund, err := fake.client(t).Refunds.Get(context.Background(), "r 1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if refund.ID != "r-1" || refund.Reference != "RF1" || refund.Gateway != "future-gateway" || refund.Currency != "CUP" {
		t.Fatalf("got %+v", refund)
	}
	sent := fake.sent()
	if len(sent) != 1 || sent[0].Method != "GET" || sent[0].Path != "/v1/payments/refund/r%201" {
		t.Fatalf("sent %+v", sent)
	}
}

func TestRefundsKeepUnknownTextValuesAndTolerateNull(t *testing.T) {
	body := testRefund()
	body["refundType"], body["refundStatus"], body["paymentStatus"], body["description"] = "future", "future-status", nil, nil
	refund, err := newFake(jsonReply(200, body)).client(t).Refunds.Get(context.Background(), "r-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if refund.RefundType != "future" || refund.RefundStatus != "future-status" || refund.PaymentStatus != "" || refund.Description != "" {
		t.Fatalf("got %+v", refund)
	}
}

func TestRefundsGetWithoutIdentityIsUnreadable(t *testing.T) {
	body := testRefund()
	delete(body, "reference")
	_, err := newFake(jsonReply(200, body)).client(t).Refunds.Get(context.Background(), "r-1")
	pagathError(t, err, pagath.CodeUnreadableResource)
}

func TestNewIdempotencyKeyIsAValidRandomUUIDv4(t *testing.T) {
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	first, second := pagath.NewIdempotencyKey(), pagath.NewIdempotencyKey()
	if !uuid.MatchString(first) || !uuid.MatchString(second) || first == second {
		t.Fatalf("got %q and %q", first, second)
	}
	if _, err := newFake(jsonReply(201, testRefund())).client(t).Refunds.Create(context.Background(), refundRequest(), first); err != nil {
		t.Fatalf("a generated key must be accepted: %v", err)
	}
}
