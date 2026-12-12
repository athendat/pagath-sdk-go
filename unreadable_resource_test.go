package pagath_test

import (
	"context"
	"testing"
	"time"

	"github.com/athendat/pagath-sdk-go"
)

func orderWith(change func(map[string]any)) reply {
	order := testOrder()
	change(order)
	return jsonReply(200, order)
}

func TestUnreadableOrderIsUnreadableResourceWithoutOperation(t *testing.T) {
	cases := map[string]reply{
		"not json":          respond(200, map[string]string{"Content-Type": "application/json", "API-Version": "v1"}, "{"),
		"array":             jsonReply(200, []any{}),
		"null":              jsonReply(200, nil),
		"missing id":        orderWith(func(o map[string]any) { delete(o, "id") }),
		"empty id":          orderWith(func(o map[string]any) { o["id"] = "" }),
		"numeric id":        orderWith(func(o map[string]any) { o["id"] = 7 }),
		"missing reference": orderWith(func(o map[string]any) { delete(o, "reference") }),
		"missing createdAt": orderWith(func(o map[string]any) { delete(o, "createdAt") }),
		"malformed date":    orderWith(func(o map[string]any) { o["createdAt"] = "yesterday" }),
		"date without time": orderWith(func(o map[string]any) { o["createdAt"] = "2026-11-01" }),
		"date without zone": orderWith(func(o map[string]any) { o["createdAt"] = "2026-11-01T12:00:00" }),
		"impossible date":   orderWith(func(o map[string]any) { o["createdAt"] = "2026-02-30T12:00:00Z" }),
		"bad expiresAt":     orderWith(func(o map[string]any) { o["expiresAt"] = "2026-13-01T12:00:00Z" }),
		"exponent amount":   orderWith(func(o map[string]any) { o["amount"] = 1e300 }),
		"negative amount":   orderWith(func(o map[string]any) { o["amount"] = -1 }),
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newFake(reply)
			_, err := fake.client(t).Orders.Get(context.Background(), "o-1")
			failure := pagathError(t, err, pagath.CodeUnreadableResource)
			if failure.Operation != "" || failure.Unwrap() == nil || len(fake.sent()) != 1 {
				t.Fatalf("got operation %q cause %v after %d requests", failure.Operation, failure.Unwrap(), len(fake.sent()))
			}
		})
	}
}

func TestOrderReadingToleratesAbsentAndUnknownFields(t *testing.T) {
	body := map[string]any{
		"id": "o-1", "reference": "R1", "createdAt": "2026-11-01T12:00:00.123+02:00",
		"paymentStatus": "on_hold", "creationStatus": nil, "futureField": map[string]any{"added": "later"},
		"expiresAt": "2026-11-02T12:00:00Z",
	}
	order, err := newFake(jsonReply(200, body)).client(t).Orders.Get(context.Background(), "o-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if order.PaymentStatus != "on_hold" || order.CreationStatus != "" || order.Gateway != "" || order.Amount.String() != "" {
		t.Fatalf("got %+v", order)
	}
	if !order.CreatedAt.Equal(time.Date(2026, 11, 1, 10, 0, 0, 123_000_000, time.UTC)) || !order.ExpiresAt.Equal(time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("dates %v %v", order.CreatedAt, order.ExpiresAt)
	}
}

func TestGetByReferenceEscapesTheOrderNumber(t *testing.T) {
	fake := newFake(jsonReply(200, testOrder()), jsonReply(200, testOrder()))
	client := fake.client(t)
	if _, err := client.Orders.GetByReference(context.Background(), "A/B ñ?#%"); err != nil {
		t.Fatalf("GetByReference: %v", err)
	}
	if _, err := client.Orders.Get(context.Background(), "a.b-c_d~e"); err != nil {
		t.Fatalf("Get: %v", err)
	}
	sent := fake.sent()
	if sent[0].Path != "/v1/payments/order/by-reference/A%2FB%20%C3%B1%3F%23%25" || sent[1].Path != "/v1/payments/order/a.b-c_d~e" {
		t.Fatalf("paths %q %q", sent[0].Path, sent[1].Path)
	}
}
