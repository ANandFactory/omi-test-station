package stream

import (
	"context"
	"fmt"
	"strings"
)

// ClientAdapter wraps a type that provides session management (like anandfactory.Client)
// to satisfy the SessionProvider interface.
type ClientAdapter struct {
	// SessionFunc obtains a media session. Returns endpoint URL and session token.
	// This maps to Client.ensureMediaSession + MediaStreamEndpoint.
	SessionFunc func(ctx context.Context, rootID string) (endpoint, token string, err error)
}

// MediaStreamSession implements SessionProvider.
func (a *ClientAdapter) MediaStreamSession(ctx context.Context, rootID string) (wsURL, token string, err error) {
	endpoint, tok, err := a.SessionFunc(ctx, rootID)
	if err != nil {
		return "", "", err
	}

	// Convert HTTP endpoint to WS
	wsBase := endpoint
	wsBase = strings.Replace(wsBase, "https://", "wss://", 1)
	wsBase = strings.Replace(wsBase, "http://", "ws://", 1)
	if !strings.HasSuffix(wsBase, "/stream") {
		wsBase = strings.TrimRight(wsBase, "/") + "/stream"
	}

	return wsBase, tok, nil
}

// StaticSession returns a SessionProvider with fixed endpoint and token.
// Useful for testing or when the caller manages sessions externally.
func StaticSession(wsURL, token string) SessionProvider {
	return &staticProvider{url: wsURL, token: token}
}

type staticProvider struct {
	url   string
	token string
}

func (s *staticProvider) MediaStreamSession(_ context.Context, _ string) (string, string, error) {
	if s.url == "" {
		return "", "", fmt.Errorf("no stream endpoint configured")
	}
	return s.url, s.token, nil
}
