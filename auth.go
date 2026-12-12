package pagath

import "context"

// AuthService manages the access token of the client.
type AuthService struct {
	tokens *oauthTokens // nil with a TokenProvider
}

// RevokeToken revokes the current access token at the authorization server and
// discards it, even when the revocation fails, so the next call obtains a new one.
// Without a token it does nothing. With a [TokenProvider] it returns an error with
// code invalid_argument, because revocation belongs to your provider.
func (s *AuthService) RevokeToken(ctx context.Context) error {
	if s.tokens == nil {
		return invalidArgument("a TokenProvider owns the access token: revoke it through your provider.")
	}
	return s.tokens.revoke(ctx)
}
