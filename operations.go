package pagath

import "strings"

// Operation names a POST that may change state at Pagath, as the API names it. It is
// the value of [Error.Operation].
type Operation string

// The operations that may change state at Pagath.
const (
	OperationCreateOrder   Operation = "create_order"
	OperationCompleteOrder Operation = "complete_order"
	OperationCancelOrder   Operation = "cancel_order"
	OperationCreateRefund  Operation = "create_refund"
)

// operationEntry is everything specific to one POST operation. The transport and the
// classification of responses only consult it, so that a new operation is one entry.
type operationEntry struct {
	// sendsIdempotencyKey: the operation sends its idempotency key as Idempotency-Key.
	sendsIdempotencyKey bool
	// unavailableIsUncertain: a 503 service_unavailable leaves the outcome unknown,
	// because Pagath may already have reached the gateway.
	unavailableIsUncertain bool
	// recoverByReference: the resource is found again by its order number; otherwise by
	// the id the operation acted on.
	recoverByReference bool
}

// operations is the single table of POST operations.
var operations = map[Operation]operationEntry{
	OperationCreateOrder:   {recoverByReference: true},
	OperationCompleteOrder: {},
	OperationCancelOrder:   {},
	OperationCreateRefund:  {sendsIdempotencyKey: true, unavailableIsUncertain: true, recoverByReference: true},
}

// operation is one POST being sent: its name in the API and the identity that recovers
// its resource.
type operation struct {
	name   Operation
	target Recovery
}

func (o *operation) entry() operationEntry { return operations[o.name] }

// recovery is the identity to query the resource by when the outcome is unknown.
func (o *operation) recovery() *Recovery {
	target := o.target
	return &target
}

// recoveryAdvice says what to do before retrying, in one sentence.
func (o *operation) recoveryAdvice() string {
	var advice strings.Builder
	if o.entry().recoverByReference {
		advice.WriteString("Query the resource by order number '" + o.target.Reference + "' before retrying.")
	} else {
		advice.WriteString("Query the resource by id '" + o.target.ResourceID + "' before retrying.")
	}
	if o.entry().sendsIdempotencyKey {
		advice.WriteString(" Retry only with the same Idempotency-Key '" + o.target.IdempotencyKey + "' and the same content.")
	}
	return advice.String()
}
