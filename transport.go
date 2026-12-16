package pagath

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

// tokenSource is how the transport obtains the access token and discards one the API
// rejected. The transport depends only on it, so the token can come from the SDK's own
// OAuth flow, a shared renewal, a store or the integrator's provider without changing
// the services. An error that is not an [*Error], such as one from the integrator's
// provider, reaches the caller as transport.
type tokenSource interface {
	token(ctx context.Context) (string, error)
	invalidate(ctx context.Context, token string) error
}

// transport sends API requests: it adds the token, retries once on 401 and classifies
// the response. It is the only place that decides what a Pagath response means.
type transport struct {
	baseURL *url.URL
	http    *http.Client
	tokens  tokenSource
}

// call is what is being sent: a query (op nil), or a POST that may change state.
type call struct {
	path string
	body []byte
	op   *operation
}

// answer is a successful (2xx) response.
type answer struct {
	status   int
	location string
	body     []byte
}

// get sends a query and reads the resource of its answer.
func get[T any](ctx context.Context, api *transport, path string, read func([]byte) (*T, error)) (*T, error) {
	c := call{path: path}
	answer, err := api.send(ctx, c)
	if err != nil {
		return nil, err
	}
	resource, err := read(answer.body)
	if err != nil {
		return nil, c.unreadable(err)
	}
	return resource, nil
}

// post sends a POST that may change state and reads the resource of its answer. The
// outcome comes from the status; the operations table decides everything else.
func post[T any](ctx context.Context, api *transport, path string, body []byte, op *operation, read func([]byte) (*T, error)) (*Result[T], error) {
	c := call{path: path, body: body, op: op}
	answer, err := api.send(ctx, c)
	if err != nil {
		return nil, err
	}
	outcome, ok := outcomes[answer.status]
	if !ok {
		return nil, c.unreadable(fmt.Errorf("unexpected success status %d", answer.status))
	}
	resource, err := read(answer.body)
	if err != nil {
		return nil, c.unreadable(err)
	}
	return &Result[T]{Outcome: outcome, Resource: *resource, Location: answer.location}, nil
}

// outcomes maps the success statuses of a POST to their outcome.
var outcomes = map[int]Outcome{http.StatusCreated: Created, http.StatusOK: Existing, http.StatusAccepted: Accepted}

// send sends the call with the access token. A 401 invalidates only the rejected token
// and is retried once; nothing else is retried.
func (t *transport) send(ctx context.Context, c call) (*answer, error) {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, c.cancelled(err)
		}
		token, err := t.tokens.token(ctx)
		if err != nil {
			return nil, c.tokenFailure(ctx, err)
		}
		answer, err := t.exchange(ctx, c, token)
		var failure *Error
		if errors.As(err, &failure) && failure.Code == CodeAuthentication && failure.Status == http.StatusUnauthorized {
			if err := t.tokens.invalidate(ctx, token); err != nil {
				return nil, c.tokenFailure(ctx, err)
			}
			if attempt == 0 {
				continue
			}
		}
		return answer, err
	}
}

func (t *transport) exchange(ctx context.Context, c call, token string) (*answer, error) {
	method := http.MethodGet
	var body io.Reader
	if c.op != nil {
		method = http.MethodPost
	}
	if c.body != nil {
		body = bytes.NewReader(c.body)
	}
	target, err := t.baseURL.Parse(c.path)
	if err != nil {
		return nil, invalidArgument(fmt.Sprintf("the request path could not be built: %v", err))
	}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, invalidArgument(fmt.Sprintf("the request could not be built: %v", err))
	}
	request.Header.Set("Authorization", "Bearer "+token)
	if c.body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.op != nil && c.op.entry().sendsIdempotencyKey {
		request.Header.Set("Idempotency-Key", c.op.target.IdempotencyKey)
	}
	response, err := t.http.Do(request)
	if err != nil {
		return nil, c.requestFailure(ctx, err)
	}
	defer response.Body.Close()
	return c.classify(ctx, response)
}

// classify turns a response into an answer or an error.
func (c call) classify(ctx context.Context, response *http.Response) (*answer, error) {
	if version := response.Header.Values("API-Version"); len(version) > 0 && version[0] != "v1" {
		return nil, c.newError(&Error{Code: CodeUnsupportedAPIVersion, Status: response.StatusCode,
			message: fmt.Sprintf("unsupported Pagath API version '%s'; expected v1.%s", version[0], c.mayHaveExecuted())})
	}
	if c.op != nil && response.StatusCode == http.StatusGatewayTimeout {
		return nil, c.outcomeUnknown(response.StatusCode, nil)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, c.requestFailure(ctx, err)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return nil, c.apiError(response, body)
	}
	return &answer{status: response.StatusCode, location: response.Header.Get("Location"), body: body}, nil
}

// errorTable maps an HTTP error status, plus the Problem Details code where it matters,
// to the error code. The first match wins; no match is api_error.
var errorTable = []struct {
	status  int
	problem string
	code    ErrorCode
}{
	{http.StatusUnauthorized, "", CodeAuthentication},
	{http.StatusForbidden, "", CodeForbidden},
	{http.StatusNotFound, "", CodeNotFound},
	{http.StatusConflict, "", CodeConflict},
	{http.StatusUnprocessableEntity, "operation_not_supported", CodeOperationNotSupported},
	{http.StatusUnprocessableEntity, "gateway_rejected", CodeGatewayRejected},
	{http.StatusUnprocessableEntity, "validation_error", CodeValidation},
	{http.StatusUnprocessableEntity, "currency_required", CodeValidation},
	{http.StatusUnprocessableEntity, "currency_not_available", CodeValidation},
	{http.StatusBadGateway, "", CodeGatewayRejected},
	{http.StatusServiceUnavailable, "reservation_cleanup_pending", CodeReservationCleanupPending},
}

