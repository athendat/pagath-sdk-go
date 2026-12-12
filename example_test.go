package pagath_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"

	"github.com/athendat/pagath-sdk-go"
)

// The examples run against a fake http.RoundTripper that answers with canned JSON, so
// they need neither credentials nor network. In your code, leave HTTPClient unset.

const (
	orderJSON = `{"id":"ord_1","reference":"ORD-184","gateway":"transfermovil","amount":1.50,"currency":"CUP",
		"creationStatus":"created","paymentStatus":"pending","link":"https://pay.example/ord_1",
		"createdAt":"2026-12-01T10:00:00Z"}`
	refundJSON = `{"id":"ref_1","reference":"ORD-184","gateway":"transfermovil","amount":0.50,"currency":"CUP",
		"refundType":"partial","creationStatus":"created","refundStatus":"pending","createdAt":"2026-12-01T11:00:00Z"}`
	gatewaysJSON = `{"gateways":[{"gateway":"transfermovil","displayName":"Transfermóvil","currency":"CUP",
		"capabilities":{"refunds":true,"refundNotices":true,"requiresCompletion":false,"payerReturns":"none"},
		"gatewayData":[{"name":"phone","type":"phone","required":true}]}]}`
	notFoundJSON = `{"type":"https://athendat.site/problems/not_found","title":"Not found","status":404,"code":"order_not_found"}`
)

// fakeAPI answers "METHOD /path" with a status and a JSON body; any other request fails
// as the network does.
type fakeAPI map[string][2]string

func (f fakeAPI) RoundTrip(request *http.Request) (*http.Response, error) {
	reply, found := f[request.Method+" "+request.URL.Path]
	if !found {
		return nil, errors.New("dial tcp: connection refused")
	}
	status, _ := strconv.Atoi(reply[0])
	contentType := "application/json"
	if status >= 400 {
		contentType = "application/problem+json"
	}
	return &http.Response{
		StatusCode: status, Header: http.Header{"Content-Type": {contentType}, "Api-Version": {"v1"}},
		Body: io.NopCloser(strings.NewReader(reply[1])), Request: request,
	}, nil
}

var cannedAPI = fakeAPI{
	"POST /oauth/token":                           {"200", `{"access_token":"token-1","token_type":"Bearer","expires_in":900}`},
	"POST /oauth/revoke":                          {"200", `{}`},
	"GET /v1/payments/gateways":                   {"200", gatewaysJSON},
	"POST /v1/payments/order":                     {"201", orderJSON},
	"GET /v1/payments/order/ord_1":                {"200", orderJSON},
	"GET /v1/payments/order/by-reference/ORD-184": {"200", orderJSON},
	"GET /v1/payments/order/missing":              {"404", notFoundJSON},
	"POST /v1/payments/order/ord_1/complete":      {"200", orderJSON},
	"POST /v1/payments/order/ord_1/cancel":        {"200", strings.Replace(orderJSON, `"pending"`, `"canceled"`, 1)},
	"POST /v1/payments/refund":                    {"201", refundJSON},
	"GET /v1/payments/refund/ref_1":               {"200", refundJSON},
}

// exampleClient is a sandbox client wired to the fake transport.
func exampleClient() *pagath.Client {
	client, err := pagath.NewClient(pagath.Config{
		Environment:  pagath.Sandbox,
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		HTTPClient:   &http.Client{Transport: cannedAPI},
	})
	if err != nil {
		panic(err)
	}
	return client
}

func ExampleNewClient() {
	// Create one client per process; it is safe for concurrent use.
	client, err := pagath.NewClient(pagath.Config{
		Environment:  pagath.Sandbox,
		ClientID:     "client-id",     // For example os.Getenv("PAGATH_CLIENT_ID").
		ClientSecret: "client-secret", // For example os.Getenv("PAGATH_CLIENT_SECRET").
		Scopes:       []string{"payments:read", "payments:write"},
	})
	fmt.Println(client != nil, err)

	// An invalid configuration is an *pagath.Error with code invalid_argument.
	_, err = pagath.NewClient(pagath.Config{Environment: pagath.Sandbox})
	fmt.Println(errors.Is(err, pagath.ErrInvalidArgument))
	// Output:
	// true <nil>
	// true
}

// staticToken is a TokenProvider that always returns the same token.
type staticToken string

func (t staticToken) Token(context.Context) (string, error)         { return string(t), nil }
func (t staticToken) InvalidateToken(context.Context, string) error { return nil }

