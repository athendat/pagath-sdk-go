package pagath_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/athendat/pagath-sdk-go"
)

func createRequest() pagath.CreateOrderRequest {
	return pagath.CreateOrderRequest{
		Reference: "R1", Amount: pagath.MustParseAmount("10.50"), Gateway: "future-gateway",
		GatewayData: map[string]any{"phone": "5355555555"},
	}
}

func createdReply(status int, location string) reply {
	return func(request *http.Request) (*http.Response, error) {
		response, err := jsonReply(status, testOrder())(request)
		if err == nil && location != "" {
			response.Header.Set("Location", location)
		}
		return response, err
	}
}

func TestCreateSendsTheOrderWithoutInspectingGatewayData(t *testing.T) {
	fake := newFake(createdReply(201, "/v1/payments/order/o-1"))
	result, err := fake.client(t).Orders.Create(context.Background(), createRequest())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if result.Outcome != pagath.Created || result.Location != "/v1/payments/order/o-1" || result.Resource.ID != "o-1" {
		t.Fatalf("got %+v", result)
	}
	sent := fake.sent()
	if len(sent) != 1 || sent[0].Method != "POST" || sent[0].Path != "/v1/payments/order" {
		t.Fatalf("sent %+v", sent)
	}
	want := `{"gateway":"future-gateway","reference":"R1","amount":10.50,"gatewayData":{"phone":"5355555555"}}`
	if sent[0].Body != want {
		t.Fatalf("body %s, want %s", sent[0].Body, want)
	}
	if got := sent[0].Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type %q", got)
	}
	if got := sent[0].Header.Get("Idempotency-Key"); got != "" {
		t.Fatalf("Idempotency-Key %q", got)
	}
}

func TestCreateOmitsWhatIsNotSet(t *testing.T) {
	fake := newFake(createdReply(201, ""))
	request := pagath.CreateOrderRequest{Reference: "R1", Amount: pagath.MustParseAmount("1"), Gateway: "g"}
	if _, err := fake.client(t).Orders.Create(context.Background(), request); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got, want := fake.sent()[0].Body, `{"gateway":"g","reference":"R1","amount":1}`; got != want {
		t.Fatalf("body %s, want %s", got, want)
	}
}

func TestCreateReportsEachSuccessStatusAsItsOutcome(t *testing.T) {
	for status, want := range map[int]pagath.Outcome{200: pagath.Existing, 201: pagath.Created, 202: pagath.Accepted} {
		fake := newFake(createdReply(status, ""))
		result, err := fake.client(t).Orders.Create(context.Background(), createRequest())
		if err != nil || result.Outcome != want || result.Location != "" {
			t.Fatalf("status %d: got %+v, %v; want %s", status, result, err, want)
		}
	}
}

func TestCreateSendsDescriptionAndWebhookURLWhenSet(t *testing.T) {
	fake := newFake(createdReply(201, ""))
	request := pagath.CreateOrderRequest{
		Reference: "R1", Amount: pagath.MustParseAmount("1"), Gateway: "g",
		Description: "Pago de factura", WebhookURL: "https://shop.example/hooks",
	}
	if _, err := fake.client(t).Orders.Create(context.Background(), request); err != nil {
		t.Fatalf("Create: %v", err)
	}
	want := `{"gateway":"g","reference":"R1","amount":1,"description":"Pago de factura","webhookUrl":"https://shop.example/hooks"}`
	if got := fake.sent()[0].Body; got != want {
		t.Fatalf("body %s, want %s", got, want)
	}
}

func TestCreateOmitsTheWebhookURLWhenNotSetAndReturnsTheOneOfTheOrder(t *testing.T) {
	fake := newFake(createdReply(201, ""))
	result, err := fake.client(t).Orders.Create(context.Background(), createRequest())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got := fake.sent()[0].Body; strings.Contains(got, "webhookUrl") {
		t.Fatalf("body %s must not carry webhookUrl", got)
	}
	if result.Resource.WebhookURL != "https://app.test/hooks" {
		t.Fatalf("WebhookURL %q", result.Resource.WebhookURL)
	}
}

