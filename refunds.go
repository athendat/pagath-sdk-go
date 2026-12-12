package pagath

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// RefundStatus is the state of a refund. A later version of the API may add values,
// which are kept as they arrive.
type RefundStatus string

// The known refund statuses.
const (
	RefundStatusPending   RefundStatus = "pending"
	RefundStatusSucceeded RefundStatus = "succeeded"
	RefundStatusFailed    RefundStatus = "failed"
)

// RefundType says whether a refund returns the whole payment or part of it. A later
// version of the API may add values, which are kept as they arrive.
type RefundType string

// The known refund types.
const (
	RefundTypeTotal   RefundType = "total"
	RefundTypePartial RefundType = "partial"
)

// Refund is a refund as Pagath returns it. Optional fields the answer leaves out or
// sends as null keep their zero value.
type Refund struct {
	// ID is the identifier Pagath assigns to the refund.
	ID string
	// Reference is the order number of the refund.
	Reference string
	// Gateway is the gateway that processes the refund.
	Gateway string
	// Amount is the amount refunded.
	Amount Amount
	// Currency is the currency code of the amount.
	Currency string
	// RefundType says whether the refund is total or partial.
	RefundType RefundType
	// CreationStatus says whether Pagath created the refund.
	CreationStatus CreationStatus
	// RefundStatus is the state of the refund; empty while it is not created.
	RefundStatus RefundStatus
	// PaymentStatus is the payment state of the order after the refund; empty while it is not known.
	PaymentStatus PaymentStatus
	// Description is the text describing the refund, when there is one.
	Description string
	// CreatedAt is when Pagath created the refund.
	CreatedAt time.Time
}

// CreateRefundRequest is a refund to create.
type CreateRefundRequest struct {
	// Reference is your order number for the refund. Required.
	Reference string
	// Amount is the amount to refund. Required: the zero Amount is rejected.
	Amount Amount
	// Description is the text describing the refund. Optional.
	Description string
}

type createRefundWire struct {
	Reference   string `json:"reference"`
	Amount      Amount `json:"amount"`
	Description string `json:"description,omitempty"`
}

// RefundsService gives access to refunds. Use it through [Client.Refunds].
type RefundsService struct {
	api *transport
}

// Create creates a refund. It needs the payments:write scope.
//
// idempotencyKey is required and is sent as Idempotency-Key: bind it to the refund in
// your own system, save it before sending and reuse it, with the same content, on every
// retry. A key that is empty or does not match [A-Za-z0-9._:-]{1,255} is rejected with
// code invalid_argument before anything is sent. Use [NewIdempotencyKey] only when you
// have no identifier of your own; the SDK never generates or stores a key for you.
//
// It returns [Created] (201), [Existing] (200, the same key had already created the
// refund) or [Accepted] (202, Pagath is still creating it; this is not an error). If the
// outcome is unknown the error has code outcome_unknown and [Error.Recovery] carries the
// order number and the key: query the refund with [RefundsService.Get] or repeat the call
// only with the same key and content. Nothing is retried but a rejected access token.
func (s *RefundsService) Create(ctx context.Context, request CreateRefundRequest, idempotencyKey string) (*Result[Refund], error) {
	if !idempotencyKeyFormat.MatchString(idempotencyKey) {
		return nil, invalidArgument("idempotencyKey must contain 1 to 255 ASCII letters, digits, dots, underscores, colons or hyphens.")
	}
	if strings.TrimSpace(request.Reference) == "" {
		return nil, invalidArgument("Reference is required.")
	}
	if request.Amount == (Amount{}) {
		return nil, invalidArgument("Amount is required.")
	}
	body, err := json.Marshal(createRefundWire(request))
	if err != nil {
		return nil, invalidArgument("the refund could not be serialized: " + err.Error())
	}
	op := &operation{name: OperationCreateRefund, target: Recovery{Reference: request.Reference, IdempotencyKey: idempotencyKey}}
	return post(ctx, s.api, "/v1/payments/refund", body, op, readRefund)
}

// Get returns the refund with the given Pagath identifier. It needs the payments:read scope.
func (s *RefundsService) Get(ctx context.Context, id string) (*Refund, error) {
	return get(ctx, s.api, "/v1/payments/refund/"+escapeSegment(id), readRefund)
}

var idempotencyKeyFormat = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,255}$`)

// NewIdempotencyKey returns a random UUID version 4 to use as the idempotency key of
// [RefundsService.Create] when you have no identifier of your own. Save it before sending
// the request: the SDK does not keep it.
func NewIdempotencyKey() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic("pagath: the system random source failed: " + err.Error())
	}
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:])
}

type refundWire struct {
	ID             string  `json:"id"`
	Reference      string  `json:"reference"`
	Gateway        *string `json:"gateway"`
	Amount         Amount  `json:"amount"`
	Currency       *string `json:"currency"`
	RefundType     *string `json:"refundType"`
	CreationStatus *string `json:"creationStatus"`
	RefundStatus   *string `json:"refundStatus"`
	PaymentStatus  *string `json:"paymentStatus"`
	Description    *string `json:"description"`
	CreatedAt      *string `json:"createdAt"`
}

func readRefund(body []byte) (*Refund, error) {
	var wire refundWire
	if err := decodeObject(body, &wire, "a refund"); err != nil {
		return nil, err
	}
	if err := requireIdentity(wire.ID, wire.Reference); err != nil {
		return nil, err
	}
	createdAt, err := requiredTimestamp("createdAt", wire.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &Refund{
		ID: wire.ID, Reference: wire.Reference, Gateway: optionalString(wire.Gateway), Amount: wire.Amount, Currency: optionalString(wire.Currency),
		RefundType: RefundType(optionalString(wire.RefundType)), CreationStatus: CreationStatus(optionalString(wire.CreationStatus)),
		RefundStatus: RefundStatus(optionalString(wire.RefundStatus)), PaymentStatus: PaymentStatus(optionalString(wire.PaymentStatus)),
		Description: optionalString(wire.Description), CreatedAt: createdAt,
	}, nil
}
