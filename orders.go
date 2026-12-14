package pagath

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// CreationStatus says whether Pagath created an order. A later version of the API may
// add values, which are kept as they arrive.
type CreationStatus string

// The known creation statuses.
const (
	CreationStatusCreating CreationStatus = "creating"
	CreationStatusCreated  CreationStatus = "created"
	CreationStatusRejected CreationStatus = "rejected"
	CreationStatusUnknown  CreationStatus = "unknown"
)

// PaymentStatus is the payment state of an order. A later version of the API may add
// values, which are kept as they arrive.
type PaymentStatus string

// The known payment statuses.
const (
	PaymentStatusPending  PaymentStatus = "pending"
	PaymentStatusPaid     PaymentStatus = "paid"
	PaymentStatusFailed   PaymentStatus = "failed"
	PaymentStatusExpired  PaymentStatus = "expired"
	PaymentStatusCanceled PaymentStatus = "canceled"
	PaymentStatusRefunded PaymentStatus = "refunded"
)

// Order is a payment order as Pagath returns it. Optional fields the answer leaves out
// or sends as null keep their zero value.
type Order struct {
	// ID is the identifier Pagath assigns to the order.
	ID string
	// Reference is the order number your application chose when creating the order.
	Reference string
	// WebhookURL is the URL the order's webhook goes to: the one the order carries or, if it has none, the application's.
	WebhookURL string
	// Gateway is the gateway that processes the payment.
	Gateway string
	// Amount is the amount to charge.
	Amount Amount
	// Currency is the currency code of the amount.
	Currency string
	// CreationStatus says whether Pagath created the order.
	CreationStatus CreationStatus
	// PaymentStatus is the payment state; empty while the order is not created.
	PaymentStatus PaymentStatus
	// Link is the payment link to present to the payer, when the gateway provides one.
	Link string
	// QRCode is the QR code to present to the payer, when the gateway provides one.
	QRCode string
	// CreatedAt is when Pagath created the order.
	CreatedAt time.Time
	// ExpiresAt is when the order expires; the zero time when it does not.
	ExpiresAt time.Time
}

// OrdersService gives access to payment orders. Use it through [Client.Orders].
type OrdersService struct {
	api *transport
}

// Get returns the order with the given identifier. It needs the payments:read scope.
func (s *OrdersService) Get(ctx context.Context, id string) (*Order, error) {
	return get(ctx, s.api, "/v1/payments/order/"+escapeSegment(id), readOrder)
}

// GetByReference returns the order with the order number your application chose. Use
// it to find an order again when the outcome of its creation is unknown. It needs the
// payments:read scope.
func (s *OrdersService) GetByReference(ctx context.Context, reference string) (*Order, error) {
	return get(ctx, s.api, "/v1/payments/order/by-reference/"+escapeSegment(reference), readOrder)
}

type orderWire struct {
	ID             string  `json:"id"`
	Reference      string  `json:"reference"`
	WebhookURL     *string `json:"webhookUrl"`
	Gateway        *string `json:"gateway"`
	Amount         Amount  `json:"amount"`
	Currency       *string `json:"currency"`
	CreationStatus *string `json:"creationStatus"`
	PaymentStatus  *string `json:"paymentStatus"`
	Link           *string `json:"link"`
	QRCode         *string `json:"qrCode"`
	CreatedAt      *string `json:"createdAt"`
	ExpiresAt      *string `json:"expiresAt"`
}

func readOrder(body []byte) (*Order, error) {
	var wire orderWire
	if err := decodeObject(body, &wire, "an order"); err != nil {
		return nil, err
	}
	if err := requireIdentity(wire.ID, wire.Reference); err != nil {
		return nil, err
	}
	createdAt, err := requiredTimestamp("createdAt", wire.CreatedAt)
	if err != nil {
		return nil, err
	}
	expiresAt, err := optionalTimestamp("expiresAt", wire.ExpiresAt)
	if err != nil {
		return nil, err
	}
	return &Order{
		ID: wire.ID, Reference: wire.Reference, WebhookURL: optionalString(wire.WebhookURL),
		Gateway: optionalString(wire.Gateway), Amount: wire.Amount, Currency: optionalString(wire.Currency),
		CreationStatus: CreationStatus(optionalString(wire.CreationStatus)), PaymentStatus: PaymentStatus(optionalString(wire.PaymentStatus)),
		Link: optionalString(wire.Link), QRCode: optionalString(wire.QRCode), CreatedAt: createdAt, ExpiresAt: expiresAt,
	}, nil
}