func ExampleTokenProvider() {
	// With a TokenProvider the SDK needs neither ClientID nor ClientSecret and never
	// renews the token: the provider does.
	client, err := pagath.NewClient(pagath.Config{
		Environment:   pagath.Sandbox,
		TokenProvider: staticToken("token-from-my-vault"),
		HTTPClient:    &http.Client{Transport: cannedAPI},
	})
	if err != nil {
		panic(err)
	}
	order, err := client.Orders.Get(context.Background(), "ord_1")
	fmt.Println(order.ID, err)
	// Output: ord_1 <nil>
}

func ExampleGatewaysService_List() {
	gateways, err := exampleClient().Gateways.List(context.Background())
	if err != nil {
		panic(err)
	}
	for _, gateway := range gateways {
		fmt.Println(gateway.Gateway, gateway.Currency, gateway.Capabilities.Refunds, gateway.GatewayData)
	}
	// Output: transfermovil CUP true [{phone phone true}]
}

func ExampleOrdersService_Create() {
	result, err := exampleClient().Orders.Create(context.Background(), pagath.CreateOrderRequest{
		Gateway:     "transfermovil",
		Reference:   "ORD-184", // Save it before sending.
		Amount:      pagath.MustParseAmount("1.50"),
		GatewayData: map[string]string{"phone": "53123456"},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(result.Outcome, result.Resource.ID, result.Resource.PaymentStatus, result.Resource.Link)
	// Output: created ord_1 pending https://pay.example/ord_1
}

func ExampleOrdersService_Get() {
	order, err := exampleClient().Orders.Get(context.Background(), "ord_1")
	if err != nil {
		panic(err)
	}
	// Only PaymentStatusPaid confirms the charge.
	fmt.Println(order.Reference, order.Amount, order.PaymentStatus == pagath.PaymentStatusPaid)
	// Output: ORD-184 1.50 false
}

func ExampleOrdersService_GetByReference() {
	order, err := exampleClient().Orders.GetByReference(context.Background(), "ORD-184")
	if err != nil {
		panic(err)
	}
	fmt.Println(order.ID, order.CreationStatus, order.PaymentStatus)
	// Output: ord_1 created pending
}

func ExampleOrdersService_Complete() {
	// Only for gateways whose capability RequiresCompletion is true.
	result, err := exampleClient().Orders.Complete(context.Background(), "ord_1")
	if err != nil {
		panic(err)
	}
	fmt.Println(result.Outcome, result.Resource.ID)
	// Output: existing ord_1
}

func ExampleOrdersService_Cancel() {
	result, err := exampleClient().Orders.Cancel(context.Background(), "ord_1")
	if err != nil {
		panic(err)
	}
	fmt.Println(result.Outcome, result.Resource.PaymentStatus)
	// Output: existing canceled
}

func ExampleRefundsService_Create() {
	// Bind the key to the refund in your system, save it before sending and reuse it on
	// every retry with the same content.
	idempotencyKey := "refund-ORD-184-1"
	result, err := exampleClient().Refunds.Create(context.Background(), pagath.CreateRefundRequest{
		Reference:   "ORD-184", // The order number of the paid order.
		Amount:      pagath.MustParseAmount("0.50"),
		Description: "Partial refund",
	}, idempotencyKey)
	if err != nil {
		panic(err)
	}
	fmt.Println(result.Outcome, result.Resource.ID, result.Resource.RefundType)
	// Output: created ref_1 partial
}

func ExampleRefundsService_Get() {
	refund, err := exampleClient().Refunds.Get(context.Background(), "ref_1")
	if err != nil {
		panic(err)
	}
	fmt.Println(refund.ID, refund.RefundStatus, refund.Amount)
	// Output: ref_1 pending 0.50
}

func ExampleNewIdempotencyKey() {
	// Use it only when you have no identifier of your own, and save it before sending.
	key := pagath.NewIdempotencyKey()
	fmt.Println(len(key))
	// Output: 36
}

func ExampleAuthService_RevokeToken() {
	client := exampleClient()
	ctx := context.Background()
	if _, err := client.Orders.Get(ctx, "ord_1"); err != nil { // Obtains a token.
		panic(err)
	}
	fmt.Println(client.Auth.RevokeToken(ctx)) // The next call obtains a new one.
	// Output: <nil>
}

func ExampleNewWebhookVerifier() {
	const secret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw" // The signing secret of your destination.
	verifier, err := pagath.NewWebhookVerifier(secret)
	if err != nil {
		panic(err)
	}

	// In a handler, read the raw body of the request and pass it with its headers:
	//   body, _ := io.ReadAll(r.Body); event, err := verifier.Verify(body, r.Header)
	// Here Pagath's signature is simulated.
	body := []byte(`{"schemaVersion":"v1","eventId":"evt-1","eventType":"payment.succeeded","timestamp":"2026-12-01T10:05:00Z",
		"data":{"orderId":"ord_1","reference":"ORD-184","webhookTarget":"shop","gateway":"transfermovil",
		"amount":1.50,"currency":"CUP","paymentStatus":"paid"}}`)

	event, err := verifier.Verify(body, signedHeader(secret, "evt-1", body))
	if err != nil {
		panic(err)
	}
	switch e := event.(type) {
	case *pagath.PaymentEvent:
		fmt.Println("payment", e.Data.Reference, e.Data.PaymentStatus)
	case *pagath.RefundEvent:
		fmt.Println("refund", e.Data.RefundID, e.Data.RefundStatus)
	case *pagath.UnknownEvent:
		fmt.Println("unknown type", e.Envelope().EventType) // Answer 2xx and keep e.Data.
	}
	// Output: payment ORD-184 paid
}

func ExampleWebhookVerifier_Verify() {
	verifier, _ := pagath.NewWebhookVerifier("whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw")
	body := []byte(`{"schemaVersion":"v1","eventId":"evt-2","eventType":"payment.succeeded"}`)

	// A body signed with another secret fails verification: answer a non-2xx status.
	_, err := verifier.Verify(body, signedHeader("whsec_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", "evt-2", body))
	fmt.Println(errors.Is(err, pagath.ErrWebhookVerification))
	// Output: true
}

// signedHeader signs body as Pagath does, with the Standard Webhooks library.
func signedHeader(secret, id string, body []byte) http.Header {
	now := time.Now()
	webhook, err := standardwebhooks.NewWebhook(secret)
	if err != nil {
		panic(err)
	}
	signature, err := webhook.Sign(id, now, body)
	if err != nil {
		panic(err)
	}
	return http.Header{
		"Webhook-Id":        {id},
		"Webhook-Timestamp": {strconv.FormatInt(now.Unix(), 10)},
		"Webhook-Signature": {signature},
	}
}

func ExampleParseAmount() {
	amount, err := pagath.ParseAmount("10.50")
	fmt.Println(amount, err)

	// Text that is not a plain non-negative decimal is rejected.
	_, err = pagath.ParseAmount("1e3")
	fmt.Println(errors.Is(err, pagath.ErrInvalidArgument))

	// 10.5 and 10.50 are the same amount.
	fmt.Println(amount.Equal(pagath.MustParseAmount("10.5")))
	// Output:
	// 10.50 <nil>
	// true
	// true
}

func ExampleAmountFromMinorUnits() {
	fmt.Println(pagath.AmountFromMinorUnits(1050, 2))
	fmt.Println(pagath.AmountFromMinorUnits(5, 2))
	// Output:
	// 10.50
	// 0.05
}

func ExampleError() {
	ctx := context.Background()

	// A sentinel tells the kind of error; errors.As reads its details.
	_, err := exampleClient().Orders.Get(ctx, "missing")
	if errors.Is(err, pagath.ErrNotFound) {
		var failure *pagath.Error
		errors.As(err, &failure)
		fmt.Println(failure.Status, failure.Problem.Title)
	}

	// When a POST fails with outcome_unknown Pagath may have executed it: query the
	// order by its reference before creating another. Here the network is down.
	down, _ := pagath.NewClient(pagath.Config{
		Environment:   pagath.Sandbox,
		TokenProvider: staticToken("token"),
		HTTPClient:    &http.Client{Transport: fakeAPI{}},
	})
	_, err = down.Orders.Create(ctx, pagath.CreateOrderRequest{
		Gateway: "transfermovil", Reference: "ORD-185", Amount: pagath.MustParseAmount("1"),
	})
	var failure *pagath.Error
	if errors.As(err, &failure) && failure.Code == pagath.CodeOutcomeUnknown {
		fmt.Println(failure.Operation, failure.Recovery.Reference)
	}
	// Output:
	// 404 Not found
	// create_order ORD-185
}
