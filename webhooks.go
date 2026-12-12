package pagath

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
)

const webhookSecretPrefix = "whsec_"

// WebhookVerifier verifies the signature of the webhooks Pagath sends and reads their
// body. It needs only the signing secret of the destination: it is independent of
// [Client] and of its credentials. It is safe for concurrent use.
//
// The signature is checked with the Standard Webhooks library, which accepts a
// timestamp up to 300 seconds away from the current time.
type WebhookVerifier struct {
	webhook *standardwebhooks.Webhook
}

// NewWebhookVerifier returns a verifier for the signing secret of a destination: the
// "whsec_" prefix followed by non-empty base64. An invalid secret is an [*Error] with
// code invalid_argument.
func NewWebhookVerifier(secret string) (*WebhookVerifier, error) {
	encoded, found := strings.CutPrefix(secret, webhookSecretPrefix)
	if !found || encoded == "" {
		return nil, invalidArgument("the webhook signing secret must be 'whsec_' followed by non-empty base64.")
	}
	if _, err := base64.StdEncoding.DecodeString(encoded); err != nil {
		return nil, invalidArgument("the webhook signing secret must be 'whsec_' followed by non-empty base64.")
	}
	webhook, err := standardwebhooks.NewWebhook(secret)
	if err != nil {
		return nil, invalidArgument("the webhook signing secret is invalid.")
	}
	return &WebhookVerifier{webhook: webhook}, nil
}

// WebhookEvent is a verified Pagath webhook: a [*PaymentEvent], a [*RefundEvent] or an
// [*UnknownEvent]. Handle it with a type switch. The interface is sealed: only this
// package implements it.
type WebhookEvent interface {
	// Envelope returns the fields every event shares.
	Envelope() WebhookEnvelope
	webhookEvent()
}

// WebhookEnvelope holds the fields every webhook event shares. Each event type embeds it.
type WebhookEnvelope struct {
	// SchemaVersion is the version of the webhook schema; always "v1".
	SchemaVersion string
	// EventID identifies the event. Deduplicate on it, because deliveries can repeat.
	EventID string
	// EventType is the type of the event, such as "payment.succeeded".
	EventType string
	// Timestamp is when Pagath generated the event.
	Timestamp time.Time
}

// Envelope returns the shared fields of the event.
func (e WebhookEnvelope) Envelope() WebhookEnvelope { return e }

// PaymentEvent is a payment event: payment.succeeded, payment.failed, payment.expired
// or payment.canceled.
type PaymentEvent struct {
	WebhookEnvelope
	// Data is the payment the event reports.
	Data PaymentEventData
}

// PaymentEventData is the data of a payment event.
type PaymentEventData struct {
	// OrderID is the identifier of the order.
	OrderID string
	// Reference is the order number of the order.
	Reference string
	// WebhookTarget is the webhook target the event was sent to.
	WebhookTarget string
	// Gateway is the gateway that processes the payment.
	Gateway string
	// Amount is the amount of the order.
	Amount Amount
	// Currency is the currency code of the amount.
	Currency string
	// PaymentStatus is the payment state of the order.
	PaymentStatus PaymentStatus
}

// RefundEvent is a refund event: refund.succeeded or refund.failed.
type RefundEvent struct {
	WebhookEnvelope
	// Data is the refund the event reports.
	Data RefundEventData
}

// RefundEventData is the data of a refund event: the payment data plus the refund.
type RefundEventData struct {
	PaymentEventData
	// RefundID is the identifier of the refund.
	RefundID string
	// RefundStatus is the state of the refund.
	RefundStatus RefundStatus
	// IsPartial says whether the refund is partial.
	IsPartial bool
}

// UnknownEvent is an event whose type this version of the SDK does not know. Its
// envelope is read and its data is kept uninterpreted.
type UnknownEvent struct {
	WebhookEnvelope
	// Data is the "data" member of the event, exactly as received.
	Data json.RawMessage
	// RawBody is the exact body Pagath sent, for events this SDK does not know.
	RawBody []byte
}

func (*PaymentEvent) webhookEvent() {}
func (*RefundEvent) webhookEvent()  {}
func (*UnknownEvent) webhookEvent() {}

// Verify checks the signature over the exact body received and returns the event.
// header is the header of the incoming request; its webhook-id, webhook-timestamp and
// webhook-signature entries are used, whatever their capitalization. The signature
// header may carry several space-separated signatures: one matching is enough.
//
// A bad signature, a timestamp outside the tolerance, a malformed body, an eventId that
// differs from the webhook-id header or an impossible date is an [*Error] with code
// webhook_verification: answer with a non-2xx status and do not process the body. A
// signed body whose schemaVersion is absent or not "v1" is an [*Error] with code
// unsupported_schema_version.
func (v *WebhookVerifier) Verify(body []byte, header http.Header) (WebhookEvent, error) {
	signature := webhookSignatureHeader(header)
	if err := v.webhook.Verify(body, signature); err != nil {
		return nil, &Error{Code: CodeWebhookVerification, message: "the webhook signature could not be verified.", cause: err}
	}
	event, err := readWebhook(body, signature.Get(standardwebhooks.HeaderWebhookID))
	if err != nil {
		var unsupported *Error
		if errors.As(err, &unsupported) && unsupported.Code == CodeUnsupportedSchemaVersion {
			return nil, unsupported
		}
		return nil, &Error{Code: CodeWebhookVerification, message: "the signed webhook body is not a well-formed v1 webhook: " + err.Error(), cause: err}
	}
	return event, nil
}

