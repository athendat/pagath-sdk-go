package pagath

import (
	"context"
	"strings"
)

// TokenProvider supplies the access tokens when your application must not hold the
// client secret, for example when a central token service or a vault issues them. Set
// it in [Config.TokenProvider] instead of ClientID and ClientSecret.
//
// The SDK calls Token before every request. When Pagath rejects a token with HTTP 401,
// it calls InvalidateToken with that token and then Token again before its single
// retry, so the provider decides when to renew. Both methods must be safe for
// concurrent use. A test can use a provider that returns a fixed token.
type TokenProvider interface {
	// Token returns a valid access token.
	Token(ctx context.Context) (string, error)
	// InvalidateToken is called with a token Pagath rejected, so the provider can
	// discard it before the next call to Token.
	InvalidateToken(ctx context.Context, token string) error
}

// providerTokens adapts the integrator's TokenProvider to the transport. An error the
// provider returns that is not an [*Error] reaches the caller as transport, wrapped.
type providerTokens struct {
	provider TokenProvider
}

func (p providerTokens) token(ctx context.Context) (string, error) {
	token, err := p.provider.Token(ctx)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(token) == "" {
		return "", &Error{Code: CodeTransport, message: "the access token could not be obtained: the TokenProvider returned an empty token."}
	}
	return token, nil
}

func (p providerTokens) invalidate(ctx context.Context, token string) error {
	return p.provider.InvalidateToken(ctx, token)
}
