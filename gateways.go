package pagath

import (
	"context"
	"errors"
)

// PayerReturns says whether a gateway returns the payer to the application. A later
// version of the API may add values, which are kept as they arrive.
type PayerReturns string

// The known payer return modes.
const (
	PayerReturnsNone     PayerReturns = "none"
	PayerReturnsOptional PayerReturns = "optional"
	PayerReturnsRequired PayerReturns = "required"
)

// GatewayCapabilities is what a gateway supports, as far as the application is concerned.
type GatewayCapabilities struct {
	// Refunds says whether refunds can be created.
	Refunds bool
	// RefundNotices says whether the gateway notifies the outcome of a refund.
	RefundNotices bool
	// RequiresCompletion says whether an order needs [OrdersService.Complete] to finish.
	RequiresCompletion bool
	// PayerReturns says whether the gateway returns the payer to the application.
	PayerReturns PayerReturns
}

// GatewayDataField is a field of gatewayData that a gateway accepts when creating an order.
type GatewayDataField struct {
	// Name is the JSON name of the field.
	Name string
	// Type is the kind of value, such as phone or integer. A later version of the API may add
	// values, which are kept as they arrive.
	Type string
	// Required says whether the order must carry the field.
	Required bool
}

// AvailableGateway is a gateway the application can charge with.
type AvailableGateway struct {
	// Gateway is the name of the gateway in the registry: the value of
	// [CreateOrderRequest.Gateway] when creating an order.
	Gateway string
	// DisplayName is the name to show to the payer.
	DisplayName string
	// Currencies are the currencies the application can charge in with this gateway, one per
	// linked account; send one of them as [CreateOrderRequest.Currency].
	Currencies []string
	// Capabilities is what the gateway supports.
	Capabilities GatewayCapabilities
	// GatewayData lists the fields of gatewayData the gateway accepts, in the order of the answer.
	GatewayData []GatewayDataField
}

// GatewaysService gives access to the gateways available to your application. Use it
// through [Client.Gateways].
type GatewaysService struct {
	api *transport
}

// List returns the gateways the application can charge with right now, in the order of
// the answer; the list is empty when there is none. The names are the valid values of
// [CreateOrderRequest.Gateway]. The SDK does not cache the list: cache it in your
// application for a few minutes, so that it does not offer a gateway that was just
// disabled. It needs the payments:read scope.
func (s *GatewaysService) List(ctx context.Context) ([]AvailableGateway, error) {
	gateways, err := get(ctx, s.api, "/v1/payments/gateways", readGateways)
	if err != nil {
		return nil, err
	}
	return *gateways, nil
}

type gatewayListWire struct {
	Gateways *[]availableGatewayWire `json:"gateways"`
}

type availableGatewayWire struct {
	Gateway      *string                `json:"gateway"`
	DisplayName  *string                `json:"displayName"`
	Currencies   *[]string              `json:"currencies"`
	Capabilities *gatewayCapabilityWire `json:"capabilities"`
	GatewayData  *[]gatewayDataWire     `json:"gatewayData"`
}

type gatewayCapabilityWire struct {
	Refunds            bool    `json:"refunds"`
	RefundNotices      bool    `json:"refundNotices"`
	RequiresCompletion bool    `json:"requiresCompletion"`
	PayerReturns       *string `json:"payerReturns"`
}

type gatewayDataWire struct {
	Name     *string `json:"name"`
	Type     *string `json:"type"`
	Required bool    `json:"required"`
}

func readGateways(body []byte) (*[]AvailableGateway, error) {
	var wire gatewayListWire
	if err := decodeObject(body, &wire, "the gateway list"); err != nil {
		return nil, err
	}
	if wire.Gateways == nil {
		return nil, errors.New("'gateways' must be an array")
	}
	gateways := make([]AvailableGateway, 0, len(*wire.Gateways))
	for _, entry := range *wire.Gateways {
		if entry.Capabilities == nil {
			return nil, errors.New("every gateway must be an object with its capabilities")
		}
		if entry.Currencies == nil {
			return nil, errors.New("every gateway must list its currencies")
		}
		payerReturns := PayerReturnsNone
		if entry.Capabilities.PayerReturns != nil {
			payerReturns = PayerReturns(*entry.Capabilities.PayerReturns)
		}
		fields := []gatewayDataWire{}
		if entry.GatewayData != nil {
			fields = *entry.GatewayData
		}
		gatewayData := make([]GatewayDataField, 0, len(fields))
		for _, field := range fields {
			gatewayData = append(gatewayData, GatewayDataField{Name: optionalString(field.Name), Type: optionalString(field.Type), Required: field.Required})
		}
		gateways = append(gateways, AvailableGateway{
			Gateway: optionalString(entry.Gateway), DisplayName: optionalString(entry.DisplayName), Currencies: *entry.Currencies,
			Capabilities: GatewayCapabilities{
				Refunds: entry.Capabilities.Refunds, RefundNotices: entry.Capabilities.RefundNotices,
				RequiresCompletion: entry.Capabilities.RequiresCompletion, PayerReturns: payerReturns,
			},
			GatewayData: gatewayData,
		})
	}
	return &gateways, nil
}
