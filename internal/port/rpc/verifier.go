package rpc

import (
	"context"
	"slices"
	"sync"

	ward "github.com/luminyra/ward/sdk"
)

// AppVerifier verifies the access tokens of the apps that bell serves, which
// may change. It makes a verifier anew when an app has come, and one that has
// gone Auth.User refuses.
type AppVerifier struct {
	// Apps lists the apps that bell serves now.
	Apps func() []string
	// New returns a verifier of the tokens of apps.
	New func(apps []string) (*ward.Verifier, error)

	mu   sync.Mutex
	apps []string
	now  *ward.Verifier
}

// Authenticate is ward.Verifier.Authenticate.
func (v *AppVerifier) Authenticate(ctx context.Context, authorization string) (context.Context, error) {
	now, err := v.verifier()
	if err != nil {
		return ctx, err
	}
	if now == nil {
		return ctx, errNoApp // there is no app yet.
	}
	return now.Authenticate(ctx, authorization)
}

func (v *AppVerifier) verifier() (*ward.Verifier, error) {
	apps := v.Apps()
	v.mu.Lock()
	defer v.mu.Unlock()
	if !slices.ContainsFunc(apps, func(app string) bool { return !slices.Contains(v.apps, app) }) {
		return v.now, nil
	}
	now, err := v.New(apps)
	if err != nil {
		return nil, err
	}
	v.now, v.apps = now, apps
	return now, nil
}
