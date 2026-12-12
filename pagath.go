// Package pagath is the Go SDK for the Pagath payments API v1.
//
// Create one [Client] per process with [NewClient] and use it from any number of
// goroutines. The client obtains and renews its OAuth access token by itself.
// Every operation takes a [context.Context], which is the only way to cancel it
// or give it a deadline.
//
// Every error the SDK returns is a [*Error]. Check its kind with [errors.Is] and
// the sentinels ([ErrNotFound], [ErrTransport], ...), and read its details with
// [errors.As].
package pagath
