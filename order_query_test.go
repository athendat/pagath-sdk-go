package pagath_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/athendat/pagath-sdk-go"
)

func TestGetReturnsTheOrderWithTheTokenItObtained(t *testing.T) {
	fake := newFake(jsonReply(200, testOrder()))
	order, err := fake.client(t).Orders.Get(context.Background(), "o-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}

	want := pagath.Order{
		ID: "o-1", Reference: "R1", WebhookURL: "https://app.test/hooks", Gateway: "future-gateway",
		Amount: pagath.MustParseAmount("12.5"), Currency: "CUP",
		CreationStatus: pagath.CreationStatusCreated, PaymentStatus: pagath.PaymentStatusPending,
		Link: "https://pay.example/order", QRCode: "payment-qr",
		CreatedAt: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC),
	}
	if !order.Amount.Equal(want.Amount) || !order.CreatedAt.Equal(want.CreatedAt) {
		t.Fatalf("got amount %v created %v", order.Amount, order.CreatedAt)
	}
	order.Amount, order.CreatedAt = want.Amount, want.CreatedAt
	if *order != want {
		t.Fatalf("got %+v, want %+v", *order, want)
	}

	sent := fake.sent()
	if len(sent) != 1 || sent[0].Method != "GET" || sent[0].Path != "/v1/payments/order/o-1" {
		t.Fatalf("sent %+v", sent)
	}
	if got := sent[0].Header.Get("Authorization"); got != "Bearer token-1" {
		t.Fatalf("Authorization %q", got)
	}
	tokens := fake.sentTokens()
	if len(tokens) != 1 || tokens[0].Method != "POST" || tokens[0].Path != "/oauth/token" {
		t.Fatalf("token requests %+v", tokens)
	}
	user, password, ok := (&http.Request{Header: tokens[0].Header}).BasicAuth()
	if !ok || user != testClientID || password != testClientSecret {
		t.Fatalf("Basic credentials %q %q", user, password)
	}
	if got := tokens[0].Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
		t.Fatalf("Content-Type %q", got)
	}
	if form, _ := url.ParseQuery(tokens[0].Body); form.Encode() != "grant_type=client_credentials" {
		t.Fatalf("form %q", tokens[0].Body)
	}
}
