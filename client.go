package pagath

import (
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Environment is the pair of base URLs the client talks to: the payments API and the
// authorization server. Use [Production], [Sandbox] or [CustomEnvironment]; the zero
// value is not an environment.
type Environment struct {
	apiURL  string
	authURL string
}

var (
	// Production is the live Pagath environment.
	Production = Environment{apiURL: "https://api.pagath.cu", authURL: "https://auth.pagath.cu"}
	// Sandbox is the Pagath test environment.
	Sandbox = Environment{apiURL: "https://sandbox.pagath.cu", authURL: "https://auth-sandbox.pagath.cu"}
)

// CustomEnvironment returns an environment with your own base URLs, such as a local
// Pagath. Both must be absolute HTTP or HTTPS URLs; [NewClient] rejects them otherwise.
func CustomEnvironment(apiURL, authURL string) Environment {
	return Environment{apiURL: apiURL, authURL: authURL}
}

// Config configures a [Client].
type Config struct {
	// Environment is required: Production, Sandbox or a CustomEnvironment.
	Environment Environment
	// ClientID is the client id of your connected application. Required unless
	// TokenProvider is set.
	ClientID string
	// ClientSecret is the client secret of your connected application. Required unless
	// TokenProvider is set.
	ClientSecret string
	// Scopes the access token requests; empty requests the scopes of the application.
	Scopes []string
	// HTTPClient sends every request; nil uses [http.DefaultClient]. Its Timeout, if
	// any, applies to each request.
	HTTPClient *http.Client
	// TokenRenewalMargin is how long before it expires the access token is renewed;
	// zero means 30 s and a negative value is a configuration error. A token whose
	// lifetime is shorter than twice the margin is renewed at half its lifetime.
	TokenRenewalMargin time.Duration
	// TokenProvider supplies the access tokens instead of the SDK's own OAuth flow, so
	// ClientID and ClientSecret are not needed. It cannot be combined with
	// TokenRenewalMargin.
	TokenProvider TokenProvider
	// TokenStore shares the access token between the replicas of your application, for
	// example through Redis, so that all of them use one token. It needs ClientID and
	// ClientSecret and cannot be combined with TokenProvider; it can be combined with
	// TokenRenewalMargin. A failure of the store never fails a call: the SDK carries on
	// with its memory and OAuth. There is no distributed lock, so replicas may renew
	// at the same time.
	TokenStore TokenStore
}

// Client is a client of the Pagath payments API v1. It holds your credentials, so use
// it on the server only. It is safe for concurrent use: create one per process.
type Client struct {
	// Orders gives access to payment orders.
	Orders *OrdersService
	// Refunds gives access to refunds.
	Refunds *RefundsService
	// Gateways gives access to the gateways available to your application.
	Gateways *GatewaysService
	// Auth manages the access token.
	Auth *AuthService
}

// NewClient validates the configuration and returns a client. An invalid configuration
// returns an [*Error] with code invalid_argument; NewClient never panics.
func NewClient(config Config) (*Client, error) {
	if config.Environment == (Environment{}) {
		return nil, invalidArgument("Environment is required: use pagath.Production, pagath.Sandbox or pagath.CustomEnvironment.")
	}
	apiURL, err := baseURL(config.Environment.apiURL)
	if err != nil {
		return nil, err
	}
	authURL, err := baseURL(config.Environment.authURL)
	if err != nil {
		return nil, err
	}
	httpClient := config.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	auth := &AuthService{}
	var tokens tokenSource
	if config.TokenProvider != nil {
		if config.TokenRenewalMargin != 0 {
			return nil, invalidArgument("TokenRenewalMargin cannot be combined with TokenProvider: the provider decides when to renew.")
		}
		if config.TokenStore != nil {
			return nil, invalidArgument("TokenStore cannot be combined with TokenProvider: the provider owns the access token.")
		}
		tokens = providerTokens{provider: config.TokenProvider}
	} else {
		if strings.TrimSpace(config.ClientID) == "" {
			return nil, invalidArgument("ClientID is required.")
		}
		if strings.TrimSpace(config.ClientSecret) == "" {
			return nil, invalidArgument("ClientSecret is required.")
		}
		if config.TokenRenewalMargin < 0 {
			return nil, invalidArgument("TokenRenewalMargin cannot be negative.")
		}
		auth.tokens = newOAuthTokens(authURL, config.ClientID, config.ClientSecret, config.Scopes, config.TokenRenewalMargin, config.TokenStore, httpClient)
		tokens = auth.tokens
	}
	api := &transport{baseURL: apiURL, http: httpClient, tokens: tokens}
	return &Client{Orders: &OrdersService{api: api}, Refunds: &RefundsService{api: api}, Gateways: &GatewaysService{api: api}, Auth: auth}, nil
}

// baseURL parses an environment URL, which must be absolute HTTP or HTTPS: a relative
// one would otherwise fail inside a POST and be misreported as an unknown outcome.
func baseURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, invalidArgument("Environment URLs must be absolute HTTP or HTTPS URLs.")
	}
	return parsed, nil
}

func invalidArgument(message string) *Error {
	return &Error{Code: CodeInvalidArgument, message: message}
}
