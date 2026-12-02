package ctrader_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MetaRPC/GoCTrader/ctrader"
)

type answer struct {
	status int
	body   string
}

var pending = answer{422, `{"error":{"reason":"OAUTH_PENDING","message":"wait"}}`}

// calls notes what a fake server saw. A request that the client gave up can still be running.
type calls struct {
	mu   sync.Mutex
	seen []string
}

func (c *calls) all() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.seen)
}

// rest answers the sign-in calls one after another and notes what it saw.
func rest(e *env, answers ...answer) *calls {
	seen := &calls{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen.mu.Lock()
		defer seen.mu.Unlock()
		seen.seen = append(seen.seen, fmt.Sprintf("%s %s %s %s%s", r.Method, r.RequestURI, r.Header.Get("APIKey"), r.Header.Get("Content-Type"), body))
		next := answers[0]
		if len(answers) > 1 {
			answers = answers[1:]
		}
		w.WriteHeader(next.status)
		_, _ = io.WriteString(w, next.body)
	}))
	e.t.Cleanup(server.Close)
	e.account.UseREST(server.URL)
	return seen
}

func TestBrowserSignInWaitsForThePersonAndReturnsTheAccounts(t *testing.T) {
	e := start(t)
	seen := rest(e, answer{200, `{"authorizeUrl":"https://id.example/x","state":"s 1"}`}, pending,
		answer{200, `{"grantId":"g9","accounts":[{"accountId":"5","accountNumber":"77","name":"B","currency":"EUR","live":false},{"accountId":"6","live":true}]}`})
	signIn, err := e.account.BeginBrowserSignIn(e.ctx)
	ok(t, err)
	same(t, "https://id.example/x", signIn.AuthorizeURL)
	for _, form := range []string{"%v", "%+v", "%#v"} {
		text := fmt.Sprintf(form, signIn)
		same(t, false, strings.Contains(text, "s 1") || strings.Contains(text, "id.example"), text)
	}
	accounts, err := e.account.CompleteBrowserSignIn(e.ctx, signIn, time.Minute)
	ok(t, err)
	same(t, 2, len(accounts))
	same(t, "5 77 B EUR", accounts[0].AccountId+" "+accounts[0].AccountNumber+" "+accounts[0].Name+" "+accounts[0].Currency)
	same(t, true, !accounts[0].Live && accounts[1].Live)
	same(t, "g9", e.account.GrantID())
	same(t, 2, len(e.account.Accounts()))
	same(t, strings.Join([]string{
		`POST /OAuth/Begin key-1 application/json{"returnUrl":"https://mrpc.pro/my"}`,
		"GET /OAuth/Result?state=s+1 key-1 ", "GET /OAuth/Result?state=s+1 key-1 "}, "\n"), strings.Join(seen.all(), "\n"))
}

func TestARefusedBrowserSignInKeepsTheReason(t *testing.T) {
	e := start(t)
	rest(e, answer{400, `{"error":{"reason":"OAUTH_ACCESS_DENIED","message":"no"}}`}, answer{503, `{"error":{"reason":"OAUTH_NOT_CONFIGURED"}}`},
		answer{422, `{"error":{"reason":"OAUTH_STATE_EXPIRED"}}`}, answer{401, `{"error":{"reason":"API_KEY_INVALID"}}`}, answer{500, "<html>"}, answer{200, "<html>"}, answer{200, "{}"})
	for _, code := range []string{"OAUTH_ACCESS_DENIED", "OAUTH_NOT_CONFIGURED", "OAUTH_STATE_EXPIRED", "API_KEY_INVALID", "HTTP_500", "BAD_RESPONSE", "BAD_RESPONSE"} {
		_, err := e.account.CompleteBrowserSignIn(e.ctx, &ctrader.CTraderSignIn{State: "s"}, time.Minute)
		same(t, code, refused(t, err).Code)
	}
	_, err := e.account.BeginBrowserSignIn(e.ctx)
	same(t, "BAD_RESPONSE", refused(t, err).Code)
	same(t, "", e.account.GrantID())
	_, err = e.account.CompleteBrowserSignIn(e.ctx, &ctrader.CTraderSignIn{}, time.Minute)
	notSent(t, err)
	_, err = e.account.CompleteBrowserSignIn(e.ctx, &ctrader.CTraderSignIn{State: "s"}, -1)
	notSent(t, err)
}

