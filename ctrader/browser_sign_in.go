package ctrader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	pb "github.com/MetaRPC/GoCTrader/package"
	"google.golang.org/grpc/codes"
)

// CTraderSignIn is a started browser sign-in. Open AuthorizeURL in the account owner's browser. Keep both values private.
type CTraderSignIn struct {
	AuthorizeURL string
	State        string
}

// String hides the values, so that a log line never holds them.
func (s CTraderSignIn) String() string { return "CTraderSignIn(hidden)" }

// GoString is String, for %#v.
func (s CTraderSignIn) GoString() string { return s.String() }

// LogValue is String, for log/slog.
func (s CTraderSignIn) LogValue() slog.Value { return slog.StringValue(s.String()) }

// MarshalJSON hides the values too, because loggers use it. To keep a sign-in, save its two fields yourself.
func (s CTraderSignIn) MarshalJSON() ([]byte, error) { return json.Marshal(s.String()) }

// BeginBrowserSignIn starts a browser sign-in. Open AuthorizeURL in the browser of the person who owns the account, then call
// CompleteBrowserSignIn. Never send the address to somebody else.
func (a *CTraderAccount) BeginBrowserSignIn(ctx context.Context) (*CTraderSignIn, error) {
	var reply struct{ AuthorizeURL, State string }
	if _, err := a.rest(ctx, http.MethodPost, "/OAuth/Begin", map[string]string{"returnUrl": "https://mrpc.pro/my"}, &reply); err != nil {
		return nil, err
	}
	if reply.AuthorizeURL == "" || reply.State == "" {
		return nil, badResponse()
	}
	return &CTraderSignIn{AuthorizeURL: reply.AuthorizeURL, State: reply.State}, nil
}

// CompleteBrowserSignIn waits until the person finished the browser sign-in, for at most the given time (0 means 10 minutes).
// It fills GrantID and Accounts. Show the accounts to the person and let them choose one before connecting.
//
// It goes on when the network or the service fails for a moment. When the time is over the error has the code OAUTH_PENDING (or the one
// of the last failure), and the call may be repeated with the same sign-in.
func (a *CTraderAccount) CompleteBrowserSignIn(ctx context.Context, signIn *CTraderSignIn, timeout time.Duration) ([]*pb.ProviderAccount, error) {
	if signIn == nil || signIn.State == "" {
		return nil, invalid("the sign-in is empty")
	}
	if timeout < 0 || timeout > 24*time.Hour {
		return nil, invalid("the timeout must be between 0 and 24 hours")
	}
	if timeout == 0 {
		timeout = 10 * time.Minute
	}
	var reply struct {
		GrantID  string
		Accounts []struct {
			AccountID, AccountNumber, Name, Currency string
			Live                                     bool
		}
	}
	limited, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var last error = &APIError{Code: "OAUTH_PENDING", StatusCode: codes.Unknown, Message: "the sign-in is not finished yet"}
	for {
		status, err := a.rest(limited, http.MethodGet, "/OAuth/Result?state="+url.QueryEscape(signIn.State), nil, &reply)
		if err == nil {
			break
		}
		if limited.Err() == nil {
			last = err
			if !signInGoesOn(status, err) {
				return nil, err
			}
			err = a.pause(limited, a.pollInterval)
		}
		if err != nil {
			if stop := a.ready(ctx); stop != nil {
				return nil, stop
			}
			return nil, last // the time is over
		}
	}
	if reply.GrantID == "" {
		return nil, badResponse()
	}
	var accounts []*pb.ProviderAccount
	for _, found := range reply.Accounts {
		accounts = append(accounts, &pb.ProviderAccount{AccountId: found.AccountID, AccountNumber: found.AccountNumber, Name: found.Name,
			Currency: found.Currency, Live: found.Live})
	}
	a.signedIn(reply.GrantID, accounts)
	return a.Accounts(), nil
}

// signInGoesOn says whether to ask again after this answer. status is 0 when there was no answer.
func signInGoesOn(status int, err error) bool {
	var refused *APIError
	if !errors.As(err, &refused) {
		return false
	}
	if strings.HasPrefix(refused.Code, "OAUTH_") {
		return refused.Code == "OAUTH_PENDING" || refused.Code == "OAUTH_RATE_LIMITED"
	}
	switch status {
	case 0, http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return refused.StatusCode == codes.Unavailable || status != 0
	}
	return false
}

func newRESTClient(timeout time.Duration) *http.Client {
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment, TLSHandshakeTimeout: 10 * time.Second, ForceAttemptHTTP2: true}
	if usual, plain := http.DefaultTransport.(*http.Transport); plain { // a program may have replaced it with something else
		transport = usual.Clone()
	}
	transport.DisableKeepAlives = true // a fresh connection each time, so that net/http never repeats a request by itself
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		// The API key must not follow a redirect to another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (a *CTraderAccount) rest(ctx context.Context, method, path string, body, reply any) (status int, err error) {
	if err := a.ready(ctx); err != nil {
		return 0, err
	}
	var content io.Reader
	if body != nil {
		text, err := json.Marshal(body)
		if err != nil {
			return 0, invalid("%v", err)
		}
		content = bytes.NewReader(text)
	}
	request, err := http.NewRequestWithContext(ctx, method, a.restBase+path, content)
	if err != nil {
		return 0, invalid("the sign-in address is not valid")
	}
	request.Header.Set("APIKey", a.apiKey)
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := a.restClient.Do(request)
	if err != nil {
		return 0, a.restFailed(ctx, err)
	}
	defer response.Body.Close()
	text, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return 0, a.restFailed(ctx, err)
	}
	if response.StatusCode/100 == 2 {
		if json.Unmarshal(text, reply) != nil {
			return response.StatusCode, badResponse()
		}
		return response.StatusCode, nil
	}
	var refused struct {
		Error struct{ Reason, Message string }
	}
	_ = json.Unmarshal(text, &refused) // an answer that is not JSON has no reason
	code, message := refused.Error.Reason, refused.Error.Message
	if code == "" {
		code = fmt.Sprintf("HTTP_%d", response.StatusCode)
	}
	return response.StatusCode, &APIError{Code: code, StatusCode: codes.Unknown, Message: message}
}

// restFailed leaves out the address, which holds the state of the sign-in.
func (a *CTraderAccount) restFailed(ctx context.Context, err error) error {
	if stop := a.ready(ctx); stop != nil {
		return stop
	}
	var withAddress *url.Error
	if errors.As(err, &withAddress) {
		err = withAddress.Err
	}
	return &APIError{Code: "UNAVAILABLE", StatusCode: codes.Unavailable, Message: "the service could not be reached", Cause: err}
}

func badResponse() *APIError {
	return &APIError{Code: "BAD_RESPONSE", StatusCode: codes.Unknown, Message: "the sign-in answer could not be read"}
}
