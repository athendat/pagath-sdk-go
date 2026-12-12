package pagath

// Outcome says what a POST that changes state did, as the HTTP status tells.
type Outcome string

// The outcomes of a POST.
const (
	// Created: Pagath executed the operation now (HTTP 201).
	Created Outcome = "created"
	// Existing: an equivalent earlier request had already been executed, and Pagath
	// returns its resource (HTTP 200).
	Existing Outcome = "existing"
	// Accepted: Pagath accepted the operation but has not finished it; follow the
	// resource until it settles (HTTP 202). It is not an error.
	Accepted Outcome = "accepted"
)

// Result is what an operation that changes state returns on success.
type Result[T any] struct {
	// Outcome says whether the resource was created, already existed or is still pending.
	Outcome Outcome
	// Resource is the resource in the answer.
	Resource T
	// Location is the Location header of the answer; empty when it has none.
	Location string
}
