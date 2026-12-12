package pagath

import (
	"context"
	"time"
)

// AccessToken is an access token with the instant it expires.
type AccessToken struct {
	// Value is the token itself.
	Value string
	// ExpiresAt is the instant the authorization server stops accepting the token.
	ExpiresAt time.Time
}

// TokenStore shares the access token between the replicas of your application, for
// example through Redis, so that all of them use one token instead of each requesting
// its own. Set it in [Config.TokenStore].
//
// The SDK keeps the token in memory and reads the store only when it needs a new
// token: it uses the stored token if it is outside the renewal margin, and otherwise
// requests one from OAuth and calls Save. When Pagath rejects a token with HTTP 401,
// the SDK calls Delete with it, reads the store again and retries once; it never
// reuses the rejected token, even if the store still returns it.
//
// A failure of Load, Save or Delete does not fail the call: the SDK carries on with
// its memory and OAuth. There is no distributed lock, so replicas that renew at the
// same time may each obtain and save a token; the last Save wins. All methods must be
// safe for concurrent use.
type TokenStore interface {
	// Load returns the stored token; found is false when the store holds none.
	Load(ctx context.Context) (token AccessToken, found bool, err error)
	// Save stores the token, replacing the one the store holds.
	Save(ctx context.Context, token AccessToken) error
	// Delete is a compare-and-delete: it removes the stored token only if its value is
	// token, and does nothing otherwise. The comparison keeps a replica that discards a
	// rejected token from deleting the newer one another replica has already saved. In
	// Redis, implement it with a script that compares before it deletes.
	Delete(ctx context.Context, token string) error
}
