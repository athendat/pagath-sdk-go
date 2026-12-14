package pagath

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// defaultRenewalMargin is how long before it expires a token is renewed when
// Config.TokenRenewalMargin is zero.
const defaultRenewalMargin = 30 * time.Second

// oauthTokens is the SDK's own token source: the OAuth client-credentials flow with
// HTTP Basic authentication, and a token cached in memory until it enters the renewal
// margin. It is safe for concurrent use: the goroutines that need a token at the same
// time share a single renewal.
type oauthTokens struct {
	authURL      *url.URL
	clientID     string
	clientSecret string
	scopes       []string
	margin       time.Duration
	store        TokenStore // nil without a shared store
	http         *http.Client

	mu     sync.Mutex
	cached string
	// rejected is the last token the API rejected or the caller revoked. A store that
	// still holds it is not trusted for it.
	rejected string
	renewAt  time.Time
	renewal  *renewal
}

// renewal is the token request in flight, shared by every call that waits for it. It
// runs with its own context, detached from the call that started it, and is cancelled
// only when the last waiting call leaves before it ends.
type renewal struct {
	done    chan struct{} // closed when token and err are set
	token   string
	err     error
	waiters int // calls waiting for done; guarded by oauthTokens.mu
	cancel  context.CancelFunc
}

func newOAuthTokens(authURL *url.URL, clientID, clientSecret string, scopes []string, margin time.Duration, store TokenStore, httpClient *http.Client) *oauthTokens {
	if margin == 0 {
		margin = defaultRenewalMargin
	}
	return &oauthTokens{authURL: authURL, clientID: clientID, clientSecret: clientSecret, scopes: scopes, margin: margin, store: store, http: httpClient}
}

// token returns the cached token while it is outside the renewal margin. Otherwise it
// joins the renewal in flight, or starts one, and waits for it with the caller's
// context: a caller that gives up leaves the renewal running for the others.
func (o *oauthTokens) token(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	o.mu.Lock()
	if o.cached != "" && time.Now().Before(o.renewAt) {
		defer o.mu.Unlock()
		return o.cached, nil
	}
	current := o.renewal
	if current == nil {
		renewalCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		current = &renewal{done: make(chan struct{}), cancel: cancel}
		o.renewal = current
		go o.renew(renewalCtx, current)
	}
	current.waiters++
	o.mu.Unlock()
	defer o.leave(current)
	select {
	case <-current.done:
		return current.token, current.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// leave stops waiting for the renewal; the last caller to leave a renewal that has not
// ended cancels it, since nobody needs its token any more.
func (o *oauthTokens) leave(current *renewal) {
	o.mu.Lock()
	defer o.mu.Unlock()
	current.waiters--
	if current.waiters == 0 && o.renewal == current {
		o.renewal = nil
		current.cancel()
	}
}

// renew runs a shared renewal and hands its result, success or failure, to every call
// waiting for it. A failure is not cached: the next call starts another renewal.
func (o *oauthTokens) renew(ctx context.Context, current *renewal) {
	defer current.cancel()
	value, renewAt, err := o.acquire(ctx)
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.renewal == current {
		o.renewal = nil
		if err == nil {
			o.cached, o.renewAt = value, renewAt
		}
	}
	current.token, current.err = value, err
	close(current.done)
}

// acquire obtains a token and the instant to renew it. It runs inside the shared
// renewal, so the token store is read and written here, once per renewal and never per
// request: a stored token outside the renewal margin is used as it is; otherwise OAuth
// issues a new one and it is saved. Store failures are ignored, but the cancellation of
// the context is not.
func (o *oauthTokens) acquire(ctx context.Context) (string, time.Time, error) {
	if o.store != nil {
		stored, found, err := o.loadStored(ctx)
		if err != nil {
			return "", time.Time{}, err
		}
		if found {
			return stored.Value, stored.ExpiresAt.Add(-o.margin), nil
		}
	}
	value, lifetime, err := o.request(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	issuedAt := time.Now()
	if o.store != nil {
		if err := o.guardStore(ctx, o.store.Save(ctx, AccessToken{Value: value, ExpiresAt: issuedAt.Add(lifetime)})); err != nil {
			return "", time.Time{}, err
		}
	}
	return value, issuedAt.Add(lifetime - o.renewalMargin(lifetime)), nil
}

// loadStored returns the stored token when it is usable: present, outside the renewal
// margin and not the one the API rejected.
func (o *oauthTokens) loadStored(ctx context.Context) (AccessToken, bool, error) {
	stored, found, err := o.store.Load(ctx)
	if err := o.guardStore(ctx, err); err != nil {
		return AccessToken{}, false, err
	}
	if err != nil || !found || strings.TrimSpace(stored.Value) == "" {
		return AccessToken{}, false, nil
	}
	o.mu.Lock()
	rejected := o.rejected
	o.mu.Unlock()
	if stored.Value == rejected || !time.Now().Before(stored.ExpiresAt.Add(-o.margin)) {
		return AccessToken{}, false, nil
	}
	return stored, true, nil
}

// guardStore turns a store failure into nothing, except that the cancellation of ctx
// is returned as a cancelled error.
func (o *oauthTokens) guardStore(ctx context.Context, failure error) error {
	if failure == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return cancelled(err)
	}
	return nil
}

// renewalMargin is the configured margin, or half the lifetime when that is shorter.
func (o *oauthTokens) renewalMargin(lifetime time.Duration) time.Duration {
	return min(o.margin, lifetime/2)
}

// invalidate discards a token the API rejected: it leaves the memory, it is remembered
// as rejected so a store that still holds it is not trusted for it, and it is deleted
// from the store.
func (o *oauthTokens) invalidate(ctx context.Context, token string) error {
	o.mu.Lock()
	o.rejected = token
	if o.cached == token {
		o.cached = ""
	}
	o.mu.Unlock()
	if o.store == nil {
		return nil
	}
	return o.guardStore(ctx, o.store.Delete(ctx, token))
}

// revoke revokes the cached token at /oauth/revoke (RFC 7009) and discards it even
// when the revocation fails. Without a cached token it does nothing.
func (o *oauthTokens) revoke(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return cancelled(err)
	}
	o.mu.Lock()
	token := o.cached
	o.mu.Unlock()
	if token == "" {
		return nil
	}
	// The token is discarded even when ctx ends during the revocation.
	defer o.invalidate(context.WithoutCancel(ctx), token)
	_, err := o.post(ctx, "/oauth/revoke", url.Values{"token": {token}, "token_type_hint": {"access_token"}})
	return err
}

// request obtains a token from /oauth/token and returns it with its lifetime.
func (o *oauthTokens) request(ctx context.Context) (string, time.Duration, error) {
	form := url.Values{"grant_type": {"client_credentials"}}
	if len(o.scopes) > 0 {
		form.Set("scope", strings.Join(o.scopes, " "))
	}
	body, err := o.post(ctx, "/oauth/token", form)
	if err != nil {
		return "", 0, err
	}
	var issued struct {
		AccessToken any `json:"access_token"`
		ExpiresIn   any `json:"expires_in"`
	}
	_ = json.Unmarshal(body, &issued)
	value, _ := issued.AccessToken.(string)
	seconds, isNumber := issued.ExpiresIn.(float64)
	if strings.TrimSpace(value) == "" || !isNumber || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return "", 0, &Error{Code: CodeTransport, message: "the access token could not be obtained: the authorization server returned an unreadable access token."}
	}
	return value, time.Duration(max(0, seconds) * float64(time.Second)), nil
}