func TestBrowserSignInGoesOnThroughShortFailures(t *testing.T) {
	e := start(t)
	done := answer{200, `{"grantId":"g9","accounts":[]}`}
	seen := rest(e, pending, answer{429, "slow down"}, answer{429, `{"error":{"reason":"OAUTH_RATE_LIMITED"}}`}, answer{502, "<html>"},
		answer{503, `{"error":{"reason":"SERVICE_STARTING"}}`}, answer{504, ""}, done)
	_, err := e.account.CompleteBrowserSignIn(e.ctx, &ctrader.CTraderSignIn{State: "s"}, 0)
	ok(t, err)
	same(t, 7, len(seen.all()))
	same(t, "g9", e.account.GrantID())

	// A connection that breaks, and an answer that does not come.
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			panic(http.ErrAbortHandler)
		}
		_, _ = io.WriteString(w, done.body)
	}))
	defer server.Close()
	e.account.UseREST(server.URL)
	_, err = e.account.CompleteBrowserSignIn(e.ctx, &ctrader.CTraderSignIn{State: "s"}, time.Minute)
	ok(t, err)
	same(t, int32(2), calls.Load())
}

func TestBrowserSignInGivesUpAfterTheTimeLimit(t *testing.T) {
	e := start(t)
	seen := rest(e, pending)
	began := time.Now()
	signIn := &ctrader.CTraderSignIn{State: "s"}
	_, err := e.account.CompleteBrowserSignIn(e.ctx, signIn, 200*time.Millisecond)
	same(t, "OAUTH_PENDING", refused(t, err).Code)
	same(t, true, len(seen.all()) > 1 && time.Since(began) < 2*time.Second)
	ctx, cancel := context.WithTimeout(e.ctx, 100*time.Millisecond)
	defer cancel()
	_, err = e.account.CompleteBrowserSignIn(ctx, signIn, time.Minute)
	same(t, true, errors.Is(err, context.DeadlineExceeded))
	hanging := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer hanging.Close()
	e.account.UseREST(hanging.URL)
	began = time.Now()
	_, err = e.account.CompleteBrowserSignIn(e.ctx, signIn, 200*time.Millisecond)
	same(t, "OAUTH_PENDING", refused(t, err).Code)
	same(t, true, time.Since(began) < 2*time.Second, "a service that does not answer does not make it longer")
	stalling := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = io.WriteString(w, "{")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer stalling.Close()
	e.account.UseREST(stalling.URL)
	began = time.Now()
	_, err = e.account.CompleteBrowserSignIn(e.ctx, signIn, 200*time.Millisecond)
	same(t, "OAUTH_PENDING", refused(t, err).Code)
	same(t, true, time.Since(began) < 2*time.Second, "the limit covers the body of the answer too")
	_, err = e.account.CompleteBrowserSignIn(e.ctx, signIn, 25*time.Hour)
	notSent(t, err)
	// The same sign-in may be completed later.
	rest(e, answer{200, `{"grantId":"g9","accounts":[]}`})
	_, err = e.account.CompleteBrowserSignIn(e.ctx, signIn, time.Minute)
	ok(t, err)
}

func TestTheKeyDoesNotFollowARedirect(t *testing.T) {
	e := start(t)
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	here := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer here.Close()
	e.account.UseREST(here.URL)
	_, err := e.account.BeginBrowserSignIn(e.ctx)
	same(t, "HTTP_307", refused(t, err).Code)
	_, err = e.account.CompleteBrowserSignIn(e.ctx, &ctrader.CTraderSignIn{State: "s"}, time.Minute)
	same(t, "HTTP_307", refused(t, err).Code)
	same(t, int32(0), elsewhere.Load())
}

type replaced struct{ http.RoundTripper }

func TestAReplacedDefaultTransportIsNoProblem(t *testing.T) {
	usual := http.DefaultTransport
	defer func() { http.DefaultTransport = usual }()
	http.DefaultTransport = replaced{usual}
	e := start(t) // it must not panic
	seen := rest(e, answer{200, `{"authorizeUrl":"u","state":"s"}`})
	_, err := e.account.BeginBrowserSignIn(e.ctx)
	ok(t, err)
	same(t, 1, len(seen.all()))
}

func TestAServiceThatCannotBeReachedIsUnavailable(t *testing.T) {
	e := start(t)
	e.account.UseREST("http://127.0.0.1:1")
	_, err := e.account.CompleteBrowserSignIn(e.ctx, &ctrader.CTraderSignIn{State: "private-state"}, 100*time.Millisecond)
	same(t, "UNAVAILABLE", refused(t, err).Code)
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		same(t, false, strings.Contains(cause.Error(), "private-state"), "the state of a sign-in is not part of an error")
	}
}
