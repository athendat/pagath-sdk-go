package pagath_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/athendat/pagath-sdk-go"
)

// fixedToken is a TokenProvider that always returns the same token.
type fixedToken string

func (f fixedToken) Token(context.Context) (string, error)         { return string(f), nil }
func (f fixedToken) InvalidateToken(context.Context, string) error { return nil }

func TestNewClientWithProviderNeedsNoCredentials(t *testing.T) {
	client, err := pagath.NewClient(pagath.Config{Environment: pagath.Sandbox, TokenProvider: fixedToken("t")})
	if err != nil || client == nil {
		t.Fatalf("NewClient: %v", err)
	}
}

func TestNewClientRejectsInvalidConfiguration(t *testing.T) {
	cases := map[string]pagath.Config{
		"no environment":          {ClientID: "id", ClientSecret: "secret"},
		"no client id":            {Environment: pagath.Sandbox, ClientSecret: "secret"},
		"no client secret":        {Environment: pagath.Sandbox, ClientID: "id"},
		"blank client id":         {Environment: pagath.Sandbox, ClientID: "  ", ClientSecret: "secret"},
		"relative api url":        {Environment: pagath.CustomEnvironment("/api", "https://auth.example"), ClientID: "id", ClientSecret: "secret"},
		"relative auth url":       {Environment: pagath.CustomEnvironment("https://api.example", "auth.example"), ClientID: "id", ClientSecret: "secret"},
		"non-http api url":        {Environment: pagath.CustomEnvironment("ftp://api.example", "https://auth.example"), ClientID: "id", ClientSecret: "secret"},
		"unparseable auth url":    {Environment: pagath.CustomEnvironment("https://api.example", "https://auth example:x"), ClientID: "id", ClientSecret: "secret"},
		"zero custom environment": {Environment: pagath.Environment{}, ClientID: "id", ClientSecret: "secret"},
		"negative renewal margin": {Environment: pagath.Sandbox, ClientID: "id", ClientSecret: "secret", TokenRenewalMargin: -time.Second},
		"provider with margin":    {Environment: pagath.Sandbox, TokenProvider: fixedToken("t"), TokenRenewalMargin: time.Minute},
	}
	for name, config := range cases {
		t.Run(name, func(t *testing.T) {
			client, err := pagath.NewClient(config)
			if client != nil {
				t.Fatal("NewClient returned a client for an invalid configuration")
			}
			if !errors.Is(err, pagath.ErrInvalidArgument) {
				t.Fatalf("got %v, want an invalid_argument error", err)
			}
		})
	}
}

func TestNewClientAcceptsNamedAndCustomEnvironments(t *testing.T) {
	for name, environment := range map[string]pagath.Environment{
		"production": pagath.Production,
		"sandbox":    pagath.Sandbox,
		"custom":     pagath.CustomEnvironment("http://localhost:8080", "https://auth.example/base"),
	} {
		t.Run(name, func(t *testing.T) {
			client, err := pagath.NewClient(pagath.Config{Environment: environment, ClientID: "id", ClientSecret: "secret"})
			if err != nil || client == nil || client.Orders == nil {
				t.Fatalf("NewClient: %v", err)
			}
		})
	}
}
