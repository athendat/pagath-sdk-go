package pagath_test

import (
	"context"
	"testing"

	"github.com/athendat/pagath-sdk-go"
)

func testGateway() map[string]any {
	return map[string]any{
		"gateway": "transfermovil", "displayName": "Transfermóvil", "currencies": []any{"CUP", "USD"},
		"capabilities": map[string]any{"refunds": true, "refundNotices": true, "requiresCompletion": false, "payerReturns": "none"},
		"gatewayData": []any{
			map[string]any{"name": "phone", "type": "phone", "required": true},
			map[string]any{"name": "validTime", "type": "integer", "required": false},
		},
	}
}

func gatewayList(gateways ...any) reply {
	if gateways == nil {
		gateways = []any{}
	}
	return jsonReply(200, map[string]any{"gateways": gateways})
}

func TestGatewaysListReturnsTheGatewaysInTheOrderOfTheAnswer(t *testing.T) {
	second := testGateway()
	second["gateway"] = "future-gateway"
	second["capabilities"] = map[string]any{"refunds": false, "refundNotices": false, "requiresCompletion": true, "payerReturns": "required"}
	second["gatewayData"] = []any{}
	fake := newFake(gatewayList(testGateway(), second))

	gateways, err := fake.client(t).Gateways.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(gateways) != 2 {
		t.Fatalf("got %d gateways, want 2", len(gateways))
	}
	first := gateways[0]
	if first.Gateway != "transfermovil" || first.DisplayName != "Transfermóvil" || len(first.Currencies) != 2 || first.Currencies[0] != "CUP" || first.Currencies[1] != "USD" {
		t.Fatalf("first gateway %+v", first)
	}
	if !first.Capabilities.Refunds || !first.Capabilities.RefundNotices || first.Capabilities.RequiresCompletion ||
		first.Capabilities.PayerReturns != pagath.PayerReturnsNone {
		t.Fatalf("first capabilities %+v", first.Capabilities)
	}
	want := []pagath.GatewayDataField{{Name: "phone", Type: "phone", Required: true}, {Name: "validTime", Type: "integer", Required: false}}
	if len(first.GatewayData) != len(want) || first.GatewayData[0] != want[0] || first.GatewayData[1] != want[1] {
		t.Fatalf("first gatewayData %+v", first.GatewayData)
	}
	if gateways[1].Gateway != "future-gateway" || gateways[1].Capabilities.PayerReturns != pagath.PayerReturnsRequired ||
		!gateways[1].Capabilities.RequiresCompletion || len(gateways[1].GatewayData) != 0 {
		t.Fatalf("second gateway %+v", gateways[1])
	}
	sent := fake.sent()
	if len(sent) != 1 || sent[0].Method != "GET" || sent[0].Path != "/v1/payments/gateways" {
		t.Fatalf("sent %+v", sent)
	}
}

func TestGatewaysListIsEmptyWhenThereIsNoGateway(t *testing.T) {
	fake := newFake(gatewayList())
	gateways, err := fake.client(t).Gateways.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(gateways) != 0 {
		t.Fatalf("got %+v, want none", gateways)
	}
}

func TestGatewaysListKeepsUnknownEnumerationsAndIgnoresUnknownFields(t *testing.T) {
	gateway := testGateway()
	gateway["capabilities"] = map[string]any{"refunds": true, "payerReturns": "future-mode", "newCapability": 1}
	gateway["gatewayData"] = nil
	gateway["futureField"] = "x"
	fake := newFake(gatewayList(gateway))

	gateways, err := fake.client(t).Gateways.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if got := gateways[0].Capabilities.PayerReturns; got != pagath.PayerReturns("future-mode") {
		t.Fatalf("payerReturns %q, want the text as it arrived", got)
	}
	if len(gateways[0].GatewayData) != 0 {
		t.Fatalf("gatewayData %+v, want none", gateways[0].GatewayData)
	}
}

func TestUnreadableGatewayListIsUnreadableResourceWithoutOperation(t *testing.T) {
	withoutCapabilities := testGateway()
	delete(withoutCapabilities, "capabilities")
	nullCapabilities := testGateway()
	nullCapabilities["capabilities"] = nil
	cases := map[string]reply{
		"not json":              respond(200, map[string]string{"Content-Type": "application/json", "API-Version": "v1"}, "{"),
		"array":                 jsonReply(200, []any{}),
		"null":                  jsonReply(200, nil),
		"missing gateways":      jsonReply(200, map[string]any{}),
		"null gateways":         jsonReply(200, map[string]any{"gateways": nil}),
		"gateways not an array": jsonReply(200, map[string]any{"gateways": "transfermovil"}),
		"entry not an object":   gatewayList("transfermovil"),
		"entry null":            gatewayList(nil),
		"missing capabilities":  gatewayList(withoutCapabilities),
		"null capabilities":     gatewayList(nullCapabilities),
		"numeric currencies": gatewayList(func() map[string]any {
			gateway := testGateway()
			gateway["currencies"] = []any{840}
			return gateway
		}()),
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newFake(reply)
			gateways, err := fake.client(t).Gateways.List(context.Background())
			failure := pagathError(t, err, pagath.CodeUnreadableResource)
			if failure.Operation != "" || failure.Unwrap() == nil || len(fake.sent()) != 1 || gateways != nil {
				t.Fatalf("failure %+v, gateways %+v, sent %d", failure, gateways, len(fake.sent()))
			}
		})
	}
}