func TestCreateRejectsAnUnsetAmountBeforeSending(t *testing.T) {
	fake := newFake()
	request := createRequest()
	request.Amount = pagath.Amount{}
	_, err := fake.client(t).Orders.Create(context.Background(), request)
	failure := pagathError(t, err, pagath.CodeInvalidArgument)
	if !strings.Contains(failure.Error(), "Amount") || len(fake.sent()) != 0 || len(fake.sentTokens()) != 0 {
		t.Fatalf("%v; sent %d", err, len(fake.sent()))
	}
}

func TestCreateRejectsAMissingReferenceOrGateway(t *testing.T) {
	for _, mutate := range []func(*pagath.CreateOrderRequest){
		func(r *pagath.CreateOrderRequest) { r.Reference = " " },
		func(r *pagath.CreateOrderRequest) { r.Gateway = "" },
	} {
		fake := newFake()
		request := createRequest()
		mutate(&request)
		_, err := fake.client(t).Orders.Create(context.Background(), request)
		pagathError(t, err, pagath.CodeInvalidArgument)
		if len(fake.sent()) != 0 {
			t.Fatal("sent a request")
		}
	}
}

func TestCreateRejectsGatewayDataThatCannotBeSerialized(t *testing.T) {
	fake := newFake()
	request := createRequest()
	request.GatewayData = make(chan int)
	_, err := fake.client(t).Orders.Create(context.Background(), request)
	pagathError(t, err, pagath.CodeInvalidArgument)
	if len(fake.sent()) != 0 {
		t.Fatal("sent a request")
	}
}

func TestCreateWithAnUnknownOutcomeCarriesTheOrderNumber(t *testing.T) {
	cases := map[string]struct {
		script reply
		status int
	}{
		"504":     {respond(504, nil, ""), 504},
		"network": {failNetwork(), 0},
	}
	for name, tc := range cases {
		fake := newFake(tc.script)
		_, err := fake.client(t).Orders.Create(context.Background(), createRequest())
		failure := pagathError(t, err, pagath.CodeOutcomeUnknown)
		if failure.Operation != pagath.OperationCreateOrder || failure.Recovery == nil || failure.Recovery.Reference != "R1" ||
			failure.Recovery.IdempotencyKey != "" || !strings.Contains(failure.Error(), "Query the resource by order number 'R1' before retrying") {
			t.Fatalf("%s: %+v (%v)", name, failure, err)
		}
		if failure.Status != tc.status {
			t.Fatalf("%s: status %d, want %d", name, failure.Status, tc.status)
		}
		if len(fake.sent()) != 1 {
			t.Fatalf("%s: sent %d requests, want no retry", name, len(fake.sent()))
		}
	}
}

func TestCreateConvertsProblemDetailsToTheirCodes(t *testing.T) {
	cases := []struct {
		status int
		code   string
		want   pagath.ErrorCode
	}{
		{422, "gateway_rejected", pagath.CodeGatewayRejected},
		{422, "validation_error", pagath.CodeValidation},
		{422, "operation_not_supported", pagath.CodeOperationNotSupported},
		{422, "currency_required", pagath.CodeValidation},
		{422, "currency_not_available", pagath.CodeValidation},
		{409, "conflict", pagath.CodeConflict},
		{503, "reservation_cleanup_pending", pagath.CodeReservationCleanupPending},
	}
	for _, c := range cases {
		fake := newFake(problemReply(c.status, c.code))
		_, err := fake.client(t).Orders.Create(context.Background(), createRequest())
		failure := pagathError(t, err, c.want)
		if failure.Status != c.status || failure.Problem.Code != c.code {
			t.Fatalf("%s: %+v", c.code, failure)
		}
	}
}