// optionalString reads an optional string field, absent or null as empty.
func optionalString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// CreateOrderRequest is an order to create.
type CreateOrderRequest struct {
	// Reference is the order number your application chooses: up to 20 characters, unique
	// in your application and never reused. Save it before sending: if the outcome is
	// unknown, it is how you find the order again. Required.
	Reference string
	// Amount is the exact amount to charge. Required: the zero Amount is rejected.
	Amount Amount
	// Currency is the currency to charge in, one of the Currencies of the gateway. Optional:
	// when empty the field is not sent. The SDK does not validate it; Pagath answers
	// currency_required or currency_not_available.
	Currency string
	// Description describes the payment, when the gateway shows one. Optional.
	Description string
	// WebhookURL is the URL that receives this order's webhook instead of the application's.
	// The SDK does not validate it, Pagath does. Optional: when empty the field is not sent.
	WebhookURL string
	// Gateway is the gateway that processes the payment, by its name. Required.
	Gateway string
	// GatewayData is what the gateway needs, serialized as JSON without being inspected.
	GatewayData any
}

type createOrderWire struct {
	Gateway     string `json:"gateway"`
	Reference   string `json:"reference"`
	Amount      Amount `json:"amount"`
	Currency    string `json:"currency,omitempty"`
	Description string `json:"description,omitempty"`
	WebhookURL  string `json:"webhookUrl,omitempty"`
	GatewayData any    `json:"gatewayData,omitempty"`
}

// Create creates a payment order. It needs the payments:write scope.
//
// It returns [Created] (201), [Existing] (200, an equivalent order already existed) or
// [Accepted] (202, Pagath is still creating it; this is not an error). If the outcome is
// unknown the error has code outcome_unknown: query the order with
// [OrdersService.GetByReference] before repeating the call. Nothing is retried but a
// rejected access token.
func (s *OrdersService) Create(ctx context.Context, request CreateOrderRequest) (*Result[Order], error) {
	if strings.TrimSpace(request.Reference) == "" {
		return nil, invalidArgument("Reference is required.")
	}
	if strings.TrimSpace(request.Gateway) == "" {
		return nil, invalidArgument("Gateway is required.")
	}
	if request.Amount == (Amount{}) {
		return nil, invalidArgument("Amount is required.")
	}
	body, err := json.Marshal(createOrderWire{
		Gateway: request.Gateway, Reference: request.Reference, Amount: request.Amount, Currency: request.Currency,
		Description: request.Description, WebhookURL: request.WebhookURL, GatewayData: request.GatewayData,
	})
	if err != nil {
		return nil, invalidArgument("the order could not be serialized: " + err.Error())
	}
	op := &operation{name: OperationCreateOrder, target: Recovery{Reference: request.Reference}}
	return post(ctx, s.api, "/v1/payments/order", body, op, readOrder)
}

// Complete completes an order that the payer approved, for gateways whose requiresCompletion
// capability is true. The [Result] outcome follows the response status. If the outcome is
// unknown the error has code outcome_unknown and names the order by its id: query it with
// [OrdersService.Get] before repeating the call.
func (s *OrdersService) Complete(ctx context.Context, id string) (*Result[Order], error) {
	return s.act(ctx, id, "complete", OperationCompleteOrder)
}

// Cancel cancels an order, by its Pagath id, when the gateway allows it. The [Result]
// outcome follows the response status. If the outcome is unknown the error has code
// outcome_unknown and names the order by its id: query it with [OrdersService.Get] before
// repeating the call.
func (s *OrdersService) Cancel(ctx context.Context, id string) (*Result[Order], error) {
	return s.act(ctx, id, "cancel", OperationCancelOrder)
}

// act sends the POST that changes the state of an order, with no body.
func (s *OrdersService) act(ctx context.Context, id, action string, name Operation) (*Result[Order], error) {
	op := &operation{name: name, target: Recovery{ResourceID: id}}
	return post(ctx, s.api, "/v1/payments/order/"+escapeSegment(id)+"/"+action, nil, op, readOrder)
}
