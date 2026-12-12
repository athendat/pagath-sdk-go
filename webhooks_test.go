package pagath_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/athendat/pagath-sdk-go"
	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
)

const webhookSecret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"
const otherSecret = "whsec_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func paymentBody(mutate func(map[string]any)) []byte {
	body := map[string]any{
		"schemaVersion": "v1", "eventId": "evt-1", "eventType": "payment.succeeded", "timestamp": "2026-11-16T12:00:00Z",
		"data": map[string]any{
			"orderId": "o-1", "reference": "R1", "webhookTarget": "shop", "gateway": "g", "amount": json.Number("1250.50"),
			"currency": "CUP", "paymentStatus": "paid",
		},
	}
	if mutate != nil {
		mutate(body)
	}
	data, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return data
}

// signed returns the headers Pagath would send for body, signed now with the given secrets.
func signed(t *testing.T, id string, body []byte, secrets ...string) http.Header {
	t.Helper()
	now := time.Now()
	var signatures []string
	for _, secret := range secrets {
		webhook, err := standardwebhooks.NewWebhook(secret)
		if err != nil {
			t.Fatal(err)
		}
		signature, err := webhook.Sign(id, now, body)
		if err != nil {
			t.Fatal(err)
		}
		signatures = append(signatures, signature)
	}
	header := http.Header{}
	header.Set("webhook-id", id)
	header.Set("webhook-timestamp", strconv.FormatInt(now.Unix(), 10))
	header.Set("webhook-signature", strings.Join(signatures, " "))
	return header
}

func newVerifier(t *testing.T) *pagath.WebhookVerifier {
	t.Helper()
	verifier, err := pagath.NewWebhookVerifier(webhookSecret)
	if err != nil {
		t.Fatalf("NewWebhookVerifier: %v", err)
	}
	return verifier
}

func TestWebhookVerifierReadsAPaymentEvent(t *testing.T) {
	body := paymentBody(nil)
	event, err := newVerifier(t).Verify(body, signed(t, "evt-1", body, webhookSecret))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	payment, ok := event.(*pagath.PaymentEvent)
	if !ok {
		t.Fatalf("got %T", event)
	}
	if payment.SchemaVersion != "v1" || payment.EventID != "evt-1" || payment.EventType != "payment.succeeded" ||
		!payment.Timestamp.Equal(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("envelope %+v", payment.WebhookEnvelope)
	}
	data := payment.Data
	if data.OrderID != "o-1" || data.Reference != "R1" || data.WebhookTarget != "shop" || data.Gateway != "g" ||
		data.Amount.String() != "1250.50" || data.Currency != "CUP" || data.PaymentStatus != pagath.PaymentStatusPaid {
		t.Fatalf("data %+v", data)
	}
	if got := event.Envelope(); got.EventID != "evt-1" {
		t.Fatalf("envelope %+v", got)
	}
}

func TestWebhookVerifierReadsARefundEvent(t *testing.T) {
	body := paymentBody(func(b map[string]any) {
		b["eventType"] = "refund.failed"
		data := b["data"].(map[string]any)
		data["refundId"], data["refundStatus"], data["isPartial"] = "rf-1", "failed", true
	})
	event, err := newVerifier(t).Verify(body, signed(t, "evt-1", body, webhookSecret))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	refund, ok := event.(*pagath.RefundEvent)
	if !ok {
		t.Fatalf("got %T", event)
	}
	if refund.EventType != "refund.failed" || refund.Data.RefundID != "rf-1" || refund.Data.RefundStatus != pagath.RefundStatusFailed ||
		!refund.Data.IsPartial || refund.Data.OrderID != "o-1" || refund.Data.PaymentStatus != pagath.PaymentStatusPaid {
		t.Fatalf("got %+v", refund)
	}
}

func TestWebhookVerifierKeepsTheDataOfAnUnknownType(t *testing.T) {
	body := paymentBody(func(b map[string]any) {
		b["eventType"] = "payment.future"
		b["data"] = map[string]any{"anything": []int{1, 2}}
	})
	event, err := newVerifier(t).Verify(body, signed(t, "evt-1", body, webhookSecret))
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	unknown, ok := event.(*pagath.UnknownEvent)
	if !ok || unknown.EventType != "payment.future" || string(unknown.Data) != `{"anything":[1,2]}` {
		t.Fatalf("got %#v", event)
	}
}

