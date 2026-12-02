package ctrader

import (
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

// Only for the tests of this package.

// NewForTest makes an account on another target, without the TLS of NewCTraderAccount. Everything else is the same.
func NewForTest(options Options, target string, dial ...grpc.DialOption) (*CTraderAccount, error) {
	return newAccount(options, target, dial...)
}

// SetSilence changes the time after which a silent stream is opened again.
func (a *CTraderAccount) SetSilence(silence time.Duration) { a.silence = silence }

// PrepareTrade is prepareTrade.
func PrepareTrade[Q proto.Message](request Q) (Q, string, error) { return prepareTrade(request) }

// ParseServer is parseServer.
func ParseServer(given string) (string, bool, error) { return parseServer(given) }

// ResolveKey is resolveKey.
func ResolveKey(given, environment string) (string, error) { return resolveKey(given, environment) }

// UseREST points the browser sign-in to a test server and makes it ask faster.
func (a *CTraderAccount) UseREST(base string) { a.restBase, a.pollInterval = base, time.Millisecond }