// webhookSignatureHeader keeps only the three Standard Webhooks headers, matched
// without regard to case; several signature values are joined, as the library expects.
func webhookSignatureHeader(header http.Header) http.Header {
	result := http.Header{}
	for _, name := range []string{standardwebhooks.HeaderWebhookID, standardwebhooks.HeaderWebhookTimestamp, standardwebhooks.HeaderWebhookSignature} {
		var values []string
		for key, found := range header {
			if strings.EqualFold(key, name) {
				values = append(values, found...)
			}
		}
		if len(values) == 0 {
			continue
		}
		if name == standardwebhooks.HeaderWebhookSignature {
			result.Set(name, strings.Join(values, " "))
		} else {
			result.Set(name, values[0])
		}
	}
	return result
}

func readWebhook(body []byte, webhookID string) (WebhookEvent, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, fmt.Errorf("the body must be a JSON object: %w", err)
	}
	if root == nil {
		return nil, errors.New("the body must be a JSON object, not null")
	}
	var version string
	if json.Unmarshal(root["schemaVersion"], &version) != nil || version != "v1" {
		return nil, &Error{Code: CodeUnsupportedSchemaVersion, message: "unsupported webhook schema version; this SDK supports v1."}
	}
	eventID, err := requiredText(root, "eventId")
	if err != nil {
		return nil, err
	}
	if eventID != webhookID {
		return nil, errors.New("'eventId' does not match the webhook-id header")
	}
	eventType, err := requiredText(root, "eventType")
	if err != nil {
		return nil, err
	}
	stamp, err := optionalText(root, "timestamp")
	if err != nil {
		return nil, err
	}
	timestamp, err := requiredTimestamp("timestamp", stamp)
	if err != nil {
		return nil, err
	}
	data, err := requiredObject(root, "data")
	if err != nil {
		return nil, err
	}
	envelope := WebhookEnvelope{SchemaVersion: version, EventID: eventID, EventType: eventType, Timestamp: timestamp}
	switch eventType {
	case "payment.succeeded", "payment.failed", "payment.expired", "payment.canceled":
		payment, err := readPaymentEventData(data)
		if err != nil {
			return nil, err
		}
		return &PaymentEvent{WebhookEnvelope: envelope, Data: payment}, nil
	case "refund.succeeded", "refund.failed":
		refund, err := readRefundEventData(data)
		if err != nil {
			return nil, err
		}
		return &RefundEvent{WebhookEnvelope: envelope, Data: refund}, nil
	default:
		return &UnknownEvent{WebhookEnvelope: envelope, Data: bytes.Clone(root["data"]), RawBody: bytes.Clone(body)}, nil
	}
}

func readPaymentEventData(data map[string]json.RawMessage) (PaymentEventData, error) {
	var result PaymentEventData
	var err error
	texts := []struct {
		name  string
		field *string
	}{{"orderId", &result.OrderID}, {"reference", &result.Reference}, {"webhookTarget", &result.WebhookTarget}, {"gateway", &result.Gateway}, {"currency", &result.Currency}}
	for _, entry := range texts {
		if *entry.field, err = requiredText(data, entry.name); err != nil {
			return PaymentEventData{}, err
		}
	}
	raw, ok := data["amount"]
	if !ok || string(raw) == "null" {
		return PaymentEventData{}, errors.New("'amount' is required")
	}
	if err = json.Unmarshal(raw, &result.Amount); err != nil {
		return PaymentEventData{}, fmt.Errorf("'amount' is not a valid amount: %w", err)
	}
	status, err := requiredText(data, "paymentStatus")
	if err != nil {
		return PaymentEventData{}, err
	}
	result.PaymentStatus = PaymentStatus(status)
	return result, nil
}

func readRefundEventData(data map[string]json.RawMessage) (RefundEventData, error) {
	payment, err := readPaymentEventData(data)
	if err != nil {
		return RefundEventData{}, err
	}
	refundID, err := requiredText(data, "refundId")
	if err != nil {
		return RefundEventData{}, err
	}
	status, err := requiredText(data, "refundStatus")
	if err != nil {
		return RefundEventData{}, err
	}
	var partial bool
	if err := json.Unmarshal(data["isPartial"], &partial); err != nil || string(data["isPartial"]) == "null" {
		return RefundEventData{}, errors.New("'isPartial' must be a boolean")
	}
	return RefundEventData{PaymentEventData: payment, RefundID: refundID, RefundStatus: RefundStatus(status), IsPartial: partial}, nil
}

// optionalText reads a member that must be a string when present.
func optionalText(object map[string]json.RawMessage, name string) (*string, error) {
	raw, ok := object[name]
	if !ok || string(raw) == "null" {
		return nil, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("'%s' must be a string", name)
	}
	return &value, nil
}

func requiredText(object map[string]json.RawMessage, name string) (string, error) {
	value, err := optionalText(object, name)
	if err != nil {
		return "", err
	}
	if value == nil || *value == "" {
		return "", fmt.Errorf("'%s' must be a non-empty string", name)
	}
	return *value, nil
}

func requiredObject(object map[string]json.RawMessage, name string) (map[string]json.RawMessage, error) {
	var result map[string]json.RawMessage
	if err := json.Unmarshal(object[name], &result); err != nil || result == nil {
		return nil, fmt.Errorf("'%s' must be a JSON object", name)
	}
	return result, nil
}