func TestWebhookVerifierAcceptsAnyOfSeveralSignatures(t *testing.T) {
	body := paymentBody(nil)
	for _, secrets := range [][]string{{otherSecret, webhookSecret}, {webhookSecret, otherSecret}} {
		if _, err := newVerifier(t).Verify(body, signed(t, "evt-1", body, secrets...)); err != nil {
			t.Fatalf("Verify with %v: %v", secrets, err)
		}
	}
}

func TestWebhookVerifierFindsHeadersByAnyCase(t *testing.T) {
	body := paymentBody(nil)
	canonical := signed(t, "evt-1", body, webhookSecret)
	lower := http.Header{}
	for name, values := range canonical {
		lower[strings.ToLower(name)] = values
	}
	if _, err := newVerifier(t).Verify(body, lower); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func assertErrorCode(t *testing.T, err error, code pagath.ErrorCode) {
	t.Helper()
	var failure *pagath.Error
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("got %v, want code %s", err, code)
	}
}

func TestWebhookVerifierRejectsWhatCannotBeVerified(t *testing.T) {
	body := paymentBody(nil)
	good := func() http.Header { return signed(t, "evt-1", body, webhookSecret) }
	cases := map[string]func() ([]byte, http.Header){
		"wrong secret":  func() ([]byte, http.Header) { return body, signed(t, "evt-1", body, otherSecret) },
		"altered body":  func() ([]byte, http.Header) { return append([]byte(" "), body...), good() },
		"no headers":    func() ([]byte, http.Header) { return body, http.Header{} },
		"nil headers":   func() ([]byte, http.Header) { return body, nil },
		"empty body":    func() ([]byte, http.Header) { return nil, signed(t, "evt-1", nil, webhookSecret) },
		"not an object": func() ([]byte, http.Header) { b := []byte(`[1]`); return b, signed(t, "evt-1", b, webhookSecret) },
		"null":          func() ([]byte, http.Header) { b := []byte(`null`); return b, signed(t, "evt-1", b, webhookSecret) },
		"event id of another delivery": func() ([]byte, http.Header) {
			return body, signed(t, "evt-2", body, webhookSecret)
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			b, header := build()
			event, err := newVerifier(t).Verify(b, header)
			if event != nil {
				t.Fatalf("got an event: %#v", event)
			}
			assertErrorCode(t, err, pagath.CodeWebhookVerification)
			if !errors.Is(err, pagath.ErrWebhookVerification) {
				t.Fatalf("%v does not match the sentinel", err)
			}
		})
	}
}

func TestWebhookVerifierRejectsAMalformedSignedBody(t *testing.T) {
	cases := map[string]func(map[string]any){
		"event id missing":       func(b map[string]any) { delete(b, "eventId") },
		"event id not text":      func(b map[string]any) { b["eventId"] = 1 },
		"event type missing":     func(b map[string]any) { delete(b, "eventType") },
		"timestamp missing":      func(b map[string]any) { delete(b, "timestamp") },
		"impossible date":        func(b map[string]any) { b["timestamp"] = "2026-02-30T12:00:00Z" },
		"date without offset":    func(b map[string]any) { b["timestamp"] = "2026-11-16T12:00:00" },
		"data missing":           func(b map[string]any) { delete(b, "data") },
		"data not an object":     func(b map[string]any) { b["data"] = "x" },
		"order id missing":       func(b map[string]any) { delete(b["data"].(map[string]any), "orderId") },
		"reference empty":        func(b map[string]any) { b["data"].(map[string]any)["reference"] = "" },
		"amount missing":         func(b map[string]any) { delete(b["data"].(map[string]any), "amount") },
		"amount negative":        func(b map[string]any) { b["data"].(map[string]any)["amount"] = -1 },
		"amount text":            func(b map[string]any) { b["data"].(map[string]any)["amount"] = "10" },
		"payment status missing": func(b map[string]any) { delete(b["data"].(map[string]any), "paymentStatus") },
		"refund without flag": func(b map[string]any) {
			b["eventType"] = "refund.succeeded"
			data := b["data"].(map[string]any)
			data["refundId"], data["refundStatus"] = "rf-1", "succeeded"
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			body := paymentBody(mutate)
			_, err := newVerifier(t).Verify(body, signed(t, "evt-1", body, webhookSecret))
			assertErrorCode(t, err, pagath.CodeWebhookVerification)
		})
	}
}