// post sends a form to the authorization server and returns the body of a 2xx answer.
// A 4xx answer is authentication, with the OAuth error (RFC 6749 §5.2, RFC 7009); a 5xx is transport:
// the server failed, the credentials were not judged.
func (o *oauthTokens) post(ctx context.Context, path string, form url.Values) ([]byte, error) {
	target, err := o.authURL.Parse(path)
	if err != nil {
		return nil, invalidArgument(fmt.Sprintf("the OAuth URL could not be built: %v", err))
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, invalidArgument(fmt.Sprintf("the OAuth request could not be built: %v", err))
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.SetBasicAuth(o.clientID, o.clientSecret)
	response, err := o.http.Do(request)
	if err != nil {
		return nil, oauthFailure(ctx, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, oauthFailure(ctx, err)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return nil, oauthError(response, body)
	}
	return body, nil
}

func oauthFailure(ctx context.Context, cause error) *Error {
	if err := ctx.Err(); err != nil {
		return cancelled(err)
	}
	return &Error{Code: CodeTransport, message: "the OAuth request could not be completed: " + cause.Error(), cause: cause}
}

func cancelled(cause error) *Error {
	return &Error{Code: CodeCancelled, message: "the call was cancelled: " + cause.Error(), cause: cause}
}

// oauthError reads an OAuth error answer, { error, error_description } as JSON.
func oauthError(response *http.Response, body []byte) *Error {
	problem := &Problem{}
	if kind := mediaType(response.Header); kind == "application/json" || strings.HasSuffix(kind, "+json") {
		var wire struct {
			Error       any `json:"error"`
			Description any `json:"error_description"`
		}
		if json.Unmarshal(body, &wire) == nil {
			problem.Code, problem.Detail = stringOf(wire.Error), stringOf(wire.Description)
		}
	}
	message := fmt.Sprintf("the authorization server returned HTTP %d", response.StatusCode)
	if problem.Code != "" {
		message += " (" + problem.Code + ")"
	}
	if problem.Detail != "" {
		message += ": " + problem.Detail
	}
	code := CodeAuthentication
	if response.StatusCode >= 500 {
		// A server failure (an outage, a proxy's 502 or 522) says nothing about the credentials.
		code = CodeTransport
	}
	return &Error{Code: code, Status: response.StatusCode, Problem: problem, message: message + "."}
}
