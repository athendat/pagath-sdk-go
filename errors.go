package pagath

import "encoding/json"

// ErrorCode names the kind of an [Error], with the error vocabulary of the
// contract shared by every Pagath SDK.
type ErrorCode string

// The error vocabulary of the contract. Each code has a sentinel ([ErrOutcomeUnknown], ...)
// to compare with [errors.Is].
const (
	// CodeOutcomeUnknown: a POST was sent but Pagath did not confirm its outcome: no complete
	// answer arrived, HTTP 504, or HTTP 503 service_unavailable when creating a refund. Pagath
	// may have executed it. Query the resource before retrying; [Error.Recovery] says how.
	CodeOutcomeUnknown ErrorCode = "outcome_unknown"
	// CodeGatewayRejected: the gateway refused the operation (HTTP 422 gateway_rejected, or HTTP 502).
	CodeGatewayRejected ErrorCode = "gateway_rejected"
	// CodeValidation: the request was rejected as invalid (HTTP 422 validation_error).
	// [Problem.Errors] lists the fields to fix.
	CodeValidation ErrorCode = "validation"
	// CodeConflict: the request conflicts with the current state of the resource (HTTP 409).
	CodeConflict ErrorCode = "conflict"
	// CodeNotFound: the resource was not found (HTTP 404).
	CodeNotFound ErrorCode = "not_found"
	// CodeForbidden: the access token lacks the permission the operation needs (HTTP 403).
	CodeForbidden ErrorCode = "forbidden"
	// CodeAuthentication: the credentials or the access token were rejected (HTTP 401),
	// or the authorization server answered with an OAuth error, kept in [Problem.Code].
	CodeAuthentication ErrorCode = "authentication"
	// CodeReservationCleanupPending: Pagath could not confirm that it released the record
	// of the operation (HTTP 503 reservation_cleanup_pending).
	CodeReservationCleanupPending ErrorCode = "reservation_cleanup_pending"
	// CodeOperationNotSupported: the gateway does not offer the operation (HTTP 422 operation_not_supported).
	CodeOperationNotSupported ErrorCode = "operation_not_supported"
	// CodeUnsupportedAPIVersion: Pagath answered with an API version this SDK does not support.
	CodeUnsupportedAPIVersion ErrorCode = "unsupported_api_version"
	// CodeTransport: a query could not be completed, or the access token could not be
	// obtained. Neither changes state at Pagath, so retrying is safe.
	CodeTransport ErrorCode = "transport"
	// CodeCancelled: the caller's context was cancelled or its deadline passed. The error
	// also matches [context.Canceled] or [context.DeadlineExceeded] with [errors.Is].
	CodeCancelled ErrorCode = "cancelled"
	// CodeUnreadableResource: Pagath answered 2xx, so it executed the request, but the
	// resource in the answer cannot be read.
	CodeUnreadableResource ErrorCode = "unreadable_resource"
	// CodeWebhookVerification: a webhook failed verification.
	CodeWebhookVerification ErrorCode = "webhook_verification"
	// CodeUnsupportedSchemaVersion: a webhook declares a schema version this SDK does not support.
	CodeUnsupportedSchemaVersion ErrorCode = "unsupported_schema_version"
	// CodeAPIError: Pagath answered with an error status none of the other codes describes.
	CodeAPIError ErrorCode = "api_error"
	// CodeInvalidArgument: an argument or the configuration was rejected before sending anything.
	CodeInvalidArgument ErrorCode = "invalid_argument"
)

// Sentinels, one per [ErrorCode]. errors.Is(err, ErrNotFound) reports whether err is
// an [*Error] with that code. They carry no details: read those from the error itself
// with [errors.As].
var (
	ErrOutcomeUnknown            = sentinel(CodeOutcomeUnknown)
	ErrGatewayRejected           = sentinel(CodeGatewayRejected)
	ErrValidation                = sentinel(CodeValidation)
	ErrConflict                  = sentinel(CodeConflict)
	ErrNotFound                  = sentinel(CodeNotFound)
	ErrForbidden                 = sentinel(CodeForbidden)
	ErrAuthentication            = sentinel(CodeAuthentication)
	ErrReservationCleanupPending = sentinel(CodeReservationCleanupPending)
	ErrOperationNotSupported     = sentinel(CodeOperationNotSupported)
	ErrUnsupportedAPIVersion     = sentinel(CodeUnsupportedAPIVersion)
	ErrTransport                 = sentinel(CodeTransport)
	ErrCancelled                 = sentinel(CodeCancelled)
	ErrUnreadableResource        = sentinel(CodeUnreadableResource)
	ErrWebhookVerification       = sentinel(CodeWebhookVerification)
	ErrUnsupportedSchemaVersion  = sentinel(CodeUnsupportedSchemaVersion)
	ErrAPIError                  = sentinel(CodeAPIError)
	ErrInvalidArgument           = sentinel(CodeInvalidArgument)
)

// Error is the only error type the SDK returns.
type Error struct {
	// Code is the kind of failure.
	Code ErrorCode
	// Operation is the POST the SDK was making, named as in the API (create_order, ...);
	// empty for queries and for failures outside an operation.
	Operation Operation
	// Status is the HTTP status of the answer; 0 when no answer was read.
	Status int
	// Problem holds the Problem Details (RFC 9457) of an API error answer, or the OAuth
	// error (RFC 6749 §5.2) of the authorization server; nil when there is none.
	Problem *Problem
	// Recovery says how to find again the resource a POST acted on; nil for queries.
	Recovery *Recovery

	message  string
	cause    error
	sentinel bool
}

// Problem holds the fields read from an error answer.
type Problem struct {
	// Code is the stable error code of the catalog, or the OAuth error code.
	Code string
	// Type is the Problem Details type URI.
	Type string
	// Title is a short summary of the problem.
	Title string
	// Detail explains this occurrence of the problem (the OAuth error_description).
	Detail string
	// Errors lists field-level problems; empty when the answer lists none.
	Errors []FieldError
	// Resource is the resource the answer attaches to the error, such as the existing
	// order of a conflict, as raw JSON; nil when there is none.
	Resource json.RawMessage
}

// FieldError is one field-level problem inside an error answer.
type FieldError struct {
	// Code is the stable code of the problem, when the API provides one.
	Code string
	// Pointer is the JSON Pointer to the offending field of the request body.
	Pointer string
	// Detail explains the problem.
	Detail string
}

// Recovery identifies the resource a POST acted on, so that it can be queried before
// retrying.
type Recovery struct {
	// Reference is the order number of the order or refund, when the operation names one.
	Reference string
	// ResourceID is the id of the resource the operation acted on, when it names one.
	ResourceID string
	// IdempotencyKey is the Idempotency-Key the operation sent, when it sends one.
	IdempotencyKey string
}

func sentinel(code ErrorCode) *Error {
	return &Error{Code: code, sentinel: true}
}

// Error returns a message that names the failure and, for a POST, what to do next.
func (e *Error) Error() string {
	if e.message == "" {
		return "pagath: " + string(e.Code)
	}
	return "pagath: " + e.message
}

// Unwrap returns the cause of the error: the transport failure, the context error,
// the reading failure or the API error an unknown outcome preserves; nil when there is none.
func (e *Error) Unwrap() error { return e.cause }

// Is reports whether target is the sentinel of the error's code, so that
// errors.Is(err, ErrNotFound) works.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.sentinel && t.Code == e.Code
}