func TestWebhookVerifierRejectsAnUnsupportedSchemaVersion(t *testing.T) {
	cases := map[string]func(map[string]any){
		"v2":      func(b map[string]any) { b["schemaVersion"] = "v2" },
		"absent":  func(b map[string]any) { delete(b, "schemaVersion") },
		"number":  func(b map[string]any) { b["schemaVersion"] = 1 },
		"null":    func(b map[string]any) { b["schemaVersion"] = nil },
		"unknown": func(b map[string]any) { b["schemaVersion"] = "V1" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			body := paymentBody(mutate)
			_, err := newVerifier(t).Verify(body, signed(t, "evt-1", body, webhookSecret))
			assertErrorCode(t, err, pagath.CodeUnsupportedSchemaVersion)
			if !errors.Is(err, pagath.ErrUnsupportedSchemaVersion) {
				t.Fatalf("%v does not match the sentinel", err)
			}
		})
	}
}

func TestWebhookVerifierChecksTheSignatureBeforeTheSchemaVersion(t *testing.T) {
	body := paymentBody(func(b map[string]any) { b["schemaVersion"] = "v2" })
	_, err := newVerifier(t).Verify(body, signed(t, "evt-1", body, otherSecret))
	assertErrorCode(t, err, pagath.CodeWebhookVerification)
}

func TestWebhookVerifierToleratesFiveMinutesOfClockSkew(t *testing.T) {
	body := paymentBody(nil)
	webhook, err := standardwebhooks.NewWebhook(webhookSecret)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		age time.Duration
		ok  bool
	}{{299 * time.Second, true}, {-299 * time.Second, true}, {301 * time.Second, false}, {-301 * time.Second, false}} {
		synctest.Test(t, func(t *testing.T) {
			sentAt := time.Now().Add(-test.age)
			signature, _ := webhook.Sign("evt-1", sentAt, body)
			header := http.Header{}
			header.Set("webhook-id", "evt-1")
			header.Set("webhook-timestamp", strconv.FormatInt(sentAt.Unix(), 10))
			header.Set("webhook-signature", signature)
			_, err := newVerifier(t).Verify(body, header)
			if (err == nil) != test.ok {
				t.Fatalf("age %v: %v", test.age, err)
			}
			if err != nil {
				assertErrorCode(t, err, pagath.CodeWebhookVerification)
			}
		})
	}
}

func TestNewWebhookVerifierRejectsAnInvalidSecret(t *testing.T) {
	for name, secret := range map[string]string{
		"empty": "", "no prefix": "MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", "prefix only": "whsec_", "not base64": "whsec_%%%",
	} {
		t.Run(name, func(t *testing.T) {
			verifier, err := pagath.NewWebhookVerifier(secret)
			if verifier != nil {
				t.Fatal("got a verifier")
			}
			assertErrorCode(t, err, pagath.CodeInvalidArgument)
		})
	}
}

func TestWebhookVerifierIsSafeAcrossGoroutines(t *testing.T) {
	verifier := newVerifier(t)
	body := paymentBody(nil)
	header := signed(t, "evt-1", body, webhookSecret)
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			if _, err := verifier.Verify(body, header); err != nil {
				t.Errorf("Verify: %v", err)
			}
		})
	}
	group.Wait()
}

func TestWebhookEventSwitch(t *testing.T) {
	// The sealed interface supports an exhaustive type switch.
	for _, event := range []pagath.WebhookEvent{&pagath.PaymentEvent{}, &pagath.RefundEvent{}, &pagath.UnknownEvent{}} {
		switch event.(type) {
		case *pagath.PaymentEvent, *pagath.RefundEvent, *pagath.UnknownEvent:
		default:
			t.Fatalf("unexpected %T", event)
		}
	}
}

func TestUnknownEventKeepsTheExactBodyReceived(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		verifier, err := pagath.NewWebhookVerifier(webhookSecret)
		if err != nil {
			t.Fatal(err)
		}
		body := []byte(`{ "schemaVersion":"v1", "eventId":"evt-9","eventType":"dispute.opened","timestamp":"2026-11-16T12:00:00Z", "data":{"a" : 1} }`)
		event, err := verifier.Verify(body, signed(t, "evt-9", body, webhookSecret))
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		unknown, ok := event.(*pagath.UnknownEvent)
		if !ok {
			t.Fatalf("got %T", event)
		}
		want := bytes.Clone(body)
		body[0] = 0
		if !bytes.Equal(unknown.RawBody, want) {
			t.Fatalf("RawBody %q, want %q", unknown.RawBody, want)
		}
	})
}