func TestCreateKeepsAnUnknown422CodeAsAnAPIError(t *testing.T) {
	fake := newFake(problemReply(422, "some_future_code"))
	_, err := fake.client(t).Orders.Create(context.Background(), createRequest())
	failure := pagathError(t, err, pagath.CodeAPIError)
	if failure.Problem.Code != "some_future_code" || errors.Is(err, pagath.ErrValidation) {
		t.Fatalf("%+v", failure)
	}
}

func TestCreateSendsTheCurrencyWhenSet(t *testing.T) {
	fake := newFake(createdReply(201, ""))
	request := pagath.CreateOrderRequest{Reference: "R1", Amount: pagath.MustParseAmount("1"), Gateway: "g", Currency: "USD"}
	if _, err := fake.client(t).Orders.Create(context.Background(), request); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got, want := fake.sent()[0].Body, `{"gateway":"g","reference":"R1","amount":1,"currency":"USD"}`; got != want {
		t.Fatalf("body %s, want %s", got, want)
	}
}

func TestCreateKeepsTheFieldErrorsOfAValidationProblem(t *testing.T) {
	body := `{"code":"validation_error","title":"t","errors":[{"code":"out_of_range","pointer":"#/amount","detail":"d"}]}`
	fake := newFake(respond(422, map[string]string{"Content-Type": "application/problem+json", "API-Version": "v1"}, body))
	_, err := fake.client(t).Orders.Create(context.Background(), createRequest())
	failure := pagathError(t, err, pagath.CodeValidation)
	if len(failure.Problem.Errors) != 1 || failure.Problem.Errors[0].Pointer != "#/amount" {
		t.Fatalf("%+v", failure.Problem)
	}
}

func TestCreateWithA503ServiceUnavailableIsAnAPIErrorNotAnUnknownOutcome(t *testing.T) {
	fake := newFake(problemReply(503, "service_unavailable"))
	_, err := fake.client(t).Orders.Create(context.Background(), createRequest())
	failure := pagathError(t, err, pagath.CodeAPIError)
	if failure.Operation != "" || errors.Is(err, pagath.ErrOutcomeUnknown) {
		t.Fatalf("%+v", failure)
	}
}

func TestCreateWithAnUnreadableAnswerSaysToQueryAndNotToRepeat(t *testing.T) {
	fake := newFake(respond(201, map[string]string{"Content-Type": "application/json", "API-Version": "v1"}, `{"id":"o-1"`))
	_, err := fake.client(t).Orders.Create(context.Background(), createRequest())
	failure := pagathError(t, err, pagath.CodeUnreadableResource)
	if failure.Operation != pagath.OperationCreateOrder || failure.Unwrap() == nil ||
		!strings.Contains(failure.Error(), "Query the resource by order number 'R1'") || !strings.Contains(failure.Error(), "Do not repeat the POST") {
		t.Fatalf("%v", err)
	}
}

func TestCreateRetriesOnlyAfterA401WithAFreshToken(t *testing.T) {
	fake := newFake(problemReply(401, "invalid_token"), createdReply(201, ""))
	result, err := fake.client(t).Orders.Create(context.Background(), createRequest())
	if err != nil || result.Outcome != pagath.Created || len(fake.sent()) != 2 {
		t.Fatalf("%+v, %v, sent %d", result, err, len(fake.sent()))
	}
	if got := fake.sent()[1].Header.Get("Authorization"); got != "Bearer token-2" {
		t.Fatalf("Authorization %q", got)
	}
}

func TestCreateWithATokenFailureSendsNothing(t *testing.T) {
	fake := newFake()
	fake.tokenFailure = failNetwork()
	_, err := fake.client(t).Orders.Create(context.Background(), createRequest())
	failure := pagathError(t, err, pagath.CodeTransport)
	if len(fake.sent()) != 0 || failure.Recovery != nil {
		t.Fatalf("%+v sent %d", failure, len(fake.sent()))
	}
}