func (c call) apiError(response *http.Response, body []byte) error {
	problem := readProblem(response.Header, body)
	failure := &Error{Code: CodeAPIError, Status: response.StatusCode, Problem: problem, message: problemMessage(response.StatusCode, problem)}
	for _, row := range errorTable {
		if row.status == response.StatusCode && (row.problem == "" || row.problem == problem.Code) {
			failure.Code = row.code
			break
		}
	}
	if c.op != nil && c.op.entry().unavailableIsUncertain && failure.Code == CodeAPIError &&
		response.StatusCode == http.StatusServiceUnavailable && problem.Code == "service_unavailable" {
		return c.outcomeUnknown(response.StatusCode, failure)
	}
	return failure
}

func problemMessage(status int, problem *Problem) string {
	switch {
	case problem.Detail != "":
		return problem.Detail
	case problem.Title != "":
		return problem.Title
	default:
		return fmt.Sprintf("Pagath API returned HTTP %d.", status)
	}
}

// readProblem reads Problem Details; a malformed or absent one still preserves the status.
func readProblem(header http.Header, body []byte) *Problem {
	problem := &Problem{}
	if mediaType(header) != "application/problem+json" {
		return problem
	}
	var wire struct {
		Code     any               `json:"code"`
		Type     any               `json:"type"`
		Title    any               `json:"title"`
		Detail   any               `json:"detail"`
		Errors   []json.RawMessage `json:"errors"`
		Resource json.RawMessage   `json:"resource"`
	}
	if json.Unmarshal(body, &wire) != nil {
		return problem
	}
	problem.Code, problem.Type, problem.Title, problem.Detail = stringOf(wire.Code), stringOf(wire.Type), stringOf(wire.Title), stringOf(wire.Detail)
	problem.Resource = wire.Resource
	for _, raw := range wire.Errors {
		var item map[string]any
		if json.Unmarshal(raw, &item) == nil && item != nil {
			problem.Errors = append(problem.Errors, FieldError{Code: stringOf(item["code"]), Pointer: stringOf(item["pointer"]), Detail: stringOf(item["detail"])})
		}
	}
	return problem
}

func stringOf(value any) string {
	text, _ := value.(string)
	return text
}

// mediaType is the lower-case media type of the Content-Type, without parameters.
func mediaType(header http.Header) string {
	parsed, _, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		return ""
	}
	return parsed
}

// newError adds the operation and its recovery identity to an error of this call.
func (c call) newError(failure *Error) *Error {
	if c.op != nil {
		failure.Operation = c.op.name
		failure.Recovery = c.op.recovery()
	}
	return failure
}

func (c call) cancelled(cause error) *Error {
	return c.newError(cancelled(cause))
}

// outcomeUnknown is the error of a POST whose outcome is unknown. status is the HTTP
// status of the answer that makes it unknown, or 0 when no answer was read.
func (c call) outcomeUnknown(status int, cause error) *Error {
	return c.newError(&Error{Code: CodeOutcomeUnknown, Status: status, cause: cause,
		message: fmt.Sprintf("the outcome of %s is unknown: Pagath may have executed it. %s", c.op.name, c.op.recoveryAdvice())})
}

func (c call) unreadable(cause error) *Error {
	message := "Pagath returned a resource that could not be read. Query it again with the same id or reference; if it keeps failing, the SDK may be outdated."
	if c.op != nil {
		message = fmt.Sprintf("Pagath executed %s, but the resource in its answer could not be read. %s Do not repeat the POST.", c.op.name, c.op.recoveryAdvice())
	}
	return c.newError(&Error{Code: CodeUnreadableResource, message: message, cause: cause})
}

// mayHaveExecuted completes a message about a POST that reached Pagath.
func (c call) mayHaveExecuted() string {
	if c.op == nil {
		return ""
	}
	return " The POST may have been executed. " + c.op.recoveryAdvice()
}

// requestFailure classifies a request that failed after it may have reached Pagath:
// the caller's cancellation, an unknown outcome for a POST, or a transport failure.
func (c call) requestFailure(ctx context.Context, cause error) *Error {
	if err := ctx.Err(); err != nil {
		return c.cancelled(err)
	}
	if c.op != nil {
		return c.outcomeUnknown(0, cause)
	}
	return &Error{Code: CodeTransport, message: "the Pagath request could not be completed: " + cause.Error(), cause: cause}
}

// tokenFailure classifies a failure to obtain the token, which never reaches the API
// and so is never an unknown outcome.
func (c call) tokenFailure(ctx context.Context, cause error) *Error {
	if err := ctx.Err(); err != nil {
		return c.cancelled(err)
	}
	var failure *Error
	if errors.As(cause, &failure) {
		return failure
	}
	return &Error{Code: CodeTransport, message: "the access token could not be obtained: " + cause.Error(), cause: cause}
}

// escapeSegment escapes a path segment as RFC 3986 requires of data: every byte but
// the unreserved characters, like the .NET and TypeScript SDKs.
func escapeSegment(value string) string {
	const hex = "0123456789ABCDEF"
	var escaped strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		if 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~' {
			escaped.WriteByte(c)
		} else {
			escaped.WriteByte('%')
			escaped.WriteByte(hex[c>>4])
			escaped.WriteByte(hex[c&15])
		}
	}
	return escaped.String()
}
